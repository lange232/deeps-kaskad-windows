package firewall

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
)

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
