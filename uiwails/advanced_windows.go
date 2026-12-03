//go:build windows

package uiwails

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"deepskaskad/windows/installer/app-vpn-driver"
	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"deepskaskad/windows/uiwails/dashboard"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
)

var trafficClockStart = time.Now()

// tunnelDetails builds the Advanced detail card from the stored and live
// configuration, mirroring the native Tunnels list.
func tunnelDetails(name string, state manager.TunnelState, stored conf.Config, live *conf.Config, settings kaskad.Settings, isAdmin bool) *dashboard.TunnelDetails {
	primaryName := settings.MainTunnelName
	if settings.MainTunnelSource == "panel" ||
		(settings.MainTunnelSource != "local" && settings.Token != "" && settings.ExpiresAt > time.Now().Unix()) {
		primaryName = settings.OwnTunnelName
	}
	own := settings.OwnTunnelName != "" && strings.EqualFold(name, settings.OwnTunnelName)
	primary := strings.EqualFold(name, primaryName)
	details := &dashboard.TunnelDetails{
		Name:       name,
		State:      stateToken(state),
		Own:        own,
		Primary:    primary,
		CanConnect: state == manager.TunnelStarted || state == manager.TunnelStopped,
		CanDelete:  isAdmin && !own,
		CanEdit:    isAdmin && !own,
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
	if live != nil && len(live.Peers) > 0 {
		if handshake := live.Peers[0].LastHandshakeTime; !handshake.IsEmpty() {
			details.Handshake = handshake.String()
		}
		for _, peer := range live.Peers {
			details.TxBytes += uint64(peer.TxBytes)
			details.RxBytes += uint64(peer.RxBytes)
		}
		details.Sample = &dashboard.TrafficSample{
			At:      time.Since(trafficClockStart).Milliseconds(),
			RxBytes: details.RxBytes,
			TxBytes: details.TxBytes,
		}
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

// driverStatusLocked builds the test-driver status. Reading the certificate
// stores is not free, so the answer is cached briefly; a running setup bypasses
// the cache to show the "Configuring…" notice.
func (host *dashboardHost) driverStatusLocked() dashboard.DriverStatus {
	if host.busy != "driver" && time.Since(host.driverChecked) < 15*time.Second {
		return host.driverStatus
	}

	status := appvpndriver.ReadStatus()
	installed := vpnOnlyAvailable()
	disabling := (status.DisablePending || host.driverDisablePending) && (!status.TestModeKnown || status.TestMode)
	enabling := (status.EnablePending || host.driverEnablePending) && (!status.TestModeKnown || !status.TestMode)

	view := dashboard.DriverStatus{
		SecureBoot:      status.SecureBoot,
		DriverInstalled: installed,
		Ready:           status.TestMode && status.CertificateInstalled,
	}
	switch {
	case status.CertificateInstalled:
		view.Certificate = "installed"
	case status.CertificatePresent:
		view.Certificate = "partial"
	case status.CertificateKnown:
		view.Certificate = "missing"
	default:
		view.Certificate = "unknown"
	}
	switch {
	case disabling:
		view.TestMode = "willDisable"
	case enabling:
		view.TestMode = "willEnable"
	case status.TestMode:
		view.TestMode = "active"
	case status.TestModeKnown:
		view.TestMode = "off"
	default:
		view.TestMode = "unknown"
	}

	blocked := status.SecureBoot && !status.TestMode
	view.CanSetup = host.isAdmin && installed && !blocked && !view.Ready && !disabling &&
		!(enabling && status.CertificateInstalled) && host.busy == ""
	view.CanRollback = host.isAdmin && host.busy == "" &&
		(status.CertificatePresent || enabling || (status.TestMode && !disabling))
	switch {
	case host.busy == "driver":
		view.Notice = ktext("Configuring…", "Выполняется настройка…")
	case enabling || disabling:
		view.Notice = ktext("Restart Windows to apply the change.",
			"Перезагрузите Windows, чтобы применить настройку.")
	case !installed:
		view.Notice = ktext("The test driver is missing from this installation.",
			"Тестовый драйвер отсутствует в этой установке.")
	case blocked:
		view.Notice = ktext("Secure Boot blocks Windows test mode.",
			"Безопасная загрузка (Secure Boot) блокирует тестовый режим Windows.")
	case view.Ready:
		view.Notice = ""
	case !host.isAdmin:
		view.Notice = ktext("An administrator account is required to configure the test driver.",
			"Настроить тестовый драйвер можно из учётной записи администратора.")
	default:
		view.Notice = ktext("Setup requires administrator rights and may require restarting Windows.",
			"Для настройки нужны права администратора. Может потребоваться перезагрузка Windows.")
	}

	host.driverStatus = view
	host.driverChecked = time.Now()
	return view
}
