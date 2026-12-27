package kaskad

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

type routeTransport func(*http.Request) (*http.Response, error)

func (rt routeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return rt(r) }

func TestPanelRouteStartup(t *testing.T) {
	for _, scenario := range []string{"ready", "expired", "short", "cancel", "wrote", "reconnect"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, _ := New("https://panel.invalid", "session")
				c.ConfigureTunnel("192.0.2.1", "", nil)
				c.SetTunnelUp(true)
				start := time.Now()
				public, dials := 0, 0
				success := func() (*http.Response, error) {
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"config":{"id":7}}`))}, nil
				}
				c.http.Transport = routeTransport(func(*http.Request) (*http.Response, error) { public++; return success() })
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				if scenario == "short" {
					var stop context.CancelFunc
					ctx, stop = context.WithTimeout(ctx, time.Second)
					defer stop()
				}
				c.tunnel.http.Transport = routeTransport(func(r *http.Request) (*http.Response, error) {
					dials++
					c.SetTunnelUp(true)
					switch scenario {
					case "ready":
						if time.Since(start) >= 3400*time.Millisecond {
							return success()
						}
					case "wrote":
						httptrace.ContextClientTrace(r.Context()).WroteHeaders()
					case "cancel":
						cancel()
					case "reconnect":
						time.AfterFunc(time.Millisecond, func() { c.SetTunnelUp(false); c.SetTunnelUp(true) })
					}
					err := syscall.Errno(syscall.EHOSTUNREACH)
					if runtime.GOOS == "windows" {
						err = 10065
					}
					return nil, &net.OpError{Op: "dial", Err: err}
				})
				cfg, err := c.CreateNamed(ctx, "test")
				switch scenario {
				case "wrote":
					if !errors.Is(err, ErrRequestResultUnknown) || dials != 1 || public != 0 {
						t.Fatal("replayed a sent write")
					}
				case "cancel":
					if !errors.Is(err, context.Canceled) || dials != 1 || public != 0 {
						t.Fatal("ignored cancellation")
					}
				default:
					if err != nil || cfg.ID != 7 {
						t.Fatalf("request failed: %v", err)
					}
					if scenario == "ready" {
						if public != 0 || dials < 2 || !c.UsingTunnel() {
							t.Fatal("premature fallback")
						}
					} else if public != 1 || c.UsingTunnel() != (scenario != "expired") {
						t.Fatalf("public=%d tunnel=%t", public, c.UsingTunnel())
					}
					if scenario == "expired" && time.Since(start) != 5*time.Second {
						t.Fatalf("window lasted %s", time.Since(start))
					}
					if scenario == "reconnect" && dials != 1 {
						t.Fatal("retried stale route")
					}
				}
			})
		})
	}
}
