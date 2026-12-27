package manager

import (
	"bytes"
	"encoding/gob"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
	"golang.org/x/sys/windows"
)

func encodeFields(t *testing.T, fields ...any) *bytes.Buffer {
	t.Helper()
	b := new(bytes.Buffer)
	enc := gob.NewEncoder(b)
	for _, field := range fields {
		if err := enc.Encode(field); err != nil {
			t.Fatal(err)
		}
	}
	return b
}

// Use literal wire IDs, not client constants. Follow each request with a
// global-state query so an extra or missing field breaks the next response.
func TestLegacyCommandStream(t *testing.T) {
	list := []string{"test"}
	cfg := conf.Config{Name: "test"}
	denied := windows.ERROR_ACCESS_DENIED.Error()
	for _, tc := range []struct {
		name   string
		fields []any
		flags  int
		create bool
	}{
		{"create", []any{8, cfg}, 0, true},
		{"import", []any{13, cfg}, 0, true},
		{"delete", []any{5, "test"}, 0, false},
		{"quit", []any{10, false}, 1, false},
		{"exclusions", []any{14, "test", "key", list}, 0, false},
		{"selection", []any{18, "test", "key", list, true}, 0, false},
		{"routing", []any{19, "test", "key", list, list, true, false}, 0, false},
		{"live", []any{24, "test", "key", list, list, false, true}, 1, false},
		{"routes", []any{15, "test", "key", list, true}, 2, false},
		{"subnets", []any{20, "test", "key", list, list, true}, 2, false},
		{"local", []any{23, "test", "key", list, list, false}, 2, false},
		{"shared", []any{21, "test", "key", list}, 0, false},
		{"replace", []any{16, "test", "key", cfg}, 2, false},
		{"approval", []any{26, "test", "key", cfg, true}, 2, false},
		{"driver", []any{22, true}, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			(&ManagerService{}).ServeConn(encodeFields(t, append(tc.fields, 7)...), &out)
			dec := gob.NewDecoder(&out)
			if tc.create {
				var tunnel Tunnel
				if err := dec.Decode(&tunnel); err != nil || tunnel.Name != "" {
					t.Fatalf("create reply: %v %v", tunnel, err)
				}
			}
			for range tc.flags {
				var ok bool
				if err := dec.Decode(&ok); err != nil || ok {
					t.Fatalf("unexpected flag %v: %v", ok, err)
				}
			}
			var msg string
			if err := dec.Decode(&msg); err != nil || msg != denied {
				t.Fatalf("error field %q: %v", msg, err)
			}
			var state int
			if err := dec.Decode(&state); err != nil || state != 2 {
				t.Fatalf("following command %d: %v", state, err)
			}
			if err := dec.Decode(&state); !errors.Is(err, io.EOF) {
				t.Fatalf("trailing data: %v", err)
			}
		})
	}
}

func TestInvalidCommandEndsStream(t *testing.T) {
	for _, fields := range [][]any{{1, 7}, {11, 7}, {12, 7}, {999, 7}, {24, "test", "key"}, {2, "test", 7}, {26, "test", "key", conf.Config{}}} {
		var out bytes.Buffer
		(&ManagerService{}).ServeConn(encodeFields(t, fields...), &out)
		if out.Len() != 0 {
			t.Fatalf("unexpected response to %v", fields)
		}
	}
}

func TestWireIDs(t *testing.T) {
	methods := []MethodType{
		StoredConfigMethodType, -1, StartMethodType, StopMethodType, WaitForStopMethodType,
		DeleteMethodType, StateMethodType, GlobalStateMethodType, CreateMethodType, TunnelsMethodType,
		QuitMethodType, -1, -1, CreateWithoutOverwriteMethodType, SetAppExclusionsMethodType,
		SetAllowedIPsMethodType, ReplaceConfigMethodType, PublicKeyMethodType, SetAppSelectionMethodType,
		SetAppRoutingMethodType, SetAllowedIPsAndSubnetsMethodType, SetSharedSubnetsMethodType,
		TestDriverSetupMethodType, SetAllowedIPsAndLocalSubnetsMethodType, ApplyAppRoutingMethodType,
		TunnelTrafficMethodType, ReplaceConfigWithApprovalMethodType,
	}
	for id, method := range methods {
		if method != -1 && int(method) != id {
			t.Fatalf("method %d moved to %d", id, method)
		}
	}
	if TunnelChangeNotificationType != 0 || TunnelsChangeNotificationType != 1 || ManagerStoppingNotificationType != 2 {
		t.Fatal("notification IDs changed")
	}
}

// Run the actual client against a non-admin server without installing a
// service or touching a real profile. No other test may share the global RPC pair.
func TestClientServerRoundTrip(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()
	defer client.Close()
	if err := client.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	oldIn, oldOut := rpcDecoder, rpcEncoder
	defer func() { rpcDecoder, rpcEncoder = oldIn, oldOut }()
	rpcDecoder, rpcEncoder = gob.NewDecoder(client), gob.NewEncoder(client)
	go (&ManagerService{}).ServeConn(server, server)
	tunnel := Tunnel{}
	denied := func(err error) {
		t.Helper()
		if err == nil || err.Error() != windows.ERROR_ACCESS_DENIED.Error() {
			t.Fatalf("expected access denied, got %v", err)
		}
	}
	if err := tunnel.Start(); err == nil || err.Error() != "invalid tunnel name" {
		t.Fatalf("start: %v", err)
	}
	if key, err := tunnel.PublicKey(); key != "" || err == nil {
		t.Fatalf("public key: %v", err)
	}
	if state, err := tunnel.State(); state != TunnelUnknown || err == nil {
		t.Fatalf("state: %v %v", state, err)
	}
	if err := tunnel.WaitForStop(); err == nil {
		t.Fatal("invalid tunnel accepted")
	}
	_, err := IPCClientImportNewTunnel(&conf.Config{})
	denied(err)
	_, err = tunnel.SetAppSelection("key", []string{"a"}, nil, true, false)
	denied(err)
	_, _, err = tunnel.ApplyRoutes("key", nil, nil, false)
	denied(err)
	_, _, err = tunnel.ApplyRoutesAndSubnets("key", nil, nil, true)
	denied(err)
	denied(tunnel.SetSharedSubnets("key", nil))
	_, _, err = tunnel.ReplaceConfig("key", &conf.Config{}, false)
	denied(err)
	_, err = IPCClientQuit(false)
	denied(err)
	_, err = IPCClientTestDriverSetup(true)
	denied(err)
	if _, err := IPCClientTunnelTraffic(); err != nil {
		t.Fatal(err)
	}
	if state, err := IPCClientGlobalState(); err != nil || state != TunnelStopped {
		t.Fatalf("last response: %v %v", state, err)
	}
}

func TestIPCErrorIdentity(t *testing.T) {
	for _, want := range []error{ErrProfileIdentity, ErrPanelKeyChanged, ErrRestartApproval, ErrTunnelChanging, ErrAppRoutingActive, ErrServiceStopTimeout, ErrManagerAlreadyRunning} {
		if !errors.Is(ipcErrorFromString(errToString(want)), want) {
			t.Fatalf("lost error identity: %v", want)
		}
	}
}
