/* SPDX-License-Identifier: MIT
 *
 * Copyright (C) 2019-2022 WireGuard LLC. All Rights Reserved.
 */

package manager

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"

	"deepskaskad/windows/elevate"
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
	err = watchNewTunnelServices()
	if err != nil {
		serviceError = services.ErrorTrackTunnels
		return
	}
	trafficContext, stopTraffic := context.WithCancel(context.Background())
	defer stopTraffic()
	go monitorTunnelTraffic(trafficContext)

	conf.RegisterStoreChangeCallback(func() { conf.MigrateUnencryptedConfigs(changeTunnelServiceConfigFilePath) })
	conf.RegisterStoreChangeCallback(IPCServerNotifyTunnelsChange)

	procs := make(map[uint32]*uiProcess)
	aliveSessions := make(map[uint32]chan struct{})
	procsLock := sync.Mutex{}
	operatorGroupSid, _ := windows.CreateWellKnownSid(windows.WinBuiltinNetworkConfigurationOperatorsSid)

	startProcess := func(session uint32, sessionDone chan struct{}) {
		defer func() {
			runtime.UnlockOSThread()
			procsLock.Lock()
			if aliveSessions[session] == sessionDone {
				delete(aliveSessions, session)
			}
			procsLock.Unlock()
		}()

		var userToken windows.Token
		err := windows.WTSQueryUserToken(session, &userToken)
		if err != nil {
			return
		}
		isAdmin := elevate.TokenIsElevatedOrElevatable(userToken)
		isOperator := false
		if !isAdmin && conf.AdminBool("LimitedOperatorUI") && operatorGroupSid != nil {
			linkedToken, err := userToken.GetLinkedToken()
			var impersonationToken windows.Token
			if err == nil {
				err = windows.DuplicateTokenEx(linkedToken, windows.TOKEN_QUERY, nil, windows.SecurityImpersonation, windows.TokenImpersonation, &impersonationToken)
				linkedToken.Close()
			} else {
				err = windows.DuplicateTokenEx(userToken, windows.TOKEN_QUERY, nil, windows.SecurityImpersonation, windows.TokenImpersonation, &impersonationToken)
			}
			if err == nil {
				isOperator, err = impersonationToken.IsMember(operatorGroupSid)
				isOperator = isOperator && err == nil
				impersonationToken.Close()
			}
		}
		if !isAdmin && !isOperator {
			userToken.Close()
			return
		}
		user, err := userToken.GetTokenUser()
		if err != nil {
			log.Printf("Unable to lookup user from token: %v", err)
			userToken.Close()
			return
		}
		username, domain, accType, err := user.User.Sid.LookupAccount("")
		if err != nil {
			log.Printf("Unable to lookup username from sid: %v", err)
			userToken.Close()
			return
		}
		if accType != windows.SidTypeUser {
			userToken.Close()
			return
		}
		userProfileDirectory, _ := userToken.GetUserProfileDirectory()
		// The UI runs with the user's own token, never elevated: a High
		// integrity interface cannot be killed from Task Manager and talks
		// to the shell through UIPI. Privilege stays in this service; the
		// adminUI flag below is the only privilege signal on the UI side.
		var runToken windows.Token
		if isAdmin && userToken.IsElevated() {
			filtered, err := userToken.GetLinkedToken()
			if err != nil {
				log.Printf("Unable to get the filtered user token, running the UI elevated: %v", err)
				runToken = userToken
			} else {
				runToken = filtered
				userToken.Close()
			}
		} else {
			runToken = userToken
		}
		defer runToken.Close()
		userToken = 0
		var retryDelay time.Duration
		for {
			if retryDelay > 0 {
				timer := time.NewTimer(retryDelay)
				select {
				case <-sessionDone:
					timer.Stop()
					return
				case <-timer.C:
				}
			}

			ourReader, theirWriter, err := os.Pipe()
			if err != nil {
				log.Printf("Unable to create pipe: %v", err)
				return
			}
			theirReader, ourWriter, err := os.Pipe()
			if err != nil {
				log.Printf("Unable to create pipe: %v", err)
				return
			}
			theirEvents, ourEvents, err := os.Pipe()
			if err != nil {
				log.Printf("Unable to create pipe: %v", err)
				return
			}
			IPCServerListen(ourReader, ourWriter, ourEvents, isAdmin)
			theirLogMapping, err := ringlogger.Global.ExportInheritableMappingHandle()
			if err != nil {
				log.Printf("Unable to export inheritable mapping handle for logging: %v", err)
				return
			}

			log.Printf("Starting UI process for user ‘%s@%s’ for session %d", username, domain, session)
			procsLock.Lock()
			var proc *uiProcess
			if aliveSessions[session] == sessionDone {
				proc, err = launchUIProcess(path, []string{
					path,
					"/ui",
					strconv.FormatUint(uint64(theirReader.Fd()), 10),
					strconv.FormatUint(uint64(theirWriter.Fd()), 10),
					strconv.FormatUint(uint64(theirEvents.Fd()), 10),
					strconv.FormatUint(uint64(theirLogMapping), 10),
				}, userProfileDirectory, []windows.Handle{
					windows.Handle(theirReader.Fd()),
					windows.Handle(theirWriter.Fd()),
					windows.Handle(theirEvents.Fd()),
					theirLogMapping,
				}, runToken)
				if err == nil {
					procs[session] = proc
				}
			} else {
				err = errors.New("Session has logged out")
			}
			procsLock.Unlock()
			theirReader.Close()
			theirWriter.Close()
			theirEvents.Close()
			windows.CloseHandle(theirLogMapping)
			if err != nil {
				ourReader.Close()
				ourWriter.Close()
				ourEvents.Close()
				log.Printf("Unable to start manager UI process for user '%s@%s' for session %d: %v", username, domain, session, err)
				return
			}

			retryDelay = time.Second
			sessionIsDead := false
			if exitCode, err := proc.Wait(); err == nil {
				log.Printf("Exited UI process for user '%s@%s' for session %d with status %x", username, domain, session, exitCode)
				const STATUS_DLL_INIT_FAILED_LOGOFF = 0xC000026B
				sessionIsDead = exitCode == STATUS_DLL_INIT_FAILED_LOGOFF
				if exitCode == UIMissingWebView2ExitCode || exitCode == UINoWindowExitCode {
					retryDelay = 30 * time.Second
				}
			} else {
				log.Printf("Unable to wait for UI process for user '%s@%s' for session %d: %v", username, domain, session, err)
			}

			procsLock.Lock()
			if procs[session] == proc {
				delete(procs, session)
			}
			procsLock.Unlock()
			ourReader.Close()
			ourWriter.Close()
			ourEvents.Close()

			if sessionIsDead {
				return
			}
		}
	}
	procsGroup := sync.WaitGroup{}
	// Call with procsLock held to keep one UI launcher per session.
	goStartProcess := func(session uint32) {
		if aliveSessions[session] != nil {
			return
		}
		sessionDone := make(chan struct{})
		aliveSessions[session] = sessionDone
		procsGroup.Add(1)
		go func() {
			startProcess(session, sessionDone)
			procsGroup.Done()
		}()
	}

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
		procsLock.Lock()
		goStartProcess(session.SessionID)
		procsLock.Unlock()
	}
	windows.WTSFreeMemory(uintptr(unsafe.Pointer(sessionsPointer)))

	changes <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptSessionChange}

	uninstall := false
loop:
	for {
		select {
		case <-quitManagersChan:
			uninstall = true
			break loop
		case c := <-r:
			switch c.Cmd {
			case svc.Stop:
				break loop
			case svc.Interrogate:
				changes <- c.CurrentStatus
			case svc.SessionChange:
				if c.EventType != windows.WTS_SESSION_LOGON && c.EventType != windows.WTS_SESSION_LOGOFF {
					continue
				}
				sessionNotification := (*windows.WTSSESSION_NOTIFICATION)(unsafe.Pointer(c.EventData))
				if uintptr(sessionNotification.Size) != unsafe.Sizeof(*sessionNotification) {
					log.Printf("Unexpected size of WTSSESSION_NOTIFICATION: %d", sessionNotification.Size)
					continue
				}
				if c.EventType == windows.WTS_SESSION_LOGOFF {
					procsLock.Lock()
					session := sessionNotification.SessionID
					if done := aliveSessions[session]; done != nil {
						close(done)
						delete(aliveSessions, session)
					}
					if proc, ok := procs[session]; ok {
						proc.Kill()
						delete(procs, session)
					}
					procsLock.Unlock()
				} else if c.EventType == windows.WTS_SESSION_LOGON {
					procsLock.Lock()
					goStartProcess(sessionNotification.SessionID)
					procsLock.Unlock()
				}

			default:
				log.Printf("Unexpected service control request #%d", c)
			}
		}
	}

	changes <- svc.Status{State: svc.StopPending}
	stopTraffic()
	procsLock.Lock()
	for _, done := range aliveSessions {
		close(done)
	}
	clear(aliveSessions)
	IPCServerNotifyManagerStopping()
	for _, proc := range procs {
		proc.Kill()
	}
	procsLock.Unlock()
	procsGroup.Wait()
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
