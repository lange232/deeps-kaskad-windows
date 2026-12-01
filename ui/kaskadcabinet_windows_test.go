package ui

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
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
	width, height := 820, 540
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
	IsAdmin = true
	p.client, err = kaskad.New("https://panel.example.test", "")
	if err != nil {
		t.Fatal(err)
	}
	p.settings.Server = "https://panel.example.test"
	p.settings.Email = "user@example.test"
	p.settings.DeviceID = "preview-device"
	p.settings.OwnConfig.ID = 1
	p.settings.OwnTunnelKey = "preview-key"
	p.settings.RouteConfigID = 1
	p.settings.RouteSelection = kaskad.RouteSelection{
		Split:           true,
		Presets:         []string{"telegram"},
		DisabledPresets: []string{"example"},
		Custom: []kaskad.NamedRoute{
			{Name: "Home office", Icon: "shield", CIDRs: []string{"10.20.0.0/16"}},
			{Name: "Battle.net", Icon: `exe:C:\Windows\System32\notepad.exe`, CIDRs: []string{"185.60.112.0/22"}},
			{Name: "Old VPN", Icon: "lock", Disabled: true, CIDRs: []string{"203.0.113.0/24"}},
		},
	}
	p.settings.ExpiresAt = time.Now().Add(30 * 24 * time.Hour).Unix()
	p.local = &manager.Tunnel{Name: "omega"}
	p.localState = manager.TunnelStarted
	p.exitSummary = "Амстердам"
	if path := writePreviewIcon(); path != "" {
		p.routeIcons = map[string]string{"telegram": path}
	}
	p.routeCatalog.Presets = []kaskad.RoutePreset{
		{ID: "telegram", Name: "Telegram", CIDRs: []string{"192.0.2.0/24"}},
		{ID: "example", Name: "Example", CIDRs: []string{"198.51.100.0/24"}},
	}
	p.setAccount(kaskad.Account{Email: p.settings.Email, Configs: []kaskad.Config{
		{ID: 1, Name: "preview-device", DeviceID: p.settings.DeviceID, Enabled: true, Internet: true},
	}}, 1)
	w.showKaskad(false)
	w.Show()

	yes, no := true, false
	first, second, third := 24.0, 9.0, 40.0
	p.cabinet.subnets.setRows([]kaskad.Subnet{
		{ID: 1, Name: "Офис", Routes: "10.30.1.0/24", Enabled: true},
		{ID: 2, Name: "Склад", Routes: "10.40.0.0/16", Enabled: false},
		{ID: 3, Name: "Лаборатория", Routes: "10.50.0.0/24, 10.51.0.0/24", Enabled: true},
	}, nil)
	p.setOwnApps([]string{
		`C:\Program Files\Telegram Desktop\Telegram.exe`,
		`C:\Games\Steam\steam.exe`,
	}, true, false, false)
	p.cabinet.exits.setRows([]kaskad.Exit{
		{ID: 1, Name: "Амстердам", Country: "Нидерланды", Alive: &yes, Current: &yes, StatusFresh: true, RTTMS: &first},
		{ID: 2, Name: "Хельсинки", Country: "Финляндия", Alive: &yes, Current: &no, StatusFresh: true, RTTMS: &second},
		{ID: 3, Name: "Франкфурт", Country: "Германия", Alive: &yes, Degraded: &yes, Current: &no, StatusFresh: true, RTTMS: &third, Pinned: true},
	}, nil)
	if os.Getenv("KASKAD_CABINET_DRAFT") == "1" {
		p.cabinet.exits.draft.TogglePin(1)
		p.cabinet.exits.reloadList()
		p.cabinet.exits.changed()
		p.cabinet.subnets.toggle(1)
	}
	p.updateDashboard()
	if os.Getenv("KASKAD_APPS_PREVIEW") == "1" {
		preview := conf.Config{Name: "omega"}
		preview.SetAppSelection([]string{
			`C:\Windows\System32\notepad.exe`,
			`C:\Windows\explorer.exe`,
			`C:\Windows\System32\mspaint.exe`,
		}, true)
		preview.DisabledApps = []string{`C:\Windows\System32\mspaint.exe`}
		p.appsBlock.setConfig(preview, p.settings.OwnTunnelKey)
		w.showKaskad(false)
	}

	timer := time.AfterFunc(10*time.Minute, func() {
		w.Synchronize(func() { walk.App().Exit(0) })
	})
	defer timer.Stop()
	w.Run()
}

// writePreviewIcon makes a stand-in for the panel's PNG preset icon.
func writePreviewIcon() string {
	path := filepath.Join(os.TempDir(), "kaskad-preview-preset.png")
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			dx, dy := float64(x-16), float64(y-16)
			if dx*dx+dy*dy <= 14*14 {
				img.SetRGBA(x, y, color.RGBA{R: 0x2a, G: 0xab, B: 0xee, A: 0xff})
			}
		}
	}
	file, err := os.Create(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	if png.Encode(file, img) != nil {
		return ""
	}
	return path
}
