//go:build windows

package uiwails

// dialogCancelled reports the result Wails returns when a native file dialog
// is closed without a selection. Closing a picker is not a failure, so callers
// treat it as an empty selection instead of showing an error.
//
// Wails does not export its cfd.ErrorCancelled value, so the message is the
// only identifier available. The Wails version is pinned in go.mod; a test in
// this package would still be Windows-only.
func dialogCancelled(err error) bool {
	return err != nil && err.Error() == "cancelled by user"
}
