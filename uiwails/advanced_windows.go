//go:build windows

package uiwails

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"deepskaskad/windows/uiwails/dashboard"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
)

// tunnelDetails builds the Advanced detail card from the stored configuration
// and the latest cached traffic sample.
func tunnelDetails(name string, stored conf.Config, sample manager.TunnelTrafficSample, settings kaskad.Settings, isAdmin bool) *dashboard.TunnelDetails {
	primaryName := settings.MainTunnelName
	if settings.MainTunnelSource == "panel" ||
		(settings.MainTunnelSource != "local" && settings.Token != "" && settings.ExpiresAt > time.Now().Unix()) {
		primaryName = settings.OwnTunnelName
	}
	own := settings.OwnTunnelName != "" && strings.EqualFold(name, settings.OwnTunnelName)
	primary := strings.EqualFold(name, primaryName)
	details := &dashboard.TunnelDetails{
		Name:      name,
		Own:       own,
		Primary:   primary,
		CanDelete: isAdmin && !own,
		CanEdit:   isAdmin && !own,
	}
	for _, address := range stored.Interface.Addresses {
		details.Addresses = append(details.Addresses, address.String())
	}
	for _, server := range stored.Interface.DNS {
		details.DNS = append(details.DNS, server.String())
	}
	if len(stored.Peers) > 0 {
		details.Endpoint = endpointString(stored.Peers[0].Endpoint)
		for _, prefix := range stored.Peers[0].AllowedIPs {
			details.AllowedIPs = append(details.AllowedIPs, prefix.String())
		}
	}
	if sample.ProfileKey != "" {
		details.Handshake = sample.Handshake
		details.TxBytes, details.RxBytes = sample.TxBytes, sample.RxBytes
		details.Traffic = fmt.Sprintf("↑ %s  ↓ %s",
			dashboard.FormatBytes(details.TxBytes), dashboard.FormatBytes(details.RxBytes))
	}
	return details
}

func endpointString(endpoint conf.Endpoint) string {
	if endpoint.Host == "" {
		return ""
	}
	if endpoint.Port == 0 {
		return endpoint.Host
	}
	return net.JoinHostPort(endpoint.Host, strconv.Itoa(int(endpoint.Port)))
}
