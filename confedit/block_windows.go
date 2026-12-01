//go:build windows

package confedit

import (
	"net"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
)

// UntunneledBlockState inspects a parsed profile.
func UntunneledBlockState(cfg conf.Config) BlockState {
	if len(cfg.Peers) != 1 {
		return BlockUnknown
	}
	prefixes := make([]Prefix, 0, len(cfg.Peers[0].AllowedIPs))
	for _, allowed := range cfg.Peers[0].AllowedIPs {
		prefixes = append(prefixes, Prefix{Address: allowed.IP.String(), Bits: int(allowed.Cidr)})
	}
	return State(prefixes, true, cfg.Interface.TableOff)
}

// SetUntunneledBlock applies the choice to a parsed profile.
func SetUntunneledBlock(cfg *conf.Config, block bool) bool {
	if len(cfg.Peers) != 1 {
		return false
	}
	prefixes := make([]Prefix, 0, len(cfg.Peers[0].AllowedIPs))
	for _, allowed := range cfg.Peers[0].AllowedIPs {
		prefixes = append(prefixes, Prefix{Address: allowed.IP.String(), Bits: int(allowed.Cidr)})
	}
	updated, ok := SetBlock(prefixes, block)
	if !ok {
		return false
	}
	allowed := make([]conf.IPCidr, 0, len(updated))
	for _, prefix := range updated {
		address := net.ParseIP(prefix.Address)
		if address == nil {
			return false
		}
		allowed = append(allowed, conf.IPCidr{IP: address, Cidr: uint8(prefix.Bits)})
	}
	cfg.Peers[0].AllowedIPs = allowed
	return true
}
