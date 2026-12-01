package state

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"
)

// State is the JSON document the frontend renders. It mirrors what the real
// client gets from the manager and the panel, so the same shape can be served
// once the Wails window runs inside the UI process.
type State struct {
	Tunnel    string      `json:"tunnel"`
	Connected bool        `json:"connected"`
	Exit      string      `json:"exit"`
	Handshake string      `json:"handshake"`
	Exits     []exitRow   `json:"exits"`
	Subnets   []subnetRow `json:"subnets"`
	Routes    []routeRow  `json:"routes"`
	Apps      []appRow    `json:"apps"`
	Account   string      `json:"account"`
	Session   string      `json:"session"`
}

type exitRow struct {
	Name   string `json:"name"`
	Meta   string `json:"meta"`
	Active bool   `json:"active"`
	Color  string `json:"color"`
}

type subnetRow struct {
	Name    string `json:"name"`
	Routes  string `json:"routes"`
	Enabled bool   `json:"enabled"`
}

type routeRow struct {
	Name    string `json:"name"`
	Meta    string `json:"meta"`
	Enabled bool   `json:"enabled"`
	Shared  bool   `json:"shared"`
}

type appRow struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Enabled bool   `json:"enabled"`
}

type Backend struct {
	mu        sync.Mutex
	connected bool
	tunnel    string
	started   time.Time
	shutdown  func()
}

func New(shutdown func()) *Backend {
	return &Backend{tunnel: "omega", shutdown: shutdown}
}

func (b *Backend) state() State {
	b.mu.Lock()
	defer b.mu.Unlock()
	handshake := "Last handshake: —"
	if b.connected {
		handshake = "Last handshake: " + time.Since(b.started).Round(time.Second).String() + " ago"
	}
	state := State{
		Tunnel:    b.tunnel,
		Connected: b.connected,
		Exit:      "sasha-dude · Finland",
		Handshake: handshake,
		Account:   "user@example.org",
		Session:   "Session until 30.12 12:01",
		Exits: []exitRow{
			{Name: "sasha-dude · Finland", Meta: "15 ms · Active", Active: true, Color: "#9bd298"},
			{Name: "koit · Estonia", Meta: "45 ms", Color: "#9bd298"},
			{Name: "tucana · Netherlands", Meta: "38 ms · degraded", Color: "#fab283"},
		},
		Subnets: []subnetRow{
			{Name: "laba", Routes: "10.204.0.0/24", Enabled: false},
		},
		Routes: []routeRow{
			{Name: "Full tunnel", Meta: "Send all traffic through the VPN", Enabled: true},
			{Name: "Claude (Anthropic)", Meta: "1 prefix", Enabled: false},
			{Name: "Cloudflare", Meta: "15 prefixes", Enabled: false},
			{Name: "Shared internal host", Meta: "All apps · 10.80.0.1/32", Enabled: true, Shared: true},
		},
		Apps: []appRow{
			{Name: "Battle.net", Path: `C:\Program Files (x86)\Battle.net\Battle.net.exe`, Enabled: true},
			{Name: "Telegram", Path: `C:\Users\lange\AppData\Roaming\Telegram Desktop\Telegram.exe`, Enabled: true},
			{Name: "World of Warcraft Launcher", Path: `G:\Games\World of Warcraft\_retail_\Launcher.exe`, Enabled: false},
		},
	}
	if !state.Connected {
		state.Exit = ""
		state.Handshake = "Last handshake: —"
	}
	return state
}

func (b *Backend) toggleTunnel() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.connected = !b.connected
	if b.connected {
		b.started = time.Now()
	}
}

func (b *Backend) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/state", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(b.state())
	})
	mux.HandleFunc("/api/toggle", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		b.toggleTunnel()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(b.state())
	})
	mux.HandleFunc("/api/quit", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
		go b.shutdown()
	})
	return mux
}
