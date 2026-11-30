package conf

import (
	"slices"
	"testing"
)

func TestSharedSubnetMetadata(t *testing.T) {
	const config = "[Interface]\n"
	withSubnets, err := packSharedSubnets(config, []string{
		"10.204.0.8/24", "10.204.0.0/24",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := packSharedSubnets(config, []string{"fd00::8/64"}); err == nil {
		t.Fatal("accepted an IPv6 shared subnet")
	}
	packed, err := packAppSelection(withSubnets, []string{`C:\Apps\example.exe`}, nil, true, false)
	if err != nil {
		t.Fatal(err)
	}
	payload, apps, _, vpnOnly, _, err := unpackAppSelection(string(packed))
	if err != nil || !vpnOnly || len(apps) != 1 {
		t.Fatalf("application metadata lost: %v", err)
	}
	payload, prefixes, err := unpackSharedSubnets(payload)
	if err != nil || payload != config || !slices.Equal(prefixes, []string{"10.204.0.0/24"}) {
		t.Fatalf("subnet metadata: payload=%q prefixes=%v err=%v", payload, prefixes, err)
	}
}

func TestSharedSubnetRejectsDefaultAndInvalid(t *testing.T) {
	for _, value := range []string{"0.0.0.0/0", "::/0", "fd00::/64", "10.204.0.8", "invalid"} {
		if _, err := NormalizeSharedSubnets([]string{value}); err == nil {
			t.Fatalf("accepted %q", value)
		}
	}
	if _, _, err := unpackSharedSubnets(sharedSubnetsPrefix + "not-json\n[Interface]\n"); err == nil {
		t.Fatal("accepted corrupt subnet metadata")
	}
}
