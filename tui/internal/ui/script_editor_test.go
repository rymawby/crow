package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/agents"
	"crow/tui/internal/automation"
	"crow/tui/internal/workspace"
)

// scriptSplitModel builds a disposable workspace with one card, an isolated
// automation folder and no live provider. The injected starter is only used
// when a test explicitly asks for the shell.
func scriptSplitModel(t *testing.T, dir string, scripts automation.ScriptExecutor, starter agents.Starter) *Model {
	t.Helper()
	workspacePath := filepath.Join(dir, "workspace.json")
	note := filepath.Join(dir, "Card.md")
	if err := os.WriteFile(note, []byte("# Card\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	ws.AddFile("card-1", note, "")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	model, err := New(Options{
		WorkspacePath:     workspacePath,
		NoColor:           true,
		AutomationScripts: scripts,
		AgentStarter:      starter,
	})
	if err != nil {
		t.Fatal(err)
	}
	model.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	return enterLegacyTestWorkspace(t, model)
}

func openScriptSplit(t *testing.T, model *Model) {
	t.Helper()
	if !model.runAutomationAction("automation-rules") {
		t.Fatal("the rules and scripts action was not routed")
	}
	if model.mode != ModeRules {
		t.Fatalf("mode = %v, want the rules review", model.mode)
	}
	press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
}

func hasPendingKind(changes []automation.PendingChange, kind automation.ChangeKind) bool {
	for _, change := range changes {
		if change.Kind == kind && change.Valid {
			return true
		}
	}
	return false
}

func TestScriptSplitOpensWithoutStartingTerminalRunningTheScriptOrAcknowledging(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	marker := filepath.Join(dir, "script-ran.marker")
	script := writeUIScript(t, folder, "inbox.sh", "#!/bin/sh\ntouch "+marker+"\n")
	writeUIRules(t, folder, uiScriptRule)
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	scripts := &uiScripts{}
	starter := &fakeAgentStarter{}
	model := scriptSplitModel(t, dir, scripts, starter)
	if err := model.acknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	before, err := model.automationStatus()
	if err != nil {
		t.Fatal(err)
	}

	openScriptSplit(t, model)

	if model.mode != ModeScriptSplit || model.script == nil {
		t.Fatalf("mode = %v, script = %#v", model.mode, model.script)
	}
	if model.script.path != script || model.script.text() != "#!/bin/sh\ntouch "+marker+"\n" {
		t.Fatalf("script state = %#v", model.script)
	}
	if starter.StartCount() != 0 {
		t.Fatalf("opening the split started %d shell(s)", starter.StartCount())
	}
	if got := readFile(t, script); got != "#!/bin/sh\ntouch "+marker+"\n" {
		t.Fatalf("opening the split changed the script: %q", got)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("opening the split executed the script")
	}
	if scripts.calls != 0 {
		t.Fatalf("script executor calls = %d, want none", scripts.calls)
	}
	view := model.View().Content
	for _, want := range []string{"inbox.sh", "not started", "ctrl+t", "ctrl+s"} {
		if !strings.Contains(view, want) {
			t.Errorf("split view is missing %q:\n%s", want, view)
		}
	}
	after, err := model.automationStatus()
	if err != nil {
		t.Fatal(err)
	}
	if after.AcknowledgedRevision != before.AcknowledgedRevision || !after.Enabled {
		t.Fatal("opening the split changed acknowledgment or enablement")
	}
	ws, err := workspace.Load(model.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws.Automation.Runs) != 0 {
		t.Fatalf("opening the split recorded runs: %#v", ws.Automation.Runs)
	}
}

func TestScriptSplitEditsAndSavesWithoutRunningOrAcknowledging(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	marker := filepath.Join(dir, "script-ran.marker")
	script := writeUIScript(t, folder, "inbox.sh", "#!/bin/sh\ntouch "+marker+"\n")
	writeUIRules(t, folder, uiScriptRule)
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	scripts := &uiScripts{}
	starter := &fakeAgentStarter{}
	model := scriptSplitModel(t, dir, scripts, starter)
	if err := model.acknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	before, err := model.automationStatus()
	if err != nil {
		t.Fatal(err)
	}
	openScriptSplit(t, model)

	press(model, tea.KeyPressMsg{Code: tea.KeyHome})
	typeText(model, "echo edited\n")
	press(model, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})

	want := "echo edited\n#!/bin/sh\ntouch " + marker + "\n"
	if got := readFile(t, script); got != want {
		t.Fatalf("script = %q, want %q", got, want)
	}
	if scripts.calls != 0 {
		t.Fatalf("script executor calls = %d, want none", scripts.calls)
	}
	if starter.StartCount() != 0 {
		t.Fatal("saving started a shell")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("saving the script executed it")
	}
	if model.script == nil || model.script.dirty() {
		t.Fatal("the saved buffer is still dirty")
	}
	status, err := model.automationStatus()
	if err != nil {
		t.Fatal(err)
	}
	if !hasPendingKind(status.Pending, automation.ChangeScript) {
		t.Fatalf("saved script did not await acknowledgment: %#v", status.Pending)
	}
	if status.AcknowledgedRevision != before.AcknowledgedRevision {
		t.Fatal("saving acknowledged the new revision")
	}
	view := model.View().Content
	if !strings.Contains(view, "Saved inbox.sh") || !strings.Contains(strings.ToLower(view), "acknowledg") {
		t.Errorf("split view does not report the save and pending acknowledgment:\n%s", view)
	}
	ws, err := workspace.Load(model.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws.Automation.Runs) != 0 {
		t.Fatalf("saving recorded runs: %#v", ws.Automation.Runs)
	}
}

func TestScriptSplitSaveConflictKeepsLocalBufferAndExternalFile(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	script := writeUIScript(t, folder, "inbox.sh", "#!/bin/sh\n")
	writeUIRules(t, folder, uiScriptRule)
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	model := scriptSplitModel(t, dir, &uiScripts{}, &fakeAgentStarter{})
	openScriptSplit(t, model)

	press(model, tea.KeyPressMsg{Code: tea.KeyHome})
	typeText(model, "echo local\n")
	external := "#!/bin/sh\necho external\n"
	if err := os.WriteFile(script, []byte(external), 0o700); err != nil {
		t.Fatal(err)
	}
	press(model, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})

	if got := readFile(t, script); got != external {
		t.Fatalf("script = %q, want the external version", got)
	}
	if model.script == nil || !strings.Contains(model.script.text(), "echo local") {
		t.Fatal("the local buffer was not kept after the conflict")
	}
	view := strings.ToLower(model.View().Content)
	if !strings.Contains(view, "changed") {
		t.Errorf("split view does not explain the source conflict:\n%s", view)
	}
}

func TestScriptSplitTerminalStartsOnlyOnExplicitActionAndTypedCommandsStayUserInput(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	script := writeUIScript(t, folder, "inbox.sh", "#!/bin/sh\ntouch "+filepath.Join(dir, "script-ran.marker")+"\n")
	writeUIRules(t, folder, uiScriptRule)
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	t.Setenv("SHELL", "/bin/sh")
	scripts := &uiScripts{}
	starter := &fakeAgentStarter{}
	model := scriptSplitModel(t, dir, scripts, starter)
	openScriptSplit(t, model)

	if starter.StartCount() != 0 {
		t.Fatalf("opening the split started %d shell(s)", starter.StartCount())
	}
	press(model, tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	if starter.StartCount() != 1 {
		t.Fatalf("ctrl+t started %d shell(s), want one", starter.StartCount())
	}
	launch := starter.StartAt(0)
	if launch.Executable != "/bin/sh" {
		t.Errorf("shell = %q, want /bin/sh", launch.Executable)
	}
	if launch.Dir != folder {
		t.Errorf("shell working directory = %q, want %q", launch.Dir, folder)
	}
	if len(launch.Args) != 0 {
		t.Errorf("shell args = %#v, want no command supplied by Crow", launch.Args)
	}
	if model.script.focus != scriptTerminalFocus {
		t.Fatal("starting the shell did not focus the terminal")
	}

	process := starter.ProcessAt(0)
	typeText(model, "echo hi")
	press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := process.Written(); got != "echo hi\r" {
		t.Fatalf("shell input = %q, want the user's typed command", got)
	}
	// ctrl+c belongs to the interactive shell and must not quit Crow.
	press(model, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if model.quit {
		t.Fatal("ctrl+c in the shell quit Crow instead of reaching the shell")
	}
	if got := process.Written(); got != "echo hi\r\x03" {
		t.Fatalf("shell input after ctrl+c = %q", got)
	}
	if got := readFile(t, script); got != "#!/bin/sh\ntouch "+filepath.Join(dir, "script-ran.marker")+"\n" {
		t.Fatalf("typing in the shell changed the script: %q", got)
	}
	if scripts.calls != 0 {
		t.Fatalf("script executor calls = %d, want none", scripts.calls)
	}
	ws, err := workspace.Load(model.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws.Automation.Runs) != 0 {
		t.Fatalf("typing in the shell dispatched runs: %#v", ws.Automation.Runs)
	}

	press(model, tea.KeyPressMsg{Code: '\\', Mod: tea.ModCtrl})
	if model.mode != ModeRules || model.script != nil {
		t.Fatalf("ctrl+\\ mode = %v, script = %#v, want the rules review", model.mode, model.script)
	}
	if !process.closed {
		t.Fatal("closing the split left the shell running")
	}
}

func TestScriptSplitRefusesOutsideScriptAndKeepsTerminalClosed(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	outside := writeUIScript(t, filepath.Join(dir, "elsewhere"), "inbox.sh", "#!/bin/sh\n")
	rules := strings.Replace(uiScriptRule, "script: inbox.sh", "script: "+outside, 1)
	writeUIRules(t, folder, rules)
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	starter := &fakeAgentStarter{}
	model := scriptSplitModel(t, dir, &uiScripts{}, starter)
	openScriptSplit(t, model)

	if model.mode != ModeRules || model.script != nil {
		t.Fatalf("outside script mode = %v, script = %#v", model.mode, model.script)
	}
	if starter.StartCount() != 0 {
		t.Fatal("refusing the outside script still started a shell")
	}
	if !strings.Contains(strings.ToLower(model.View().Content), "outside") {
		t.Errorf("rules view does not explain the outside script:\n%s", model.View().Content)
	}
}

func TestScriptSplitSavePreservesExistingLineEndings(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	script := writeUIScript(t, folder, "inbox.sh", "#!/bin/sh\r\necho one\r\n")
	writeUIRules(t, folder, uiScriptRule)
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	model := scriptSplitModel(t, dir, &uiScripts{}, &fakeAgentStarter{})
	openScriptSplit(t, model)

	typeText(model, "# added\n")
	press(model, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})

	want := "# added\r\n#!/bin/sh\r\necho one\r\n"
	if got := readFile(t, script); got != want {
		t.Fatalf("script = %q, want CRLF line endings %q", got, want)
	}
	if model.script == nil || model.script.dirty() {
		t.Fatal("the saved CRLF buffer is still dirty")
	}
}

func TestScriptSplitUnsavedCloseRequiresConfirmationAndKeepsFile(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	script := writeUIScript(t, folder, "inbox.sh", "#!/bin/sh\n")
	writeUIRules(t, folder, uiScriptRule)
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	model := scriptSplitModel(t, dir, &uiScripts{}, &fakeAgentStarter{})
	openScriptSplit(t, model)

	press(model, tea.KeyPressMsg{Code: tea.KeyEnd})
	typeText(model, " # local")
	press(model, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if model.quit {
		t.Fatal("ctrl+c discarded the unsaved script and quit")
	}
	if model.mode != ModeConfirm || model.confirm == nil {
		t.Fatalf("escape mode = %v, confirm = %#v, want a discard confirmation", model.mode, model.confirm)
	}
	press(model, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if model.quit || model.mode != ModeConfirm {
		t.Fatal("repeating ctrl+c bypassed the discard confirmation")
	}
	// Escape from the confirmation returns to the split with the buffer intact.
	press(model, tea.KeyPressMsg{Code: tea.KeyEscape})
	if model.mode != ModeScriptSplit || model.script == nil || !strings.Contains(model.script.text(), "# local") {
		t.Fatal("cancelling the confirmation lost the local buffer")
	}
	press(model, tea.KeyPressMsg{Code: tea.KeyEscape})
	press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.mode != ModeRules || model.script != nil {
		t.Fatalf("discard mode = %v, script = %#v", model.mode, model.script)
	}
	if got := readFile(t, script); got != "#!/bin/sh\n" {
		t.Fatalf("discarding wrote the buffer: %q", got)
	}
}

func TestScriptSplitFitsNarrowViewWithoutStartingShell(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	writeUIScript(t, folder, "inbox.sh", "#!/bin/sh\n")
	writeUIRules(t, folder, uiScriptRule)
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	starter := &fakeAgentStarter{}
	model := scriptSplitModel(t, dir, &uiScripts{}, starter)
	model.Update(tea.WindowSizeMsg{Width: 32, Height: 14})
	openScriptSplit(t, model)

	if model.mode != ModeScriptSplit {
		t.Fatalf("mode = %v, want the split script editor", model.mode)
	}
	if starter.StartCount() != 0 {
		t.Fatal("opening the narrow split started a shell")
	}
	view := model.View().Content
	if !strings.Contains(view, "inbox.sh") {
		t.Errorf("narrow split is missing the script name:\n%s", view)
	}
	if lines := strings.Split(strings.TrimRight(view, "\n"), "\n"); len(lines) > 14 {
		t.Fatalf("narrow split has %d lines: %q", len(lines), view)
	}
}
