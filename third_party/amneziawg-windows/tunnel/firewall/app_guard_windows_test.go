package firewall

import "testing"

func TestAppGuardAction(t *testing.T) {
	if _, err := appGuardAction("someone else", ^uint16(0)); err == nil {
		t.Fatal("accepted a foreign sublayer owner")
	}
	migrate, err := appGuardAction(appGuardName, ^uint16(0))
	if err != nil || migrate {
		t.Fatalf("maximum-weight guard: migrate=%v, err=%v", migrate, err)
	}
	migrate, err = appGuardAction(appGuardName, 65533)
	if err != nil || !migrate {
		t.Fatalf("low-weight guard: migrate=%v, err=%v", migrate, err)
	}
}

func TestAppGuardPriorityError(t *testing.T) {
	if err := appGuardPriorityError(65533, nil); err == nil {
		t.Fatal("accepted a non-maximum guard weight")
	}
	if err := appGuardPriorityError(^uint16(0), []namedSublayerWeight{
		{name: "Mullvad baseline", weight: 65534},
		{name: "IVPN", weight: 65534},
	}); err != nil {
		t.Fatalf("driver below guard rejected: %v", err)
	}
	if err := appGuardPriorityError(^uint16(0), []namedSublayerWeight{
		{name: "Mullvad baseline", weight: 65535},
	}); err == nil {
		t.Fatal("accepted a driver sublayer equal to the guard")
	}
}
