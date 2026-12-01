package dashboard

import (
	"slices"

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
