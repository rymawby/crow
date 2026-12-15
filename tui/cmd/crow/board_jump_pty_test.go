package main

import (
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

// TestCrowBoardJumpPTYHelperProcess runs the real terminal UI inside a PTY for
// TestInboxBoardJumpAndQuietPaletteInARealPTY.
func TestCrowBoardJumpPTYHelperProcess(t *testing.T) {
	if os.Getenv("CROW_BOARD_JUMP_PTY_HELPER") != "1" {
		return
	}
	os.Exit(run(nil, os.Stdout, os.Stderr))
}

// TestInboxBoardJumpAndQuietPaletteInARealPTY drives the compiled terminal
// binary from Inbox: b opens a board-only jump list that discovers a marked
// vault board and excludes plain notes, Enter opens the board, and Ctrl+P's
// empty-query opening list omits plain notes while typing still finds them.
func TestInboxBoardJumpAndQuietPaletteInARealPTY(t *testing.T) {
	if os.Getenv("CROW_BOARD_JUMP_PTY_HELPER") == "1" {
		t.Skip("helper process")
	}
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	if err := os.MkdirAll(filepath.Join(vault, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixture := func(name, body string) string {
		t.Helper()
		path := filepath.Join(vault, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	if err := os.WriteFile(filepath.Join(vault, ".obsidian", "app.json"), []byte(`{"userIgnoreFilters":["Ignored/"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	board := writeFixture("Ops Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Ship terminal jump\n")
	plain := writeFixture("Plain Vault Note.md", "# Plain Vault Note\n\nNot a Kanban board.\n")
	archivedBoard := writeFixture("Archived/Old Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Archived work\n")
	ignoredBoard := writeFixture("Ignored/Excluded Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Ignored work\n")
	boardBefore := mustReadFile(t, board)
	plainBefore := mustReadFile(t, plain)
	archivedBefore := mustReadFile(t, archivedBoard)
	ignoredBefore := mustReadFile(t, ignoredBoard)

	ws := workspace.New()
	ws.AddVault("vault-1", vault)
	workspacePath := filepath.Join(dir, "workspace.json")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CROW_WORKSPACE_PATH", workspacePath)

	command := exec.Command(os.Args[0], "-test.run=^TestCrowBoardJumpPTYHelperProcess$")
	command.Env = append(os.Environ(),
		"CROW_BOARD_JUMP_PTY_HELPER=1",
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
			time.Sleep(25 * time.Millisecond)
		}
		return false
	}
	expect := func(fragment string) {
		t.Helper()
		if !waitFor(fragment, 10*time.Second) {
			t.Fatalf("never rendered %q: %q", fragment, screen())
		}
	}
	send := func(value string) {
		t.Helper()
		if _, err := terminal.Write([]byte(value)); err != nil {
			t.Fatal(err)
		}
	}

	expect("Crow · Inbox · Active")
	send("b")
	expect("Crow · Jump to board")
	expect("Ops Board")
	if current := screen(); strings.Contains(current, "Plain Vault Note") {
		t.Fatalf("board jump listed a plain Markdown note:\n%s", current)
	}
	if current := screen(); strings.Contains(current, "Old Board") || strings.Contains(current, "Excluded Board") {
		t.Fatalf("board jump listed an archived or Obsidian-excluded board:\n%s", current)
	}
	if current := screen(); strings.Contains(current, "Command palette") {
		t.Fatalf("b opened the command palette instead of the board jump:\n%s", current)
	}
	send("ops board")
	expect("Ops Board")
	send("\r")
	expect("Crow · Board · Ops Board")

	send("\x1b") // Escape back to Inbox
	expect("Crow · Inbox · Active")
	send("\x10") // Ctrl+P command palette
	expect("Crow · Command palette")
	expect("Indexed")
	if current := screen(); strings.Contains(current, "Plain Vault Note") || strings.Contains(current, "Old Board") || strings.Contains(current, "Excluded Board") {
		t.Fatalf("empty-query command palette rendered a note or archived/excluded board:\n%s", current)
	}
	send("old board")
	if waitFor("Old Board", 300*time.Millisecond) {
		t.Fatalf("typed palette search surfaced an archived board:\n%s", screen())
	}
	send("\x15") // Ctrl+U clear query
	send("plain vault note")
	expect("Plain Vault Note")
	send("\r")
	expect("Crow · Plain Vault Note")

	send("\x1b")
	expect("Crow · Inbox · Active")
	send("q")
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		_ = command.Process.Kill()
		t.Fatal("the terminal did not exit after q")
	}
	if got := mustReadFile(t, board); got != boardBefore {
		t.Fatalf("board jump rewrote the board file:\n%s", got)
	}
	if got := mustReadFile(t, plain); got != plainBefore {
		t.Fatalf("board jump rewrote the plain note:\n%s", got)
	}
	if got := mustReadFile(t, archivedBoard); got != archivedBefore {
		t.Fatalf("board jump rewrote the archived board:\n%s", got)
	}
	if got := mustReadFile(t, ignoredBoard); got != ignoredBefore {
		t.Fatalf("board jump rewrote the ignored board:\n%s", got)
	}
}
