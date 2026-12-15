package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/vt"
	"github.com/creack/pty"

	"crow/tui/internal/workspace"
)

// TestCrowObservationPTYHelperProcess runs the real terminal UI inside a PTY
// for TestObservationRefreshesARealPTYWithoutReloadKey.
func TestCrowObservationPTYHelperProcess(t *testing.T) {
	if os.Getenv("CROW_OBSERVATION_PTY_HELPER") != "1" {
		return
	}
	os.Exit(run(nil, os.Stdout, os.Stderr))
}

func TestObservationRefreshesARealPTYWithoutReloadKey(t *testing.T) {
	if os.Getenv("CROW_OBSERVATION_PTY_HELPER") == "1" {
		t.Skip("helper process")
	}
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	note := filepath.Join(dir, "Alpha.md")
	if err := os.WriteFile(note, []byte("# Alpha\n\nOriginal body\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	ws.AddFile("m1", note, "")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CROW_WORKSPACE_PATH", workspacePath)

	command := exec.Command(os.Args[0], "-test.run=^TestCrowObservationPTYHelperProcess$")
	command.Env = append(os.Environ(),
		"CROW_OBSERVATION_PTY_HELPER=1",
		"CROW_WORKSPACE_PATH="+workspacePath,
		"TERM=xterm-256color",
		"NO_COLOR=1",
		"EDITOR=true",
	)
	terminal, err := pty.Start(command)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = terminal.Close()
		_ = command.Process.Kill()
		_, _ = command.Process.Wait()
	}()
	if err := pty.Setsize(terminal, &pty.Winsize{Rows: 30, Cols: 120}); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	emulator := vt.NewSafeEmulator(120, 30)
	// Drain terminal query responses; the emulator blocks a write until its
	// response pipe is read, and Bubble Tea's startup probes may ask for one.
	go func() {
		buffer := make([]byte, 1024)
		for {
			if _, err := emulator.Read(buffer); err != nil {
				return
			}
		}
	}()
	go func() {
		buffer := make([]byte, 8192)
		for {
			count, readErr := terminal.Read(buffer)
			if count > 0 {
				mu.Lock()
				_, _ = emulator.Write(buffer[:count])
				mu.Unlock()
			}
			if readErr != nil {
				return
			}
		}
	}()
	screen := func() string {
		mu.Lock()
		defer mu.Unlock()
		return emulator.Render()
	}
	waitFor := func(fragment string, timeout time.Duration) bool {
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			if strings.Contains(screen(), fragment) {
				return true
			}
			time.Sleep(25 * time.Millisecond)
		}
		return false
	}

	if !waitFor("Crow · Inbox · Active", 10*time.Second) {
		t.Fatalf("the PTY never rendered the Inbox root screen: %q", screen())
	}

	// This is a separate process from the PTY child and uses the same durable
	// workspace, so it exercises the real cross-process observation path.
	if code := run([]string{"capture", "--title", "Live capture", "--origin", "PTY"}, io.Discard, io.Discard); code != 0 {
		t.Fatalf("headless capture exited with %d", code)
	}
	if !waitFor("new capture", 8*time.Second) {
		t.Fatalf("the live capture did not appear without r: %q", screen())
	}
	if !waitFor("Live capture", 5*time.Second) {
		t.Fatalf("the Inbox row was not rendered: %q", screen())
	}

	// Notes stay reachable through ordinary palette discovery and detail.
	_, _ = terminal.Write([]byte("\x10")) // Ctrl+P
	if !waitFor("Command palette", 3*time.Second) {
		t.Fatalf("the palette did not open: %q", screen())
	}
	_, _ = terminal.Write([]byte("Alpha"))
	if !waitFor("Alpha ·", 3*time.Second) {
		t.Fatalf("the member note was not discoverable: %q", screen())
	}
	_, _ = terminal.Write([]byte("\r"))
	if !waitFor("Original body", 5*time.Second) {
		t.Fatalf("the note detail did not open: %q", screen())
	}
	if err := os.WriteFile(note, []byte("# Alpha edited\n\nExternal body\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !waitFor("Alpha edited", 8*time.Second) {
		t.Fatalf("the external note edit did not refresh the open detail without r: %q", screen())
	}

	_, _ = terminal.Write([]byte{0x03})
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the terminal did not exit after q")
	}
}
