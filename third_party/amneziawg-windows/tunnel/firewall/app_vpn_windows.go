package firewall

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"runtime"
	"slices"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var appVPNGuardLayer = windows.GUID{Data1: 0x18407eee, Data2: 0x56ef, Data3: 0x49ff, Data4: [8]byte{0x89, 0x52, 0xe9, 0xb9, 0x6a, 0xe0, 0x2d, 0xf1}}
var appVPNNextHop = windows.GUID{Data1: 0x93ae8f5b, Data2: 0x7f6f, Data3: 0x4719, Data4: [8]byte{0x98, 0xc8, 0x14, 0xe9, 0x74, 0x29, 0xef, 0x04}}
var appVPNArrival = windows.GUID{Data1: 0x618a9b6d, Data2: 0x386b, Data3: 0x4136, Data4: [8]byte{0xad, 0x6e, 0xb5, 0x15, 0x87, 0xcf, 0xb1, 0xcd}}

// The IVPN split-tunnel driver rewrites bind(0.0.0.0) at these layers, which
// breaks loopback for the selected applications (CASC, game launchers). A
// hard permit with the same weight stops the driver's callout from modifying
// the bind request. IVPN redirects TCP at connect time; IPv4 UDP uses
// a connection policy once the destination is known.
var appVPNBindV4 = windows.GUID{Data1: 0x66978cad, Data2: 0xc704, Data3: 0x42ac, Data4: [8]byte{0x86, 0xac, 0x7c, 0x1a, 0x23, 0x1b, 0xd2, 0x53}}
var appVPNBindV6 = windows.GUID{Data1: 0xbef02c9c, Data2: 0x606b, Data3: 0x4536, Data4: [8]byte{0x8c, 0x26, 0x1c, 0x2f, 0xc7, 0xb6, 0x31, 0xd4}}

// AppVPNRules owns a dynamic WFP session. Its filters disappear when the
// owner exits, including when Windows Installer stops the manager.
type AppVPNRules struct {
	session     uintptr
	udpPolicies []windows.GUID
	vpnUDP      *vpnUDPRouting
}

type vpnUDPRouting struct {
	paths []string
	luid  uint64
	retry UDPPolicyRetry
	rules *AppVPNRules
}

// RefreshVPNOnlyUDP runs on the service loop, serialized with app changes.
func (rules *AppVPNRules) RefreshVPNOnlyUDP() {
	if rules == nil || rules.vpnUDP == nil {
		return
	}
	rules.vpnUDP.refresh(func(paths []string, luid uint64) (*AppVPNRules, error) {
		if err := checkUDPPolicySupport(); err != nil {
			return nil, err
		}
		return installUDPBatch(paths, luid, false)
	})
}

func (u *vpnUDPRouting) refresh(install func([]string, uint64) (*AppVPNRules, error)) {
	if u.rules != nil || !u.retry.Ready(time.Now()) {
		return
	}
	var err error
	u.rules, err = install(u.paths, u.luid)
	u.retry.Record(time.Now(), err, "VPN-only")
}

func (rules *AppVPNRules) Close() {
	if rules != nil && rules.session != 0 {
		if rules.vpnUDP != nil {
			rules.vpnUDP.rules.Close()
			rules.vpnUDP = nil
		}
		rules.closeSession(deleteUDPPolicy, fwpmEngineClose0)
	}
}

// InstallAppVPNRules blocks the selected executable paths when luid is zero.
// With a nonzero luid it installs a higher-weight, soft permit in the same
// sublayer, applicable only to that interface. The tunnel owns the permits;
// the manager's blocks remain in place if the tunnel process exits.
func InstallAppVPNRules(paths []string, luid uint64) (*AppVPNRules, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	if err := ensureAppGuardLayer(); err != nil {
		return nil, err
	}
	return installAppVPNFilters(paths, luid)
}

// EnsureAppGuardLayer creates the shared app guard sublayer before a split
// driver registers its own sublayer, so the guard keeps higher WFP priority.
func EnsureAppGuardLayer() error {
	return ensureAppGuardLayer()
}

func ensureAppGuardLayer() error {
	// A non-persistent shared sublayer allows two separate dynamic sessions
	// to reference it. It has no effect after their filters disappear.
	shared, err := createWfpSessionWithFlags(0)
	if err != nil {
		return err
	}
	defer fwpmEngineClose0(shared)
	err = registerSublayer(shared, nil, appVPNGuardLayer, "DEEPS KASKAD app guard", "", ^uint16(0))
	var layerErr *wfpCodeError
	if err != nil && !(errors.As(err, &layerErr) && layerErr.code == fwpErrAlreadyExists) {
		return err
	}
	return nil
}

func installAppVPNFilters(paths []string, luid uint64) (*AppVPNRules, error) {
	session, err := createWfpSession()
	if err != nil {
		return nil, err
	}
	rules := &AppVPNRules{session: session}
	err = runTransaction(session, func(session uintptr) error {
		ownAppID, err := getCurrentProcessAppID()
		if err != nil {
			return err
		}
		defer fwpmFreeMemory0(unsafe.Pointer(&ownAppID))
		for _, path := range paths {
			if err := addAppVPNFilters(session, path, ownAppID, luid); err != nil {
				// A selected application may have been uninstalled since the
				// profile was saved. Its missing file cannot send traffic, and
				// failing here would keep the whole tunnel down.
				if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
					log.Printf("VPN-only application %q is not installed; skipping its rule", path)
					continue
				}
				return fmt.Errorf("install VPN-only rules for %q: %w", path, err)
			}
			if err := addAppBindPermits(session, path); err != nil {
				return fmt.Errorf("install loopback bind permits for %q: %w", path, err)
			}
			if err := addAppLoopbackPermits(session, path); err != nil {
				return fmt.Errorf("install loopback permits for %q: %w", path, err)
			}
		}
		return nil
	})
	if err != nil {
		rules.Close()
		return nil, err
	}
	// The guard transaction must succeed independently of optional routing.
	// Only the tunnel owns a live interface; manager blocks have a zero LUID.
	if luid != 0 {
		rules.vpnUDP = &vpnUDPRouting{paths: slices.Clone(paths), luid: luid}
		rules.RefreshVPNOnlyUDP()
	}
	return rules, nil
}

func addAppVPNFilters(session uintptr, path string, ownAppID *wtFwpByteBlob, luid uint64) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	var appID *wtFwpByteBlob
	if err := fwpmGetAppIdFromFileName0(name, unsafe.Pointer(&appID)); err != nil {
		return err
	}
	defer fwpmFreeMemory0(unsafe.Pointer(&appID))
	if bytes.Equal(unsafe.Slice(appID.data, appID.size), unsafe.Slice(ownAppID.data, ownAppID.size)) {
		return errors.New("the VPN client cannot route its own transport through itself")
	}
	display, err := createWtFwpmDisplayData0("DEEPS KASKAD VPN-only application", path)
	if err != nil {
		return err
	}
	conditions := []wtFwpmFilterCondition0{{
		fieldKey:  cFWPM_CONDITION_ALE_APP_ID,
		matchType: cFWP_MATCH_EQUAL,
		conditionValue: wtFwpConditionValue0{
			_type: cFWP_BYTE_BLOB_TYPE,
			value: uintptr(unsafe.Pointer(appID)),
		},
	}}
	filter := wtFwpmFilter0{
		displayData: *display,
		subLayerKey: appVPNGuardLayer,
		weight:      filterWeight(0),
		action:      wtFwpmAction0{_type: cFWP_ACTION_BLOCK},
	}
	if luid != 0 {
		var pinned runtime.Pinner
		pinned.Pin(&luid)
		defer pinned.Unpin()
		conditions = append(conditions, wtFwpmFilterCondition0{
			matchType: cFWP_MATCH_EQUAL,
			conditionValue: wtFwpConditionValue0{
				_type: cFWP_UINT64,
				value: uintptr(unsafe.Pointer(&luid)),
			},
		})
		filter.weight = filterWeight(15)
		filter.action._type = cFWP_ACTION_PERMIT
	}
	filter.numFilterConditions = uint32(len(conditions))
	filter.filterCondition = &conditions[0]
	for _, layer := range [...]struct{ key, interfaceKey windows.GUID }{
		{cFWPM_LAYER_ALE_AUTH_CONNECT_V4, appVPNNextHop},
		{cFWPM_LAYER_ALE_AUTH_CONNECT_V6, appVPNNextHop},
		{cFWPM_LAYER_ALE_AUTH_RECV_ACCEPT_V4, appVPNArrival},
		{cFWPM_LAYER_ALE_AUTH_RECV_ACCEPT_V6, appVPNArrival},
	} {
		filter.layerKey = layer.key
		if luid != 0 {
			conditions[1].fieldKey = layer.interfaceKey
		}
		if err := fwpmFilterAdd0(session, &filter, 0, nil); err != nil {
			return err
		}
	}
	return nil
}

func appBindPermitConditions(appID *wtFwpByteBlob) []wtFwpmFilterCondition0 {
	return []wtFwpmFilterCondition0{
		{
			fieldKey:  cFWPM_CONDITION_ALE_APP_ID,
			matchType: cFWP_MATCH_EQUAL,
			conditionValue: wtFwpConditionValue0{
				_type: cFWP_BYTE_BLOB_TYPE,
				value: uintptr(unsafe.Pointer(appID)),
			},
		},
		{
			fieldKey:  cFWPM_CONDITION_IP_PROTOCOL,
			matchType: cFWP_MATCH_EQUAL,
			conditionValue: wtFwpConditionValue0{
				_type: cFWP_UINT8, value: uintptr(cIPPROTO_UDP),
			},
		},
		{
			fieldKey:  cFWPM_CONDITION_IP_LOCAL_ADDRESS,
			matchType: cFWP_MATCH_EQUAL,
			conditionValue: wtFwpConditionValue0{
				_type: cFWP_UINT32, value: 0,
			},
		},
	}
}

// addAppBindPermits installs a hard permit for IPv4 UDP wildcard binds. The
// split-tunnel drivers rewrite wildcard binds at bind-redirect; the hard
// permit keeps the socket unbound for loopback while explicit binds still
// reach the driver. TCP and IPv6 are not changed.
func addAppBindPermits(session uintptr, path string) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	var appID *wtFwpByteBlob
	if err := fwpmGetAppIdFromFileName0(name, unsafe.Pointer(&appID)); err != nil {
		return err
	}
	defer fwpmFreeMemory0(unsafe.Pointer(&appID))

	display, err := createWtFwpmDisplayData0("DEEPS KASKAD loopback bind permit", path)
	if err != nil {
		return err
	}
	conditions := appBindPermitConditions(appID)
	// The split-tunnel driver uses an FWP_UINT64 weight of MAXUINT64; an
	// FWP_UINT8 weight would always lose inside the same layer.
	var maximum uint64 = ^uint64(0)
	filter := wtFwpmFilter0{
		displayData:         *display,
		flags:               cFWPM_FILTER_FLAG_CLEAR_ACTION_RIGHT,
		subLayerKey:         appVPNGuardLayer,
		weight:              wtFwpValue0{_type: cFWP_UINT64, value: uintptr(unsafe.Pointer(&maximum))},
		numFilterConditions: uint32(len(conditions)),
		filterCondition:     &conditions[0],
		action:              wtFwpmAction0{_type: cFWP_ACTION_PERMIT},
	}
	filter.layerKey = appVPNBindV4
	return fwpmFilterAdd0(session, &filter, 0, nil)
}

// addAppLoopbackPermits keeps the selected application's local sockets
// working. The kill-switch blocks all of its traffic outside the tunnel, and
// loopback has no tunnel interface, so without this hard permit CASC and game
// socket pairs fail with access denied.
func addAppLoopbackPermits(session uintptr, path string) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	var appID *wtFwpByteBlob
	if err := fwpmGetAppIdFromFileName0(name, unsafe.Pointer(&appID)); err != nil {
		return err
	}
	defer fwpmFreeMemory0(unsafe.Pointer(&appID))
	display, err := createWtFwpmDisplayData0("DEEPS KASKAD loopback permit", path)
	if err != nil {
		return err
	}
	conditions := []wtFwpmFilterCondition0{
		{
			fieldKey:  cFWPM_CONDITION_ALE_APP_ID,
			matchType: cFWP_MATCH_EQUAL,
			conditionValue: wtFwpConditionValue0{
				_type: cFWP_BYTE_BLOB_TYPE,
				value: uintptr(unsafe.Pointer(appID)),
			},
		},
		{
			fieldKey:  cFWPM_CONDITION_FLAGS,
			matchType: cFWP_MATCH_FLAGS_ALL_SET,
			conditionValue: wtFwpConditionValue0{
				_type: cFWP_UINT32,
				value: uintptr(cFWP_CONDITION_FLAG_IS_LOOPBACK),
			},
		},
	}
	filter := wtFwpmFilter0{
		displayData:         *display,
		flags:               cFWPM_FILTER_FLAG_CLEAR_ACTION_RIGHT,
		subLayerKey:         appVPNGuardLayer,
		weight:              filterWeight(15),
		numFilterConditions: uint32(len(conditions)),
		filterCondition:     &conditions[0],
		action:              wtFwpmAction0{_type: cFWP_ACTION_PERMIT},
	}
	for _, layer := range [...]windows.GUID{
		cFWPM_LAYER_ALE_AUTH_CONNECT_V4,
		cFWPM_LAYER_ALE_AUTH_CONNECT_V6,
		cFWPM_LAYER_ALE_AUTH_RECV_ACCEPT_V4,
		cFWPM_LAYER_ALE_AUTH_RECV_ACCEPT_V6,
	} {
		filter.layerKey = layer
		if err := fwpmFilterAdd0(session, &filter, 0, nil); err != nil {
			return err
		}
	}
	return nil
}
