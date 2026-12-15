// @scope.file service.ipc_unix
// @hash sha256:0fe2f0cd09da7ee2
// @implements spec.architecture sha256:4ebf85bc431921b3
// Unix domain socket local IPC transport with 0700 directory and 0600 socket permissions.

//go:build !windows

package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"path/filepath"
)

func ipcSocketPath(userDataDir string) string {
	direct := filepath.Join(userDataDir, "ipc", "mygopia.sock")
	// Unix domain socket sun_path is capped at 104 bytes on macOS / 108 bytes on Linux.
	if len(direct) <= 96 {
		return direct
	}
	sum := sha256.Sum256([]byte(filepath.Clean(userDataDir)))
	shortHash := hex.EncodeToString(sum[:6])
	base := os.TempDir()
	cand := filepath.Join(base, fmt.Sprintf("mygopia-ipc-%d-%s", os.Getuid(), shortHash), "s.sock")
	if len(cand) <= 96 {
		return cand
	}
	return filepath.Join("/tmp", fmt.Sprintf("mygopia-%d-%s.sock", os.Getuid(), shortHash))
}

func listenLocalIPC(userDataDir string) (net.Listener, string, func(), error) {
	sock := ipcSocketPath(userDataDir)
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		return nil, "", nil, err
	}
	_ = os.Chmod(filepath.Dir(sock), 0o700)
	_ = os.Remove(sock)

	ln, err := net.Listen("unix", sock)
	if err != nil {
		return nil, "", nil, err
	}
	_ = os.Chmod(sock, 0o600)
	cleanup := func() {
		_ = os.Remove(sock)
	}
	return ln, "", cleanup, nil
}

func dialLocalIPC(ctx context.Context, userDataDir string) (net.Conn, string, error) {
	sock := ipcSocketPath(userDataDir)
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", sock)
	if err != nil {
		return nil, "", err
	}
	return conn, "", nil
}
