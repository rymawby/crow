package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"crow/tui/internal/workspace"
)

func flightBoardJumpWorkspace(t *testing.T, home string) (string, string, string) {
	t.Helper()
	dir := t.TempDir()
	board := writeNote(t, filepath.Join(home, "Projects", "tiny-tools", "crow"), "Crow Kanban.md",
		"---\nkanban-plugin: board\n---\n## To do\n- [ ] One\n")
	missing := filepath.Join(home, "Projects", "tiny-tools", "crow", "Missing Board.md")
	ws := workspace.New()
	ws.RecordRecentBoard(missing, "Missing Board")
	ws.RecordRecentBoard(board, "Crow Kanban")
	workspacePath := filepath.Join(dir, "workspace.json")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	return workspacePath, board, missing
}

func TestFlightDeckBoardJumpRowsShowIconKindRecentReasonAndShortPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	workspacePath, _, _ := flightBoardJumpWorkspace(t, home)
	m := newTestModelAt(t, workspacePath, Options{})
	m.color = true
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})

	cmd := press(m, tea.KeyPressMsg{Code: 'b', Text: "b"})
	drivePaletteDiscovery(t, m, cmd)
	view := m.View().Content
	plain := ansi.Strip(view)

	for _, want := range []string{
		"▶ ▤ Crow Kanban · [Board]  Recent · ~/…/crow/Crow Kanban.md",
		"  ▤ Missing Board · [Board]  ! File unavailable or no longer a Kanban board  ~/…/crow/Missing Board.md",
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("board jump row missing %q:\n%s", want, plain)
		}
	}
	reason := strings.Index(plain, "! File unavailable or no longer a Kanban board")
	path := strings.Index(plain, "~/…/crow/Missing Board.md")
	if reason < 0 || path < 0 || reason > path {
		t.Fatalf("disabled reason must stay visible before path detail: reason=%d path=%d\n%s", reason, path, plain)
	}
	for _, sequence := range []struct {
		name string
		code string
	}{
		{"selected Cyan band", "48;2;99;230;226"},
		{"unselected Paper title", "38;2;247;244;255"},
		{"unselected kind accent", "38;2;99;230;226"},
		{"shortened path Mist", "38;2;184;194;224"},
	} {
		if !strings.Contains(view, sequence.code) {
			t.Errorf("board jump view missing %s (%s):\n%s", sequence.name, sequence.code, view)
		}
	}
}

func TestFlightDeckBoardJumpRowsFitWidthsAndKeepReasonBeforePath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	workspacePath, _, _ := flightBoardJumpWorkspace(t, home)
	m := newTestModelAt(t, workspacePath, Options{})
	m.color = true
	cmd := press(m, tea.KeyPressMsg{Code: 'b', Text: "b"})
	drivePaletteDiscovery(t, m, cmd)

	for _, width := range []int{32, 80, 120} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
		view := m.View().Content
		for _, line := range strings.Split(view, "\n") {
			if got := ansi.StringWidth(line); got > width {
				t.Errorf("width %d: line width %d overflows: %q", width, got, ansi.Strip(line))
			}
		}
		plain := ansi.Strip(view)
		for _, want := range []string{"▤", "[Board]"} {
			if !strings.Contains(plain, want) {
				t.Errorf("width %d: board jump missing %q:\n%s", width, want, plain)
			}
		}
		if width >= 80 {
			for _, want := range []string{"Crow Kanban", "Missing Board", "! File unavailable or no longer a Kanban board", "Recent ·"} {
				if !strings.Contains(plain, want) {
					t.Errorf("width %d: board jump missing %q:\n%s", width, want, plain)
				}
			}
		}
		if width == 120 {
			if !strings.Contains(plain, "Recent · ~/…/crow/Crow Kanban.md") {
				t.Errorf("width %d: board jump did not shorten path:\n%s", width, plain)
			}
		}
		if width == 32 {
			if !strings.Contains(plain, "! File") {
				t.Errorf("width %d: board jump dropped the recovery cue:\n%s", width, plain)
			}
			if strings.Contains(plain, "/Users/") {
				t.Errorf("width %d: board jump exposed full home path:\n%s", width, plain)
			}
		}
	}
}

func TestFlightDeckBoardJumpWideTitleDoesNotOverflow(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := t.TempDir()
	wideTitle := "非常宽标题的看板与任务计划表"
	board := writeNote(t, filepath.Join(home, "Projects", "wide"), "wide.md",
		"---\nkanban-plugin: board\n---\n## To do\n")
	ws := workspace.New()
	ws.RecordRecentBoard(board, wideTitle)
	workspacePath := filepath.Join(dir, "workspace.json")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	m := newTestModelAt(t, workspacePath, Options{})
	m.color = true
	cmd := press(m, tea.KeyPressMsg{Code: 'b', Text: "b"})
	drivePaletteDiscovery(t, m, cmd)

	for _, width := range []int{32, 80, 120} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		view := m.View().Content
		for _, line := range strings.Split(view, "\n") {
			if got := ansi.StringWidth(line); got > width {
				t.Errorf("width %d: wide title overflowed to %d cells: %q", width, got, ansi.Strip(line))
			}
		}
		plain := ansi.Strip(view)
		if !strings.Contains(plain, "▤") || !strings.Contains(plain, "[Board]") {
			t.Errorf("width %d: wide title row lost kind cues:\n%s", width, plain)
		}
	}
}

func TestFlightDeckBoardJumpNoColorKeepsIconsBadgesReasons(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	workspacePath, _, _ := flightBoardJumpWorkspace(t, home)
	m := newTestModelAt(t, workspacePath, Options{})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	cmd := press(m, tea.KeyPressMsg{Code: 'b', Text: "b"})
	drivePaletteDiscovery(t, m, cmd)
	view := m.View().Content
	if strings.Contains(view, "\x1b") {
		t.Fatalf("NO_COLOR board jump contains ANSI escapes:\n%q", view)
	}
	for _, want := range []string{
		"▶ ▤ Crow Kanban",
		"[Board]",
		"Recent ·",
		"! File unavailable or no longer a Kanban board",
		"~/…/crow/Crow Kanban.md",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("NO_COLOR board jump missing %q:\n%s", want, view)
		}
	}
}

func TestFlightDeckPaletteSearchBandAndEmptyScanningGuidance(t *testing.T) {
	dir := t.TempDir()
	emptyPath := filepath.Join(dir, "empty.json")
	if err := workspace.New().Save(emptyPath); err != nil {
		t.Fatal(err)
	}
	m := newTestModelAt(t, emptyPath, Options{})
	m.color = true
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	m.openBoardJump()
	view := m.View().Content
	plain := ansi.Strip(view)

	inputLine := ""
	for _, line := range strings.Split(view, "\n") {
		if strings.Contains(ansi.Strip(line), "> ") {
			inputLine = line
		}
	}
	if inputLine == "" {
		t.Fatalf("palette has no search input line:\n%s", view)
	}
	if got := ansi.StringWidth(inputLine); got != 80 {
		t.Errorf("search input band width = %d, want full 80 cells: %q", got, ansi.Strip(inputLine))
	}
	if !strings.Contains(inputLine, "48;2;32;42;70") {
		t.Errorf("search input is not an Elevated band: %q", inputLine)
	}
	for _, want := range []string{
		"No Kanban boards are available. Esc closes the board jump.",
		"✦ Next:",
		"authorize a vault",
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("empty board jump missing guidance %q:\n%s", want, plain)
		}
	}
	if !strings.Contains(view, "38;2;183;156;255") {
		t.Errorf("empty guidance heading is not accented:\n%s", view)
	}

	// A vault board that has not been discovered yet shows scanning guidance.
	vault := filepath.Join(dir, "vault")
	if err := os.MkdirAll(filepath.Join(vault, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeNote(t, vault, "Discovered.md", "---\nkanban-plugin: board\n---\n## To do\n")
	scanWS := workspace.New()
	scanWS.AddVault("vault-1", vault)
	scanPath := filepath.Join(dir, "scan.json")
	if err := scanWS.Save(scanPath); err != nil {
		t.Fatal(err)
	}
	scanModel := newTestModelAt(t, scanPath, Options{})
	scanModel.color = true
	scanModel.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	scanModel.openBoardJump()
	scanPlain := ansi.Strip(scanModel.View().Content)
	for _, want := range []string{
		"✦ Scanning authorized paths for Kanban boards…",
		"Boards appear here as they are discovered",
	} {
		if !strings.Contains(scanPlain, want) {
			t.Errorf("scanning board jump missing guidance %q:\n%s", want, scanPlain)
		}
	}
}

func TestFlightDeckCommandPaletteNoMatchesOffersClearSearch(t *testing.T) {
	m := newTestModel(t, Options{})
	m.color = true
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	m.openPalette()
	typeText(m, "zzzzzz")
	view := m.View().Content
	plain := ansi.Strip(view)
	for _, want := range []string{
		"No matching destinations. Esc closes the palette.",
		"✦ Next:",
		"Ctrl+U clears the search.",
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("empty command palette missing guidance %q:\n%s", want, plain)
		}
	}
	var inputLine string
	for _, line := range strings.Split(view, "\n") {
		if strings.Contains(ansi.Strip(line), "> zzzzzz▏") {
			inputLine = line
		}
	}
	if inputLine == "" || ansi.StringWidth(inputLine) != 80 || !strings.Contains(inputLine, "48;2;32;42;70") {
		t.Errorf("command palette search is not a full-width Elevated band: %q", inputLine)
	}
}

func TestFlightDeckPromptUsesInputBandAndKeepsMonochromeCues(t *testing.T) {
	m := newTestModel(t, Options{})
	m.color = true
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.openPrompt("test", "Rename board", "Alpha", "Enter confirms")
	m.prompt.err = "name is required"
	view := m.View().Content
	var inputLine string
	for _, line := range strings.Split(view, "\n") {
		if strings.Contains(ansi.Strip(line), "> Alpha▏") {
			inputLine = line
		}
	}
	if inputLine == "" || ansi.StringWidth(inputLine) != 80 || !strings.Contains(inputLine, "48;2;32;42;70") {
		t.Errorf("prompt input is not a full-width Elevated band: %q", inputLine)
	}
	if !strings.Contains(view, "38;2;183;156;255") {
		t.Errorf("prompt heading is not accented:\n%s", view)
	}
	if !strings.Contains(view, "Error: name is required") {
		t.Errorf("prompt error text was not preserved:\n%s", view)
	}

	mono := newTestModel(t, Options{})
	mono.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	mono.openPrompt("test", "Rename board", "Alpha", "Enter confirms")
	mono.prompt.err = "name is required"
	plain := mono.View().Content
	if strings.Contains(plain, "\x1b") {
		t.Fatalf("NO_COLOR prompt contains ANSI escapes:\n%q", plain)
	}
	for _, want := range []string{"✦ Rename board", "> Alpha▏", "Error: name is required"} {
		if !strings.Contains(plain, want) {
			t.Errorf("NO_COLOR prompt missing %q:\n%s", want, plain)
		}
	}
}

func TestFlightDeckBoardJumpKeyboardSkipsUnavailableAndOpens(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := t.TempDir()
	boardA := writeNote(t, filepath.Join(home, "vault"), "Board A.md", "---\nkanban-plugin: board\n---\n## A\n")
	boardB := writeNote(t, filepath.Join(home, "vault"), "Board B.md", "---\nkanban-plugin: board\n---\n## B\n")
	missing := filepath.Join(home, "vault", "Missing.md")
	ws := workspace.New()
	ws.RecordRecentBoard(boardA, "Board A")
	ws.RecordRecentBoard(boardB, "Board B")
	ws.RecordRecentBoard(missing, "Missing Board")
	workspacePath := filepath.Join(dir, "workspace.json")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	m := newTestModelAt(t, workspacePath, Options{})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	cmd := press(m, tea.KeyPressMsg{Code: 'b', Text: "b"})
	drivePaletteDiscovery(t, m, cmd)
	items := m.rankedPaletteItems()
	if len(items) != 3 || items[0].Enabled || !items[1].Enabled {
		t.Fatalf("board jump items = %#v, want disabled missing then enabled Board B and Board A", items)
	}
	if got := items[m.palette.cursor].Title; got != "Board B" {
		t.Fatalf("initial cursor = %q, want first enabled Board B", got)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyUp})
	if got := items[m.palette.cursor].Title; got != "Board A" {
		t.Fatalf("cursor after up = %q, want Board A", got)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyDown})
	if got := items[m.palette.cursor].Title; got != "Board B" {
		t.Fatalf("cursor after down = %q, want Board B", got)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModeNormal || m.screen != ScreenBoard || m.board == nil ||
		!samePathish(m.board.path, boardB) {
		t.Fatalf("Enter on Board B did not open it: mode=%v screen=%v board=%#v", m.mode, m.screen, m.board)
	}
}
