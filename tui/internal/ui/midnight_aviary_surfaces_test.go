package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// TestMidnightLeaderPopupUsesCrowHeaderAndVioletBorder pins the leader
// popup's Midnight Aviary treatment: a compact Crow wordmark, the existing
// Leader heading, and a soft-violet rounded outline instead of the old
// neutral border. Item labels and the dismissal hint must survive unchanged.
func TestMidnightLeaderPopupUsesCrowHeaderAndVioletBorder(t *testing.T) {
	note := writeNote(t, t.TempDir(), "note.md", "# Leader fixture\n")
	m := newLegacyTestModel(t, Options{Paths: []string{note}})
	m.color = true
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})

	view := m.View().Content
	if !strings.Contains(view, "✦ Crow · Space  ·  Leader") {
		t.Fatalf("leader popup is missing the Midnight Aviary header:\n%s", view)
	}
	if !strings.Contains(view, "38;2;183;156;255") {
		t.Fatalf("leader popup border is not the soft-violet accent:\n%s", view)
	}
	plain := ansi.Strip(view)
	for _, want := range []string{"✦ Crow · Space  ·  Leader", "Leader", "e → Edit card", "m → +Move", "Esc close"} {
		if !strings.Contains(plain, want) {
			t.Errorf("leader popup lost %q:\n%s", want, plain)
		}
	}
}

// TestMidnightLeaderPopupStaysReadableWithoutColor keeps the same header and
// selection cues when NO_COLOR strips every escape sequence.
func TestMidnightLeaderPopupStaysReadableWithoutColor(t *testing.T) {
	note := writeNote(t, t.TempDir(), "note.md", "# Leader fixture\n")
	m := newLegacyTestModel(t, Options{Paths: []string{note}, NoColor: true})
	m.Update(tea.WindowSizeMsg{Width: 32, Height: 14})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	typeText(m, "m")

	view := m.View().Content
	if strings.Contains(view, "\x1b[") {
		t.Fatalf("NO_COLOR leader popup emitted ANSI styling:\n%q", view)
	}
	for _, want := range []string{"✦ Crow", "Space m  ·  Move", "›", "Esc close"} {
		if !strings.Contains(view, want) {
			t.Errorf("monochrome leader popup is missing %q:\n%s", want, view)
		}
	}
}

// TestMidnightPaneBandsNameTheirSurface keeps agent and script pane bands at
// their exact widths while naming the pane kind with a compact symbol, so
// focus and identity survive monochrome output.
func TestMidnightPaneBandsNameTheirSurface(t *testing.T) {
	note := writeNote(t, t.TempDir(), "note.md", "# Pane fixture\n")
	m := newLegacyTestModel(t, Options{Paths: []string{note}})
	m.color = true

	terminal := m.agentPaneBand(" TERMINAL", 20, true)
	editor := m.agentPaneBand(" EDITOR", 20, false)
	for _, band := range []string{terminal, editor} {
		if got := ansi.StringWidth(band); got != 20 {
			t.Errorf("agent pane band width = %d, want 20: %q", got, band)
		}
		if !strings.Contains(band, "\x1b[") {
			t.Errorf("agent pane band is unstyled with color enabled: %q", band)
		}
	}
	if !strings.Contains(terminal, "▸ TERMINAL") || !strings.Contains(editor, "✎ EDITOR") {
		t.Fatalf("agent pane bands do not name their surface: %q %q", terminal, editor)
	}

	scriptTerminal := m.scriptPaneBand(" TERMINAL", 20, true)
	scriptEditor := m.scriptPaneBand(" EDITOR", 20, false)
	if got := ansi.StringWidth(scriptTerminal); got != 20 {
		t.Errorf("script terminal band width = %d, want 20: %q", got, scriptTerminal)
	}
	if got := ansi.StringWidth(scriptEditor); got != 20 {
		t.Errorf("script editor band width = %d, want 20: %q", got, scriptEditor)
	}
	if !strings.Contains(scriptTerminal, "▸ TERMINAL") || !strings.Contains(scriptEditor, "✎ EDITOR") {
		t.Fatalf("script pane bands do not name their surface: %q %q", scriptTerminal, scriptEditor)
	}

	m.color = false
	plain := m.agentPaneBand(" TERMINAL", 20, true)
	if strings.Contains(plain, "\x1b[") || ansi.StringWidth(plain) != 20 {
		t.Fatalf("monochrome agent pane band changed shape: %q", plain)
	}
}
