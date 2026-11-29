package kaskad

import (
	"slices"
	"testing"
)

func TestSubnetRoutesPreserveUnownedAndOverlapping(t *testing.T) {
	current := []string{"192.0.2.0/24", "198.51.100.0/24", "2001:db8::/32"}
	got, owned, err := ReconcileSubnetRoutes(current, []string{"198.51.100.0/24"},
		[]string{"198.51.100.128/25"}, []string{"192.0.2.128/25", "203.0.113.0/24"})
	want := []string{"192.0.2.0/24", "2001:db8::/32", "198.51.100.128/25", "203.0.113.0/24"}
	if err != nil || !slices.Equal(got, want) || !slices.Equal(owned, []string{"203.0.113.0/24"}) {
		t.Fatalf("got %v owned %v err %v", got, owned, err)
	}
	got, owned, err = ReconcileSubnetRoutes([]string{"0.0.0.0/0", "::/0"}, nil, nil, []string{"203.0.113.0/24"})
	if err != nil || !slices.Equal(got, []string{"0.0.0.0/0", "::/0"}) || len(owned) != 0 {
		t.Fatalf("full tunnel must stay untouched: %v %v %v", got, owned, err)
	}
}

func TestSubnetPrefixesRejectInvalidAndIgnoreDisabled(t *testing.T) {
	rows := []Subnet{{Name: "office", Enabled: true, Routes: "192.0.2.0/24, 198.51.100.1"},
		{Name: "off", Routes: "invalid"}}
	got, err := SubnetPrefixes(rows)
	if err != nil || !slices.Equal(got, []string{"192.0.2.0/24", "198.51.100.1/32"}) {
		t.Fatalf("got %v %v", got, err)
	}
	rows[1].Enabled = true
	if _, err := SubnetPrefixes(rows); err == nil {
		t.Fatal("invalid enabled subnet must not be applied")
	}
}
