package dashboard

import (
	"errors"
	"slices"
	"strings"

	"deepskaskad/windows/kaskad"
)

// RouteIconIDs are the icon identifiers the custom route editor offers. They
// are stored in the local settings and drawn by the frontend.
var RouteIconIDs = []string{"globe", "shield", "cloud", "chat", "lock", "route"}

// DefaultRouteIcon is used when a route has no icon or an unknown one.
const DefaultRouteIcon = "route"

var (
	// ErrRouteName reports a custom route without a name.
	ErrRouteName = errors.New("enter a name for the route")
	// ErrRoutePrefixes reports a custom route without usable prefixes.
	ErrRoutePrefixes = errors.New("enter at least one IP prefix")
)

// CopySelection clones a route selection and sorts the preset lists, matching
// the order the native interface keeps.
func CopySelection(selection kaskad.RouteSelection) kaskad.RouteSelection {
	selection.Presets = slices.Clone(selection.Presets)
	slices.Sort(selection.Presets)
	selection.DisabledPresets = slices.Clone(selection.DisabledPresets)
	slices.Sort(selection.DisabledPresets)
	selection.HiddenPresets = slices.Clone(selection.HiddenPresets)
	slices.Sort(selection.HiddenPresets)
	selection.Custom = slices.Clone(selection.Custom)
	for index := range selection.Custom {
		selection.Custom[index].CIDRs = slices.Clone(selection.Custom[index].CIDRs)
	}
	return selection
}

// SameSelection reports whether two selections describe the same routes.
func SameSelection(a, b kaskad.RouteSelection) bool {
	return a.Split == b.Split && slices.Equal(a.Presets, b.Presets) &&
		slices.Equal(a.DisabledPresets, b.DisabledPresets) &&
		slices.Equal(a.HiddenPresets, b.HiddenPresets) &&
		slices.EqualFunc(a.Custom, b.Custom, func(x, y kaskad.NamedRoute) bool {
			return x.Name == y.Name && x.Icon == y.Icon && x.Disabled == y.Disabled &&
				x.ShareApps == y.ShareApps && slices.Equal(x.CIDRs, y.CIDRs)
		})
}

// RouteDraft keeps the applied selection and the pending edits apart, so a
// rejected apply never loses the switches the user already moved.
type RouteDraft struct {
	Saved kaskad.RouteSelection
	Draft kaskad.RouteSelection
	have  bool
}

// Reset replaces both the baseline and the draft.
func (draft *RouteDraft) Reset(baseline kaskad.RouteSelection) {
	draft.Saved = CopySelection(baseline)
	draft.Draft = CopySelection(baseline)
	draft.have = true
}

// Loaded reports whether a baseline has been established yet.
func (draft RouteDraft) Loaded() bool { return draft.have }

// Dirty reports whether the draft differs from the applied selection.
func (draft RouteDraft) Dirty() bool { return draft.have && !SameSelection(draft.Saved, draft.Draft) }

// Commit makes the draft the new baseline.
func (draft *RouteDraft) Commit() {
	draft.Saved = CopySelection(draft.Draft)
	draft.have = true
}

// ToggleSplit switches between the full tunnel and selected routes.
func (draft *RouteDraft) ToggleSplit() { draft.Draft.Split = !draft.Draft.Split }

// TogglePreset turns one preset on or off, keeping unavailable ids visible.
func (draft *RouteDraft) TogglePreset(id string) {
	draft.Draft.TogglePreset(id)
	slices.Sort(draft.Draft.Presets)
	slices.Sort(draft.Draft.DisabledPresets)
}

// ToggleCustom flips the switch of one custom route group.
func (draft *RouteDraft) ToggleCustom(index int) {
	if index >= 0 && index < len(draft.Draft.Custom) {
		draft.Draft.Custom[index].Disabled = !draft.Draft.Custom[index].Disabled
	}
}

// AddCustom appends a validated custom route group.
func (draft *RouteDraft) AddCustom(route kaskad.NamedRoute) {
	draft.Draft.Custom = append(draft.Draft.Custom, route)
}

// ReplaceCustom updates one custom route group.
func (draft *RouteDraft) ReplaceCustom(index int, route kaskad.NamedRoute) {
	if index >= 0 && index < len(draft.Draft.Custom) {
		draft.Draft.Custom[index] = route
	}
}

// RemoveCustom deletes one custom route group.
func (draft *RouteDraft) RemoveCustom(index int) {
	if index >= 0 && index < len(draft.Draft.Custom) {
		draft.Draft.Custom = append(draft.Draft.Custom[:index], draft.Draft.Custom[index+1:]...)
	}
}

// CustomRouteInput is what the HTML editor sends for a custom route.
type CustomRouteInput struct {
	Name      string `json:"name"`
	Icon      string `json:"icon"`
	Prefixes  string `json:"prefixes"`
	Disabled  bool   `json:"disabled"`
	ShareApps bool   `json:"shareApps"`
}

// BuildCustomRoute validates and normalizes the editor fields.
func BuildCustomRoute(input CustomRouteInput) (kaskad.NamedRoute, error) {
	name := CleanText(input.Name)
	if name == "" {
		return kaskad.NamedRoute{}, ErrRouteName
	}
	cidrs, err := kaskad.ParseCIDRList(input.Prefixes)
	if err != nil {
		return kaskad.NamedRoute{}, err
	}
	if len(cidrs) == 0 {
		return kaskad.NamedRoute{}, ErrRoutePrefixes
	}
	icon := strings.TrimSpace(input.Icon)
	if !slices.Contains(RouteIconIDs, icon) {
		icon = DefaultRouteIcon
	}
	return kaskad.NamedRoute{
		Name:      name,
		Icon:      icon,
		Disabled:  input.Disabled,
		ShareApps: input.ShareApps,
		CIDRs:     cidrs,
	}, nil
}

// RoutePlanInput describes everything the route apply needs. PanelSubnets are
// the panel's enabled subnet prefixes when the panel is reachable, otherwise
// the profile's saved shared subnet list. They are merged into AllowedIPs so
// the panel subnets stay reachable in split mode.
type RoutePlanInput struct {
	Profile        Profile
	Selection      kaskad.RouteSelection
	Presets        []kaskad.RoutePreset
	StoredOriginal []string
	PanelSubnets   []string
	Gateway        string
}

// RoutePlan is the exact set of values the manager call needs.
type RoutePlan struct {
	// Routes replaces the peer's AllowedIPs.
	Routes []string
	// LocalShared are custom groups marked "Available to all apps"; they are
	// stored separately from AllowedIPs so app routing can use them.
	LocalShared []string
	// OriginalRoutes is stored so leaving split mode can restore the
	// profile's first route list.
	OriginalRoutes []string
	// SubnetOwned are the panel subnet prefixes added by this apply. They
	// let a later subnet apply remove exactly what this client added.
	SubnetOwned []string
}

// PlanRoutes mirrors the native applyRouteSelection maths with portable
// inputs. It returns kaskad.ErrNoRoutes when a split selection would send
// nothing through the tunnel.
func PlanRoutes(input RoutePlanInput) (RoutePlan, error) {
	var plan RoutePlan

	localShared, err := input.Selection.SharedAppRoutes()
	if err != nil {
		return RoutePlan{}, err
	}
	plan.LocalShared = localShared

	plan.OriginalRoutes = kaskad.OriginalRoutes(input.StoredOriginal, input.Profile.AllowedRoutes())
	if len(plan.OriginalRoutes) == 0 {
		plan.OriginalRoutes = []string{"0.0.0.0/0"}
	}
	plan.Routes = slices.Clone(plan.OriginalRoutes)

	if !input.Selection.Split {
		if len(localShared) > 0 {
			plan.Routes, _, err = kaskad.ReconcileSubnetRoutes(plan.Routes, nil, nil, localShared)
			if err != nil {
				return RoutePlan{}, err
			}
		}
		return plan, nil
	}

	subnets := slices.Clone(input.PanelSubnets)
	selected, selectErr := input.Selection.AllowedIPs(input.Presets)
	if selectErr != nil && !errors.Is(selectErr, kaskad.ErrNoRoutes) {
		return RoutePlan{}, selectErr
	}
	required := ServerRoutes(input.Profile, input.Gateway)
	if len(selected) == 0 && len(subnets) == 0 {
		return RoutePlan{}, kaskad.ErrNoRoutes
	}
	routes, err := kaskad.NormalizeCIDRs(append(selected, required...))
	if err != nil {
		return RoutePlan{}, err
	}
	routes, subnetOwned, err := kaskad.ReconcileSubnetRoutes(routes, nil, nil, subnets)
	if err != nil {
		return RoutePlan{}, err
	}
	plan.SubnetOwned = subnetOwned
	if len(localShared) > 0 {
		routes, _, err = kaskad.ReconcileSubnetRoutes(routes, nil, nil, localShared)
		if err != nil {
			return RoutePlan{}, err
		}
	}
	plan.Routes = routes
	return plan, nil
}
