package ui

import (
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/sessions"
)

func TestInboxDashboardShowsActivityAndOpensRecentBoards(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	m := newLegacyTestModel(t, Options{Now: func() time.Time { return now }})
	m.openInbox()
	m.width, m.height = 100, 30
	dir := t.TempDir()
	old := writeNote(t, dir, "Older Board.md", "---\nkanban-plugin: board\n---\n## To do\n")
	recent := writeNote(t, dir, "Recent Board.md", "---\nkanban-plugin: board\n---\n## To do\n")
	m.ws.RecordRecentBoard(old, "Older Board")
	m.ws.RecordRecentBoard(recent, "Recent Board")
	m.finishSessionPoll(sessionPollMsg{snapshot: sessions.Snapshot{Sessions: []sessions.SessionView{
		{Key: "working", Title: "Running card", Activity: sessions.ActivityWorking, AgentLive: true, Provider: "codex", UpdatedAt: now},
		{Key: "waiting", Title: "Blocked card", Activity: sessions.ActivityWaiting, AgentLive: true, Provider: "codex", UpdatedAt: now},
		{Key: "completed", Title: "Finished card", Activity: sessions.ActivityCompleted, Provider: "codex", UpdatedAt: now.Add(-time.Hour)},
		{Key: "expired", Title: "Expired card", Activity: sessions.ActivityCompleted, Provider: "codex", UpdatedAt: now, ActivityAt: now.Add(-25 * time.Hour)},
		{Key: "editor", Title: "Editor only", Activity: sessions.ActivityNeutral, EditorLive: true, UpdatedAt: now},
	}}})
	view := m.View().Content
	position := 0
	for _, want := range []string{"Working", "Running card", "Needs attention", "Blocked card", "Finished card", "Recent boards", "Recent Board", "Older Board"} {
		offset := strings.Index(view[position:], want)
		if offset < 0 {
			t.Fatalf("dashboard missing or out of order at %q:\n%s", want, view)
		}
		position += offset + len(want)
	}
	for _, hidden := range []string{"Expired card", "Editor only"} {
		if strings.Contains(view, hidden) {
			t.Fatalf("dashboard showed %q:\n%s", hidden, view)
		}
	}
	press(m, tea.KeyPressMsg{Code: 'G', Text: "G"})
	press(m, tea.KeyPressMsg{Code: tea.KeyUp})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.screen != ScreenBoard || m.board == nil || !samePathish(m.board.path, recent) {
		t.Fatalf("Enter did not open the selected recent board: screen=%v message=%q", m.screen, m.message)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyDown})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.screen != ScreenInbox || !strings.Contains(m.message, "Could not open Older Board") {
		t.Fatalf("missing recent board gave screen=%v message=%q", m.screen, m.message)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyTab})
	if view := m.View().Content; !strings.Contains(view, "No filed Inbox cards") || strings.Contains(view, "Recent boards") {
		t.Fatalf("Filed tab = %q", view)
	}
}

func TestInboxDashboardFocusFollowsSessionFromWorkingToAttention(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	m := newLegacyTestModel(t, Options{Now: func() time.Time { return now }})
	m.openInbox()
	m.width, m.height = 32, 14
	running := sessions.SessionView{Key: "a", Title: "Draft plan", AgentLive: true, Activity: sessions.ActivityWorking, ActivityAt: now}
	other := sessions.SessionView{Key: "b", Title: "Review notes", AgentLive: true, Activity: sessions.ActivityNeutral, ActivityAt: now.Add(-time.Minute)}
	m.finishSessionPoll(sessionPollMsg{snapshot: sessions.Snapshot{Sessions: []sessions.SessionView{running, other}}})
	if view := m.View().Content; !strings.Contains(view, "▶ working · Draft plan") || !strings.Contains(view, "active · Review notes") {
		t.Fatalf("expected focused working card and neutral live agent:\n%s", view)
	}
	running.Activity = sessions.ActivityCompleted
	m.finishSessionPoll(sessionPollMsg{snapshot: sessions.Snapshot{Sessions: []sessions.SessionView{running, other}}})
	if view := m.View().Content; !strings.Contains(view, "▶ completed · Draft plan") || !strings.Contains(view, "  active · Review notes") {
		t.Fatalf("expected focus to follow the completed card below the other agent:\n%s", view)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyUp})
	if view := m.View().Content; !strings.Contains(view, "▶ active · Review notes") {
		t.Fatalf("expected Up to return to Working:\n%s", view)
	}
}
