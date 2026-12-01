package dashboard

import (
	"errors"
	"slices"
	"testing"

	"deepskaskad/windows/kaskad"
)

func testProfile() Profile {
	return Profile{
		SinglePeer: true,
		AllowedIPs: []string{"0.0.0.0/1", "128.0.0.0/1"},
		Addresses:  []string{"10.80.0.5"},
		DNS:        []string{"10.80.0.1"},
	}
}

var testPreset = kaskad.RoutePreset{
	ID:    "office",
	Name:  "Office",
	CIDRs: []string{"10.0.0.0/8"},
}

func TestPlanRoutesFullTunnelKeepsProfileRoutes(t *testing.T) {
	profile := testProfile()
	plan, err := PlanRoutes(RoutePlanInput{
		Profile:   profile,
		Selection: kaskad.RouteSelection{Split: false},
	})
	if err != nil {
		t.Fatalf("PlanRoutes: %v", err)
	}
	if !slices.Equal(plan.Routes, profile.AllowedIPs) {
		t.Fatalf("routes = %v, want %v", plan.Routes, profile.AllowedIPs)
	}
	if !slices.Equal(plan.OriginalRoutes, profile.AllowedIPs) {
		t.Fatalf("original = %v, want %v", plan.OriginalRoutes, profile.AllowedIPs)
	}
}

func TestPlanRoutesSplitAddsGatewayAndPresets(t *testing.T) {
	plan, err := PlanRoutes(RoutePlanInput{
		Profile:   testProfile(),
		Selection: kaskad.RouteSelection{Split: true, Presets: []string{"office"}},
		Presets:   []kaskad.RoutePreset{testPreset},
	})
	if err != nil {
		t.Fatalf("PlanRoutes: %v", err)
	}
	// The gateway 10.80.0.1 is already inside 10.0.0.0/8, so normalization
	// collapses the pair into the preset prefix.
	want := []string{"10.0.0.0/8"}
	if !slices.Equal(plan.Routes, want) {
		t.Fatalf("routes = %v, want %v", plan.Routes, want)
	}
}

func TestPlanRoutesSplitMergesPanelSubnets(t *testing.T) {
	plan, err := PlanRoutes(RoutePlanInput{
		Profile:      testProfile(),
		Selection:    kaskad.RouteSelection{Split: true, Presets: []string{"office"}},
		Presets:      []kaskad.RoutePreset{testPreset},
		PanelSubnets: []string{"192.168.10.0/24"},
	})
	if err != nil {
		t.Fatalf("PlanRoutes: %v", err)
	}
	if !slices.Contains(plan.Routes, "192.168.10.0/24") {
		t.Fatalf("routes = %v, missing the panel subnet", plan.Routes)
	}
	if !slices.Equal(plan.SubnetOwned, []string{"192.168.10.0/24"}) {
		t.Fatalf("owned subnets = %v", plan.SubnetOwned)
	}
}

func TestPlanRoutesSplitWithOnlyPanelSubnetsSucceeds(t *testing.T) {
	plan, err := PlanRoutes(RoutePlanInput{
		Profile:      testProfile(),
		Selection:    kaskad.RouteSelection{Split: true},
		PanelSubnets: []string{"192.168.10.0/24"},
	})
	if err != nil {
		t.Fatalf("PlanRoutes: %v", err)
	}
	if !slices.Contains(plan.Routes, "192.168.10.0/24") {
		t.Fatalf("routes = %v, missing the panel subnet", plan.Routes)
	}
	if slices.Contains(plan.Routes, "0.0.0.0/1") {
		t.Fatalf("routes = %v, split routes must not keep the full tunnel", plan.Routes)
	}
}

func TestPlanRoutesSplitWithoutRoutesFails(t *testing.T) {
	_, err := PlanRoutes(RoutePlanInput{
		Profile:   testProfile(),
		Selection: kaskad.RouteSelection{Split: true},
	})
	if !errors.Is(err, kaskad.ErrNoRoutes) {
		t.Fatalf("error = %v, want ErrNoRoutes", err)
	}
}

func TestPlanRoutesSplitWithUnknownPresetFails(t *testing.T) {
	_, err := PlanRoutes(RoutePlanInput{
		Profile:   testProfile(),
		Selection: kaskad.RouteSelection{Split: true, Presets: []string{"gone"}},
	})
	if err == nil {
		t.Fatal("expected an error for an unavailable preset")
	}
}

func TestPlanRoutesSharedAppsStayInTunnel(t *testing.T) {
	profile := testProfile()
	selection := kaskad.RouteSelection{
		Split:  false,
		Custom: []kaskad.NamedRoute{{Name: "LAN", ShareApps: true, CIDRs: []string{"192.168.50.0/24"}}},
	}
	plan, err := PlanRoutes(RoutePlanInput{Profile: profile, Selection: selection})
	if err != nil {
		t.Fatalf("PlanRoutes: %v", err)
	}
	if !slices.Equal(plan.LocalShared, []string{"192.168.50.0/24"}) {
		t.Fatalf("local shared = %v", plan.LocalShared)
	}
	// A full tunnel already carries the shared group; it is still stored
	// separately so app routing can use it.
	if !kaskad.RoutesAreFull(plan.Routes) {
		t.Fatalf("routes = %v, want the full tunnel", plan.Routes)
	}
}

func TestPlanRoutesUsesStoredOriginal(t *testing.T) {
	plan, err := PlanRoutes(RoutePlanInput{
		Profile:        testProfile(),
		Selection:      kaskad.RouteSelection{Split: false},
		StoredOriginal: []string{"0.0.0.0/0"},
	})
	if err != nil {
		t.Fatalf("PlanRoutes: %v", err)
	}
	if !slices.Equal(plan.OriginalRoutes, []string{"0.0.0.0/0"}) {
		t.Fatalf("original = %v", plan.OriginalRoutes)
	}
}

func TestPlanSubnetsReplacesOwnedRoutes(t *testing.T) {
	profile := Profile{
		SinglePeer: true,
		AllowedIPs: []string{"10.0.0.0/8", "10.80.0.1/32"},
	}
	plan, err := PlanSubnets(SubnetPlanInput{
		Profile:       profile,
		Required:      []string{"10.80.0.1/32"},
		Managed:       []string{"10.0.0.0/8"},
		Desired:       []string{"10.20.0.0/16"},
		CurrentShared: []string{"10.0.0.0/8"},
	})
	if err != nil {
		t.Fatalf("PlanSubnets: %v", err)
	}
	want := []string{"10.80.0.1/32", "10.20.0.0/16"}
	if !slices.Equal(plan.Routes, want) {
		t.Fatalf("routes = %v, want %v", plan.Routes, want)
	}
	if !slices.Equal(plan.Owned, []string{"10.20.0.0/16"}) {
		t.Fatalf("owned = %v", plan.Owned)
	}
	if !plan.Changed {
		t.Fatal("expected the plan to report a change")
	}
}

func TestPlanSubnetsNoChangeKeepsRoutes(t *testing.T) {
	profile := Profile{SinglePeer: true, AllowedIPs: []string{"10.80.0.1/32", "10.0.0.0/8"}}
	plan, err := PlanSubnets(SubnetPlanInput{
		Profile:       profile,
		Required:      []string{"10.80.0.1/32"},
		Managed:       []string{"10.0.0.0/8"},
		Desired:       []string{"10.0.0.0/8"},
		CurrentShared: []string{"10.0.0.0/8"},
	})
	if err != nil {
		t.Fatalf("PlanSubnets: %v", err)
	}
	if plan.Changed {
		t.Fatalf("changed = true, routes = %v", plan.Routes)
	}
	if !slices.Equal(plan.Routes, profile.AllowedIPs) {
		t.Fatalf("routes = %v", plan.Routes)
	}
}

func TestPlanSubnetsFullTunnelIsLeftAlone(t *testing.T) {
	profile := Profile{SinglePeer: true, AllowedIPs: []string{"0.0.0.0/0"}}
	plan, err := PlanSubnets(SubnetPlanInput{
		Profile:       profile,
		Desired:       []string{"10.20.0.0/16"},
		CurrentShared: []string{"10.20.0.0/16"},
	})
	if err != nil {
		t.Fatalf("PlanSubnets: %v", err)
	}
	if !slices.Equal(plan.Routes, []string{"0.0.0.0/0"}) {
		t.Fatalf("routes = %v, want the full tunnel", plan.Routes)
	}
}

func TestServerRoutesUsesGatewayOrTunnelAddress(t *testing.T) {
	profile := testProfile()
	if got := ServerRoutes(profile, "10.90.0.1"); !slices.Equal(got, []string{"10.90.0.1/32", "10.80.0.1/32"}) {
		t.Fatalf("ServerRoutes = %v", got)
	}
	if got := ServerRoutes(profile, ""); !slices.Equal(got, []string{"10.80.0.1/32"}) {
		t.Fatalf("ServerRoutes = %v", got)
	}
}

func TestExitLabelAndStatus(t *testing.T) {
	alive := true
	stale := false
	current := true
	rows := []kaskad.Exit{
		{Name: "Helsinki", Country: "Finland", StatusFresh: stale, Alive: &alive},
		{Name: "Oslo", Country: "Norway", StatusFresh: true, Alive: &alive, Current: &current},
	}
	if got := ExitLabel(rows); got != "Oslo · Norway" {
		t.Fatalf("ExitLabel = %q", got)
	}
	if got := ExitStatus(rows[0]); got != "unknown" {
		t.Fatalf("status = %q", got)
	}
	if got := ExitStatus(rows[1]); got != "alive" {
		t.Fatalf("status = %q", got)
	}
}
