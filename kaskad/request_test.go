package kaskad

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// tunnelClientFor points the panel client's in-tunnel address at server while
// its public address remains public.
func tunnelClientFor(t *testing.T, public, tunnel *httptest.Server) *Client {
	t.Helper()
	client := testPanelClient(t, public)
	parsed, err := url.Parse(tunnel.URL)
	if err != nil {
		t.Fatal(err)
	}
	client.port = parsed.Port()
	client.ConfigureTunnel("127.0.0.1", "", nil)
	client.SetTunnelUp(true)
	return client
}

func TestTunnelAttemptLeavesTimeForPublicFallback(t *testing.T) {
	public := httptest.NewTLSServer(http.HandlerFunc(panelHandler))
	defer public.Close()
	hang := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer hang.Close()

	client := tunnelClientFor(t, public, hang)
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()

	account, err := client.Me(ctx)
	if err != nil {
		t.Fatalf("public fallback failed: %v", err)
	}
	if account.Email != "user@example.com" {
		t.Fatalf("email = %q", account.Email)
	}
	if client.TunnelError() == nil || client.UsingTunnel() {
		t.Fatalf("failed tunnel attempt was not recorded: %v", client.TunnelError())
	}
}

func TestAmbiguousWriteIsNotRepeatedOverPublic(t *testing.T) {
	var publicRequests atomic.Int32
	public := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		publicRequests.Add(1)
		fmt.Fprint(w, `{"config":{"id":42}}`)
	}))
	defer public.Close()
	tunnel := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if hijacker, ok := w.(http.Hijacker); ok {
			if conn, _, err := hijacker.Hijack(); err == nil {
				_ = conn.Close()
			}
		}
	}))
	defer tunnel.Close()

	client := tunnelClientFor(t, public, tunnel)
	if _, err := client.CreateNamed(context.Background(), "new device"); !errors.Is(err, ErrRequestResultUnknown) {
		t.Fatalf("error = %v, want result unknown", err)
	}
	if got := publicRequests.Load(); got != 0 {
		t.Fatalf("write was retried %d times over the public address", got)
	}
	if client.TunnelError() == nil || client.UsingTunnel() {
		t.Fatalf("failed tunnel attempt was not recorded: %v", client.TunnelError())
	}
}

func TestWriteRetriesPublicWhenNothingWasSent(t *testing.T) {
	var publicRequests atomic.Int32
	public := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		publicRequests.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/api/me/configs" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		fmt.Fprint(w, `{"config":{"id":42}}`)
	}))
	defer public.Close()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	client := testPanelClient(t, public)
	client.port = strconv.Itoa(port)
	client.ConfigureTunnel("127.0.0.1", "", nil)
	client.SetTunnelUp(true)

	cfg, err := client.CreateNamed(context.Background(), "device")
	if err != nil || cfg.ID != 42 {
		t.Fatalf("create failed: %+v, %v", cfg, err)
	}
	if got := publicRequests.Load(); got != 1 {
		t.Fatalf("public requests = %d, want 1", got)
	}
	if client.TunnelError() == nil || client.UsingTunnel() {
		t.Fatalf("failed tunnel attempt was not recorded: %v", client.TunnelError())
	}
}

func TestReadRetryClearsPartialResponse(t *testing.T) {
	public := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"email":"public@example.com"}`)
	}))
	defer public.Close()
	tunnel := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"email":"tunnel@example.com","configs":[{"id":7}],"panel":`)
	}))
	defer tunnel.Close()

	client := tunnelClientFor(t, public, tunnel)
	account, err := client.Me(context.Background())
	if err != nil {
		t.Fatalf("public fallback failed: %v", err)
	}
	if account.Email != "public@example.com" {
		t.Fatalf("email = %q", account.Email)
	}
	if len(account.Configs) != 0 {
		t.Fatalf("stale partial configs survived the retry: %+v", account.Configs)
	}
}

func TestConfigureTunnelKeepsLearnedPinForLaggingSettings(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(panelHandler))
	defer server.Close()
	client := testPanelClient(t, server)
	var saved string
	client.ConfigureTunnel(client.host, "", func(_, pin string) { saved = pin })
	client.SetTunnelUp(true)
	if _, err := client.Me(context.Background()); err != nil {
		t.Fatal(err)
	}
	first := client.tunnel.pin
	if first == "" || saved != first {
		t.Fatalf("learned pin = %q, saved = %q", first, saved)
	}

	// A snapshot can still hold the old empty settings value.
	client.ConfigureTunnel(client.host, "", func(_, pin string) { saved = "second:" + pin })
	if client.tunnel == nil || client.tunnel.pin != first {
		t.Fatalf("lagging settings replaced the learned pin: %+v", client.tunnel)
	}
	state := client.tunnel
	client.ConfigureTunnel(client.host, first, nil)
	if client.tunnel != state {
		t.Fatal("matching pin recreated the tunnel state")
	}
}
