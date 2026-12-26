package dashboard

import (
	"net/netip"
	"slices"
	"strings"

	"deepskaskad/windows/kaskad"
)

// SubnetPlanInput describes a subnet apply. Desired and CurrentShared must be
// normalized with the same rules the manager uses
// (conf.NormalizeSharedSubnets): the host does that, keeping the single
// implementation of shared-subnet normalization.
type SubnetPlanInput struct {
	Profile       Profile
	Required      []string
	Managed       []string
	Desired       []string
	CurrentShared []string
}

// SubnetPlan is the new AllowedIPs list and the subnet prefixes the client now
// owns on this profile.
type SubnetPlan struct {
	Routes  []string
	Owned   []string
	Changed bool
}

// CanonicalRoutes returns the masked, sorted and deduplicated form of values
// so independently produced route lists compare by set, not by text or order.
// It reports false when any entry is not a valid prefix.
func CanonicalRoutes(values []string) ([]string, bool) {
	out := make([]string, 0, len(values))
	for _, value := range values {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(value))
		if err != nil {
			return nil, false
		}
		out = append(out, prefix.Masked().String())
	}
	slices.Sort(out)
	return slices.Compact(out), true
}

// PlanSubnets mirrors the native subnet apply: owned prefixes are removed, the
// addresses the tunnel needs are kept, and the desired prefixes are added.
func PlanSubnets(input SubnetPlanInput) (SubnetPlan, error) {
	before := input.Profile.AllowedRoutes()
	routes, owned, err := kaskad.ReconcileSubnetRoutes(before, input.Managed, input.Required, input.Desired)
	if err != nil {
		return SubnetPlan{}, err
	}
	return SubnetPlan{
		Routes:  routes,
		Owned:   owned,
		Changed: !slices.Equal(before, routes) || !slices.Equal(input.CurrentShared, input.Desired),
	}, nil
}

// SubnetApplyOutcome decides which follow-up work remains after a subnet apply.
// A saved local change whose reconnect failed only needs the connection
// resumed; a failed local save needs the full local apply retried.
func SubnetApplyOutcome(planChanged, reconnect, saved bool, localErr error) (pending, reconnectPending bool) {
	if localErr == nil {
		return false, false
	}
	pending = !saved
	reconnectPending = reconnect && (!planChanged || saved)
	return pending, reconnectPending
}
