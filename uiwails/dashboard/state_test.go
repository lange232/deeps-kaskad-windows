package dashboard

import (
	"encoding/json"
	"testing"
)

// TestStateJSONShape pins the JSON contract the embedded frontend reads.
func TestStateJSONShape(t *testing.T) {
	state := State{
		Language: "ru",
		Mode:     "panel",
		SignedIn: true,
		Primary:  Primary{Name: "office", State: "connected", Available: true},
		Exits: ExitsSection{
			Section: Section{Available: true, Loaded: true, Editable: true, CanApply: true},
			Rows: []Exit{{
				ID: 7, Name: "Helsinki", Country: "Finland", Status: "alive", RTTMS: floatPtr(21), Pin: "pinned",
			}},
		},
		Subnets: SubnetsSection{
			Section: Section{Available: true, Loaded: true},
			Rows:    []Subnet{{ID: 1, Name: "Office", Routes: "10.0.0.0/8", Enabled: true, Changed: true}},
		},
		Routes: RoutesSection{
			Section: Section{Available: true, Loaded: true, Editable: true},
			Full:    false,
			Rows:    []Route{{Kind: "preset", PresetID: "office", Name: "Office", PrefixCount: 3, Enabled: true}},
			Catalog: RouteCatalog{Loaded: true, Presets: []Preset{{ID: "office", Selected: true, Available: true}}},
		},
		Apps: AppsSection{
			Section:          Section{Available: true, Loaded: true, CanApply: true},
			RoutingEnabled:   true,
			VPNOnlyAvailable: true,
			CanAdd:           true,
			Rows:             []App{{Path: `C:\Apps\a.exe`, Name: "a", Enabled: true, Changed: true}},
		},
		Confirm: &Confirm{Section: "routes", Message: "Reconnect?"},
		Advanced: Advanced{
			Selected: "office",
			Details:  &TunnelDetails{Name: "office", State: "connected", Handshake: "12s", Traffic: "1.0 KiB"},
			Driver:   DriverStatus{Certificate: "installed", TestMode: "active"},
			Notice:   &Message{Kind: MessageInfo, Message: "Imported 1 tunnel."},
		},
		Tunnels: []Tunnel{{Name: "office", State: "connected", Own: true, Primary: true}},
	}

	data, err := json.Marshal(state)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var document map[string]any
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}

	assertKeys(t, document, "language", "mode", "signedIn", "isAdmin", "primary", "tunnels", "exits", "subnets", "routes", "apps", "confirm", "advanced")

	exits, _ := document["exits"].(map[string]any)
	assertKeys(t, exits, "available", "loaded", "editable", "dirty", "canApply", "rows")
	rows, _ := exits["rows"].([]any)
	if len(rows) != 1 {
		t.Fatalf("exit rows = %v", rows)
	}
	exit, _ := rows[0].(map[string]any)
	assertKeys(t, exit, "id", "name", "country", "status", "rttMs", "current", "pin")

	routes, _ := document["routes"].(map[string]any)
	assertKeys(t, routes, "available", "loaded", "editable", "dirty", "canApply", "full", "rows", "catalog")
	catalog, _ := routes["catalog"].(map[string]any)
	assertKeys(t, catalog, "loaded", "stale", "presets", "custom")

	apps, _ := document["apps"].(map[string]any)
	assertKeys(t, apps, "available", "loaded", "editable", "dirty", "canApply", "routingEnabled", "vpnOnly", "vpnOnlyAvailable", "canAdd", "rows")

	confirm, _ := document["confirm"].(map[string]any)
	assertKeys(t, confirm, "section", "message")

	advanced, _ := document["advanced"].(map[string]any)
	assertKeys(t, advanced, "selected", "tunnels", "details", "driver", "notice")
	details, _ := advanced["details"].(map[string]any)
	assertKeys(t, details, "name", "state", "handshake", "txBytes", "rxBytes", "traffic", "canConnect", "canDelete", "canMakePrimary")
	driver, _ := advanced["driver"].(map[string]any)
	assertKeys(t, driver, "certificate", "testMode", "secureBoot", "driverInstalled", "ready", "canSetup", "canRollback")

	tunnels, _ := document["tunnels"].([]any)
	if len(tunnels) != 1 {
		t.Fatalf("tunnels = %v", tunnels)
	}
	tunnel, _ := tunnels[0].(map[string]any)
	assertKeys(t, tunnel, "name", "state", "own", "primary")
}

func assertKeys(t *testing.T, document map[string]any, keys ...string) {
	t.Helper()
	if document == nil {
		t.Fatal("missing JSON object")
	}
	for _, key := range keys {
		if _, ok := document[key]; !ok {
			t.Errorf("missing JSON key %q in %v", key, document)
		}
	}
}

func floatPtr(value float64) *float64 { return &value }
