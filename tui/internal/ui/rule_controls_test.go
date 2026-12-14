package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/automation"
)

const uiTwoRules = `
version: 1
rules:
  - id: first-rule
    name: First rule
    column: inbox
    event: added
    action:
      type: script
      script: inbox.sh
    completion: manual
  - id: second-rule
    name: Second rule
    column: workflow:work
    columnName: Work
    event: added
    action:
      type: script
      script: inbox.sh
    completion: manual
`

func TestRulesScreenTogglesEnablementWithoutApprovalOrExecution(t *testing.T) {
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

	press(model, tea.KeyPressMsg{Code: 't', Text: "t"})
	if model.mode != ModeConfirm || model.confirm == nil || model.confirm.action != "automation-rule-toggle" {
		t.Fatalf("toggle confirmation = %v %#v", model.mode, model.confirm)
	}
	press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.mode != ModeRules {
		t.Fatalf("mode after the toggle = %v, want the rules screen", model.mode)
	}
	decoded, err := automation.DecodeRules(readFile(t, filepath.Join(folder, "rules.yaml")))
	if err != nil {
		t.Fatal(err)
	}
	if rule, ok := decoded.Rule("inbox-script"); !ok || rule.Enabled {
		t.Fatalf("saved rule = %#v", rule)
	}
	if scripts.calls != 0 {
		t.Fatalf("script calls = %d, want none", scripts.calls)
	}
	status, err := model.automationStatus()
	if err != nil {
		t.Fatal(err)
	}
	if status.Enabled {
		var pendingRules bool
		for _, change := range status.Pending {
			if change.Kind == automation.ChangeRules && change.Valid {
				pendingRules = true
			}
		}
		if !pendingRules {
			t.Fatalf("the visual edit approved the new rules revision: message=%q\n%s", model.message, model.View().Content)
		}
	}
	view := model.View().Content
	if !strings.Contains(view, "disabled") || !strings.Contains(strings.ToLower(view), "acknowledg") {
		t.Errorf("the rules view did not show the pending enablement:\n%s", view)
	}
}

func TestRulesScreenReordersRulesInTheVersionedDocument(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	writeUIScript(t, folder, "inbox.sh", "#!/bin/sh\n")
	writeUIRules(t, folder, uiTwoRules)
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	model := uiRulesModel(t, dir, &uiScripts{})
	if !model.runAutomationAction("automation-rules") {
		t.Fatal("the rules and scripts action was not routed")
	}

	press(model, tea.KeyPressMsg{Code: 'J', Text: "J"})
	if model.mode != ModeConfirm || model.confirm == nil || model.confirm.action != "automation-rule-move" {
		t.Fatalf("move confirmation = %v %#v", model.mode, model.confirm)
	}
	press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.mode != ModeRules {
		t.Fatalf("mode after the move = %v", model.mode)
	}
	decoded, err := automation.DecodeRules(readFile(t, filepath.Join(folder, "rules.yaml")))
	if err != nil {
		t.Fatal(err)
	}
	var ordered []string
	for _, rule := range decoded.OrderedRules() {
		ordered = append(ordered, rule.ID)
	}
	if got := strings.Join(ordered, ","); got != "second-rule,first-rule" {
		t.Fatalf("ordered rules = %s", got)
	}
	status, err := model.automationStatus()
	if err != nil {
		t.Fatal(err)
	}
	if status.Enabled {
		t.Fatal("reordering approved the new rules revision")
	}
}

func TestRulesScreenAssignsTheSelectedRuleToAWorkspaceColumn(t *testing.T) {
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

	press(model, tea.KeyPressMsg{Code: 'c', Text: "c"})
	if model.rules == nil || !model.rules.choosing {
		t.Fatalf("column chooser did not open: %#v", model.rules)
	}
	view := model.View().Content
	if !strings.Contains(view, "Choose the column") || !strings.Contains(view, "Work") {
		t.Fatalf("column chooser is missing the workspace columns:\n%s", view)
	}
	// Inbox is first, then Triage, Backlog and Work.
	press(model, tea.KeyPressMsg{Code: '4', Text: "4"})
	press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.mode != ModeConfirm || model.confirm == nil || model.confirm.action != "automation-rule-assign" {
		t.Fatalf("assignment confirmation = %v %#v", model.mode, model.confirm)
	}
	press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.mode != ModeRules {
		t.Fatalf("mode after assignment = %v", model.mode)
	}
	decoded, err := automation.DecodeRules(readFile(t, filepath.Join(folder, "rules.yaml")))
	if err != nil {
		t.Fatal(err)
	}
	rule, ok := decoded.Rule("inbox-script")
	if !ok || rule.ColumnID != "workflow:work" || rule.ColumnName != "Work" || rule.Scope != automation.ScopeWorkspace {
		t.Fatalf("assigned rule = %#v", rule)
	}
	if scripts.calls != 0 {
		t.Fatalf("script calls = %d, want none", scripts.calls)
	}
}

func TestRulesScreenCreatesAMissingScriptInTheGuardedSplitEditor(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	writeUIRules(t, folder, uiScriptRule)
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	scripts := &uiScripts{}
	model := uiRulesModel(t, dir, scripts)
	if !model.runAutomationAction("automation-rules") {
		t.Fatal("the rules and scripts action was not routed")
	}
	if view := model.View().Content; !strings.Contains(view, "missing") {
		t.Fatalf("the rules view did not name the missing script:\n%s", view)
	}

	if cmd := press(model, tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil {
		t.Fatal("opening the missing script started an external process")
	}
	if model.mode != ModeScriptSplit || model.script == nil || !model.script.creating {
		t.Fatalf("mode = %v, script = %#v, message = %q, want the guarded split editor", model.mode, model.script, model.message)
	}
	text := "#!/bin/sh\necho created\n"
	typeText(model, text)
	press(model, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})

	target := filepath.Join(folder, "inbox.sh")
	if got := readFile(t, target); got != text {
		t.Fatalf("created script = %q", got)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("created script mode = %v, want 0700", info.Mode().Perm())
	}
	if model.script == nil || model.script.creating {
		t.Fatal("the split editor still treats the script as missing")
	}
	if scripts.calls != 0 {
		t.Fatalf("script calls = %d, want none", scripts.calls)
	}
	status, err := model.automationStatus()
	if err != nil {
		t.Fatal(err)
	}
	if status.Enabled {
		t.Fatal("creating the script approved the new revision")
	}
	var pending bool
	for _, change := range status.Pending {
		if change.Kind == automation.ChangeScript && change.Valid {
			pending = true
		}
	}
	if !pending {
		t.Fatalf("the created script did not await acknowledgment: %#v", status.Pending)
	}
}

func TestRulesScreenRefusesAVisualEditWhenTheRulesChangedAfterReview(t *testing.T) {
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
	if err := os.WriteFile(rulesPath, []byte(external), 0o600); err != nil {
		t.Fatal(err)
	}

	press(model, tea.KeyPressMsg{Code: 't', Text: "t"})
	press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.mode != ModeRules {
		t.Fatalf("mode = %v, want the rules screen", model.mode)
	}
	if got := readFile(t, rulesPath); got != external {
		t.Fatalf("rules = %q, want the external version", got)
	}
	if view := model.View().Content; !strings.Contains(strings.ToLower(view), "changed") {
		t.Errorf("the view does not explain the stale review:\n%s", view)
	}
}
