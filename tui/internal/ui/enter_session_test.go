package ui

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/agents"
	"crow/tui/internal/sessions"
)

func boardWithTwoLinkedCards(t *testing.T, dir string) (string, string, string) {
	t.Helper()
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Do\n- [ ] Launch [[Alpha]]\n- [ ] Launch [[Beta]]\n")
	alpha := writeNote(t, dir, "Alpha.md", "---\ntitle: Launch\n---\n# Alpha\n\nAlpha body.\n")
	beta := writeNote(t, dir, "Beta.md", "---\ntitle: Launch\n---\n# Beta\n\nBeta body.\n")
	return board, alpha, beta
}

func TestEnterReconnectsLiveWaitingBoardSessionWithoutDuplicate(t *testing.T) {
	dir := t.TempDir()
	board, alphaPath, betaPath := boardWithTwoLinkedCards(t, dir)
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	m := newLegacyTestModel(t, Options{
		Paths: []string{board}, SessionHost: client,
		AgentExecutable: func(string) bool { return true }, AgentDefaultProvider: agents.ProviderCodex,
	})
	if m.screen != ScreenBoard {
		t.Fatalf("fixture did not open board: screen=%v", m.screen)
	}
	openAgentKey(t, m)
	if m.mode != ModeSession {
		t.Fatalf("open agent mode=%v message=%q", m.mode, m.message)
	}
	alphaView, ok := m.currentSessionView()
	canonicalAlpha, _ := canonicalPath(alphaPath)
	if !ok || alphaView.NotePath != canonicalAlpha {
		t.Fatalf("session = %+v ok=%v, want Alpha %s", alphaView, ok, canonicalAlpha)
	}
	if starter.StartCount() != 2 {
		t.Fatalf("initial starts = %d, want editor+agent", starter.StartCount())
	}
	// Agent reporting waiting for input is still an active attached session.
	starter.ProcessAt(1).Feed("\x1b]7501;state=waiting\x07")
	eventuallyUI(t, func() bool {
		m.sessionRequest(sessions.Request{Op: "snapshot"})
		view, ok := m.currentSessionView()
		return ok && view.AgentLive && view.Activity == sessions.ActivityWaiting
	}, "agent never reported waiting while live")
	// Move focus to the editor and type to establish pane/draft state to keep.
	press(m, tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	typeText(m, "keep")
	if got := starter.ProcessAt(0).Written(); !strings.Contains(got, "keep") {
		t.Fatalf("editor did not receive initial typing: %q", got)
	}
	press(m, tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	if m.mode != ModeNormal || m.screen != ScreenBoard {
		t.Fatalf("returning to board mode=%v screen=%v", m.mode, m.screen)
	}

	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModeSession {
		t.Fatalf("Enter did not reconnect session: mode=%v message=%q", m.mode, m.message)
	}
	reconnected, ok := m.currentSessionView()
	if !ok || reconnected.Key != alphaView.Key || reconnected.NotePath != canonicalAlpha || reconnected.CardKey != alphaView.CardKey {
		t.Fatalf("reconnected to wrong session: %+v want %+v", reconnected, alphaView)
	}
	if !reconnected.EditorLive || !reconnected.AgentLive || reconnected.Focus != sessions.PaneEditor {
		t.Fatalf("reconnect reset panes/focus: %+v", reconnected)
	}
	if reconnected.Activity != sessions.ActivityWaiting {
		t.Fatalf("waiting activity lost on reconnect: %+v", reconnected)
	}
	if starter.StartCount() != 2 {
		t.Fatalf("Enter started duplicate processes: starts=%d", starter.StartCount())
	}
	if got := starter.ProcessAt(0).Written(); !strings.Contains(got, "keep") {
		t.Fatalf("editor state was reset: wrote %q", got)
	}
	// Similar title Beta has no session: Enter keeps existing detail behavior and starts nothing.
	press(m, tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	press(m, tea.KeyPressMsg{Code: tea.KeyDown})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModeDetail || m.detail == nil {
		t.Fatalf("Enter on Beta mode=%v detail=%#v message=%q, want existing detail", m.mode, m.detail, m.message)
	}
	if !strings.Contains(m.detail.text, "[[Beta]]") || strings.Contains(m.detail.text, "Alpha") {
		t.Fatalf("Enter on Beta opened wrong card detail: %q", m.detail.text)
	}
	if starter.StartCount() != 2 {
		t.Fatalf("Enter on session-less card started a process: %d", starter.StartCount())
	}
	// Space+A regression still opens a session for the selected card.
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.mode != ModeNormal || m.screen != ScreenBoard {
		t.Fatalf("escape detail mode=%v screen=%v", m.mode, m.screen)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	press(m, tea.KeyPressMsg{Code: 'A', Text: "A", Mod: tea.ModShift})
	if m.mode != ModeSession {
		t.Fatalf("Space+A regression mode=%v message=%q", m.mode, m.message)
	}
	betaView, ok := m.currentSessionView()
	canonicalBeta, _ := canonicalPath(betaPath)
	if !ok || betaView.NotePath != canonicalBeta || betaView.Key == alphaView.Key {
		t.Fatalf("Space+A selected wrong session: %+v", betaView)
	}
	if starter.StartCount() != 4 {
		t.Fatalf("Space+A starts=%d, want 4", starter.StartCount())
	}
}

func TestEnterReconnectsLiveWorkspaceCardSession(t *testing.T) {
	dir := t.TempDir()
	alpha := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	beta := writeNote(t, dir, "Beta.md", "# Beta\n")
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	m := newLegacyTestModel(t, Options{
		Paths: []string{alpha, beta}, SessionHost: client,
		AgentExecutable: func(string) bool { return true }, AgentDefaultProvider: agents.ProviderCodex,
	})
	if card := m.focusedCard(); card == nil || card.Projection.Title != "Alpha" {
		t.Fatalf("fixture focus = %#v", card)
	}
	openAgentKey(t, m)
	view, ok := m.currentSessionView()
	if !ok || m.mode != ModeSession {
		t.Fatalf("open workspace session mode=%v view=%+v", m.mode, view)
	}
	press(m, tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	if m.mode != ModeNormal {
		t.Fatalf("return mode=%v", m.mode)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModeSession {
		t.Fatalf("Enter on workspace card did not reconnect: mode=%v message=%q", m.mode, m.message)
	}
	reconnected, _ := m.currentSessionView()
	if reconnected.Key != view.Key || starter.StartCount() != 2 {
		t.Fatalf("reconnect = %+v starts=%d", reconnected, starter.StartCount())
	}
	// Session-less second workspace card keeps detail behavior.
	press(m, tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	press(m, tea.KeyPressMsg{Code: tea.KeyDown})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModeDetail || m.detail == nil || !strings.Contains(m.detail.text, "Beta") {
		t.Fatalf("session-less workspace Enter mode=%v detail=%#v", m.mode, m.detail)
	}
	if starter.StartCount() != 2 {
		t.Fatalf("session-less workspace Enter started process: %d", starter.StartCount())
	}
}

func TestEnterDoesNotClaimInterruptedAmbiguousOrUnavailableSession(t *testing.T) {
	t.Run("interrupted", func(t *testing.T) {
		dir := t.TempDir()
		board, alphaPath, _ := boardWithTwoLinkedCards(t, dir)
		m := newLegacyTestModel(t, Options{Paths: []string{board}})
		canonicalAlpha, _ := canonicalPath(alphaPath)
		m.updateSessionSnapshot(sessions.Snapshot{Sessions: []sessions.SessionView{{
			Key: sessions.NoteKey(canonicalAlpha), NotePath: canonicalAlpha, Title: "Launch",
			AgentLive: true, EditorLive: true, Interrupted: true, Provider: "codex",
		}}})
		press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
		if m.mode == ModeSession {
			if view, ok := m.currentSessionView(); ok {
				t.Fatalf("Enter attached interrupted session: %+v", view)
			}
			t.Fatal("Enter attached interrupted session")
		}
		if m.mode != ModeDetail {
			t.Fatalf("Enter fallback mode=%v, want existing detail behavior", m.mode)
		}
		if !strings.Contains(strings.ToLower(m.message), "interrupt") || !strings.Contains(strings.ToLower(m.message), "recover") {
			t.Fatalf("interrupted message = %q", m.message)
		}
	})

	t.Run("ambiguous", func(t *testing.T) {
		dir := t.TempDir()
		board, alphaPath, _ := boardWithTwoLinkedCards(t, dir)
		m := newLegacyTestModel(t, Options{Paths: []string{board}})
		canonicalAlpha, _ := canonicalPath(alphaPath)
		m.updateSessionSnapshot(sessions.Snapshot{Sessions: []sessions.SessionView{
			{Key: sessions.NoteKey(canonicalAlpha), NotePath: canonicalAlpha, AgentLive: true, EditorLive: true},
			{Key: "note:" + filepath.Join(dir, "other.md"), NotePath: canonicalAlpha, AgentLive: true, EditorLive: true},
		}})
		press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
		if m.mode == ModeSession {
			t.Fatal("Enter attached ambiguous session")
		}
		if m.mode != ModeDetail {
			t.Fatalf("ambiguous fallback mode=%v", m.mode)
		}
		if !strings.Contains(strings.ToLower(m.message), "multiple") && !strings.Contains(strings.ToLower(m.message), "ambiguous") {
			t.Fatalf("ambiguous message = %q", m.message)
		}
	})

	t.Run("host unavailable", func(t *testing.T) {
		dir := t.TempDir()
		board, _, _ := boardWithTwoLinkedCards(t, dir)
		starter := &fakeAgentStarter{}
		server, client := uiSessionHost(t, dir, starter, sessions.Options{})
		m := newLegacyTestModel(t, Options{
			Paths: []string{board}, SessionHost: client,
			AgentExecutable: func(string) bool { return true }, AgentDefaultProvider: agents.ProviderCodex,
		})
		openAgentKey(t, m)
		press(m, tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
		server.Shutdown()
		press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
		if m.mode == ModeSession {
			t.Fatal("Enter attached a session when the host was unavailable")
		}
		if m.mode != ModeDetail {
			t.Fatalf("unavailable fallback mode=%v", m.mode)
		}
		if !strings.Contains(strings.ToLower(m.message), "session") || !strings.Contains(strings.ToLower(m.message), "unavailable") && !strings.Contains(strings.ToLower(m.message), "could not") {
			t.Fatalf("unavailable message = %q", m.message)
		}
	})
}

func TestEnterInPromptOrModalKeepsExistingActionWhenSessionIsLive(t *testing.T) {
	dir := t.TempDir()
	board, _, _ := boardWithTwoLinkedCards(t, dir)
	extra := writeNote(t, dir, "Extra.md", "# Extra\n")
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	m := newLegacyTestModel(t, Options{
		Paths: []string{board}, SessionHost: client,
		AgentExecutable: func(string) bool { return true }, AgentDefaultProvider: agents.ProviderCodex,
	})
	openAgentKey(t, m)
	press(m, tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	// Enter in a text prompt must submit the prompt, never reconnect the session.
	press(m, tea.KeyPressMsg{Code: 'a', Text: "a"})
	if m.mode != ModePrompt {
		t.Fatalf("add-file prompt did not open: mode=%v", m.mode)
	}
	typeText(m, extra)
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode == ModeSession || m.mode == ModeDetail {
		t.Fatalf("Enter in prompt was hijacked by session reconnect: mode=%v", m.mode)
	}
	if m.prompt != nil {
		t.Fatalf("prompt was not submitted: %#v", m.prompt)
	}
	if starter.StartCount() != 2 {
		t.Fatalf("prompt Enter started a process: %d", starter.StartCount())
	}
}
