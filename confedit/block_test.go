package confedit

import (
	"slices"
	"testing"
)

func TestState(t *testing.T) {
	cases := []struct {
		name     string
		prefixes []Prefix
		peer     bool
		tableOff bool
		want     BlockState
	}{
		{"full IPv4", []Prefix{routeV4}, true, false, Blocking},
		{"full IPv6", []Prefix{routeV6}, true, false, Blocking},
		{"split IPv4", []Prefix{halfV4a, halfV4b}, true, false, NotBlocking},
		{"split IPv6", []Prefix{halfV6a, halfV6b}, true, false, NotBlocking},
		{"extra prefix with full tunnel", []Prefix{{"10.0.0.0", 8}, routeV4}, true, false, Blocking},
		{"unrelated routes", []Prefix{{"10.0.0.0", 8}}, true, false, BlockUnknown},
		{"no peer", []Prefix{routeV4}, false, false, BlockUnknown},
		{"table off", []Prefix{routeV4}, true, true, BlockUnknown},
	}
	for _, test := range cases {
		if got := State(test.prefixes, test.peer, test.tableOff); got != test.want {
			t.Errorf("%s: State = %v, want %v", test.name, got, test.want)
		}
	}
}

func TestSetBlockRoundTrip(t *testing.T) {
	prefixes := []Prefix{{"10.0.0.0", 8}, routeV4, {"fd00::", 8}, routeV6}
	split, ok := SetBlock(prefixes, false)
	if !ok {
		t.Fatal("SetBlock(false) failed")
	}
	if State(split, true, false) != NotBlocking {
		t.Fatalf("split state = %v, prefixes = %v", State(split, true, false), split)
	}
	if !slices.ContainsFunc(split, func(p Prefix) bool { return equalPrefix(p, Prefix{"10.0.0.0", 8}) }) {
		t.Fatalf("IPv4 extra prefix was lost: %v", split)
	}
	full, ok := SetBlock(split, true)
	if !ok {
		t.Fatal("SetBlock(true) failed")
	}
	if State(full, true, false) != Blocking {
		t.Fatalf("full state = %v, prefixes = %v", State(full, true, false), full)
	}
	for _, want := range []Prefix{{"10.0.0.0", 8}, {"fd00::", 8}} {
		if !slices.ContainsFunc(full, func(p Prefix) bool { return equalPrefix(p, want) }) {
			t.Fatalf("extra prefix %v was lost: %v", want, full)
		}
	}
}

func TestSetBlockExpressesOnlyKnownForms(t *testing.T) {
	if _, ok := SetBlock([]Prefix{{"10.0.0.0", 8}}, true); ok {
		t.Fatal("a profile without a full route cannot enable blocking")
	}
	if _, ok := SetBlock([]Prefix{halfV4a, halfV4b}, false); ok {
		t.Fatal("a profile without a default route cannot disable blocking")
	}
}

func TestSetBlockIPv6Only(t *testing.T) {
	split, ok := SetBlock([]Prefix{routeV6}, false)
	if !ok || !slices.ContainsFunc(split, func(p Prefix) bool { return equalPrefix(p, halfV6a) }) ||
		!slices.ContainsFunc(split, func(p Prefix) bool { return equalPrefix(p, halfV6b) }) {
		t.Fatalf("IPv6 split = %v", split)
	}
	full, ok := SetBlock(split, true)
	if !ok || !slices.ContainsFunc(full, func(p Prefix) bool { return equalPrefix(p, routeV6) }) {
		t.Fatalf("IPv6 full = %v", full)
	}
}
