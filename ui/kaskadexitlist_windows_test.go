package ui

import (
	"os"
	"runtime"
	"testing"
	"time"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"github.com/lxn/walk"
)

// TestExitListResizePreview opens the real exit editor with static data for
// interactive resize testing, without a panel account or a manager service.
// Place the app's manifest.xml beside the test executable as <name>.exe.manifest
// to enable the Windows common controls used by Walk.
func TestExitListResizePreview(t *testing.T) {
	if os.Getenv("KASKAD_EXIT_RESIZE_PREVIEW") != "1" {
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
	w.SetTitle("DEEPS KASKAD — Resize test")
	w.Closing().Attach(func(*bool, walk.CloseReason) { walk.App().Exit(0) })
	if err := w.SetBounds(walk.Rectangle{X: 24, Y: 32, Width: 1000, Height: 600}); err != nil {
		t.Fatal(err)
	}

	p := w.kaskadPage
	p.client, err = kaskad.New("https://panel.example.test", "")
	if err != nil {
		t.Fatal(err)
	}
	p.localState = manager.TunnelStarted
	p.setAccount(kaskad.Account{Configs: []kaskad.Config{{ID: 1}}}, 1)
	yes, no, rtt := true, false, 24.0
	rows := []kaskad.Exit{
		{ID: 1, Name: "Amsterdam", Alive: &yes, Current: &yes, RTTMS: &rtt, StatusFresh: true},
		{ID: 2, Name: "Helsinki", Alive: &yes, Current: &no, RTTMS: &rtt, StatusFresh: true, Pinned: true},
		{ID: 3, Name: "Frankfurt", Alive: &yes, Current: &no, RTTMS: &rtt, StatusFresh: true},
	}
	for _, name := range []string{"Paris", "London", "Madrid", "Rome", "Vienna", "Oslo", "Prague", "Warsaw", "Stockholm", "Dublin"} {
		rows = append(rows, kaskad.Exit{ID: len(rows) + 1, Name: name, Alive: &yes, StatusFresh: true})
	}
	// Open from a cabinet that has already laid out a scrollable exit list.
	p.setOwnExits(rows)
	if os.Getenv("KASKAD_EXIT_RESIZE_MANY") != "1" {
		rows = rows[:3]
	}
	w.showKaskad(false)
	w.Show()
	openTimer := time.AfterFunc(150*time.Millisecond, func() {
		w.Synchronize(func() {
			p.exitEditor.enter(p.client, 1, false)
			p.exitEditor.setRows(rows)
		})
	})
	defer openTimer.Stop()

	timer := time.AfterFunc(10*time.Minute, func() {
		w.Synchronize(func() { walk.App().Exit(0) })
	})
	defer timer.Stop()
	w.Run()
}
