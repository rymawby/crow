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

// TestCrowRulesPTYHelperProcess runs the real terminal UI inside a PTY for
// TestRuleAndScriptEditingInARealPTY.
func TestCrowRulesPTYHelperProcess(t *testing.T) {
	if os.Getenv("CROW_RULES_PTY_HELPER") != "1" {
		return
	}
	os.Exit(run(nil, os.Stdout, os.Stderr))
}

// TestRuleAndScriptEditingInARealPTY drives the keyboard-only rules screen,
// edits a script and the rules document through the external-editor
// convention, acknowledges the saved revisions and verifies that no fixture
// script executed.
func TestRuleAndScriptEditingInARealPTY(t *testing.T) {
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
	marker := filepath.Join(dir, "script-ran.marker")
	scriptPath := filepath.Join(folder, "inbox.sh")
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	rulesText := "version: 1\nrules:\n  - id: inbox-script\n    name: Inbox script\n    column: inbox\n    event: added\n    action:\n      type: script\n      script: inbox.sh\n    completion: manual\n"
	rulesPath := filepath.Join(folder, "rules.yaml")
	if err := os.WriteFile(rulesPath, []byte(rulesText), 0o600); err != nil {
		t.Fatal(err)
	}
	editedRules := strings.Replace(rulesText, "name: Inbox script", "name: Inbox script edited", 1)
	rulesTemplate := filepath.Join(dir, "rules-template.yaml")
	if err := os.WriteFile(rulesTemplate, []byte(editedRules), 0o600); err != nil {
		t.Fatal(err)
	}
	editor := filepath.Join(dir, "editor.sh")
	editorText := "#!/bin/sh\n" +
		"case \"$(basename \"$1\")\" in\n" +
		"  automation-rules-*) cat \"$CROW_FIXTURE_RULES\" > \"$1\" ;;\n" +
		"esac\n"
	if err := os.WriteFile(editor, []byte(editorText), 0o700); err != nil {
		t.Fatal(err)
	}

	ws := workspace.New()
	ws.AddFile("note-1", note, "")
	ws.Automation.Acknowledgment = automation.Acknowledge(rulesText, automation.ScriptRevisionsFromFolder(folder))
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
		"CROW_FIXTURE_RULES="+rulesTemplate,
		"EDITOR="+editor,
		"SHELL=/bin/sh",
		"TERM=xterm-256color",
		"NO_COLOR=1",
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

	expect("Crow · Inbox · Active")
	send(" ")
	expect("Automations")
	send("ur")
	expect("Automation rules")
	expect("Inbox script")
	expect("completion manual")

	// Enter opens the script in the split plaintext editor. Opening it starts
	// no shell, runs no script and acknowledges nothing.
	send("\r")
	expect("Shell not started")
	expect("inbox.sh")
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("opening the split editor executed the script")
	}
	if got, err := os.ReadFile(scriptPath); err != nil || string(got) != "#!/bin/sh\ntouch "+marker+"\n" {
		t.Fatalf("opening the split editor changed the script: %q, err = %v", got, err)
	}

	// Edit in the split buffer and save explicitly. The saved source waits for
	// acknowledgment and never executes.
	send("# pty split edit\r")
	send("\x13")
	expect("Saved inbox.sh")
	if got, err := os.ReadFile(scriptPath); err != nil || !strings.HasPrefix(string(got), "# pty split edit\n") {
		t.Fatalf("script after split edit = %q, err = %v", got, err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("saving in the split editor executed the script")
	}

	// The interactive terminal starts only from ctrl+t. A typed command is the
	// user's own shell input; Crow neither runs the configured script nor
	// dispatches an event.
	send("\x14")
	expect("Shell ready")
	send("printf 'pty-shell-ok\\n'\r")
	expect("pty-shell-ok")
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("typing in the shell executed the configured script")
	}
	send("\x1c")
	expect("Automation rules")

	send("a")
	expect("Acknowledge automation changes")
	send("\r")
	expect("acknowledged")
	expect("Automation rules")

	send("e")
	expect("Saved rules.yaml")
	data, err := os.ReadFile(rulesPath)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := automation.DecodeRules(string(data))
	if err != nil {
		t.Fatalf("edited rules do not decode: %v\n%s", err, data)
	}
	rule, ok := decoded.Rule("inbox-script")
	if !ok || rule.Name != "Inbox script edited" {
		t.Fatalf("edited rules = %#v", decoded)
	}
	if got, err := os.ReadFile(scriptPath); err != nil || !strings.HasPrefix(string(got), "# pty split edit\n") {
		t.Fatalf("rules edit changed the script: %q, err = %v", got, err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("editing the rules executed the script")
	}

	// The same screen is also exercised independently at the narrow size by
	// TestRuleReviewFitsNarrowPTY.

	send("\x1b")
	time.Sleep(100 * time.Millisecond)
	send("\x03")
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		_ = command.Process.Kill()
		t.Fatalf("the terminal did not exit after ctrl+c: %q", screen())
	}

	persisted, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(persisted.Automation.Runs) != 0 {
		t.Fatalf("editing recorded runs: %#v", persisted.Automation.Runs)
	}
	if got := automation.Revision(string(data)); persisted.Automation.Acknowledgment.RulesRevision == got {
		t.Fatal("the rules edit was silently approved")
	}
}

// TestRuleReviewFitsNarrowPTY opens the rules screen in the real binary at the
// supported narrow terminal size. It creates and runs no script.
func TestRuleReviewFitsNarrowPTY(t *testing.T) {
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
	rulesText := "version: 1\nrules:\n  - id: inbox-script\n    name: Inbox script\n    column: inbox\n    event: added\n    action:\n      type: script\n      script: inbox.sh\n    completion: manual\n"
	if err := os.WriteFile(filepath.Join(folder, "rules.yaml"), []byte(rulesText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "inbox.sh"), []byte("#!/bin/sh\n"), 0o700); err != nil {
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
	if err := pty.Setsize(terminal, &pty.Winsize{Rows: 14, Cols: 32}); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	emulator := vt.NewSafeEmulator(32, 14)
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

	expect("Crow · Inbox · Active")
	send(" ")
	expect("Automations")
	send("ur")
	expect("Automation rules")
	expect("Inbox script")
	send("c")
	expect("Choose the column")
	if lines := strings.Split(strings.TrimRight(screen(), "\n"), "\n"); len(lines) > 14 {
		t.Fatalf("narrow column chooser has %d lines: %q", len(lines), screen())
	}
	send("\x1b")
	expect("Automation rules")
	send("\r")
	expect("Terminal: not started")
	expect("inbox.sh")
	if lines := strings.Split(strings.TrimRight(screen(), "\n"), "\n"); len(lines) > 14 {
		t.Fatalf("narrow split screen has %d lines: %q", len(lines), screen())
	}
	send("\x1b")
	time.Sleep(100 * time.Millisecond)
	send("\x1b")
	time.Sleep(100 * time.Millisecond)
	send("\x03")
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		_ = command.Process.Kill()
		t.Fatalf("the narrow terminal did not exit after ctrl+c: %q", screen())
	}
}
