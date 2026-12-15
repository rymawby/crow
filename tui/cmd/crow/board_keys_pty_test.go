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

// TestCrowBoardKeysPTYHelperProcess runs the real terminal UI inside a PTY for
// TestCommandCardMovementAndDeletionInARealPTY.
func TestCrowBoardKeysPTYHelperProcess(t *testing.T) {
	if os.Getenv("CROW_BOARD_KEYS_PTY_HELPER") != "1" {
		return
	}
	os.Exit(run(nil, os.Stdout, os.Stderr))
}

// TestCommandCardMovementAndDeletionInARealPTY sends CSI-u Super sequences to
// the compiled terminal binary: Command+Right moves the focused card to Done,
// Command+Left moves it back, Command+l moves it again, and
// Command+Backspace deletes the focused card while preserving its linked note.
func TestCommandCardMovementAndDeletionInARealPTY(t *testing.T) {
	if os.Getenv("CROW_BOARD_KEYS_PTY_HELPER") == "1" {
		t.Skip("helper process")
	}
	dir := t.TempDir()
	linked := filepath.Join(dir, "Linked.md")
	linkedBody := "# Linked\n\nKeep this note.\n"
	if err := os.WriteFile(linked, []byte(linkedBody), 0o600); err != nil {
		t.Fatal(err)
	}
	board := filepath.Join(dir, "Board.md")
	boardBody := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha [[Linked]]\n- [ ] Beta\n## Done\n- [ ] Gamma\n"
	if err := os.WriteFile(board, []byte(boardBody), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	ws.RecordOpenBoard(board, "Board")
	ws.CurrentBoardPath = board
	workspacePath := filepath.Join(dir, "workspace.json")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CROW_WORKSPACE_PATH", workspacePath)

	command := exec.Command(os.Args[0], "-test.run=^TestCrowBoardKeysPTYHelperProcess$")
	command.Env = append(os.Environ(),
		"CROW_BOARD_KEYS_PTY_HELPER=1",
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
	waitBoard := func(fragment string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if strings.Contains(readBoardFile(t, board), fragment) {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("board never contained %q:\n%s", fragment, readBoardFile(t, board))
	}
	send := func(value string) {
		t.Helper()
		if _, err := terminal.Write([]byte(value)); err != nil {
			t.Fatal(err)
		}
	}

	expect("Crow · Board · Board")
	expect("Cmd+←↑↓→ move")
	send("\x1b[57351;9u") // CSI-u Command+Right
	waitBoard("## To do\n- [ ] Beta\n## Done\n- [ ] Alpha [[Linked]]\n- [ ] Gamma\n")
	send("\x1b[57350;9u") // CSI-u Command+Left
	waitBoard("## To do\n- [ ] Alpha [[Linked]]\n- [ ] Beta\n## Done\n- [ ] Gamma\n")
	send("\x1b[108;9u") // CSI-u Command+l
	waitBoard("## To do\n- [ ] Beta\n## Done\n- [ ] Alpha [[Linked]]\n- [ ] Gamma\n")
	send("\x1b[127;9u") // CSI-u Command+Backspace
	waitBoard("## To do\n- [ ] Beta\n## Done\n- [ ] Gamma\n")
	if strings.Contains(readBoardFile(t, board), "Alpha") {
		t.Fatalf("Command+Backspace left Alpha in the board:\n%s", readBoardFile(t, board))
	}
	if got := readBoardFile(t, linked); got != linkedBody {
		t.Fatalf("Command+Backspace changed the linked note:\n%s", got)
	}
	expect("Removed board card")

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

func readBoardFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
