package firewall

import (
	"errors"
	"fmt"
	"log"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	addConnectionPolicy    = modfwpuclnt.NewProc("FwpmConnectionPolicyAdd0")
	deleteConnectionPolicy = modfwpuclnt.NewProc("FwpmConnectionPolicyDeleteByKey0")
)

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
func InstallExcludedUDP(paths []string, luid uint64) (*AppVPNRules, error) {
	if luid == 0 || len(paths) == 0 {
		return nil, windows.ERROR_INVALID_PARAMETER
	}
	if err := checkUDPPolicySupport(); err != nil {
		return nil, err
	}
	if err := ensureAppGuardLayer(); err != nil {
		return nil, err
	}
	session, err := createWfpSession()
	if err != nil {
		return nil, err
	}
	rules := &AppVPNRules{session: session}
	for _, path := range paths {
		if err := rules.addUDPPolicy(path, luid); err != nil {
			rules.Close()
			return nil, fmt.Errorf("%q: %w", path, err)
		}
	}
	err = runTransaction(session, func(session uintptr) error {
		for _, path := range paths {
			if err := addAppBindPermits(session, path, true); err != nil {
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

func checkUDPPolicySupport() error {
	// The weight argument is a UINT64. Only the x64 ABI has been tested.
	if runtime.GOARCH != "amd64" {
		return windows.ERROR_NOT_SUPPORTED
	}
	if err := addConnectionPolicy.Find(); err != nil {
		return fmt.Errorf("connection policy add API unavailable: %w", err)
	}
	if err := deleteConnectionPolicy.Find(); err != nil {
		return fmt.Errorf("connection policy delete API unavailable: %w", err)
	}
	// Windows can accept policies without applying them. Check the active
	// stack before installing any policies or overriding the driver's bind.
	return checkRoutePolicies(windows.AF_INET)
}

func (rules *AppVPNRules) installUDPPolicies(paths []string, luid uint64) error {
	if err := checkUDPPolicySupport(); err != nil {
		return err
	}
	for _, path := range paths {
		if err := rules.addUDPPolicy(path, luid); err != nil {
			if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
				continue
			}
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

func (rules *AppVPNRules) removeUDPPolicies() {
	for i := range rules.udpPolicies {
		code, _, _ := deleteConnectionPolicy.Call(rules.session, uintptr(unsafe.Pointer(&rules.udpPolicies[i])))
		if code != 0 {
			log.Printf("Removing app UDP policy %v failed: %#x", rules.udpPolicies[i], code)
		}
	}
	rules.udpPolicies = nil
}
