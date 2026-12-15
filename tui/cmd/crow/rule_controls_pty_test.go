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

	"crow/tui/internal/automation"
	"crow/tui/internal/workspace"
)

// TestRuleControlsInARealPTY drives enablement, column assignment, reordering
// and missing-script creation in the real terminal binary. Every fixture path
// is disposable and no rule dispatches.
func TestRuleControlsInARealPTY(t *testing.T) {
	if os.Getenv("CROW_RULES_PTY_HELPER") == "1" {
		t.Skip("helper process")
	}
	dir := t.TempDir()
	note := filepath.Join(dir, "Alpha note.md")
	if err := os.WriteFile(note, []byte("# Alpha note\n\nbody\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, "automation")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "dispatch.marker")
	markerScript := filepath.Join(folder, "marker.sh")
	if err := os.WriteFile(markerScript, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	rulesText := "version: 1\nrules:\n" +
		"  - id: inbox-script\n    name: Inbox script\n    column: inbox\n    event: added\n    enabled: false\n" +
		"    action:\n      type: script\n      script: missing.sh\n    completion: manual\n" +
		"  - id: work-script\n    name: Work script\n    column: workflow:work\n    columnName: Work\n    event: added\n" +
		"    action:\n      type: script\n      script: marker.sh\n    completion: manual\n"
	rulesPath := filepath.Join(folder, "rules.yaml")
	if err := os.WriteFile(rulesPath, []byte(rulesText), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	ws.AddFile("note-1", note, "")
	workspacePath := filepath.Join(dir, "workspace.json")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}

	command := exec.Command(os.Args[0], "-test.run=^TestCrowRulesPTYHelperProcess$")
	command.Env = append(os.Environ(),
		"CROW_RULES_PTY_HELPER=1",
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
	loadRules := func() automation.RuleSet {
		t.Helper()
		data, err := os.ReadFile(rulesPath)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := automation.DecodeRules(string(data))
		if err != nil {
			t.Fatalf("rules do not decode: %v\n%s", err, data)
		}
		return decoded
	}

	expect("Crow · Inbox · Active")
	send(" ")
	expect("Automations")
	send("ur")
	expect("Automation rules")
	expect("Inbox script")
	expect("disabled")

	// Enter opens the missing script in the guarded split editor. Only an
	// explicit ctrl+s creates it; opening and typing run nothing.
	send("\r")
	expect("new file")
	expect("missing.sh")
	send("# created in the split editor\r")
	send("\x13")
	expect("Saved missing.sh")
	created := filepath.Join(folder, "missing.sh")
	if data, err := os.ReadFile(created); err != nil || !strings.Contains(string(data), "created in the split editor") {
		t.Fatalf("created script = %q, err = %v", data, err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("creating a script dispatched an automation")
	}
	send("\x1b")
	expect("Automation rules")

	// Enablement, assignment and ordering each write one reviewed change and
	// keep the rules revision unacknowledged.
	send("t")
	expect("Enable rule")
	send("\r")
	expect("acknowledge the new revision")
	send("c")
	expect("Choose the column")
	expect("Work · workspace column")
	send("4")
	send("\r")
	expect("Assign rule")
	send("\r")
	expect("Assigned rule")
	send("J")
	expect("Move rule")
	send("\r")
	expect("Moved rule")

	decoded := loadRules()
	rule, ok := decoded.Rule("inbox-script")
	if !ok || !rule.Enabled || rule.ColumnID != "workflow:work" || rule.ColumnName != "Work" || rule.Scope != automation.ScopeWorkspace {
		t.Fatalf("edited rule = %#v", rule)
	}
	var ordered []string
	for _, item := range decoded.OrderedRules() {
		ordered = append(ordered, item.ID)
	}
	if got := strings.Join(ordered, ","); got != "work-script,inbox-script" {
		t.Fatalf("ordered rules = %s", got)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("a rule edit dispatched an automation")
	}

	send("\x1b")
	time.Sleep(100 * time.Millisecond)
	send("\x03")
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		_ = command.Process.Kill()
		t.Fatalf("the terminal did not exit after q: %q", screen())
	}

	persisted, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(persisted.Automation.Runs) != 0 {
		t.Fatalf("the rule controls recorded runs: %#v", persisted.Automation.Runs)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("quitting the terminal dispatched an automation")
	}
}
