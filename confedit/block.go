package confedit

import (
	"net/netip"
)

// Prefix is one AllowedIPs entry in a form both interfaces can use.
type Prefix struct {
	Address string
	Bits    int
}

// BlockState describes whether a profile blocks traffic that does not enter
// the tunnel, as shown by the native "Block untunneled traffic" checkbox.
type BlockState int

const (
	// BlockUnknown means the profile cannot express the choice (no single
	// peer, table off, or no full-tunnel route form).
	BlockUnknown BlockState = iota
	// Blocking means AllowedIPs contains 0.0.0.0/0 or ::/0.
	Blocking
	// NotBlocking means AllowedIPs contains the 0.0.0.0/1 + 128.0.0.0/1
	// and/or ::/1 + 8000::/1 pairs instead of the default route.
	NotBlocking
)

var (
	routeV4 = Prefix{"0.0.0.0", 0}
	routeV6 = Prefix{"::", 0}
	halfV4a = Prefix{"0.0.0.0", 1}
	halfV4b = Prefix{"128.0.0.0", 1}
	halfV6a = Prefix{"::", 1}
	halfV6b = Prefix{"8000::", 1}
)

func equalPrefix(value Prefix, want Prefix) bool {
	if value.Bits != want.Bits {
		return false
	}
	address, err := netip.ParseAddr(value.Address)
	if err != nil {
		return false
	}
	return address.String() == want.Address
}

// State inspects the effective AllowedIPs list.
func State(prefixes []Prefix, singlePeer, tableOff bool) BlockState {
	if !singlePeer || tableOff {
		return BlockUnknown
	}
	var seen00v4, seen00v6, seen01v4, seen1281v4, seen01v6, seen80001v6 bool
	for _, prefix := range prefixes {
		switch {
		case equalPrefix(prefix, routeV4):
			seen00v4 = true
		case equalPrefix(prefix, routeV6):
			seen00v6 = true
		case equalPrefix(prefix, halfV4a):
			seen01v4 = true
		case equalPrefix(prefix, halfV4b):
			seen1281v4 = true
		case equalPrefix(prefix, halfV6a):
			seen01v6 = true
		case equalPrefix(prefix, halfV6b):
			seen80001v6 = true
		}
	}
	if seen00v4 || seen00v6 {
		return Blocking
	}
	if (seen01v4 && seen1281v4) || (seen01v6 && seen80001v6) {
		return NotBlocking
	}
	return BlockUnknown
}

// SetBlock rewrites AllowedIPs between the default-route and the split /1
// pair representation, preserving every other prefix. It reports false when
// the profile cannot express the choice, matching the native checkbox, which
// is hidden in that case.
func SetBlock(prefixes []Prefix, block bool) ([]Prefix, bool) {
	kept := make([]Prefix, 0, len(prefixes)+2)
	if block {
		var foundV401, foundV41281, foundV600001, foundV680001 bool
		for _, prefix := range prefixes {
			switch {
			case equalPrefix(prefix, halfV6a):
				foundV600001 = true
			case equalPrefix(prefix, halfV6b):
				foundV680001 = true
			case equalPrefix(prefix, halfV4a):
				foundV401 = true
			case equalPrefix(prefix, halfV4b):
				foundV41281 = true
			default:
				kept = append(kept, prefix)
			}
		}
		if !((foundV401 && foundV41281) || (foundV600001 && foundV680001)) {
			return nil, false
		}
		if foundV401 && foundV41281 {
			kept = append(kept, routeV4)
		} else if foundV401 {
			kept = append(kept, halfV4a)
		} else if foundV41281 {
			kept = append(kept, halfV4b)
		}
		if foundV600001 && foundV680001 {
			kept = append(kept, routeV6)
		} else if foundV600001 {
			kept = append(kept, halfV6a)
		} else if foundV680001 {
			kept = append(kept, halfV6b)
		}
		return kept, true
	}

	var foundV400, foundV600000 bool
	for _, prefix := range prefixes {
		switch {
		case equalPrefix(prefix, routeV6):
			foundV600000 = true
		case equalPrefix(prefix, routeV4):
			foundV400 = true
		default:
			kept = append(kept, prefix)
		}
	}
	if !(foundV400 || foundV600000) {
		return nil, false
	}
	if foundV400 {
		kept = append(kept, halfV4a, halfV4b)
	}
	if foundV600000 {
		kept = append(kept, halfV6a, halfV6b)
	}
	return kept, true
}
