package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/agents"
	"crow/tui/internal/workspace"
)

func applyFixtureAgentEdit(t *testing.T, m *Model, starter *fakeAgentStarter, content string) agents.Target {
	t.Helper()
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	target := m.agent.spec.Target
	process := starter.Last()
	readyAgent(t, m, process)
	writeStage(t, m, content)
	m.pollAgents()
	if m.agent.draft == m.agent.fileBase {
		t.Fatalf("the fixture edit was not merged: %q", m.agent.draft)
	}
	return target
}

func agentDraftRecord(m *Model, target agents.Target) *agents.DraftRecord {
	return m.ws.AgentState.Draft(target)
}

func TestUnsavedAgentDraftSurvivesRelaunchWithoutStartingAProvider(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Alpha.md", "# Alpha\nOriginal conclusion.\n")
	m, starter := newAgentTestModel(t, note)
	target := applyFixtureAgentEdit(t, m, starter, "# Alpha\nRelaunched conclusion.\n")
	original := readFile(t, note)
	if readFile(t, note) != original {
		t.Fatal("the agent edit wrote the source before Save")
	}
	record := agentDraftRecord(m, target)
	if record == nil {
		t.Fatal("the unsaved agent draft was not recorded durably")
	}
	if record.Path == note {
		t.Fatal("the agent draft record points at the original note")
	}
	m.stopAllAgentRuntimes()

	relaunchStarter := &fakeAgentStarter{}
	reloaded := newLegacyTestModelAt(t, m.workspacePath, Options{
		Paths:             []string{note},
		AgentStarter:      relaunchStarter,
		AgentExecutable:   func(string) bool { return true },
		AgentIsolationEnv: testAgentIsolationEnv(),
	})
	if relaunchStarter.StartCount() != 0 {
		t.Fatalf("relaunch started %d provider process(es)", relaunchStarter.StartCount())
	}
	if readFile(t, note) != original {
		t.Fatal("relaunch wrote the original Markdown")
	}
	if agentDraftRecord(reloaded, target) == nil {
		t.Fatal("the unsaved agent draft was not recovered")
	}
	if !strings.Contains(reloaded.View().Content, "unsaved") {
		t.Fatalf("the card does not show the recovered unsaved draft:\n%s", reloaded.View().Content)
	}

	reloaded.openPalette()
	if paletteItemByID(reloaded, "agent-draft:"+target.Key()) == nil {
		t.Fatalf("the palette has no recovery row for %q", target.Key())
	}
	reloaded.dispatchPalette("agent-draft:" + target.Key())
	if reloaded.mode != ModeAgent || reloaded.agent == nil {
		t.Fatalf("mode=%v agent=%#v, want the recovered panel", reloaded.mode, reloaded.agent)
	}
	if !reloaded.agent.recovered {
		t.Fatal("the recovered panel is not marked as a recovery")
	}
	if reloaded.agent.host != nil {
		t.Fatal("opening a recovered draft started a provider")
	}
	if !strings.Contains(reloaded.agent.draft, "Relaunched conclusion.") {
		t.Fatalf("recovered draft = %q", reloaded.agent.draft)
	}
	if readFile(t, note) != original {
		t.Fatal("opening the recovered draft changed the source")
	}

	press(reloaded, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if got := readFile(t, note); got != "# Alpha\nRelaunched conclusion.\n" {
		t.Fatalf("note after explicit Save = %q", got)
	}
	if agentDraftRecord(reloaded, target) != nil {
		t.Fatal("a successful save left the recovery record behind")
	}
	if _, err := os.Stat(record.Path); !os.IsNotExist(err) {
		t.Fatalf("the recovery sidecar still exists: %v", err)
	}
}

func TestRecoveredAgentUndoAndReviewStateSurviveRelaunch(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Alpha.md", "# Alpha\nIntro.\nConclusion.\n")
	m, starter := newAgentTestModel(t, note)
	target := applyFixtureAgentEdit(t, m, starter, "# Alpha\nIntro.\nApplied conclusion.\n")
	if m.agent.undo == "" {
		t.Fatal("direct apply did not record an Undo")
	}
	m.stopAllAgentRuntimes()

	reloaded := newLegacyTestModelAt(t, m.workspacePath, Options{
		Paths:             []string{note},
		AgentStarter:      &fakeAgentStarter{},
		AgentExecutable:   func(string) bool { return true },
		AgentIsolationEnv: testAgentIsolationEnv(),
	})
	reloaded.dispatchPalette("agent-draft:" + target.Key())
	if reloaded.agent == nil || reloaded.agent.undo == "" {
		t.Fatalf("recovered runtime = %#v, want the persisted Undo", reloaded.agent)
	}
	press(reloaded, tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
	if got := reloaded.agent.draft; got != "# Alpha\nIntro.\nConclusion.\n" {
		t.Fatalf("recovered Undo produced %q", got)
	}
	if got := readFile(t, note); got != "# Alpha\nIntro.\nConclusion.\n" {
		t.Fatalf("Undo wrote the source: %q", got)
	}
	if agentDraftRecord(reloaded, target) != nil {
		t.Fatal("Undo back to the saved baseline left a recovery record")
	}

	// A pending review is a distinct durable state from a direct edit.
	reviewModel, reviewStarter := newAgentTestModel(t, note)
	openAgentKey(t, reviewModel)
	process := reviewStarter.Last()
	readyAgent(t, reviewModel, process)
	press(reviewModel, tea.KeyPressMsg{Code: 'v', Mod: tea.ModCtrl})
	writeStage(t, reviewModel, "# Alpha\nIntro.\nReviewed conclusion.\n")
	reviewModel.pollAgents()
	if reviewModel.agent.review == nil {
		t.Fatal("review mode did not hold the proposal")
	}
	reviewTarget := reviewModel.agent.spec.Target
	reviewModel.stopAllAgentRuntimes()

	reviewReloaded := newLegacyTestModelAt(t, reviewModel.workspacePath, Options{
		Paths:             []string{note},
		AgentStarter:      &fakeAgentStarter{},
		AgentExecutable:   func(string) bool { return true },
		AgentIsolationEnv: testAgentIsolationEnv(),
	})
	reviewReloaded.dispatchPalette("agent-draft:" + reviewTarget.Key())
	if reviewReloaded.agent == nil || reviewReloaded.agent.review == nil {
		t.Fatalf("recovered review = %#v, want a pending review", reviewReloaded.agent)
	}
	press(reviewReloaded, tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl})
	if !strings.Contains(reviewReloaded.agent.draft, "Reviewed conclusion.") {
		t.Fatalf("recovered review apply produced %q", reviewReloaded.agent.draft)
	}
	if got := readFile(t, note); got != "# Alpha\nIntro.\nConclusion.\n" {
		t.Fatalf("review apply wrote the source: %q", got)
	}
}

func TestRecoveredAgentDraftKeepsConflictsAndBlocksAStaleSave(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Alpha.md", "# Alpha\nIntro.\nBody.\nConclusion.\n")
	m, starter := newAgentTestModel(t, note)
	openAgentKey(t, m)
	target := m.agent.spec.Target
	process := starter.Last()
	readyAgent(t, m, process)
	m.agent.draft = "# Alpha\nUser intro.\nBody.\nConclusion.\n"
	writeStage(t, m, "# Alpha\nAgent intro.\nBody.\nAgent conclusion.\n")
	m.pollAgents()
	if len(m.agent.conflicts) == 0 {
		t.Fatalf("the overlapping introduction was not kept as a conflict: %q", m.agent.draft)
	}
	if !strings.Contains(m.agent.draft, "Agent conclusion.") {
		t.Fatalf("the clear conclusion was not applied: %q", m.agent.draft)
	}
	m.stopAllAgentRuntimes()

	external := "# Alpha\nChanged externally.\n"
	if err := os.WriteFile(note, []byte(external), 0o600); err != nil {
		t.Fatal(err)
	}
	reloaded := newLegacyTestModelAt(t, m.workspacePath, Options{
		Paths:             []string{note},
		AgentStarter:      &fakeAgentStarter{},
		AgentExecutable:   func(string) bool { return true },
		AgentIsolationEnv: testAgentIsolationEnv(),
	})
	reloaded.dispatchPalette("agent-draft:" + target.Key())
	if reloaded.agent == nil {
		t.Fatalf("recovered panel did not open: %q", reloaded.message)
	}
	if len(reloaded.agent.conflicts) == 0 {
		t.Fatal("the pending merge conflict was not recovered")
	}
	if !strings.Contains(strings.ToLower(reloaded.agent.status), "changed") {
		t.Fatalf("status = %q, want a revision-mismatch warning", reloaded.agent.status)
	}
	press(reloaded, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if got := readFile(t, note); got != external {
		t.Fatalf("a stale recovered save overwrote the disk: %q", got)
	}
	if agentDraftRecord(reloaded, target) == nil {
		t.Fatal("the blocked save removed the recovery record")
	}
}

func TestDiscardingARecoveredAgentDraftCleansUpWithoutTouchingTheSource(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Alpha.md", "# Alpha\nOriginal.\n")
	m, starter := newAgentTestModel(t, note)
	target := applyFixtureAgentEdit(t, m, starter, "# Alpha\nDiscarded conclusion.\n")
	record := agentDraftRecord(m, target)
	if record == nil {
		t.Fatal("no recovery record was written")
	}
	m.stopAllAgentRuntimes()

	reloaded := newLegacyTestModelAt(t, m.workspacePath, Options{
		Paths:             []string{note},
		AgentStarter:      &fakeAgentStarter{},
		AgentExecutable:   func(string) bool { return true },
		AgentIsolationEnv: testAgentIsolationEnv(),
	})
	reloaded.dispatchPalette("agent-draft:" + target.Key())
	if reloaded.agent == nil {
		t.Fatal("recovered panel did not open")
	}
	press(reloaded, tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	if reloaded.mode != ModeConfirm {
		t.Fatalf("mode = %v, want an explicit discard confirmation", reloaded.mode)
	}
	press(reloaded, tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("discard changed the source: %q", got)
	}
	if agentDraftRecord(reloaded, target) != nil {
		t.Fatal("discard left the recovery record")
	}
	if _, err := os.Stat(record.Path); !os.IsNotExist(err) {
		t.Fatalf("discard left the recovery sidecar: %v", err)
	}
	if reloaded.agent != nil || reloaded.mode == ModeAgent {
		t.Fatal("discard left the recovered panel open")
	}
}

func TestWorkspaceCannotPointAnAgentDraftAtTheOriginalNote(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "note.md", "# Note\n")
	ws := workspace.New()
	ws.AddFile("card", note, "")
	target := agents.Target{CardID: "card"}
	ws.AgentState.SetDraft(target, agents.DraftRecord{
		ID:         "bad",
		Path:       note,
		TargetPath: note,
		TargetKind: "note",
		Title:      "Note",
	})
	path := filepath.Join(dir, "workspace.json")
	if err := ws.Save(path); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Options{WorkspacePath: path}); err == nil {
		t.Fatal("a workspace agent draft pointing at the original note was accepted")
	}
	if got := readFile(t, note); got != "# Note\n" {
		t.Fatalf("invalid workspace changed the source: %q", got)
	}
}

func TestStaleAgentDraftWriterKeepsTheCommittedSidecar(t *testing.T) {
	note := writeNote(t, t.TempDir(), "Alpha.md", "# Original\n")
	model, starter := newAgentTestModel(t, note)
	defer model.stopAllAgentRuntimes()
	target := applyFixtureAgentEdit(t, model, starter, "# Committed draft\n")
	record := agentDraftRecord(model, target)
	before := readFile(t, record.Path)
	other, err := workspace.Load(model.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	other.NewNoteFolder = t.TempDir()
	if err := other.Save(model.workspacePath); err != nil {
		t.Fatal(err)
	}
	model.agent.draft = "# Stale writer draft\n"
	model.persistAgentDraft(model.agent)
	if got := readFile(t, record.Path); got != before {
		t.Fatalf("stale writer changed the recorded sidecar: %s", got)
	}
}
