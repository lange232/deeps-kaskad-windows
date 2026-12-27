//go:build windows

package uiwails

import (
	"net/http"
	"time"

	"deepskaskad/windows/installer/app-vpn-driver"
	"deepskaskad/windows/manager"
	"deepskaskad/windows/uiwails/dashboard"
)

func (host *dashboardHost) handleDriverRefresh(w http.ResponseWriter, r *http.Request) {
	if !decodeBody(w, r, nil) {
		return
	}
	host.mu.Lock()
	host.driverGeneration++
	host.driverChecked = time.Time{}
	host.mu.Unlock()
	writeState(w, host)
}

func (host *dashboardHost) handleDriverSetup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enable bool `json:"enable"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.refreshDriverStatus()
	host.mu.Lock()
	host.advancedNotice = nil
	if body.Enable || host.busy != "" || !host.driverStatus.CanRollback {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	host.mu.Unlock()

	title := ktext("Undo test driver setup", "Отменить настройку тестового драйвера")
	message := ktext(
		"Remove the DEEPS KASKAD test certificate and disable Windows test mode? Other test-signed drivers may stop working after you restart Windows.",
		"Удалить тестовый сертификат DEEPS KASKAD и выключить тестовый режим Windows? Другие драйверы с тестовой подписью могут перестать работать после перезагрузки.")
	if !host.confirm(title, message, ktext("Continue", "Продолжить"), ktext("Cancel", "Отмена")) {
		writeState(w, host)
		return
	}

	host.mu.Lock()
	if host.busy != "" {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	host.busy = opDriver
	host.mu.Unlock()

	go func() {
		restart, err := manager.IPCClientTestDriverSetup(false)
		host.mu.Lock()
		host.busy = ""
		host.driverGeneration++
		host.driverChecked = time.Time{}
		if restart {
			host.driverDisablePending = true
		}
		host.mu.Unlock()

		if err != nil {
			host.setAdvancedNotice(dashboard.MessageWarning, err.Error())
		}
	}()
	writeState(w, host)
}

// Serialize certificate store reads separately from dashboard updates.
func (host *dashboardHost) refreshDriverStatus() {
	host.driverReadMu.Lock()
	defer host.driverReadMu.Unlock()
	host.mu.Lock()
	if host.busy != opDriver && time.Since(host.driverChecked) < 15*time.Second {
		host.mu.Unlock()
		return
	}
	generation := host.driverGeneration
	host.mu.Unlock()
	status := appvpndriver.ReadStatus()
	host.mu.Lock()
	defer host.mu.Unlock()
	if host.driverGeneration != generation {
		return
	}
	host.driverStatus = host.buildDriverStatusLocked(status)
	host.driverChecked = time.Now()
}

func (host *dashboardHost) buildDriverStatusLocked(status appvpndriver.Status) dashboard.DriverStatus {
	disabling := (status.DisablePending || host.driverDisablePending) && (!status.TestModeKnown || status.TestMode)
	enabling := status.EnablePending && (!status.TestModeKnown || !status.TestMode)

	view := dashboard.DriverStatus{
		SecureBoot: status.SecureBoot,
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

	legacySetup := status.CertificatePresent || status.EnablePending
	view.CanRollback = host.isAdmin && host.busy == "" && legacySetup
	switch {
	case host.busy == opDriver:
		view.Notice = ktext("Configuring…", "Выполняется настройка…")
	case disabling:
		view.Notice = ktext("Restart Windows to apply the change.",
			"Перезагрузите Windows, чтобы применить настройку.")
	case legacySetup && !host.isAdmin:
		view.Notice = ktext("Administrator rights are required to undo the old setup.",
			"Для отмены прежней настройки нужны права администратора.")
	}

	return view
}
