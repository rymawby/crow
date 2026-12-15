package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/filters"
	"crow/tui/internal/workspace"
)

func TestTerminalStartsInInboxWithoutAResumableBoard(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "---\nstatus: work\n---\n# Alpha\n")
	m := newTestModel(t, Options{Paths: []string{note}})
	if m.screen != ScreenInbox {
		t.Fatalf("screen = %v, want Inbox by default", m.screen)
	}
	view := m.View().Content
	if !strings.Contains(view, "Crow · Inbox · Active") {
		t.Fatalf("startup did not render Inbox:\n%s", view)
	}
	for _, forbidden := range []string{"Crow · All work", "Triage (", "Backlog (", "Work (", "Done (", "Archive ("} {
		if strings.Contains(view, forbidden) {
			t.Errorf("startup rendered retired aggregate board fragment %q:\n%s", forbidden, view)
		}
	}
}

func TestTerminalStartsOnExplicitOrResumableBoardAndFallsBackToInbox(t *testing.T) {
	dir := t.TempDir()
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] One\n")
	explicit := newTestModel(t, Options{Paths: []string{board}})
	if explicit.screen != ScreenBoard || explicit.board == nil || !samePathish(explicit.board.path, board) {
		t.Fatalf("explicit board startup = screen %v board %#v", explicit.screen, explicit.board)
	}
	if got := explicit.View().Content; !strings.Contains(got, "Crow · Board · Board") {
		t.Fatalf("explicit board did not render:\n%s", got)
	}

	ws := workspace.New()
	ws.RecordOpenBoard(board, "Board")
	ws.CurrentBoardPath = board
	wsPath := filepath.Join(dir, "resumable.json")
	if err := ws.Save(wsPath); err != nil {
		t.Fatal(err)
	}
	resumed := newTestModelAt(t, wsPath, Options{})
	if resumed.screen != ScreenBoard || resumed.board == nil || !samePathish(resumed.board.path, board) {
		t.Fatalf("resumable board startup = screen %v board %#v", resumed.screen, resumed.board)
	}

	missing := workspace.New()
	missing.CurrentBoardPath = filepath.Join(dir, "missing.md")
	missingPath := filepath.Join(dir, "missing.json")
	if err := missing.Save(missingPath); err != nil {
		t.Fatal(err)
	}
	fallback := newTestModelAt(t, missingPath, Options{})
	if fallback.screen != ScreenInbox {
		t.Fatalf("unavailable current board startup = screen %v, want Inbox", fallback.screen)
	}
	if view := fallback.View().Content; !strings.Contains(view, "Crow · Inbox · Active") {
		t.Fatalf("fallback did not render Inbox:\n%s", view)
	}
	if !strings.Contains(strings.ToLower(fallback.message), "board") {
		t.Errorf("fallback message = %q, want a visible unavailable-board report", fallback.message)
	}
}

func TestBoardBackEscapeAndCloseReturnToInboxOrOrigin(t *testing.T) {
	dir := t.TempDir()
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] One\n")
	m := newTestModel(t, Options{Paths: []string{board}})
	if m.screen != ScreenBoard {
		t.Fatalf("startup screen = %v, want board", m.screen)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.screen != ScreenInbox {
		t.Fatalf("Escape from board = %v, want Inbox", m.screen)
	}
	if view := m.View().Content; strings.Contains(view, "All work") {
		t.Fatalf("Escape exposed the retired aggregate board:\n%s", view)
	}

	// Open from Inbox through the palette, then return with Escape.
	m.openPalette()
	typeText(m, "Board")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.screen != ScreenBoard || m.board == nil {
		t.Fatalf("palette board open = screen %v board %#v", m.screen, m.board)
	}
	press(m, tea.KeyPressMsg{Code: 'b', Text: "b"})
	if m.screen != ScreenInbox {
		t.Fatalf("b from board = %v, want Inbox", m.screen)
	}

	// The leader and action-menu back labels must not point at the retired board.
	m.dispatchPalette("board:" + board)
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if view := m.View().Content; strings.Contains(view, "Back to workspace") {
		t.Fatalf("leader still offers the retired workspace board:\n%s", view)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	press(m, tea.KeyPressMsg{Code: 'm', Text: "m"})
	if view := m.View().Content; strings.Contains(view, "Back to workspace") {
		t.Fatalf("action menu still offers the retired workspace board:\n%s", view)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})

	// Closing the last open board returns to Inbox and keeps the file.
	m.dispatchPalette("board-close:" + board)
	if m.screen != ScreenInbox {
		t.Fatalf("closing the last board = %v, want Inbox", m.screen)
	}
	if _, err := os.Stat(board); err != nil {
		t.Fatalf("closing the last board deleted its file: %v", err)
	}
	if len(m.ws.OpenBoards) != 0 {
		t.Fatalf("open boards after close = %#v", m.ws.OpenBoards)
	}

	// The leader close-current path also returns to Inbox when it is last.
	m.dispatchPalette("board:" + board)
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	typeText(m, "ox")
	if m.screen != ScreenInbox {
		t.Fatalf("leader close current last board = %v, want Inbox", m.screen)
	}
	if len(m.ws.OpenBoards) != 0 || m.board != nil {
		t.Fatalf("leader close left board state: open=%#v board=%#v", m.ws.OpenBoards, m.board)
	}
	if _, err := os.Stat(board); err != nil {
		t.Fatalf("leader close deleted its file: %v", err)
	}

	// Inbox as a root screen never falls through to the synthetic board.
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.screen != ScreenInbox {
		t.Fatalf("Escape on root Inbox = %v, want Inbox", m.screen)
	}
	if view := m.View().Content; strings.Contains(view, "All work") {
		t.Fatalf("root Inbox Escape exposed the aggregate board:\n%s", view)
	}
	// Root Inbox q quits instead of surfacing a synthetic screen.
	press(m, tea.KeyPressMsg{Code: 'q', Text: "q"})
	if !m.quit {
		t.Error("q on root Inbox did not request quit")
	}
	m.quit = false
}

func TestBoardReturnsToOriginatingLinkageScreen(t *testing.T) {
	dir := t.TempDir()
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n")
	t.Setenv("CROW_START_SCREEN", "linkage")
	m := newTestModel(t, Options{Paths: []string{board}})
	// Explicit board startup still wins over the alternate start screen.
	if m.screen != ScreenBoard {
		t.Fatalf("explicit board with start-screen env = %v, want board", m.screen)
	}
	press(m, tea.KeyPressMsg{Code: 'i', Text: "i"})
	if m.screen != ScreenInbox {
		t.Fatalf("i from board = %v, want Inbox", m.screen)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.screen != ScreenBoard {
		t.Fatalf("Escape from Inbox opened from board = %v, want board", m.screen)
	}

	// Starting on Linkage and opening a board returns to Linkage.
	m2 := newTestModelAt(t, filepath.Join(dir, "fresh.json"), Options{Paths: []string{board}})
	press(m2, tea.KeyPressMsg{Code: tea.KeyEscape})
	press(m2, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	if m2.screen != ScreenLinkage {
		t.Fatalf("ctrl+l from Inbox = %v, want Linkage", m2.screen)
	}
	m2.openPalette()
	typeText(m2, "Board")
	press(m2, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m2.screen != ScreenBoard {
		t.Fatalf("board opened from Linkage = %v", m2.screen)
	}
	press(m2, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m2.screen != ScreenLinkage {
		t.Fatalf("board Escape returned to %v, want originating Linkage", m2.screen)
	}
}

func TestPaletteAndMenusExposeNoAggregateBoardRoutesFromInbox(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Member.md", "---\nstatus: done\n---\n# Member note\nBody\n")
	ws := workspace.New()
	ws.AddFile("member-1", note, "")
	ws.LastView = "Done"
	if _, err := ws.Filters.Add(filters.Filter{Name: "Legacy filter", Text: "member"}); err != nil {
		t.Fatal(err)
	}
	wsPath := filepath.Join(dir, "workspace.json")
	if err := ws.Save(wsPath); err != nil {
		t.Fatal(err)
	}
	before := readFile(t, wsPath)

	m := newTestModelAt(t, wsPath, Options{})
	if m.screen != ScreenInbox {
		t.Fatalf("screen = %v, want Inbox", m.screen)
	}
	cmd := m.openPalette()
	if cmd != nil {
		_ = cmd
	}
	for _, item := range m.palette.items {
		if strings.HasPrefix(item.ID, "view:") || strings.HasPrefix(item.ID, "filter:") ||
			strings.HasPrefix(item.ID, "filter-edit:") || strings.HasPrefix(item.ID, "filter-rename:") ||
			strings.HasPrefix(item.ID, "filter-remove:") || item.ID == "cmd:save-filter" ||
			item.ID == "cmd:clear-saved-filter" {
			t.Fatalf("palette exposed retired aggregate route %#v", item)
		}
		titles := []string{"All work", "Triage", "Backlog", "Done", "Archive"}
		for _, retired := range titles {
			if item.Kind == "View" || item.Kind == "Filter" {
				t.Errorf("palette exposed retired %s row %#v", item.Kind, item)
			}
			if item.Title == retired {
				t.Errorf("palette exposed retired aggregate title %q: %#v", retired, item)
			}
		}
	}
	// Member notes stay reachable through ordinary discovery and detail.
	var noteItem *paletteItem
	for index := range m.palette.items {
		if m.palette.items[index].ID == "note:"+canonical(t, note) {
			noteItem = &m.palette.items[index]
			break
		}
	}
	if noteItem == nil {
		t.Fatalf("workspace member note was not searchable in the palette: %#v", m.palette.items)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	m.openPalette()
	typeText(m, "Member")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModeDetail || m.detail == nil || canonical(t, m.detail.path) != canonical(t, note) {
		t.Fatalf("member note detail = mode %v detail %#v", m.mode, m.detail)
	}
	if !m.detail.editable {
		t.Error("workspace member note detail should be editable")
	}
	if !strings.Contains(m.View().Content, "Body") {
		t.Errorf("member note detail did not show note body:\n%s", m.View().Content)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.screen != ScreenInbox {
		t.Fatalf("closing note detail = %v, want Inbox", m.screen)
	}
	// Startup, discovery and detail did not rewrite legacy workspace bytes.
	if afterDetail := readFile(t, wsPath); before != afterDetail {
		t.Errorf("public runtime rewrote legacy workspace bytes:\nbefore=%s\nafter=%s", before, afterDetail)
	}

	// Keyboard views must not enter the fixed board from a standalone board.
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] One\n")
	m.dispatchPalette("board:" + board)
	press(m, tea.KeyPressMsg{Code: 'v', Text: "v"})
	if m.screen != ScreenBoard {
		t.Fatalf("v on standalone board = %v, want to remain on board", m.screen)
	}
	if view := m.View().Content; strings.Contains(view, "All work") {
		t.Fatalf("v exposed the aggregate board:\n%s", view)
	}

	// Opening a standalone board may update open/recent navigation but keeps
	// every legacy workspace record and source byte.
	loaded, err := workspace.Load(wsPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Files) != 1 || loaded.Files[0].ID != "member-1" || loaded.LastView != "Done" ||
		len(loaded.Filters) != 1 || loaded.Filters[0].Name != "Legacy filter" {
		t.Fatalf("legacy workspace records changed: %#v", loaded)
	}
	if got := readFile(t, note); !strings.Contains(got, "# Member note") {
		t.Fatalf("source note bytes changed: %q", got)
	}
}

func TestExplicitBoardOpenPromptAndRecentNavigationStillWork(t *testing.T) {
	dir := t.TempDir()
	board := writeNote(t, dir, "Recent Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] One\n")
	ws := workspace.New()
	ws.RecordRecentBoard(board, "Recent Board")
	wsPath := filepath.Join(dir, "workspace.json")
	if err := ws.Save(wsPath); err != nil {
		t.Fatal(err)
	}
	m := newTestModelAt(t, wsPath, Options{})
	if m.screen != ScreenInbox {
		t.Fatalf("start screen = %v, want Inbox", m.screen)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if m.mode != ModeLeader {
		t.Fatalf("Space on Inbox did not open the leader: mode=%v", m.mode)
	}
	typeText(m, "fo")
	if m.mode != ModePrompt || m.prompt == nil || m.prompt.kind != "open-board" {
		t.Fatalf("Space f o did not open the board prompt: mode=%v prompt=%#v", m.mode, m.prompt)
	}
	m.prompt.value = board
	m.prompt.cursor = len([]rune(board))
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.screen != ScreenBoard || m.board == nil || !samePathish(m.board.path, board) {
		t.Fatalf("explicit open prompt = screen %v board %#v message %q", m.screen, m.board, m.message)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	m.openPalette()
	typeText(m, "Recent Board")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.screen != ScreenBoard || m.board == nil || !samePathish(m.board.path, board) {
		t.Fatalf("recent palette open = screen %v board %#v", m.screen, m.board)
	}
}

func TestLinkageLauncherOverridesRememberedBoard(t *testing.T) {
	t.Setenv("CROW_START_SCREEN", "linkage")
	dir := t.TempDir()
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Work\n")
	path := filepath.Join(dir, "workspace.json")
	ws := workspace.New()
	ws.RecordOpenBoard(board, "Board")
	ws.CurrentBoardPath = board
	if err := ws.Save(path); err != nil {
		t.Fatal(err)
	}
	model := newTestModelAt(t, path, Options{})
	if model.screen != ScreenLinkage {
		t.Fatalf("Linkage launcher showed screen %v instead of Linkage", model.screen)
	}
	if model.ws.CurrentBoardPath != board {
		t.Fatal("opening Linkage discarded the saved board destination")
	}
}
