package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/filters"
	"crow/tui/internal/markdown"
)

func answerPrompt(t *testing.T, m *Model, value string) {
	t.Helper()
	if m.mode != ModePrompt || m.prompt == nil {
		t.Fatalf("expected a prompt, got mode=%v prompt=%#v", m.mode, m.prompt)
	}
	m.prompt.value = value
	m.prompt.cursor = len([]rune(value))
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
}

func expectPromptKind(t *testing.T, m *Model, kind string) {
	t.Helper()
	if m.mode != ModePrompt || m.prompt == nil || m.prompt.kind != kind {
		t.Fatalf("expected prompt %q, got mode=%v kind=%q", kind, m.mode, promptKind(m))
	}
}

func promptKind(m *Model) string {
	if m.prompt == nil {
		return ""
	}
	return m.prompt.kind
}

func TestSavedFilterViewFiltersMatchingCardsAndSurvivesReload(t *testing.T) {
	dir := t.TempDir()
	alpha := writeNote(t, dir, "alpha.md", "# Alpha\nplan launch\n")
	beta := writeNote(t, dir, "beta.md", "# Beta\nother work\n")
	m := newLegacyTestModel(t, Options{Paths: []string{alpha, beta}})
	planned, err := m.ws.Filters.Add(filters.Filter{Name: "Planning", Text: "alpha", ParentView: "All work"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.ws.Filters.Add(filters.Filter{Name: "Planning", Text: "beta", ParentView: "All work"}); err != nil {
		t.Fatal(err)
	}
	if !m.saveWorkspace() {
		t.Fatal("saving the workspace failed")
	}
	m.dispatchPalette("filter:" + planned.ID)
	if m.view != planned.ID {
		t.Fatalf("view = %q, want the saved filter ID", m.view)
	}
	content := m.View().Content
	if !strings.Contains(content, "Alpha") || strings.Contains(content, "Beta") {
		t.Errorf("saved filter did not narrow the cards:\n%s", content)
	}
	if !strings.Contains(content, "Planning") {
		t.Errorf("the active saved filter name is not visible:\n%s", content)
	}
	reloaded := newLegacyTestModelAt(t, m.workspacePath, Options{})
	if len(reloaded.ws.Filters) != 2 {
		t.Fatalf("filters after reload = %#v, want two duplicate-named filters", reloaded.ws.Filters)
	}
	if reloaded.ws.Filters[0].Name != reloaded.ws.Filters[1].Name {
		t.Errorf("duplicate filter names were not preserved: %#v", reloaded.ws.Filters)
	}
	if reloaded.view != planned.ID {
		t.Errorf("reloaded view = %q, want %q", reloaded.view, planned.ID)
	}
}

func TestSaveFilterBuilderStoresEveryGroupAndCanClearToParent(t *testing.T) {
	dir := t.TempDir()
	alpha := writeNote(t, dir, "alpha.md", "---\nproject: Studio\nsource: obsidian\nstatus: work\ntags: [plan]\n---\n# Alpha\nlaunch plan\n")
	beta := writeNote(t, dir, "beta.md", "---\nproject: Other\nstatus: backlog\ntags: [misc]\n---\n# Beta\nlaunch other\n")
	m := newLegacyTestModel(t, Options{Paths: []string{alpha, beta}})
	m.dispatchPalette("cmd:save-filter")
	expectPromptKind(t, m, "filter-name")
	answerPrompt(t, m, "Studio launch")
	expectPromptKind(t, m, "filter-text")
	answerPrompt(t, m, "launch")
	expectPromptKind(t, m, "filter-projects")
	answerPrompt(t, m, "Studio")
	expectPromptKind(t, m, "filter-sources")
	answerPrompt(t, m, "obsidian")
	expectPromptKind(t, m, "filter-tags")
	answerPrompt(t, m, "plan")
	expectPromptKind(t, m, "filter-tag-mode")
	answerPrompt(t, m, "all")
	expectPromptKind(t, m, "filter-statuses")
	answerPrompt(t, m, "work")
	expectPromptKind(t, m, "filter-conditions")
	answerPrompt(t, m, "available")
	if len(m.ws.Filters) != 1 {
		t.Fatalf("filters = %#v, want one", m.ws.Filters)
	}
	saved := m.ws.Filters[0]
	if saved.Name != "Studio launch" || saved.Text != "launch" || !saved.RequireAllTags ||
		len(saved.Projects) != 1 || len(saved.Sources) != 1 || len(saved.Tags) != 1 ||
		len(saved.Statuses) != 1 || saved.Available == nil || !*saved.Available {
		t.Fatalf("saved filter = %#v", saved)
	}
	if m.view != saved.ID {
		t.Fatalf("view = %q, want the new filter", m.view)
	}
	content := m.View().Content
	if !strings.Contains(content, "Alpha") || strings.Contains(content, "Beta") {
		t.Errorf("multi-field filter did not narrow the workspace:\n%s", content)
	}
	m.dispatchPalette("cmd:clear-saved-filter")
	if m.view != "All work" || m.filter != "" {
		t.Fatalf("clear filter left view=%q filter=%q, want the parent view", m.view, m.filter)
	}
	if len(m.ws.Filters) != 1 {
		t.Error("clearing a view deleted its saved definition")
	}
	if !strings.Contains(m.View().Content, "Beta") {
		t.Error("clearing the filter did not restore the full workspace")
	}
}

func TestWorkspaceQuickCreateUsesActiveColumnTopAndAuthoredText(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "notes")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	existing := writeNote(t, folder, "Plan.md", "original\n")
	backlogCard := writeNote(t, dir, "backlog.md", "---\nstatus: backlog\n---\n# Backlog card\n")
	m := newLegacyTestModel(t, Options{Paths: []string{backlogCard}})
	if err := m.setNewCardFolder(folder); err != nil {
		t.Fatal(err)
	}
	press(m, tea.KeyPressMsg{Code: 'n', Text: "n"})
	expectPromptKind(t, m, "new-text")
	answerPrompt(t, m, "Plan")
	if got := readFile(t, existing); got != "original\n" {
		t.Fatalf("existing note was overwritten: %q", got)
	}
	created := filepath.Join(folder, "Plan 2.md")
	if got := readFile(t, created); got != "Plan" {
		t.Errorf("authored text = %q, want it preserved exactly", got)
	}
	if len(m.ws.Files) != 2 {
		t.Fatalf("memberships = %#v, want the new card", m.ws.Files)
	}
	if m.ws.Files[0].Path != canonical(t, created) {
		t.Errorf("new membership = %#v, want it at the top of its group", m.ws.Files[0])
	}
	cards := m.columnCards(1)
	if len(cards) != 2 || cards[0].Projection.Title != "Plan 2" {
		t.Errorf("active column cards = %#v, want the new card first", cards)
	}
}

func TestWorkspaceMarkdownCreateProposesCollisionFreeName(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "notes")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	writeNote(t, folder, "Plan.md", "existing\n")
	m := newLegacyTestModel(t, Options{})
	if err := m.setNewCardFolder(folder); err != nil {
		t.Fatal(err)
	}
	m.dispatchPalette("cmd:new-markdown")
	expectPromptKind(t, m, "new-markdown")
	answerPrompt(t, m, "Plan")
	if len(m.prompt.err) == 0 || !strings.Contains(m.prompt.err, "Plan 2") {
		t.Fatalf("collision error = %q, want the proposed name", m.prompt.err)
	}
	if m.prompt.value != "Plan 2" {
		t.Errorf("prompt value = %q, want the proposal pre-filled", m.prompt.value)
	}
	if _, err := os.Stat(filepath.Join(folder, "Plan 2.md")); err == nil {
		t.Fatal("a file was created before the proposal was accepted")
	}
	answerPrompt(t, m, m.prompt.value)
	if got := readFile(t, filepath.Join(folder, "Plan 2.md")); got != "" {
		t.Errorf("new note = %q, want an empty Markdown note", got)
	}
	if len(m.ws.Files) != 1 || m.mode != ModeNormal {
		t.Errorf("memberships = %#v mode=%v, want one registered card", m.ws.Files, m.mode)
	}
}

func TestBoardCreateUsesExactColumnAndReportsHiddenCard(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n## Archive\n- [ ] Old\n## Archive\n- [ ] Later\n")
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	press(m, tea.KeyPressMsg{Code: tea.KeyRight})
	press(m, tea.KeyPressMsg{Code: tea.KeyRight})
	if m.board.selection.Col != 2 {
		t.Fatalf("selection = %d, want the second Archive", m.board.selection.Col)
	}
	m.board.filter = "zzz"
	press(m, tea.KeyPressMsg{Code: 'n', Text: "n"})
	expectPromptKind(t, m, "new-board-card")
	answerPrompt(t, m, "Needle")
	text := readFile(t, boardPath)
	if !strings.Contains(text, "## Archive\n- [ ] Old") {
		t.Errorf("the first duplicate Archive changed:\n%s", text)
	}
	if !strings.Contains(text, "## Archive\n- [ ] Needle\n- [ ] Later") {
		t.Errorf("card was not inserted at the top of the chosen column:\n%s", text)
	}
	if !strings.Contains(m.message, "Hidden by filter") {
		t.Errorf("message = %q, want filtered visibility feedback", m.message)
	}
	if m.board.filter != "zzz" {
		t.Error("the filter was cleared after a hidden creation")
	}
}

func TestBoardZeroColumnCreateContinuesAfterAddColumn(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Empty.md", markdown.NewBoardTemplate)
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	if m.screen != ScreenBoard || len(m.board.board.Columns) != 0 {
		t.Fatalf("screen=%v columns=%d, want an open zero-column board", m.screen, len(m.board.board.Columns))
	}
	press(m, tea.KeyPressMsg{Code: 'n', Text: "n"})
	expectPromptKind(t, m, "add-column")
	answerPrompt(t, m, "Todo")
	expectPromptKind(t, m, "new-board-card")
	answerPrompt(t, m, "First card")
	text := readFile(t, boardPath)
	if !strings.Contains(text, "## Todo\n- [ ] First card") {
		t.Errorf("board = %q, want the column and resumed card", text)
	}
}

func TestBoardLinkedNoteCreateResolvesImmediatelyAndUsesVaultRoot(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "Vault")
	if err := os.MkdirAll(filepath.Join(vault, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	boardPath := writeNote(t, vault, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n")
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	typeText(m, "nm")
	expectPromptKind(t, m, "new-markdown")
	answerPrompt(t, m, "Plan")
	if got := readFile(t, filepath.Join(vault, "Plan.md")); got != "" {
		t.Errorf("vault note = %q, want empty", got)
	}
	if text := readFile(t, boardPath); !strings.Contains(text, "## To do\n- [ ] [[Plan]]") {
		t.Errorf("board = %q, want a linked note card", text)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.detail == nil || m.mode != ModeDetail {
		t.Fatalf("detail = %#v mode=%v", m.detail, m.mode)
	}
	if len(m.detail.links) != 1 || m.detail.links[0].status != "found" {
		t.Errorf("links = %#v, want the new note resolved immediately", m.detail.links)
	}
}

func TestBoardLinkedNoteCollisionProposalDoesNotCreateBeforeAcceptance(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "Vault")
	if err := os.MkdirAll(filepath.Join(vault, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeNote(t, vault, "Plan.md", "existing\n")
	boardPath := writeNote(t, vault, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n")
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	m.dispatchPalette("cmd:new-markdown")
	expectPromptKind(t, m, "new-markdown")
	answerPrompt(t, m, "Plan")
	if _, err := os.Stat(filepath.Join(vault, "Plan 2.md")); err == nil {
		t.Fatal("a colliding note was created before acceptance")
	}
	if !strings.Contains(m.prompt.err, "Plan 2") {
		t.Fatalf("error = %q, want the proposal", m.prompt.err)
	}
	answerPrompt(t, m, "Plan 2")
	if _, err := os.Stat(filepath.Join(vault, "Plan 2.md")); err != nil {
		t.Fatalf("accepted note was not created: %v", err)
	}
	if text := readFile(t, boardPath); !strings.Contains(text, "- [ ] [[Plan 2]]") {
		t.Errorf("board = %q, want the accepted linked note", text)
	}
}

func TestMissingWikiTargetCreatesOnlyOnExplicitActivation(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "Vault")
	if err := os.MkdirAll(filepath.Join(vault, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeNote(t, vault, "Source.md", "# Source\nSee [[New note]].\n")
	source := filepath.Join(vault, "Source.md")
	m := newLegacyTestModel(t, Options{Paths: []string{source}})
	target := filepath.Join(vault, "New note.md")
	if _, err := os.Stat(target); err == nil {
		t.Fatal("a missing link target exists before activation")
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	press(m, tea.KeyPressMsg{Code: 'l', Text: "l"})
	if m.mode != ModeLinks {
		t.Fatalf("mode = %v, want links", m.mode)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("explicit activation did not create the target: %v", err)
	}
	if readFile(t, filepath.Join(vault, "Source.md")) != "# Source\nSee [[New note]].\n" {
		t.Error("activation rewrote the containing note")
	}
	if m.detail == nil || canonical(t, m.detail.path) != canonical(t, target) {
		t.Errorf("detail = %#v, want the new target", m.detail)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	press(m, tea.KeyPressMsg{Code: 'l', Text: "l"})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.detail == nil || m.detail.kind == "conflict" {
		t.Errorf("second activation did not resolve the existing target: %#v", m.detail)
	}
}

func TestPaletteCreateNewBoardAndReplaceConfirmation(t *testing.T) {
	dir := t.TempDir()
	boardPath := filepath.Join(dir, "New board.md")
	m := newLegacyTestModel(t, Options{})
	m.ws.AddVault("vault", dir)
	m.dispatchPalette("cmd:create-board")
	answerPrompt(t, m, "1")
	expectPromptKind(t, m, "new-board")
	answerPrompt(t, m, "New board")
	if m.screen != ScreenBoard || m.board == nil || canonical(t, m.board.path) != canonical(t, boardPath) {
		t.Fatalf("board = %#v screen=%v, want the new board open", m.board, m.screen)
	}
	if got := readFile(t, boardPath); got != markdown.NewBoardTemplate {
		t.Errorf("board bytes = %q, want the zero-column template", got)
	}
	if len(m.ws.Files) != 0 {
		t.Errorf("creating a board added memberships: %#v", m.ws.Files)
	}
	if len(m.ws.RecentBoards) == 0 || canonical(t, m.ws.RecentBoards[0].Path) != canonical(t, boardPath) {
		t.Errorf("recent boards = %#v, want the new board", m.ws.RecentBoards)
	}

	existing := writeNote(t, dir, "Existing.md", "custom contents\n")
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	m.dispatchPalette("cmd:create-board")
	answerPrompt(t, m, "1")
	expectPromptKind(t, m, "new-board")
	answerPrompt(t, m, "Existing")
	if m.mode != ModeConfirm {
		t.Fatalf("mode = %v, want a replacement confirmation", m.mode)
	}
	if got := readFile(t, existing); got != "custom contents\n" {
		t.Errorf("file changed before confirmation: %q", got)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if got := readFile(t, existing); got != "custom contents\n" {
		t.Errorf("cancel replaced the destination: %q", got)
	}
	m.dispatchPalette("cmd:create-board")
	answerPrompt(t, m, "1")
	answerPrompt(t, m, "Existing")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := readFile(t, existing); got != markdown.NewBoardTemplate {
		t.Errorf("confirmed replacement = %q, want the template", got)
	}
}

func TestPaletteAddColumnAndJumpToColumn(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n\n%% kanban:settings\n```\n```\n%%\n")
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	m.dispatchPalette("cmd:add-column")
	expectPromptKind(t, m, "add-column")
	answerPrompt(t, m, "Done")
	text := readFile(t, boardPath)
	if !strings.Contains(text, "## To do\n- [ ] Alpha\n## Done") {
		t.Errorf("column was not appended in order:\n%s", text)
	}
	if !strings.Contains(text, "%% kanban:settings") {
		t.Error("the settings block moved or was lost")
	}
	board := markdown.ParseBoard(text)
	if len(board.Columns) != 2 {
		t.Fatalf("columns = %#v, want two", board.Columns)
	}
	m.dispatchPalette("column:" + itoa(board.Columns[1].ID))
	if m.board.selection.Col != 1 || m.board.selection.Row != 0 {
		t.Errorf("jump selection = %+v, want the first visible card in column 2", m.board.selection)
	}
	if !strings.Contains(m.View().Content, "Done") {
		t.Error("jump did not reveal the target column")
	}
}

func TestPaletteBackRetracesBoardsAndViews(t *testing.T) {
	dir := t.TempDir()
	first := writeNote(t, dir, "First.md", "---\nkanban-plugin: board\n---\n## A\n- [ ] One\n")
	second := writeNote(t, dir, "Second.md", "---\nkanban-plugin: board\n---\n## B\n- [ ] Two\n")
	m := newLegacyTestModel(t, Options{Paths: []string{first}})
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.screen != ScreenWorkspace {
		t.Fatalf("screen = %v, want workspace", m.screen)
	}
	m.dispatchPalette("board:" + second)
	if m.board == nil || canonical(t, m.board.path) != canonical(t, second) {
		t.Fatalf("board = %#v, want Second", m.board)
	}
	m.dispatchPalette("cmd:back")
	if m.screen != ScreenWorkspace {
		t.Fatalf("first back: screen=%v, want the workspace view", m.screen)
	}
	m.dispatchPalette("cmd:back")
	if m.screen != ScreenBoard || canonical(t, m.board.path) != canonical(t, first) {
		t.Fatalf("second back: screen=%v board=%#v, want First", m.screen, m.board)
	}
	m.dispatchPalette("cmd:back")
	if m.screen != ScreenBoard {
		t.Errorf("exhausted back changed the destination: screen=%v", m.screen)
	}
	if !strings.Contains(strings.ToLower(m.message), "nowhere") {
		t.Errorf("message = %q, want an exhausted-history report", m.message)
	}
}

func TestRecentBoardsPersistAndCanBeRemoved(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Recent.md", "---\nkanban-plugin: board\n---\n## A\n")
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	reloaded := newLegacyTestModelAt(t, m.workspacePath, Options{})
	if len(reloaded.ws.RecentBoards) != 1 || canonical(t, reloaded.ws.RecentBoards[0].Path) != canonical(t, boardPath) {
		t.Fatalf("recent boards = %#v, want the opened board", reloaded.ws.RecentBoards)
	}
	press(reloaded, tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	if hasPaletteItem(reloaded, "view:"+allWork) {
		t.Error("public board palette exposed the retired aggregate view")
	}
	if !hasPaletteItem(reloaded, "board:"+canonical(t, boardPath)) {
		t.Error("palette did not list the recent board")
	}
	reloaded.dispatchPalette("recent-remove:" + boardPath)
	if len(reloaded.ws.RecentBoards) != 0 {
		t.Errorf("recent boards = %#v, want none", reloaded.ws.RecentBoards)
	}
	if _, err := os.Stat(boardPath); err != nil {
		t.Errorf("removing a recent entry deleted the board: %v", err)
	}
}

func TestPaletteClearFilterIsDisabledWithAReason(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "note.md", "# Note\n")
	m := newLegacyTestModel(t, Options{Paths: []string{note}})
	m.filter = "note"
	m.openPalette()
	item := paletteItemByID(m, "cmd:clear-filter")
	if item == nil {
		t.Fatal("palette is missing Clear Filter Text")
	}
	if !item.Enabled {
		t.Error("Clear Filter Text was disabled with a nonempty filter")
	}
	m.palette = nil
	m.filter = ""
	m.openPalette()
	item = paletteItemByID(m, "cmd:clear-filter")
	if item == nil || item.Enabled || item.Reason != "Filter is already empty" {
		t.Fatalf("disabled item = %#v, want the specific reason", item)
	}
	m.palette.cursor = 0
	m.palette.query = "clear filter"
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode == ModeNormal && m.filter != "" {
		t.Error("Return activated a disabled palette row")
	}
}

func TestStandaloneSavedViewAppliesTransientText(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## A\n- [ ] Alpha\n- [ ] Beta\n")
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	m.board.filter = "Alpha"
	m.dispatchPalette("cmd:save-board-view")
	expectPromptKind(t, m, "board-view-name")
	answerPrompt(t, m, "Only Alpha")
	if len(m.ws.StandaloneViews) != 1 {
		t.Fatalf("standalone views = %#v", m.ws.StandaloneViews)
	}
	view := m.ws.StandaloneViews[0]
	if view.Text != "Alpha" || canonical(t, view.BoardPath) != canonical(t, boardPath) {
		t.Fatalf("view = %#v", view)
	}
	reloaded := newLegacyTestModelAt(t, m.workspacePath, Options{})
	if len(reloaded.ws.StandaloneViews) != 1 {
		t.Fatalf("standalone views after reload = %#v", reloaded.ws.StandaloneViews)
	}
	reloaded.dispatchPalette("sview:" + view.ID)
	if reloaded.screen != ScreenBoard || reloaded.board == nil || reloaded.board.filter != "Alpha" {
		t.Fatalf("screen=%v board=%#v, want the saved text applied", reloaded.screen, reloaded.board)
	}
	if !strings.Contains(reloaded.View().Content, "Alpha") || strings.Contains(reloaded.View().Content, "Beta") {
		t.Errorf("saved standalone view did not filter:\n%s", reloaded.View().Content)
	}
}

func TestLeaderRevealSourceAndReloadBinding(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "note.md", "# Note\n")
	var revealed string
	m := newLegacyTestModel(t, Options{Paths: []string{note}, Reveal: func(path string) error {
		revealed = path
		return nil
	}})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	typeText(m, "r")
	if canonical(t, revealed) != canonical(t, note) {
		t.Fatalf("revealed = %q, want the note source", revealed)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if !strings.Contains(m.View().Content, "Reveal source") {
		t.Fatal("leader root is missing Reveal source")
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	typeText(m, "fr")
	if !strings.Contains(strings.ToLower(m.message), "reloaded") {
		t.Errorf("message = %q, want the separate reload binding to run", m.message)
	}
}

func TestLeaderNewGroupOffersMarkdownOnZeroColumnBoard(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Empty.md", markdown.NewBoardTemplate)
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	typeText(m, "n")
	content := m.View().Content
	if !strings.Contains(content, "Create card") || !strings.Contains(content, "Markdown note") {
		t.Errorf("New group does not offer both creation types on a zero-column board:\n%s", content)
	}
}

func TestFirstWorkspaceCaptureAsksForFolderAndThenCreates(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "capture")
	m := newLegacyTestModel(t, Options{})
	press(m, tea.KeyPressMsg{Code: 'n', Text: "n"})
	expectPromptKind(t, m, "new-folder")
	answerPrompt(t, m, folder)
	expectPromptKind(t, m, "new-text")
	answerPrompt(t, m, "First idea")
	if canonical(t, m.ws.NewNoteFolder) != canonical(t, folder) {
		t.Errorf("capture folder = %q, want %q", m.ws.NewNoteFolder, folder)
	}
	if got := readFile(t, filepath.Join(folder, "First idea.md")); got != "First idea" {
		t.Errorf("note = %q, want the authored text", got)
	}
	if len(m.ws.Files) != 1 || m.mode != ModeNormal {
		t.Errorf("memberships=%#v mode=%v", m.ws.Files, m.mode)
	}
}

func TestBoardMarkdownPartialSaveRetriesWithoutDuplicateNote(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "Vault")
	if err := os.MkdirAll(filepath.Join(vault, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	boardPath := writeNote(t, vault, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n")
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	external := "---\nkanban-plugin: board\n---\n## To do\n- [ ] External\n"
	if err := os.WriteFile(boardPath, []byte(external), 0o600); err != nil {
		t.Fatal(err)
	}
	m.dispatchPalette("cmd:new-markdown")
	expectPromptKind(t, m, "new-markdown")
	answerPrompt(t, m, "Plan")
	if m.mode != ModePrompt {
		t.Fatalf("mode = %v, want the composer kept open after a partial save", m.mode)
	}
	if !strings.Contains(m.prompt.err, "Plan.md") {
		t.Fatalf("error = %q, want the saved note path", m.prompt.err)
	}
	if readFile(t, boardPath) != external {
		t.Error("the stale board revision was written")
	}
	answerPrompt(t, m, "Plan")
	if m.mode != ModeNormal {
		t.Fatalf("retry mode = %v message=%q", m.mode, m.message)
	}
	text := readFile(t, boardPath)
	if !strings.Contains(text, "- [ ] External") || !strings.Contains(text, "- [ ] [[Plan]]") {
		t.Errorf("retry board = %q, want the external card preserved and the link inserted", text)
	}
	matches, err := filepath.Glob(filepath.Join(vault, "Plan*.md"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("notes = %v, want exactly one saved note", matches)
	}
}

func TestFocusFilterSelectsAllTextForReplacement(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "note.md", "# Note\n")
	m := newLegacyTestModel(t, Options{Paths: []string{note}})
	m.filter = "old"
	m.dispatchPalette("cmd:focus-filter")
	if m.mode != ModeFilter || !m.filterSelectAll {
		t.Fatalf("mode=%v selectAll=%v, want a focused replacement field", m.mode, m.filterSelectAll)
	}
	press(m, tea.KeyPressMsg{Code: 'n', Text: "n"})
	if m.filter != "n" {
		t.Errorf("filter = %q, want the first typed character to replace the selection", m.filter)
	}
	m.dispatchPalette("cmd:focus-filter")
	press(m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if m.filter != "" {
		t.Errorf("filter = %q, want Backspace to clear the selected text", m.filter)
	}
}

func TestLeaderRevealUsesOwningBoardForBoardTask(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## A\n- [ ] Task\n")
	var revealed string
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}, Reveal: func(path string) error {
		revealed = path
		return nil
	}})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	typeText(m, "r")
	if canonical(t, revealed) != canonical(t, boardPath) {
		t.Errorf("revealed = %q, want the owning board", revealed)
	}
}

func TestBoardLockBlocksCreationAndColumnChanges(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## A\n- [ ] Task\n")
	lockPath := writeNote(t, dir, "locks.json", `[{"path":"`+boardPath+`","owner":"Fixture agent","updated":"now"}]`)
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}, LockPath: lockPath})
	press(m, tea.KeyPressMsg{Code: 'n', Text: "n"})
	if m.mode == ModePrompt {
		t.Fatal("a locked board opened the new-card composer")
	}
	if !strings.Contains(m.message, "Fixture agent") {
		t.Errorf("message = %q, want the lock owner", m.message)
	}
	m.dispatchPalette("cmd:add-column")
	if m.mode == ModePrompt {
		t.Fatal("a locked board opened the add-column composer")
	}
}

func TestCycleViewIncludesSavedFiltersAndDuplicateDetails(t *testing.T) {
	dir := t.TempDir()
	alpha := writeNote(t, dir, "alpha.md", "# Alpha\n")
	beta := writeNote(t, dir, "beta.md", "# Beta\n")
	m := newLegacyTestModel(t, Options{Paths: []string{alpha, beta}})
	first, _ := m.ws.Filters.Add(filters.Filter{Name: "Same", Text: "Alpha"})
	if _, err := m.ws.Filters.Add(filters.Filter{Name: "Same", Text: "Beta"}); err != nil {
		t.Fatal(err)
	}
	if !m.saveWorkspace() {
		t.Fatal("save failed")
	}
	seen := map[string]bool{}
	for i := 0; i < len(viewNames)+2; i++ {
		m.cycleView(1)
		seen[m.view] = true
	}
	if !seen[first.ID] {
		t.Errorf("cycleView did not reach the saved filter: %#v", seen)
	}
	m.openPalette()
	duplicate := paletteItemByID(m, "filter:"+first.ID)
	if duplicate == nil || duplicate.Detail == "" {
		t.Fatalf("duplicate filter row = %#v, want secondary detail", duplicate)
	}
}

func TestCloseOpenBoardKeepsFileAndSwitches(t *testing.T) {
	dir := t.TempDir()
	first := writeNote(t, dir, "First.md", "---\nkanban-plugin: board\n---\n## A\n- [ ] One\n")
	second := writeNote(t, dir, "Second.md", "---\nkanban-plugin: board\n---\n## B\n- [ ] Two\n")
	m := newLegacyTestModel(t, Options{Paths: []string{first}})
	m.dispatchPalette("board:" + second)
	if m.board == nil || canonical(t, m.board.path) != canonical(t, second) {
		t.Fatalf("board = %#v, want Second", m.board)
	}
	m.dispatchPalette("board-close:" + second)
	if m.screen != ScreenBoard || m.board == nil || canonical(t, m.board.path) != canonical(t, first) {
		t.Fatalf("after close: screen=%v board=%#v, want First", m.screen, m.board)
	}
	if _, err := os.Stat(second); err != nil {
		t.Errorf("closing the board deleted its file: %v", err)
	}
	for _, board := range m.ws.OpenBoards {
		if canonical(t, board.Path) == canonical(t, second) {
			t.Error("closed board remained in the open list")
		}
	}
}

func hasPaletteItem(m *Model, id string) bool {
	return paletteItemByID(m, id) != nil
}

func paletteItemByID(m *Model, id string) *paletteItem {
	if m.palette == nil {
		return nil
	}
	for index := range m.palette.items {
		if m.palette.items[index].ID == id {
			return &m.palette.items[index]
		}
	}
	return nil
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	var digits []byte
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}
