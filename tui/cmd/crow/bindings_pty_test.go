package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/vt"
	"github.com/creack/pty"

	"crow/tui/internal/automation"
	"crow/tui/internal/markdown"
	"crow/tui/internal/workspace"
)

// TestCrowBindingsPTYHelperProcess runs the real terminal UI inside a PTY for
// TestColumnBindingRebindInARealPTY.
func TestCrowBindingsPTYHelperProcess(t *testing.T) {
	if os.Getenv("CROW_BINDINGS_PTY_HELPER") != "1" {
		return
	}
	os.Exit(run(nil, os.Stdout, os.Stderr))
}

func ptyColumnID(t *testing.T, path, title string) int {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, column := range markdown.ParseBoard(string(content)).Columns {
		if column.Title == title {
			return column.ID
		}
	}
	t.Fatalf("fixture board has no column %q", title)
	return 0
}

// TestColumnBindingRebindInARealPTY drives the leader → review → column →
// confirmation path in the real binary. The heading shift makes the stored
// selector stale, and the fixture has no script, so the rebind proves that the
// write is only a rules edit.
func TestColumnBindingRebindInARealPTY(t *testing.T) {
	if os.Getenv("CROW_BINDINGS_PTY_HELPER") == "1" {
		t.Skip("helper process")
	}
	dir := t.TempDir()
	note := filepath.Join(dir, "Alpha note.md")
	if err := os.WriteFile(note, []byte("# Alpha note\n\nbody\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	board := filepath.Join(dir, "Board.md")
	before := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n## Done\n- [ ] Beta\n"
	if err := os.WriteFile(board, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	oldDone := ptyColumnID(t, board, "Done")
	folder := filepath.Join(dir, "automation")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	rulesText := "version: 1\nrules:\n  - id: build\n    name: Build handoff\n    column: 'board:" + board + "#" + strconv.Itoa(oldDone) + "'\n" +
		"    event: added\n    action:\n      type: script\n      script: /unused/fixture.sh\n    completion: manual\n"
	rulesPath := filepath.Join(folder, "rules.yaml")
	if err := os.WriteFile(rulesPath, []byte(rulesText), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	ws.AddFile("note-1", note, "")
	ws.RecordOpenBoard(board, "Board")
	ws.CurrentBoardPath = board
	ws.Automation.Acknowledgment = automation.Acknowledge(rulesText, map[string]string{})
	workspacePath := filepath.Join(dir, "workspace.json")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	after := "---\nkanban-plugin: board\n---\n## New\n- [ ] Gamma\n## To do\n- [ ] Alpha\n## Done\n- [ ] Beta\n"
	if err := os.WriteFile(board, []byte(after), 0o600); err != nil {
		t.Fatal(err)
	}

	command := exec.Command(os.Args[0], "-test.run=^TestCrowBindingsPTYHelperProcess$")
	command.Env = append(os.Environ(),
		"CROW_BINDINGS_PTY_HELPER=1",
		"CROW_WORKSPACE_PATH="+workspacePath,
		"CROW_AUTOMATION_FOLDER="+folder,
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
			time.Sleep(20 * time.Millisecond)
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
		if _, err := terminal.Write([]byte(value)); err != nil {
			t.Fatal(err)
		}
	}

	expect("Crow · Board · Board")
	expect("Alpha")
	send(" ")
	expect("Automations")
	send("u")
	expect("Review column bindings")
	send("b")
	expect("Rule bindings")
	expect("not resolved")
	expect("Build handoff")

	// Escape first to prove the chooser is reversible, then review and choose.
	send("\r")
	expect("Choose the column for rule")
	// Move from the first offered column to the unique Done heading.
	send("\x1b[B")
	send("\x1b[B")
	send("\x1b")
	expect("Nothing changes until a column")
	unchanged, err := os.ReadFile(rulesPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(unchanged) != rulesText {
		t.Fatalf("cancelling the chooser rewrote the rules:\n%s", unchanged)
	}
	send("\r")
	expect("Choose the column for rule")
	send("\x1b[B")
	send("\x1b[B")
	send("\r")
	expect("Rebind automation column")
	expect("No automation runs")
	send("\r")
	expect("Rebound")
	expect("No automation ran")

	send("q")
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		_ = command.Process.Kill()
		t.Fatal("the terminal did not exit after q")
	}

	data, err := os.ReadFile(rulesPath)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := automation.DecodeRules(string(data))
	if err != nil {
		t.Fatalf("the rebound rules do not decode: %v\n%s", err, data)
	}
	rule, ok := decoded.Rule("build")
	if !ok {
		t.Fatalf("rules after rebind = %#v", decoded)
	}
	wantSelector := automation.BoardNameSelector(board)
	if rule.ColumnID != wantSelector || rule.ColumnName != "Done" || !rule.Enabled {
		t.Fatalf("rebound rule = %#v, want canonical %q and the Done heading", rule, wantSelector)
	}
	if strings.Contains(string(data), "columnOccurrence") || strings.Contains(string(data), "/Board.md#") {
		t.Fatalf("rebound rules are not canonical:\n%s", data)
	}
	boardAfter, err := os.ReadFile(board)
	if err != nil {
		t.Fatal(err)
	}
	if string(boardAfter) != after {
		t.Fatalf("the rebind wrote to the board file:\n%s", boardAfter)
	}
	persisted, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if !persisted.Automation.Acknowledgment.Enabled {
		t.Fatal("the rebind disabled an enabled workspace")
	}
	if persisted.Automation.Acknowledgment.RulesRevision != automation.Revision(string(data)) {
		t.Fatal("the acknowledgment was not carried to the exact reviewed revision")
	}
	if len(persisted.Automation.Runs) != 0 {
		t.Fatalf("the rebind recorded runs: %#v", persisted.Automation.Runs)
	}
}
