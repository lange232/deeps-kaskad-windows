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

const appGuardName = "DEEPS KASKAD app guard"

var appVPNGuardLayer = windows.GUID{Data1: 0x18407eee, Data2: 0x56ef, Data3: 0x49ff, Data4: [8]byte{0x89, 0x52, 0xe9, 0xb9, 0x6a, 0xe0, 0x2d, 0xf1}}
var ivpnSublayerKey = windows.GUID{Data1: 0xd267063d, Data2: 0xed71, Data3: 0x4b65, Data4: [8]byte{0x8c, 0xbd, 0x87, 0x62, 0x96, 0x17, 0x4f, 0x6b}}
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
	session       uintptr
	udpPolicies   []windows.GUID
	udpPoliciesV6 []windows.GUID
	vpnUDP        *vpnUDPRouting
	v6Paths       []string
	v6Luid        uint64
	v6Excluded    bool
	v6Installed   bool
	v6Retry       UDPPolicyRetry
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
		return installUDPBatch(paths, luid, luid, false)
	})
	if rules.vpnUDP.rules != nil {
		rules.vpnUDP.rules.RefreshIPv6()
	}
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

func appGuardDisplayName(layer *wtFwpmSublayer0) string {
	if layer == nil || layer.displayData.name == nil {
		return ""
	}
	return windows.UTF16PtrToString(layer.displayData.name)
}

func appGuardAction(displayName string, weight uint16) (bool, error) {
	if displayName != appGuardName {
		return false, fmt.Errorf("app guard sublayer has unexpected owner %q", displayName)
	}
	if weight == ^uint16(0) {
		return false, nil
	}
	return true, nil
}

type namedSublayerWeight struct {
	name   string
	weight uint16
}

func appGuardPriorityError(guardWeight uint16, drivers []namedSublayerWeight) error {
	if guardWeight != ^uint16(0) {
		return fmt.Errorf("app guard weight %d is not maximum %d", guardWeight, ^uint16(0))
	}
	for _, driver := range drivers {
		if driver.weight >= guardWeight {
			return fmt.Errorf("%s sublayer weight %d is not below app guard weight %d", driver.name, driver.weight, guardWeight)
		}
	}
	return nil
}

func ensureAppGuardLayer() error {
	// A non-persistent shared sublayer allows two separate dynamic sessions
	// to reference it. It has no effect after their filters disappear.
	shared, err := createWfpSessionWithFlags(0)
	if err != nil {
		return err
	}
	defer fwpmEngineClose0(shared)
	layer, err := sublayerByKey(shared, appVPNGuardLayer)
	if err != nil {
		return err
	}
	if layer == nil {
		err = registerSublayer(shared, nil, appVPNGuardLayer, appGuardName, "", ^uint16(0))
		var layerErr *wfpCodeError
		if err == nil {
			created, err := sublayerByKey(shared, appVPNGuardLayer)
			if err != nil {
				return err
			}
			if created == nil {
				return errors.New("app guard sublayer missing after creation")
			}
			createdName := appGuardDisplayName(created)
			createdWeight := created.weight
			fwpmFreeMemory0(unsafe.Pointer(&created))
			if createdName != appGuardName {
				return fmt.Errorf("app guard sublayer has unexpected owner %q", createdName)
			}
			log.Printf("app guard created; weight=%d", createdWeight)
			return nil
		}
		if !errors.As(err, &layerErr) || layerErr.code != fwpErrAlreadyExists {
			return err
		}
		layer, err = sublayerByKey(shared, appVPNGuardLayer)
		if err != nil {
			return err
		}
		if layer == nil {
			return errors.New("app guard sublayer disappeared during registration")
		}
	}
	displayName := appGuardDisplayName(layer)
	weight := layer.weight
	fwpmFreeMemory0(unsafe.Pointer(&layer))
	migrate, err := appGuardAction(displayName, weight)
	if err != nil {
		return err
	}
	if !migrate {
		return nil
	}
	log.Printf("app guard migration: weight %d -> %d", weight, ^uint16(0))
	err = runTransaction(shared, func(session uintptr) error {
		current, err := sublayerByKey(session, appVPNGuardLayer)
		if err != nil {
			return err
		}
		if current == nil {
			return errors.New("app guard sublayer disappeared before migration")
		}
		currentName := appGuardDisplayName(current)
		currentWeight := current.weight
		fwpmFreeMemory0(unsafe.Pointer(&current))
		migrate, err := appGuardAction(currentName, currentWeight)
		if err != nil {
			return err
		}
		if !migrate {
			return nil
		}
		if err := deleteSublayer(session, appVPNGuardLayer); err != nil {
			return err
		}
		return registerSublayer(session, nil, appVPNGuardLayer, appGuardName, "", ^uint16(0))
	})
	if err != nil {
		return fmt.Errorf("migrate app guard sublayer: %w", err)
	}
	layer, err = sublayerByKey(shared, appVPNGuardLayer)
	if err != nil {
		return err
	}
	if layer == nil {
		return errors.New("app guard sublayer missing after migration")
	}
	displayName = appGuardDisplayName(layer)
	weight = layer.weight
	fwpmFreeMemory0(unsafe.Pointer(&layer))
	if displayName != appGuardName || weight != ^uint16(0) {
		return fmt.Errorf("app guard migration left owner %q weight %d", displayName, weight)
	}
	log.Printf("app guard migrated; weight=%d", weight)
	return nil
}

// VerifyAppGuardPriority fails when the guard is not maximum weight or an
// active split-tunnel driver sublayer has equal or higher weight.
func VerifyAppGuardPriority() error {
	shared, err := createWfpSessionWithFlags(0)
	if err != nil {
		return err
	}
	defer fwpmEngineClose0(shared)
	guard, err := sublayerByKey(shared, appVPNGuardLayer)
	if err != nil {
		return err
	}
	if guard == nil {
		return errors.New("app guard sublayer is missing")
	}
	guardName := appGuardDisplayName(guard)
	guardWeight := guard.weight
	fwpmFreeMemory0(unsafe.Pointer(&guard))
	if guardName != appGuardName {
		return fmt.Errorf("app guard sublayer has unexpected owner %q", guardName)
	}
	known := []struct {
		name string
		key  windows.GUID
	}{
		{"Mullvad baseline", splitBaseline},
		{"Mullvad DNS", splitDNS},
		{"IVPN", ivpnSublayerKey},
	}
	drivers := make([]namedSublayerWeight, 0, len(known))
	for _, driver := range known {
		layer, err := sublayerByKey(shared, driver.key)
		if err != nil {
			return err
		}
		if layer == nil {
			continue
		}
		drivers = append(drivers, namedSublayerWeight{name: driver.name, weight: layer.weight})
		fwpmFreeMemory0(unsafe.Pointer(&layer))
	}
	return appGuardPriorityError(guardWeight, drivers)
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
			if err := addAppBindPermitV4(session, path); err != nil {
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

func appBindPermitConditionsV6(appID *wtFwpByteBlob, local *wtFwpV6AddrAndMask) []wtFwpmFilterCondition0 {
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
				_type: cFWP_V6_ADDR_MASK,
				value: uintptr(unsafe.Pointer(local)),
			},
		},
	}
}

func addAppBindPermitFilter(session uintptr, path string, layer windows.GUID, conditions []wtFwpmFilterCondition0) error {
	display, err := createWtFwpmDisplayData0("DEEPS KASKAD loopback bind permit", path)
	if err != nil {
		return err
	}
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
		layerKey:            layer,
	}
	return fwpmFilterAdd0(session, &filter, 0, nil)
}

// addAppBindPermitV4 installs a hard permit for IPv4 UDP wildcard binds. The
// split-tunnel drivers rewrite wildcard binds at bind-redirect; the hard
// permit keeps the socket unbound for loopback while explicit binds still
// reach the driver. TCP is not changed.
func addAppBindPermitV4(session uintptr, path string) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	var appID *wtFwpByteBlob
	if err := fwpmGetAppIdFromFileName0(name, unsafe.Pointer(&appID)); err != nil {
		return err
	}
	defer fwpmFreeMemory0(unsafe.Pointer(&appID))
	return addAppBindPermitFilter(session, path, appVPNBindV4, appBindPermitConditions(appID))
}

// addAppBindPermitV6 installs the matching permit for IPv6 UDP wildcard binds
// only when IPv6 routing policies are active.
func addAppBindPermitV6(session uintptr, path string) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	var appID *wtFwpByteBlob
	if err := fwpmGetAppIdFromFileName0(name, unsafe.Pointer(&appID)); err != nil {
		return err
	}
	defer fwpmFreeMemory0(unsafe.Pointer(&appID))
	var local6 wtFwpV6AddrAndMask
	local6.prefixLength = 128
	var pin runtime.Pinner
	pin.Pin(&local6)
	defer pin.Unpin()
	return addAppBindPermitFilter(session, path, appVPNBindV6, appBindPermitConditionsV6(appID, &local6))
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
