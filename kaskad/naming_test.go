package kaskad

import "testing"

func TestPanelLabel(t *testing.T) {
	tests := map[string]string{
		"https://alpha.example.org":     "alpha",
		"https://beta.example.org:8443": "beta",
		"https://panel.example.org":     "panel",
		"https://Omega.Example.org":     "omega",
		"":                              "Kaskad",
		"https://":                      "Kaskad",
	}
	for server, want := range tests {
		if got := PanelLabel(server); got != want {
			t.Errorf("PanelLabel(%q) = %q, want %q", server, got, want)
		}
	}
}
