package dashboard

import (
	"errors"
	"slices"
	"testing"

	"deepskaskad/windows/kaskad"
)

// The sync check must not light up Apply when the local config carries the
// same routes in another order, unmasked or with whitespace.
func TestCanonicalRoutesIgnoresOrderMaskAndSpace(t *testing.T) {
	a, ok := CanonicalRoutes([]string{"192.168.0.0/24", "10.8.1.5/16", " 10.0.0.1/32 "})
	if !ok {
		t.Fatal("valid prefixes rejected")
	}
	b, ok := CanonicalRoutes([]string{"10.8.0.0/16", "10.0.0.1/32", "192.168.0.0/24"})
	if !ok {
		t.Fatal("valid prefixes rejected")
	}
	if !slices.Equal(a, b) {
		t.Fatalf("same set compares differently: %v vs %v", a, b)
	}
}

func TestCanonicalRoutesDetectsRealDifference(t *testing.T) {
	a, _ := CanonicalRoutes([]string{"10.8.0.0/16", "192.168.0.0/24"})
	b, _ := CanonicalRoutes([]string{"10.8.0.0/16", "192.168.1.0/24"})
	if slices.Equal(a, b) {
		t.Fatalf("different sets compare equal: %v", a)
	}
	if _, ok := CanonicalRoutes([]string{"not-a-prefix"}); ok {
		t.Fatal("invalid prefix accepted")
	}
}

// Mirrors subnetsNeedSyncLocked: config order must not fake a pending sync.
func TestReconciledRoutesMatchConfigOrder(t *testing.T) {
	current := []string{"192.168.0.0/24", "10.8.0.1/32", "10.8.0.0/16"}
	desired := []string{"10.8.0.0/16", "192.168.0.0/24"}
	expected, _, err := kaskad.ReconcileSubnetRoutes(current, nil, nil, desired)
	if err != nil {
		t.Fatal(err)
	}
	currentRoutes, ok := CanonicalRoutes(current)
	if !ok {
		t.Fatal("valid current routes rejected")
	}
	expectedRoutes, ok := CanonicalRoutes(expected)
	if !ok {
		t.Fatal("valid expected routes rejected")
	}
	if !slices.Equal(currentRoutes, expectedRoutes) {
		t.Fatalf("in-sync routes compare differently: %v vs %v", currentRoutes, expectedRoutes)
	}
}

func TestSubnetApplyOutcomeRetriesReconnectWithoutRewriting(t *testing.T) {
	failure := errors.New("vpn did not start")
	for _, tc := range []struct {
		name                      string
		planChanged, reconnect    bool
		saved                     bool
		err                       error
		pending, reconnectPending bool
	}{
		{"saved reconnect failed", true, true, true, failure, false, true},
		{"local save failed", true, true, false, failure, true, false},
		{"no plan change reconnect failed", false, true, false, failure, true, true},
		{"settings save failed", false, false, false, failure, true, false},
		{"success", true, true, true, nil, false, false},
		{"server only success", false, false, false, nil, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pending, reconnectPending := SubnetApplyOutcome(tc.planChanged, tc.reconnect, tc.saved, tc.err)
			if pending != tc.pending || reconnectPending != tc.reconnectPending {
				t.Fatalf("outcome = (%v, %v), want (%v, %v)", pending, reconnectPending, tc.pending, tc.reconnectPending)
			}
		})
	}
}
