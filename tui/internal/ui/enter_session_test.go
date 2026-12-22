package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

func TestEnterDoesNotTrustStaleCachedSnapshotWithoutLiveHost(t *testing.T) {
	dir := t.TempDir()
	board, alphaPath, _ := boardWithTwoLinkedCards(t, dir)
	missingRoot := filepath.Join(dir, "missing-session-host")
	m := newLegacyTestModel(t, Options{
		Paths: []string{board}, SessionRoot: missingRoot,
		AgentExecutable: func(string) bool { return false },
	})
	canonicalAlpha, _ := canonicalPath(alphaPath)
	// Simulate a disconnected host leaving an old live snapshot in memory.
	m.updateSessionSnapshot(sessions.Snapshot{Sessions: []sessions.SessionView{{
		Key: sessions.NoteKey(canonicalAlpha), NotePath: canonicalAlpha, Title: "Launch",
		AgentLive: true, EditorLive: true, Provider: "codex", CardKey: "board:stale#1",
	}}})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode == ModeSession {
		t.Fatal("Enter treated a stale cached live snapshot as an active session")
	}
	if m.sessionClient != nil {
		t.Fatal("Enter started or attached a session host from an unverified cached snapshot")
	}
	if m.mode != ModeDetail || m.detail == nil {
		t.Fatalf("stale-snapshot Enter mode=%v detail=%#v message=%q, want existing card detail fallback", m.mode, m.detail, m.message)
	}
	if !strings.Contains(strings.ToLower(m.message), "unavailable") && !strings.Contains(strings.ToLower(m.message), "could not") {
		t.Fatalf("stale-snapshot message = %q, want actionable unavailable indication", m.message)
	}
}

func TestEnterQueriesExistingLiveHostInsteadOfCachedSnapshot(t *testing.T) {
	dir := t.TempDir()
	board, alphaPath, betaPath := boardWithTwoLinkedCards(t, dir)
	workspacePath := filepath.Join(dir, "workspace.json")
	root := filepath.Join(dir, "sessions")
	starter := &fakeAgentStarter{}
	server := sessions.NewServer(sessions.Options{
		Root: root, WorkspacePath: workspacePath, Starter: starter,
		ExecutableExists: func(string) bool { return true },
		Now:              time.Now,
	})
	t.Cleanup(server.Shutdown)
	socket := sessions.HostSocketPath(root)
	go func() { _ = server.Serve(socket) }()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(socket); err != nil {
		t.Fatalf("session host socket did not appear: %v", err)
	}
	client := sessions.LocalClient(server, root)
	first := newLegacyTestModelAt(t, workspacePath, Options{
		Paths: []string{board}, SessionHost: client,
		AgentExecutable: func(string) bool { return true }, AgentDefaultProvider: agents.ProviderCodex,
	})
	openAgentKey(t, first)
	view, ok := first.currentSessionView()
	if !ok || first.mode != ModeSession {
		t.Fatalf("fixture session mode=%v view=%+v", first.mode, view)
	}
	if starter.StartCount() != 2 {
		t.Fatalf("fixture starts = %d, want editor+agent", starter.StartCount())
	}
	canonicalAlpha, _ := canonicalPath(alphaPath)

	// A fresh model has no injected client and a stale inactive cache, but the
	// live host exists and owns the card's session.
	second := newLegacyTestModelAt(t, workspacePath, Options{
		Paths: []string{board}, SessionRoot: root,
		AgentExecutable: func(string) bool { return true }, AgentDefaultProvider: agents.ProviderCodex,
	})
	second.updateSessionSnapshot(sessions.Snapshot{Sessions: []sessions.SessionView{{
		Key: sessions.NoteKey(canonicalAlpha), NotePath: canonicalAlpha, AgentLive: false, EditorLive: false,
	}}})
	press(second, tea.KeyPressMsg{Code: tea.KeyEnter})
	if second.mode != ModeSession {
		t.Fatalf("Enter did not query existing live host: mode=%v message=%q", second.mode, second.message)
	}
	reconnected, ok := second.currentSessionView()
	if !ok || reconnected.Key != view.Key || !reconnected.AgentLive || !reconnected.EditorLive {
		t.Fatalf("reconnected = %+v ok=%v, want %s", reconnected, ok, view.Key)
	}
	if starter.StartCount() != 2 {
		t.Fatalf("querying existing host started duplicate processes: %d", starter.StartCount())
	}

	// Even when the cached snapshot claims a live session, a reachable host's
	// authoritative snapshot wins: Beta has no session and keeps detail behavior.
	press(second, tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	press(second, tea.KeyPressMsg{Code: tea.KeyDown})
	second.sessionClient = nil
	canonicalBeta, _ := canonicalPath(betaPath)
	second.updateSessionSnapshot(sessions.Snapshot{Sessions: []sessions.SessionView{{
		Key: sessions.NoteKey(canonicalBeta), NotePath: canonicalBeta, AgentLive: true, EditorLive: true, CardKey: "board:stale-beta#9",
	}}})
	press(second, tea.KeyPressMsg{Code: tea.KeyEnter})
	if second.mode != ModeDetail || second.detail == nil {
		t.Fatalf("stale cached Beta entered mode=%v message=%q, want detail from authoritative host snapshot", second.mode, second.message)
	}
	if !strings.Contains(second.detail.text, "[[Beta]]") {
		t.Fatalf("Enter on Beta opened wrong detail: %q", second.detail.text)
	}
	if starter.StartCount() != 2 {
		t.Fatalf("stale Beta cache started processes: %d", starter.StartCount())
	}
}

func TestEnterDoesNotClaimInterruptedAmbiguousOrUnavailableSession(t *testing.T) {
	t.Run("interrupted snapshot", func(t *testing.T) {
		dir := t.TempDir()
		_, alphaPath, _ := boardWithTwoLinkedCards(t, dir)
		canonicalAlpha, _ := canonicalPath(alphaPath)
		_, state, notice := matchEnterSession(sessions.Snapshot{Sessions: []sessions.SessionView{{
			Key: sessions.NoteKey(canonicalAlpha), NotePath: canonicalAlpha, Title: "Launch",
			AgentLive: true, EditorLive: true, Interrupted: true, Provider: "codex",
		}}}, canonicalAlpha)
		if state != enterSessionNotice {
			t.Fatalf("interrupted state = %v, want notice", state)
		}
		if !strings.Contains(strings.ToLower(notice), "interrupt") || !strings.Contains(strings.ToLower(notice), "recover") {
			t.Fatalf("interrupted notice = %q", notice)
		}
	})

	t.Run("ambiguous snapshot", func(t *testing.T) {
		dir := t.TempDir()
		_, alphaPath, _ := boardWithTwoLinkedCards(t, dir)
		canonicalAlpha, _ := canonicalPath(alphaPath)
		_, state, notice := matchEnterSession(sessions.Snapshot{Sessions: []sessions.SessionView{
			{Key: sessions.NoteKey(canonicalAlpha), NotePath: canonicalAlpha, AgentLive: true, EditorLive: true},
			{Key: "note:" + filepath.Join(dir, "other.md"), NotePath: canonicalAlpha, AgentLive: true, EditorLive: true},
		}}, canonicalAlpha)
		if state != enterSessionNotice {
			t.Fatalf("ambiguous state = %v, want notice", state)
		}
		if !strings.Contains(strings.ToLower(notice), "multiple") && !strings.Contains(strings.ToLower(notice), "ambiguous") {
			t.Fatalf("ambiguous notice = %q", notice)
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
