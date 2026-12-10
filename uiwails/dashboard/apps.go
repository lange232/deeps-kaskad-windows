package dashboard

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
)

// MaxApps matches conf.MaxExcludedApps. The manager rejects longer lists.
const MaxApps = 32

var (
	// ErrAppPath reports a path that is not a local .exe on a drive.
	ErrAppPath = errors.New("choose an .exe on a local drive")
	// ErrAppDuplicate reports an executable already present in the list.
	ErrAppDuplicate = errors.New("this application is already in the list")
	// ErrTooManyApps reports a full application list.
	ErrTooManyApps = errors.New("the application list is full")
)

// ValidAppPath accepts an absolute path on a drive with an .exe extension,
// matching the manager's validation.
func ValidAppPath(path string) bool {
	if len(path) < 3 || strings.ContainsAny(path, "\x00\r\n") {
		return false
	}
	drive := path[0]
	if !(drive >= 'a' && drive <= 'z' || drive >= 'A' && drive <= 'Z') {
		return false
	}
	if path[1] != ':' || (path[2] != '\\' && path[2] != '/') {
		return false
	}
	return strings.EqualFold(filepath.Ext(path), ".exe")
}

// AppKey normalizes a path for comparisons: Windows paths are case
// insensitive, and the same executable must not be listed twice.
func AppKey(path string) string {
	return strings.ToLower(filepath.Clean(strings.TrimSpace(path)))
}

// AppName is the display name of an executable: its base name without the
// extension.
func AppName(path string) string {
	base := filepath.Base(strings.TrimSpace(path))
	return strings.TrimSuffix(base, filepath.Ext(base))
}

// AppsDraft keeps the applied application selection and the pending switches
// apart, like the native application routing page.
type AppsDraft struct {
	paths           []string
	off             map[string]bool
	vpnOnly         bool
	routingDisabled bool

	savedPaths           []string
	savedOff             map[string]bool
	savedVPNOnly         bool
	savedRoutingDisabled bool
	loaded               bool
}

// NewAppsDraft starts a draft from the local profile.
func NewAppsDraft(profile Profile) AppsDraft {
	var draft AppsDraft
	draft.Reset(profile)
	return draft
}

// Reset replaces the draft and its baseline with the profile's selection.
func (draft *AppsDraft) Reset(profile Profile) {
	draft.paths = slices.Clone(profile.Apps)
	draft.off = make(map[string]bool, len(profile.DisabledApps))
	for _, path := range profile.DisabledApps {
		draft.off[AppKey(path)] = true
	}
	draft.vpnOnly = profile.VPNOnly
	draft.routingDisabled = profile.AppRoutingDisabled
	draft.savedPaths = slices.Clone(draft.paths)
	draft.savedOff = cloneSet(draft.off)
	draft.savedVPNOnly = draft.vpnOnly
	draft.savedRoutingDisabled = draft.routingDisabled
	draft.loaded = true
}

// Loaded reports whether a profile has been loaded.
func (draft AppsDraft) Loaded() bool { return draft.loaded }

// Dirty reports whether the draft differs from the applied selection.
func (draft AppsDraft) Dirty() bool {
	return draft.loaded && (!slices.Equal(draft.paths, draft.savedPaths) ||
		!sameSet(draft.off, draft.savedOff) ||
		draft.vpnOnly != draft.savedVPNOnly ||
		draft.routingDisabled != draft.savedRoutingDisabled)
}

// MarkSaved makes the current draft the new baseline.
func (draft *AppsDraft) MarkSaved() {
	draft.savedPaths = slices.Clone(draft.paths)
	draft.savedOff = cloneSet(draft.off)
	draft.savedVPNOnly = draft.vpnOnly
	draft.savedRoutingDisabled = draft.routingDisabled
}

// Paths returns the selected executables in display order.
func (draft AppsDraft) Paths() []string { return slices.Clone(draft.paths) }

// Enabled reports the per-application switch.
func (draft AppsDraft) Enabled(path string) bool { return !draft.off[AppKey(path)] }

// RoutingDisabled reports whether app routing is switched off while the list
// is kept.
func (draft AppsDraft) RoutingDisabled() bool { return draft.routingDisabled }

// VPNOnly reports whether only the selected applications use the VPN.
func (draft AppsDraft) VPNOnly() bool { return draft.vpnOnly }

// CanApplyLive reports whether list edits keep the applied VPN-only mode.
func (draft AppsDraft) CanApplyLive() bool {
	return draft.loaded && draft.vpnOnly && draft.savedVPNOnly && !draft.routingDisabled && !draft.savedRoutingDisabled
}

// ToggleRouting flips the app routing switch.
func (draft *AppsDraft) ToggleRouting() { draft.routingDisabled = !draft.routingDisabled }

// ToggleVPNOnly flips the experimental mode. The host checks that the driver
// is available before calling it.
func (draft *AppsDraft) ToggleVPNOnly() { draft.vpnOnly = !draft.vpnOnly }

// SetEnabled flips one application's switch.
func (draft *AppsDraft) SetEnabled(path string, enabled bool) {
	key := AppKey(path)
	if !slices.ContainsFunc(draft.paths, func(existing string) bool { return AppKey(existing) == key }) {
		return
	}
	if enabled {
		delete(draft.off, key)
		return
	}
	draft.off[key] = true
}

// Toggle flips the switch at an index.
func (draft *AppsDraft) Toggle(index int) {
	if index >= 0 && index < len(draft.paths) {
		draft.SetEnabled(draft.paths[index], !draft.Enabled(draft.paths[index]))
	}
}

// Add appends one executable after validating it.
func (draft *AppsDraft) Add(path string) error {
	path = filepath.Clean(strings.TrimSpace(path))
	if !ValidAppPath(path) {
		return ErrAppPath
	}
	key := AppKey(path)
	for _, existing := range draft.paths {
		if AppKey(existing) == key {
			return ErrAppDuplicate
		}
	}
	if len(draft.paths) >= MaxApps {
		return ErrTooManyApps
	}
	draft.paths = append(draft.paths, path)
	return nil
}

// AddPaths adds the whole selection or leaves the draft unchanged.
func (draft *AppsDraft) AddPaths(paths []string) error {
	next := *draft
	for _, path := range paths {
		if err := next.Add(path); err != nil {
			return err
		}
	}
	*draft = next
	return nil
}

// Replace changes the executable at an index.
func (draft *AppsDraft) Replace(index int, path string) error {
	if index < 0 || index >= len(draft.paths) {
		return ErrAppPath
	}
	path = filepath.Clean(strings.TrimSpace(path))
	if !ValidAppPath(path) {
		return ErrAppPath
	}
	key := AppKey(path)
	for i, existing := range draft.paths {
		if i != index && AppKey(existing) == key {
			return ErrAppDuplicate
		}
	}
	old := draft.paths[index]
	if AppKey(old) != key {
		if draft.off[AppKey(old)] {
			delete(draft.off, AppKey(old))
			draft.off[key] = true
		}
	}
	draft.paths[index] = path
	return nil
}

// Remove deletes the executable at an index.
func (draft *AppsDraft) Remove(index int) {
	if index < 0 || index >= len(draft.paths) {
		return
	}
	delete(draft.off, AppKey(draft.paths[index]))
	draft.paths = append(draft.paths[:index], draft.paths[index+1:]...)
}

// Move removes the source and inserts it at a gap in the original list.
// Gap zero is before the first row; gap len(paths) is after the last. It
// returns the final index, or -1 for an invalid move. Like the exit draft,
// only the display order changes; the switches stay with their paths.
func (draft *AppsDraft) Move(from, gap int) int {
	n := len(draft.paths)
	if from < 0 || from >= n || gap < 0 || gap > n {
		return -1
	}
	to := gap
	if to > from {
		to--
	}
	if to != from {
		path := draft.paths[from]
		if to < from {
			copy(draft.paths[to+1:from+1], draft.paths[to:from])
		} else {
			copy(draft.paths[from:to], draft.paths[from+1:to+1])
		}
		draft.paths[to] = path
	}
	return to
}

// RemovePath deletes one executable by path. Deleting a group removes its
// members from the draft as well, so they do not fall back into "Ungrouped".
func (draft *AppsDraft) RemovePath(path string) {
	key := AppKey(path)
	for i, existing := range draft.paths {
		if AppKey(existing) == key {
			draft.Remove(i)
			return
		}
	}
}

// Selection returns the manager arguments: all selected executables and the
// subset whose switch is off.
func (draft AppsDraft) Selection() (apps, off []string) {
	apps = slices.Clone(draft.paths)
	for _, path := range draft.paths {
		if draft.off[AppKey(path)] {
			off = append(off, path)
		}
	}
	return apps, off
}

// RowChanged reports whether one application row differs from the applied
// selection.
func (draft AppsDraft) RowChanged(path string) bool {
	key := AppKey(path)
	if draft.off[key] != draft.savedOff[key] {
		return true
	}
	return !slices.ContainsFunc(draft.savedPaths, func(saved string) bool {
		return AppKey(saved) == key
	})
}

func cloneSet(in map[string]bool) map[string]bool {
	out := make(map[string]bool, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func sameSet(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for key, value := range a {
		if b[key] != value {
			return false
		}
	}
	return true
}
