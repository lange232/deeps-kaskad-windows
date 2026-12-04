package services

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"time"

	"github.com/amnezia-vpn/amneziawg-go/v3/ipc/namedpipe"
	"golang.org/x/sys/windows"
)

// AppPolicy updates only the application list of an already running VPN-only tunnel.
type AppPolicy struct {
	Key     string
	Apps    []string
	OffApps []string
}

const appPolicyTimeout = 10 * time.Second

func appPolicyPipePath(name string) (string, error) {
	path, err := PipePathOfTunnel(name)
	// A dollar sign is not allowed in tunnel names, so this cannot collide with UAPI.
	return path + "$app-policy", err
}

func ListenAppPolicy(name string) (net.Listener, error) {
	path, err := appPolicyPipePath(name)
	if err != nil {
		return nil, err
	}
	sd, err := windows.SecurityDescriptorFromString("O:SYD:P(A;;GA;;;SY)")
	if err != nil {
		return nil, err
	}
	return (&namedpipe.ListenConfig{SecurityDescriptor: sd}).Listen(path)
}

func ReadAppPolicy(conn net.Conn) (AppPolicy, error) {
	var policy AppPolicy
	if err := conn.SetDeadline(time.Now().Add(appPolicyTimeout)); err != nil {
		return policy, err
	}
	err := json.NewDecoder(io.LimitReader(conn, 256*1024)).Decode(&policy)
	return policy, err
}

func ReplyAppPolicy(conn net.Conn, err error) {
	var message string
	if err != nil {
		message = err.Error()
	}
	if json.NewEncoder(conn).Encode(message) == nil {
		// The manager closes the connection after reading the reply. Keep the
		// pipe open until then so a disconnect cannot discard unread bytes.
		var unused [1]byte
		_, _ = conn.Read(unused[:])
	}
}

// UpdateAppPolicy reports whether the service may have accepted the request
// even though the manager did not get a reply.
func UpdateAppPolicy(name string, policy AppPolicy) (uncertain bool, err error) {
	path, err := appPolicyPipePath(name)
	if err != nil {
		return false, err
	}
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return false, err
	}
	conn, err := (&namedpipe.DialConfig{ExpectedOwner: system}).DialTimeout(path, appPolicyTimeout)
	if err != nil {
		return false, err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(appPolicyTimeout)); err != nil {
		return false, err
	}
	if err := json.NewEncoder(conn).Encode(policy); err != nil {
		return true, err
	}
	var message string
	if err := json.NewDecoder(io.LimitReader(conn, 256*1024)).Decode(&message); err != nil {
		return true, err
	}
	if message != "" {
		return false, errors.New(message)
	}
	return false, nil
}
