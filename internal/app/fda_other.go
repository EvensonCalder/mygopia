// @scope.file app.fda_other
// @hash sha256:4d634706dad1b06e
// @implements spec.desktop_ui sha256:3041bbdcf0b5a494
// Non-macOS no-op stubs for Full Disk Access permission checks.

//go:build !darwin

package app

func checkFullDiskAccess() bool {
	return true
}

func openFullDiskAccessSettings() {}
