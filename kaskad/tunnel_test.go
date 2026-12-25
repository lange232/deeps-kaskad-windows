package kaskad

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestPanelTunnelAddress(t *testing.T) {
	tests := []struct {
		server string
		want   string
	}{
		{"https://panel.example.org:8443", "https://10.80.0.1:8443"},
		{"https://panel.example.org", "https://10.80.0.1"},
	}
	for _, tt := range tests {
		client, err := New(tt.server, "token")
		if err != nil {
			t.Fatal(err)
		}
		client.ConfigureTunnel("10.80.0.1", "", nil)
		if client.tunnel == nil || client.tunnel.base != tt.want {
			t.Fatalf("%s: tunnel base = %+v, want %s", tt.server, client.tunnel, tt.want)
		}
		transport, ok := client.tunnel.http.Transport.(*http.Transport)
		if !ok || transport.Proxy != nil {
			t.Fatalf("%s: the in-tunnel transport must not use a proxy", tt.server)
		}
	}
}

func TestPanelPinKey(t *testing.T) {
	if PanelPinKey("https://panel", "10.80.0.1:9000") != PanelPinKey("https://panel", "10.80.0.1") {
		t.Fatal("configured and learned gateway pins use different keys")
	}
	if got, want := PanelPinKey("https://Panel.example.org/", " 10.80.0.1 "), "https://Panel.example.org|10.80.0.1"; got != want {
		t.Fatalf("PanelPinKey() = %q, want %q", got, want)
	}
}

func TestStalePanelHandshake(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(panelHandler))
	defer server.Close()
	conn := tls.ConnectionState{PeerCertificates: []*x509.Certificate{server.Certificate()}}
	for _, mode := range []string{"down", "removed", "replaced", "during-save"} {
		t.Run(mode, func(t *testing.T) {
			client := testPanelClient(t, server)
			client.ConfigureTunnel(client.host, "", func(_, _ string) {
				if mode != "during-save" {
					t.Fatal("stale handshake learned a pin")
				}
				client.ConfigureTunnel("", "", nil)
			})
			client.SetTunnelUp(true)
			old := client.tunnel
			verify := old.http.Transport.(*http.Transport).TLSClientConfig.VerifyConnection
			switch mode {
			case "down":
				client.SetTunnelUp(false)
			case "removed":
				client.ConfigureTunnel("", "", nil)
			case "replaced":
				client.ConfigureTunnel("10.80.0.2", "", nil)
			}
			err := verify(conn)
			if !errors.Is(err, errPanelTunnelChanged) {
				t.Fatalf("stale handshake returned %v", err)
			}
			client.failTunnel(old, err)
			if mode == "replaced" && (!client.UsingTunnel() || client.tunnel.pin != "") {
				t.Fatal("old handshake affected the replacement tunnel")
			}
		})
	}
}

func TestMatchesOwnTunnel(t *testing.T) {
	s := Settings{OwnTunnelName: "Panel", OwnTunnelKey: "Key"}
	if !s.MatchesOwnTunnel("panel", "Key") || s.MatchesOwnTunnel("Panel", "key") ||
		s.MatchesOwnTunnel("Panel", "") || s.MatchesOwnTunnel("other", "Key") {
		t.Fatal("expected a matching name and case-sensitive public key")
	}
	s.OwnTunnelKey = ""
	if s.MatchesOwnTunnel("Panel", "") {
		t.Fatal("missing keys must not establish profile identity")
	}
}

func TestConfigureTunnelStripsGatewayPort(t *testing.T) {
	client, err := New("https://panel.example.org:8443", "token")
	if err != nil {
		t.Fatal(err)
	}
	client.ConfigureTunnel("10.80.0.1:9000", "", nil)
	if client.tunnel == nil || client.tunnel.gateway != "10.80.0.1" {
		t.Fatalf("gateway = %+v", client.tunnel)
	}
	if want := "https://10.80.0.1:8443"; client.tunnel.base != want {
		t.Fatalf("base = %q, want %q", client.tunnel.base, want)
	}
}

// testPanelClient points a client at an httptest server as both the public and
// the default address; the tunnel address is chosen per test.
func testPanelClient(t *testing.T, server *httptest.Server) *Client {
	t.Helper()
	client, err := New(server.URL, "session")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client.base = server.URL
	client.host = parsed.Hostname()
	client.port = parsed.Port()
	client.http = server.Client()
	return client
}

func panelHandler(w http.ResponseWriter, r *http.Request) {
	fmt.Fprint(w, `{"email":"user@example.com","configs":[]}`)
}

func TestRequestFallsBackFromUnreachableTunnel(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(panelHandler))
	defer server.Close()
	client := testPanelClient(t, server)
	// 127.0.0.2 has no listener on the panel port.
	client.ConfigureTunnel("127.0.0.2", "", nil)
	client.SetTunnelUp(true)

	if _, err := client.Me(context.Background()); err != nil {
		t.Fatalf("public fallback failed: %v", err)
	}
	if client.TunnelError() == nil {
		t.Fatal("the failed in-tunnel attempt was not recorded")
	}
	client.ResetTunnel()
	if client.TunnelError() != nil {
		t.Fatal("ResetTunnel did not clear the failure")
	}
}

func TestRequestPinsTunnelCertificate(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(panelHandler))
	defer server.Close()
	client := testPanelClient(t, server)
	var gateway, saved string
	client.ConfigureTunnel(client.host, "", func(g, pin string) { gateway, saved = g, pin })
	client.SetTunnelUp(true)

	if _, err := client.Me(context.Background()); err != nil {
		t.Fatalf("in-tunnel request failed: %v", err)
	}
	if saved == "" || !strings.HasPrefix(saved, "sha256/") || gateway != client.host {
		t.Fatalf("pin not learned: gateway %q, pin %q", gateway, saved)
	}
	if client.tunnel.pin != saved {
		t.Fatalf("client pin %q, saved %q", client.tunnel.pin, saved)
	}
	if err := client.TunnelError(); err != nil {
		t.Fatalf("tunnel error after a successful request: %v", err)
	}
}

func TestRequestRejectsChangedCertificateAndFallsBack(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(panelHandler))
	defer server.Close()
	client := testPanelClient(t, server)
	client.ConfigureTunnel(client.host, "sha256/another-key", nil)
	client.SetTunnelUp(true)

	// The tunnel handshake fails the pin check, so the call is retried over the
	// public address, which uses normal certificate validation.
	if _, err := client.Me(context.Background()); err != nil {
		t.Fatalf("public fallback failed: %v", err)
	}
	if client.TunnelError() == nil {
		t.Fatal("the changed certificate was not recorded")
	}
}
