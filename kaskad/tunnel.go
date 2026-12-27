package kaskad

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"
)

// The panel contract prefers its address inside the tunnel while the panel
// profile is connected. The in-tunnel address is reached directly (the panel
// proxy refuses tunnel destinations) and its certificate is pinned: a Let's
// Encrypt certificate names the public domain, not the gateway IP, so the
// WireGuard key authenticates the server and the client remembers the
// certificate's public key on first use.

// PanelPinKey identifies a saved certificate pin. Pins are per panel address
// and gateway, so a different server or network starts from scratch.
func PanelPinKey(server, gateway string) string {
	return strings.TrimSuffix(strings.TrimSpace(server), "/") + "|" + strings.ToLower(gatewayHost(gateway))
}

func gatewayHost(gateway string) string {
	gateway = strings.TrimSpace(gateway)
	if host, _, err := net.SplitHostPort(gateway); err == nil {
		return host
	}
	return gateway
}

// ConfigureTunnel prepares the in-tunnel address. An empty gateway disables it.
// pin is the saved certificate key; savePin persists a newly learned one.
func (c *Client) ConfigureTunnel(gateway, pin string, savePin func(gateway, pin string)) {
	gateway = gatewayHost(gateway)
	c.mu.Lock()
	defer c.mu.Unlock()
	if gateway == "" {
		if c.tunnel != nil && c.tunnel.http != nil {
			c.tunnel.http.CloseIdleConnections()
		}
		c.tunnel = nil
		return
	}
	if current := c.tunnel; current != nil && current.gateway == gateway &&
		(current.pin == pin || (pin == "" && current.pin != "")) {
		// The settings snapshot can lag behind a pin learned by an in-flight
		// handshake; do not replace the learned pin with its old empty copy.
		current.save = savePin
		return
	}
	if c.tunnel != nil && c.tunnel.http != nil {
		c.tunnel.http.CloseIdleConnections()
	}
	address := "https://" + gateway
	if c.port != "" {
		address = "https://" + net.JoinHostPort(gateway, c.port)
	} else if strings.Contains(gateway, ":") {
		address = "https://[" + gateway + "]"
	}
	state := &tunnelState{gateway: gateway, base: address, pin: pin, save: savePin}
	state.http = &http.Client{
		Timeout: 20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Transport: &http.Transport{
			Proxy: nil,
			TLSClientConfig: &tls.Config{
				// The gateway IP may be absent from a public certificate; the
				// pinned key replaces the name check.
				InsecureSkipVerify: true,
				ServerName:         c.host,
				VerifyConnection: func(conn tls.ConnectionState) error {
					return c.verifyTunnelCertificate(state, conn)
				},
			},
		},
	}
	c.tunnel = state
}

// SetTunnelUp reports whether the panel profile is connected. The in-tunnel
// address is only tried while it is, and a failed attempt is retried after the
// next connection.
func (c *Client) SetTunnelUp(up bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if up == c.tunnelUp {
		return
	}
	c.tunnelUp = up
	if up {
		c.routeReadyBy = time.Now().Add(5 * time.Second)
	}
	if !up && c.tunnel != nil {
		c.tunnel.broken = false
		c.tunnel.err = nil
	}
}

// TunnelError reports why the in-tunnel address was abandoned, if it was.
func (c *Client) TunnelError() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tunnel == nil {
		return nil
	}
	return c.tunnel.err
}

// UsingTunnel reports whether requests are currently sent to the panel through
// the in-tunnel address. A failed attempt switches to the public address until
// the next connection.
func (c *Client) UsingTunnel() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.tunnel != nil && c.tunnelUp && !c.tunnel.broken
}

// ResetTunnel makes the next request try the in-tunnel address again, e.g.
// after the VPN reconnected and the old route is valid once more.
func (c *Client) ResetTunnel() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tunnel == nil {
		return
	}
	c.tunnel.broken = false
	c.tunnel.err = nil
}

type tunnelState struct {
	gateway string
	base    string
	pin     string
	save    func(gateway, pin string)
	http    *http.Client

	broken bool
	err    error
}

// verifyTunnelCertificate pins the panel's public key. The first successful
// handshake stores it; later handshakes must present the same key.
func (c *Client) verifyTunnelCertificate(current *tunnelState, state tls.ConnectionState) error {
	if len(state.PeerCertificates) == 0 {
		return errors.New("the panel certificate is missing")
	}
	got := spkiPin(state.PeerCertificates[0])
	if got == "" {
		return errors.New("cannot read the panel certificate key")
	}
	c.mu.Lock()
	if c.tunnel != current || !c.tunnelUp || current.broken {
		c.mu.Unlock()
		return errPanelTunnelChanged
	}
	if current.pin == "" {
		current.pin = got
		save := current.save
		c.mu.Unlock()
		if save != nil {
			// Saving needs the dashboard lock and can race a disconnect.
			save(current.gateway, got)
			c.mu.Lock()
			defer c.mu.Unlock()
			if c.tunnel != current || !c.tunnelUp || current.broken {
				return errPanelTunnelChanged
			}
		}
		return nil
	}
	want := current.pin
	c.mu.Unlock()
	if got != want {
		return ErrPanelCertificateChanged
	}
	return nil
}

var errPanelTunnelChanged = errors.New("panel tunnel changed during certificate verification")

// ErrPanelCertificateChanged reports a pinned certificate that no longer
// matches. The request falls back to the public address.
var ErrPanelCertificateChanged = errors.New("the panel certificate does not match the saved one")

func spkiPin(cert *x509.Certificate) string {
	raw, err := x509.MarshalPKIXPublicKey(cert.PublicKey)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return "sha256/" + base64.StdEncoding.EncodeToString(sum[:])
}

// requestTarget is one base URL a request may use, in order.
type requestTarget struct {
	base         string
	http         *http.Client
	tunnel       *tunnelState
	routeReadyBy time.Time
}

func (c *Client) requestTargets() []requestTarget {
	c.mu.Lock()
	defer c.mu.Unlock()
	targets := make([]requestTarget, 0, 2)
	if t := c.tunnel; t != nil && c.tunnelUp && !t.broken {
		targets = append(targets, requestTarget{base: t.base, http: t.http, tunnel: t, routeReadyBy: c.routeReadyBy})
	}
	targets = append(targets, requestTarget{base: c.base, http: c.http})
	return targets
}

// Windows may announce a running service while duplicate address detection
// still prevents dialing the gateway. Share one startup window across requests.
func (c *Client) waitForRoute(ctx context.Context, target requestTarget) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(200 * time.Millisecond):
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return ctx.Err() == nil && c.tunnelUp && c.tunnel == target.tunnel &&
		!target.tunnel.broken && c.routeReadyBy == target.routeReadyBy
}

// failTunnel stops using the in-tunnel address until the next connection.
func (c *Client) failTunnel(target *tunnelState, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tunnel == nil || c.tunnel != target || !c.tunnelUp {
		return
	}
	c.tunnel.broken = true
	c.tunnel.err = err
}
