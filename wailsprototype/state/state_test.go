package state

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStateReflectsTunnelState(t *testing.T) {
	backend := New(func() {})
	server := httptest.NewServer(backend.Routes())
	defer server.Close()

	get := func(path string) State {
		t.Helper()
		response, err := http.Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d", path, response.StatusCode)
		}
		var state State
		if err := json.NewDecoder(response.Body).Decode(&state); err != nil {
			t.Fatal(err)
		}
		return state
	}

	state := get("/api/state")
	if state.Connected || state.Exit != "" {
		t.Fatalf("initial state must be disconnected: %+v", state)
	}
	if state.Tunnel != "omega" || len(state.Routes) != 4 || len(state.Apps) != 3 {
		t.Fatalf("unexpected content: %+v", state)
	}

	response, err := http.Post(server.URL+"/api/toggle", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("toggle: status %d", response.StatusCode)
	}

	state = get("/api/state")
	if !state.Connected || state.Exit == "" {
		t.Fatalf("toggle must connect the tunnel: %+v", state)
	}
}
