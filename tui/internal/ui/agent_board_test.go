package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/sessions"
)

func TestLeaderNewAgentSessionCreatesLinkedCardBeforeOpening(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Doing\n- [ ] Existing\n")
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}, SessionHost: client, AgentExecutable: func(string) bool { return true }})

	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	typeText(m, "na")
	expectPromptKind(t, m, "new-agent-card")
	if starter.StartCount() != 0 {
		t.Fatal("the provider started before the title was committed")
	}
	answerPrompt(t, m, "Investigate launch failure")

	if m.mode != ModeSession {
		t.Fatalf("mode = %v message=%q, want the new agent session", m.mode, m.message)
	}
	if starter.StartCount() != 2 {
		t.Fatalf("process starts = %d, want Neovim and one agent", starter.StartCount())
	}
	view, ok := m.currentSessionView()
	if !ok {
		t.Fatal("the new session is not attached to a note")
	}
	if filepath.Base(view.NotePath) != "Investigate launch failure.md" {
		t.Fatalf("note path = %q", view.NotePath)
	}
	note := readFile(t, view.NotePath)
	canonicalBoard := canonical(t, boardPath)
	for _, want := range []string{
		"title: Investigate launch failure", "agent_status: input_required",
		"agent_board: " + canonicalBoard, "agent_card: " + view.CardKey,
		"agent_column: " + view.ColumnKey, "agent_session: " + view.Key,
	} {
		if !strings.Contains(note, want) {
			t.Errorf("new note missing %q:\n%s", want, note)
		}
	}
	if strings.Contains(note, "\nstatus:") {
		t.Error("the agent note invented an aggregate workflow status")
	}
	board := readFile(t, boardPath)
	if !strings.Contains(board, "## Doing\n- [ ] [[Investigate launch failure]]\n- [ ] Existing") {
		t.Fatalf("board did not receive the linked agent card:\n%s", board)
	}
	if view.BoardPath != canonicalBoard || view.CardKey == "" || view.ColumnKey == "" || view.BoardColumn != 1 {
		t.Errorf("session origin = %+v", view)
	}
	agentLaunch := starter.StartAt(1)
	for _, want := range []string{"CROW_BOARD_PATH=" + canonicalBoard, "CROW_CARD_KEY=" + view.CardKey, "CROW_COLUMN_KEY=" + view.ColumnKey} {
		found := false
		for _, value := range agentLaunch.Env {
			found = found || value == want
		}
		if !found {
			t.Errorf("agent environment missing %q", want)
		}
	}
}

func TestPaletteNewAgentSessionUsesExactDuplicateColumnWhenCardIsFiltered(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Doing\n- [ ] First\n## Doing\n- [ ] Second\n")
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}, SessionHost: client, AgentExecutable: func(string) bool { return true }})
	press(m, tea.KeyPressMsg{Code: tea.KeyRight})
	m.board.filter = "no-card-matches"

	m.dispatchPalette("cmd:agent-new")
	expectPromptKind(t, m, "new-agent-card")
	answerPrompt(t, m, "Filtered agent card")

	if m.mode != ModeSession {
		t.Fatalf("mode = %v message=%q, want a session even though the filter hides the card", m.mode, m.message)
	}
	board := readFile(t, boardPath)
	if !strings.Contains(board, "## Doing\n- [ ] First\n## Doing\n- [ ] [[Filtered agent card]]\n- [ ] Second") {
		t.Fatalf("the second duplicate column was not used:\n%s", board)
	}
	view, ok := m.currentSessionView()
	if !ok || filepath.Base(view.NotePath) != "Filtered agent card.md" {
		t.Fatalf("session did not target the hidden new note: %+v ok=%v", view, ok)
	}
	if m.board.filter != "no-card-matches" {
		t.Errorf("filter = %q, want it retained", m.board.filter)
	}
}

func TestNewAgentSessionCancellationAndStaleBoardStartNothing(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Doing\n")
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}, SessionHost: client, AgentExecutable: func(string) bool { return true }})
	m.dispatchPalette("cmd:agent-new")
	expectPromptKind(t, m, "new-agent-card")
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.prompt != nil || starter.StartCount() != 0 {
		t.Fatalf("cancel left prompt=%#v starts=%d", m.prompt, starter.StartCount())
	}
	if _, err := os.Stat(filepath.Join(dir, "Cancelled.md")); !os.IsNotExist(err) {
		t.Fatalf("cancellation created a note: %v", err)
	}

	m.dispatchPalette("cmd:agent-new")
	expectPromptKind(t, m, "new-agent-card")
	m.prompt.value = "Stale card"
	original := readFile(t, boardPath)
	if err := os.WriteFile(boardPath, []byte(original+"External change\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Reloading while the composer is open makes the captured line identity
	// stale; submission must not create a note or start either process.
	if err := m.rebuildBoard(boardPath); err != nil {
		t.Fatal(err)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if starter.StartCount() != 0 {
		t.Fatal("stale board creation started a process")
	}
	if m.prompt == nil || !strings.Contains(strings.ToLower(m.prompt.err), "changed") {
		t.Fatalf("stale prompt = %#v, want a retained draft and conflict", m.prompt)
	}
	if _, err := os.Stat(filepath.Join(dir, "Stale card.md")); !os.IsNotExist(err) {
		t.Fatalf("stale board creation left a note: %v", err)
	}
	if got := readFile(t, boardPath); got != original+"External change\n" {
		t.Fatal("the external board edit was overwritten")
	}
}
