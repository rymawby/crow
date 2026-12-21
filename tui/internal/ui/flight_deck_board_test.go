package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	flightNightFg  = "38;2;16;20;38"
	flightElevBg   = "48;2;32;42;70"
	flightPaperFg  = "38;2;247;244;255"
	flightMistFg   = "38;2;184;194;224"
	flightCyanBg   = "48;2;99;230;226"
	flightMintBg   = "48;2;169;229;187"
	flightMistBg   = "48;2;184;194;224"
	flightSkyBg    = "48;2;142;184;255"
	flightVioletBg = "48;2;183;156;255"
	flightMangoBg  = "48;2;255;209;102"
)

type flightSegment struct {
	style string
	text  string
}

// flightSegments splits a rendered row into its SGR-styled text runs so tests
// can inspect the style of one lane or card even when lanes share a row.
func flightSegments(line string) []flightSegment {
	var segments []flightSegment
	style := ""
	rest := line
	for rest != "" {
		if strings.HasPrefix(rest, "\x1b[") {
			end := strings.IndexByte(rest, 'm')
			if end < 0 {
				break
			}
			code := rest[2:end]
			rest = rest[end+1:]
			if code == "" || code == "0" {
				style = ""
			} else {
				style = code
			}
			continue
		}
		next := strings.Index(rest, "\x1b[")
		if next < 0 {
			segments = append(segments, flightSegment{style, rest})
			break
		}
		if next > 0 {
			segments = append(segments, flightSegment{style, rest[:next]})
		}
		rest = rest[next:]
	}
	return segments
}

func flightDeckBoard(t *testing.T, columns string) string {
	t.Helper()
	return writeNote(t, t.TempDir(), "Deck.md", "---\nkanban-plugin: board\n---\n"+columns)
}

func flightLineContaining(t *testing.T, view, needle string) string {
	t.Helper()
	for _, line := range strings.Split(view, "\n") {
		if strings.Contains(ansi.Strip(line), needle) {
			return line
		}
	}
	t.Fatalf("no rendered line contained %q:\n%s", needle, ansi.Strip(view))
	return ""
}

func flightStyleContaining(t *testing.T, line, needle string) string {
	t.Helper()
	for _, segment := range flightSegments(line) {
		if strings.Contains(segment.text, needle) {
			return segment.style
		}
	}
	t.Fatalf("no styled segment contained %q in %q", needle, line)
	return ""
}

func flightBackgroundOf(t *testing.T, style string) string {
	t.Helper()
	index := strings.Index(style, "48;2;")
	if index < 0 {
		t.Fatalf("style has no truecolor background: %q", style)
	}
	end := index + len("48;2;000;000;000")
	if end > len(style) {
		end = len(style)
	}
	return style[index:end]
}

func TestFlightDeckBoardLaneHeadingsUseDistinctBrightBandsWithNightInk(t *testing.T) {
	board := flightDeckBoard(t, "## To do\n- [ ] First card\n## Doing\n- [ ] Second card\n## Review\n- [ ] Third card\n")
	m := newTestModel(t, Options{Paths: []string{board}})
	m.color = true
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	view := m.View().Content

	headers := []string{"To do (1)", "Doing (1)", "Review (1)"}
	seen := map[string]string{}
	for _, headerText := range headers {
		line := flightLineContaining(t, view, headerText)
		if got := ansi.StringWidth(line); got != 120 {
			t.Errorf("lane header row %q width = %d, want 120: %q", headerText, got, line)
		}
		style := flightStyleContaining(t, line, headerText)
		if !strings.Contains(style, flightNightFg) {
			t.Errorf("lane header %q lacks Night text on its bright band: style=%q line=%q", headerText, style, line)
		}
		background := flightBackgroundOf(t, style)
		if background == flightElevBg {
			t.Errorf("lane header %q still shares the quiet card surface %q: style=%q", headerText, flightElevBg, style)
		}
		if previous, ok := seen[background]; ok {
			t.Errorf("lane headings %q and %q share background %q instead of distinct accents", previous, headerText, background)
		}
		seen[background] = headerText
	}
	// The first lane is focused, so it keeps its own Sky accent with an explicit
	// marker instead of merging into the selected card's status surface.
	activeRow := flightLineContaining(t, view, "To do (1)")
	if got := flightBackgroundOf(t, flightStyleContaining(t, activeRow, "To do (1)")); got != flightSkyBg {
		t.Errorf("active lane background = %q, want Sky %q", got, flightSkyBg)
	}
	if !strings.Contains(activeRow, "● To do (1)") {
		t.Errorf("active lane lost its explicit ● marker: %q", activeRow)
	}
	// The next lane uses its own position accent rather than repeating cyan.
	if got := flightBackgroundOf(t, flightStyleContaining(t, activeRow, "Doing (1)")); got != flightVioletBg {
		t.Errorf("second lane background = %q, want violet %q", got, flightVioletBg)
	}
}

func TestFlightDeckBoardCardsUseQuietSurfacesSeparateFromLaneHeadings(t *testing.T) {
	board := flightDeckBoard(t, "## Todo\n- [ ] Alpha card\n  alpha detail\n## Later\n- [ ] Beta card\n  beta detail one\n  beta detail two\n")
	m := newTestModel(t, Options{Paths: []string{board}})
	m.color = true
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	view := m.View().Content

	// A selected neutral card keeps the quiet Paper-on-Elevated status
	// surface; the explicit marker carries selection instead of Cyan.
	selectedLine := flightLineContaining(t, view, "▶ Alpha card")
	selectedStyle := flightStyleContaining(t, selectedLine, "▶ Alpha card")
	if !strings.Contains(selectedStyle, flightElevBg) || !strings.Contains(selectedStyle, flightPaperFg) {
		t.Errorf("selected neutral card is not Paper on Elevated: style=%q", selectedStyle)
	}
	if strings.Contains(selectedStyle, flightCyanBg) {
		t.Errorf("selected neutral card still uses the superseded Cyan selection surface: style=%q", selectedStyle)
	}
	selectedMetaStyle := flightStyleContaining(t, flightLineContaining(t, view, "alpha detail"), "alpha detail")
	if !strings.Contains(selectedMetaStyle, flightElevBg) || !strings.Contains(selectedMetaStyle, flightMistFg) {
		t.Errorf("selected neutral card metadata is not Mist on Elevated: style=%q", selectedMetaStyle)
	}

	// The lane heading, unselected card title and card metadata each read as a
	// different layer.
	headingStyle := flightStyleContaining(t, flightLineContaining(t, view, "Later (1)"), "Later (1)")
	titleLine := flightLineContaining(t, view, "Beta card")
	titleStyle := flightStyleContaining(t, titleLine, "Beta card")
	if !strings.Contains(titleStyle, flightElevBg) || !strings.Contains(titleStyle, flightPaperFg) {
		t.Errorf("unselected card title is not Paper on Elevated: style=%q", titleStyle)
	}
	if strings.Contains(titleStyle, flightMistFg) {
		t.Errorf("unselected card title should be Paper, not muted Mist: style=%q", titleStyle)
	}
	if strings.Contains(headingStyle, flightElevBg) {
		t.Errorf("lane heading still matches card surface %q: style=%q", flightElevBg, headingStyle)
	}
	metaLine := flightLineContaining(t, view, "2 detail line(s)")
	metaStyle := flightStyleContaining(t, metaLine, "2 detail line(s)")
	if !strings.Contains(metaStyle, flightElevBg) || !strings.Contains(metaStyle, flightMistFg) {
		t.Errorf("unselected card metadata is not Mist on Elevated: style=%q", metaStyle)
	}
	if strings.Contains(metaStyle, flightPaperFg) {
		t.Errorf("unselected card metadata should be muted Mist, not Paper: style=%q", metaStyle)
	}
}

func TestFlightDeckBoardDuplicateHeadingsKeepIndependentAccents(t *testing.T) {
	board := flightDeckBoard(t, "## Todo\n- [ ] Alpha\n## Done\n- [ ] One\n## Done\n- [ ] Two\n## Archive\n- [ ] Old\n")
	m := newTestModel(t, Options{Paths: []string{board}})
	m.color = true
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	view := m.View().Content

	headerLine := flightLineContaining(t, view, "Done · 1 (1)")
	firstStyle := flightStyleContaining(t, headerLine, "Done · 1 (1)")
	secondStyle := flightStyleContaining(t, headerLine, "Done · 2 (1)")
	firstBg := flightBackgroundOf(t, firstStyle)
	secondBg := flightBackgroundOf(t, secondStyle)
	if firstBg == secondBg {
		t.Errorf("duplicate Done headings share accent %q; want independent position accents", firstBg)
	}
	for _, style := range []string{firstStyle, secondStyle} {
		if !strings.Contains(style, flightNightFg) {
			t.Errorf("duplicate heading lacks Night band text: style=%q", style)
		}
		if strings.Contains(style, flightMintBg) {
			t.Errorf("duplicate Done headings should use independent position accents instead of semantic Mint: style=%q", style)
		}
	}
	// A unique Archive heading gets the quiet Mist band with Night ink.
	archiveStyle := flightStyleContaining(t, headerLine, "Archive (1)")
	if got := flightBackgroundOf(t, archiveStyle); got != flightMistBg {
		t.Errorf("unique Archive heading background = %q, want Mist %q", got, flightMistBg)
	}
	if !strings.Contains(archiveStyle, flightNightFg) {
		t.Errorf("Archive band lacks Night text: style=%q", archiveStyle)
	}

	// Moving focus to the first duplicate lane leaves the first lane on its
	// own position accent and keeps the second duplicate independent.
	press(m, tea.KeyPressMsg{Code: tea.KeyRight})
	moved := m.View().Content
	movedRow := flightLineContaining(t, moved, "Done · 1 (1)")
	if got := flightBackgroundOf(t, flightStyleContaining(t, movedRow, "Todo (1)")); got != flightSkyBg {
		t.Errorf("inactive first lane background = %q, want Sky %q", got, flightSkyBg)
	}
	if got := flightBackgroundOf(t, flightStyleContaining(t, movedRow, "Done · 1 (1)")); got != flightVioletBg {
		t.Errorf("focused duplicate lane background = %q, want violet %q", got, flightVioletBg)
	}
	if got := flightBackgroundOf(t, flightStyleContaining(t, movedRow, "Done · 2 (1)")); got != flightMangoBg {
		t.Errorf("second duplicate lane background = %q, want mango %q", got, flightMangoBg)
	}
}

func TestFlightDeckBoardUniqueDoneAndArchiveUseMintAndMist(t *testing.T) {
	board := flightDeckBoard(t, "## Todo\n- [ ] Alpha\n## Done\n- [ ] Finished\n## Archive\n- [ ] Filed\n")
	m := newTestModel(t, Options{Paths: []string{board}})
	m.color = true
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	view := m.View().Content

	headerLine := flightLineContaining(t, view, "Todo (1)")
	todoStyle := flightStyleContaining(t, headerLine, "Todo (1)")
	doneStyle := flightStyleContaining(t, headerLine, "Done (1)")
	archiveStyle := flightStyleContaining(t, headerLine, "Archive (1)")
	if got := flightBackgroundOf(t, todoStyle); got != flightSkyBg {
		t.Errorf("active Todo background = %q, want Sky %q", got, flightSkyBg)
	}
	if got := flightBackgroundOf(t, doneStyle); got != flightMintBg {
		t.Errorf("Done background = %q, want Mint %q", got, flightMintBg)
	}
	if got := flightBackgroundOf(t, archiveStyle); got != flightMistBg {
		t.Errorf("Archive background = %q, want Mist %q", got, flightMistBg)
	}
	for _, style := range []string{doneStyle, archiveStyle} {
		if !strings.Contains(style, flightNightFg) {
			t.Errorf("semantic lane band lacks Night text: style=%q", style)
		}
	}
}

func TestFlightDeckBoardNoColorPreservesTextAndMarkers(t *testing.T) {
	board := flightDeckBoard(t, "## Todo\n- [ ] Alpha card\n  alpha detail\n## Doing\n- [ ] Beta card\n  beta detail\n")
	m := newTestModel(t, Options{Paths: []string{board}})
	if m.color {
		t.Fatal("test model should start without color")
	}
	for _, width := range []int{32, 120} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		view := m.View().Content
		if strings.Contains(view, "\x1b") {
			t.Errorf("width %d: NO_COLOR board contains ANSI escapes: %q", width, view)
		}
		wants := []string{"● Todo (1)", "▶ Alpha card", "alpha detail", "1 detail line(s)"}
		if width == 120 {
			wants = append(wants, "Doing (1)", "Beta card")
		}
		for _, want := range wants {
			if !strings.Contains(view, want) {
				t.Errorf("width %d: NO_COLOR board missing %q:\n%s", width, want, view)
			}
		}
		for _, line := range strings.Split(view, "\n") {
			if got := ansi.StringWidth(line); got > width {
				t.Errorf("width %d: NO_COLOR line width = %d > %d: %q", width, got, width, line)
			}
		}
	}
}

func TestFlightDeckBoardFitsWidthsAndPreservesRowCounts(t *testing.T) {
	board := flightDeckBoard(t, "## Todo\n- [ ] Alpha\n  detail one\n- [ ] Beta\n  detail two\n- [ ] Gamma\n  detail three\n## Doing\n- [ ] Delta\n")
	m := newTestModel(t, Options{Paths: []string{board}})
	m.color = true
	for _, width := range []int{32, 120} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
		view := m.View().Content
		lines := strings.Split(view, "\n")
		if len(lines) > 30 {
			t.Errorf("width %d: rendered %d lines, want at most 30", width, len(lines))
		}
		for _, line := range lines {
			if got := ansi.StringWidth(line); got > width {
				t.Errorf("width %d: line width %d > %d: %q", width, got, width, ansi.Strip(line))
			}
		}
		headerLine := flightLineContaining(t, view, "Todo (3)")
		if got := ansi.StringWidth(headerLine); got != width {
			t.Errorf("width %d: lane header width = %d, want %d", width, got, width)
		}
		if width == 120 {
			if !strings.Contains(ansi.Strip(headerLine), "Doing (1)") {
				t.Errorf("width 120: second lane was not rendered beside the first: %q", headerLine)
			}
			if got := ansi.StringWidth(headerLine); got != 120 {
				t.Errorf("width 120: two-lane header width = %d, want 120", got)
			}
			// Three cards per lane keep the existing 3-line card content plus
			// one blank separator row, so all three stay visible at height 30.
			for _, title := range []string{"Alpha", "Beta", "Gamma", "Delta"} {
				line := flightLineContaining(t, view, title)
				if got := ansi.StringWidth(line); got != 120 {
					t.Errorf("width 120: card row %q width = %d, want 120", title, got)
				}
			}
		} else {
			// At 32 cells only the focused lane is visible and its card titles
			// fit without leaking into neighboring cells.
			if strings.Contains(ansi.Strip(view), "Delta") {
				t.Errorf("width 32: offscreen lane leaked into the narrow view:\n%s", ansi.Strip(view))
			}
			_ = flightLineContaining(t, view, "Alpha")
		}
	}
}

func TestFlightDeckWorkspaceLanesUseAccentBandsAndMutedCardBodies(t *testing.T) {
	dir := t.TempDir()
	notes := []string{
		writeNote(t, dir, "triage.md", "---\nstatus: triage\n---\n# Triage card\n"),
		writeNote(t, dir, "backlog.md", "---\nstatus: backlog\n---\n# Backlog card\n"),
		writeNote(t, dir, "work.md", "---\nstatus: work\n---\n# Work card\n"),
		writeNote(t, dir, "done.md", "---\nstatus: done\n---\n# Done card\n"),
		writeNote(t, dir, "archive.md", "---\nstatus: archive\n---\n# Archive card\n"),
	}
	m := newLegacyTestModel(t, Options{Paths: notes})
	m.color = true
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	view := m.View().Content

	headerLine := flightLineContaining(t, view, "Triage (1)")
	headings := []string{"Triage (1)", "Backlog (1)", "Work (1)", "Done (1)", "Archive (1)"}
	wantBackgrounds := map[string]string{
		"Triage (1)":  flightSkyBg,
		"Backlog (1)": flightVioletBg,
		"Work (1)":    flightMangoBg,
		"Done (1)":    flightMintBg,
		"Archive (1)": flightMistBg,
	}
	seen := map[string]string{}
	for _, heading := range headings {
		style := flightStyleContaining(t, headerLine, heading)
		if !strings.Contains(style, flightNightFg) {
			t.Errorf("workspace lane %q lacks Night band text: style=%q", heading, style)
		}
		background := flightBackgroundOf(t, style)
		if want := wantBackgrounds[heading]; background != want {
			t.Errorf("workspace lane %q background = %q, want %q", heading, background, want)
		}
		if background == flightElevBg {
			t.Errorf("workspace lane %q shares card surface %q", heading, flightElevBg)
		}
		if previous, ok := seen[background]; ok {
			t.Errorf("workspace lanes %q and %q share background %q", previous, heading, background)
		}
		seen[background] = heading
	}

	// Both selected and unselected workspace cards keep the quiet
	// Paper/Mist-on-Elevated neutral status surface; selection is the marker.
	titleLine := flightLineContaining(t, view, "Backlog card")
	if strings.Contains(ansi.Strip(titleLine), "▶ Backlog card") {
		t.Fatalf("expected Backlog card to be unselected: %q", titleLine)
	}
	titleStyle := flightStyleContaining(t, titleLine, "Backlog card")
	if !strings.Contains(titleStyle, flightElevBg) || !strings.Contains(titleStyle, flightPaperFg) {
		t.Errorf("unselected workspace card title is not Paper on Elevated: style=%q", titleStyle)
	}
	// Card metadata is the third line of each card block, directly beneath
	// the preview row that follows the title row.
	lines := strings.Split(view, "\n")
	metaRow := ""
	for index := range lines {
		if strings.Contains(ansi.Strip(lines[index]), "Backlog card") && index+2 < len(lines) {
			metaRow = lines[index+2]
			break
		}
	}
	if metaRow == "" {
		t.Fatalf("could not locate workspace card metadata row:\n%s", ansi.Strip(view))
	}
	var metaStyles []string
	for _, segment := range flightSegments(metaRow) {
		if strings.Contains(segment.text, "markdown") {
			metaStyles = append(metaStyles, segment.style)
		}
	}
	if len(metaStyles) != len(notes) {
		t.Fatalf("metadata row exposed %d card metadata segments, want %d: %q", len(metaStyles), len(notes), metaRow)
	}
	quietMeta := 0
	for _, style := range metaStyles {
		if strings.Contains(style, flightCyanBg) {
			t.Errorf("neutral workspace card metadata still uses the superseded Cyan surface: style=%q", style)
			continue
		}
		if !strings.Contains(style, flightElevBg) || !strings.Contains(style, flightMistFg) {
			t.Errorf("neutral workspace card metadata is not Mist on Elevated: style=%q", style)
			continue
		}
		if strings.Contains(style, flightPaperFg) {
			t.Errorf("workspace card metadata should be muted Mist, not Paper: style=%q", style)
		}
		quietMeta++
	}
	if quietMeta != len(notes) {
		t.Errorf("quiet metadata segments = %d, want %d", quietMeta, len(notes))
	}
	selectedTitle := flightStyleContaining(t, flightLineContaining(t, view, "▶ Triage card"), "▶ Triage card")
	if !strings.Contains(selectedTitle, flightElevBg) || !strings.Contains(selectedTitle, flightPaperFg) {
		t.Errorf("selected neutral workspace card is not Paper on Elevated: style=%q", selectedTitle)
	}
	if strings.Contains(selectedTitle, flightCyanBg) {
		t.Errorf("selected neutral workspace card still uses the superseded Cyan surface: style=%q", selectedTitle)
	}
}
