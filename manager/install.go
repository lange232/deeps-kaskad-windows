/* SPDX-License-Identifier: MIT
 *
 * Copyright (C) 2019-2022 WireGuard LLC. All Rights Reserved.
 */

package manager

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"deepskaskad/windows/version"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
	"github.com/amnezia-vpn/amneziawg-windows/v3/services"
)

var (
	serviceManagerMu     sync.Mutex
	cachedServiceManager *mgr.Mgr
)

// serviceManager shares one SCM connection between install, service tracking
// and IPC goroutines. Connect happens under the lock so a burst of callers
// cannot open and leak several connections.
func serviceManager() (*mgr.Mgr, error) {
	serviceManagerMu.Lock()
	defer serviceManagerMu.Unlock()
	if cachedServiceManager != nil {
		return cachedServiceManager, nil
	}
	m, err := mgr.Connect()
	if err != nil {
		return nil, err
	}
	cachedServiceManager = m
	return m, nil
}

// closeServiceManager releases the cached SCM connection when the manager
// service stops. A caller arriving afterwards reconnects instead of using a
// closed handle.
func closeServiceManager() {
	serviceManagerMu.Lock()
	defer serviceManagerMu.Unlock()
	if cachedServiceManager == nil {
		return
	}
	cachedServiceManager.Disconnect()
	cachedServiceManager = nil
}

var (
	ErrManagerAlreadyRunning = errors.New("Manager already installed and running")
	ErrServiceStopTimeout    = errors.New("timed out waiting for the service to stop")
)

const (
	managerServiceName              = "DEEPSKASKADManager"
	legacyKaskadTunnelServicePrefix = "AmneziaWGTunnel$"
)

func InstallManager() error {
	m, err := serviceManager()
	if err != nil {
		return err
	}
	path, err := os.Executable()
	if err != nil {
		return err
	}

	serviceName := managerServiceName
	service, err := m.OpenService(serviceName)
	if err == nil {
		status, err := service.Query()
		if err != nil {
			service.Close()
			return err
		}
		if status.State != svc.Stopped {
			service.Close()
			if status.State == svc.StartPending {
				// Another process has already started the manager.
				return nil
			}
			return ErrManagerAlreadyRunning
		}
		err = service.Delete()
		service.Close()
		if err != nil {
			return err
		}
	}
	if err == nil || err == windows.ERROR_SERVICE_MARKED_FOR_DELETE {
		if err := waitForServiceRemoval(m, serviceName); err != nil {
			return err
		}
	} else if err != windows.ERROR_SERVICE_DOES_NOT_EXIST {
		return err
	}

	service, err = m.CreateService(serviceName, path, managerServiceConfig(), "/managerservice")
	if err != nil {
		return err
	}
	err = service.Start()
	return errors.Join(err, service.Close())
}

func managerServiceConfig() mgr.Config {
	return mgr.Config{
		ServiceType:  windows.SERVICE_WIN32_OWN_PROCESS,
		StartType:    mgr.StartAutomatic,
		ErrorControl: mgr.ErrorNormal,
		DisplayName:  version.ProductName + " Manager",
	}
}

func UninstallManager() error {
	m, err := serviceManager()
	if err != nil {
		return err
	}
	serviceName := managerServiceName
	service, err := m.OpenService(serviceName)
	if err != nil {
		return err
	}
	service.Control(svc.Stop)
	err = service.Delete()
	err2 := service.Close()
	if err != nil {
		return err
	}
	return err2
}

func InstallTunnel(configPath string) error {
	m, err := serviceManager()
	if err != nil {
		return err
	}
	path, err := os.Executable()
	if err != nil {
		return err
	}

	name, err := conf.NameFromPath(configPath)
	if err != nil {
		return err
	}

	serviceName, err := services.ServiceNameOfTunnel(name)
	if err != nil {
		return err
	}
	service, err := m.OpenService(serviceName)
	if err == nil {
		status, err := service.Query()
		if err != nil && err != windows.ERROR_SERVICE_MARKED_FOR_DELETE {
			service.Close()
			return err
		}
		if status.State != svc.Stopped && err != windows.ERROR_SERVICE_MARKED_FOR_DELETE {
			service.Close()
			return errors.New("Tunnel already installed and running")
		}
		err = service.Delete()
		service.Close()
		if err != nil && err != windows.ERROR_SERVICE_MARKED_FOR_DELETE {
			return err
		}
	}
	if err == nil || err == windows.ERROR_SERVICE_MARKED_FOR_DELETE {
		if err := waitForServiceRemoval(m, serviceName); err != nil {
			return err
		}
	} else if err != windows.ERROR_SERVICE_DOES_NOT_EXIST {
		return err
	}

	config := mgr.Config{
		ServiceType:  windows.SERVICE_WIN32_OWN_PROCESS,
		StartType:    mgr.StartAutomatic,
		ErrorControl: mgr.ErrorNormal,
		Dependencies: []string{"Nsi", "TcpIp", "BFE"},
		DisplayName:  version.ProductName + " Tunnel: " + name,
		SidType:      windows.SERVICE_SID_TYPE_UNRESTRICTED,
	}
	service, err = m.CreateService(serviceName, path, config, "/tunnelservice", configPath)
	if err != nil {
		return err
	}

	err = service.Start()
	startTunnelTracker(name, service)
	return err
}

func UninstallTunnel(name string) error {
	m, err := serviceManager()
	if err != nil {
		return err
	}
	serviceName, err := services.ServiceNameOfTunnel(name)
	if err != nil {
		return err
	}
	service, err := m.OpenService(serviceName)
	if err != nil {
		return err
	}
	if _, err = service.Control(svc.Stop); err != nil && err != windows.ERROR_SERVICE_NOT_ACTIVE {
		service.Close()
		return err
	}
	err = service.Delete()
	err2 := service.Close()
	if err != nil && err != windows.ERROR_SERVICE_MARKED_FOR_DELETE {
		return err
	}
	return err2
}

func waitForServiceRemoval(m *mgr.Mgr, name string) error {
	return waitForServiceRemovalUntil(m, name, time.Now().Add(35*time.Second))
}

func waitForServiceRemovalUntil(m *mgr.Mgr, name string, deadline time.Time) error {
	for {
		service, err := m.OpenService(name)
		switch err {
		case nil:
			service.Close()
		case windows.ERROR_SERVICE_MARKED_FOR_DELETE:
			// There is no handle to close while SCM is deleting the service.
		case windows.ERROR_SERVICE_DOES_NOT_EXIST:
			return nil
		default:
			return err
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return ErrServiceStopTimeout
		}
		if remaining > 200*time.Millisecond {
			remaining = 200 * time.Millisecond
		}
		time.Sleep(remaining)
	}
}

// The old service prefix was shared with AmneziaWG. Only retire services whose
// executable and display name both match the previous DEEPS KASKAD installer.
func removeLegacyKaskadTunnels(executable string) error {
	if !strings.EqualFold(filepath.Base(executable), "deeps-kaskad.exe") {
		return nil
	}
	previousExecutable := filepath.Join(filepath.Dir(executable), "amneziawg.exe")
	m, err := serviceManager()
	if err != nil {
		return err
	}
	names, err := m.ListServices()
	if err != nil {
		return err
	}
	var result error
	for _, name := range names {
		if !strings.HasPrefix(name, legacyKaskadTunnelServicePrefix) {
			continue
		}
		if err := retireLegacyKaskadTunnel(m, name, previousExecutable); err != nil {
			result = errors.Join(result, err)
		}
	}
	return result
}

func retireLegacyKaskadTunnel(m *mgr.Mgr, name, executable string) error {
	service, err := m.OpenService(name)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) || errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
		return nil
	}
	if err != nil {
		return err
	}
	defer service.Close()
	config, err := service.Config()
	if err != nil {
		return err
	}
	tunnelName := strings.TrimPrefix(name, legacyKaskadTunnelServicePrefix)
	if config.DisplayName != version.ProductName+" Tunnel: "+tunnelName {
		return nil
	}
	args, err := windows.DecomposeCommandLine(config.BinaryPathName)
	if err != nil || len(args) != 3 || !strings.EqualFold(args[0], executable) || args[1] != "/tunnelservice" {
		return nil
	}
	if _, err := service.Control(svc.Stop); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
		return err
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, err := service.Query()
		if err != nil {
			return err
		}
		if status.State == svc.Stopped {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s: %w", name, ErrServiceStopTimeout)
		}
		time.Sleep(200 * time.Millisecond)
	}
	return service.Delete()
}

func changeTunnelServiceConfigFilePath(name, oldPath, newPath string) {
	var err error
	defer func() {
		if err != nil {
			log.Printf("Unable to change tunnel service command line argument from %#q to %#q: %v", oldPath, newPath, err)
		}
	}()
	m, err := serviceManager()
	if err != nil {
		return
	}
	serviceName, err := services.ServiceNameOfTunnel(name)
	if err != nil {
		return
	}
	service, err := m.OpenService(serviceName)
	if err == windows.ERROR_SERVICE_DOES_NOT_EXIST {
		err = nil
		return
	} else if err != nil {
		return
	}
	defer service.Close()
	config, err := service.Config()
	if err != nil {
		return
	}
	exePath, err := os.Executable()
	if err != nil {
		return
	}
	args, err := windows.DecomposeCommandLine(config.BinaryPathName)
	if err != nil || len(args) != 3 ||
		!strings.EqualFold(args[0], exePath) || args[1] != "/tunnelservice" || !strings.EqualFold(args[2], oldPath) {
		err = nil
		return
	}
	args[2] = newPath
	config.BinaryPathName = windows.ComposeCommandLine(args)
	err = service.UpdateConfig(config)
}
