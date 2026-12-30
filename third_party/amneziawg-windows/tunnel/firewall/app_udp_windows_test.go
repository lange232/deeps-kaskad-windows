package firewall

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"testing"
	"testing/synctest"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
)

func TestVPNOnlyUDPRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		u := vpnUDPRouting{paths: []string{"app"}, luid: 42}
		calls := 0
		install := func(paths []string, luid uint64) (*AppVPNRules, error) {
			if !slices.Equal(paths, u.paths) || luid != 42 {
				t.Fatal("wrong request")
			}
			calls++
			if calls == 1 {
				return nil, windows.ERROR_ACCESS_DENIED
			}
			return &AppVPNRules{}, nil
		}
		u.refresh(install)
		u.refresh(install)
		if calls != 1 || u.rules != nil {
			t.Fatal("retry before deadline")
		}
		time.Sleep(2 * time.Second)
		u.refresh(install)
		time.Sleep(time.Minute)
		u.refresh(install)
		if calls != 2 || u.rules == nil {
			t.Fatal("retry did not converge")
		}
	})
}

func TestUDPPolicyRetry(t *testing.T) {
	now := time.Now()
	var r UDPPolicyRetry
	for _, seconds := range []int{2, 4, 8, 16, 32, 60, 60} {
		if !r.Ready(now) {
			t.Fatal("retry not ready")
		}
		r.Record(now, errRoutePoliciesUnknown, "test")
		now = now.Add(time.Duration(seconds) * time.Second)
		if r.Ready(now.Add(-time.Nanosecond)) {
			t.Fatal("early retry")
		}
	}
	r.Record(now, nil, "test")
	if r != (UDPPolicyRetry{}) {
		t.Fatal("recovery did not reset retry state")
	}
	for _, err := range []error{errRoutePoliciesDisabled, errors.Join(ErrUDPPolicyUnsupported, windows.ERROR_PROC_NOT_FOUND)} {
		r = UDPPolicyRetry{}
		r.Record(now, err, "test")
		if r.Ready(now.Add(24 * time.Hour)) {
			t.Fatal("permanent failure retried")
		}
	}
}

func TestUDPBatchRollback(t *testing.T) {
	for _, excluded := range []bool{false, true} {
		for _, cause := range []error{windows.ERROR_ACCESS_DENIED, windows.ERROR_FILE_NOT_FOUND} {
			var added []string
			closed := 0
			err := addUDPBatch([]string{"first", "second", "third"}, excluded, func(path string) error {
				if path == "second" {
					return cause
				}
				added = append(added, path)
				return nil
			}, func() { closed++ })
			if !excluded && cause == windows.ERROR_FILE_NOT_FOUND {
				if err != nil || closed != 0 || !slices.Equal(added, []string{"first", "third"}) {
					t.Fatal("missing VPN app should be skipped")
				}
			} else if !errors.Is(err, cause) || closed != 1 || !slices.Equal(added, []string{"first"}) {
				t.Fatalf("partial install: added=%v closed=%d err=%v", added, closed, err)
			}
		}
	}
}

func TestUDPDeletionFailure(t *testing.T) {
	rules := AppVPNRules{session: 7, udpPolicies: []windows.GUID{{Data1: 1}, {Data1: 2}, {Data1: 3}}}
	var deleted []uint32
	remove := func(session uintptr, key *windows.GUID) uint32 {
		if session != 7 {
			t.Fatal("wrong session")
		}
		deleted = append(deleted, key.Data1)
		if key.Data1 == 2 {
			return 5
		}
		return 0
	}
	attempts := 0
	rules.closeSession(remove, func(session uintptr) error {
		attempts++
		if session != 7 || len(rules.udpPolicies) != 1 || rules.udpPolicies[0].Data1 != 2 {
			t.Fatal("lost pending key before closing")
		}
		if attempts == 1 {
			return windows.ERROR_ACCESS_DENIED
		}
		return nil
	})
	if !slices.Equal(deleted, []uint32{1, 2, 3, 2}) || rules.session != 0 || rules.udpPolicies != nil {
		t.Fatal("unexpected cleanup", deleted)
	}
}

func TestActiveRoutePolicyQuery(t *testing.T) {
	for family, protocol := range map[int]string{windows.AF_INET: "ipv4", windows.AF_INET6: "ipv6"} {
		err := queryRoutePolicies(family, func(args ...string) ([]byte, error) {
			if !slices.Equal(args, []string{"interface", protocol, "show", "global", "store=active"}) {
				t.Fatalf("unexpected netsh command: %v", args)
			}
			return []byte("Route Policies : enabled"), nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := queryRoutePolicies(windows.AF_UNSPEC, nil); !errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		t.Fatal(err)
	}
	for _, cause := range []error{windows.ERROR_FILE_NOT_FOUND, windows.ERROR_ACCESS_DENIED, context.DeadlineExceeded} {
		err := queryRoutePolicies(windows.AF_INET, func(...string) ([]byte, error) { return []byte("Route Policies : enabled"), cause })
		if !errors.Is(err, errRoutePoliciesUnknown) || !errors.Is(err, cause) {
			t.Fatalf("accepted partial output or lost cause: %v", err)
		}
	}
}

func TestRoutePolicyOutput(t *testing.T) {
	for _, tc := range []struct {
		text string
		want error
	}{
		{"\ufeffRoute Policies   : Enabled\r\nOther : disabled\r\n", nil},
		{"Политики маршрутов : disabled\r\n", errRoutePoliciesDisabled},
		{"Route Policies : DISABLED", errRoutePoliciesDisabled},
		{"", errRoutePoliciesUnknown},
		{"Other Route Policies : enabled", errRoutePoliciesUnknown},
		{"Route Policies : enabled?", errRoutePoliciesUnknown},
		{"Route Policies : enabled\nRoute Policies : disabled", errRoutePoliciesUnknown},
		{"Route Policies : enabled\nПолитики маршрутов : enabled", errRoutePoliciesUnknown},
		{"Route Policies : unknown", errRoutePoliciesUnknown},
		{"routepolicies=enabled", errRoutePoliciesUnknown},
	} {
		if got := parseRoutePolicies([]byte(tc.text)); got != tc.want {
			t.Errorf("%q: got %v, want %v", tc.text, got, tc.want)
		}
	}
	for _, enc := range []encoding.Encoding{encoding.Nop, charmap.CodePage866, charmap.Windows1251, unicode.UTF16(unicode.LittleEndian, unicode.UseBOM)} {
		data, err := enc.NewEncoder().Bytes([]byte("Политики маршрутов    : enabled\r\n"))
		if err != nil {
			t.Fatal(err)
		}
		if err := parseRoutePolicies(data); err != nil {
			t.Errorf("%v: %v", enc, err)
		}
	}
}

func TestUDPPolicyLayoutAMD64(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("VPN-only routing requires the x64 driver")
	}
	var ctx connectionPolicyContext
	if unsafe.Sizeof(ctx) != 88 || unsafe.Offsetof(ctx.contextType) != 64 ||
		unsafe.Offsetof(ctx.settings) != 72 || unsafe.Offsetof(ctx.id) != 80 {
		t.Fatal("unexpected FWPM_PROVIDER_CONTEXT3 layout")
	}
	if unsafe.Sizeof(connectionPolicySettings{}) != 16 || unsafe.Sizeof(connectionPolicySetting{}) != 24 {
		t.Fatal("unexpected WFP connection policy settings layout")
	}
}

func TestAppBindPermitConditions(t *testing.T) {
	var app wtFwpByteBlob
	var pin runtime.Pinner
	pin.Pin(&app)
	defer pin.Unpin()
	got := appBindPermitConditions(&app)
	if len(got) != 3 {
		t.Fatalf("got %d conditions, want 3", len(got))
	}
	if got[0].fieldKey != cFWPM_CONDITION_ALE_APP_ID ||
		got[0].matchType != cFWP_MATCH_EQUAL ||
		got[0].conditionValue._type != cFWP_BYTE_BLOB_TYPE ||
		got[0].conditionValue.value != uintptr(unsafe.Pointer(&app)) {
		t.Fatal("bind permit must match the selected executable")
	}
	if got[1].fieldKey != cFWPM_CONDITION_IP_PROTOCOL ||
		got[1].matchType != cFWP_MATCH_EQUAL ||
		got[1].conditionValue._type != cFWP_UINT8 ||
		got[1].conditionValue.value != uintptr(cIPPROTO_UDP) {
		t.Fatal("bind permit must match only UDP")
	}
	if got[2].fieldKey != cFWPM_CONDITION_IP_LOCAL_ADDRESS ||
		got[2].matchType != cFWP_MATCH_EQUAL ||
		got[2].conditionValue._type != cFWP_UINT32 ||
		got[2].conditionValue.value != 0 {
		t.Fatal("bind permit must match only wildcard 0.0.0.0")
	}
}

func TestUDPPolicyScopesApplicationAndExcludesLoopback(t *testing.T) {
	var app wtFwpByteBlob
	var loopback wtFwpV4AddrAndMask
	var pin runtime.Pinner
	pin.Pin(&app)
	pin.Pin(&loopback)
	defer pin.Unpin()
	got := udpPolicyConditions(&app, &loopback)
	if len(got) != 3 || got[0].fieldKey != cFWPM_CONDITION_ALE_APP_ID ||
		got[0].matchType != cFWP_MATCH_EQUAL || got[0].conditionValue._type != cFWP_BYTE_BLOB_TYPE ||
		got[0].conditionValue.value != uintptr(unsafe.Pointer(&app)) {
		t.Fatal("policy must match only the selected executable")
	}
	if got[1].fieldKey != cFWPM_CONDITION_IP_PROTOCOL || got[1].matchType != cFWP_MATCH_EQUAL ||
		got[1].conditionValue._type != cFWP_UINT8 || got[1].conditionValue.value != 17 {
		t.Fatal("policy must match only UDP")
	}
	if got[2].fieldKey != cFWPM_CONDITION_IP_REMOTE_ADDRESS || got[2].matchType != cFWP_MATCH_NOT_EQUAL ||
		got[2].conditionValue._type != cFWP_V4_ADDR_MASK || got[2].conditionValue.value != uintptr(unsafe.Pointer(&loopback)) ||
		loopback.addr != 0x7f000000 || loopback.mask != 0xff000000 {
		t.Fatal("policy must exclude 127.0.0.0/8")
	}
}
