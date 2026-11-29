package ui

import (
	"context"
	"os"
	"runtime"
	"testing"
	"time"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"github.com/lxn/walk"
)

func TestSupersededRouteCatalogDoesNotOverwriteCache(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	client, err := kaskad.New("https://panel.example.test", "token")
	if err != nil {
		t.Fatal(err)
	}
	cfg := kaskad.Config{ID: 42, DeviceID: "preview-device"}
	p := kaskadPage{
		ctx:           context.Background(),
		client:        client,
		account:       kaskad.Account{Configs: []kaskad.Config{cfg}},
		settings:      kaskad.Settings{Email: "user@example.test", DeviceID: cfg.DeviceID},
		routeRevision: 2,
	}
	if !p.acceptRouteCatalog(client, cfg.ID, 2, kaskad.PresetCatalog{Version: "current"}, `"new"`, nil, true) {
		t.Fatal("the current response was not accepted")
	}
	if p.acceptRouteCatalog(client, cfg.ID, 1, kaskad.PresetCatalog{Version: "superseded"}, `"old"`, nil, true) {
		t.Fatal("the superseded response was accepted")
	}
	catalog, etag, err := kaskad.LoadCachedCatalog(client.Server(), p.settings.Email, nil)
	if err != nil || catalog.Version != "current" || etag != `"new"` {
		t.Fatalf("superseded response changed the cache: %+v, %q, %v", catalog, etag, err)
	}
}

// TestRouteEditorPreview opens the routes dialog with static data for a visual
// check, without a panel account or a manager service. Place the app's
// manifest.xml beside the test executable as <name>.exe.manifest.
func TestRouteEditorPreview(t *testing.T) {
	if os.Getenv("KASKAD_ROUTES_PREVIEW") != "1" {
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
	w.SetTitle("DEEPS KASKAD — Routes test")
	w.Closing().Attach(func(*bool, walk.CloseReason) { walk.App().Exit(0) })
	if err := w.SetBounds(walk.Rectangle{X: 24, Y: 32, Width: 1000, Height: 600}); err != nil {
		t.Fatal(err)
	}
	p := w.kaskadPage
	p.client, err = kaskad.New("https://panel.example.test", "")
	if err != nil {
		t.Fatal(err)
	}
	p.settings.DeviceID = "preview-device"
	p.localState = manager.TunnelStopped
	p.setAccount(kaskad.Account{Email: "preview@example.test", Configs: []kaskad.Config{
		{ID: 1, Name: "this-pc", DeviceID: "preview-device", IP: "10.9.0.2", Enabled: true, Internet: true},
	}}, 1)
	w.showKaskad(false)
	w.Show()

	catalog := kaskad.PresetCatalog{Version: "preview", Presets: []kaskad.RoutePreset{
		{ID: "telegram", Name: "Telegram", Description: "Official Telegram IPv4 ranges.", CIDRs: []string{"91.105.192.0/23", "91.108.4.0/22"}},
		{ID: "claude", Name: "Claude (Anthropic)", Description: "IPv4 prefixes announced by Anthropic's own network.", CIDRs: []string{"160.79.104.0/23"}},
		{ID: "cloudflare", Name: "Cloudflare (Discord, OpenCode, other sites)", Description: "Cloudflare edge ranges. Many sites share it.", CIDRs: []string{"104.16.0.0/13", "104.24.0.0/14"}},
	}}
	selection := kaskad.RouteSelection{Split: true, Presets: []string{"telegram"}, Custom: []kaskad.NamedRoute{
		{Name: "Home office", Icon: "shield", CIDRs: []string{"10.20.0.0/16"}},
		{Name: "Battle.net", Icon: `exe:C:\Windows\System32\notepad.exe`, CIDRs: []string{"185.60.112.0/22", "37.244.0.0/16", "24.105.32.0/19", "137.221.104.0/21"}},
		{Name: "Old VPN", Icon: "lock", Disabled: true, CIDRs: []string{"203.0.113.0/24"}},
	}}
	time.AfterFunc(400*time.Millisecond, func() {
		w.Synchronize(func() {
			p.showRouteEditor(p.client, 1, catalog, nil, nil, selection, []string{"0.0.0.0/0"}, []string{"10.80.0.1/32"})
		})
	})
	timer := time.AfterFunc(30*time.Second, func() { walk.App().Exit(0) })
	defer timer.Stop()
	w.Run()
}
