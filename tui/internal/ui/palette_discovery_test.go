package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/workspace"
)

// drivePaletteDiscovery executes the command chain the palette schedules for
// background discovery and folds every message back into the model.
func drivePaletteDiscovery(t *testing.T, m *Model, cmd tea.Cmd) int {
	t.Helper()
	batches := 0
	for cmd != nil {
		batches++
		if batches > 1000 {
			t.Fatal("palette discovery did not finish")
		}
		msg := cmd()
		if msg == nil {
			t.Fatal("palette discovery command returned no message")
		}
		_, next := m.Update(msg)
		cmd = next
	}
	return batches
}

func rankedPaletteHas(m *Model, id string) bool {
	for _, item := range m.rankedPaletteItems() {
		if item.ID == id {
			return true
		}
	}
	return false
}

func TestPaletteDiscoversMarkedBoardsAcrossAuthorizedSourcesInBackground(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	zero := writeNote(t, vault, "Zero column.md", "---\nkanban-plugin: board\n---\n")
	legacy := writeNote(t, vault, "Legacy.md", "---\nkanban-plugin: basic\n---\n## Todo\n- [ ] One\n")
	plain := writeNote(t, vault, "Plain note.md", "# Plain\n\nA survey with tasks.\n\n## Todo\n- [ ] not a board\n")
	// A workspace membership that gains the marker after the card was added.
	card := writeNote(t, dir, "Member.md", "# Member\n\nJust a card.\n")
	m := newLegacyTestModel(t, Options{Paths: []string{vault, card}})
	writeNote(t, dir, "Member.md", "---\nkanban-plugin: board\n---\n## A\n- [ ] Card board\n")
	m.refresh()

	cmd := m.openPalette()
	if cmd == nil {
		t.Fatal("opening the palette did not start background board discovery")
	}
	if m.mode != ModePalette {
		t.Fatalf("mode = %v, want the palette open before discovery finishes", m.mode)
	}
	for _, path := range []string{zero, legacy, card} {
		if hasPaletteItem(m, "board:"+canonical(t, path)) {
			t.Fatalf("board %s was discovered synchronously while the palette opened", filepath.Base(path))
		}
	}
	if !hasPaletteItem(m, "cmd:create-board") {
		t.Fatal("the command catalog was missing before discovery finished")
	}

	drivePaletteDiscovery(t, m, cmd)

	for _, path := range []string{zero, legacy, card} {
		item := paletteItemByID(m, "board:"+canonical(t, path))
		if item == nil {
			t.Fatalf("marked board %s was not discovered", filepath.Base(path))
		}
		if !item.Enabled || item.Kind != "Board" {
			t.Errorf("discovered board %s = %#v, want an enabled Board row", filepath.Base(path), item)
		}
	}
	if hasPaletteItem(m, "board:"+canonical(t, plain)) {
		t.Error("an unmarked note with headings and tasks was discovered as a board")
	}
	if !hasPaletteItem(m, "note:"+canonical(t, plain)) {
		t.Error("the unmarked note stopped being searchable as a note")
	}
	if m.palette.scanning {
		t.Error("discovery stayed active after every authorized path was examined")
	}
	if m.palette.total == 0 {
		t.Error("no discovery progress was recorded")
	}
}

func TestPaletteDiscoveryPreservesHighlightAndKeepsSearchResponsive(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	for index := 0; index < 140; index++ {
		writeNote(t, vault, fmt.Sprintf("Note %03d.md", index), "# Note\n")
	}
	board := writeNote(t, vault, "Board.md", "---\nkanban-plugin: board\n---\n## A\n- [ ] One\n")
	m := newLegacyTestModel(t, Options{Paths: []string{vault}})

	cmd := m.openPalette()
	if cmd == nil {
		t.Fatal("opening the palette did not start background board discovery")
	}
	if m.palette.total <= paletteDiscoveryBatchSize {
		t.Fatalf("discovery total = %d, want more than one batch", m.palette.total)
	}
	if !strings.Contains(m.View().Content, "Indexing") {
		t.Error("the palette does not report indexing progress")
	}
	// Command search and keyboard navigation work before any board result
	// arrives.
	typeText(m, "board")
	if len(m.rankedPaletteItems()) < 2 {
		t.Fatalf("ranked command results = %d, want the catalog usable during discovery", len(m.rankedPaletteItems()))
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyDown})
	items := m.rankedPaletteItems()
	highlighted := items[m.palette.cursor].ID
	if highlighted == "" {
		t.Fatal("no palette row was highlighted")
	}

	if _, err := os.Stat(board); err != nil {
		t.Fatal(err)
	}
	// Feed only the first batch, then check the manual highlight survived the
	// arrival of new results.
	first := cmd()
	_, cmd = m.Update(first)
	if cmd == nil {
		t.Fatal("the first discovery batch did not schedule the next batch")
	}
	if m.palette.scanning != (m.palette.scanned < m.palette.total) {
		t.Errorf("scanning = %v at %d/%d", m.palette.scanning, m.palette.scanned, m.palette.total)
	}
	if got := m.rankedPaletteItems()[m.palette.cursor].ID; got != highlighted {
		t.Errorf("highlight = %q after a discovery batch, want the manually chosen %q", got, highlighted)
	}

	// Drain the remaining batches using the palette's own command chain.
	drivePaletteDiscovery(t, m, cmd)
	if got := m.rankedPaletteItems()[m.palette.cursor].ID; got != highlighted {
		t.Errorf("highlight = %q after discovery finished, want %q", got, highlighted)
	}
	if !hasPaletteItem(m, "board:"+canonical(t, board)) {
		t.Error("the marked vault board was not discovered")
	}
	if strings.Contains(m.View().Content, "Indexing") {
		t.Error("the palette still reports indexing after discovery finished")
	}
}

func TestPaletteIgnoresDiscoveryResultsFromAnEarlierPalette(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	board := writeNote(t, vault, "Board.md", "---\nkanban-plugin: board\n---\n## A\n")
	m := newLegacyTestModel(t, Options{Paths: []string{vault}})

	stale := m.openPalette()
	if stale == nil {
		t.Fatal("opening the palette did not start background board discovery")
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.palette != nil {
		t.Fatal("Escape did not close the palette")
	}
	fresh := m.openPalette()
	if fresh == nil {
		t.Fatal("reopening the palette did not start discovery again")
	}
	if hasPaletteItem(m, "board:"+canonical(t, board)) {
		t.Fatal("the fresh palette included a board before discovery ran")
	}

	// A result produced for the earlier palette must not merge into this one.
	msg := stale()
	if _, next := m.Update(msg); next != nil {
		t.Error("stale discovery scheduled another batch")
	}
	if hasPaletteItem(m, "board:"+canonical(t, board)) || rankedPaletteHas(m, "board:"+canonical(t, board)) {
		t.Error("discovery results from the earlier palette were merged")
	}

	drivePaletteDiscovery(t, m, fresh)
	if !hasPaletteItem(m, "board:"+canonical(t, board)) {
		t.Error("the current palette never received its discovery result")
	}
}

func TestPaletteDiscoveryStopsWhenThePaletteCloses(t *testing.T) {
	dir := t.TempDir()
	m := newLegacyTestModel(t, Options{})
	var reads atomic.Int64
	m.paletteProbe = func(string) bool {
		reads.Add(1)
		return false
	}
	for index := 0; index < 200; index++ {
		m.authorized = append(m.authorized, filepath.Join(dir, fmt.Sprintf("Note %03d.md", index)))
	}

	cmd := m.openPalette()
	if cmd == nil {
		t.Fatal("opening the palette did not start background board discovery")
	}
	token := m.paletteToken
	if token == nil {
		t.Fatal("no cancellation token was recorded")
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if !token.cancelled() {
		t.Fatal("closing the palette did not cancel discovery")
	}
	msg, ok := cmd().(paletteDiscoveryMsg)
	if !ok || !msg.canceled {
		t.Fatalf("discovery command = %#v, want a canceled result", msg)
	}
	if reads.Load() != 0 {
		t.Fatalf("discovery examined %d files after the palette closed", reads.Load())
	}

	// A batch already in flight is stopped before it examines the next file.
	cmd = m.openPalette()
	token = m.paletteToken
	if cmd == nil || token == nil {
		t.Fatal("second palette open did not start discovery")
	}
	first := cmd()
	if first.(paletteDiscoveryMsg).done {
		t.Fatal("the fixture did not need a second batch")
	}
	_, next := m.Update(first)
	if next == nil {
		t.Fatal("the first batch did not schedule the next one")
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	reads.Store(0)
	second := next().(paletteDiscoveryMsg)
	if !second.canceled {
		t.Fatal("the pending batch kept scanning after the palette closed")
	}
	if reads.Load() != 0 {
		t.Fatalf("the pending batch examined %d files after cancellation", reads.Load())
	}
}

func TestPaletteEmptyQueryCapsRecentsAndKeepsThemSearchable(t *testing.T) {
	dir := t.TempDir()
	m := newLegacyTestModel(t, Options{})
	paths := make([]string, 0, 8)
	for index := 1; index <= 8; index++ {
		path := writeNote(t, dir, fmt.Sprintf("Board %02d.md", index), "---\nkanban-plugin: board\n---\n## A\n")
		paths = append(paths, path)
		m.ws.RecordRecentBoard(path, "")
	}

	cmd := m.openPalette()
	drivePaletteDiscovery(t, m, cmd)

	var shown []string
	for _, item := range m.rankedPaletteItems() {
		if item.Kind == "Board" && item.Recent {
			shown = append(shown, item.Title)
		}
	}
	want := []string{"Board 08", "Board 07", "Board 06", "Board 05", "Board 04"}
	if strings.Join(shown, ",") != strings.Join(want, ",") {
		t.Fatalf("empty-query recents = %v, want the five most recent in order %v", shown, want)
	}
	oldest := paths[0]
	if rankedPaletteHas(m, "board:"+oldest) {
		t.Error("the empty-query list still shows a recent beyond the five-row limit")
	}
	if rankedPaletteHas(m, "recent-remove:"+oldest) {
		t.Error("the empty-query list still shows the Remove from Recents action for a hidden recent")
	}
	if !hasPaletteItem(m, "board:"+oldest) {
		t.Error("capping the opening list discarded the searchable recent history")
	}

	// The retained history stays searchable and can still be opened.
	typeText(m, "board 01")
	if !rankedPaletteHas(m, "board:"+oldest) {
		t.Fatal("typing a query did not search every recent board")
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.screen != ScreenBoard || m.board == nil || canonical(t, m.board.path) != canonical(t, oldest) {
		t.Fatalf("opening a capped recent: screen=%v board=%#v", m.screen, m.board)
	}
}

func TestPaletteRequiresAFreshSelectionWhenABoardChangesBeforeActivation(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## A\n- [ ] One\n")
	m := newLegacyTestModel(t, Options{})
	m.ws.RecordRecentBoard(boardPath, "")
	m.openPalette()
	typeText(m, "board")
	item := paletteItemByID(m, "board:"+boardPath)
	if item == nil || !item.Enabled {
		t.Fatalf("board row = %#v, want an enabled result", item)
	}
	if err := os.WriteFile(boardPath, []byte("# The marker was removed\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModePalette {
		t.Fatalf("mode = %v, want the palette to stay open for a fresh selection", m.mode)
	}
	if m.board != nil {
		t.Error("a board that lost its marker was opened")
	}
	if !strings.Contains(strings.ToLower(m.message), "choose another result") {
		t.Errorf("message = %q, want a report that the highlighted board changed", m.message)
	}
	if !strings.Contains(m.View().Content, "Choose another result") {
		t.Errorf("the open palette does not show the notice:\n%s", m.View().Content)
	}
	if item := paletteItemByID(m, "board:"+boardPath); item == nil || item.Enabled {
		t.Errorf("board row = %#v, want it disabled after the failed activation", item)
	}
}

func TestPaletteCloseBoardOnlyListsOpenBoards(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	if err := os.MkdirAll(filepath.Join(vault, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	openBoard := writeNote(t, vault, "Open Board.md", "---\nkanban-plugin: board\n---\n## To do\n")
	recentBoard := writeNote(t, vault, "Recent Board.md", "---\nkanban-plugin: board\n---\n## To do\n")
	discoveredBoard := writeNote(t, vault, "Discovered Board.md", "---\nkanban-plugin: board\n---\n## To do\n")
	ws := workspace.New()
	ws.AddVault("vault-1", vault)
	ws.RecordOpenBoard(openBoard, "Open Board")
	ws.RecordRecentBoard(recentBoard, "Recent Board")
	workspacePath := filepath.Join(dir, "workspace.json")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	m := newTestModelAt(t, workspacePath, Options{})
	cmd := press(m, tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	if m.mode != ModePalette || m.palette == nil {
		t.Fatalf("Ctrl+P did not open the command palette: mode=%v", m.mode)
	}
	drivePaletteDiscovery(t, m, cmd)
	for _, path := range []string{openBoard, recentBoard, discoveredBoard} {
		if !hasPaletteItem(m, "board:"+path) && !hasPaletteItem(m, "board:"+cleanPalettePath(path)) {
			t.Fatalf("palette lost Board row for %s", filepath.Base(path))
		}
	}
	if !hasPaletteItem(m, "board-close:"+openBoard) {
		t.Fatalf("open board lost its Close board command: %#v", m.palette.items)
	}
	for _, path := range []string{recentBoard, discoveredBoard} {
		if hasPaletteItem(m, "board-close:"+path) || hasPaletteItem(m, "board-close:"+cleanPalettePath(path)) {
			t.Errorf("palette created Close board command for non-open board %s", filepath.Base(path))
		}
	}
	typeText(m, "close")
	items := m.rankedPaletteItems()
	if len(items) != 1 || !strings.Contains(items[0].ID, openBoard) || items[0].Kind != "Command" {
		t.Fatalf("query close items = %#v, want only the open board Close board command", items)
	}
	if !strings.Contains(items[0].Title, "Close board: Open Board") {
		t.Fatalf("Close board title = %q, want Open Board", items[0].Title)
	}
}

func TestPaletteDiscoveryOmitsBoardsAboveTheSupportedFileLimit(t *testing.T) {
	vault := t.TempDir()
	writeNote(t, vault, "Huge board.md", "---\nkanban-plugin: board\n---\n## Lane\n"+strings.Repeat("x", 6<<20))
	m := newLegacyTestModel(t, Options{Paths: []string{vault}})
	drivePaletteDiscovery(t, m, m.openPaletteWithQuery("Huge board"))
	for _, item := range m.rankedPaletteItems() {
		if item.Kind == "Board" {
			t.Fatalf("discovery exposed a board the terminal cannot read: %+v", item)
		}
	}
}
