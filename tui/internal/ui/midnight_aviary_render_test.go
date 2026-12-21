package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestMidnightAviaryBoardUsesPaletteAndWordmark(t *testing.T) {
	note := writeNote(t, t.TempDir(), "note.md", "# Focus me\n")
	m := newLegacyTestModel(t, Options{Paths: []string{note}})
	m.color = true
	for _, width := range []int{32, 100} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		view := m.View().Content
		for _, want := range []string{
			"✦ Crow · ",
			"38;2;16;20;38",                  // Night ink
			"48;2;16;20;38",                  // Night band
			"38;2;247;244;255",               // Paper footer text
			"38;2;247;244;255;48;2;32;42;70", // Paper title on Elevated
			"38;2;184;194;224;48;2;32;42;70", // Mist metadata on Elevated
			"48;2;32;42;70",                  // Elevated surface
			"▶ Focus me",
		} {
			if !strings.Contains(view, want) {
				t.Errorf("width %d: view missing %q:\n%s", width, want, view)
			}
		}
		if strings.Contains(view, "48;2;99;230;226") {
			t.Errorf("width %d: selected neutral card still uses the superseded Cyan surface:\n%s", width, view)
		}
		if strings.Count(view, "✦ Crow · ") != 1 {
			t.Errorf("width %d: wordmark prefixed more than once:\n%s", width, view)
		}
		if strings.Contains(view, "48;2;223;234;243") {
			t.Errorf("width %d: selected card retains the old Prism surface:\n%s", width, view)
		}
	}
}

func TestMidnightAviaryNoColorKeepsSymbols(t *testing.T) {
	note := writeNote(t, t.TempDir(), "note.md", "# Focus me\n")
	m := newLegacyTestModel(t, Options{Paths: []string{note}, NoColor: true})
	view := m.View().Content
	if strings.Contains(view, "\x1b") {
		t.Fatalf("no-color view contains ANSI escapes:\n%q", view)
	}
	for _, want := range []string{"✦ Crow · ", "▶ Focus me", "✦ — empty —"} {
		if !strings.Contains(view, want) {
			t.Errorf("no-color view missing %q:\n%s", want, view)
		}
	}
}

func TestMidnightAviaryPaletteAndDialogHeadings(t *testing.T) {
	note := writeNote(t, t.TempDir(), "note.md", "# Focus me\n")
	m := newLegacyTestModel(t, Options{Paths: []string{note}})
	m.color = true
	m.openPalette()
	view := m.View().Content
	for _, want := range []string{"✦ Crow · ", "> "} {
		if !strings.Contains(view, want) {
			t.Errorf("palette view missing %q:\n%s", want, view)
		}
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	press(m, tea.KeyPressMsg{Code: 'm', Text: "m"})
	view = m.View().Content
	if !strings.Contains(view, "✦ Contextual actions") {
		t.Errorf("action menu heading missing symbol:\n%s", view)
	}
}
