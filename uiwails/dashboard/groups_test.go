package dashboard

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"deepskaskad/windows/kaskad"
)

func TestSaveGroupCreatesRenamesAndMoves(t *testing.T) {
	groups, err := SaveGroup(nil, " Games ", "", []string{`C:\Games\a.exe`, `C:\Games\b.exe`, `c:\games\A.EXE`})
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0].Name != "Games" || len(groups[0].Apps) != 2 {
		t.Fatalf("created groups = %+v", groups)
	}

	groups, err = SaveGroup(groups, "Work", "", []string{`C:\Work\w.exe`})
	if err != nil {
		t.Fatal(err)
	}
	groups, err = SaveGroup(groups, "Work", "", []string{`C:\Work\w.exe`, `c:\games\A.EXE`})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(groups[0].Apps, []string{`C:\Games\b.exe`}) {
		t.Fatalf("Games after the move = %+v", groups[0])
	}
	if !slices.Equal(groups[1].Apps, []string{`C:\Work\w.exe`, `c:\games\A.EXE`}) {
		t.Fatalf("Work after the move = %+v", groups[1])
	}

	groups, err = SaveGroup(groups, "Work", "Office", GroupMembers(groups, "Work"))
	if err != nil {
		t.Fatal(err)
	}
	if groups[1].Name != "Office" || GroupOf(groups, `C:\Games\A.exe`) != "Office" {
		t.Fatalf("renamed groups = %+v", groups)
	}

	groups, err = SaveGroup(groups, "Empty", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 3 || len(groups[2].Apps) != 0 {
		t.Fatalf("empty group = %+v", groups)
	}
}

func TestSaveGroupRejectsBadNames(t *testing.T) {
	groups := []kaskad.AppGroup{{Name: "Games"}}
	if _, err := SaveGroup(groups, " ", "", nil); !errors.Is(err, ErrGroupName) {
		t.Fatalf("empty name error = %v", err)
	}
	if _, err := SaveGroup(groups, "Games", strings.Repeat("x", MaxGroupName+1), nil); !errors.Is(err, ErrGroupName) {
		t.Fatalf("long name error = %v", err)
	}
	if _, err := SaveGroup(groups, "Games", "games", nil); err != nil {
		t.Fatalf("renaming a group to its own name must work: %v", err)
	}
	if _, err := SaveGroup(groups, "New", "Games", nil); !errors.Is(err, ErrGroupExists) {
		t.Fatalf("duplicate name error = %v", err)
	}
}

func TestDeleteGroupKeepsAppsUngrouped(t *testing.T) {
	groups := []kaskad.AppGroup{
		{Name: "Games", Apps: []string{`C:\Games\a.exe`}},
		{Name: "Work", Apps: []string{`C:\Work\w.exe`}},
	}
	groups = DeleteGroup(groups, "games")
	if len(groups) != 1 || groups[0].Name != "Work" {
		t.Fatalf("groups = %+v", groups)
	}
	if GroupOf(groups, `C:\Games\a.exe`) != "" {
		t.Fatal("a removed group must leave its applications ungrouped")
	}
}

func TestCopyGroupsDoesNotShareSlices(t *testing.T) {
	original := []kaskad.AppGroup{{Name: "Games", Apps: []string{`C:\Games\a.exe`}}}
	copied := CopyGroups(original)
	copied[0].Apps[0] = `C:\Other\b.exe`
	if original[0].Apps[0] != `C:\Games\a.exe` {
		t.Fatal("CopyGroups shared the application slice")
	}
}
