/* SPDX-License-Identifier: MIT
 *
 * Copyright (C) 2019-2021 WireGuard LLC. All Rights Reserved.
 */

package firewall

import (
	"errors"
	"net"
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

var splitBaseline = windows.GUID{Data1: 0xc78056ff, Data2: 0x2bc1, Data3: 0x4211, Data4: [8]byte{0xaa, 0xdd, 0x7f, 0x35, 0x8d, 0xef, 0x20, 0x2d}}
var splitDNS = windows.GUID{Data1: 0x60090787, Data2: 0xcca1, Data3: 0x4937, Data4: [8]byte{0xaa, 0xce, 0x51, 0x25, 0x6e, 0xf4, 0x81, 0xf3}}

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
		if err := registerSublayer(session, &bo.provider, bo.filters, "WireGuard filters", ^uint16(0)); err != nil {
			return nil, err
		}
	}

	return bo, nil
}

func registerSublayer(session uintptr, provider *windows.GUID, key windows.GUID, name string, weight uint16) error {
	displayData, err := createWtFwpmDisplayData0(name, "")
	if err != nil {
		return wrapErr(err)
	}
	layer := wtFwpmSublayer0{
		subLayerKey: key,
		displayData: *displayData,
		providerKey: provider,
		weight:      weight,
	}
	return wrapErr(fwpmSubLayerAdd0(session, &layer, 0))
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
		err = openSharedSublayers()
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
