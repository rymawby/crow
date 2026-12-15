package main

import (
	"fmt"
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

// TestCrowPalettePTYHelperProcess runs the real terminal UI inside a PTY for
// TestPaletteDiscoveryAndRecentsCapInARealPTY.
func TestCrowPalettePTYHelperProcess(t *testing.T) {
	if os.Getenv("CROW_PALETTE_PTY_HELPER") != "1" {
		return
	}
	os.Exit(run(nil, os.Stdout, os.Stderr))
}

// TestPaletteDiscoveryAndRecentsCapInARealPTY drives the real binary against a
// disposable vault large enough that board indexing cannot be part of the
// opening keystroke. It proves the palette opens before indexing completes,
// that command search works immediately, that a never-opened marked board is
// discovered in the background, and that the empty-query recents cap keeps the
// persisted history searchable.
func TestPaletteDiscoveryAndRecentsCapInARealPTY(t *testing.T) {
	if os.Getenv("CROW_PALETTE_PTY_HELPER") == "1" {
		t.Skip("helper process")
	}
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	if err := os.MkdirAll(vault, 0o700); err != nil {
		t.Fatal(err)
	}
	const noteCount = 2500
	for index := 0; index < noteCount; index++ {
		path := filepath.Join(vault, fmt.Sprintf("Note %04d.md", index))
		if err := os.WriteFile(path, []byte("# Note\n\nBody paragraph for authorized discovery.\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	discovered := filepath.Join(vault, "Discovered board.md")
	if err := os.WriteFile(discovered, []byte("---\nkanban-plugin: board\n---\n## Backlog\n- [ ] Found in the vault\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(vault, "Legacy board.md")
	if err := os.WriteFile(legacy, []byte("---\nkanban-plugin: basic\n---\n## Todo\n- [ ] Legacy marker\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	ws.AddVault("vault-1", vault)
	var recents []string
	for index := 1; index <= 7; index++ {
		path := filepath.Join(vault, fmt.Sprintf("Board %02d.md", index))
		body := fmt.Sprintf("---\nkanban-plugin: board\n---\n## Lane\n- [ ] Recent %02d\n", index)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		recents = append(recents, path)
		ws.RecordRecentBoard(path, "")
	}
	workspacePath := filepath.Join(dir, "workspace.json")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CROW_WORKSPACE_PATH", workspacePath)

	command := exec.Command(os.Args[0], "-test.run=^TestCrowPalettePTYHelperProcess$")
	command.Env = append(os.Environ(),
		"CROW_PALETTE_PTY_HELPER=1",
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
			time.Sleep(20 * time.Millisecond)
		}
		return false
	}
	send := func(value string) {
		if _, err := terminal.Write([]byte(value)); err != nil {
			t.Fatal(err)
		}
	}

	if !waitFor("Crow · Inbox · Active", 15*time.Second) {
		t.Fatalf("the PTY never rendered the Inbox default screen: %q", screen())
	}
	if strings.Contains(screen(), "All work") {
		t.Fatalf("startup exposed the retired aggregate board: %q", screen())
	}

	opened := time.Now()
	send("\x10") // Ctrl+P
	if !waitFor("Command palette", 10*time.Second) {
		t.Fatalf("the palette did not open: %q", screen())
	}
	paletteLatency := time.Since(opened)

	// Command search is usable immediately, without waiting for vault-wide
	// board indexing.
	send("create new board")
	if !waitFor("Create New Board", 5*time.Second) {
		t.Fatalf("commands were not searchable while boards were indexed: %q", screen())
	}
	indexedAt := time.Now()
	if !waitFor("Indexed", 20*time.Second) {
		t.Fatalf("discovery never reported completion: %q", screen())
	}
	indexing := time.Since(indexedAt)
	t.Logf("palette visible after %s; indexing of %d authorized notes completed within %s",
		paletteLatency.Round(time.Millisecond), noteCount+9, indexing.Round(time.Millisecond))
	if paletteLatency > 2*time.Second {
		t.Errorf("palette took %s to open over %d authorized notes", paletteLatency, noteCount)
	}

	send("\x15") // Ctrl+U clears the query
	send("discovered board")
	if !waitFor("Discovered board", 5*time.Second) {
		t.Fatalf("the never-opened marked board was not discovered: %q", screen())
	}
	send("\r")
	if !waitFor("Crow · Board · Discovered board", 5*time.Second) {
		t.Fatalf("the discovered board did not open: %q", screen())
	}

	// Reopen with an empty query: the five-row recents cap is visible, and the
	// oldest persisted recent is still searchable and openable.
	send("\x10")
	if !waitFor("showing 5 of 8 recents", 10*time.Second) {
		t.Fatalf("the empty-query recents cap was not reported: %q", screen())
	}
	send("board 01")
	if !waitFor("Board 01", 5*time.Second) {
		t.Fatalf("the oldest recent was not searchable: %q", screen())
	}
	send("\r")
	if !waitFor("Crow · Board · Board 01", 5*time.Second) {
		t.Fatalf("the oldest recent did not open: %q", screen())
	}
	if oldest := recents[0]; !strings.HasSuffix(oldest, "Board 01.md") {
		t.Fatalf("fixture order changed: %q", oldest)
	}

	send("q")
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		_ = command.Process.Kill()
		t.Fatal("the terminal did not exit after q")
	}
}
