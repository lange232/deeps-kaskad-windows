package ui

import (
	"os"
	"runtime"
	"strconv"
	"testing"
	"time"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"github.com/lxn/walk"
)

// TestKaskadCabinetPreview opens the account page with static data for visual
// checks, without a panel account or a manager service. Place manifest.xml next
// to the test executable as <name>.exe.manifest.
func TestKaskadCabinetPreview(t *testing.T) {
	if os.Getenv("KASKAD_CABINET_PREVIEW") != "1" {
		t.Skip("requires an interactive Windows desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	w, err := newKaskadShell()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Dispose()
	w.SetPersistent(false)
	w.SetTitle("DEEPS KASKAD — Cabinet test")
	w.Closing().Attach(func(*bool, walk.CloseReason) { walk.App().Exit(0) })
	width, height := 1000, 650
	if value, err := strconv.Atoi(os.Getenv("KASKAD_PREVIEW_WIDTH")); err == nil && value > 0 {
		width = value
	}
	if value, err := strconv.Atoi(os.Getenv("KASKAD_PREVIEW_HEIGHT")); err == nil && value > 0 {
		height = value
	}
	if err := w.SetBounds(walk.Rectangle{X: 10, Y: 30, Width: width, Height: height}); err != nil {
		t.Fatal(err)
	}

	p := w.kaskadPage
	p.client, err = kaskad.New("https://panel.example.test", "")
	if err != nil {
		t.Fatal(err)
	}
	p.settings.Server = "https://panel.example.test"
	p.settings.Email = "user@example.test"
	p.settings.DeviceID = "preview-device"
	p.settings.ExpiresAt = time.Now().Add(30 * 24 * time.Hour).Unix()
	p.local = &manager.Tunnel{Name: "Kaskad-preview"}
	p.localState = manager.TunnelStarted
	p.exitSummary = "Амстердам"
	p.setAccount(kaskad.Account{Email: p.settings.Email, Configs: []kaskad.Config{
		{ID: 1, Name: "preview-device", DeviceID: p.settings.DeviceID, Enabled: true, Internet: true},
	}}, 1)
	w.showKaskad(false)
	w.Show()

	yes, no := true, false
	first, second, third := 24.0, 9.0, 40.0
	p.setOwnSubnets([]kaskad.Subnet{
		{ID: 1, Name: "Офис", Routes: "10.30.1.0/24", Enabled: true},
		{ID: 2, Name: "Склад", Routes: "10.40.0.0/16", Enabled: false},
		{ID: 3, Name: "Лаборатория", Routes: "10.50.0.0/24, 10.51.0.0/24", Enabled: true},
	}, true)
	p.setOwnApps([]string{
		`C:\Program Files\Telegram Desktop\Telegram.exe`,
		`C:\Games\Steam\steam.exe`,
	}, true)
	if os.Getenv("KASKAD_CABINET_EDITOR") == "1" {
		p.exitEditor.enter(p.client, 1, false)
		yesValue, noValue := true, false
		rttValue := 24.0
		p.exitEditor.setRows([]kaskad.Exit{
			{ID: 1, Name: "Амстердам", Country: "Нидерланды", Alive: &yesValue, Current: &yesValue, StatusFresh: true, RTTMS: &rttValue},
			{ID: 2, Name: "Хельсинки", Country: "Финляндия", Alive: &yesValue, Current: &noValue, StatusFresh: true, RTTMS: &rttValue},
		})
	}
	p.setOwnExits([]kaskad.Exit{
		{ID: 1, Name: "Амстердам", Country: "Нидерланды", Alive: &yes, Current: &yes, StatusFresh: true, RTTMS: &first},
		{ID: 2, Name: "Хельсинки", Country: "Финляндия", Alive: &yes, Current: &no, StatusFresh: true, RTTMS: &second},
		{ID: 3, Name: "Франкфурт", Country: "Германия", Alive: &yes, Degraded: &yes, Current: &no, StatusFresh: true, RTTMS: &third, Pinned: true},
	})

	timer := time.AfterFunc(10*time.Minute, func() {
		w.Synchronize(func() { walk.App().Exit(0) })
	})
	defer timer.Stop()
	w.Run()
}
