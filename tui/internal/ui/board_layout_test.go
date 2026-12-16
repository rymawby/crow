package ui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/mattn/go-runewidth"
)

func writeColumnsBoard(t *testing.T, columns int) string {
	t.Helper()
	var builder strings.Builder
	builder.WriteString("---\nkanban-plugin: board\n---\n")
	for index := 1; index <= columns; index++ {
		fmt.Fprintf(&builder, "## Lane %02d\n- [ ] Card %02d\n", index, index)
	}
	return writeNote(t, t.TempDir(), "Many.md", builder.String())
}

func TestStandaloneBoardUsesActualWidthForVisibleColumnCount(t *testing.T) {
	board := writeColumnsBoard(t, 10)
	m := newTestModel(t, Options{Paths: []string{board}})
	if m.screen != ScreenBoard || m.board == nil {
		t.Fatalf("board did not open: screen=%v board=%#v", m.screen, m.board)
	}
	cases := []struct {
		width int
		want  int
	}{
		{width: 32, want: 1},
		{width: 46, want: 2},
		{width: 60, want: 2},
		{width: 120, want: 5},
		{width: 160, want: 6},
		{width: 200, want: 8},
		{width: 240, want: 10},
		{width: 320, want: 10},
	}
	for _, tc := range cases {
		m.Update(tea.WindowSizeMsg{Width: tc.width, Height: 30})
		if got := m.visibleColumnCount(); got != tc.want {
			t.Errorf("width %d: visibleColumnCount = %d, want %d", tc.width, got, tc.want)
		}
	}
}

func TestStandaloneBoardAllColumnsFitDistributesFullWidthBeyond44(t *testing.T) {
	board := writeColumnsBoard(t, 3)
	m := newTestModel(t, Options{Paths: []string{board}})
	m.Update(tea.WindowSizeMsg{Width: 180, Height: 30})
	if got := m.visibleColumnCount(); got != 3 {
		t.Fatalf("visibleColumnCount = %d, want all 3", got)
	}
	if got := m.columnWidth(); got <= 44 {
		t.Fatalf("columnWidth = %d, want full-width distribution beyond the old 44-cell cap", got)
	}
	lines := strings.Split(m.View().Content, "\n")
	for _, line := range lines {
		if strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "● ") || strings.HasPrefix(line, "▶ ") {
			if got := runewidth.StringWidth(line); got != 180 {
				t.Fatalf("board line width = %d, want 180 for %q", got, line)
			}
		}
	}
}

func TestStandaloneBoardPreservesFocusedColumnAndNavigationAcrossResize(t *testing.T) {
	board := writeColumnsBoard(t, 10)
	m := newTestModel(t, Options{Paths: []string{board}})
	m.Update(tea.WindowSizeMsg{Width: 240, Height: 30})
	view := m.View().Content
	for index := 1; index <= 10; index++ {
		if !strings.Contains(view, fmt.Sprintf("Lane %02d", index)) {
			t.Fatalf("wide board did not show Lane %02d:\n%s", index, view)
		}
	}
	for i := 0; i < 7; i++ {
		press(m, tea.KeyPressMsg{Code: tea.KeyRight})
	}
	if m.board.selection.Col != 7 {
		t.Fatalf("selection = %d, want 7", m.board.selection.Col)
	}
	m.Update(tea.WindowSizeMsg{Width: 32, Height: 20})
	if m.board.selection.Col != 7 {
		t.Fatalf("narrow resize selection = %d, want 7 preserved", m.board.selection.Col)
	}
	narrow := m.View().Content
	if !strings.Contains(narrow, "Lane 08") {
		t.Fatalf("narrow resize did not keep the focused column visible:\n%s", narrow)
	}
	if strings.Contains(narrow, "Lane 01") {
		t.Fatalf("narrow resize rendered offscreen columns:\n%s", narrow)
	}
	if got := m.visibleColumnCount(); got != 1 {
		t.Fatalf("narrow visible columns = %d, want 1", got)
	}
	// Horizontal navigation still moves and follows focus.
	press(m, tea.KeyPressMsg{Code: tea.KeyLeft})
	if m.board.selection.Col != 6 || !strings.Contains(m.View().Content, "Lane 07") {
		t.Fatalf("left navigation after resize: selection=%d view=\n%s", m.board.selection.Col, m.View().Content)
	}
	m.Update(tea.WindowSizeMsg{Width: 240, Height: 30})
	if m.board.selection.Col != 6 {
		t.Fatalf("wide resize selection = %d, want 6", m.board.selection.Col)
	}
	wide := m.View().Content
	for index := 1; index <= 10; index++ {
		if !strings.Contains(wide, fmt.Sprintf("Lane %02d", index)) {
			t.Fatalf("resize back to wide lost Lane %02d:\n%s", index, wide)
		}
	}
}

func TestStandaloneBoardHandlesZeroAndOneColumnLayouts(t *testing.T) {
	empty := writeNote(t, t.TempDir(), "Empty.md", "---\nkanban-plugin: board\n---\n")
	zero := newTestModel(t, Options{Paths: []string{empty}})
	if zero.screen != ScreenBoard {
		t.Fatalf("zero-column board screen = %v", zero.screen)
	}
	zero.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	if got := zero.visibleColumnCount(); got != 0 {
		t.Errorf("zero-column visible count = %d, want 0", got)
	}
	_ = zero.View()
	press(zero, tea.KeyPressMsg{Code: tea.KeyRight})
	press(zero, tea.KeyPressMsg{Code: tea.KeyEnter})
	if zero.mode != ModeNormal {
		t.Errorf("zero-column navigation changed mode to %v", zero.mode)
	}

	one := writeColumnsBoard(t, 1)
	single := newTestModel(t, Options{Paths: []string{one}})
	single.Update(tea.WindowSizeMsg{Width: 160, Height: 24})
	if got := single.visibleColumnCount(); got != 1 {
		t.Fatalf("one-column visible count = %d, want 1", got)
	}
	if got := single.columnWidth(); got != 160 {
		t.Fatalf("one-column width = %d, want 160 available cells", got)
	}
	for _, line := range strings.Split(single.View().Content, "\n") {
		if line == "" {
			continue
		}
		if got := runewidth.StringWidth(line); got > 160 {
			t.Fatalf("one-column line exceeded terminal width: %d > 160 for %q", got, line)
		}
	}
}

func TestStandaloneBoardWideCharactersStayInsideLaneAndWidgetBoundaries(t *testing.T) {
	board := writeNote(t, t.TempDir(), "Wide.md", "---\nkanban-plugin: board\n---\n## 幅広タイトル一\n- [ ] 界界界界界界界界界界界界界界界界界界界\n## Second\n- [ ] 🚀 rocket card with wide glyphs\n")
	m := newTestModel(t, Options{Paths: []string{board}})
	const width = 81
	m.Update(tea.WindowSizeMsg{Width: width, Height: 20})
	if got := m.visibleColumnCount(); got != 2 {
		t.Fatalf("visible columns = %d, want 2", got)
	}
	view := m.View().Content
	for _, line := range strings.Split(view, "\n") {
		if line == "" {
			continue
		}
		if got := runewidth.StringWidth(line); got > width {
			t.Fatalf("rendered line exceeded terminal width %d: %d %q", width, got, line)
		}
	}
	// Available 81 cells with a 2-cell gap: 79 split as 40 + 39.
	header := ""
	for _, line := range strings.Split(view, "\n") {
		if strings.Contains(line, "Second") && strings.Contains(line, "幅広") {
			header = line
			break
		}
	}
	if header == "" {
		t.Fatalf("wide-character headers were not rendered side by side:\n%s", view)
	}
	if got := runewidth.StringWidth(header); got != width {
		t.Fatalf("board header width = %d, want %d for %q", got, width, header)
	}
	secondIndex := strings.Index(header, "Second")
	if secondIndex < 0 {
		t.Fatalf("second header missing: %q", header)
	}
	// Lane one is 40 cells, the gap is 2 and the second lane header's marker
	// (two spaces) plus its leading header space occupy another 3 cells.
	prefixWidth := runewidth.StringWidth(header[:secondIndex])
	if prefixWidth != 45 {
		t.Fatalf("second lane text starts at display column %d, want lane 40 + gap 2 + 3 header cells = 45: %q", prefixWidth, header)
	}
	// A wide-character card must stay inside lane one; lane two's card starts
	// after lane one (40) + gap (2) + its own leading band/marker (3). The
	// checkbox prefix was removed from card titles, so no extra cells apply.
	cardLine := ""
	for _, line := range strings.Split(view, "\n") {
		if strings.Contains(line, "界") && strings.Contains(line, "🚀") {
			cardLine = line
			break
		}
	}
	if cardLine == "" {
		t.Fatalf("wide-character cards were not rendered side by side:\n%s", view)
	}
	if got := runewidth.StringWidth(cardLine); got != width {
		t.Fatalf("wide-character card line width = %d, want %d for %q", got, width, cardLine)
	}
	rocketIndex := strings.Index(cardLine, "🚀")
	if got := runewidth.StringWidth(cardLine[:rocketIndex]); got != 45 {
		t.Fatalf("second card starts at display column %d, want 40 + 2 + 3 = 45: %q", got, cardLine)
	}
}
