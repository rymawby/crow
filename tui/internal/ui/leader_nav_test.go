package ui

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/workspace"
)

// recordingOpener captures explicit application opens without launching any
// installed application.
type recordingOpener struct {
	paths []string
	urls  []string
}

func (o *recordingOpener) OpenPath(path string) error {
	o.paths = append(o.paths, path)
	return nil
}

func (o *recordingOpener) OpenURL(rawURL string) error {
	o.urls = append(o.urls, rawURL)
	return nil
}

func boardFixture(t *testing.T, dir, name, tasks string) string {
	t.Helper()
	return writeNote(t, dir, name, "---\nkanban-plugin: board\n---\n## To do\n"+tasks)
}

func openLeaderFor(t *testing.T, m *Model) {
	t.Helper()
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if m.mode != ModeLeader {
		t.Fatalf("Space did not open the leader menu: mode=%v message=%q", m.mode, m.message)
	}
}

// leaderPageLabels returns the visible rows of the current leader page so a
// test can assert on the menu contract rather than unrelated screen text.
func leaderPageLabels(t *testing.T, m *Model) []string {
	t.Helper()
	if m.leader == nil || len(m.leader.pages) == 0 {
		t.Fatalf("no leader page is open")
	}
	page := m.leader.pages[len(m.leader.pages)-1]
	labels := make([]string, 0, len(page.items))
	for _, item := range page.items {
		labels = append(labels, item.key+" "+item.label)
	}
	return labels
}

func hasLeaderRow(m *Model, key, labelPart string) bool {
	if m.leader == nil || len(m.leader.pages) == 0 {
		return false
	}
	for _, item := range m.leader.pages[len(m.leader.pages)-1].items {
		if item.key == key && strings.Contains(item.label, labelPart) {
			return true
		}
	}
	return false
}

func TestLeaderOpensLinkedBoardFromWorkspaceNote(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	child := boardFixture(t, dir, "Child Board.md", "- [ ] Child task\n")
	source := "# Parent\n\nSee [[Child Board]].\n"
	parent := writeNote(t, dir, "Parent.md", source)
	m := newLegacyTestModel(t, Options{Paths: []string{parent, dir}})

	openLeaderFor(t, m)
	if view := m.View().Content; !strings.Contains(view, "Open as Kanban board") {
		t.Fatalf("the leader did not offer the linked board:\n%s", view)
	}
	if !hasLeaderRow(m, "k", "Open as Kanban board") {
		t.Fatalf("the linked board row is absent: %v", leaderPageLabels(t, m))
	}
	typeText(m, "k")
	if m.screen != ScreenBoard || m.board == nil || !samePathish(m.board.path, child) {
		t.Fatalf("Space k did not open the linked board: screen=%v board=%v", m.screen, m.board)
	}
	if got := readFile(t, parent); got != source {
		t.Fatalf("opening the linked board rewrote the note:\n%s", got)
	}
}

func TestLeaderLinkedBoardShortlistExcludesTheCurrentBoard(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	boardFixture(t, dir, "Child A.md", "- [ ] A task\n")
	childB := boardFixture(t, dir, "Child B.md", "- [ ] B task\n")
	parent := boardFixture(t, dir, "Parent.md", "- [ ] Pick [[Child A]] or [[Child B]] and [[Parent]]\n")
	m := newLegacyTestModel(t, Options{Paths: []string{parent, dir}})
	if m.screen != ScreenBoard {
		t.Fatalf("the marked parent board did not open: screen=%v", m.screen)
	}

	openLeaderFor(t, m)
	typeText(m, "k")
	if !hasLeaderRow(m, "1", "Child A") || !hasLeaderRow(m, "2", "Child B") {
		t.Fatalf("the shortlist did not list both linked boards: %v", leaderPageLabels(t, m))
	}
	for _, item := range m.leader.pages[len(m.leader.pages)-1].items {
		if strings.Contains(item.label, "Parent") {
			t.Fatalf("the shortlist offered the current board: %v", leaderPageLabels(t, m))
		}
	}
	typeText(m, "2")
	if m.screen != ScreenBoard || m.board == nil || !samePathish(m.board.path, childB) {
		t.Fatalf("selecting the shortlist row did not open Child B: screen=%v board=%v", m.screen, m.board)
	}
}

func TestLeaderLinkedBoardSelectionRevalidatesTheTarget(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	child := boardFixture(t, dir, "Child.md", "- [ ] Child task\n")
	source := "# Parent\n\nSee [[Child]].\n"
	parent := writeNote(t, dir, "Parent.md", source)
	m := newLegacyTestModel(t, Options{Paths: []string{parent, dir}})

	openLeaderFor(t, m)
	if err := os.Remove(child); err != nil {
		t.Fatal(err)
	}
	typeText(m, "k")
	if m.screen == ScreenBoard {
		t.Fatal("a vanished linked board was opened")
	}
	if !strings.Contains(strings.ToLower(m.message), "card changed") {
		t.Fatalf("no stale-target message was shown: %q", m.message)
	}
	if got := readFile(t, parent); got != source {
		t.Fatalf("the stale selection rewrote the note:\n%s", got)
	}
}

func TestLeaderBoardShortlistRejectsAChangedCardRevision(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	boardFixture(t, dir, "Child.md", "- [ ] Child task\n")
	parent := writeNote(t, dir, "Parent.md", "# Parent\n\nSee [[Child]].\n")
	m := newLegacyTestModel(t, Options{Paths: []string{parent, dir}})

	openLeaderFor(t, m)
	writeNote(t, dir, "Parent.md", "# Parent\n\nSee [[Child]] with an external edit.\n")
	m.refresh()
	typeText(m, "k")
	if m.screen == ScreenBoard {
		t.Fatal("the changed card opened a board from the stale menu")
	}
	if !strings.Contains(strings.ToLower(m.message), "reopen") {
		t.Fatalf("the stale menu did not ask the user to reopen it: %q", m.message)
	}
}

func TestLeaderAppsOffersVaultObsidianAndDefaultEditor(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	source := "# Alpha card\n"
	note := writeNote(t, dir, filepath.Join("Notes", "Alpha.md"), source)
	opener := &recordingOpener{}
	m := newLegacyTestModel(t, Options{
		Paths:             []string{note, dir},
		Opener:            opener,
		ObsidianAvailable: func() bool { return true },
	})

	openLeaderFor(t, m)
	typeText(m, "a")
	if m.mode != ModeLeader {
		t.Fatalf("Apps did not open as a leader group: mode=%v message=%q", m.mode, m.message)
	}
	for _, want := range []struct{ key, label string }{
		{"t", "T3 Code"},
		{"o", "Obsidian"},
		{"e", "Open in default editor"},
	} {
		if !hasLeaderRow(m, want.key, want.label) {
			t.Fatalf("Apps is missing %q: %v", want.label, leaderPageLabels(t, m))
		}
	}
	typeText(m, "o")
	want := "obsidian://open?vault=" + filepath.Base(dir) + "&file=Notes/Alpha"
	if len(opener.urls) != 1 || opener.urls[0] != want {
		t.Fatalf("Obsidian URL = %#v, want %q", opener.urls, want)
	}
	if got := readFile(t, note); got != source {
		t.Fatalf("opening Obsidian rewrote the note: %q", got)
	}

	openLeaderFor(t, m)
	typeText(m, "ae")
	if len(opener.paths) != 1 || !samePathish(opener.paths[0], note) {
		t.Fatalf("default editor paths = %#v, want %q", opener.paths, note)
	}
	if got := readFile(t, note); got != source {
		t.Fatalf("opening the default editor rewrote the note: %q", got)
	}
}

func TestLeaderAppsOmitsObsidianOutsideAVaultOrWhenUnavailable(t *testing.T) {
	t.Run("outside a vault", func(t *testing.T) {
		note := writeNote(t, t.TempDir(), "Alpha.md", "# Alpha\n")
		opener := &recordingOpener{}
		m := newLegacyTestModel(t, Options{Paths: []string{note}, Opener: opener, ObsidianAvailable: func() bool { return true }})
		openLeaderFor(t, m)
		typeText(m, "a")
		if m.mode != ModeLeader {
			t.Fatalf("Apps did not open: mode=%v message=%q", m.mode, m.message)
		}
		if hasLeaderRow(m, "o", "Obsidian") {
			t.Fatalf("Obsidian was offered outside a vault: %v", leaderPageLabels(t, m))
		}
		if !hasLeaderRow(m, "e", "Open in default editor") {
			t.Fatalf("the default editor row was omitted: %v", leaderPageLabels(t, m))
		}
		typeText(m, "o")
		if len(opener.urls) != 0 {
			t.Fatalf("pressing o opened %#v", opener.urls)
		}
	})

	t.Run("Obsidian unavailable", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, ".obsidian"), 0o700); err != nil {
			t.Fatal(err)
		}
		note := writeNote(t, dir, "Alpha.md", "# Alpha\n")
		m := newLegacyTestModel(t, Options{Paths: []string{note, dir}, Opener: &recordingOpener{}, ObsidianAvailable: func() bool { return false }})
		openLeaderFor(t, m)
		typeText(m, "a")
		if m.mode != ModeLeader {
			t.Fatalf("Apps did not open: mode=%v message=%q", m.mode, m.message)
		}
		if hasLeaderRow(m, "o", "Obsidian") {
			t.Fatalf("Obsidian was offered while unavailable: %v", leaderPageLabels(t, m))
		}
	})
}

func TestLeaderAppsOnABoardTaskTargetsTheOwningBoard(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	board := boardFixture(t, dir, "Board.md", "- [ ] Plain task\n")
	opener := &recordingOpener{}
	m := newLegacyTestModel(t, Options{Paths: []string{board, dir}, Opener: opener, ObsidianAvailable: func() bool { return true }})
	if m.screen != ScreenBoard {
		t.Fatalf("the board did not open: screen=%v", m.screen)
	}

	openLeaderFor(t, m)
	typeText(m, "ao")
	want := "obsidian://open?vault=" + filepath.Base(dir) + "&file=Board"
	if len(opener.urls) != 1 || opener.urls[0] != want {
		t.Fatalf("Obsidian URL = %#v, want %q", opener.urls, want)
	}

	openLeaderFor(t, m)
	typeText(m, "ae")
	if len(opener.paths) != 1 || !samePathish(opener.paths[0], board) {
		t.Fatalf("default editor paths = %#v, want the owning board %q", opener.paths, board)
	}
}

func TestLeaderAppsRejectsAVanishedSource(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	opener := &recordingOpener{}
	m := newLegacyTestModel(t, Options{Paths: []string{note}, Opener: opener})

	openLeaderFor(t, m)
	typeText(m, "a")
	if m.mode != ModeLeader {
		t.Fatalf("Apps did not open: mode=%v message=%q", m.mode, m.message)
	}
	if !hasLeaderRow(m, "e", "Open in default editor") {
		t.Fatalf("the default editor row is absent: %v", leaderPageLabels(t, m))
	}
	if err := os.Remove(note); err != nil {
		t.Fatal(err)
	}
	typeText(m, "e")
	if len(opener.paths) != 0 {
		t.Fatalf("a vanished source was opened: %#v", opener.paths)
	}
	message := strings.ToLower(m.message)
	if !strings.Contains(message, "missing") && !strings.Contains(message, "changed") {
		t.Fatalf("no stale or missing-source message was shown: %q", m.message)
	}
}

func TestLeaderOpensAWorkspaceCardThatIsItselfABoard(t *testing.T) {
	dir := t.TempDir()
	source := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Own task\n"
	board := writeNote(t, dir, "Own Board.md", source)
	workspacePath := filepath.Join(dir, "workspace.json")
	ws := workspace.New()
	ws.AddFile("own-board", board, "")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	m := newLegacyTestModelAt(t, workspacePath, Options{})
	if m.screen != ScreenWorkspace {
		t.Fatalf("the board membership did not load as a workspace card: screen=%v", m.screen)
	}
	openLeaderFor(t, m)
	if !hasLeaderRow(m, "k", "Open as Kanban board") {
		t.Fatalf("a board card with columns did not offer itself: %v", leaderPageLabels(t, m))
	}
	typeText(m, "k")
	if m.screen != ScreenBoard || m.board == nil || !samePathish(m.board.path, board) {
		t.Fatalf("the card did not open as its own board: screen=%v board=%v", m.screen, m.board)
	}
	if got := readFile(t, board); got != source {
		t.Fatalf("opening the card as a board rewrote it:\n%s", got)
	}
}

func TestLeaderOmitsTheBoardRowForAZeroColumnCardWithoutLinks(t *testing.T) {
	dir := t.TempDir()
	empty := writeNote(t, dir, "Empty Board.md", "---\nkanban-plugin: board\n---\n")
	workspacePath := filepath.Join(dir, "workspace.json")
	ws := workspace.New()
	ws.AddFile("empty-board", empty, "")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	m := newLegacyTestModelAt(t, workspacePath, Options{})
	if m.screen != ScreenWorkspace {
		t.Fatalf("the board membership did not load as a workspace card: screen=%v", m.screen)
	}
	openLeaderFor(t, m)
	if hasLeaderRow(m, "k", "Open as Kanban board") {
		t.Fatalf("a zero-column card without links offered a board row: %v", leaderPageLabels(t, m))
	}
	typeText(m, "k")
	if m.mode != ModeNormal || m.screen != ScreenWorkspace {
		t.Fatalf("pressing k for an absent row changed focus: mode=%v screen=%v", m.mode, m.screen)
	}
}

func TestLeaderOpenBoardsClosesANonCurrentBoard(t *testing.T) {
	dir := t.TempDir()
	first := boardFixture(t, dir, "First.md", "- [ ] First task\n")
	second := boardFixture(t, dir, "Second.md", "- [ ] Second task\n")
	m := newLegacyTestModel(t, Options{Paths: []string{first}})
	if err := m.openBoard(second, true); err != nil {
		t.Fatal(err)
	}

	openLeaderFor(t, m)
	typeText(m, "oc")
	if m.mode != ModeLeader {
		t.Fatalf("the close submenu did not open: mode=%v", m.mode)
	}
	if !hasLeaderRow(m, "1", "First") {
		t.Fatalf("the close submenu did not list the non-current board: %v", leaderPageLabels(t, m))
	}
	typeText(m, "1")
	if m.screen != ScreenBoard || m.board == nil || !samePathish(m.board.path, second) {
		t.Fatalf("closing a non-current board changed the active board: screen=%v board=%v", m.screen, m.board)
	}
	if len(m.ws.OpenBoards) != 1 || !samePathish(m.ws.OpenBoards[0].Path, second) {
		t.Fatalf("open boards = %+v, want only Second", m.ws.OpenBoards)
	}
	if _, err := os.Stat(first); err != nil {
		t.Fatalf("closing a non-current board deleted its file: %v", err)
	}
}

func TestObsidianAppURLEscapesTheVaultNameAndKeepsNoteSeparators(t *testing.T) {
	root := filepath.Join(t.TempDir(), "My Vault")
	if err := os.MkdirAll(filepath.Join(root, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	note := writeNote(t, root, filepath.Join("Notes", "Alpha card.md"), "# Alpha\n")
	m := newLegacyTestModel(t, Options{Paths: []string{note, root}, ObsidianAvailable: func() bool { return true }})
	got, ok := m.obsidianAppURL(note)
	if !ok {
		t.Fatal("a vault note did not resolve an Obsidian URL")
	}
	want := "obsidian://open?vault=My%20Vault&file=Notes/Alpha%20card"
	if got != want {
		t.Fatalf("URL = %q, want %q", got, want)
	}
}

func TestPaginatedBoardShortlistKeepsOriginalNumbers(t *testing.T) {
	var targets []boardTarget
	for index := 1; index <= 11; index++ {
		targets = append(targets, boardTarget{path: "/boards/" + strconv.Itoa(index) + ".md", title: "Board " + strconv.Itoa(index)})
	}
	page := boardLeaderDestinations(targets)
	if len(page) != 10 || page[9].key != "0" || page[9].label != "More boards" {
		t.Fatalf("first page = %#v", page)
	}
	second := page[9].children
	if len(second) != 2 || second[0].key != "1" || !strings.Contains(second[0].label, "10  Board 10") ||
		second[1].key != "2" || !strings.Contains(second[1].label, "11  Board 11") {
		t.Fatalf("second page = %#v", second)
	}
	if second[0].action != "board-open:/boards/10.md" {
		t.Fatalf("paged action = %q", second[0].action)
	}
}

func TestLeaderOpenBoardsSwitchesClosesAndGoesBack(t *testing.T) {
	dir := t.TempDir()
	first := boardFixture(t, dir, "First.md", "- [ ] First task\n")
	second := boardFixture(t, dir, "Second.md", "- [ ] Second task\n")
	m := newLegacyTestModel(t, Options{Paths: []string{first}})
	if err := m.openBoard(second, true); err != nil {
		t.Fatal(err)
	}

	openLeaderFor(t, m)
	typeText(m, "o")
	if m.mode != ModeLeader {
		t.Fatalf("Open boards did not open as a leader group: mode=%v message=%q", m.mode, m.message)
	}
	for _, want := range []struct{ key, label string }{
		{"1", "First"},
		{"2", "Second"},
		{"b", "Go back"},
		{"x", "Close current board"},
	} {
		if !hasLeaderRow(m, want.key, want.label) {
			t.Fatalf("Open boards is missing %q: %v", want.label, leaderPageLabels(t, m))
		}
	}
	typeText(m, "1")
	if m.screen != ScreenBoard || m.board == nil || !samePathish(m.board.path, first) {
		t.Fatalf("selecting an open board did not switch to it: screen=%v board=%v", m.screen, m.board)
	}

	openLeaderFor(t, m)
	typeText(m, "ox")
	if m.screen != ScreenBoard || m.board == nil || !samePathish(m.board.path, second) {
		t.Fatalf("closing the current board did not open the last remaining board: screen=%v board=%v", m.screen, m.board)
	}
	if len(m.ws.OpenBoards) != 1 || !samePathish(m.ws.OpenBoards[0].Path, second) {
		t.Fatalf("open boards after close = %+v", m.ws.OpenBoards)
	}
	if _, err := os.Stat(first); err != nil {
		t.Fatalf("closing the board entry deleted its file: %v", err)
	}

	// A second close returns to the workspace and leaves an empty list.
	openLeaderFor(t, m)
	typeText(m, "ox")
	if m.screen != ScreenWorkspace {
		t.Fatalf("closing the last open board did not return to the workspace: screen=%v", m.screen)
	}
	if len(m.ws.OpenBoards) != 0 {
		t.Fatalf("open boards after closing all = %+v", m.ws.OpenBoards)
	}

	// History still retraces explicitly opened boards even after the list is
	// empty; it never deletes a file.
	openLeaderFor(t, m)
	typeText(m, "ob")
	if m.screen != ScreenBoard || m.board == nil || !samePathish(m.board.path, second) {
		t.Fatalf("Go back did not retrace the previous board: screen=%v board=%v", m.screen, m.board)
	}
}

func TestLeaderBoardTargetsTreatsUnmarkedHeadingsAsOrdinaryMarkdown(t *testing.T) {
	dir := t.TempDir()
	child := boardFixture(t, dir, "Child.md", "- [ ] Child task\n")
	note := writeNote(t, dir, "Source.md", "# Source\n## Ordinary heading\n[[Child]]\n")
	m := newLegacyTestModel(t, Options{Paths: []string{dir, note}})
	targets := m.leaderBoardTargets()
	if len(targets) != 1 || canonical(t, targets[0].path) != canonical(t, child) {
		t.Fatalf("targets = %+v, want linked marked board only", targets)
	}
}
