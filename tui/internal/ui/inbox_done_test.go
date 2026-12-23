package ui

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crow/tui/internal/sessions"
)

func TestInboxDashboardHidesSessionsWhoseCardIsDone(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	m := newLegacyTestModel(t, Options{Now: func() time.Time { return now }})
	m.openInbox()
	m.width, m.height = 100, 30
	dir := t.TempDir()
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Active note]]\n\n## Done\n- [ ] [[Finished note]]\n")
	m.finishSessionPoll(sessionPollMsg{snapshot: sessions.Snapshot{Sessions: []sessions.SessionView{
		{Key: "done", Title: "Finished card", CardKey: "board:" + board + "#7", NotePath: filepath.Join(dir, "Finished note.md"), Activity: sessions.ActivityWorking, AgentLive: true, UpdatedAt: now},
		{Key: "active", Title: "Active card", CardKey: "board:" + board + "#3", NotePath: filepath.Join(dir, "Active note.md"), Activity: sessions.ActivityWorking, AgentLive: true, UpdatedAt: now},
	}}})
	view := m.View().Content
	if strings.Contains(view, "Finished card") {
		t.Fatalf("dashboard showed a session whose card is in Done:\n%s", view)
	}
	if !strings.Contains(view, "Active card") {
		t.Fatalf("dashboard hid a session whose card is not in Done:\n%s", view)
	}
}
