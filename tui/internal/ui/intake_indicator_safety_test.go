package ui

import (
	"path/filepath"
	"testing"

	"crow/tui/internal/sessions"
)

func TestLinkedCardIndicatorDoesNotFollowStaleBoardLine(t *testing.T) {
	dir := t.TempDir()
	note := filepath.Join(dir, "actual.md")
	other := filepath.Join(dir, "other.md")
	m := &Model{sessionSnapshot: &sessions.Snapshot{Sessions: []sessions.SessionView{{
		Key: sessions.NoteKey(note), NotePath: note, CardKey: "board:/tmp/board.md#7",
		Activity: sessions.ActivityWorking, AgentLive: true,
	}}}}
	if got := m.hostAgentIndicator(other, "board:/tmp/board.md#7"); got != "" {
		t.Fatalf("unrelated linked note inherited stale card activity: %q", got)
	}
	if got := m.hostAgentIndicator(note, "board:/tmp/board.md#9"); got == "" {
		t.Fatal("the actual linked note lost its activity after line shift")
	}
}
