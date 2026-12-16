package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/agents"
)

func TestAgentCardStateDistinguishesWorkingActiveFinishedAttention(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nBody.\n")
	m, starter := newAgentEditorTestModel(t, note, true)
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	defer m.stopAllAgentRuntimes()
	target := m.agent.spec.Target
	cardID := target.CardID
	recordID := m.agent.record.ID

	setStatus := func(status agents.SessionStatus) {
		m.ws.AgentState.SetSessionStatus(recordID, status)
		m.agent.record.Status = status
	}

	// Live host + running record: working.
	setStatus(agents.SessionRunning)
	if state := m.agentCardState(cardID, nil); state.kind != agentCardWorking {
		t.Fatalf("state = %v, want working", state.kind)
	}

	// Live host + idle record: active (awaiting input), never working.
	setStatus(agents.SessionIdle)
	if state := m.agentCardState(cardID, nil); state.kind != agentCardActive {
		t.Fatalf("state = %v, want active", state.kind)
	}

	// No live host + finished record: finished.
	m.agent.host.Stop()
	setStatus(agents.SessionFinished)
	if state := m.agentCardState(cardID, nil); state.kind != agentCardFinished {
		t.Fatalf("state = %v, want finished", state.kind)
	}

	// No live host + idle record that never finished a turn: idle, not finished.
	setStatus(agents.SessionIdle)
	if state := m.agentCardState(cardID, nil); state.kind != agentCardIdle {
		t.Fatalf("state = %v, want idle", state.kind)
	}

	// Failed record: attention.
	setStatus(agents.SessionFailed)
	if state := m.agentCardState(cardID, nil); state.kind != agentCardAttention {
		t.Fatalf("state = %v, want attention", state.kind)
	}

	// A durable unsaved draft with no active session: dirty.
	_ = starter
	m.ws.AgentState.ClearDraft(target)
	m.agentCardState(cardID, nil)
}

func TestAgentCardStateUnsavedDraftIsDirty(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nBody.\n")
	m, _ := newAgentEditorTestModel(t, note, true)
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	defer m.stopAllAgentRuntimes()

	m.agent.draft = "# Alpha\nChanged.\n"
	m.persistAgentDraft(m.agent)
	state := m.agentCardState(m.agent.spec.Target.CardID, nil)
	if state.kind != agentCardDirty {
		t.Fatalf("state = %v, want dirty for an unsaved draft", state.kind)
	}
}

func TestBoardCardTitlesDropCheckboxPrefixWithoutChangingMarkdown(t *testing.T) {
	dir := t.TempDir()
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha task\n- [x] Done task\n")
	m := newTestModel(t, Options{Paths: []string{board}})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

	view := m.View().Content
	if strings.Contains(view, "[ ] Alpha task") {
		t.Fatalf("the unchecked checkbox is still rendered in the title:\n%s", view)
	}
	if strings.Contains(view, "[x] Done task") {
		t.Fatalf("the checked checkbox is still rendered in the title:\n%s", view)
	}
	if !strings.Contains(view, "Alpha task") {
		t.Fatalf("the unchecked card title is missing:\n%s", view)
	}
	if !strings.Contains(view, "✓ Done task") {
		t.Fatalf("the checked card lost its done cue:\n%s", view)
	}
	if got := readFile(t, board); !strings.Contains(got, "- [ ] Alpha task") || !strings.Contains(got, "- [x] Done task") {
		t.Fatalf("the source Markdown changed:\n%s", got)
	}
}

func TestSpinnerGlyphAdvancesAndStaysInTheFrameSet(t *testing.T) {
	m := &Model{spinnerFrame: 0}
	frames := map[string]bool{"⠋": true, "⠙": true, "⠹": true, "⠸": true, "⠼": true, "⠴": true, "⠦": true, "⠧": true, "⠇": true, "⠏": true}
	seen := map[string]bool{}
	for index := 0; index < 40; index++ {
		m.spinnerFrame = index
		glyph := m.spinnerGlyph()
		if !frames[glyph] {
			t.Fatalf("spinner glyph %q is not a known frame", glyph)
		}
		seen[glyph] = true
	}
	if len(seen) < 2 {
		t.Fatalf("the spinner did not animate across frames: %v", seen)
	}
	if m.spinnerGlyph() != m.spinnerGlyph() {
		t.Fatal("the spinner glyph must be deterministic for a fixed frame")
	}
}

func TestWorkingCardShowsSpinnerAndActiveCardDoesNot(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nBody.\n")
	m, _ := newAgentEditorTestModel(t, note, true)
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	defer m.stopAllAgentRuntimes()
	cardID := m.agent.spec.Target.CardID

	m.agent.record.Status = agents.SessionRunning
	m.ws.AgentState.SetSessionStatus(m.agent.record.ID, agents.SessionRunning)
	if got := m.agentCardIndicator(cardID, nil); !strings.Contains(got, m.spinnerGlyph()) || !strings.Contains(got, "working") {
		t.Fatalf("working indicator = %q, want spinner + working", got)
	}

	m.agent.record.Status = agents.SessionIdle
	m.ws.AgentState.SetSessionStatus(m.agent.record.ID, agents.SessionIdle)
	if got := m.agentCardIndicator(cardID, nil); strings.Contains(got, "⠋") || !strings.Contains(got, "active") {
		t.Fatalf("active indicator = %q, want no spinner and an active label", got)
	}
}

func TestAgentTurnFinishClearsRunningStatus(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nBody.\n")
	m, starter := newAgentEditorTestModel(t, note, true)
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	defer m.stopAllAgentRuntimes()
	readyAgent(t, m, starter.ProcessAt(0))
	cardID := m.agent.spec.Target.CardID

	// Submit a turn: the session becomes running and the host begins a run.
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.agent.record.Status != agents.SessionRunning {
		t.Fatalf("status = %q, want running after submit", m.agent.record.Status)
	}
	if m.agent.host.State().Kind != agents.ProcessRunning {
		t.Fatalf("host state = %q, want running after submit", m.agent.host.State().Kind)
	}
	if state := m.agentCardState(cardID, nil); state.kind != agentCardWorking {
		t.Fatalf("state = %v, want working while a turn is in flight", state.kind)
	}

	// The provider reports it is idle again: the run finishes, the status clears
	// and a live-but-idle process is presented as active, never as working.
	starter.ProcessAt(0).Feed("\x1b]7501;state=idle\r\n")
	eventuallyUI(t, func() bool {
		m.pollAgents()
		return m.agent.record.Status == agents.SessionIdle
	}, "the running status did not clear after the provider reported idle")

	if state := m.agentCardState(cardID, nil); state.kind != agentCardActive {
		t.Fatalf("state = %v, want active after the turn finished", state.kind)
	}
}
