package ui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"crow/tui/internal/sessions"
)

func aviaryFixture(t *testing.T) *Model {
	t.Helper()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	m := newLegacyTestModel(t, Options{Now: func() time.Time { return now }})
	m.openInbox()
	m.width, m.height = 100, 30
	press(m, tea.KeyPressMsg{Code: 'n', Text: "n"})
	typeText(m, "Launch plan 🚀 "+strings.Repeat("wide ", 20)+"TAILMARKER")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})

	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Wide Board.md", "---\nkanban-plugin: board\n---\n## To do\n")
	m.ws.RecordRecentBoard(boardPath, "Wide Board")
	m.finishSessionPoll(sessionPollMsg{snapshot: sessions.Snapshot{Sessions: []sessions.SessionView{
		{Key: "working", Title: "Running card", Activity: sessions.ActivityWorking, AgentLive: true, Provider: "codex", UpdatedAt: now},
		{Key: "blocked", Title: "Blocked card", Activity: sessions.ActivityCompleted, Provider: "codex", UpdatedAt: now.Add(-time.Hour)},
	}}})
	return m
}

func TestInboxMidnightAviaryPaletteAndSymbols(t *testing.T) {
	m := aviaryFixture(t)
	m.color = true
	raw := m.View().Content
	plain := ansi.Strip(raw)

	for _, want := range []string{
		"Crow · Inbox · Active",
		"● Captures",
		"◆ Working",
		"! Needs attention",
		"▤ Recent boards",
		"▶ Launch plan",
		"● working",
		"✓ completed",
		"Wide Board",
	} {
		if !strings.Contains(plain, want) {
			t.Fatalf("Midnight Aviary Inbox missing %q:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "TAILMARKER") {
		t.Fatalf("long title was not truncated:\n%s", plain)
	}

	for name, sequence := range map[string]string{
		"Cyan":     "48;2;99;230;226",
		"Elevated": "48;2;32;42;70",
		"Night":    "38;2;16;20;38",
		"Paper":    "38;2;247;244;255",
		"Mist":     "38;2;184;194;224",
		"Violet":   "48;2;183;156;255",
		"Coral":    "48;2;255;143;163",
		"Mango":    "48;2;255;209;102",
	} {
		if !strings.Contains(raw, sequence) {
			t.Fatalf("Midnight Aviary Inbox missing %s palette sequence %q", name, sequence)
		}
	}

	for _, line := range strings.Split(raw, "\n") {
		if strings.Contains(ansi.Strip(line), "▶ Launch plan") && ansi.StringWidth(line) != 100 {
			t.Fatalf("selected card line width = %d, want 100: %q", ansi.StringWidth(line), line)
		}
	}

	m.width, m.height = 32, 14
	narrow := m.View().Content
	for _, line := range strings.Split(narrow, "\n") {
		if width := ansi.StringWidth(line); width > 32 {
			t.Fatalf("narrow Inbox line width = %d > 32: %q", width, ansi.Strip(line))
		}
	}
}

func TestInboxAttentionMarkerUsesHighContrastNightOnMango(t *testing.T) {
	m := Model{color: true}
	marker := m.paint(aviaryAttentionMark, "!")
	for _, want := range []string{"38;2;16;20;38", "48;2;255;209;102"} {
		if !strings.Contains(marker, want) {
			t.Fatalf("attention marker lacks high-contrast Night-on-Mango sequence %q: %q", want, marker)
		}
	}
}

func TestInboxMidnightAviaryMonochromeAndEmptyCopy(t *testing.T) {
	m := aviaryFixture(t)
	m.color = false
	plain := m.View().Content
	if strings.Contains(plain, "\x1b") {
		t.Fatalf("monochrome Inbox emitted ANSI:\n%q", plain)
	}
	for _, want := range []string{"▶ Launch plan", "● working", "✓ completed", "! Needs attention"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("monochrome Inbox missing %q:\n%s", want, plain)
		}
	}

	empty := newLegacyTestModel(t, Options{})
	empty.openInbox()
	empty.width, empty.height = 100, 30
	view := empty.View().Content
	if strings.Contains(view, "\x1b") {
		t.Fatalf("monochrome empty Inbox emitted ANSI:\n%q", view)
	}
	for _, want := range []string{
		"No active Inbox cards.",
		"Working · No active agents",
		"Needs attention · No sessions to review",
		"Recent boards · No recent boards",
		"Press n to add one",
		"Press b to find or open a board",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("empty Inbox missing %q:\n%s", want, view)
		}
	}
}
