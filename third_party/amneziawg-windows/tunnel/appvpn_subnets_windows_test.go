package tunnel

import "testing"

func TestAppVPNSharedSubnetRoute(t *testing.T) {
	route, err := appVPNSharedSubnetRoute("10.204.0.8/24")
	if err != nil {
		t.Fatal(err)
	}
	if got := route.Destination.String(); got != "10.204.0.0/24" {
		t.Fatalf("route = %s", got)
	}
	if route.Metric != 0 || !route.NextHop.IsUnspecified() {
		t.Fatalf("unexpected route: %+v", route)
	}
	for _, invalid := range []string{"0.0.0.0/0", "fd00::/64", "invalid"} {
		if _, err := appVPNSharedSubnetRoute(invalid); err == nil {
			t.Fatalf("accepted route %q", invalid)
		}
	}
}
