package ui

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/automation"
	"crow/tui/internal/handoff"
)

func TestLeaderRoutesT3ModesAndShowsMissingConfiguration(t *testing.T) {
	t.Setenv("CROW_T3_PROJECTS_PATH", t.TempDir()+"/no-projects.json")
	note := writeNote(t, t.TempDir(), "note.md", "# Fixture\n")
	m := newLegacyTestModel(t, Options{Paths: []string{note}, NoColor: true})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	typeText(m, "at")
	if got := m.View().Content; !strings.Contains(got, "Start and track") || !strings.Contains(got, "Prepare draft") {
		t.Fatalf("leader does not show both distinct T3 choices:\n%s", got)
	}
	typeText(m, "s")
	if !strings.Contains(m.message, "unavailable") {
		t.Fatalf("expected actionable unavailable guidance, got %q", m.message)
	}
}

func TestTerminalMovementGuardUsesCurrentBoardRevision(t *testing.T) {
	board := writeNote(t, t.TempDir(), "Board.md", "---\nkanban-plugin: board\n---\n## First\n- [ ] Fixture\n## Second\n")
	m := newLegacyTestModel(t, Options{Paths: []string{board}})
	target, ok := m.t3SelectionTarget()
	if !ok {
		t.Fatal("fixture did not select a card")
	}
	run := automation.NewManualRun(automation.ThreadRef{ThreadID: "fixture-thread"}, automation.ManualRunInput{
		CardKey: target.CardKey, CardTitle: target.CardTitle, CardRevision: target.CardRevision,
	})
	m.ws.Automation.AppendRuns(run)
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	m.moveBoard(1, 0)
	if !strings.Contains(m.message, "movement is blocked") {
		t.Fatalf("expected an attached run to block movement, got %q", m.message)
	}
	m.ws.Automation.Runs[0].CardRevision = "previous revision"
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	m.moveBoard(1, 0)
	if item := m.selectedBoardItem(); item == nil || m.board.selection.Col != 1 || item.Text != "Fixture" {
		t.Fatalf("an old run blocked the current task (key %s)", handoff.BoardKey(m.board.path, 0))
	}
}

func TestAutomationAcknowledgmentRejectsChangesAfterConfirmationOpens(t *testing.T) {
	dir := t.TempDir()
	folder := dir + "/automation"
	writeUIRules(t, folder, uiRules)
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	m := uiAutomationModel(t, dir)
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	typeText(m, "ua")
	if m.mode != ModeConfirm {
		t.Fatal("automation enablement did not ask for explicit confirmation")
	}
	writeUIRules(t, folder, uiRules+"\n# Changed after review\n")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !strings.Contains(m.message, "changed after review") {
		t.Fatalf("expected changed-revision guidance, got %q", m.message)
	}
	if status, err := m.automationStatus(); err != nil || status.Enabled {
		t.Fatalf("a revision never reviewed became enabled: %+v %v", status, err)
	}
}

func TestCommittedWorkspaceMoveDispatchesSourceThenDestination(t *testing.T) {
	dir := t.TempDir()
	folder := dir + "/automation"
	writeUIRules(t, folder, `
version: 1
rules:
  - id: origin
    name: From Triage
    column: workflow:triage
    event: removed
    action:
      type: script
      script: log.sh
      interpreter: /bin/sh
  - id: destination
    name: Into Backlog
    column: workflow:backlog
    event: added
    action:
      type: script
      script: log.sh
      interpreter: /bin/sh
`)
	output := dir + "/events.json"
	if err := os.WriteFile(folder+"/log.sh", []byte("cat >> \"$CROW_TEST_MOVE_EVENTS\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	t.Setenv("CROW_TEST_MOVE_EVENTS", output)
	m := uiAutomationModel(t, dir)
	if err := m.acknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	m.moveSelected(1, 0)
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatalf("committed move did not invoke configured fixtures: %v", err)
	}
	var first, second struct {
		Kind   string `json:"kind"`
		Column struct {
			ID string `json:"id"`
		} `json:"column"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&first); err != nil {
		t.Fatal(err)
	}
	if err := decoder.Decode(&second); err != nil {
		t.Fatal(err)
	}
	var extra json.RawMessage
	if !errors.Is(decoder.Decode(&extra), io.EOF) ||
		first.Kind != "removed" || first.Column.ID != "workflow:triage" ||
		second.Kind != "added" || second.Column.ID != "workflow:backlog" {
		t.Fatalf("unexpected committed events: %s", data)
	}
}
