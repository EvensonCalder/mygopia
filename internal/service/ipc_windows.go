// @scope.file service.ipc_windows
// @hash sha256:ba2ce0c2684f216c
// @implements spec.architecture sha256:4ebf85bc431921b3
// Windows single-user loopback IPC transport authenticated with a 256-bit per-session bearer token.

//go:build windows

package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
)

type windowsEndpoint struct {
	Addr  string `json:"addr"`
	Token string `json:"token"`
}

func ipcEndpointPath(userDataDir string) string {
	return filepath.Join(userDataDir, "ipc", "endpoint.json")
}

func listenLocalIPC(userDataDir string) (net.Listener, string, func(), error) {
	epPath := ipcEndpointPath(userDataDir)
	if err := os.MkdirAll(filepath.Dir(epPath), 0o700); err != nil {
		return nil, "", nil, err
	}
	tokBytes := make([]byte, 32)
	if _, err := rand.Read(tokBytes); err != nil {
		return nil, "", nil, err
	}
	token := hex.EncodeToString(tokBytes)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, "", nil, err
	}
	raw, _ := json.Marshal(windowsEndpoint{Addr: ln.Addr().String(), Token: token})
	if err := os.WriteFile(epPath, raw, 0o600); err != nil {
		_ = ln.Close()
		return nil, "", nil, err
	}
	cleanup := func() {
		_ = os.Remove(epPath)
	}
	return ln, token, cleanup, nil
}

func dialLocalIPC(ctx context.Context, userDataDir string) (net.Conn, string, error) {
	epPath := ipcEndpointPath(userDataDir)
	raw, err := os.ReadFile(epPath)
	if err != nil {
		return nil, "", err
	}
	var ep windowsEndpoint
	if err := json.Unmarshal(raw, &ep); err != nil {
		return nil, "", err
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", ep.Addr)
	if err != nil {
		return nil, "", err
	}
	return conn, ep.Token, nil
}
