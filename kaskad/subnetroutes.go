package kaskad

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// SubnetPrefixes parses the panel's enabled subnet routes without merging them
// into unrelated local routes.
func SubnetPrefixes(rows []Subnet) ([]string, error) {
	var prefixes []string
	for _, row := range rows {
		if !row.Enabled {
			continue
		}
		values, err := ParseCIDRList(row.Routes)
		if err != nil || len(values) == 0 {
			return nil, fmt.Errorf("invalid routes for subnet %q", row.Name)
		}
		prefixes = append(prefixes, values...)
	}
	slices.Sort(prefixes)
	return slices.Compact(prefixes), nil
}

// ReconcileSubnetRoutes removes only exact entries previously added by the
// client. Existing broad, overlapping or otherwise unowned routes are retained.
func ReconcileSubnetRoutes(current, managed, required, desired []string) ([]string, []string, error) {
	if RoutesAreFull(current) {
		return slices.Clone(current), nil, nil
	}
	canonical := func(value string) (string, error) {
		p, err := netip.ParsePrefix(strings.TrimSpace(value))
		if err != nil {
			return "", err
		}
		return p.Masked().String(), nil
	}
	protected := make(map[string]bool)
	for _, value := range required {
		prefix, err := canonical(value)
		if err != nil {
			return nil, nil, err
		}
		protected[prefix] = true
	}
	owned := make(map[string]bool)
	for _, value := range managed {
		prefix, err := canonical(value)
		if err != nil {
			return nil, nil, err
		}
		owned[prefix] = true
	}
	var result, added []string
	for _, value := range current {
		prefix, err := canonical(value)
		if err != nil {
			return nil, nil, err
		}
		if !owned[prefix] || protected[prefix] {
			result = append(result, prefix)
		}
	}
	for _, value := range required {
		prefix, _ := canonical(value)
		p, _ := netip.ParsePrefix(prefix)
		covered := false
		for _, existing := range result {
			other, _ := netip.ParsePrefix(existing)
			if other.Addr().BitLen() == p.Addr().BitLen() && other.Bits() <= p.Bits() && other.Contains(p.Addr()) {
				covered = true
				break
			}
		}
		if !covered {
			result = append(result, prefix)
		}
	}
	for _, value := range desired {
		prefix, err := canonical(value)
		if err != nil {
			return nil, nil, err
		}
		p, err := netip.ParsePrefix(prefix)
		if err != nil || !p.Addr().Is4() || p.Bits() == 0 {
			return nil, nil, fmt.Errorf("invalid subnet prefix %q", value)
		}
		covered := false
		for _, existing := range result {
			other, _ := netip.ParsePrefix(existing)
			if other.Addr().BitLen() == p.Addr().BitLen() && other.Bits() <= p.Bits() && other.Contains(p.Addr()) {
				covered = true
				break
			}
		}
		if !covered {
			result = append(result, prefix)
			added = append(added, prefix)
		}
	}
	if len(result) > MaxRoutePrefixes {
		return nil, nil, fmt.Errorf("more than %d route prefixes", MaxRoutePrefixes)
	}
	return result, added, nil
}
