package firewall

import (
	"encoding/binary"
	"log"
	"net"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procFwpmSubLayerDeleteByKey0 = modfwpuclnt.NewProc("FwpmSubLayerDeleteByKey0")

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
	session, err := createWfpSessionWithFlags(0)
	if err != nil {
		return err
	}
	err = runTransaction(session, func(session uintptr) error {
		if err := registerSublayer(session, nil, splitBaseline, "App split tunnel filters", ^uint16(0)); err != nil {
			return err
		}
		return registerSublayer(session, nil, splitDNS, "App split tunnel DNS filters", ^uint16(0)-1)
	})
	if err != nil {
		fwpmEngineClose0(session)
		return err
	}
	sharedSublayerSession = session
	return nil
}

func closeSharedSublayers() {
	if sharedSublayerSession == 0 {
		return
	}
	session := sharedSublayerSession
	sharedSublayerSession = 0
	defer fwpmEngineClose0(session)
	for _, key := range []*windows.GUID{&splitDNS, &splitBaseline} {
		code, _, _ := syscall.SyscallN(procFwpmSubLayerDeleteByKey0.Addr(), session, uintptr(unsafe.Pointer(key)))
		if code != 0 {
			log.Printf("Could not remove app split tunnel sublayer: %#x", code)
		}
	}
}
