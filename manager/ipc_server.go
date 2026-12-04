/* SPDX-License-Identifier: MIT
 *
 * Copyright (C) 2019-2022 WireGuard LLC. All Rights Reserved.
 */

package manager

import (
	"bytes"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
	"github.com/amnezia-vpn/amneziawg-windows/v3/services"
	"github.com/amnezia-vpn/amneziawg-windows/v3/tunnel/firewall"

	appvpndriver "deepskaskad/windows/installer/app-vpn-driver"
)

var (
	managerServices     = make(map[*ManagerService]bool)
	managerServicesLock sync.RWMutex
	haveQuit            uint32
	quitManagersChan    = make(chan struct{}, 1)
	tunnelOperations    sync.Mutex
	// Holds blocks after a tunnel error until the user disconnects or changes
	// the offline policy. Access is serialized by tunnelOperations.
	appVPNBlocks = make(map[string][]*firewall.AppVPNRules)
)

type ManagerService struct {
	events        *os.File
	eventLock     sync.Mutex
	elevatedToken windows.Token
}

var (
	ErrProfileIdentity  = errors.New("the local profile no longer matches the panel configuration")
	ErrPanelKeyChanged  = errors.New("the panel profile's key cannot be changed")
	ErrRestartApproval  = errors.New("the tunnel started while editing; retry to confirm reconnecting it")
	ErrTunnelChanging   = errors.New("wait for the tunnel to finish connecting or disconnecting")
	ErrAppRoutingActive = errors.New("disconnect the tunnel before editing app routing")
)

func (s *ManagerService) StoredConfig(tunnelName string) (*conf.Config, error) {
	conf, err := conf.LoadFromName(tunnelName)
	if err != nil {
		return nil, err
	}
	if s.elevatedToken == 0 {
		conf.Redact()
	}
	return conf, nil
}

func (s *ManagerService) RuntimeConfig(tunnelName string) (*conf.Config, error) {
	storedConfig, err := conf.LoadFromName(tunnelName)
	if err != nil {
		return nil, err
	}
	pipe, err := connectTunnelServicePipe(tunnelName)
	if err != nil {
		return nil, err
	}
	pipe.SetDeadline(time.Now().Add(time.Second * 2))
	_, err = pipe.Write([]byte("get=1\n\n"))
	if err == windows.ERROR_NO_DATA {
		log.Println("IPC pipe closed unexpectedly, so reopening")
		pipe.Unlock()
		disconnectTunnelServicePipe(tunnelName)
		pipe, err = connectTunnelServicePipe(tunnelName)
		if err != nil {
			return nil, err
		}
		pipe.SetDeadline(time.Now().Add(time.Second * 2))
		_, err = pipe.Write([]byte("get=1\n\n"))
	}
	if err != nil {
		pipe.Unlock()
		disconnectTunnelServicePipe(tunnelName)
		return nil, err
	}
	conf, err := conf.FromUAPI(pipe, storedConfig)
	pipe.Unlock()
	if err != nil {
		return nil, err
	}
	if s.elevatedToken == 0 {
		conf.Redact()
	}
	return conf, nil
}

func (s *ManagerService) start(tunnelName string) error {
	c, err := conf.LoadFromName(tunnelName)
	if err != nil {
		return err
	}

	// Figure out which tunnels have intersecting addresses/routes and stop those.
	trackedTunnelsLock.Lock()
	tt := make([]string, 0, len(trackedTunnels))
	var inTransition string
	for t, state := range trackedTunnels {
		if strings.EqualFold(t, tunnelName) || state == TunnelStopped {
			continue
		}
		c2, err := conf.LoadFromName(t)
		if err != nil || !c.IntersectsWith(c2) {
			// If we can't get the config, assume it doesn't intersect.
			continue
		}
		tt = append(tt, t)
		if len(t) > 0 && (state == TunnelStarting || state == TunnelUnknown) {
			inTransition = t
			break
		}
	}
	trackedTunnelsLock.Unlock()
	if len(inTransition) != 0 {
		return fmt.Errorf("Please allow the tunnel ‘%s’ to finish activating", inTransition)
	}

	path, err := c.Path()
	if err != nil {
		return err
	}
	if c.VPNOnlyRouting() || appVPNBlocks[strings.ToLower(tunnelName)] != nil {
		state, err := s.State(tunnelName)
		if err != nil {
			return err
		}
		if state != TunnelStopped {
			return ErrTunnelChanging
		}
	}
	if c.VPNOnlyRouting() {
		if err := c.ValidateAppSelection(); err != nil {
			return err
		}
		if err := replaceAppVPNBlocks(tunnelName, c.ActiveApps()); err != nil {
			return err
		}
		// IVPN has a single exclusive control device. Wait until the old
		// tunnel releases it; starting concurrently can lose the switch.
		for _, t := range tt {
			if err := s.stop(t); err != nil {
				return err
			}
			if err := s.WaitForStop(t); err != nil {
				return err
			}
		}
		return InstallTunnel(path)
	}

	// Stop those intersecting tunnels asynchronously.
	go func() {
		for _, t := range tt {
			s.setRunning(t, "", false)
		}
		for _, t := range tt {
			state, err := s.State(t)
			if err == nil && (state == TunnelStarted || state == TunnelStarting) {
				log.Printf("[%s] Trying again to stop zombie tunnel", t)
				s.setRunning(t, "", false)
				time.Sleep(time.Millisecond * 100)
			}
		}
	}()
	// After the stop process has begun, but before it's finished, we install the new one.
	if err := InstallTunnel(path); err != nil {
		return err
	}
	releaseAppVPNBlocks(tunnelName)
	return nil
}

func replaceAppVPNBlocks(name string, paths []string) error {
	rules, err := firewall.InstallAppVPNRules(paths, 0)
	if err != nil {
		return err
	}
	releaseAppVPNBlocks(name)
	if rules != nil {
		appVPNBlocks[strings.ToLower(name)] = []*firewall.AppVPNRules{rules}
	}
	return nil
}

func releaseAppVPNBlocks(name string) {
	key := strings.ToLower(name)
	for _, rules := range appVPNBlocks[key] {
		rules.Close()
	}
	delete(appVPNBlocks, key)
}

// saveOfflineAppSelection changes the retained firewall policy only after the
// profile is saved. The old session remains active if either operation fails.
func saveOfflineAppSelection(name string, updated *conf.Config, save func() error) error {
	if appVPNBlocks[strings.ToLower(name)] == nil {
		return save()
	}
	var paths []string
	if updated.VPNOnlyRouting() {
		paths = updated.ActiveApps()
	}
	rules, err := firewall.InstallAppVPNRules(paths, 0)
	if err != nil {
		return err
	}
	if err := save(); err != nil {
		rules.Close()
		return err
	}
	releaseAppVPNBlocks(name)
	if rules != nil {
		appVPNBlocks[strings.ToLower(updated.Name)] = []*firewall.AppVPNRules{rules}
	}
	return nil
}

func (s *ManagerService) setRunning(tunnelName, expectedKey string, running bool) error {
	if !conf.TunnelNameIsValid(tunnelName) {
		return errors.New("invalid tunnel name")
	}
	tunnelOperations.Lock()
	defer tunnelOperations.Unlock()
	if expectedKey != "" {
		config, err := conf.LoadFromName(tunnelName)
		if err != nil {
			return err
		}
		if config.Interface.PrivateKey.Public().String() != expectedKey {
			return ErrProfileIdentity
		}
	}
	if running {
		return s.start(tunnelName)
	}
	return s.stop(tunnelName)
}

func (s *ManagerService) stop(tunnelName string) error {
	err := UninstallTunnel(tunnelName)
	if appVPNBlocks[strings.ToLower(tunnelName)] != nil {
		if err != nil && err != windows.ERROR_SERVICE_DOES_NOT_EXIST && err != windows.ERROR_SERVICE_MARKED_FOR_DELETE {
			return err
		}
		if err := s.WaitForStop(tunnelName); err != nil {
			return err
		}
		releaseAppVPNBlocks(tunnelName)
		return nil
	}
	if err == windows.ERROR_SERVICE_DOES_NOT_EXIST {
		_, notExistsError := conf.LoadFromName(tunnelName)
		if notExistsError == nil {
			return nil
		}
	}
	return err
}

func (s *ManagerService) WaitForStop(tunnelName string) error {
	serviceName, err := services.ServiceNameOfTunnel(tunnelName)
	if err != nil {
		return err
	}
	m, err := serviceManager()
	if err != nil {
		return err
	}
	return waitForServiceRemoval(m, serviceName)
}

func (s *ManagerService) Delete(tunnelName string) error {
	if s.elevatedToken == 0 {
		return windows.ERROR_ACCESS_DENIED
	}
	tunnelOperations.Lock()
	defer tunnelOperations.Unlock()
	err := s.stop(tunnelName)
	if err != nil {
		return err
	}
	return conf.DeleteName(tunnelName)
}

func (s *ManagerService) State(tunnelName string) (TunnelState, error) {
	serviceName, err := services.ServiceNameOfTunnel(tunnelName)
	if err != nil {
		return 0, err
	}
	m, err := serviceManager()
	if err != nil {
		return 0, err
	}
	service, err := m.OpenService(serviceName)
	switch err {
	case nil:
	case windows.ERROR_SERVICE_DOES_NOT_EXIST:
		return TunnelStopped, nil
	case windows.ERROR_SERVICE_MARKED_FOR_DELETE:
		return TunnelStopping, nil
	default:
		return TunnelUnknown, err
	}
	defer service.Close()
	status, err := service.Query()
	if err != nil {
		return TunnelUnknown, err
	}
	switch status.State {
	case svc.Stopped:
		return TunnelStopped, nil
	case svc.StopPending:
		return TunnelStopping, nil
	case svc.Running:
		return TunnelStarted, nil
	case svc.StartPending:
		return TunnelStarting, nil
	default:
		return TunnelUnknown, nil
	}
}

func (s *ManagerService) GlobalState() TunnelState {
	return trackedTunnelsGlobalState()
}

func (s *ManagerService) Create(tunnelConfig *conf.Config, overwrite bool) (*Tunnel, error) {
	if s.elevatedToken == 0 {
		return nil, windows.ERROR_ACCESS_DENIED
	}
	tunnelOperations.Lock()
	defer tunnelOperations.Unlock()
	err := tunnelConfig.Save(overwrite)
	if err != nil {
		return nil, err
	}
	return &Tunnel{tunnelConfig.Name}, nil
	// TODO: handle already existing situation
	// TODO: handle already running and existing situation
}

func (s *ManagerService) setAppSelection(name, expectedKey string, apps, offApps []string, vpnOnly, disabled bool) (appliedLive bool, err error) {
	if s.elevatedToken == 0 {
		return false, windows.ERROR_ACCESS_DENIED
	}
	tunnelOperations.Lock()
	defer tunnelOperations.Unlock()
	cfg, err := conf.LoadFromName(name)
	if err != nil {
		return false, err
	}
	if expectedKey == "" || cfg.Interface.PrivateKey.Public().String() != expectedKey {
		return false, ErrProfileIdentity
	}
	previous := *cfg
	wasVPNOnly := previous.VPNOnlyRouting()
	cfg.SetAppSelection(apps, vpnOnly)
	cfg.DisabledApps = offApps
	cfg.AppRoutingDisabled = disabled
	key := strings.ToLower(name)
	if wasVPNOnly || appVPNBlocks[key] != nil {
		state, err := s.State(name)
		if err != nil {
			return false, err
		}
		if state == TunnelStopped {
			if err := cfg.ValidateAppSelection(); err != nil {
				return false, err
			}
			return false, saveOfflineAppSelection(name, cfg, func() error { return cfg.Save(true) })
		}
		if wasVPNOnly && cfg.VPNOnlyRouting() {
			if state != TunnelStarted {
				return false, ErrTunnelChanging
			}
			if err := cfg.ValidateAppSelection(); err != nil {
				return false, err
			}
			rules, err := firewall.InstallAppVPNRules(cfg.ActiveApps(), 0)
			if err != nil {
				return false, err
			}
			policy := services.AppPolicy{Key: expectedKey, Apps: apps, OffApps: offApps}
			uncertain, err := services.UpdateAppPolicy(name, policy)
			if err == nil {
				err = cfg.Save(true)
				uncertain = err != nil
			}
			if uncertain {
				oldApps, _ := previous.AppSelection()
				policy.Apps, policy.OffApps = oldApps, previous.DisabledApps
				_, rollbackErr := services.UpdateAppPolicy(name, policy)
				uncertain = rollbackErr != nil
				err = errors.Join(err, rollbackErr)
			}
			if err == nil {
				releaseAppVPNBlocks(name)
			}
			// If we could not confirm a rollback, either selection might still
			// be live. Keep both sets of blocks until a successful update.
			if rules != nil && (err == nil || uncertain) {
				appVPNBlocks[key] = append(appVPNBlocks[key], rules)
			} else {
				rules.Close()
			}
			return err == nil, err
		}
	}
	return false, cfg.Save(true)
}

// changeConfig stops the tunnel only after the caller has validated the change.
// The caller holds tunnelOperations. A failed write restarts the old profile.
func (s *ManagerService) changeConfig(name, updatedName string, allowRestart bool, save func() error) (saved, restarted bool, err error) {
	state, err := s.State(name)
	if err != nil {
		return false, false, err
	}
	switch state {
	case TunnelStarted:
		if !allowRestart {
			return false, false, ErrRestartApproval
		}
		if err = UninstallTunnel(name); err != nil {
			return false, false, err
		}
		if err = s.WaitForStop(name); err != nil {
			return false, false, err
		}
	case TunnelStopped:
	default:
		return false, false, ErrTunnelChanging
	}
	if err = save(); err != nil {
		if state == TunnelStarted {
			err = errors.Join(err, s.start(name))
		}
		return false, false, err
	}
	if state != TunnelStarted {
		if !strings.EqualFold(name, updatedName) {
			releaseAppVPNBlocks(name)
		}
		return true, false, nil
	}
	err = s.start(updatedName)
	if err == nil && !strings.EqualFold(name, updatedName) {
		releaseAppVPNBlocks(name)
	}
	return true, err == nil, err
}

func (s *ManagerService) replaceConfig(name, expectedKey string, updated *conf.Config) (saved, restarted bool, err error) {
	if s.elevatedToken == 0 {
		return false, false, windows.ERROR_ACCESS_DENIED
	}
	if !conf.TunnelNameIsValid(name) || !conf.TunnelNameIsValid(updated.Name) {
		return false, false, errors.New("invalid tunnel name")
	}
	tunnelOperations.Lock()
	defer tunnelOperations.Unlock()
	current, err := conf.LoadFromName(name)
	if err != nil {
		return false, false, err
	}
	if expectedKey != "" {
		if current.Interface.PrivateKey.Public().String() != expectedKey {
			return false, false, ErrProfileIdentity
		}
		if updated.Interface.PrivateKey != current.Interface.PrivateKey {
			return false, false, ErrPanelKeyChanged
		}
	}
	if err = updated.ValidateAppSelection(); err != nil {
		return false, false, err
	}
	_, currentVPNOnly := current.AppSelection()
	_, updatedVPNOnly := updated.AppSelection()
	appsChanged := currentVPNOnly != updatedVPNOnly || !slices.Equal(current.IncludedApps, updated.IncludedApps) || current.AppRoutingDisabled != updated.AppRoutingDisabled ||
		!slices.Equal(current.DisabledApps, updated.DisabledApps)
	if appsChanged {
		state, err := s.State(name)
		if err != nil {
			return false, false, err
		}
		if state != TunnelStopped {
			return false, false, ErrAppRoutingActive
		}
	}
	sameName := strings.EqualFold(name, updated.Name)
	if sameName {
		// Keep the canonical name and the storage encryption context.
		updated.Name = name
	}
	save := func() error {
		if err := updated.Save(sameName); err != nil || sameName {
			return err
		}
		// Rename by saving an independent copy before removing the old one.
		if err := conf.DeleteName(name); err != nil {
			return errors.Join(err, updated.Delete())
		}
		return nil
	}
	if appsChanged {
		return s.changeConfig(name, updated.Name, true, func() error {
			return saveOfflineAppSelection(name, updated, save)
		})
	}
	return s.changeConfig(name, updated.Name, true, save)
}

func (s *ManagerService) setSharedSubnets(name, expectedKey string, subnets []string) error {
	if s.elevatedToken == 0 {
		return windows.ERROR_ACCESS_DENIED
	}
	if !conf.TunnelNameIsValid(name) {
		return errors.New("invalid tunnel name")
	}
	tunnelOperations.Lock()
	defer tunnelOperations.Unlock()
	cfg, err := conf.LoadFromName(name)
	if err != nil {
		return err
	}
	if expectedKey == "" || cfg.Interface.PrivateKey.Public().String() != expectedKey {
		return ErrProfileIdentity
	}
	cfg.SharedSubnets, err = conf.NormalizeSharedSubnets(subnets)
	if err != nil {
		return err
	}
	return cfg.Save(true)
}

func (s *ManagerService) setAllowedIPs(name, expectedKey string, prefixes, subnets []string, method MethodType, allowRestart bool) (saved, restarted bool, err error) {
	if s.elevatedToken == 0 {
		return false, false, windows.ERROR_ACCESS_DENIED
	}
	if len(prefixes) == 0 {
		return false, false, errors.New("no routes are selected")
	}
	if !conf.TunnelNameIsValid(name) {
		return false, false, errors.New("invalid tunnel name")
	}
	tunnelOperations.Lock()
	defer tunnelOperations.Unlock()
	cfg, err := conf.LoadFromName(name)
	if err != nil {
		return false, false, err
	}
	if expectedKey == "" || cfg.Interface.PrivateKey.Public().String() != expectedKey {
		return false, false, ErrProfileIdentity
	}
	if len(cfg.Peers) != 1 {
		return false, false, fmt.Errorf("route editing requires a profile with one peer")
	}
	switch method {
	case SetAllowedIPsAndSubnetsMethodType:
		cfg.SharedSubnets, err = conf.NormalizeSharedSubnets(subnets)
	case SetAllowedIPsAndLocalSubnetsMethodType:
		cfg.LocalSharedSubnets, err = conf.NormalizeSharedSubnets(subnets)
	}
	if err != nil {
		return false, false, err
	}
	allowed := make([]conf.IPCidr, 0, len(prefixes))
	for _, text := range prefixes {
		prefix, err := netip.ParsePrefix(text)
		if err != nil {
			return false, false, fmt.Errorf("invalid route %q", text)
		}
		prefix = prefix.Masked()
		address := prefix.Addr()
		var ip net.IP
		if address.Is4() {
			raw := address.As4()
			ip = net.IP(raw[:])
		} else {
			raw := address.As16()
			ip = net.IP(raw[:])
		}
		allowed = append(allowed, conf.IPCidr{IP: ip, Cidr: uint8(prefix.Bits())})
	}
	cfg.Peers[0].AllowedIPs = allowed
	if err := cfg.ValidateAppSelection(); err != nil {
		return false, false, err
	}
	return s.changeConfig(name, name, allowRestart, func() error { return cfg.Save(true) })
}

func (s *ManagerService) Tunnels() ([]Tunnel, error) {
	names, err := conf.ListConfigNames()
	if err != nil {
		return nil, err
	}
	tunnels := make([]Tunnel, len(names))
	for i := 0; i < len(tunnels); i++ {
		tunnels[i].Name = names[i]
	}
	return tunnels, nil
	// TODO: account for running ones that aren't in the configuration store somehow
}

func (s *ManagerService) Quit(stopTunnelsOnQuit bool) (alreadyQuit bool, err error) {
	if s.elevatedToken == 0 {
		return false, windows.ERROR_ACCESS_DENIED
	}
	if !atomic.CompareAndSwapUint32(&haveQuit, 0, 1) {
		return true, nil
	}

	// Work around potential race condition of delivering messages to the wrong process by removing from notifications.
	managerServicesLock.Lock()
	s.eventLock.Lock()
	s.events = nil
	s.eventLock.Unlock()
	delete(managerServices, s)
	managerServicesLock.Unlock()

	if stopTunnelsOnQuit {
		names, err := conf.ListConfigNames()
		if err != nil {
			return false, err
		}
		for _, name := range names {
			UninstallTunnel(name)
		}
	}

	quitManagersChan <- struct{}{}
	return false, nil
}

func (s *ManagerService) TestDriverSetup(enable bool) (restart bool, err error) {
	if s.elevatedToken == 0 {
		return false, windows.ERROR_ACCESS_DENIED
	}
	if enable {
		return false, windows.ERROR_NOT_SUPPORTED
	}
	return appvpndriver.Rollback()
}

func (s *ManagerService) ServeConn(reader io.Reader, writer io.Writer) {
	decoder := gob.NewDecoder(reader)
	encoder := gob.NewEncoder(writer)
	for {
		var methodType MethodType
		err := decoder.Decode(&methodType)
		if err != nil {
			return
		}
		switch methodType {
		case StoredConfigMethodType:
			var tunnelName string
			err := decoder.Decode(&tunnelName)
			if err != nil {
				return
			}
			config, retErr := s.StoredConfig(tunnelName)
			if config == nil {
				config = &conf.Config{}
			}
			err = encoder.Encode(*config)
			if err != nil {
				return
			}
			err = encoder.Encode(errToString(retErr))
			if err != nil {
				return
			}
		case RuntimeConfigMethodType:
			var tunnelName string
			err := decoder.Decode(&tunnelName)
			if err != nil {
				return
			}
			config, retErr := s.RuntimeConfig(tunnelName)
			if config == nil {
				config = &conf.Config{}
			}
			err = encoder.Encode(*config)
			if err != nil {
				return
			}
			err = encoder.Encode(errToString(retErr))
			if err != nil {
				return
			}
		case StartMethodType, StopMethodType:
			var tunnelName, key string
			if decoder.Decode(&tunnelName) != nil || decoder.Decode(&key) != nil {
				return
			}
			retErr := s.setRunning(tunnelName, key, methodType == StartMethodType)
			err = encoder.Encode(errToString(retErr))
			if err != nil {
				return
			}
		case WaitForStopMethodType:
			var tunnelName string
			err := decoder.Decode(&tunnelName)
			if err != nil {
				return
			}
			retErr := s.WaitForStop(tunnelName)
			err = encoder.Encode(errToString(retErr))
			if err != nil {
				return
			}
		case DeleteMethodType:
			var tunnelName string
			err := decoder.Decode(&tunnelName)
			if err != nil {
				return
			}
			retErr := s.Delete(tunnelName)
			err = encoder.Encode(errToString(retErr))
			if err != nil {
				return
			}
		case StateMethodType:
			var tunnelName string
			err := decoder.Decode(&tunnelName)
			if err != nil {
				return
			}
			state, retErr := s.State(tunnelName)
			err = encoder.Encode(state)
			if err != nil {
				return
			}
			err = encoder.Encode(errToString(retErr))
			if err != nil {
				return
			}
		case GlobalStateMethodType:
			state := s.GlobalState()
			err = encoder.Encode(state)
			if err != nil {
				return
			}
		case CreateMethodType, CreateWithoutOverwriteMethodType:
			var config conf.Config
			err := decoder.Decode(&config)
			if err != nil {
				return
			}
			tunnel, retErr := s.Create(&config, methodType == CreateMethodType)
			if tunnel == nil {
				tunnel = &Tunnel{}
			}
			err = encoder.Encode(tunnel)
			if err != nil {
				return
			}
			err = encoder.Encode(errToString(retErr))
			if err != nil {
				return
			}
		case SetAppExclusionsMethodType, SetAppSelectionMethodType, SetAppRoutingMethodType, ApplyAppRoutingMethodType:
			var name, key string
			var apps, offApps []string
			var vpnOnly, disabled bool
			if decoder.Decode(&name) != nil || decoder.Decode(&key) != nil || decoder.Decode(&apps) != nil {
				return
			}
			hasSwitches := methodType == SetAppRoutingMethodType || methodType == ApplyAppRoutingMethodType
			if hasSwitches && decoder.Decode(&offApps) != nil {
				return
			}
			if methodType != SetAppExclusionsMethodType && decoder.Decode(&vpnOnly) != nil {
				return
			}
			if hasSwitches && decoder.Decode(&disabled) != nil {
				return
			}
			appliedLive, retErr := s.setAppSelection(name, key, apps, offApps, vpnOnly, disabled)
			if methodType == ApplyAppRoutingMethodType && encoder.Encode(appliedLive) != nil {
				return
			}
			err = encoder.Encode(errToString(retErr))
			if err != nil {
				return
			}
		case SetAllowedIPsMethodType, SetAllowedIPsAndSubnetsMethodType, SetAllowedIPsAndLocalSubnetsMethodType:
			var name, expectedKey string
			var prefixes, subnets []string
			var allowRestart bool
			if decoder.Decode(&name) != nil || decoder.Decode(&expectedKey) != nil || decoder.Decode(&prefixes) != nil {
				return
			}
			if methodType != SetAllowedIPsMethodType && decoder.Decode(&subnets) != nil {
				return
			}
			if decoder.Decode(&allowRestart) != nil {
				return
			}
			saved, restarted, retErr := s.setAllowedIPs(name, expectedKey, prefixes, subnets, methodType, allowRestart)
			if encoder.Encode(saved) != nil || encoder.Encode(restarted) != nil || encoder.Encode(errToString(retErr)) != nil {
				return
			}
		case SetSharedSubnetsMethodType:
			var name, key string
			var subnets []string
			if decoder.Decode(&name) != nil || decoder.Decode(&key) != nil || decoder.Decode(&subnets) != nil {
				return
			}
			err = encoder.Encode(errToString(s.setSharedSubnets(name, key, subnets)))
			if err != nil {
				return
			}
		case ReplaceConfigMethodType:
			var name, expectedKey string
			var config conf.Config
			if decoder.Decode(&name) != nil || decoder.Decode(&expectedKey) != nil || decoder.Decode(&config) != nil {
				return
			}
			saved, restarted, retErr := s.replaceConfig(name, expectedKey, &config)
			if encoder.Encode(saved) != nil || encoder.Encode(restarted) != nil || encoder.Encode(errToString(retErr)) != nil {
				return
			}
		case PublicKeyMethodType:
			var name, key string
			if decoder.Decode(&name) != nil {
				return
			}
			var retErr error
			if !conf.TunnelNameIsValid(name) {
				retErr = errors.New("invalid tunnel name")
			} else {
				config, err := conf.LoadFromName(name)
				retErr = err
				if err == nil {
					key = config.Interface.PrivateKey.Public().String()
				}
			}
			if encoder.Encode(key) != nil || encoder.Encode(errToString(retErr)) != nil {
				return
			}
		case TunnelsMethodType:
			tunnels, retErr := s.Tunnels()
			err = encoder.Encode(tunnels)
			if err != nil {
				return
			}
			err = encoder.Encode(errToString(retErr))
			if err != nil {
				return
			}
		case TestDriverSetupMethodType:
			var enable bool
			if decoder.Decode(&enable) != nil {
				return
			}
			restart, retErr := s.TestDriverSetup(enable)
			if encoder.Encode(restart) != nil || encoder.Encode(errToString(retErr)) != nil {
				return
			}
		case QuitMethodType:
			var stopTunnelsOnQuit bool
			err := decoder.Decode(&stopTunnelsOnQuit)
			if err != nil {
				return
			}
			alreadyQuit, retErr := s.Quit(stopTunnelsOnQuit)
			err = encoder.Encode(alreadyQuit)
			if err != nil {
				return
			}
			err = encoder.Encode(errToString(retErr))
			if err != nil {
				return
			}
		default:
			return
		}
	}
}

func IPCServerListen(reader, writer, events *os.File, elevatedToken windows.Token) {
	service := &ManagerService{
		events:        events,
		elevatedToken: elevatedToken,
	}

	go func() {
		managerServicesLock.Lock()
		managerServices[service] = true
		managerServicesLock.Unlock()
		service.ServeConn(reader, writer)
		managerServicesLock.Lock()
		service.eventLock.Lock()
		service.events = nil
		service.eventLock.Unlock()
		delete(managerServices, service)
		managerServicesLock.Unlock()
	}()
}

func notifyAll(notificationType NotificationType, adminOnly bool, ifaces ...any) {
	if len(managerServices) == 0 {
		return
	}

	var buf bytes.Buffer
	encoder := gob.NewEncoder(&buf)
	err := encoder.Encode(notificationType)
	if err != nil {
		return
	}
	for _, iface := range ifaces {
		err = encoder.Encode(iface)
		if err != nil {
			return
		}
	}

	managerServicesLock.RLock()
	for m := range managerServices {
		if m.elevatedToken == 0 && adminOnly {
			continue
		}
		go func(m *ManagerService) {
			m.eventLock.Lock()
			defer m.eventLock.Unlock()
			if m.events != nil {
				m.events.SetWriteDeadline(time.Now().Add(time.Second))
				m.events.Write(buf.Bytes())
			}
		}(m)
	}
	managerServicesLock.RUnlock()
}

func errToString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func IPCServerNotifyTunnelChange(name string, state TunnelState, err error) {
	notifyAll(TunnelChangeNotificationType, false, name, state, trackedTunnelsGlobalState(), errToString(err))
}

func IPCServerNotifyTunnelsChange() {
	notifyAll(TunnelsChangeNotificationType, false)
}

func IPCServerNotifyManagerStopping() {
	notifyAll(ManagerStoppingNotificationType, false)
	time.Sleep(time.Millisecond * 200)
}
