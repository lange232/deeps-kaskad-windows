package dashboard

import (
	"errors"
	"slices"
	"testing"

	"deepskaskad/windows/kaskad"
)

func appsProfile() Profile {
	return Profile{
		SinglePeer:         true,
		Apps:               []string{`C:\Program Files\Browser\browser.exe`, `C:\Games\game.exe`},
		DisabledApps:       []string{`C:\Games\game.exe`},
		VPNOnly:            false,
		AppRoutingDisabled: false,
	}
}

func TestAppsDraftStartsFromProfile(t *testing.T) {
	draft := NewAppsDraft(appsProfile())
	if draft.Dirty() {
		t.Fatal("a fresh draft must not be dirty")
	}
	if !draft.Enabled(`C:\Program Files\Browser\browser.exe`) {
		t.Fatal("browser should be enabled")
	}
	if draft.Enabled(`C:\Games\game.exe`) {
		t.Fatal("game should be disabled by its switch")
	}
}

func TestAppsDraftToggleMakesDirty(t *testing.T) {
	draft := NewAppsDraft(appsProfile())
	draft.Toggle(1)
	if !draft.Enabled(`C:\Games\game.exe`) || !draft.Dirty() {
		t.Fatalf("toggle did not change the draft: dirty=%v enabled=%v", draft.Dirty(), draft.Enabled(`C:\Games\game.exe`))
	}
	draft.MarkSaved()
	if draft.Dirty() {
		t.Fatal("MarkSaved must clear the dirty flag")
	}
}

func TestAppsDraftAddReplaceRemove(t *testing.T) {
	draft := NewAppsDraft(appsProfile())
	if err := draft.Add(`C:\Tools\new.exe`); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := draft.Add(`c:\tools\NEW.EXE`); !errors.Is(err, ErrAppDuplicate) {
		t.Fatalf("duplicate error = %v", err)
	}
	if err := draft.Add(`not-a-path`); !errors.Is(err, ErrAppPath) {
		t.Fatalf("path error = %v", err)
	}
	if err := draft.Replace(0, `C:\Tools\renamed.exe`); err != nil {
		t.Fatalf("Replace: %v", err)
	}
	if got := draft.Paths()[0]; got != `C:\Tools\renamed.exe` {
		t.Fatalf("path = %q", got)
	}
	if err := draft.Replace(0, `C:\Games\game.exe`); !errors.Is(err, ErrAppDuplicate) {
		t.Fatalf("replace duplicate error = %v", err)
	}
	draft.Remove(0)
	if len(draft.Paths()) != 2 {
		t.Fatalf("paths = %v", draft.Paths())
	}
}

func TestAppsDraftRemovePath(t *testing.T) {
	draft := NewAppsDraft(appsProfile())
	draft.RemovePath(`c:\games\GAME.EXE`)
	if paths := draft.Paths(); len(paths) != 1 || paths[0] != `C:\Program Files\Browser\browser.exe` {
		t.Fatalf("paths after removing the group member = %v", paths)
	}
	if !draft.Enabled(`C:\Games\game.exe`) {
		t.Fatal("removing a path must drop its saved switch")
	}
	if !draft.Dirty() {
		t.Fatal("removing a path must make the draft dirty")
	}
	draft.RemovePath(`C:\Games\game.exe`)
	if len(draft.Paths()) != 1 {
		t.Fatal("removing an absent path must be a no-op")
	}
}

func TestAppsDraftCanApplyLiveWithEmptyList(t *testing.T) {
	profile := appsProfile()
	profile.VPNOnly = true
	draft := NewAppsDraft(profile)
	for _, path := range profile.Apps {
		draft.RemovePath(path)
	}
	if !draft.CanApplyLive() || !draft.Dirty() {
		t.Fatal("removing the last app should leave an empty draft that can be applied live")
	}
	draft.MarkSaved()
	if err := draft.Add(profile.Apps[0]); err != nil {
		t.Fatal(err)
	}
	if !draft.CanApplyLive() || !draft.Dirty() {
		t.Fatal("adding the first app should leave a draft that can be applied live")
	}
	draft.ToggleVPNOnly()
	if draft.CanApplyLive() {
		t.Fatal("switching routing modes cannot be applied live")
	}
	draft.ToggleVPNOnly()
	draft.ToggleRouting()
	if draft.CanApplyLive() {
		t.Fatal("switching app routing off cannot be applied live")
	}
	draft.ToggleRouting()
	exclusions := NewAppsDraft(Profile{Apps: []string{`C:\Apps\one.exe`}})
	if !exclusions.CanApplyLive() {
		t.Fatal("exclusion list edits should apply live")
	}
	if err := exclusions.Add(`C:\Apps\two.exe`); err != nil {
		t.Fatal(err)
	}
	if !exclusions.CanApplyLive() {
		t.Fatal("adding an exclusion should keep live apply")
	}
}

func TestAppsDraftRenameKeepsSwitchOff(t *testing.T) {
	draft := NewAppsDraft(appsProfile())
	// game.exe is off; renaming it must keep the switch off for the new path.
	if err := draft.Replace(1, `C:\Games\game2.exe`); err != nil {
		t.Fatalf("Replace: %v", err)
	}
	if draft.Enabled(`C:\Games\game2.exe`) {
		t.Fatal("the switch should stay off after a rename")
	}
}

func TestAppsDraftSelectionMatchesNativeOrder(t *testing.T) {
	draft := NewAppsDraft(appsProfile())
	apps, off := draft.Selection()
	if len(apps) != 2 || len(off) != 1 || off[0] != `C:\Games\game.exe` {
		t.Fatalf("selection = %v / %v", apps, off)
	}
}

func TestAppsDraftRoutingSwitches(t *testing.T) {
	draft := NewAppsDraft(appsProfile())
	draft.ToggleRouting()
	draft.ToggleVPNOnly()
	if !draft.RoutingDisabled() || !draft.VPNOnly() || !draft.Dirty() {
		t.Fatalf("switches = disabled:%v vpnOnly:%v dirty:%v", draft.RoutingDisabled(), draft.VPNOnly(), draft.Dirty())
	}
}

func TestAppsDraftMaxApps(t *testing.T) {
	draft := NewAppsDraft(Profile{SinglePeer: true})
	for index := 0; index < MaxApps; index++ {
		path := `C:\Apps\` + string(rune('a'+index%26)) + string(rune('a'+index/26)) + `.exe`
		if err := draft.Add(path); err != nil {
			t.Fatalf("Add %d: %v", index, err)
		}
	}
	if err := draft.Add(`C:\Apps\overflow.exe`); !errors.Is(err, ErrTooManyApps) {
		t.Fatalf("error = %v, want ErrTooManyApps", err)
	}
}

func TestAppsDraftMove(t *testing.T) {
	newDraft := func() *AppsDraft {
		draft := NewAppsDraft(Profile{SinglePeer: true})
		for _, name := range []string{`C:\a.exe`, `C:\b.exe`, `C:\c.exe`, `C:\d.exe`} {
			if err := draft.Add(name); err != nil {
				t.Fatal(err)
			}
		}
		draft.MarkSaved()
		return &draft
	}
	for _, tt := range []struct {
		name      string
		from      int
		gap       int
		want      []string
		wantTo    int
		wantDirty bool
	}{
		{"forward", 0, 3, []string{`C:\b.exe`, `C:\c.exe`, `C:\a.exe`, `C:\d.exe`}, 2, true},
		{"backward", 3, 1, []string{`C:\a.exe`, `C:\d.exe`, `C:\b.exe`, `C:\c.exe`}, 1, true},
		{"to start", 2, 0, []string{`C:\c.exe`, `C:\a.exe`, `C:\b.exe`, `C:\d.exe`}, 0, true},
		{"to end", 1, 4, []string{`C:\a.exe`, `C:\c.exe`, `C:\d.exe`, `C:\b.exe`}, 3, true},
		{"no-op", 1, 2, []string{`C:\a.exe`, `C:\b.exe`, `C:\c.exe`, `C:\d.exe`}, 1, false},
		{"from out of range", -1, 2, nil, -1, false},
		{"gap out of range", 0, 5, nil, -1, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			draft := newDraft()
			if got := draft.Move(tt.from, tt.gap); got != tt.wantTo {
				t.Fatalf("Move = %d, want %d", got, tt.wantTo)
			}
			if tt.want != nil && !slices.Equal(draft.Paths(), tt.want) {
				t.Fatalf("paths = %v, want %v", draft.Paths(), tt.want)
			}
			if draft.Dirty() != tt.wantDirty {
				t.Fatalf("dirty = %v, want %v", draft.Dirty(), tt.wantDirty)
			}
		})
	}
}

func TestValidAppPath(t *testing.T) {
	for _, path := range []string{`C:\Apps\a.exe`, `d:/tools/b.EXE`} {
		if !ValidAppPath(path) {
			t.Fatalf("%q should be valid", path)
		}
	}
	for _, path := range []string{"", `a.exe`, `relative\a.exe`, `\\server\share\a.exe`, "C:a.exe", `C:\Apps\a.txt`, "C:\\a\n.exe"} {
		if ValidAppPath(path) {
			t.Fatalf("%q should be invalid", path)
		}
	}
}

func TestBuildAppsReportsChanges(t *testing.T) {
	draft := NewAppsDraft(appsProfile())
	draft.Toggle(0)
	rows := BuildApps(draft, nil)
	if len(rows) != 2 || !rows[0].Changed || rows[0].Enabled {
		t.Fatalf("rows = %+v", rows)
	}
	if rows[1].Changed || rows[1].Enabled {
		t.Fatalf("second row should be unchanged and off: %+v", rows[1])
	}
}

func TestBuildAppsAssignsGroups(t *testing.T) {
	draft := NewAppsDraft(appsProfile())
	groups := []kaskad.AppGroup{
		{Name: "Games", Apps: []string{`c:\games\GAME.EXE`}},
		{Name: "Work", Apps: []string{`C:\Program Files\Browser\browser.exe`}},
	}
	rows := BuildApps(draft, groups)
	if len(rows) != 2 || rows[0].Group != "Work" || rows[1].Group != "Games" {
		t.Fatalf("rows = %+v", rows)
	}
	names := GroupNames(groups)
	if len(names) != 2 || names[0].Name != "Games" || names[1].Name != "Work" {
		t.Fatalf("names = %+v", names)
	}
}

func TestBuildCustomRouteValidates(t *testing.T) {
	if _, err := BuildCustomRoute(CustomRouteInput{Name: " "}); !errors.Is(err, ErrRouteName) {
		t.Fatalf("name error = %v", err)
	}
	if _, err := BuildCustomRoute(CustomRouteInput{Name: "x", Prefixes: "  "}); !errors.Is(err, ErrRoutePrefixes) {
		t.Fatalf("prefix error = %v", err)
	}
	route, err := BuildCustomRoute(CustomRouteInput{Name: " LAN ", Icon: "bogus", Prefixes: "192.168.1.0/24, 10.0.0.1", ShareApps: true})
	if err != nil {
		t.Fatalf("BuildCustomRoute: %v", err)
	}
	if route.Name != "LAN" || route.Icon != DefaultRouteIcon || !route.ShareApps {
		t.Fatalf("route = %+v", route)
	}
	if len(route.CIDRs) != 2 || route.CIDRs[0] != "10.0.0.1/32" {
		t.Fatalf("cidrs = %v", route.CIDRs)
	}
}

func TestRouteDraftEditing(t *testing.T) {
	draft := RouteDraft{}
	draft.Reset(kaskad.RouteSelection{Split: true, Presets: []string{"office"}})
	if draft.Dirty() {
		t.Fatal("fresh draft must be clean")
	}
	draft.TogglePreset("office")
	draft.AddCustom(kaskad.NamedRoute{Name: "LAN", Icon: "shield", CIDRs: []string{"192.168.0.0/16"}})
	if !draft.Dirty() {
		t.Fatal("edits should make the draft dirty")
	}
	draft.ToggleCustom(0)
	if !draft.Draft.Custom[0].Disabled {
		t.Fatal("custom switch did not toggle")
	}
	draft.RemoveCustom(0)
	if len(draft.Draft.Custom) != 0 {
		t.Fatalf("custom = %+v", draft.Draft.Custom)
	}
	draft.Commit()
	if draft.Dirty() {
		t.Fatal("commit must clear the dirty flag")
	}
}

func TestBuildRoutesAndCatalog(t *testing.T) {
	selection := kaskad.RouteSelection{
		Split:           true,
		Presets:         []string{"office", "gone"},
		DisabledPresets: []string{"home"},
		HiddenPresets:   []string{"hidden"},
		Custom: []kaskad.NamedRoute{{
			Name: "LAN", Icon: "shield", CIDRs: []string{"192.168.0.0/16"}, ShareApps: true,
		}},
	}
	rows, catalog := BuildRoutes(selection, []kaskad.RoutePreset{testPreset})
	if len(rows) != 5 || rows[0].Kind != "full" || rows[0].Enabled {
		t.Fatalf("rows = %+v", rows)
	}
	byPreset := make(map[string]Route)
	for _, row := range rows {
		if row.Kind == "preset" {
			byPreset[row.PresetID] = row
		}
	}
	if office := byPreset["office"]; office.Name != "Office" || !office.Enabled || office.Unavailable {
		t.Fatalf("office row = %+v", office)
	}
	if missing := byPreset["gone"]; !missing.Enabled || !missing.Unavailable {
		t.Fatalf("missing preset row = %+v", missing)
	}
	if disabled := byPreset["home"]; disabled.Enabled || !disabled.Unavailable {
		t.Fatalf("disabled preset row = %+v", disabled)
	}
	if _, ok := byPreset["hidden"]; ok {
		t.Fatal("a hidden preset must not get a main-screen row")
	}
	custom := rows[len(rows)-1]
	if custom.Kind != "custom" || !custom.ShareApps || custom.Index != 0 {
		t.Fatalf("custom row = %+v", custom)
	}
	if len(catalog.Presets) != 4 {
		t.Fatalf("catalog presets = %+v", catalog.Presets)
	}
	byID := make(map[string]Preset, len(catalog.Presets))
	for _, preset := range catalog.Presets {
		byID[preset.ID] = preset
	}
	if !byID["home"].Visible || byID["home"].Available {
		t.Fatalf("disabled preset in catalog = %+v", byID["home"])
	}
	if byID["hidden"].Visible || byID["hidden"].Available {
		t.Fatalf("hidden preset in catalog = %+v", byID["hidden"])
	}
	if len(catalog.Custom) != 1 || catalog.Custom[0].Name != "LAN" {
		t.Fatalf("catalog custom = %+v", catalog.Custom)
	}
}

func TestBuildExitsMarksPinChanges(t *testing.T) {
	alive := true
	rows := []kaskad.Exit{{ID: 1, Name: "A", StatusFresh: true, Alive: &alive}, {ID: 2, Name: "B", StatusFresh: true, Alive: &alive}}
	draft := kaskad.NewExitDraft(rows)
	draft.TogglePin(0)
	view := BuildExits(draft, true)
	if view[0].Pin != "willPin" {
		t.Fatalf("pin = %q", view[0].Pin)
	}
	if view[1].Pin != "none" {
		t.Fatalf("pin = %q", view[1].Pin)
	}
}

func TestBuildSubnetsShowsPendingSwitches(t *testing.T) {
	draft := kaskad.SubnetDraft{}
	draft.Refresh([]kaskad.Subnet{{ID: 1, Name: "Office", Routes: "10.0.0.0/8", Enabled: true}})
	draft.Toggle(draft.Rows[0])
	rows := BuildSubnets(draft)
	if len(rows) != 1 || rows[0].Enabled || !rows[0].Changed {
		t.Fatalf("rows = %+v", rows)
	}
}
