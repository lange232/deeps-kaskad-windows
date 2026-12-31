package firewall

import (
	"errors"
	"fmt"
	"log"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ErrUDPPolicyUnsupported = errors.New("UDP connection policies unsupported")
	addConnectionPolicy     = modfwpuclnt.NewProc("FwpmConnectionPolicyAdd0")
	deleteConnectionPolicy  = modfwpuclnt.NewProc("FwpmConnectionPolicyDeleteByKey0")
)

// UDPPolicyRetry belongs to one selection and interface. A zero value is
// ready immediately. Only report the first failure and subsequent recovery.
type UDPPolicyRetry struct {
	next    time.Time
	delay   time.Duration
	stopped bool
}

func (r UDPPolicyRetry) Ready(now time.Time) bool {
	return !r.stopped && !now.Before(r.next)
}

func (r *UDPPolicyRetry) Record(now time.Time, err error, mode string) {
	r.record(now, err, mode, "IPv4")
}

func (r *UDPPolicyRetry) RecordIPv6(now time.Time, err error, mode string) {
	r.record(now, err, mode, "IPv6")
}

func (r *UDPPolicyRetry) record(now time.Time, err error, mode, family string) {
	if err == nil {
		if r.delay != 0 {
			log.Printf("%s %s UDP routing recovered", mode, family)
		}
		*r = UDPPolicyRetry{}
		return
	}
	r.stopped = errors.Is(err, ErrUDPPolicyUnsupported) || errors.Is(err, errRoutePoliciesDisabled)
	if r.delay == 0 || r.stopped {
		log.Printf("%s %s UDP routing unavailable: %v", mode, family, err)
	}
	r.delay = min(time.Minute, max(2*time.Second, 2*r.delay))
	r.next = now.Add(r.delay)
}

// Windows SDK fwpmtypes.h and fwptypes.h. The provider context union holds
// a pointer to FWPM_NETWORK_CONNECTION_POLICY_SETTINGS0 for this type.
const (
	networkConnectionPolicyContext = 13
	nextHopInterface               = 1
)

type connectionPolicyContext struct {
	key          windows.GUID
	display      wtFwpmDisplayData0
	flags        uint32
	providerKey  *windows.GUID
	providerData wtFwpByteBlob
	contextType  uint32
	settings     *connectionPolicySettings
	id           uint64
}

type connectionPolicySettings struct {
	count uint32
	items *connectionPolicySetting
}

type connectionPolicySetting struct {
	kind  uint32
	value wtFwpValue0
}

// UDP bind redirection cannot distinguish local traffic from VPN traffic.
// Match the destination separately for every outbound route decision, even
// on an unconnected socket that also sends to the loopback interface.
func udpPolicyConditions(app *wtFwpByteBlob, loopback *wtFwpV4AddrAndMask) []wtFwpmFilterCondition0 {
	*loopback = wtFwpV4AddrAndMask{addr: 0x7f000000, mask: 0xff000000}
	return []wtFwpmFilterCondition0{
		{fieldKey: cFWPM_CONDITION_ALE_APP_ID, matchType: cFWP_MATCH_EQUAL,
			conditionValue: wtFwpConditionValue0{_type: cFWP_BYTE_BLOB_TYPE, value: uintptr(unsafe.Pointer(app))}},
		{fieldKey: cFWPM_CONDITION_IP_PROTOCOL, matchType: cFWP_MATCH_EQUAL,
			conditionValue: wtFwpConditionValue0{_type: cFWP_UINT8, value: uintptr(cIPPROTO_UDP)}},
		{fieldKey: cFWPM_CONDITION_IP_REMOTE_ADDRESS, matchType: cFWP_MATCH_NOT_EQUAL,
			conditionValue: wtFwpConditionValue0{_type: cFWP_V4_ADDR_MASK, value: uintptr(unsafe.Pointer(loopback))}},
	}
}

// InstallExcludedUDP preserves wildcard binds only after Windows has accepted
// the corresponding uplink policies. No authorization filters are changed.
func InstallExcludedUDP(paths []string, luid, luid6 uint64) (*AppVPNRules, error) {
	if luid == 0 || len(paths) == 0 {
		return nil, windows.ERROR_INVALID_PARAMETER
	}
	if err := checkUDPPolicySupport(); err != nil {
		return nil, err
	}
	if err := ensureAppGuardLayer(); err != nil {
		return nil, err
	}
	return installUDPBatch(paths, luid, luid6, true)
}

// Use a dedicated dynamic session so a partial batch can be rolled back
// even if a key cannot be deleted while the VPN guards are still needed.
func installUDPBatch(paths []string, luid, luid6 uint64, excluded bool) (*AppVPNRules, error) {
	session, err := createWfpSession()
	if err != nil {
		return nil, err
	}
	rules := &AppVPNRules{session: session, v6Paths: append([]string(nil), paths...), v6Luid: luid6, v6Excluded: excluded}
	if err := addUDPBatch(paths, excluded, func(path string) error {
		return rules.addUDPPolicy(path, luid)
	}, rules.Close); err != nil {
		return nil, err
	}
	if !excluded {
		return rules, nil
	}
	err = runTransaction(session, func(session uintptr) error {
		for _, path := range paths {
			if err := addAppBindPermitV4(session, path); err != nil {
				return fmt.Errorf("%q: %w", path, err)
			}
		}
		return nil
	})
	if err != nil {
		rules.Close()
		return nil, err
	}
	return rules, nil
}

func checkIPv6UDPPolicySupport() error {
	if runtime.GOARCH != "amd64" {
		return ErrUDPPolicyUnsupported
	}
	if err := addConnectionPolicy.Find(); err != nil {
		return fmt.Errorf("%w: connection policy add API unavailable: %w", ErrUDPPolicyUnsupported, err)
	}
	if err := deleteConnectionPolicy.Find(); err != nil {
		return fmt.Errorf("%w: connection policy delete API unavailable: %w", ErrUDPPolicyUnsupported, err)
	}
	return checkRoutePolicies(windows.AF_INET6)
}

func checkUDPPolicySupport() error {
	// The weight argument is a UINT64. Only the x64 ABI has been tested.
	if runtime.GOARCH != "amd64" {
		return ErrUDPPolicyUnsupported
	}
	if err := addConnectionPolicy.Find(); err != nil {
		return fmt.Errorf("%w: connection policy add API unavailable: %w", ErrUDPPolicyUnsupported, err)
	}
	if err := deleteConnectionPolicy.Find(); err != nil {
		return fmt.Errorf("%w: connection policy delete API unavailable: %w", ErrUDPPolicyUnsupported, err)
	}
	// Windows can accept policies without applying them. Check the active
	// stack before installing any policies or overriding the driver's bind.
	return checkRoutePolicies(windows.AF_INET)
}

func addUDPBatch(paths []string, excluded bool, add func(string) error, rollback func()) error {
	for _, path := range paths {
		if err := add(path); err != nil {
			if !excluded && (errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND)) {
				continue
			}
			rollback()
			return fmt.Errorf("%q: %w", path, err)
		}
	}
	return nil
}

func (rules *AppVPNRules) addUDPPolicy(path string, luid uint64) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	var app *wtFwpByteBlob
	if err := fwpmGetAppIdFromFileName0(name, unsafe.Pointer(&app)); err != nil {
		return err
	}
	defer fwpmFreeMemory0(unsafe.Pointer(&app))
	key, err := windows.GenerateGUID()
	if err != nil {
		return err
	}
	display, err := createWtFwpmDisplayData0("DEEPS KASKAD app UDP", path)
	if err != nil {
		return err
	}
	// The WFP value union stores pointers as uintptr. Keep their targets
	// stable until the synchronous API has copied the policy.
	var loopback wtFwpV4AddrAndMask
	var pinned runtime.Pinner
	pinned.Pin(&loopback)
	pinned.Pin(&luid)
	defer pinned.Unpin()
	conditions := udpPolicyConditions(app, &loopback)
	setting := connectionPolicySetting{kind: nextHopInterface,
		value: wtFwpValue0{_type: cFWP_UINT64, value: uintptr(unsafe.Pointer(&luid))}}
	ctx := connectionPolicyContext{
		key: key, display: *display, contextType: networkConnectionPolicyContext,
		settings: &connectionPolicySettings{count: 1, items: &setting},
	}
	// FWP_IP_VERSION_V4, weight 1, default security descriptor.
	code, _, _ := addConnectionPolicy.Call(rules.session, uintptr(unsafe.Pointer(&ctx)),
		0, 1, uintptr(len(conditions)), uintptr(unsafe.Pointer(&conditions[0])), 0)
	if code != 0 {
		return &wfpCodeError{"FwpmConnectionPolicyAdd0", "app UDP", uint32(code)}
	}
	rules.udpPolicies = append(rules.udpPolicies, key)
	return nil
}

func ipv6UDPPolicyConditions(app *wtFwpByteBlob, loopback *wtFwpV6AddrAndMask) []wtFwpmFilterCondition0 {
	*loopback = wtFwpV6AddrAndMask{addr: [16]byte{15: 1}, prefixLength: 128}
	return []wtFwpmFilterCondition0{
		{fieldKey: cFWPM_CONDITION_ALE_APP_ID, matchType: cFWP_MATCH_EQUAL,
			conditionValue: wtFwpConditionValue0{_type: cFWP_BYTE_BLOB_TYPE, value: uintptr(unsafe.Pointer(app))}},
		{fieldKey: cFWPM_CONDITION_IP_PROTOCOL, matchType: cFWP_MATCH_EQUAL,
			conditionValue: wtFwpConditionValue0{_type: cFWP_UINT8, value: uintptr(cIPPROTO_UDP)}},
		{fieldKey: cFWPM_CONDITION_IP_REMOTE_ADDRESS, matchType: cFWP_MATCH_NOT_EQUAL,
			conditionValue: wtFwpConditionValue0{_type: cFWP_V6_ADDR_MASK, value: uintptr(unsafe.Pointer(loopback))}},
	}
}

func (rules *AppVPNRules) addIPv6UDPPolicy(path string, luid uint64) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	var app *wtFwpByteBlob
	if err := fwpmGetAppIdFromFileName0(name, unsafe.Pointer(&app)); err != nil {
		return err
	}
	defer fwpmFreeMemory0(unsafe.Pointer(&app))
	key, err := windows.GenerateGUID()
	if err != nil {
		return err
	}
	display, err := createWtFwpmDisplayData0("DEEPS KASKAD app UDP6", path)
	if err != nil {
		return err
	}
	var loopback6 wtFwpV6AddrAndMask
	var pinned runtime.Pinner
	pinned.Pin(&loopback6)
	pinned.Pin(&luid)
	defer pinned.Unpin()
	conditions := ipv6UDPPolicyConditions(app, &loopback6)
	setting := connectionPolicySetting{kind: nextHopInterface,
		value: wtFwpValue0{_type: cFWP_UINT64, value: uintptr(unsafe.Pointer(&luid))}}
	ctx := connectionPolicyContext{
		key: key, display: *display, contextType: networkConnectionPolicyContext,
		settings: &connectionPolicySettings{count: 1, items: &setting},
	}
	// FWP_IP_VERSION_V6, weight 1, default security descriptor.
	code, _, _ := addConnectionPolicy.Call(rules.session, uintptr(unsafe.Pointer(&ctx)),
		1, 1, uintptr(len(conditions)), uintptr(unsafe.Pointer(&conditions[0])), 0)
	if code != 0 {
		return &wfpCodeError{"FwpmConnectionPolicyAdd0", "app UDP6", uint32(code)}
	}
	log.Printf("IPv6 app UDP policy installed for %q nextHop=%d", path, luid)
	rules.udpPoliciesV6 = append(rules.udpPoliciesV6, key)
	return nil
}

var (
	ipv6PolicySupport    = checkIPv6UDPPolicySupport
	addIPv6UDPPolicyHook = (*AppVPNRules).addIPv6UDPPolicy
	addIPv6PermitsHook   = (*AppVPNRules).addIPv6BindPermits
	deleteIPv6PolicyHook = deleteUDPPolicy
)

func (rules *AppVPNRules) refreshIPv6With(install func(*AppVPNRules) error) {
	if rules == nil || rules.session == 0 || rules.v6Luid == 0 || len(rules.v6Paths) == 0 || rules.v6Installed {
		return
	}
	now := time.Now()
	if !rules.v6Retry.Ready(now) {
		return
	}
	err := install(rules)
	rules.v6Retry.RecordIPv6(now, err, "Application")
}

// RefreshIPv6 installs IPv6 UDP policies and the matching loopback permits
// independently of IPv4. A failure keeps the IPv4 rules and is retried later.
func (rules *AppVPNRules) RefreshIPv6() {
	rules.refreshIPv6With(func(rules *AppVPNRules) error {
		return rules.installIPv6Policies()
	})
}

func (rules *AppVPNRules) addIPv6BindPermits(paths []string) error {
	return runTransaction(rules.session, func(session uintptr) error {
		for _, path := range paths {
			if err := addAppBindPermitV6(session, path); err != nil {
				return fmt.Errorf("%q: %w", path, err)
			}
		}
		return nil
	})
}

func (rules *AppVPNRules) installIPv6Policies() error {
	if len(rules.udpPoliciesV6) != 0 {
		if err := rules.removeIPv6Policies(); err != nil {
			return fmt.Errorf("cleanup previous IPv6 policies: %w", err)
		}
	}
	if err := ipv6PolicySupport(); err != nil {
		return err
	}
	installed := make([]string, 0, len(rules.v6Paths))
	for _, path := range rules.v6Paths {
		if err := addIPv6UDPPolicyHook(rules, path, rules.v6Luid); err != nil {
			if !rules.v6Excluded && (errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND)) {
				continue
			}
			rules.v6Installed = false
			cleanupErr := rules.removeIPv6Policies()
			return errors.Join(fmt.Errorf("%q: %w", path, err), cleanupErr)
		}
		installed = append(installed, path)
	}
	if err := addIPv6PermitsHook(rules, installed); err != nil {
		rules.v6Installed = false
		cleanupErr := rules.removeIPv6Policies()
		return errors.Join(fmt.Errorf("install IPv6 loopback bind permits: %w", err), cleanupErr)
	}
	rules.v6Installed = true
	return nil
}

func (rules *AppVPNRules) removeIPv6Policies() error {
	if len(rules.udpPoliciesV6) == 0 {
		return nil
	}
	pending := rules.udpPoliciesV6[:0]
	for i := range rules.udpPoliciesV6 {
		key := &rules.udpPoliciesV6[i]
		if code := deleteIPv6PolicyHook(rules.session, key); code != 0 {
			log.Printf("Removing app IPv6 UDP policy %v failed: %#x", *key, code)
			pending = append(pending, *key)
		}
	}
	rules.udpPoliciesV6 = pending
	if len(pending) != 0 {
		return fmt.Errorf("%d IPv6 UDP policies still present", len(pending))
	}
	return nil
}

func deleteUDPPolicy(session uintptr, key *windows.GUID) uint32 {
	code, _, _ := deleteConnectionPolicy.Call(session, uintptr(unsafe.Pointer(key)))
	return uint32(code)
}

func (rules *AppVPNRules) closeSession(remove func(uintptr, *windows.GUID) uint32, closeEngine func(uintptr) error) {
	// Most callers release the owner immediately after Close. Retry once
	// before returning, without delaying service shutdown indefinitely.
	for attempt := 0; attempt < 2; attempt++ {
		rules.removeUDPPolicies(remove)
		pending := len(rules.udpPolicies) + len(rules.udpPoliciesV6)
		if err := closeEngine(rules.session); err != nil {
			log.Printf("Closing app WFP session failed (attempt %d, %d pending UDP policies): %v", attempt+1, pending, err)
			continue
		}
		rules.session = 0
		rules.udpPolicies = nil
		rules.udpPoliciesV6 = nil
		return
	}
}

func removePolicyKeys(session uintptr, keys []windows.GUID, remove func(uintptr, *windows.GUID) uint32) []windows.GUID {
	pending := keys[:0]
	for i := range keys {
		key := &keys[i]
		if code := remove(session, key); code != 0 {
			log.Printf("Removing app UDP policy %v failed: %#x", *key, code)
			pending = append(pending, *key)
		}
	}
	return pending
}

func (rules *AppVPNRules) removeUDPPolicies(remove func(uintptr, *windows.GUID) uint32) {
	rules.udpPolicies = removePolicyKeys(rules.session, rules.udpPolicies, remove)
	rules.udpPoliciesV6 = removePolicyKeys(rules.session, rules.udpPoliciesV6, remove)
}
