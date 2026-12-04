package firewall

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var appVPNGuardLayer = windows.GUID{Data1: 0x18407eee, Data2: 0x56ef, Data3: 0x49ff, Data4: [8]byte{0x89, 0x52, 0xe9, 0xb9, 0x6a, 0xe0, 0x2d, 0xf1}}
var appVPNNextHop = windows.GUID{Data1: 0x93ae8f5b, Data2: 0x7f6f, Data3: 0x4719, Data4: [8]byte{0x98, 0xc8, 0x14, 0xe9, 0x74, 0x29, 0xef, 0x04}}
var appVPNArrival = windows.GUID{Data1: 0x618a9b6d, Data2: 0x386b, Data3: 0x4136, Data4: [8]byte{0xad, 0x6e, 0xb5, 0x15, 0x87, 0xcf, 0xb1, 0xcd}}

// AppVPNRules owns a dynamic WFP session. Its filters disappear when the
// owner exits, including when Windows Installer stops the manager.
type AppVPNRules struct {
	session uintptr
}

func (rules *AppVPNRules) Close() {
	if rules != nil && rules.session != 0 {
		fwpmEngineClose0(rules.session)
		rules.session = 0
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
	// A non-persistent shared sublayer allows two separate dynamic sessions
	// to reference it. It has no effect after their filters disappear.
	shared, err := createWfpSessionWithFlags(0)
	if err != nil {
		return nil, err
	}
	defer fwpmEngineClose0(shared)
	err = registerSublayer(shared, nil, appVPNGuardLayer, "DEEPS KASKAD app guard", "", ^uint16(0))
	var layerErr *wfpCodeError
	if err != nil && !(errors.As(err, &layerErr) && layerErr.code == fwpErrAlreadyExists) {
		return nil, err
	}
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
		}
		return nil
	})
	if err != nil {
		rules.Close()
		return nil, err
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
