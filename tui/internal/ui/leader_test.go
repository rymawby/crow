package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestSpaceLeaderKeepsBoardVisibleAndMovesByKey(t *testing.T) {
	note := writeNote(t, t.TempDir(), "note.md", "# Leader fixture\n")
	m := newLegacyTestModel(t, Options{Paths: []string{note}, NoColor: true})
	before := m.View().Content
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	after := m.View().Content
	if !strings.Contains(after, "Leader fixture") || !strings.Contains(after, "m → +Move") ||
		!strings.Contains(after, "Esc close") {
		t.Fatalf("Space should overlay command groups on the board:\n%s\nBoard before:\n%s", after, before)
	}
	typeText(m, "mb")
	if got := m.focusedCard(); got == nil || got.Status.Label() != "Backlog" {
		t.Fatalf("Space m b did not move the card to Backlog: %+v", got)
	}
	if readFile(t, note) != "# Leader fixture\n" || m.mode != ModeNormal {
		t.Fatal("move rewrote the note or left the popup open")
	}
}

func TestLeaderFitsNarrowTerminalAndBackspaceReturnsToParent(t *testing.T) {
	note := writeNote(t, t.TempDir(), "note.md", "# Leader fixture\n")
	m := newLegacyTestModel(t, Options{Paths: []string{note}, NoColor: true})
	m.Update(tea.WindowSizeMsg{Width: 32, Height: 14})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	typeText(m, "m")
	view := m.View().Content
	if !strings.Contains(view, "Space m") || !strings.Contains(view, "Esc close") || len(strings.Split(view, "\n")) > 14 {
		t.Fatalf("expected the submenu and a visible dismissal hint at 32×14:\n%s", view)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if !strings.Contains(m.View().Content, "m → +Move") {
		t.Fatal("Backspace should return to the root")
	}
	typeText(m, "z")
	if m.mode != ModeNormal || m.focusedCard() == nil {
		t.Fatal("unmatched key should close without changing focus")
	}
}

func TestLeaderSharedInitialFindsColumnsOnLaterPages(t *testing.T) {
	source := "---\nkanban-plugin: board\n---\n## Start\n- [ ] Leader fixture\n## Queue\n"
	for i := 0; i < 7; i++ {
		source += "## Waiting\n"
	}
	source += "## Queue\n"
	board := writeNote(t, t.TempDir(), "board.md", source)
	m := newLegacyTestModel(t, Options{Paths: []string{board}, NoColor: true})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	typeText(m, "mq")
	if view := m.View().Content; !strings.Contains(view, "Choose column") || !strings.Contains(view, "10  Queue") {
		t.Fatalf("expected a shortlist with both Queue columns:\n%s", view)
	}
	typeText(m, "2")
	got := readFile(t, board)
	if !strings.HasSuffix(got, "## Queue\n- [ ] Leader fixture\n") || strings.Count(got, "Leader fixture") != 1 {
		t.Fatalf("shortlist did not move to the second Queue:\n%s", got)
	}
}
