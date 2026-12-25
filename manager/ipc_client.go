/* SPDX-License-Identifier: MIT
 *
 * Copyright (C) 2019-2022 WireGuard LLC. All Rights Reserved.
 */

package manager

import (
	"encoding/gob"
	"errors"
	"os"
	"sync"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
)

type Tunnel struct {
	Name string
}

type TunnelState int

const (
	TunnelUnknown TunnelState = iota
	TunnelStarted
	TunnelStopped
	TunnelStarting
	TunnelStopping
)

type NotificationType int

const (
	TunnelChangeNotificationType NotificationType = iota
	TunnelsChangeNotificationType
	ManagerStoppingNotificationType
)

type MethodType int

const (
	StoredConfigMethodType MethodType = iota
	_                                 // Former synchronous runtime configuration read.
	StartMethodType
	StopMethodType
	WaitForStopMethodType
	DeleteMethodType
	StateMethodType
	GlobalStateMethodType
	CreateMethodType
	TunnelsMethodType
	QuitMethodType
	_ // Former update-state method.
	_ // Former update method.
	CreateWithoutOverwriteMethodType
	SetAppExclusionsMethodType
	SetAllowedIPsMethodType
	ReplaceConfigMethodType
	PublicKeyMethodType
	SetAppSelectionMethodType
	SetAppRoutingMethodType
	SetAllowedIPsAndSubnetsMethodType
	SetSharedSubnetsMethodType
	TestDriverSetupMethodType
	SetAllowedIPsAndLocalSubnetsMethodType
	ApplyAppRoutingMethodType
	TunnelTrafficMethodType
	ReplaceConfigWithApprovalMethodType
)

var (
	rpcEncoder *gob.Encoder
	rpcDecoder *gob.Decoder
	rpcMutex   sync.Mutex
)

type TunnelChangeCallback struct {
	cb func(tunnel *Tunnel, state, globalState TunnelState, err error)
}

var tunnelChangeCallbacks = make(map[*TunnelChangeCallback]bool)

type TunnelsChangeCallback struct {
	cb func()
}

var tunnelsChangeCallbacks = make(map[*TunnelsChangeCallback]bool)

type ManagerStoppingCallback struct {
	cb func()
}

var managerStoppingCallbacks = make(map[*ManagerStoppingCallback]bool)

func InitializeIPCClient(reader, writer, events *os.File) {
	rpcDecoder = gob.NewDecoder(reader)
	rpcEncoder = gob.NewEncoder(writer)
	go func() {
		decoder := gob.NewDecoder(events)
		for {
			var notificationType NotificationType
			err := decoder.Decode(&notificationType)
			if err != nil {
				return
			}
			switch notificationType {
			case TunnelChangeNotificationType:
				var tunnel string
				err := decoder.Decode(&tunnel)
				if err != nil || len(tunnel) == 0 {
					continue
				}
				var state TunnelState
				err = decoder.Decode(&state)
				if err != nil {
					continue
				}
				var globalState TunnelState
				err = decoder.Decode(&globalState)
				if err != nil {
					continue
				}
				var errStr string
				err = decoder.Decode(&errStr)
				if err != nil {
					continue
				}
				var retErr error
				if len(errStr) > 0 {
					retErr = ipcErrorFromString(errStr)
				}
				if state == TunnelUnknown {
					continue
				}
				t := &Tunnel{tunnel}
				for cb := range tunnelChangeCallbacks {
					cb.cb(t, state, globalState, retErr)
				}
			case TunnelsChangeNotificationType:
				for cb := range tunnelsChangeCallbacks {
					cb.cb()
				}
			case ManagerStoppingNotificationType:
				for cb := range managerStoppingCallbacks {
					cb.cb()
				}

			}
		}
	}()
}

// ipcErrorFromString restores the package errors that callers identify with
// errors.Is after they crossed the string-only IPC protocol.
func ipcErrorFromString(text string) error {
	switch text {
	case ErrProfileIdentity.Error():
		return ErrProfileIdentity
	case ErrPanelKeyChanged.Error():
		return ErrPanelKeyChanged
	case ErrRestartApproval.Error():
		return ErrRestartApproval
	case ErrTunnelChanging.Error():
		return ErrTunnelChanging
	case ErrAppRoutingActive.Error():
		return ErrAppRoutingActive
	case ErrServiceStopTimeout.Error():
		return ErrServiceStopTimeout
	case ErrManagerAlreadyRunning.Error():
		return ErrManagerAlreadyRunning
	default:
		return errors.New(text)
	}
}

func rpcDecodeError() error {
	var str string
	err := rpcDecoder.Decode(&str)
	if err != nil {
		return err
	}
	if len(str) == 0 {
		return nil
	}
	return ipcErrorFromString(str)
}

func (t *Tunnel) StoredConfig() (c conf.Config, err error) {
	rpcMutex.Lock()
	defer rpcMutex.Unlock()

	err = rpcEncoder.Encode(StoredConfigMethodType)
	if err != nil {
		return
	}
	err = rpcEncoder.Encode(t.Name)
	if err != nil {
		return
	}
	err = rpcDecoder.Decode(&c)
	if err != nil {
		return
	}
	err = rpcDecodeError()
	return
}

func IPCClientTunnelTraffic() (samples map[string]TunnelTrafficSample, err error) {
	rpcMutex.Lock()
	defer rpcMutex.Unlock()

	err = rpcEncoder.Encode(TunnelTrafficMethodType)
	if err != nil {
		return
	}
	err = rpcDecoder.Decode(&samples)
	return
}

func (t *Tunnel) Start() error {
	return t.setRunning(StartMethodType, "")
}

func (t *Tunnel) Stop() error {
	return t.setRunning(StopMethodType, "")
}

// SetRunningForKey controls a panel profile only if its identity still matches.
func (t *Tunnel) SetRunningForKey(key string, running bool) error {
	if running {
		return t.setRunning(StartMethodType, key)
	}
	return t.setRunning(StopMethodType, key)
}

func (t *Tunnel) setRunning(method MethodType, key string) error {
	rpcMutex.Lock()
	defer rpcMutex.Unlock()
	if err := rpcEncoder.Encode(method); err != nil {
		return err
	}
	if err := rpcEncoder.Encode(t.Name); err != nil {
		return err
	}
	if err := rpcEncoder.Encode(key); err != nil {
		return err
	}
	return rpcDecodeError()
}

func (t *Tunnel) Toggle() (oldState TunnelState, err error) {
	oldState, err = t.State()
	if err != nil {
		oldState = TunnelUnknown
		return
	}
	if oldState == TunnelStarted {
		err = t.Stop()
	} else if oldState == TunnelStopped {
		err = t.Start()
	}
	return
}

func (t *Tunnel) WaitForStop() (err error) {
	rpcMutex.Lock()
	defer rpcMutex.Unlock()

	err = rpcEncoder.Encode(WaitForStopMethodType)
	if err != nil {
		return
	}
	err = rpcEncoder.Encode(t.Name)
	if err != nil {
		return
	}
	err = rpcDecodeError()
	return
}

func (t *Tunnel) Delete() (err error) {
	rpcMutex.Lock()
	defer rpcMutex.Unlock()

	err = rpcEncoder.Encode(DeleteMethodType)
	if err != nil {
		return
	}
	err = rpcEncoder.Encode(t.Name)
	if err != nil {
		return
	}
	err = rpcDecodeError()
	return
}

func (t *Tunnel) State() (tunnelState TunnelState, err error) {
	rpcMutex.Lock()
	defer rpcMutex.Unlock()

	err = rpcEncoder.Encode(StateMethodType)
	if err != nil {
		return
	}
	err = rpcEncoder.Encode(t.Name)
	if err != nil {
		return
	}
	err = rpcDecoder.Decode(&tunnelState)
	if err != nil {
		return
	}
	err = rpcDecodeError()
	return
}

func IPCClientGlobalState() (tunnelState TunnelState, err error) {
	rpcMutex.Lock()
	defer rpcMutex.Unlock()

	err = rpcEncoder.Encode(GlobalStateMethodType)
	if err != nil {
		return
	}
	err = rpcDecoder.Decode(&tunnelState)
	if err != nil {
		return
	}
	return
}

func IPCClientNewTunnel(conf *conf.Config) (tunnel Tunnel, err error) {
	return ipcClientCreateTunnel(conf, CreateMethodType)
}

func IPCClientImportNewTunnel(conf *conf.Config) (tunnel Tunnel, err error) {
	return ipcClientCreateTunnel(conf, CreateWithoutOverwriteMethodType)
}

func (t *Tunnel) SetAppSelection(key string, apps []string, offApps []string, vpnOnly, disabled bool) (appliedLive bool, err error) {
	rpcMutex.Lock()
	defer rpcMutex.Unlock()
	for _, arg := range []any{ApplyAppRoutingMethodType, t.Name, key, apps, offApps, vpnOnly, disabled} {
		if err := rpcEncoder.Encode(arg); err != nil {
			return false, err
		}
	}
	if err := rpcDecoder.Decode(&appliedLive); err != nil {
		return false, err
	}
	return appliedLive, rpcDecodeError()
}

func (t *Tunnel) PublicKey() (key string, err error) {
	rpcMutex.Lock()
	defer rpcMutex.Unlock()
	if err = rpcEncoder.Encode(PublicKeyMethodType); err != nil {
		return
	}
	if err = rpcEncoder.Encode(t.Name); err != nil {
		return
	}
	if err = rpcDecoder.Decode(&key); err != nil {
		return
	}
	err = rpcDecodeError()
	return
}

func (t *Tunnel) ApplyRoutes(key string, prefixes, localSubnets []string, allowRestart bool) (saved, restarted bool, err error) {
	return t.updateConfig(SetAllowedIPsAndLocalSubnetsMethodType, key, prefixes, localSubnets, allowRestart)
}

func (t *Tunnel) ApplyRoutesAndSubnets(key string, prefixes, subnets []string, allowRestart bool) (saved, restarted bool, err error) {
	return t.updateConfig(SetAllowedIPsAndSubnetsMethodType, key, prefixes, subnets, allowRestart)
}

// SetSharedSubnets saves the subnet policy without touching AllowedIPs or
// restarting a running tunnel.
func (t *Tunnel) SetSharedSubnets(key string, subnets []string) error {
	rpcMutex.Lock()
	defer rpcMutex.Unlock()
	for _, arg := range []any{SetSharedSubnetsMethodType, t.Name, key, subnets} {
		if err := rpcEncoder.Encode(arg); err != nil {
			return err
		}
	}
	return rpcDecodeError()
}

func (t *Tunnel) ReplaceConfig(key string, config *conf.Config, allowRestart bool) (saved, restarted bool, err error) {
	return t.updateConfig(ReplaceConfigWithApprovalMethodType, key, config, allowRestart)
}

func (t *Tunnel) updateConfig(method MethodType, key string, args ...any) (saved, restarted bool, err error) {
	rpcMutex.Lock()
	defer rpcMutex.Unlock()
	for _, arg := range append([]any{method, t.Name, key}, args...) {
		if err = rpcEncoder.Encode(arg); err != nil {
			return
		}
	}
	if err = rpcDecoder.Decode(&saved); err != nil {
		return
	}
	if err = rpcDecoder.Decode(&restarted); err != nil {
		return
	}
	err = rpcDecodeError()
	return
}

func ipcClientCreateTunnel(conf *conf.Config, method MethodType) (tunnel Tunnel, err error) {
	rpcMutex.Lock()
	defer rpcMutex.Unlock()

	err = rpcEncoder.Encode(method)
	if err != nil {
		return
	}
	err = rpcEncoder.Encode(*conf)
	if err != nil {
		return
	}
	err = rpcDecoder.Decode(&tunnel)
	if err != nil {
		return
	}
	err = rpcDecodeError()
	return
}

func IPCClientTunnels() (tunnels []Tunnel, err error) {
	rpcMutex.Lock()
	defer rpcMutex.Unlock()

	err = rpcEncoder.Encode(TunnelsMethodType)
	if err != nil {
		return
	}
	err = rpcDecoder.Decode(&tunnels)
	if err != nil {
		return
	}
	err = rpcDecodeError()
	return
}

func IPCClientQuit(stopTunnelsOnQuit bool) (alreadyQuit bool, err error) {
	rpcMutex.Lock()
	defer rpcMutex.Unlock()

	err = rpcEncoder.Encode(QuitMethodType)
	if err != nil {
		return
	}
	err = rpcEncoder.Encode(stopTunnelsOnQuit)
	if err != nil {
		return
	}
	err = rpcDecoder.Decode(&alreadyQuit)
	if err != nil {
		return
	}
	err = rpcDecodeError()
	return
}

// IPCClientTestDriverSetup rolls back Windows test signing and the
// bundled certificate. The manager runs it as SYSTEM because the UI process
// intentionally holds no privileges.
func IPCClientTestDriverSetup(enable bool) (restart bool, err error) {
	rpcMutex.Lock()
	defer rpcMutex.Unlock()

	err = rpcEncoder.Encode(TestDriverSetupMethodType)
	if err != nil {
		return
	}
	err = rpcEncoder.Encode(enable)
	if err != nil {
		return
	}
	err = rpcDecoder.Decode(&restart)
	if err != nil {
		return
	}
	err = rpcDecodeError()
	return
}

func IPCClientRegisterTunnelChange(cb func(tunnel *Tunnel, state, globalState TunnelState, err error)) *TunnelChangeCallback {
	s := &TunnelChangeCallback{cb}
	tunnelChangeCallbacks[s] = true
	return s
}

func (cb *TunnelChangeCallback) Unregister() {
	delete(tunnelChangeCallbacks, cb)
}

func IPCClientRegisterTunnelsChange(cb func()) *TunnelsChangeCallback {
	s := &TunnelsChangeCallback{cb}
	tunnelsChangeCallbacks[s] = true
	return s
}

func (cb *TunnelsChangeCallback) Unregister() {
	delete(tunnelsChangeCallbacks, cb)
}

func IPCClientRegisterManagerStopping(cb func()) *ManagerStoppingCallback {
	s := &ManagerStoppingCallback{cb}
	managerStoppingCallbacks[s] = true
	return s
}

func (cb *ManagerStoppingCallback) Unregister() {
	delete(managerStoppingCallbacks, cb)
}
