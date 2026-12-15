package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/workspace"
)

func TestInboxBoardJumpKeyListsOnlyKanbanBoardsAndOpensThem(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	if err := os.MkdirAll(filepath.Join(vault, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	openBoard := writeNote(t, vault, "Alpha Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha task\n")
	recentBoard := writeNote(t, vault, "Recent Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Recent task\n")
	discoveredBoard := writeNote(t, vault, "Vault Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Vault task\n")
	plainNote := writeNote(t, vault, "Plain Note.md", "# Plain Note\n\nNot a Kanban board.\n")
	memberNote := writeNote(t, dir, "Member Note.md", "# Member Note\n\nNot a Kanban board either.\n")
	ws := workspace.New()
	ws.AddVault("vault-1", vault)
	ws.AddFile("member-1", memberNote, "")
	ws.RecordOpenBoard(openBoard, "Alpha Board")
	ws.RecordRecentBoard(recentBoard, "Recent Board")
	workspacePath := filepath.Join(dir, "workspace.json")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	beforeWorkspace := readFile(t, workspacePath)
	beforeFiles := map[string]string{
		openBoard:       readFile(t, openBoard),
		recentBoard:     readFile(t, recentBoard),
		discoveredBoard: readFile(t, discoveredBoard),
		plainNote:       readFile(t, plainNote),
		memberNote:      readFile(t, memberNote),
	}

	m := newTestModelAt(t, workspacePath, Options{})
	if m.screen != ScreenInbox {
		t.Fatalf("startup screen = %v, want Inbox", m.screen)
	}
	cmd := press(m, tea.KeyPressMsg{Code: 'b', Text: "b"})
	if m.mode != ModePalette || m.palette == nil || !m.palette.boardsOnly {
		t.Fatalf("b in Inbox did not open the board jump list: mode=%v palette=%#v message=%q", m.mode, m.palette, m.message)
	}
	if !strings.Contains(m.View().Content, "Crow · Jump to board") {
		t.Fatalf("board jump list did not render its title:\n%s", m.View().Content)
	}
	if !rankedPaletteHasBoard(m, openBoard) {
		t.Fatalf("opening board jump list omitted the open board: %#v", m.rankedPaletteItems())
	}
	if !rankedPaletteHasBoard(m, recentBoard) {
		t.Fatalf("opening board jump list omitted the recent board: %#v", m.rankedPaletteItems())
	}
	if rankedPaletteHasBoard(m, discoveredBoard) {
		t.Fatal("marked vault board appeared synchronously before background discovery ran")
	}

	drivePaletteDiscovery(t, m, cmd)
	if !rankedPaletteHasBoard(m, discoveredBoard) {
		t.Fatalf("background discovery did not add the marked vault board: %#v", m.rankedPaletteItems())
	}
	for _, item := range m.rankedPaletteItems() {
		if item.Kind != "Board" {
			t.Fatalf("board jump included non-board row %#v", item)
		}
		if item.ID == "note:"+canonical(t, plainNote) || item.ID == "note:"+canonical(t, memberNote) {
			t.Fatalf("board jump included a plain Markdown note: %#v", item)
		}
	}
	if len(m.rankedPaletteItems()) != 3 {
		t.Fatalf("board jump rows = %#v, want the three marked boards only", m.rankedPaletteItems())
	}
	// Cancelling the jump list is read-only.
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.mode != ModeNormal || m.palette != nil || m.screen != ScreenInbox {
		t.Fatalf("Escape did not close board jump back to Inbox: mode=%v palette=%#v screen=%v", m.mode, m.palette, m.screen)
	}
	if got := readFile(t, workspacePath); got != beforeWorkspace {
		t.Errorf("cancelling board jump rewrote workspace bytes:\nbefore=%s\nafter=%s", beforeWorkspace, got)
	}

	cmd = press(m, tea.KeyPressMsg{Code: 'b', Text: "b"})
	if m.mode != ModePalette || m.palette == nil {
		t.Fatalf("reopening board jump failed: mode=%v", m.mode)
	}
	drivePaletteDiscovery(t, m, cmd)
	typeText(m, "Vault Board")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.screen != ScreenBoard || m.board == nil || !samePathish(m.board.path, discoveredBoard) {
		t.Fatalf("selecting a discovered board did not open it: screen=%v board=%#v message=%q", m.screen, m.board, m.message)
	}
	if m.mode != ModeNormal {
		t.Fatalf("mode after opening a jump destination = %v, want normal", m.mode)
	}

	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.screen != ScreenInbox {
		t.Fatalf("Escape from board = %v, want Inbox", m.screen)
	}
	press(m, tea.KeyPressMsg{Code: 'b', Text: "b"})
	if m.mode != ModePalette || m.palette == nil {
		t.Fatalf("reopening board jump failed: mode=%v", m.mode)
	}
	typeText(m, "Recent Board")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.screen != ScreenBoard || m.board == nil || !samePathish(m.board.path, recentBoard) {
		t.Fatalf("selecting the recent board did not open it: screen=%v board=%#v", m.screen, m.board)
	}

	for path, want := range beforeFiles {
		if got := readFile(t, path); got != want {
			t.Errorf("board jump changed %s:\n%s", filepath.Base(path), got)
		}
	}
}

func TestInboxBoardJumpHandlesUnavailableAndEmptyLists(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "Missing Board.md")
	ws := workspace.New()
	ws.RecordRecentBoard(missing, "Missing Board")
	workspacePath := filepath.Join(dir, "workspace.json")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	before := readFile(t, workspacePath)
	m := newTestModelAt(t, workspacePath, Options{})
	cmd := press(m, tea.KeyPressMsg{Code: 'b', Text: "b"})
	if m.mode != ModePalette || m.palette == nil {
		t.Fatalf("b did not open board jump for an unavailable recent: mode=%v", m.mode)
	}
	_ = cmd
	items := m.rankedPaletteItems()
	if len(items) != 1 || items[0].ID != "board:"+canonicalPathOrClean(missing) || items[0].Enabled {
		t.Fatalf("unavailable board jump rows = %#v, want one disabled board", items)
	}
	if !strings.Contains(m.View().Content, "File unavailable") {
		t.Fatalf("unavailable board row did not show its reason:\n%s", m.View().Content)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModePalette || m.screen != ScreenInbox {
		t.Fatalf("Enter on unavailable board changed state: mode=%v screen=%v", m.mode, m.screen)
	}
	if m.message == "" {
		t.Fatal("Enter on unavailable board did not report why it could not open")
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.mode != ModeNormal || m.palette != nil || m.screen != ScreenInbox {
		t.Fatalf("Escape did not close board jump back to Inbox: mode=%v palette=%#v screen=%v", m.mode, m.palette, m.screen)
	}
	if got := readFile(t, workspacePath); got != before {
		t.Fatalf("unavailable board jump changed workspace JSON:\nbefore=%s\nafter=%s", before, got)
	}

	emptyPath := filepath.Join(dir, "empty.json")
	empty := workspace.New()
	if err := empty.Save(emptyPath); err != nil {
		t.Fatal(err)
	}
	emptyModel := newTestModelAt(t, emptyPath, Options{})
	emptyModel.openBoardJump()
	if emptyModel.mode != ModePalette || emptyModel.palette == nil {
		t.Fatalf("board jump did not open for an empty workspace: mode=%v", emptyModel.mode)
	}
	if len(emptyModel.rankedPaletteItems()) != 0 {
		t.Fatalf("empty board jump rows = %#v, want none", emptyModel.rankedPaletteItems())
	}
	if !strings.Contains(emptyModel.View().Content, "No Kanban boards") {
		t.Fatalf("empty board jump did not explain the empty list:\n%s", emptyModel.View().Content)
	}
	press(emptyModel, tea.KeyPressMsg{Code: tea.KeyEscape})
	if emptyModel.mode != ModeNormal || emptyModel.screen != ScreenInbox {
		t.Fatalf("Escape did not close empty board jump: mode=%v screen=%v", emptyModel.mode, emptyModel.screen)
	}
}

func TestCommandPaletteOpeningListHidesAuthorizedNotesButKeepsThemSearchable(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	plain := writeNote(t, vault, "Unique Plain Note.md", "# Unique Plain Note\n\nSearchable body.\n")
	board := writeNote(t, vault, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n")
	member := writeNote(t, dir, "Member Note.md", "# Member Note\n")
	ws := workspace.New()
	ws.AddVault("vault-1", vault)
	ws.AddFile("member-1", member, "")
	workspacePath := filepath.Join(dir, "workspace.json")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	m := newTestModelAt(t, workspacePath, Options{})
	if m.screen != ScreenInbox {
		t.Fatalf("startup screen = %v, want Inbox", m.screen)
	}
	cmd := press(m, tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	if m.mode != ModePalette || m.palette == nil {
		t.Fatalf("Ctrl+P did not open the command palette: mode=%v", m.mode)
	}
	drivePaletteDiscovery(t, m, cmd)
	for _, item := range m.rankedPaletteItems() {
		if item.Kind == "Note" {
			t.Fatalf("empty-query command palette listed an authorized note: %#v", item)
		}
	}
	view := m.View().Content
	if strings.Contains(view, "Unique Plain Note") || strings.Contains(view, "Member Note") {
		t.Fatalf("empty-query palette rendered note rows:\n%s", view)
	}
	if !rankedPaletteHas(m, "cmd:create-board") {
		t.Fatalf("empty-query palette lost its command catalog: %#v", m.rankedPaletteItems())
	}
	if !rankedPaletteHasBoard(m, board) {
		t.Fatalf("empty-query palette lost its board row: %#v", m.rankedPaletteItems())
	}
	if !hasPaletteItem(m, "note:"+canonical(t, plain)) || !hasPaletteItem(m, "note:"+canonical(t, member)) {
		t.Fatal("note rows were discarded from the searchable palette catalog")
	}

	typeText(m, "Unique Plain")
	if !rankedPaletteHas(m, "note:"+canonical(t, plain)) {
		t.Fatalf("typing did not search authorized notes: %#v", m.rankedPaletteItems())
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModeDetail || m.detail == nil || canonical(t, m.detail.path) != canonical(t, plain) {
		t.Fatalf("querying an authorized note did not open its detail: mode=%v detail=%#v", m.mode, m.detail)
	}
}

func TestInboxPaletteShortcutSupportsCommandKeyAndUppercaseP(t *testing.T) {
	for name, msg := range map[string]tea.KeyPressMsg{
		"Ctrl+P":        {Code: 'p', Mod: tea.ModCtrl},
		"Super+P":       {Code: 'p', Mod: tea.ModSuper},
		"Ctrl+Shift+P":  {Code: 'p', Mod: tea.ModCtrl | tea.ModShift},
		"uppercase P":   {Code: 'P', Text: "P"},
		"text-shift P":  {Code: 'P', Text: "P", Mod: tea.ModShift},
		"Super+Shift+P": {Code: 'P', Text: "P", Mod: tea.ModSuper | tea.ModShift},
	} {
		t.Run(name, func(t *testing.T) {
			m := newTestModel(t, Options{})
			if m.screen != ScreenInbox {
				t.Fatalf("startup screen = %v, want Inbox", m.screen)
			}
			press(m, msg)
			if m.mode != ModePalette || m.palette == nil {
				t.Fatalf("%s did not open the command palette: mode=%v message=%q", name, m.mode, m.message)
			}
			if m.palette.boardsOnly {
				t.Fatalf("%s opened the board jump instead of the command palette", name)
			}
		})
	}
	t.Run("Option+P does not trigger palette", func(t *testing.T) {
		m := newTestModel(t, Options{})
		press(m, tea.KeyPressMsg{Code: 'p', Text: "π", Mod: tea.ModAlt})
		if m.mode == ModePalette {
			t.Fatal("Option+P opened the palette")
		}
	})
	t.Run("lowercase p keeps Inbox resume behavior", func(t *testing.T) {
		m := newTestModel(t, Options{})
		press(m, tea.KeyPressMsg{Code: 'p', Text: "p"})
		if m.mode == ModePalette || m.mode != ModeNormal {
			t.Fatalf("lowercase p mode = %v, want normal Inbox", m.mode)
		}
		if !strings.Contains(strings.ToLower(m.message), "no incomplete") {
			t.Fatalf("lowercase p message = %q, want resume-pending guidance", m.message)
		}
	})
}

func canonicalPathOrClean(path string) string {
	if canonical, err := canonicalPath(path); err == nil {
		return canonical
	}
	return filepath.Clean(path)
}

func rankedPaletteHasBoard(m *Model, path string) bool {
	want := canonicalPathOrClean(path)
	for _, item := range m.rankedPaletteItems() {
		if item.Kind != "Board" || !strings.HasPrefix(item.ID, "board:") {
			continue
		}
		if canonicalPathOrClean(strings.TrimPrefix(item.ID, "board:")) == want {
			return true
		}
	}
	return false
}
