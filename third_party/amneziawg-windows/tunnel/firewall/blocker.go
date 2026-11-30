/* SPDX-License-Identifier: MIT
 *
 * Copyright (C) 2019-2021 WireGuard LLC. All Rights Reserved.
 */

package firewall

import (
	"errors"
	"fmt"
	"net"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

type wfpObjectInstaller func(uintptr) error

// Fundamental WireGuard specific WFP objects.
type baseObjects struct {
	provider windows.GUID
	filters  windows.GUID
}

var wfpSession uintptr

var sharedSublayerSession uintptr

var splitBaseline = windows.GUID{Data1: 0x2e0eaf54, Data2: 0x9695, Data3: 0x4bbc, Data4: [8]byte{0x80, 0x91, 0x8d, 0xf7, 0xa9, 0x42, 0x39, 0x04}}
var splitDNS = windows.GUID{Data1: 0x757fe5aa, Data2: 0x9168, Data3: 0x4e81, Data4: [8]byte{0x80, 0x17, 0x1f, 0x74, 0xc6, 0xb1, 0x7a, 0x33}}
var appVPNBaseline = windows.GUID{Data1: 0x1cc21d88, Data2: 0xab55, Data3: 0x4207, Data4: [8]byte{0x87, 0x8c, 0x80, 0xc8, 0xe2, 0x39, 0xc7, 0x91}}
var appVPNDNS = windows.GUID{Data1: 0x45c6c7ae, Data2: 0x2128, Data3: 0x46fa, Data4: [8]byte{0xa6, 0x91, 0x34, 0xee, 0x30, 0x06, 0xf2, 0x7b}}

// SplitTunnelSublayers returns the baseline and DNS GUIDs in the order
// expected by the split tunnel driver's initialization request.
func SplitTunnelSublayers(vpnOnly bool) [2]windows.GUID {
	if vpnOnly {
		return [2]windows.GUID{appVPNBaseline, appVPNDNS}
	}
	return [2]windows.GUID{splitBaseline, splitDNS}
}

func createWfpSession() (uintptr, error) {
	return createWfpSessionWithFlags(cFWPM_SESSION_FLAG_DYNAMIC)
}

func createWfpSessionWithFlags(flags wtFwpmSessionFlagsValue) (uintptr, error) {
	sessionDisplayData, err := createWtFwpmDisplayData0("WireGuard", "WireGuard session")
	if err != nil {
		return 0, wrapErr(err)
	}

	session := wtFwpmSession0{
		displayData:          *sessionDisplayData,
		flags:                flags,
		txnWaitTimeoutInMSec: windows.INFINITE,
	}

	sessionHandle := uintptr(0)

	err = fwpmEngineOpen0(nil, cRPC_C_AUTHN_WINNT, nil, &session, unsafe.Pointer(&sessionHandle))
	if err != nil {
		return 0, wrapErr(err)
	}

	return sessionHandle, nil
}

func registerBaseObjects(session uintptr, splitTunnel bool) (*baseObjects, error) {
	bo := &baseObjects{}
	var err error
	bo.provider, err = windows.GenerateGUID()
	if err != nil {
		return nil, wrapErr(err)
	}
	bo.filters, err = windows.GenerateGUID()
	if err != nil {
		return nil, wrapErr(err)
	}
	if splitTunnel {
		bo.filters = splitBaseline
	}

	//
	// Register provider.
	//
	{
		displayData, err := createWtFwpmDisplayData0("WireGuard", "WireGuard provider")
		if err != nil {
			return nil, wrapErr(err)
		}
		provider := wtFwpmProvider0{
			providerKey: bo.provider,
			displayData: *displayData,
		}
		err = fwpmProviderAdd0(session, &provider, 0)
		if err != nil {
			// TODO: cleanup entire call chain of these if failure?
			return nil, wrapErr(err)
		}
	}

	//
	if !splitTunnel {
		if err := registerSublayer(session, &bo.provider, bo.filters, "WireGuard filters", "Permissive and blocking filters", ^uint16(0)); err != nil {
			return nil, err
		}
	}

	return bo, nil
}

func registerSublayer(session uintptr, provider *windows.GUID, key windows.GUID, name, description string, weight uint16) error {
	displayData, err := createWtFwpmDisplayData0(name, description)
	if err != nil {
		return wrapErr(err)
	}
	layer := wtFwpmSublayer0{
		subLayerKey: key,
		displayData: *displayData,
		providerKey: provider,
		weight:      weight,
	}
	// Read the returned code directly: WFP does not always set last error, and
	// the generated wrapper then reports a misleading EINVAL.
	code, _, _ := syscall.SyscallN(procFwpmSubLayerAdd0.Addr(), session, uintptr(unsafe.Pointer(&layer)), 0)
	if code != 0 {
		return &wfpCodeError{call: "FwpmSubLayerAdd0", name: name, code: uint32(code)}
	}
	return nil
}

// wfpCodeError keeps the real WFP status instead of a stale last error.
type wfpCodeError struct {
	call, name string
	code       uint32
}

func (e *wfpCodeError) Error() string {
	return fmt.Sprintf("%s(%q) failed: %#x", e.call, e.name, e.code)
}

func EnableFirewall(luid uint64, doNotRestrict bool, restrictToDNSServers []net.IP) error {
	return enableFirewall(luid, doNotRestrict, restrictToDNSServers, false, nil)
}

func EnableSplitTunnelFirewall(luid uint64, restrictToDNSServers []net.IP, managementIP net.IP) error {
	return enableFirewall(luid, false, restrictToDNSServers, true, managementIP)
}

func enableFirewall(luid uint64, doNotRestrict bool, restrictToDNSServers []net.IP, splitTunnel bool, managementIP net.IP) error {
	if wfpSession != 0 {
		return errors.New("The firewall has already been enabled")
	}

	session, err := createWfpSession()
	if err != nil {
		return wrapErr(err)
	}
	if splitTunnel {
		err = openSharedSublayers(false)
		if err != nil {
			fwpmEngineClose0(session)
			return err
		}
	}

	objectInstaller := func(session uintptr) error {
		baseObjects, err := registerBaseObjects(session, splitTunnel)
		if err != nil {
			return wrapErr(err)
		}

		err = permitWireGuardService(session, baseObjects, 15)
		if err != nil {
			return wrapErr(err)
		}
		if managementIP != nil {
			if err := permitManagementSSH(session, baseObjects, managementIP); err != nil {
				return wrapErr(err)
			}
		}

		if !doNotRestrict {
			if len(restrictToDNSServers) > 0 {
				err = blockDNS(restrictToDNSServers, session, baseObjects, 15, 14)
				if err != nil {
					return wrapErr(err)
				}
			}

			err = permitLoopback(session, baseObjects, 13)
			if err != nil {
				return wrapErr(err)
			}

			err = permitTunInterface(session, baseObjects, 12, luid)
			if err != nil {
				return wrapErr(err)
			}

			err = permitDHCPIPv4(session, baseObjects, 12)
			if err != nil {
				return wrapErr(err)
			}

			err = permitDHCPIPv6(session, baseObjects, 12)
			if err != nil {
				return wrapErr(err)
			}

			err = permitNdp(session, baseObjects, 12)
			if err != nil {
				return wrapErr(err)
			}

			/* TODO: actually evaluate if this does anything and if we need this. It's layer 2; our other rules are layer 3.
			 *  In other words, if somebody complains, try enabling it. For now, keep it off.
			err = permitHyperV(session, baseObjects, 12)
			if err != nil {
				return wrapErr(err)
			}
			*/

			err = blockAll(session, baseObjects, 0)
			if err != nil {
				return wrapErr(err)
			}
		}

		return nil
	}

	err = runTransaction(session, objectInstaller)
	if err != nil {
		fwpmEngineClose0(session)
		closeSharedSublayers()
		return wrapErr(err)
	}

	wfpSession = session
	return nil
}

func DisableFirewall() {
	if wfpSession != 0 {
		fwpmEngineClose0(wfpSession)
		wfpSession = 0
	}
	closeSharedSublayers()
}
