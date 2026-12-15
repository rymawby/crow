package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/automation"
	"crow/tui/internal/workspace"
)

// uiScriptRule points at a plaintext script inside the fixture automation
// folder. The script is disposable and is only read or edited by these tests.
const uiScriptRule = `
version: 1
rules:
  - id: inbox-script
    name: Inbox script
    column: inbox
    event: added
    action:
      type: script
      script: inbox.sh
    completion: manual
`

func uiRulesModel(t *testing.T, dir string, scripts automation.ScriptExecutor) *Model {
	t.Helper()
	workspacePath := filepath.Join(dir, "workspace.json")
	note := filepath.Join(dir, "Card.md")
	if err := os.WriteFile(note, []byte("---\nproject: Crow\n---\n# Card\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	ws.AddFile("card-1", note, "")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	model, err := New(Options{WorkspacePath: workspacePath, NoColor: true, AutomationScripts: scripts})
	if err != nil {
		t.Fatal(err)
	}
	return enterLegacyTestWorkspace(t, model)
}

func writeUIScript(t *testing.T, folder, name, text string) string {
	t.Helper()
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, name)
	if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRuleReviewListsConfiguredRulesAndScriptsWithoutEnabling(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	script := writeUIScript(t, folder, "inbox.sh", "#!/bin/sh\n")
	writeUIRules(t, folder, uiScriptRule)
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	model := uiRulesModel(t, dir, &uiScripts{})

	if !model.runAutomationAction("automation-rules") {
		t.Fatal("the rules and scripts action was not routed")
	}
	if model.mode != ModeRules || model.rules == nil {
		t.Fatalf("mode = %v, rules = %#v", model.mode, model.rules)
	}
	if model.rules.catalog.RulesError != "" {
		t.Fatalf("catalog error = %q", model.rules.catalog.RulesError)
	}
	if len(model.rules.catalog.Rules) != 1 {
		t.Fatalf("rules = %#v", model.rules.catalog.Rules)
	}
	view := model.View().Content
	for _, want := range []string{"Inbox script", "inbox", "added", "inbox.sh", "manual", shortRevision(model.rules.catalog.RulesRevision)} {
		if !strings.Contains(view, want) {
			t.Errorf("rules view is missing %q:\n%s", want, view)
		}
	}
	if resolved := model.rules.catalog.Rules[0].ScriptPath; resolved != script {
		t.Errorf("resolved script = %q, want %q", resolved, script)
	}
	status, err := model.automationStatus()
	if err != nil {
		t.Fatal(err)
	}
	if status.Enabled {
		t.Fatal("opening the rules review enabled automation")
	}
}

func TestRuleReviewOpensScriptInSplitEditorWithoutRunningOrApproving(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	script := writeUIScript(t, folder, "inbox.sh", "#!/bin/sh\n")
	writeUIRules(t, folder, uiScriptRule)
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	scripts := &uiScripts{}
	model := uiRulesModel(t, dir, scripts)
	if err := model.acknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	if !model.runAutomationAction("automation-rules") {
		t.Fatal("the rules and scripts action was not routed")
	}
	model.editor = func(string) tea.Cmd {
		t.Error("Enter sent the script to the external editor instead of the split editor")
		return nil
	}
	cmd := press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd != nil {
		t.Error("opening the split editor returned an external process command")
	}
	if model.mode != ModeScriptSplit || model.script == nil {
		t.Fatalf("mode = %v, script = %#v, want the split editor", model.mode, model.script)
	}
	if model.automationEdit != nil {
		t.Fatal("the split editor reused the external automation draft")
	}
	if got := model.script.text(); got != "#!/bin/sh\n" {
		t.Errorf("split buffer = %q, want the configured script", got)
	}
	if got := readFile(t, script); got != "#!/bin/sh\n" {
		t.Fatalf("opening the split changed the script: %q", got)
	}
	if scripts.calls != 0 {
		t.Fatalf("script executor calls = %d, want none", scripts.calls)
	}
	ws, err := workspace.Load(model.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws.Automation.Runs) != 0 {
		t.Fatalf("runs = %#v, want no dispatch on open", ws.Automation.Runs)
	}
	status, err := model.automationStatus()
	if err != nil {
		t.Fatal(err)
	}
	if len(status.Pending) != 0 || !status.Enabled {
		t.Fatalf("opening the split changed the reviewed revision: %#v", status)
	}
}

func TestRuleReviewAcknowledgesExactRevisionAndReturnsToRules(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	writeUIScript(t, folder, "inbox.sh", "#!/bin/sh\n")
	writeUIRules(t, folder, uiScriptRule)
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	scripts := &uiScripts{}
	model := uiRulesModel(t, dir, scripts)
	if !model.runAutomationAction("automation-rules") {
		t.Fatal("the rules and scripts action was not routed")
	}
	press(model, tea.KeyPressMsg{Code: 'a', Text: "a"})
	if model.mode != ModeConfirm || model.confirm == nil {
		t.Fatalf("acknowledge mode = %v, confirm = %#v", model.mode, model.confirm)
	}
	press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.mode != ModeRules {
		t.Fatalf("mode after acknowledgment = %v, want the rules review", model.mode)
	}
	status, err := model.automationStatus()
	if err != nil {
		t.Fatal(err)
	}
	if !status.Enabled {
		t.Fatal("explicit acknowledgment did not enable the exact reviewed revision")
	}
	if scripts.calls != 0 {
		t.Fatal("acknowledging ran a script")
	}
	ws, err := workspace.Load(model.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws.Automation.Runs) != 0 {
		t.Fatalf("acknowledging dispatched runs: %#v", ws.Automation.Runs)
	}
}

func TestRuleReviewCanCreateAnInitialRulesDocument(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	scripts := &uiScripts{}
	model := uiRulesModel(t, dir, scripts)
	if !model.runAutomationAction("automation-rules") {
		t.Fatal("the rules and scripts action was not routed")
	}
	if len(model.rules.catalog.Rules) != 0 {
		t.Fatalf("rules = %#v, want none", model.rules.catalog.Rules)
	}
	rulesText := "version: 1\nrules:\n  - id: new-rule\n    name: New rule\n    column: inbox\n    event: added\n    action:\n      type: script\n      script: inbox.sh\n"
	model.editor = func(path string) tea.Cmd {
		return func() tea.Msg {
			if err := os.WriteFile(path, []byte(rulesText), 0o600); err != nil {
				t.Error(err)
			}
			return editorFinishedMsg{}
		}
	}
	cmd := press(model, tea.KeyPressMsg{Code: 'e', Text: "e"})
	if cmd == nil {
		t.Fatal("e did not open the initial rules document")
	}
	model.Update(cmd())

	rulesPath := filepath.Join(folder, "rules.yaml")
	if got := readFile(t, rulesPath); got != rulesText {
		t.Fatalf("rules = %q, want the created document", got)
	}
	if len(model.rules.catalog.Rules) != 1 || model.rules.catalog.Rules[0].Rule.ID != "new-rule" {
		t.Fatalf("catalog did not reload: %#v", model.rules.catalog.Rules)
	}
	if scripts.calls != 0 {
		t.Fatal("creating the rules document ran a script")
	}
	status, err := model.automationStatus()
	if err != nil {
		t.Fatal(err)
	}
	if status.Enabled {
		t.Fatal("creating rules approved them")
	}
}

func TestRuleReviewScriptEditConflictKeepsBufferAndExternalVersion(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	script := writeUIScript(t, folder, "inbox.sh", "#!/bin/sh\n")
	writeUIRules(t, folder, uiScriptRule)
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	model := uiRulesModel(t, dir, &uiScripts{})
	if !model.runAutomationAction("automation-rules") {
		t.Fatal("the rules and scripts action was not routed")
	}
	if cmd := press(model, tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil {
		t.Fatal("the split editor started an external process")
	}
	if model.mode != ModeScriptSplit || model.script == nil {
		t.Fatalf("mode = %v, script = %#v", model.mode, model.script)
	}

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
		t.Fatal("the local split buffer was not kept")
	}
	view := model.View().Content
	if !strings.Contains(strings.ToLower(view), "changed on disk") && !strings.Contains(strings.ToLower(view), "changed after") {
		t.Errorf("view does not explain the source revision conflict:\n%s", view)
	}

	// The retained buffer is still editable and can be discarded explicitly.
	press(model, tea.KeyPressMsg{Code: tea.KeyEscape})
	if model.mode != ModeConfirm || model.confirm == nil {
		t.Fatal("a dirty buffer did not ask before closing")
	}
	press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.mode != ModeRules || model.script != nil {
		t.Fatalf("discard mode = %v, script = %#v", model.mode, model.script)
	}
	if got := readFile(t, script); got != external {
		t.Fatalf("discarding changed the external version: %q", got)
	}
}

func TestRuleReviewRulesEditConflictKeepsDraftAndExternalVersion(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	writeUIScript(t, folder, "inbox.sh", "#!/bin/sh\n")
	writeUIRules(t, folder, uiScriptRule)
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	model := uiRulesModel(t, dir, &uiScripts{})
	if !model.runAutomationAction("automation-rules") {
		t.Fatal("the rules and scripts action was not routed")
	}
	rulesPath := filepath.Join(folder, "rules.yaml")
	external := strings.Replace(uiScriptRule, "name: Inbox script", "name: External edit", 1)
	drafted := strings.Replace(uiScriptRule, "name: Inbox script", "name: Local edit", 1)
	model.editor = func(path string) tea.Cmd {
		return func() tea.Msg {
			if err := os.WriteFile(path, []byte(drafted), 0o600); err != nil {
				t.Error(err)
			}
			if err := os.WriteFile(rulesPath, []byte(external), 0o600); err != nil {
				t.Error(err)
			}
			return editorFinishedMsg{}
		}
	}
	cmd := press(model, tea.KeyPressMsg{Code: 'e', Text: "e"})
	if cmd == nil {
		t.Fatal("e did not open the rules document")
	}
	draftPath := model.automationEdit.draftPath
	model.Update(cmd())

	if got := readFile(t, rulesPath); got != external {
		t.Fatalf("rules = %q, want the external version", got)
	}
	if got := readFile(t, draftPath); got != drafted {
		t.Fatalf("draft = %q, want the local edit kept", got)
	}
	if model.automationEdit == nil || model.automationEdit.draftPath != draftPath {
		t.Fatal("the conflicting rules draft was not kept")
	}
}

func TestRuleReviewEditsRulesYAMLAndRequiresNewApproval(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	writeUIScript(t, folder, "inbox.sh", "#!/bin/sh\n")
	writeUIRules(t, folder, uiScriptRule)
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	scripts := &uiScripts{}
	model := uiRulesModel(t, dir, scripts)
	if err := model.acknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	if !model.runAutomationAction("automation-rules") {
		t.Fatal("the rules and scripts action was not routed")
	}
	rulesPath := filepath.Join(folder, "rules.yaml")
	before := readFile(t, rulesPath)
	edited := strings.Replace(before, "name: Inbox script", "name: Inbox script edited", 1)
	model.editor = func(path string) tea.Cmd {
		if path == rulesPath {
			t.Errorf("rules were edited in place at %q; want an isolated draft", path)
		}
		return func() tea.Msg {
			if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
				t.Error(err)
			}
			return editorFinishedMsg{}
		}
	}
	cmd := press(model, tea.KeyPressMsg{Code: 'e', Text: "e"})
	if cmd == nil {
		t.Fatal("e did not open the rules document")
	}
	model.Update(cmd())

	if got := readFile(t, rulesPath); got != edited {
		t.Fatalf("rules = %q, want the saved edit", got)
	}
	if scripts.calls != 0 {
		t.Fatalf("script executor calls = %d, want none", scripts.calls)
	}
	status, err := model.automationStatus()
	if err != nil {
		t.Fatal(err)
	}
	var pause bool
	for _, change := range status.Pending {
		if change.Kind == automation.ChangeRules && change.Valid {
			pause = true
		}
	}
	if !pause {
		t.Fatalf("saved rules did not await acknowledgment: %#v", status.Pending)
	}
	ws, err := workspace.Load(model.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws.Automation.Runs) != 0 {
		t.Fatalf("runs = %#v, want no dispatch on edit", ws.Automation.Runs)
	}
	view := model.View().Content
	if !strings.Contains(view, "Inbox script edited") || !strings.Contains(strings.ToLower(view), "acknowledg") {
		t.Errorf("rules view did not refresh with the pending revision:\n%s", view)
	}
}

func TestRuleReviewRejectsInvalidRulesEditAndKeepsDisk(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	writeUIScript(t, folder, "inbox.sh", "#!/bin/sh\n")
	writeUIRules(t, folder, uiScriptRule)
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	model := uiRulesModel(t, dir, &uiScripts{})
	if !model.runAutomationAction("automation-rules") {
		t.Fatal("the rules and scripts action was not routed")
	}
	rulesPath := filepath.Join(folder, "rules.yaml")
	before := readFile(t, rulesPath)
	model.editor = func(path string) tea.Cmd {
		return func() tea.Msg {
			if err := os.WriteFile(path, []byte("version: 1\nrules: [not a mapping\n"), 0o600); err != nil {
				t.Error(err)
			}
			return editorFinishedMsg{}
		}
	}
	cmd := press(model, tea.KeyPressMsg{Code: 'e', Text: "e"})
	if cmd == nil {
		t.Fatal("e did not open the rules document")
	}
	draftPath := model.automationEdit.draftPath
	model.Update(cmd())

	if got := readFile(t, rulesPath); got != before {
		t.Fatalf("invalid edit rewrote rules.yaml:\n%s", got)
	}
	if got := readFile(t, draftPath); !strings.Contains(got, "not a mapping") {
		t.Fatalf("draft = %q, want the invalid edit kept", got)
	}
	if model.automationEdit == nil {
		t.Fatal("the invalid draft was not kept")
	}
	view := model.View().Content
	if !strings.Contains(strings.ToLower(view), "not valid") && !strings.Contains(strings.ToLower(view), "invalid") {
		t.Errorf("view does not explain the invalid rules:\n%s", view)
	}
}

func TestRuleReviewIsReachableFromLeaderActionMenuAndPalette(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	writeUIScript(t, folder, "inbox.sh", "#!/bin/sh\n")
	writeUIRules(t, folder, uiScriptRule)
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)

	model := uiRulesModel(t, dir, &uiScripts{})
	var menuRow bool
	for _, item := range model.contextActions() {
		if item.ID == "automation-rules" {
			menuRow = item.Enabled
		}
	}
	if !menuRow {
		t.Fatal("the contextual action menu has no enabled rules row")
	}

	press(model, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	typeText(model, "ur")
	if model.mode != ModeRules {
		t.Fatalf("Space u r mode = %v, want the rules review", model.mode)
	}
	press(model, tea.KeyPressMsg{Code: tea.KeyEscape})

	dir = t.TempDir()
	folder = filepath.Join(dir, "automation")
	writeUIScript(t, folder, "inbox.sh", "#!/bin/sh\n")
	writeUIRules(t, folder, uiScriptRule)
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	model = uiRulesModel(t, dir, &uiScripts{})
	var paletteRow bool
	for _, item := range model.buildPaletteItems() {
		if item.ID == "cmd:automation-rules" && item.Enabled {
			paletteRow = true
		}
	}
	if !paletteRow {
		t.Fatal("the palette has no rules and scripts command")
	}
	model.dispatchPalette("cmd:automation-rules")
	if model.mode != ModeRules {
		t.Fatalf("palette rules mode = %v, want the rules review", model.mode)
	}
}
