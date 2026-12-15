package ui

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"crow/tui/internal/automation"
	"crow/tui/internal/workspace"
)

const uiRules = `
version: 1
rules:
  - id: inbox-script
    name: Inbox script
    column: inbox
    event: added
    action:
      type: script
      script: /scripts/inbox.sh
    completion: manual
`

func uiAutomationModel(t *testing.T, dir string) *Model {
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
	model, err := New(Options{WorkspacePath: workspacePath, NoColor: true})
	if err != nil {
		t.Fatal(err)
	}
	return enterLegacyTestWorkspace(t, model)
}

func writeUIRules(t *testing.T, folder, text string) {
	t.Helper()
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "rules.yaml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestUIAutomationBaselineRequiresExplicitAcknowledgment(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	writeUIRules(t, folder, uiRules)
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	model := uiAutomationModel(t, dir)

	status, err := model.automationStatus()
	if err != nil {
		t.Fatal(err)
	}
	if status.Enabled {
		t.Fatal("the terminal UI auto-enabled automation")
	}
	lines := strings.Join(model.automationStatusLines(), "\n")
	if !strings.Contains(lines, "needs acknowledgment") && !strings.Contains(lines, "Needs acknowledgment") {
		t.Fatalf("status lines = %q", lines)
	}
	if err := model.acknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	status, err = model.automationStatus()
	if err != nil || !status.Enabled {
		t.Fatalf("acknowledged status = %+v err = %v", status, err)
	}
}

func TestUIAutomationMenuAndRerunRowsUseCurrentRuleState(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	writeUIRules(t, folder, uiRules)
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	model := uiAutomationModel(t, dir)
	if err := model.acknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	items := model.automationContextActions()
	var ack, rerun bool
	for _, item := range items {
		if item.ID == "automation-acknowledge" {
			ack = true
		}
		if strings.HasPrefix(item.ID, "automation-rerun:") {
			rerun = true
		}
	}
	if !ack {
		t.Fatal("acknowledgment row is missing")
	}
	if rerun {
		t.Fatal("an inbox rule was offered for the selected workspace card")
	}
	if !model.runAutomationAction("automation-status") {
		t.Fatal("automation status action was not routed")
	}
	if !model.runAutomationAction("automation-acknowledge") {
		t.Fatal("automation acknowledge action was not routed")
	}
	if model.runAutomationAction("not-automation") {
		t.Fatal("an unrelated action was consumed")
	}
}

func TestUIAutomationMovementGuardUsesPersistedRuns(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	writeUIRules(t, folder, strings.Replace(uiRules, "column: inbox", "column: workflow:triage", 1))
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	model := uiAutomationModel(t, dir)
	target, ok := model.t3SelectionTarget()
	if !ok {
		t.Fatal("no selected target")
	}
	if model.automationBlocksMovement(target.CardKey) {
		t.Fatal("an unstarted card was blocked")
	}
	h, err := model.automationHostWith(&uiScripts{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	event := automation.Event{Kind: automation.EventAdded, CardKey: target.CardKey, ColumnID: target.ColumnID, ColumnName: "Triage", Title: "Card"}
	if _, err := h.DispatchCommitted(event, "rev-ui-1"); err != nil {
		t.Fatal(err)
	}
	if !model.automationBlocksMovement(target.CardKey) {
		t.Fatal("an active automation run did not block movement")
	}
	status, err := model.automationStatus()
	if err != nil {
		t.Fatal(err)
	}
	if len(status.ActiveRuns) != 1 {
		t.Fatalf("active runs = %+v", status.ActiveRuns)
	}
	if !model.runAutomationAction("automation-complete:" + status.ActiveRuns[0].ID) {
		t.Fatal("automation completion action was not routed")
	}
	if model.automationBlocksMovement(target.CardKey) {
		t.Fatal("user completion left the movement guard")
	}
}

type uiScripts struct {
	mu    sync.Mutex
	calls int
}

func (s *uiScripts) Run(automation.ScriptRequest) automation.ScriptResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	return automation.ScriptResult{Status: 0}
}
