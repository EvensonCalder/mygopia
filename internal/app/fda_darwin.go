// @scope.file app.fda_darwin
// @hash sha256:ed322570bf45fcfc
// @implements spec.desktop_ui sha256:3041bbdcf0b5a494
// macOS Full Disk Access status probe (non-prompting TCC.db read check) and System Settings deep link.

//go:build darwin

package app

import (
	"os"
	"os/exec"
	"path/filepath"
)

// checkFullDiskAccess probes whether this process currently holds macOS Full Disk Access
// without triggering any TCC permission prompt.
func checkFullDiskAccess() bool {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return true
	}
	probes := []string{
		filepath.Join(home, "Library", "Application Support", "com.apple.TCC", "TCC.db"),
		"/Library/Application Support/com.apple.TCC/TCC.db",
	}
	sawExisting := false
	for _, p := range probes {
		f, openErr := os.Open(p)
		if openErr == nil {
			_ = f.Close()
			return true
		}
		if os.IsPermission(openErr) {
			sawExisting = true
			continue
		}
		if !os.IsNotExist(openErr) {
			sawExisting = true
		}
	}
	return !sawExisting
}

// openFullDiskAccessSettings opens macOS System Settings directly to Privacy & Security -> Full Disk Access.
func openFullDiskAccessSettings() {
	_ = exec.Command("open", "x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles").Start()
}
