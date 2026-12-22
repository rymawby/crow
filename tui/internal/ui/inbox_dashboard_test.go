package ui

import (
	"os"
	"path/filepath"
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
	press(m, tea.KeyPressMsg{Code: tea.KeyLeft})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.screen != ScreenBoard || m.board == nil || !samePathish(m.board.path, recent) {
		t.Fatalf("Enter did not open the selected recent board: screen=%v message=%q", m.screen, m.message)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyRight})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.screen != ScreenInbox || !strings.Contains(m.message, "Could not open Older Board") {
		t.Fatalf("missing recent board gave screen=%v message=%q", m.screen, m.message)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyTab})
	if view := m.View().Content; !strings.Contains(view, "No filed Inbox cards") || strings.Contains(view, "Recent boards") {
		t.Fatalf("Filed tab = %q", view)
	}
}

func TestInboxDashboardGroupsSectionCardsAcrossColumns(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	m := newLegacyTestModel(t, Options{Now: func() time.Time { return now }})
	m.openInbox()
	dir := t.TempDir()
	oldLocation := filepath.Join(dir, "Reference")
	recentLocation := filepath.Join(dir, "Product")
	for _, location := range []string{oldLocation, recentLocation} {
		if err := os.Mkdir(location, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	old := writeNote(t, oldLocation, "Older Board.md", "---\nkanban-plugin: board\n---\n## To do\n")
	recent := writeNote(t, recentLocation, "Recent Board.md", "---\nkanban-plugin: board\n---\n## To do\n")
	m.ws.RecordRecentBoard(old, "Older Board")
	m.ws.RecordRecentBoard(recent, "Recent Board")

	hasLineWith := func(view, first, second string) bool {
		for _, line := range strings.Split(view, "\n") {
			if strings.Contains(line, first) && strings.Contains(line, second) {
				return true
			}
		}
		return false
	}

	m.width, m.height = 100, 30
	wide := m.View().Content
	if !hasLineWith(wide, "Recent Board", "Older Board") {
		t.Fatalf("wide recent boards did not share a grid row:\n%s", wide)
	}
	m.width, m.height = 32, 14
	narrow := m.View().Content
	if hasLineWith(narrow, "Recent Board", "Older Board") {
		t.Fatalf("narrow recent boards shared a line instead of stacking:\n%s", narrow)
	}
	for _, title := range []string{"Recent Board", "Older Board"} {
		if !strings.Contains(narrow, title) {
			t.Fatalf("narrow recent boards omitted %q:\n%s", title, narrow)
		}
	}
	for _, suffix := range []string{"Product", "Reference"} {
		if !strings.Contains(narrow, suffix) {
			t.Fatalf("narrow recent boards lost location suffix %q:\n%s", suffix, narrow)
		}
	}
}

func TestInboxDashboardFocusFollowsSessionFromWorkingToAttention(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	m := newLegacyTestModel(t, Options{Now: func() time.Time { return now }})
	m.openInbox()
	m.width, m.height = 32, 14
	running := sessions.SessionView{Key: "a", Title: "Draft plan", AgentLive: true, Activity: sessions.ActivityWorking, Provider: "codex", Project: "Roadmap", ActivityAt: now}
	other := sessions.SessionView{Key: "b", Title: "Review notes", AgentLive: true, Activity: sessions.ActivityNeutral, ActivityAt: now.Add(-time.Minute)}
	m.finishSessionPoll(sessionPollMsg{snapshot: sessions.Snapshot{Sessions: []sessions.SessionView{running, other}}})
	if view := m.View().Content; !strings.Contains(view, "▶ Draft plan") || !strings.Contains(view, "● working") ||
		!strings.Contains(view, "No project · codex") || strings.Contains(view, "Roadmap") || !strings.Contains(view, "○ active") {
		t.Fatalf("expected focused working card and neutral live agent without stale stored project:\n%s", view)
	}
	running.Activity = sessions.ActivityCompleted
	m.finishSessionPoll(sessionPollMsg{snapshot: sessions.Snapshot{Sessions: []sessions.SessionView{running, other}}})
	if view := m.View().Content; !strings.Contains(view, "▶ Draft plan") || !strings.Contains(view, "✓ completed") ||
		!strings.Contains(view, "○ active") {
		t.Fatalf("expected focus to follow the completed card below the other agent:\n%s", view)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyUp})
	if view := m.View().Content; !strings.Contains(view, "▶ Review notes") || !strings.Contains(view, "○ active") {
		t.Fatalf("expected Up to return to Working:\n%s", view)
	}
}
