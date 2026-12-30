/* SPDX-License-Identifier: MIT
 *
 * Copyright (C) 2019-2021 WireGuard LLC. All Rights Reserved.
 */

package tunnel

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"runtime"
	"time"

	"github.com/amnezia-vpn/amneziawg-go/v3/conn"
	"github.com/amnezia-vpn/amneziawg-go/v3/device"
	"github.com/amnezia-vpn/amneziawg-go/v3/ipc"
	"github.com/amnezia-vpn/amneziawg-go/v3/ipc/namedpipe"
	"github.com/amnezia-vpn/amneziawg-go/v3/tun"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
	"github.com/amnezia-vpn/amneziawg-windows/v3/elevate"
	"github.com/amnezia-vpn/amneziawg-windows/v3/ringlogger"
	"github.com/amnezia-vpn/amneziawg-windows/v3/services"
	"github.com/amnezia-vpn/amneziawg-windows/v3/tunnel/firewall"
	"github.com/amnezia-vpn/amneziawg-windows/v3/tunnel/winipcfg"
	"github.com/amnezia-vpn/amneziawg-windows/v3/version"
)

type tunnelService struct {
	Path           string
	startupMessage string
}

func (service *tunnelService) Execute(args []string, r <-chan svc.ChangeRequest, changes chan<- svc.Status) (svcSpecificEC bool, exitCode uint32) {
	changes <- svc.Status{State: svc.StartPending}

	var dev *device.Device
	var uapi net.Listener
	var watcher *interfaceWatcher
	var nativeTun *tun.NativeTun
	var split *appSplit
	var appBlocks, appPermits *firewall.AppVPNRules
	var vpnOnly bool
	var activeApps []string
	var config *conf.Config
	var err error
	serviceError := services.ErrorSuccess

	defer func() {
		svcSpecificEC, exitCode = services.DetermineErrorCode(err, serviceError)
		logErr := services.CombineErrors(err, serviceError)
		if logErr != nil {
			log.Println(logErr)
		}
		changes <- svc.Status{State: svc.StopPending}

		stopIt := make(chan bool, 1)
		go func() {
			t := time.NewTicker(time.Second * 30)
			for {
				select {
				case <-t.C:
					t.Stop()
					buf := make([]byte, 1024)
					for {
						n := runtime.Stack(buf, true)
						if n < len(buf) {
							buf = buf[:n]
							break
						}
						buf = make([]byte, 2*len(buf))
					}
					lines := bytes.Split(buf, []byte{'\n'})
					log.Println("Failed to shutdown after 30 seconds. Probably dead locked. Printing stack and killing.")
					for _, line := range lines {
						if len(bytes.TrimSpace(line)) > 0 {
							log.Println(string(line))
						}
					}
					os.Exit(777)
					return
				case <-stopIt:
					t.Stop()
					return
				}
			}
		}()

		if logErr == nil && dev != nil && config != nil {
			logErr = runScriptCommand(config.Interface.PreDown, config.Name)
		}
		if split != nil && split.vpnOnly {
			if blockErr := split.blockIVPN(); blockErr != nil {
				log.Printf("Could not block VPN-only app traffic before shutdown: %v", blockErr)
			}
		}
		appPermits.Close()
		if vpnOnly && watcher != nil {
			// Remove the tunnel routes before releasing the per-app filters.
			watcher.Destroy()
		}
		if split != nil {
			if closeErr := split.close(); closeErr != nil {
				log.Printf("App split tunnel cleanup failed: %v", closeErr)
			}
		}
		firewall.DisableFirewall()
		if !vpnOnly && watcher != nil {
			watcher.Destroy()
		}
		if uapi != nil {
			uapi.Close()
		}
		if dev != nil {
			dev.Close()
		} else if nativeTun != nil {
			nativeTun.Close()
		}
		if logErr == nil && dev != nil && config != nil {
			_ = runScriptCommand(config.Interface.PostDown, config.Name)
		}
		appBlocks.Close()
		stopIt <- true
		log.Println("Shutting down")
	}()

	err = ringlogger.InitGlobalLogger("TUN")
	if err != nil {
		serviceError = services.ErrorRingloggerOpen
		return
	}

	config, err = conf.LoadFromPath(service.Path)
	if err != nil {
		serviceError = services.ErrorLoadConfiguration
		return
	}
	config.DeduplicateNetworkEntries()
	vpnOnly = config.VPNOnlyRouting()
	var splitPaths []splitPath
	if vpnOnly {
		err = config.ValidateAppSelection()
		if err == nil {
			activeApps = config.ActiveApps()
		}
	} else {
		splitPaths, err = readSplitPaths(service.Path, config)
	}
	if err != nil {
		serviceError = services.ErrorLoadConfiguration
		return
	}
	var managementIP net.IP
	if !vpnOnly {
		managementIP, err = readSplitManagementIP(service.Path)
		if err != nil {
			serviceError = services.ErrorLoadConfiguration
			return
		}
	}
	err = CopyConfigOwnerToIPCSecurityDescriptor(service.Path)
	if err != nil {
		serviceError = services.ErrorLoadConfiguration
		return
	}

	log.SetPrefix(fmt.Sprintf("[%s] ", config.Name))

	log.Println(service.startupMessage)

	// A tunnel started by SCM (without the manager) also gets a local
	// blocking session. The manager holds its own session on UI activation.
	appBlocks, err = firewall.InstallAppVPNRules(activeApps, 0)
	if err != nil {
		serviceError = services.ErrorAppVPNDriver
		return
	}
	if m, err := mgr.Connect(); err == nil {
		if lockStatus, err := m.LockStatus(); err == nil && lockStatus.IsLocked {
			/* If we don't do this, then the Wintun installation will block forever, because
			 * installing a Wintun device starts a service too. Apparently at boot time, Windows
			 * 8.1 locks the SCM for each service start, creating a deadlock if we don't announce
			 * that we're running before starting additional services.
			 */
			log.Printf("SCM locked for %v by %s, marking service as started", lockStatus.Age, lockStatus.Owner)
			changes <- svc.Status{State: svc.Running}
		}
		m.Disconnect()
	}

	log.Println("Watching network interfaces")
	watcher, err = watchInterface()
	if err != nil {
		serviceError = services.ErrorSetNetConfig
		return
	}

	log.Println("Resolving DNS names")
	uapiConf, err := config.ToUAPI()
	if err != nil {
		serviceError = services.ErrorDNSLookup
		return
	}

	log.Println("Creating Wintun interface")
	wintun, err := createWintunInterface(config)
	if err != nil {
		serviceError = services.ErrorCreateWintun
		return
	}
	nativeTun = wintun.(*tun.NativeTun)
	wintunVersion, err := nativeTun.RunningVersion()
	if err != nil {
		log.Printf("Warning: unable to determine Wintun version: %v", err)
	} else {
		log.Printf("Using Wintun/%d.%d", (wintunVersion>>16)&0xffff, wintunVersion&0xffff)
	}

	err = runScriptCommand(config.Interface.PreUp, config.Name)
	if err != nil {
		serviceError = services.ErrorRunScript
		return
	}

	if len(splitPaths) != 0 || len(activeApps) != 0 {
		if err := firewall.EnsureAppGuardLayer(); err != nil {
			log.Printf("Application routing guard setup failed: %v", err)
			serviceError = services.ErrorFirewall
			return
		}
	}
	if !vpnOnly {
		err = enableFirewall(config, nativeTun, len(splitPaths) != 0, managementIP)
	}
	if err != nil {
		serviceError = services.ErrorFirewall
		return
	}
	if len(splitPaths) != 0 || len(activeApps) != 0 {
		split, err = openAppSplit(splitPaths, config, conf.PathIsEncrypted(service.Path), vpnOnly)
		if err != nil {
			var conflict *splitDriverConflictError
			if vpnOnly {
				serviceError = services.ErrorAppVPNDriver
			} else if errors.As(err, &conflict) {
				serviceError = services.ErrorSplitTunnelConflict
			} else {
				serviceError = services.ErrorFirewall
			}
			return
		}
		if err := firewall.VerifyAppGuardPriority(); err != nil {
			log.Printf("Application routing priority check failed: %v", err)
			serviceError = services.ErrorFirewall
			return
		}
	}

	if len(activeApps) != 0 {
		appPermits, err = firewall.InstallAppVPNRules(activeApps, nativeTun.LUID())
		if err != nil {
			serviceError = services.ErrorAppVPNDriver
			return
		}
	}
	log.Println("Dropping privileges")
	err = elevate.DropAllPrivileges(true)
	if err != nil {
		serviceError = services.ErrorDropPrivileges
		return
	}

	log.Println("Creating interface instance")
	bind := conn.NewDefaultBind()
	dev = device.NewDevice(wintun, bind, &device.Logger{Verbosef: log.Printf, Errorf: log.Printf})

	log.Println("Setting interface configuration")
	// Use the same product namespace as the manager's IPC dialer.
	pipePath, err := services.PipePathOfTunnel(config.Name)
	if err != nil {
		serviceError = services.ErrorUAPIListen
		return
	}
	uapi, err = (&namedpipe.ListenConfig{SecurityDescriptor: ipc.UAPISecurityDescriptor}).Listen(pipePath)
	if err != nil {
		serviceError = services.ErrorUAPIListen
		return
	}
	err = dev.IpcSet(uapiConf)
	if err != nil {
		serviceError = services.ErrorDeviceSetConfig
		return
	}

	log.Println("Bringing peers up")
	dev.Up()

	watcher.Configure(bind.(conn.BindSocketToInterface), config, nativeTun)

	var splitRefresh <-chan time.Time
	var splitSuspended bool
	splitLUID := winipcfg.LUID(nativeTun.LUID())
	if split != nil {
		unavailable := errSplitAddressesUnavailable
		if vpnOnly {
			unavailable = errAppVPNAddressesUnavailable
		}
		ticker := time.NewTicker(250 * time.Millisecond)
		deadline := time.Now().Add(8 * time.Second)
		for {
			err = split.refresh(splitLUID)
			if !errors.Is(err, unavailable) || time.Now().After(deadline) {
				break
			}
			select {
			case <-ticker.C:
			case e := <-watcher.errors:
				ticker.Stop()
				serviceError, err = e.serviceError, e.err
				return
			}
		}
		ticker.Stop()
		if err != nil {
			serviceError = services.ErrorFirewall
			return
		}
		if split.vpnOnly {
			log.Printf("VPN-only app routing engaged for %d executable(s)", len(activeApps))
		} else {
			log.Printf("App split tunnel engaged for %d executable(s)", len(splitPaths))
		}
	}
	if vpnOnly || split != nil {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		splitRefresh = ticker.C
	}

	log.Println("Listening for UAPI requests")
	go func() {
		for {
			conn, err := uapi.Accept()
			if err != nil {
				if errors.Is(err, net.ErrClosed) {
					return
				}
				continue
			}
			go dev.IpcHandle(conn)
		}
	}()

	err = runScriptCommand(config.Interface.PostUp, config.Name)
	if err != nil {
		serviceError = services.ErrorRunScript
		return
	}

	var appRequests chan appPolicyRequest
	if conf.PathIsEncrypted(service.Path) {
		listener, listenErr := services.ListenAppPolicy(config.Name)
		if listenErr != nil {
			serviceError, err = services.ErrorUAPIListen, listenErr
			return
		}
		done := make(chan struct{})
		defer close(done)
		defer listener.Close()
		appRequests = make(chan appPolicyRequest)
		go receiveAppPolicies(listener, appRequests, done)
	}
	changes <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	log.Println("Startup complete")

	for {
		select {
		case c := <-r:
			switch c.Cmd {
			case svc.Stop, svc.Shutdown:
				return
			case svc.Interrogate:
				changes <- c.CurrentStatus
			default:
				log.Printf("Unexpected service control request #%d\n", c)
			}
		case <-dev.Wait():
			return
		case e := <-watcher.errors:
			serviceError, err = e.serviceError, e.err
			return
		case request := <-appRequests:
			updateErr, rollbackErr := changeAppPolicy(request.policy, &config, watcher, splitLUID, &split, &appBlocks, &appPermits,
				conf.PathIsEncrypted(service.Path), managementIP)
			request.reply <- updateErr
			if rollbackErr != nil {
				serviceError, err = services.ErrorAppVPNDriver, updateErr
				return
			}
		case <-splitRefresh:
			if split == nil {
				continue
			}
			refreshErr := split.refresh(splitLUID)
			if split.vpnOnly {
				if refreshErr == nil {
					appPermits.RefreshVPNOnlyUDP()
				}
				if refreshErr != nil && !errors.Is(refreshErr, errAppVPNAddressesUnavailable) {
					serviceError, err = services.ErrorFirewall, refreshErr
					return
				}
				if refreshErr != nil && !splitSuspended {
					log.Printf("VPN-only app traffic blocked for unavailable addresses: %v", refreshErr)
				} else if refreshErr == nil && splitSuspended {
					log.Println("VPN-only app addresses recovered")
				}
				splitSuspended = refreshErr != nil
				continue
			}
			if refreshErr != nil {
				if clearErr := split.suspend(); clearErr != nil {
					serviceError, err = services.ErrorFirewall, errors.Join(refreshErr, clearErr)
					return
				}
				if !splitSuspended {
					log.Printf("App split tunnel suspended: %v", refreshErr)
					splitSuspended = true
				}
			} else if splitSuspended {
				log.Println("App split tunnel resumed")
				splitSuspended = false
			}
		}
	}
}

func Run(confPath string) error {
	return RunWithStartupMessage(confPath, "Starting "+version.UserAgent())
}

// RunWithStartupMessage lets the host identify its build in the tunnel log.
func RunWithStartupMessage(confPath, message string) error {
	name, err := conf.NameFromPath(confPath)
	if err != nil {
		return err
	}
	serviceName, err := services.ServiceNameOfTunnel(name)
	if err != nil {
		return err
	}
	return svc.Run(serviceName, &tunnelService{Path: confPath, startupMessage: message})
}
