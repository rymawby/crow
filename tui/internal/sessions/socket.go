package sessions

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// HostSocketPath returns a short Unix socket path in the system temp directory
// (Unix socket paths are limited to roughly 104 bytes on macOS).
func HostSocketPath(root string) string {
	return filepath.Join(os.TempDir(), "crow-host-"+shortHash(root)+".sock")
}

// Serve accepts newline-delimited JSON requests on the Unix socket until the
// server is shut down or the listener fails.
func (s *Server) Serve(socket string) error {
	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		return err
	}
	removeQuiet(socket)
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.listener = listener
	s.mu.Unlock()
	defer listener.Close()
	defer removeQuiet(socket)
	for {
		conn, err := listener.Accept()
		if err != nil {
			if s.isShutdown() {
				return nil
			}
			return err
		}
		go s.serveConn(conn)
	}
}

func (s *Server) isShutdown() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shutdown
}

func (s *Server) serveConn(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	decoder := json.NewDecoder(bufio.NewReader(conn))
	var req Request
	if err := decoder.Decode(&req); err != nil {
		return
	}
	resp := s.Handle(req)
	_ = json.NewEncoder(conn).Encode(resp)
}

// Client talks to either an in-process host (tests/embedded) or the detached
// host process over the Unix socket.
type Client struct {
	mu     sync.Mutex
	root   string
	socket string
	local  *Server
	closed bool
}

func (c *Client) Do(req Request) (Response, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return Response{}, errors.New("the session client is closed")
	}
	if c.local != nil {
		if c.local.isShutdown() {
			return Response{}, errors.New("the session host is not running")
		}
		return c.local.Handle(req), nil
	}
	conn, err := net.DialTimeout("unix", c.socket, 2*time.Second)
	if err != nil {
		return Response{}, fmt.Errorf("session host unavailable: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return Response{}, err
	}
	var resp Response
	if err := json.NewDecoder(bufio.NewReader(conn)).Decode(&resp); err != nil {
		return Response{}, err
	}
	return resp, nil
}

func (c *Client) Close() {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
}

// LocalClient wraps an in-process server for tests and embedded hosts.
func LocalClient(server *Server, root string) *Client {
	return &Client{root: root, local: server}
}

var (
	registryMu sync.Mutex
	registry   = map[string]*Server{}
)

func StartLocal(opts Options) *Client {
	registryMu.Lock()
	defer registryMu.Unlock()
	root := opts.Root
	if existing := registry[root]; existing != nil && !existing.isShutdown() {
		return &Client{root: root, local: existing}
	}
	server := NewServer(opts)
	registry[root] = server
	return &Client{root: root, local: server}
}

// StopLocal shuts down an in-process host registered for root (if any).
func StopLocal(root string) {
	registryMu.Lock()
	server := registry[root]
	delete(registry, root)
	registryMu.Unlock()
	if server != nil {
		server.Shutdown()
	}
}

// Ensure connects to an existing host at root or starts one. In production
// (a compiled crow binary) a detached `crow host serve` process is spawned; in
// Go test binaries or when Options.InProcess is set an in-process host keeps
// the TUI runnable without a second binary.
func Ensure(root, workspacePath string, opts Options) (*Client, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	opts.Root = root
	opts.WorkspacePath = workspacePath
	socket := HostSocketPath(root)
	if tryExisting(socket) {
		return &Client{root: root, socket: socket}, nil
	}
	if opts.InProcess || isTestBinary() || os.Getenv("CROW_SESSION_IN_PROCESS") == "1" {
		return StartLocal(opts), nil
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	logFile, logErr := os.OpenFile(filepath.Join(root, "host.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if logErr != nil {
		return nil, logErr
	}
	command := exec.Command(executable, "host", "serve", "--root", root, "--workspace", workspacePath)
	command.Env = append(os.Environ(), "CROW_WORKSPACE_PATH="+workspacePath)
	command.Stdin = nil
	command.Stdout = logFile
	command.Stderr = logFile
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := command.Start(); err != nil {
		_ = logFile.Close()
		return nil, fmt.Errorf("the session host could not start: %w", err)
	}
	_ = logFile.Close()
	_ = command.Process.Release()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if tryExisting(socket) {
			return &Client{root: root, socket: socket}, nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	return nil, errors.New("the session host did not start in time; see " + filepath.Join(root, "host.log"))
}

// QueryNoteEditorState asks an already-running session host whether the note
// has a live Neovim editor with unsaved changes. It never starts a host; a
// missing or stale socket means no detached editor exists for the note.
func QueryNoteEditorState(root, notePath string) (NoteEditorState, error) {
	root = strings.TrimSpace(root)
	notePath = strings.TrimSpace(notePath)
	if root == "" || notePath == "" {
		return NoteEditorState{}, nil
	}
	socket := HostSocketPath(root)
	if _, err := os.Stat(socket); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return NoteEditorState{}, nil
		}
		return NoteEditorState{}, err
	}
	conn, err := net.DialTimeout("unix", socket, time.Second)
	if err != nil {
		if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, os.ErrNotExist) {
			return NoteEditorState{}, nil
		}
		return NoteEditorState{}, fmt.Errorf("the session host is unavailable: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(9 * time.Second))
	if err := json.NewEncoder(conn).Encode(Request{Op: "editor-state", NotePath: notePath}); err != nil {
		return NoteEditorState{}, err
	}
	var resp Response
	if err := json.NewDecoder(bufio.NewReader(conn)).Decode(&resp); err != nil {
		return NoteEditorState{}, err
	}
	if resp.Error != "" {
		return NoteEditorState{}, errors.New(resp.Error)
	}
	if resp.Editor == nil {
		return NoteEditorState{}, nil
	}
	return *resp.Editor, nil
}

// AttachExisting returns a client for an already-running session host at
// root without starting one. Passive UI discovery uses this so polling never
// launches a host, provider, or editor.
func AttachExisting(root string) (*Client, bool) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, false
	}
	socket := HostSocketPath(root)
	if !tryExisting(socket) {
		return nil, false
	}
	return &Client{root: root, socket: socket}, true
}

func tryExisting(socket string) bool {
	conn, err := net.DialTimeout("unix", socket, 150*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func isTestBinary() bool {
	name := filepath.Base(os.Args[0])
	return strings.HasSuffix(name, ".test") || strings.HasSuffix(name, "-test") || strings.Contains(name, "go-build")
}

// StopHost stops a detached or in-process host for root and removes its socket.
func StopHost(root string) error {
	root, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	StopLocal(root)
	socket := HostSocketPath(root)
	client := &Client{root: root, socket: socket}
	if tryExisting(socket) {
		_, _ = client.Do(Request{Op: "shutdown"})
	}
	// Wait briefly for the listener file to disappear.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if _, statErr := os.Stat(socket); errors.Is(statErr, os.ErrNotExist) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	removeQuiet(socket)
	return nil
}
