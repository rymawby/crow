package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/vt"
	"github.com/creack/pty"

	"crow/tui/internal/filters"
	"crow/tui/internal/workspace"
)

// TestCrowCriteriaPTYHelperProcess runs the real terminal UI inside a PTY for
// TestSavedFilterAndBoardViewCriteriaEditingInARealPTY.
func TestCrowCriteriaPTYHelperProcess(t *testing.T) {
	if os.Getenv("CROW_CRITERIA_PTY_HELPER") != "1" {
		return
	}
	os.Exit(run(nil, os.Stdout, os.Stderr))
}

// TestSavedFilterAndBoardViewCriteriaEditingInARealPTY drives the real binary
// through the seeded criteria editors for both scopes. It proves that an
// existing saved filter keeps its ID while every criterion is replaced, that an
// applied standalone board view updates its live filter and preserves its
// board reference, and that neither path writes to a Markdown source.
func TestSavedFilterAndBoardViewCriteriaEditingInARealPTY(t *testing.T) {
	if os.Getenv("CROW_CRITERIA_PTY_HELPER") == "1" {
		t.Skip("helper process")
	}
	dir := t.TempDir()
	alpha := filepath.Join(dir, "alpha.md")
	beta := filepath.Join(dir, "beta.md")
	if err := os.WriteFile(alpha, []byte("# Alpha\n\nworkspace alpha body\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(beta, []byte("# Beta\n\nworkspace beta body\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	boardPath := filepath.Join(dir, "Board.md")
	boardBefore := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha task\n- [ ] Beta task\n## Done\n- [ ] Gamma task\n"
	if err := os.WriteFile(boardPath, []byte(boardBefore), 0o600); err != nil {
		t.Fatal(err)
	}

	ws := workspace.New()
	ws.AddFile("alpha", alpha, "")
	ws.AddFile("beta", beta, "")
	filter, err := ws.Filters.Add(filters.Filter{Name: "Planning", Text: "alpha"})
	if err != nil {
		t.Fatal(err)
	}
	ws.LastView = filter.ID
	view := ws.AddStandaloneView(workspace.StandaloneView{
		BoardPath: boardPath,
		Name:      "Board beta",
		Text:      "beta",
	})
	ws.RecordRecentBoard(boardPath, "Board")
	workspacePath := filepath.Join(dir, "workspace.json")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CROW_WORKSPACE_PATH", workspacePath)

	command := exec.Command(os.Args[0], "-test.run=^TestCrowCriteriaPTYHelperProcess$")
	command.Env = append(os.Environ(),
		"CROW_CRITERIA_PTY_HELPER=1",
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

	// The saved filter is active at launch and hides Beta.
	expect("Planning")
	expect("Alpha")
	if strings.Contains(screen(), "Beta") {
		t.Fatalf("the saved filter did not hide Beta at launch: %q", screen())
	}

	// Edit the aggregate filter's text in place. Every other criterion is
	// empty, so the seeded steps advance with Return.
	send("\x10") // Ctrl+P
	expect("Command palette")
	send("edit saved view")
	expect("Edit saved view: Planning")
	send("\r")
	expect("Edit saved view · name")
	expect("> Planning")
	send("\r")
	expect("Edit saved view · text")
	expect("> alpha")
	send("\x15") // Ctrl+U clears the seeded text
	send("beta")
	send("\r")
	expect("Edit saved view · projects")
	send("\r")
	expect("Edit saved view · sources")
	send("\r")
	expect("Edit saved view · tags")
	send("\r")
	expect("Edit saved view · statuses")
	send("\r")
	expect("Edit saved view · availability")
	send("\r")
	expect("Updated saved view Planning.")
	expect("Beta")
	if strings.Contains(screen(), "Alpha") {
		t.Fatalf("the edited filter did not hide Alpha: %q", screen())
	}

	// Open the recent board and apply the standalone view.
	send("\x10")
	expect("Command palette")
	send("board")
	expect("Recent ·")
	send("\r")
	expect("Crow · Board · Board")
	expect("Alpha task")
	send("\x10")
	expect("Command palette")
	send("Board beta")
	expect("Board beta")
	send("\r")
	expect("Applied saved board view Board beta.")
	expect("Beta task")
	if strings.Contains(screen(), "Alpha task") {
		t.Fatalf("the applied board view did not hide Alpha: %q", screen())
	}

	// Edit the applied view's name and text in place.
	send("\x10")
	expect("Command palette")
	send("edit saved board view")
	expect("Edit saved board view: Board beta")
	send("\r")
	expect("Edit board view · name")
	expect("> Board beta")
	send("\r")
	expect("Edit board view · text")
	expect("> beta")
	send("\x15")
	send("a")
	send("\r")
	expect("Updated saved board view Board beta.")
	expect("Alpha task")
	expect("Beta task")

	send("q")
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		_ = command.Process.Kill()
		t.Fatal("the terminal did not exit after q")
	}

	persisted, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(persisted.Filters) != 1 {
		t.Fatalf("filters after edit = %#v", persisted.Filters)
	}
	stored := persisted.Filters[0]
	if stored.ID != filter.ID || stored.Name != "Planning" || stored.Text != "beta" {
		t.Fatalf("edited filter = %#v, want the same ID with beta text", stored)
	}
	if len(persisted.StandaloneViews) != 1 {
		t.Fatalf("standalone views after edit = %#v", persisted.StandaloneViews)
	}
	storedView := persisted.StandaloneViews[0]
	if storedView.ID != view.ID || storedView.Name != "Board beta" || storedView.Text != "a" || storedView.BoardPath != boardPath {
		t.Fatalf("edited standalone view = %#v", storedView)
	}
	boardAfter, err := os.ReadFile(boardPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(boardAfter) != boardBefore {
		t.Fatalf("criteria editing wrote to the board file: %q", boardAfter)
	}

	// Guard against a malformed workspace write while the test reads it.
	var raw map[string]json.RawMessage
	data, err := os.ReadFile(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("workspace JSON is malformed: %v", err)
	}
}
