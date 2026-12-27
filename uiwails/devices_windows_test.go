//go:build windows

package uiwails

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"deepskaskad/windows/kaskad"
)

func TestDeviceLostResponse(t *testing.T) {
	for _, tc := range []struct {
		name    string
		handler func(*dashboardHost, http.ResponseWriter, *http.Request)
		body    string
		configs string
	}{
		{"add-pending", (*dashboardHost).handleDevicesAdd, `{"name":"new"}`, `[]`},
		{"other-session", (*dashboardHost).handleDevicesAdd, `{"name":"new"}`, `[{"id":2,"name":"other"}]`},
		{"toggle", (*dashboardHost).handleDevicesToggle, `{"id":1}`, `[{"id":1,"enabled":true}]`},
		{"delete", (*dashboardHost).handleDevicesDelete, `{"id":1}`, `[{"id":1}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var writes, reads atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					reads.Add(1)
					fmt.Fprintf(w, `{"configs":%s}`, tc.configs)
					return
				}
				writes.Add(1)
				panic(http.ErrAbortHandler)
			}))
			defer server.Close()
			original := http.DefaultTransport
			http.DefaultTransport = server.Client().Transport
			defer func() { http.DefaultTransport = original }()
			client, err := kaskad.New(server.URL, "session")
			if err != nil {
				t.Fatal(err)
			}
			host := &dashboardHost{sessionState: sessionState{client: client}}
			host.account.Configs = []kaskad.Config{{ID: 1, Enabled: true}}
			w := httptest.NewRecorder()
			tc.handler(host, w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body)))
			var view devicesView
			if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil {
				t.Fatal(err)
			}
			if writes.Load() != 1 || reads.Load() != 1 || view.Changed || view.Error == "" ||
				!errors.Is(host.devicesErr, kaskad.ErrRequestResultUnknown) {
				t.Fatalf("writes=%d reads=%d result=%+v", writes.Load(), reads.Load(), view)
			}
		})
	}
}
