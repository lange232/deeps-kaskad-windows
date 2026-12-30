package firewall

import (
	"encoding/binary"
	"errors"
	"log"
	"net"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	fwpErrSubLayerNotFound = 0x80320007
	fwpErrAlreadyExists    = 0x80320009
)

var procFwpmSubLayerGetByKey0 = modfwpuclnt.NewProc("FwpmSubLayerGetByKey0")
var procFwpmSubLayerDeleteByKey0 = modfwpuclnt.NewProc("FwpmSubLayerDeleteByKey0")

// createdSharedSublayers lists only the sublayers this session created, so
// shutdown never removes a sublayer owned by another VPN client.
var createdSharedSublayers []windows.GUID

// sublayerByKey returns a WFP-allocated copy for the caller to free, or nil
// when the sublayer does not exist.
func sublayerByKey(session uintptr, key windows.GUID) (*wtFwpmSublayer0, error) {
	var layer *wtFwpmSublayer0
	code, _, _ := syscall.SyscallN(procFwpmSubLayerGetByKey0.Addr(), session,
		uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&layer)))
	switch uint32(code) {
	case 0:
		return layer, nil
	case fwpErrSubLayerNotFound:
		return nil, nil
	default:
		return nil, &wfpCodeError{call: "FwpmSubLayerGetByKey0", name: "app split tunnel", code: uint32(code)}
	}
}

func deleteSublayer(session uintptr, key windows.GUID) error {
	code, _, _ := syscall.SyscallN(procFwpmSubLayerDeleteByKey0.Addr(), session, uintptr(unsafe.Pointer(&key)))
	if code != 0 {
		return &wfpCodeError{call: "FwpmSubLayerDeleteByKey0", name: "app split tunnel", code: uint32(code)}
	}
	return nil
}

func sublayerExists(session uintptr, key windows.GUID) (bool, error) {
	layer, err := sublayerByKey(session, key)
	if err != nil {
		return false, err
	}
	if layer == nil {
		return false, nil
	}
	// FwpmFreeMemory0 zeroes the pointer, so remember existence first.
	fwpmFreeMemory0(unsafe.Pointer(&layer))
	return true, nil
}

func ensureSharedSublayer(session uintptr, key windows.GUID, name, description string, weight uint16) error {
	exists, err := sublayerExists(session, key)
	if err != nil {
		return err
	}
	if exists {
		log.Printf("Reusing existing WFP sublayer %q", name)
		return nil
	}
	err = registerSublayer(session, nil, key, name, description, weight)
	var failure *wfpCodeError
	if errors.As(err, &failure) && failure.code == fwpErrAlreadyExists {
		log.Printf("WFP sublayer %q already exists", name)
		return nil
	}
	if err != nil {
		return err
	}
	createdSharedSublayers = append(createdSharedSublayers, key)
	return nil
}

func permitManagementSSH(session uintptr, base *baseObjects, ip net.IP) error {
	conditions := []wtFwpmFilterCondition0{
		{fieldKey: cFWPM_CONDITION_IP_REMOTE_ADDRESS, matchType: cFWP_MATCH_EQUAL, conditionValue: wtFwpConditionValue0{_type: cFWP_UINT32, value: uintptr(binary.BigEndian.Uint32(ip.To4()))}},
		{fieldKey: cFWPM_CONDITION_IP_PROTOCOL, matchType: cFWP_MATCH_EQUAL, conditionValue: wtFwpConditionValue0{_type: cFWP_UINT8, value: uintptr(cIPPROTO_TCP)}},
		{fieldKey: cFWPM_CONDITION_IP_LOCAL_PORT, matchType: cFWP_MATCH_EQUAL, conditionValue: wtFwpConditionValue0{_type: cFWP_UINT16, value: 22}},
	}
	display, err := createWtFwpmDisplayData0("Permit test VM management SSH", "")
	if err != nil {
		return err
	}
	filter := wtFwpmFilter0{
		displayData: *display, providerKey: &base.provider, subLayerKey: base.filters,
		weight: filterWeight(15), flags: cFWPM_FILTER_FLAG_CLEAR_ACTION_RIGHT,
		numFilterConditions: uint32(len(conditions)), filterCondition: &conditions[0],
		action: wtFwpmAction0{_type: cFWP_ACTION_PERMIT},
	}
	for _, layer := range []windows.GUID{cFWPM_LAYER_ALE_AUTH_RECV_ACCEPT_V4, cFWPM_LAYER_ALE_AUTH_CONNECT_V4} {
		filter.layerKey = layer
		if err := fwpmFilterAdd0(session, &filter, 0, nil); err != nil {
			return err
		}
	}
	return nil
}

func openSharedSublayers() error {
	if sharedSublayerSession != 0 {
		return errors.New("application split tunnel sublayers are already enabled")
	}
	layers := SplitTunnelSublayers()
	const name = "App split tunnel"
	session, err := createWfpSessionWithFlags(0)
	if err != nil {
		return err
	}
	err = runTransaction(session, func(session uintptr) error {
		createdSharedSublayers = createdSharedSublayers[:0]
		if err := ensureSharedSublayer(session, layers[0], name+" filters", "Baseline application routing filters", ^uint16(0)); err != nil {
			return err
		}
		return ensureSharedSublayer(session, layers[1], name+" DNS filters", "DNS filters for application routing", ^uint16(0)-1)
	})
	if err != nil {
		createdSharedSublayers = createdSharedSublayers[:0]
		fwpmEngineClose0(session)
		return err
	}
	sharedSublayerSession = session
	return nil
}

func closeSharedSublayers() {
	if sharedSublayerSession == 0 {
		createdSharedSublayers = createdSharedSublayers[:0]
		return
	}
	session := sharedSublayerSession
	sharedSublayerSession = 0
	defer fwpmEngineClose0(session)
	for _, key := range createdSharedSublayers {
		if err := deleteSublayer(session, key); err != nil {
			log.Printf("Could not remove app split tunnel sublayer: %v", err)
		}
	}
	createdSharedSublayers = createdSharedSublayers[:0]
}
