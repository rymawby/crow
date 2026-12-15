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

// TestCrowLeaderNavPTYHelperProcess runs the real terminal UI inside a PTY for
// TestLeaderNavigationInARealPTY.
func TestCrowLeaderNavPTYHelperProcess(t *testing.T) {
	if os.Getenv("CROW_LEADER_NAV_PTY_HELPER") != "1" {
		return
	}
	os.Exit(run(nil, os.Stdout, os.Stderr))
}

// TestLeaderNavigationInARealPTY drives linked-board shortlists, Open boards
// switching/back and the Apps rows through the real binary with disposable
// Markdown, an isolated workspace and no installed application launched.
func TestLeaderNavigationInARealPTY(t *testing.T) {
	if os.Getenv("CROW_LEADER_NAV_PTY_HELPER") == "1" {
		t.Skip("helper process")
	}
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	if err := os.MkdirAll(filepath.Join(vault, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "Child A.md"),
		[]byte("---\nkanban-plugin: board\n---\n## To do\n- [ ] A task\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "Child B.md"),
		[]byte("---\nkanban-plugin: board\n---\n## To do\n- [ ] B task\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(vault, "Parent.md")
	if err := os.WriteFile(parent, []byte("---\nkanban-plugin: board\n---\n## To do\n- [ ] Pick [[Child A]] or [[Child B]]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	obsidian := filepath.Join(dir, "Obsidian.app")
	if err := os.WriteFile(obsidian, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	ws.AddFile("parent-1", parent, "")
	ws.AddVault("vault-1", vault)
	ws.RecordOpenBoard(parent, "Parent")
	ws.CurrentBoardPath = parent
	workspacePath := filepath.Join(dir, "workspace.json")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	before := mustReadFile(t, parent)

	command := exec.Command(os.Args[0], "-test.run=^TestCrowLeaderNavPTYHelperProcess$")
	command.Env = append(os.Environ(),
		"CROW_LEADER_NAV_PTY_HELPER=1",
		"CROW_WORKSPACE_PATH="+workspacePath,
		"CROW_OBSIDIAN_APP="+obsidian,
		"CROW_DISABLE_CAPTURE_URL=1",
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
	waitForAbsent := func(fragment string, timeout time.Duration) bool {
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			if !strings.Contains(screen(), fragment) {
				return true
			}
			time.Sleep(25 * time.Millisecond)
		}
		return false
	}
	send := func(text string) {
		t.Helper()
		if _, err := terminal.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}

	if !waitFor("Crow · Board · Parent", 10*time.Second) {
		t.Fatalf("the PTY never rendered the marked parent board: %q", screen())
	}
	if !waitFor("Pick [[Child A]]", 5*time.Second) {
		t.Fatalf("the parent board task did not render: %q", screen())
	}
	send(" ")
	if !waitFor("Open as Kanban board", 3*time.Second) {
		t.Fatalf("the leader did not offer the linked board: %q", screen())
	}
	send("k")
	if !waitFor("Kanban boards", 3*time.Second) ||
		!strings.Contains(screen(), "1  Child A") || !strings.Contains(screen(), "2  Child B") {
		t.Fatalf("the linked-board shortlist did not appear: %q", screen())
	}
	send("2")
	if !waitFor("B task", 5*time.Second) {
		t.Fatalf("selecting the shortlist row did not open Child B: %q", screen())
	}
	if !waitFor("Opened board Child B.md", 3*time.Second) {
		t.Fatalf("the board-open message was not visible: %q", screen())
	}

	send(" ")
	if !waitFor("Open boards", 3*time.Second) {
		t.Fatalf("Open boards was not offered on the board: %q", screen())
	}
	send("o")
	if !waitFor("Close current board", 3*time.Second) {
		t.Fatalf("Open boards rows did not appear: %q", screen())
	}
	send("b")
	if !waitFor("Went back to the previous destination", 5*time.Second) ||
		!strings.Contains(screen(), "▶ [ ] Pick [[Child A]]") {
		t.Fatalf("Go back did not restore the parent board task: %q", screen())
	}

	send(" ")
	if !waitFor("Open as Kanban board", 3*time.Second) {
		t.Fatalf("the leader did not reopen on the parent board: %q", screen())
	}
	send("a")
	if !waitFor("Open in default editor", 3*time.Second) {
		t.Fatalf("the Apps rows did not include the default editor: %q", screen())
	}
	if !strings.Contains(screen(), "Obsidian") || !strings.Contains(screen(), "T3 Code") {
		t.Fatalf("the Apps rows did not include Obsidian and T3 Code: %q", screen())
	}
	// Escape dismisses without launching any application.
	send("\x1b")
	if !waitForAbsent("Open in default editor", 3*time.Second) || !waitForAbsent("Esc close", 3*time.Second) {
		t.Fatalf("Escape did not dismiss the leader menu: %q", screen())
	}

	if got := mustReadFile(t, parent); got != before {
		t.Fatalf("the PTY navigation rewrote the source note: %q", got)
	}
	_, _ = terminal.Write([]byte{0x03})
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("the terminal did not exit after ctrl+c: %q", screen())
	}
}

func mustReadFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
