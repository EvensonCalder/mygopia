// @scope.file service.ipc
// @hash sha256:ba8e0360a023371f
// @implements spec.architecture sha256:4ebf85bc431921b3
// @ref default service.core sha256:d58bdf53eaae61a7
// @ref default service.ipc_unix sha256:0fe2f0cd09da7ee2
// @ref default service.ipc_windows sha256:ba2ce0c2684f216c
// Single-user local JSON-RPC IPC server, client, and automatic GUI-first / headless-fallback connector.

package service

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

const maxIPCMessageBytes = 16 << 20 // 16 MiB

type ipcRequest struct {
	ID     int64           `json:"id"`
	Token  string          `json:"token,omitempty"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

type ipcResponse struct {
	ID     int64           `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// Caller abstracts invoking Mygopia service methods either via a running GUI's IPC server or headless in-process.
type Caller interface {
	Call(ctx context.Context, method string, params any, out any) error
	Mode() string
	Close() error
}

// IPCServer exposes a live Service over a single-user local IPC listener.
type IPCServer struct {
	svc     *Service
	ln      net.Listener
	token   string
	cleanup func()
	closed  atomic.Bool
	wg      sync.WaitGroup
	mu      sync.Mutex
	conns   map[net.Conn]struct{}
	cancel  context.CancelFunc
	baseCtx context.Context
}

// StartIPCServer starts the single-user local IPC listener inside userDataDir/ipc.
func StartIPCServer(userDataDir string, svc *Service) (*IPCServer, error) {
	if svc == nil {
		return nil, errors.New("service is nil")
	}
	ln, token, cleanup, err := listenLocalIPC(userDataDir)
	if err != nil {
		return nil, err
	}
	baseCtx, cancel := context.WithCancel(context.Background())
	srv := &IPCServer{
		svc:     svc,
		ln:      ln,
		token:   token,
		cleanup: cleanup,
		conns:   make(map[net.Conn]struct{}),
		baseCtx: baseCtx,
		cancel:  cancel,
	}
	srv.wg.Add(1)
	go srv.acceptLoop()
	return srv, nil
}

// Close shuts down the IPC server, forcibly closes active client connections so shutdown never deadlocks,
// and removes its endpoint file.
func (s *IPCServer) Close() error {
	if s == nil || s.closed.Swap(true) {
		return nil
	}
	if s.cancel != nil {
		s.cancel()
	}
	err := s.ln.Close()

	// Close all active client sockets so idle readers (e.g. long-lived MCP processes) unblock immediately.
	s.mu.Lock()
	for c := range s.conns {
		_ = c.Close()
	}
	s.mu.Unlock()

	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
	}
	if s.cleanup != nil {
		s.cleanup()
	}
	return err
}

func (s *IPCServer) acceptLoop() {
	defer s.wg.Done()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			if s.closed.Load() {
				return
			}
			continue
		}
		s.mu.Lock()
		if s.closed.Load() {
			s.mu.Unlock()
			_ = conn.Close()
			return
		}
		s.conns[conn] = struct{}{}
		s.mu.Unlock()

		s.wg.Add(1)
		go func(c net.Conn) {
			defer s.wg.Done()
			defer func() {
				s.mu.Lock()
				delete(s.conns, c)
				s.mu.Unlock()
				_ = c.Close()
			}()
			s.serveConn(c)
		}(conn)
	}
}

func (s *IPCServer) serveConn(conn net.Conn) {
	reader := bufio.NewReaderSize(conn, 64*1024)
	enc := json.NewEncoder(conn)
	for {
		line, err := readBoundedLine(reader, maxIPCMessageBytes)
		if err != nil {
			if !errors.Is(err, io.EOF) {
				_ = enc.Encode(ipcResponse{Error: err.Error()})
			}
			return
		}
		if len(line) == 0 {
			continue
		}
		var req ipcRequest
		if err := json.Unmarshal(line, &req); err != nil {
			_ = enc.Encode(ipcResponse{Error: "invalid JSON request: " + err.Error()})
			continue
		}
		if s.token != "" && req.Token != s.token {
			_ = enc.Encode(ipcResponse{ID: req.ID, Error: "unauthorized IPC request"})
			return
		}
		ctx, cancel := context.WithTimeout(s.baseCtx, 2*time.Minute)
		res, callErr := s.svc.Call(ctx, req.Method, req.Params)
		cancel()
		resp := ipcResponse{ID: req.ID}
		if callErr != nil {
			resp.Error = callErr.Error()
		} else if res != nil {
			raw, mErr := json.Marshal(res)
			if mErr != nil {
				resp.Error = mErr.Error()
			} else {
				resp.Result = raw
			}
		}
		if err := enc.Encode(resp); err != nil {
			return
		}
	}
}

func readBoundedLine(r *bufio.Reader, limit int) ([]byte, error) {
	var out []byte
	for {
		chunk, isPrefix, err := r.ReadLine()
		if err != nil {
			return nil, err
		}
		out = append(out, chunk...)
		if len(out) > limit {
			return nil, fmt.Errorf("IPC message exceeds %d bytes", limit)
		}
		if !isPrefix {
			return out, nil
		}
	}
}

// IPCClient talks to a running GUI IPCServer.
type IPCClient struct {
	mu          sync.Mutex
	userDataDir string
	conn        net.Conn
	reader      *bufio.Reader
	token       string
	nextID      atomic.Int64
}

// DialIPC connects to a running Mygopia GUI IPC server inside userDataDir/ipc.
func DialIPC(ctx context.Context, userDataDir string) (*IPCClient, error) {
	conn, token, err := dialLocalIPC(ctx, userDataDir)
	if err != nil {
		return nil, err
	}
	c := &IPCClient{
		userDataDir: userDataDir,
		conn:        conn,
		reader:      bufio.NewReaderSize(conn, 64*1024),
		token:       token,
	}
	var pong map[string]any
	pctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	if err := c.Call(pctx, "ping", nil, &pong); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

func (c *IPCClient) Mode() string { return "gui" }

func (c *IPCClient) Close() error {
	if c == nil || c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

func (c *IPCClient) Call(ctx context.Context, method string, params any, out any) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	var rawParams json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		rawParams = b
	}

	err := c.callLocked(ctx, method, rawParams, out)
	if err != nil && method != "ping" && c.userDataDir != "" && isTransportError(err) {
		if c.redialLocked(ctx) == nil {
			err = c.callLocked(ctx, method, rawParams, out)
		}
	}
	return err
}

func isTransportError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	var opErr *net.OpError
	return errors.As(err, &opErr)
}

func (c *IPCClient) redialLocked(ctx context.Context) error {
	if c.conn != nil {
		_ = c.conn.Close()
		c.conn = nil
	}
	dctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	conn, token, err := dialLocalIPC(dctx, c.userDataDir)
	if err != nil {
		return err
	}
	c.conn = conn
	c.reader = bufio.NewReaderSize(conn, 64*1024)
	c.token = token
	return nil
}

func (c *IPCClient) callLocked(ctx context.Context, method string, rawParams json.RawMessage, out any) error {
	if c.conn == nil {
		return net.ErrClosed
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = c.conn.SetDeadline(deadline)
		defer func() { _ = c.conn.SetDeadline(time.Time{}) }()
	}
	req := ipcRequest{
		ID:     c.nextID.Add(1),
		Token:  c.token,
		Method: method,
		Params: rawParams,
	}
	b, err := json.Marshal(req)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if _, err := c.conn.Write(b); err != nil {
		return err
	}
	line, err := readBoundedLine(c.reader, maxIPCMessageBytes)
	if err != nil {
		return err
	}
	var resp ipcResponse
	if err := json.Unmarshal(line, &resp); err != nil {
		return err
	}
	if resp.Error != "" {
		return errors.New(resp.Error)
	}
	if out != nil && len(resp.Result) > 0 {
		return json.Unmarshal(resp.Result, out)
	}
	return nil
}

// LocalCaller wraps an in-process *Service to satisfy Caller.
type LocalCaller struct {
	Svc *Service
}

func (l *LocalCaller) Mode() string { return "headless" }
func (l *LocalCaller) Close() error { return l.Svc.Close() }

func (l *LocalCaller) Call(ctx context.Context, method string, params any, out any) error {
	var rawParams json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		rawParams = b
	}
	res, err := l.Svc.Call(ctx, method, rawParams)
	if err != nil {
		return err
	}
	if out != nil && res != nil {
		b, err := json.Marshal(res)
		if err != nil {
			return err
		}
		return json.Unmarshal(b, out)
	}
	return nil
}

// ConnectOrHeadless connects to a running GUI IPC server first (avoiding bbolt lock contention and keeping
// GUI live-synced), automatically falling back to an in-process headless Service when GUI is closed.
func ConnectOrHeadless(ctx context.Context, opts Options) (Caller, error) {
	userDataDir := opts.UserDataDir
	if userDataDir == "" {
		if ud, _, _, err := DefaultDirs(); err == nil {
			userDataDir = ud
		}
	}
	if userDataDir != "" && !opts.DisableServers {
		dctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		client, err := DialIPC(dctx, userDataDir)
		cancel()
		if err == nil {
			return client, nil
		}
	}
	svc, err := New(opts)
	if err != nil {
		return nil, err
	}
	return &LocalCaller{Svc: svc}, nil
}
