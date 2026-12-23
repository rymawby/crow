package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/markdown"
	"crow/tui/internal/workspace"
)

func TestEnterOpensDetailAndEscapeReturnsToBoard(t *testing.T) {
	dir := t.TempDir()
	alpha := writeNote(t, dir, "alpha.md", "# Alpha\n\nBody alpha\n")
	work := writeNote(t, dir, "work.md", "---\nstatus: work\n---\n# Work item\nBody work\n")
	m := newLegacyTestModel(t, Options{Paths: []string{alpha, work}})
	if m.screen != ScreenWorkspace {
		t.Fatalf("screen = %v, want workspace", m.screen)
	}
	if focus := m.focusedCard(); focus == nil || focus.Projection.Title != "Alpha" {
		t.Fatalf("focus = %#v, want Alpha", focus)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModeDetail {
		t.Fatalf("mode = %v, want detail", m.mode)
	}
	if !strings.Contains(m.View().Content, "Body alpha") {
		t.Error("detail does not show the note body")
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.mode != ModeNormal || m.screen != ScreenWorkspace {
		t.Fatalf("after escape: mode=%v screen=%v", m.mode, m.screen)
	}
	if !strings.Contains(m.View().Content, "Backlog") {
		t.Error("workspace board did not return")
	}
}

func TestShiftMoveWritesWorkspacePlacementOnly(t *testing.T) {
	dir := t.TempDir()
	alpha := writeNote(t, dir, "alpha.md", "# Alpha\n\nSource alpha\n")
	m := newLegacyTestModel(t, Options{Paths: []string{alpha}})
	before, err := os.ReadFile(alpha)
	if err != nil {
		t.Fatal(err)
	}
	press(m, tea.KeyPressMsg{Code: 'l', Text: "L", Mod: tea.ModShift})
	after, err := os.ReadFile(alpha)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("moving a workspace card changed the source note")
	}
	file, ok := m.ws.File(m.cards[0].Membership.ID)
	if !ok || file.Override != markdown.Backlog {
		t.Fatalf("override = %#v, want backlog", file)
	}
	reloaded := newLegacyTestModelAt(t, m.workspacePath, Options{})
	if got := reloaded.cardByTitle("Alpha"); got == nil || got.Status != markdown.Backlog {
		t.Fatalf("reloaded placement = %#v, want Backlog", got)
	}
}

func TestBoardMoveRemoveAndSettingsPreservation(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n  alpha detail\n- [x] Finished\n## Done\n- [ ] Beta\n\n%% kanban:settings\n```\n{\"kanban-plugin\":\"board\"}\n```\n%%\n")
	linked := writeNote(t, dir, "Linked.md", "# Linked\n")
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	if m.screen != ScreenBoard || m.board == nil {
		t.Fatalf("screen = %v, want board", m.screen)
	}
	if len(m.ws.Files) != 0 {
		t.Errorf("opening a board added workspace memberships: %#v", m.ws.Files)
	}
	if !strings.Contains(m.View().Content, "Alpha") || !strings.Contains(m.View().Content, "Done") {
		t.Error("board columns/cards were not rendered")
	}
	press(m, tea.KeyPressMsg{Code: 'l', Text: "L", Mod: tea.ModShift})
	text := readFile(t, boardPath)
	if !strings.Contains(text, "## Done\n- [ ] Alpha\n  alpha detail\n- [ ] Beta") {
		t.Errorf("moved board = %q, want Alpha at the top of Done", text)
	}
	if !strings.Contains(text, "%% kanban:settings") {
		t.Error("board settings block was lost")
	}
	if linkedText := readFile(t, linked); linkedText != "# Linked\n" {
		t.Error("moving a board card changed a linked note")
	}

	// Select Alpha and remove it through the contextual action menu and confirmation.
	m.rebuildBoard(boardPath)
	m.board.selection = position{Col: 1, Row: 0}
	press(m, tea.KeyPressMsg{Code: 'm', Text: "m"})
	if m.mode != ModeAction {
		t.Fatalf("mode = %v, want action menu", m.mode)
	}
	if !selectActionById(t, m, "remove-card") {
		t.Fatal("remove-card action was not available")
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModeConfirm {
		t.Fatalf("mode = %v, want confirmation", m.mode)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	text = readFile(t, boardPath)
	if strings.Contains(text, "Alpha") {
		t.Errorf("board still contains the removed card: %q", text)
	}
	if !strings.Contains(text, "- [ ] Beta") || !strings.Contains(text, "- [x] Finished") {
		t.Error("removing one card changed another card")
	}
	if _, err := os.Stat(linked); err != nil {
		t.Fatalf("linked note disappeared: %v", err)
	}
}

func TestExternalBoardChangeBlocksMoveWithoutOverwriting(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## One\n- [ ] Alpha\n## Two\n")
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	external := readFile(t, boardPath) + "- [ ] External\n"
	if err := os.WriteFile(boardPath, []byte(external), 0o600); err != nil {
		t.Fatal(err)
	}
	press(m, tea.KeyPressMsg{Code: 'l', Text: "L", Mod: tea.ModShift})
	if got := readFile(t, boardPath); got != external {
		t.Errorf("board was overwritten: %q", got)
	}
	if !strings.Contains(strings.ToLower(m.message), "changed") {
		t.Errorf("message = %q, want a changed-on-disk warning", m.message)
	}
}

func TestViewportFollowsFocusAtNarrowAndWideSizes(t *testing.T) {
	dir := t.TempDir()
	var paths []string
	for index, status := range []markdown.Workflow{markdown.Triage, markdown.Backlog, markdown.Work, markdown.Done, markdown.Archive} {
		content := "# Card " + status.Label() + "\n\nPreview\n"
		if status != markdown.Triage {
			content = "---\nstatus: " + string(status) + "\n---\n" + content
		}
		paths = append(paths, writeNote(t, dir, strings.ReplaceAll(string(status), " ", "-")+".md", content))
		_ = index
	}
	m := newLegacyTestModel(t, Options{Paths: paths})
	m.Update(tea.WindowSizeMsg{Width: 44, Height: 18})
	for i := 0; i < 4; i++ {
		press(m, tea.KeyPressMsg{Code: tea.KeyRight})
	}
	if !strings.Contains(m.View().Content, "Card Archive") {
		t.Errorf("narrow view does not follow focus:\n%s", m.View().Content)
	}
	if m.colStart == 0 {
		t.Error("narrow viewport did not scroll horizontally")
	}
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 12})
	if got := m.visibleColumnCount(); got != 1 {
		t.Errorf("visible columns at width 30 = %d, want 1", got)
	}
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 30})
	if m.colStart < 0 || m.colStart+m.visibleColumnCount() > len(markdown.Workflows) {
		t.Errorf("wide viewport window = %d+%d", m.colStart, m.visibleColumnCount())
	}
}

func TestVerticalScrollFollowsFocus(t *testing.T) {
	dir := t.TempDir()
	var paths []string
	for i := 0; i < 20; i++ {
		paths = append(paths, writeNote(t, dir, "card-"+string(rune('a'+i))+".md", "# Card "+string(rune('A'+i))+"\n"))
	}
	m := newLegacyTestModel(t, Options{Paths: paths})
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 16})
	for i := 0; i < 15; i++ {
		press(m, tea.KeyPressMsg{Code: tea.KeyDown})
	}
	if m.scroll[0] == 0 {
		t.Error("vertical scroll did not follow focus")
	}
	if !strings.Contains(m.View().Content, "Card P") {
		t.Errorf("focused card is off screen:\n%s", m.View().Content)
	}
}

func TestFilterNarrowsBoardAndEscapeRestores(t *testing.T) {
	dir := t.TempDir()
	alpha := writeNote(t, dir, "alpha.md", "# Alpha\n\nfirst\n")
	beta := writeNote(t, dir, "beta.md", "# Beta\n\nsecond\n")
	m := newLegacyTestModel(t, Options{Paths: []string{alpha, beta}})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	press(m, tea.KeyPressMsg{Code: '/', Text: "/"})
	if m.mode != ModeFilter {
		t.Fatalf("mode = %v, want filter", m.mode)
	}
	typeText(m, "alpha")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModeNormal || m.filter != "alpha" {
		t.Fatalf("filter mode/value = %v/%q", m.mode, m.filter)
	}
	content := m.View().Content
	if !strings.Contains(content, "Alpha") || strings.Contains(content, "Beta") {
		t.Errorf("filtered board = %q", content)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.filter != "" || !strings.Contains(m.View().Content, "Beta") {
		t.Errorf("escape did not clear the filter: %q", m.View().Content)
	}
}

func TestEditorSaveRefreshesCardAndRemovesDraft(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "note.md", "---\nstatus: work\n---\n# Old title\nOld body\n")
	m := newLegacyTestModel(t, Options{Paths: []string{note}})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m.editor = func(path string) tea.Cmd {
		return func() tea.Msg {
			if err := os.WriteFile(path, []byte("# New title\nNew body\n"), 0o600); err != nil {
				t.Error(err)
			}
			return editorFinishedMsg{}
		}
	}
	cmd := press(m, tea.KeyPressMsg{Code: 'e', Text: "e"})
	if cmd == nil {
		t.Fatal("expected an editor command")
	}
	m.Update(cmd())
	if got := readFile(t, note); got != "# New title\nNew body\n" {
		t.Errorf("disk = %q, want edited content", got)
	}
	if len(m.ws.Drafts) != 0 {
		t.Errorf("drafts = %#v, want none after a successful save", m.ws.Drafts)
	}
	if got := m.cardByTitle("New title"); got == nil {
		t.Error("card projection did not refresh after save")
	}
}

func TestConflictRetainsDraftAndNeverOverwritesDisk(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "note.md", "# Note\noriginal\n")
	m := newLegacyTestModel(t, Options{Paths: []string{note}})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m.editor = func(path string) tea.Cmd {
		return func() tea.Msg {
			if err := os.WriteFile(path, []byte("# Note\nlocal draft\n"), 0o600); err != nil {
				t.Error(err)
			}
			if err := os.WriteFile(note, []byte("# Note\nexternal\n"), 0o600); err != nil {
				t.Error(err)
			}
			return editorFinishedMsg{}
		}
	}
	m.Update(press(m, tea.KeyPressMsg{Code: 'e', Text: "e"})())
	if got := readFile(t, note); got != "# Note\nexternal\n" {
		t.Fatalf("disk = %q, want the external version", got)
	}
	if len(m.ws.Drafts) != 1 {
		t.Fatalf("drafts = %#v, want one retained draft", m.ws.Drafts)
	}
	draft := m.ws.Drafts[0]
	content, err := os.ReadFile(draft.DraftPath)
	if err != nil {
		t.Fatalf("retained draft is not readable: %v", err)
	}
	if string(content) != "# Note\nlocal draft\n" {
		t.Errorf("draft = %q, want local edit", content)
	}
	contentView := m.View().Content
	if !strings.Contains(strings.ToLower(contentView), "conflict") || !strings.Contains(contentView, "draft") {
		t.Errorf("view does not explain the retained draft:\n%s", contentView)
	}
}

func TestFixtureLockBlocksEditingAndShowsOwner(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "note.md", "# Note\nbody\n")
	lockPath := filepath.Join(dir, "locks.json")
	if err := os.WriteFile(lockPath, []byte(`[{"path":"`+note+`","owner":"Fixture agent","updated":"today"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newLegacyTestModel(t, Options{Paths: []string{note}, LockPath: lockPath})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	content := m.View().Content
	if !strings.Contains(content, "Locked") || !strings.Contains(content, "Fixture agent") {
		t.Errorf("locked detail does not show owner:\n%s", content)
	}
	called := false
	m.editor = func(path string) tea.Cmd { called = true; return nil }
	press(m, tea.KeyPressMsg{Code: 'e', Text: "e"})
	if called {
		t.Error("editor was launched for a locked card")
	}
	if !strings.Contains(m.message, "Fixture agent") {
		t.Errorf("message = %q, want the lock owner", m.message)
	}
}

func TestPaletteFindsViewsAndOpenBoards(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "note.md", "# Note\n")
	m := newLegacyTestModel(t, Options{Paths: []string{note}})
	press(m, tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	if m.mode != ModePalette {
		t.Fatalf("mode = %v, want palette", m.mode)
	}
	typeText(m, "backlog")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.view != "Backlog" {
		t.Fatalf("view = %q, want Backlog", m.view)
	}
	if !strings.Contains(m.View().Content, "Backlog") {
		t.Error("view did not switch")
	}
}

func TestNewCardCreatesBackingNoteAndMembership(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "notes")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	workspacePath := filepath.Join(dir, "workspace.json")
	ws := workspace.New()
	ws.NewNoteFolder = folder
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	m := newLegacyTestModelAt(t, workspacePath, Options{})
	press(m, tea.KeyPressMsg{Code: 'n', Text: "n"})
	if m.mode != ModePrompt {
		t.Fatalf("mode = %v, want prompt", m.mode)
	}
	typeText(m, "New idea")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	entries, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("notes = %#v, want one new backing note", entries)
	}
	content := readFile(t, filepath.Join(folder, entries[0].Name()))
	if !strings.Contains(content, "New idea") {
		t.Errorf("backing note = %q", content)
	}
	if len(m.ws.Files) != 1 {
		t.Errorf("memberships = %#v, want the new card", m.ws.Files)
	}
	if got := m.cardByTitle("New idea"); got == nil {
		t.Errorf("new card not visible: %#v", m.cards)
	}
}

func TestControlCharactersAreSanitizedInRenderedContent(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "evil.md", "---\ntitle: \"\\u001b[31mevil\\u0007 title\"\n---\n# Ignored\nBody\n")
	m := newLegacyTestModel(t, Options{Paths: []string{note}})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	content := m.View().Content
	if strings.Contains(content, "\x1b") || strings.Contains(content, "\x07") {
		t.Errorf("view contains terminal control characters: %q", content)
	}
	if !strings.Contains(content, "evil") {
		t.Error("sanitized title lost its readable text")
	}
}

func TestAmbiguousWikiLinkIsReportedAndOpenableOnlyWhenResolved(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	writeNote(t, filepath.Join(vault, "a"), "Note.md", "# A\n")
	writeNote(t, filepath.Join(vault, "b"), "Note.md", "# B\n")
	board := writeNote(t, vault, "Board.md", "# Board\nSee [[Note]].\n")
	m := newLegacyTestModel(t, Options{Paths: []string{vault, board}})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !strings.Contains(m.View().Content, "ambiguous") {
		t.Errorf("detail does not report ambiguity:\n%s", m.View().Content)
	}
	press(m, tea.KeyPressMsg{Code: 'l', Text: "l"})
	if m.mode != ModeLinks {
		t.Fatalf("mode = %v, want links", m.mode)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !strings.Contains(strings.ToLower(m.message), "ambiguous") {
		t.Errorf("message = %q, want ambiguity warning", m.message)
	}
}

func TestRemovingMembershipThroughMenuKeepsSourceFile(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "note.md", "# Note\n")
	m := newLegacyTestModel(t, Options{Paths: []string{note}})
	press(m, tea.KeyPressMsg{Code: 'm', Text: "m"})
	if !selectActionById(t, m, "remove-membership") {
		t.Fatal("remove-membership action was not available")
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(m.ws.Files) != 0 || len(m.cards) != 0 {
		t.Errorf("memberships = %#v, cards = %#v", m.ws.Files, m.cards)
	}
	if _, err := os.Stat(note); err != nil {
		t.Fatalf("source note disappeared: %v", err)
	}
}

func TestNativeWorkspaceIsRejectedVisibly(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "workspace.json")
	native := `{"files":[{"id":"x","bookmark":"AQID","path":"/tmp/note.md"}]}`
	if err := os.WriteFile(path, []byte(native), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := New(Options{WorkspacePath: path, NoColor: true})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "macos") {
		t.Fatalf("error = %v, want a native workspace rejection", err)
	}
	after, _ := os.ReadFile(path)
	if string(after) != native {
		t.Error("native workspace was modified")
	}
}

// Helpers.

// newTestModel/newTestModelAt exercise public runtime startup behavior.
func newTestModel(t *testing.T, opts Options) *Model {
	t.Helper()
	dir := t.TempDir()
	opts.WorkspacePath = filepath.Join(dir, "workspace.json")
	opts.NoColor = true
	return newTestModelAt(t, opts.WorkspacePath, opts)
}

func newTestModelAt(t *testing.T, workspacePath string, opts Options) *Model {
	t.Helper()
	opts.WorkspacePath = workspacePath
	opts.NoColor = true
	m, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	finishActiveTabProjectionCmd(t, m, cmd)
	return m
}

// newLegacyTestModel/newLegacyTestModelAt target the retained internal
// aggregate-workspace compatibility surface for legacy domain tests. Public
// startup/route tests use newTestModel/newTestModelAt directly.
func newLegacyTestModel(t *testing.T, opts Options) *Model {
	t.Helper()
	dir := t.TempDir()
	opts.WorkspacePath = filepath.Join(dir, "workspace.json")
	opts.NoColor = true
	return newLegacyTestModelAt(t, opts.WorkspacePath, opts)
}

func newLegacyTestModelAt(t *testing.T, workspacePath string, opts Options) *Model {
	t.Helper()
	m := newTestModelAt(t, workspacePath, opts)
	return enterLegacyTestWorkspace(t, m)
}

func enterLegacyTestWorkspace(t *testing.T, m *Model) *Model {
	t.Helper()
	switch m.screen {
	case ScreenBoard:
		// Old domain tests expect a board opened at startup to back out to the
		// retained internal workspace screen rather than public Inbox.
		m.boardReturn = ScreenWorkspace
	case ScreenLinkage:
		m.linkageReturn = ScreenWorkspace
	case ScreenInbox:
		m.screen = ScreenWorkspace
		m.inboxReturn = ScreenInbox
		m.mode = ModeNormal
		if m.focusedCard() == nil && len(m.cards) > 0 {
			m.selectFirstCard()
		}
		if len(m.cards) == 0 {
			m.setMessage("Empty workspace. Press a to add Markdown, o to open a board, ? for help.", false)
		}
	}
	return m
}

func writeNote(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func press(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	_, cmd := m.Update(msg)
	return cmd
}

func typeText(m *Model, text string) {
	for _, char := range text {
		press(m, tea.KeyPressMsg{Code: char, Text: string(char)})
	}
}

func selectActionById(t *testing.T, m *Model, id string) bool {
	t.Helper()
	if m.actionMenu == nil {
		return false
	}
	for index, item := range m.actionMenu.items {
		if item.ID == id {
			m.actionMenu.cursor = index
			return true
		}
	}
	return false
}

func TestLockArrivingDuringEditKeepsDiskAndDraft(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "note.md", "# Original\n")
	fixture := writeNote(t, dir, "locks.json", "[]")
	m := newLegacyTestModel(t, Options{Paths: []string{note}, LockPath: fixture})
	m.editor = func(path string) tea.Cmd {
		return func() tea.Msg {
			if err := os.WriteFile(path, []byte("# Draft\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(fixture, []byte(`[{"path":"`+note+`","owner":"Fixture owner"}]`), 0o600); err != nil {
				t.Fatal(err)
			}
			return editorFinishedMsg{}
		}
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(press(m, tea.KeyPressMsg{Code: 'e', Text: "e"})())
	if readFile(t, note) != "# Original\n" {
		t.Fatal("a note locked during editing was overwritten")
	}
	if len(m.ws.Drafts) != 1 || readFile(t, m.ws.Drafts[0].DraftPath) != "# Draft\n" {
		t.Fatal("the edited draft was lost")
	}
}

func TestWorkspaceCannotRegisterSourceNoteAsDisposableDraft(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "note.md", "# Original\n")
	path := filepath.Join(dir, "workspace.json")
	ws := workspace.New()
	ws.AddDraft(workspace.Draft{ID: "bad", TargetPath: note, DraftPath: note, TargetKind: "note"})
	if err := ws.Save(path); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Options{WorkspacePath: path}); err == nil {
		t.Fatal("a source note was accepted as a disposable draft")
	}
	if readFile(t, note) != "# Original\n" {
		t.Fatal("source note was changed")
	}
}

func TestBackingNoteRetryDoesNotCreateDuplicateAfterWorkspaceConflict(t *testing.T) {
	folder := t.TempDir()
	m := newLegacyTestModel(t, Options{})
	if err := m.setNewCardFolder(folder); err != nil {
		t.Fatal(err)
	}
	other, err := workspace.Load(m.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	other.LastView = "Work"
	if err := other.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	m.openPrompt("new-text", "Capture", "A retained note", "")
	m.submitPrompt()
	m.submitPrompt()
	files, err := filepath.Glob(filepath.Join(folder, "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || !strings.Contains(m.prompt.err, files[0]) {
		t.Fatalf("want one retained note and its path in the error; got %v, %q", files, m.prompt.err)
	}
}
