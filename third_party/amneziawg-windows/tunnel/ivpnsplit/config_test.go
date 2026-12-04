package ivpnsplit

import (
	"bytes"
	"net"
	"testing"
)

func TestEncodeAddresses(t *testing.T) {
	cfg := Config{
		PublicIPv4: net.IPv4(192, 0, 2, 10),
		TunnelIPv4: net.IPv4(10, 0, 0, 2),
	}
	got, err := cfg.encodeAddresses()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != addressConfigSize {
		t.Fatalf("address config size = %d, want %d", len(got), addressConfigSize)
	}
	if !bytes.Equal(got[0:4], []byte{192, 0, 2, 10}) {
		t.Fatalf("IPv4 public = %v", got[0:4])
	}
	if !bytes.Equal(got[4:8], []byte{10, 0, 0, 2}) {
		t.Fatalf("IPv4 tunnel = %v", got[4:8])
	}
	if !bytes.Equal(got[8:40], make([]byte, 32)) {
		t.Fatalf("IPv6 fields are not zero: %v", got[8:40])
	}
}

func TestEncodeAddressesVPNOnlySwaps(t *testing.T) {
	cfg := Config{
		PublicIPv4: net.IPv4(192, 0, 2, 10),
		TunnelIPv4: net.IPv4(10, 0, 0, 2),
		PublicIPv6: net.ParseIP("2001:db8::10"),
		TunnelIPv6: net.ParseIP("fd00::2"),
		Mode:       ModeVPNOnly,
	}
	got, err := cfg.encodeAddresses()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got[0:4], []byte{10, 0, 0, 2}) {
		t.Fatalf("IPv4 public = %v, want tunnel address", got[0:4])
	}
	if !bytes.Equal(got[4:8], []byte{192, 0, 2, 10}) {
		t.Fatalf("IPv4 tunnel = %v, want public address", got[4:8])
	}
	if !bytes.Equal(got[8:24], net.ParseIP("fd00::2").To16()) {
		t.Fatalf("IPv6 public = %v, want tunnel address", got[8:24])
	}
	if !bytes.Equal(got[24:40], net.ParseIP("2001:db8::10").To16()) {
		t.Fatalf("IPv6 tunnel = %v, want public address", got[24:40])
	}
}

func TestEncodeAddressesRequiresIPv4(t *testing.T) {
	tests := []Config{
		{TunnelIPv4: net.IPv4(10, 0, 0, 2)},
		{PublicIPv4: net.IPv4(192, 0, 2, 10)},
		{PublicIPv4: net.ParseIP("2001:db8::1"), TunnelIPv4: net.IPv4(10, 0, 0, 2)},
	}
	for i, cfg := range tests {
		if _, err := cfg.encodeAddresses(); err == nil {
			t.Errorf("config %d was accepted without valid IPv4 addresses", i)
		}
	}
}

func TestEncodeAddressesRejectsWrongIPv6(t *testing.T) {
	cfg := Config{
		PublicIPv4: net.IPv4(192, 0, 2, 10),
		TunnelIPv4: net.IPv4(10, 0, 0, 2),
		TunnelIPv6: net.IPv4(10, 0, 0, 3),
	}
	if _, err := cfg.encodeAddresses(); err == nil {
		t.Fatal("IPv4 address was accepted in the IPv6 field")
	}
}

func TestEncodeAddressesRejectsUnknownMode(t *testing.T) {
	cfg := Config{
		PublicIPv4: net.IPv4(192, 0, 2, 10),
		TunnelIPv4: net.IPv4(10, 0, 0, 2),
		Mode:       Mode(42),
	}
	if _, err := cfg.encodeAddresses(); err == nil {
		t.Fatal("unknown mode was accepted")
	}
}

func TestStateFromBytes(t *testing.T) {
	state, err := stateFromBytes([]byte{1, 0, 1})
	if err != nil {
		t.Fatal(err)
	}
	if !state.Monitor || state.Splitting || !state.ConfigOK {
		t.Fatalf("unexpected state: %+v", state)
	}
	if _, err := stateFromBytes([]byte{1, 0}); err == nil {
		t.Fatal("short state was accepted")
	}
}

func TestStartupConfigDoesNotUseAnUplink(t *testing.T) {
	cfg := StartupConfig([]string{`C:\app.exe`})
	wire, err := cfg.encodeAddresses()
	if err != nil {
		t.Fatalf("encodeAddresses: %v", err)
	}
	if got := wire[0:4]; !bytes.Equal(got, []byte{192, 0, 2, 255}) {
		t.Fatalf("redirect target = %v, want the reserved dead address", got)
	}
	if got := wire[4:8]; !bytes.Equal(got, []byte{127, 0, 0, 1}) {
		t.Fatalf("fallback address = %v, want loopback", got)
	}
}
