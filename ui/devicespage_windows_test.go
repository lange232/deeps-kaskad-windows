package ui

import (
	"os"
	"runtime"
	"strconv"
	"testing"
	"time"

	"deepskaskad/windows/kaskad"
	"github.com/lxn/walk"
)

// TestDeviceListResizePreview opens the devices page with static rows for
// interactive resize testing, without a panel account or a manager service.
// Place the app's manifest.xml beside the test executable as <name>.exe.manifest
// to enable the Windows common controls used by Walk.
func TestDeviceListResizePreview(t *testing.T) {
	if os.Getenv("KASKAD_DEVICES_RESIZE_PREVIEW") != "1" {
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
	w.SetTitle("DEEPS KASKAD — Devices resize test")
	w.Closing().Attach(func(*bool, walk.CloseReason) { walk.App().Exit(0) })
	width, height := 1000, 600
	if value, err := strconv.Atoi(os.Getenv("KASKAD_PREVIEW_WIDTH")); err == nil && value > 0 {
		width = value
	}
	if value, err := strconv.Atoi(os.Getenv("KASKAD_PREVIEW_HEIGHT")); err == nil && value > 0 {
		height = value
	}
	if err := w.SetBounds(walk.Rectangle{X: 24, Y: 32, Width: width, Height: height}); err != nil {
		t.Fatal(err)
	}

	p := w.kaskadPage
	p.client, err = kaskad.New("https://panel.example.test", "")
	if err != nil {
		t.Fatal(err)
	}
	p.settings.DeviceID = "preview-device"
	fresh := time.Now().Unix() - 20
	p.setAccount(kaskad.Account{Email: "preview@example.test", Configs: []kaskad.Config{
		{ID: 1, Name: "this-pc", DeviceID: "preview-device", IP: "10.9.0.2", RemoteIP: "203.0.113.7", Enabled: true, Internet: true, Handshake: fresh, RX: 1048576, TX: 20971520, Exits: []string{"koit", "tucana"}},
		{ID: 2, Name: "phone", IP: "10.9.0.3", RemoteIP: "198.51.100.23", Enabled: true, Internet: true, Handshake: fresh - 300, RX: 524288, TX: 1048576, Exits: []string{"tucana"}},
		{ID: 3, Name: "laptop", IP: "10.9.0.4", RemoteIP: "192.0.2.44", Enabled: false},
		{ID: 4, Name: "tablet", IP: "10.9.0.5", RemoteIP: "", Enabled: true, Handshake: fresh - 7200},
		{ID: 5, Name: "router", IP: "10.9.0.6", Enabled: true, Internet: true},
		{ID: 6, Name: "tv-box", IP: "10.9.0.7", Enabled: false},
		{ID: 7, Name: "work-pc", IP: "10.9.0.8", Enabled: true, Handshake: fresh - 60},
	}}, 1)
	w.showKaskad(true)
	w.Show()
	if os.Getenv("KASKAD_DEVICE_DIALOG") == "1" {
		time.AfterFunc(800*time.Millisecond, func() {
			w.Synchronize(func() { p.startAddDevice() })
		})
	}

	timer := time.AfterFunc(10*time.Minute, func() {
		w.Synchronize(func() { walk.App().Exit(0) })
	})
	defer timer.Stop()
	w.Run()
}
