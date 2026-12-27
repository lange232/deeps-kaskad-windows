/* SPDX-License-Identifier: MIT
 *
 * Copyright (C) 2019-2022 WireGuard LLC. All Rights Reserved.
 */

package manager

import (
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"

	"deepskaskad/windows/ringlogger"
	"deepskaskad/windows/services"
	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
	tunnelservices "github.com/amnezia-vpn/amneziawg-windows/v3/services"
)

type managerService struct{}

func (service *managerService) Execute(args []string, r <-chan svc.ChangeRequest, changes chan<- svc.Status) (svcSpecificEC bool, exitCode uint32) {
	changes <- svc.Status{State: svc.StartPending}

	var err error
	serviceError := services.ErrorSuccess

	defer func() {
		closeServiceManager()
		svcSpecificEC, exitCode = services.DetermineErrorCode(err, serviceError)
		logErr := services.CombineErrors(err, serviceError)
		if logErr != nil {
			log.Print(logErr)
		}
		changes <- svc.Status{State: svc.StopPending}
	}()

	var logFile string
	if err = conf.CopyLegacyProfiles(); err != nil {
		serviceError = services.ErrorLoadConfiguration
		return
	}
	logFile, err = LogFile(true)
	if err != nil {
		serviceError = services.ErrorRingloggerOpen
		return
	}
	err = ringlogger.InitGlobalLogger(logFile, "MGR")
	if err != nil {
		serviceError = services.ErrorRingloggerOpen
		return
	}

	services.PrintStarting()

	path, err := os.Executable()
	if err != nil {
		serviceError = services.ErrorDetermineExecutablePath
		return
	}

	if err := removeLegacyKaskadTunnels(path); err != nil {
		log.Printf("Could not retire all legacy DEEPS KASKAD tunnel services: %v", err)
	}
	unsubscribe, err := watchNewTunnelServices()
	stopWorkers := sync.OnceFunc(func() {
		if unsubscribe != nil {
			unsubscribe()
		}
		managerWorkers.stop()
	})
	defer stopWorkers()
	if err != nil {
		serviceError = services.ErrorTrackTunnels
		return
	}
	managerWorkers.start(monitorTunnelTraffic)

	conf.RegisterStoreChangeCallback(managerWorkers.callback(func() { conf.MigrateUnencryptedConfigs(changeTunnelServiceConfigFilePath) }))
	conf.RegisterStoreChangeCallback(managerWorkers.callback(IPCServerNotifyTunnelsChange))

	ui := newUISessions(path)
	var sessionsPointer *windows.WTS_SESSION_INFO
	var count uint32
	err = windows.WTSEnumerateSessions(0, 0, 1, &sessionsPointer, &count)
	if err != nil {
		serviceError = services.ErrorEnumerateSessions
		return
	}
	for _, session := range unsafe.Slice(sessionsPointer, count) {
		if session.State != windows.WTSActive && session.State != windows.WTSDisconnected {
			continue
		}
		ui.start(session.SessionID)
	}
	windows.WTSFreeMemory(uintptr(unsafe.Pointer(sessionsPointer)))

	uninstall := handleServiceRequests(ui, r, changes, quitManagersChan)
	changes <- svc.Status{State: svc.StopPending}
	IPCServerNotifyManagerStopping()
	ui.stop()
	stopWorkers()
	// The installer stops this service before replacing files. Tunnel services
	// would otherwise keep the executable open and stall the upgrade.
	stopTunnelServices()
	if uninstall {
		err = UninstallManager()
		if err != nil {
			log.Printf("Unable to uninstall manager when quitting: %v", err)
		}
	}
	return
}

// Only an explicit UI quit requests uninstallation. An SCM stop or a closed
// control channel must leave the service installed.
func handleServiceRequests(ui *uiSessions, r <-chan svc.ChangeRequest, changes chan<- svc.Status, quit <-chan struct{}) bool {
	changes <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptSessionChange}
	for {
		select {
		case <-quit:
			return true
		case c, ok := <-r:
			if !ok {
				return false
			}
			switch c.Cmd {
			case svc.Stop:
				return false
			case svc.Interrogate:
				changes <- c.CurrentStatus
			case svc.SessionChange:
				if c.EventType != windows.WTS_SESSION_LOGON && c.EventType != windows.WTS_SESSION_LOGOFF {
					continue
				}
				session, ok := sessionID(c.EventData)
				if !ok {
					log.Print("Invalid WTSSESSION_NOTIFICATION")
					continue
				}
				if c.EventType == windows.WTS_SESSION_LOGOFF {
					ui.logoff(session)
				} else {
					ui.start(session)
				}

			default:
				log.Printf("Unexpected service control request #%d", c)
			}
		}
	}
}

// The service control channel passes a Windows-owned address. Copy the
// notification before acting on it and reject inaccessible or short data.
func sessionID(address uintptr) (uint32, bool) {
	var event windows.WTSSESSION_NOTIFICATION
	size := unsafe.Sizeof(event)
	var n uintptr
	if address == 0 || windows.ReadProcessMemory(windows.CurrentProcess(), address, (*byte)(unsafe.Pointer(&event)), size, &n) != nil || n != size || uintptr(event.Size) != size {
		return 0, false
	}
	return event.SessionID, true
}

// stopTunnelServices ends every tunnel service owned by this client and removes
// its service registration. The manager recreates a service when the tunnel is
// started again.
func stopTunnelServices() {
	m, err := serviceManager()
	if err != nil {
		log.Printf("Unable to open the service manager while stopping tunnels: %v", err)
		return
	}
	names, err := m.ListServices()
	if err != nil {
		log.Printf("Unable to enumerate tunnel services: %v", err)
		return
	}
	for _, name := range names {
		if !strings.HasPrefix(name, tunnelservices.TunnelServiceNamePrefix) {
			continue
		}
		service, err := m.OpenService(name)
		if errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
			continue
		}
		if err != nil {
			log.Printf("Unable to open tunnel service %s: %v", name, err)
			continue
		}
		if _, err := service.Control(svc.Stop); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
			log.Printf("Unable to stop tunnel service %s: %v", name, err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for {
			status, err := service.Query()
			if err != nil || status.State == svc.Stopped {
				break
			}
			if time.Now().After(deadline) {
				log.Printf("Tunnel service %s did not stop in time", name)
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		if err := service.Delete(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
			log.Printf("Unable to delete tunnel service %s: %v", name, err)
		}
		service.Close()
	}
}

func Run() error {
	return svc.Run(managerServiceName, &managerService{})
}

func LogFile(createRoot bool) (string, error) {
	root, err := conf.RootDirectory(createRoot)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "log.bin"), nil
}
