package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/markdown"
)

// applyHiddenFilter enters a transient board filter that hides every existing
// card through the real keyboard path. Nothing selects a column, so the
// all-hidden chooser rules apply.
func applyHiddenFilter(t *testing.T, m *Model, text string) {
	t.Helper()
	press(m, tea.KeyPressMsg{Code: '/', Text: "/"})
	if m.mode != ModeFilter {
		t.Fatalf("mode = %v, want the filter field", m.mode)
	}
	typeText(m, text)
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModeNormal {
		t.Fatalf("mode = %v, want normal after the filter", m.mode)
	}
	if got := m.activeFilter(); got != text {
		t.Fatalf("filter = %q, want %q", got, text)
	}
}

func chooserBoard(t *testing.T, dir string) string {
	t.Helper()
	return writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n## Archive\n- [ ] Old\n## Archive\n- [ ] Later\n")
}

func TestAllHiddenBoardTextCreateChoosesDuplicateColumnFromKeyboard(t *testing.T) {
	dir := t.TempDir()
	boardPath := chooserBoard(t, dir)
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	applyHiddenFilter(t, m, "zzz")

	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	typeText(m, "nt")
	expectPromptKind(t, m, "choose-column")
	hint := m.prompt.hint
	if !strings.Contains(hint, "2 Archive") || !strings.Contains(hint, "3 Archive (2)") {
		t.Fatalf("chooser hint = %q, want both duplicate headings distinguished", hint)
	}
	if !strings.Contains(hint, "No column is active") {
		t.Errorf("chooser hint = %q, want the all-hidden reason", hint)
	}

	answerPrompt(t, m, "3")
	expectPromptKind(t, m, "new-board-card")
	answerPrompt(t, m, "Needle")

	text := readFile(t, boardPath)
	if !strings.Contains(text, "## Archive\n- [ ] Old\n## Archive\n- [ ] Needle\n- [ ] Later") {
		t.Errorf("the second duplicate heading was not the exact destination:\n%s", text)
	}
	if m.mode != ModeNormal || m.prompt != nil {
		t.Fatalf("mode=%v prompt=%#v, want the composer closed", m.mode, m.prompt)
	}
	if !strings.Contains(m.message, "Hidden by filter") {
		t.Errorf("message = %q, want hidden-card feedback", m.message)
	}
	if m.board.filter != "zzz" {
		t.Errorf("filter = %q, want it kept after a hidden creation", m.board.filter)
	}
}

func TestAllHiddenBoardMarkdownCreateViaPaletteKeepsDuplicateIdentity(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "Vault")
	if err := os.MkdirAll(filepath.Join(vault, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	boardPath := writeNote(t, vault, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n## Archive\n- [ ] Old\n## Archive\n- [ ] Later\n")
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	applyHiddenFilter(t, m, "zzz")

	press(m, tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	typeText(m, "new markdown card")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	expectPromptKind(t, m, "choose-column")
	answerPrompt(t, m, "3")
	expectPromptKind(t, m, "new-markdown")
	answerPrompt(t, m, "Plan")

	if got := readFile(t, filepath.Join(vault, "Plan.md")); got != "" {
		t.Errorf("vault note = %q, want empty", got)
	}
	text := readFile(t, boardPath)
	if !strings.Contains(text, "## Archive\n- [ ] Old\n## Archive\n- [ ] [[Plan]]\n- [ ] Later") {
		t.Errorf("the linked card missed the chosen duplicate column:\n%s", text)
	}
	if !strings.Contains(m.message, "Hidden by filter") {
		t.Errorf("message = %q, want hidden-card feedback for linked Markdown creation", m.message)
	}
	if m.board.filter != "zzz" {
		t.Errorf("filter = %q, want it kept after a hidden creation", m.board.filter)
	}
}

func TestAllHiddenColumnChooserCancelWritesNothing(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "Vault")
	if err := os.MkdirAll(filepath.Join(vault, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	boardPath := writeNote(t, vault, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n## Done\n- [ ] Beta\n")
	before := readFile(t, boardPath)
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	applyHiddenFilter(t, m, "zzz")

	press(m, tea.KeyPressMsg{Code: 'n', Text: "n"})
	expectPromptKind(t, m, "choose-column")
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.mode != ModeNormal || m.prompt != nil || m.creation != nil {
		t.Fatalf("mode=%v prompt=%#v creation=%#v, want a clean cancel", m.mode, m.prompt, m.creation)
	}
	if readFile(t, boardPath) != before {
		t.Error("cancelling the chooser rewrote the board")
	}

	m.dispatchPalette("cmd:new-markdown")
	expectPromptKind(t, m, "choose-column")
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if readFile(t, boardPath) != before {
		t.Error("cancelling the Markdown chooser rewrote the board")
	}
	matches, err := filepath.Glob(filepath.Join(vault, "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 {
		t.Errorf("notes = %v, want only the board", matches)
	}
}

func TestZeroColumnMarkdownCreateContinuesAfterAddColumn(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "Vault")
	if err := os.MkdirAll(filepath.Join(vault, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	boardPath := writeNote(t, vault, "Empty.md", markdown.NewBoardTemplate)
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})

	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	typeText(m, "nm")
	expectPromptKind(t, m, "add-column")
	answerPrompt(t, m, "Todo")
	expectPromptKind(t, m, "new-markdown")
	answerPrompt(t, m, "Plan")

	if got := readFile(t, filepath.Join(vault, "Plan.md")); got != "" {
		t.Errorf("vault note = %q, want empty", got)
	}
	if text := readFile(t, boardPath); !strings.Contains(text, "## Todo\n- [ ] [[Plan]]") {
		t.Errorf("board = %q, want the resumed linked card", text)
	}
}

func TestZeroColumnAddColumnCancelCancelsCreation(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Empty.md", markdown.NewBoardTemplate)
	before := readFile(t, boardPath)
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	press(m, tea.KeyPressMsg{Code: 'n', Text: "n"})
	expectPromptKind(t, m, "add-column")
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.mode != ModeNormal || m.prompt != nil || m.creation != nil {
		t.Fatalf("mode=%v prompt=%#v creation=%#v, want a clean cancel", m.mode, m.prompt, m.creation)
	}
	if readFile(t, boardPath) != before {
		t.Error("cancelling Add Column rewrote the board")
	}
}

func TestExplicitEmptyActiveColumnSkipsTheAllHiddenChooser(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Empty\n## Full\n- [ ] Alpha\n")
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	press(m, tea.KeyPressMsg{Code: tea.KeyLeft})
	if m.board.selection.Col != 0 {
		t.Fatalf("selection = %d, want the empty first column", m.board.selection.Col)
	}
	applyHiddenFilter(t, m, "zzz")

	press(m, tea.KeyPressMsg{Code: 'n', Text: "n"})
	expectPromptKind(t, m, "new-board-card")
	answerPrompt(t, m, "First")
	if text := readFile(t, boardPath); !strings.Contains(text, "## Empty\n- [ ] First\n## Full\n- [ ] Alpha") {
		t.Errorf("board = %q, want the active empty column used", text)
	}
}

func TestAllHiddenChooserRebuildsAfterBoardRevisionChanges(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n## Done\n- [ ] Beta\n")
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	applyHiddenFilter(t, m, "zzz")
	press(m, tea.KeyPressMsg{Code: 'n', Text: "n"})
	expectPromptKind(t, m, "choose-column")

	external := "---\nkanban-plugin: board\n---\n## New\n- [ ] Extra\n## To do\n- [ ] Alpha\n## Done\n- [ ] Beta\n"
	if err := os.WriteFile(boardPath, []byte(external), 0o600); err != nil {
		t.Fatal(err)
	}
	m.refreshObservedPaths([]string{boardPath})
	answerPrompt(t, m, "1")

	expectPromptKind(t, m, "choose-column")
	if !strings.Contains(strings.ToLower(m.prompt.err), "changed") {
		t.Errorf("prompt error = %q, want the stale revision explained", m.prompt.err)
	}
	if !strings.Contains(m.prompt.hint, "1 New") {
		t.Errorf("chooser hint = %q, want the current full board", m.prompt.hint)
	}
	if readFile(t, boardPath) != external {
		t.Error("a stale chooser choice rewrote the board")
	}

	answerPrompt(t, m, "1")
	expectPromptKind(t, m, "new-board-card")
	answerPrompt(t, m, "First")
	if text := readFile(t, boardPath); !strings.Contains(text, "## New\n- [ ] First\n- [ ] Extra\n## To do\n- [ ] Alpha") {
		t.Errorf("board = %q, want the newly listed destination", text)
	}
}

func TestBoardCreateKeepsDraftWhenBoardChangesWhileComposerIsOpen(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Alpha\n- [ ] One\n## Beta\n- [ ] Two\n")
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	press(m, tea.KeyPressMsg{Code: tea.KeyRight})
	if m.board.selection.Col != 1 {
		t.Fatalf("selection = %d, want Beta", m.board.selection.Col)
	}
	press(m, tea.KeyPressMsg{Code: 'n', Text: "n"})
	expectPromptKind(t, m, "new-board-card")

	external := "---\nkanban-plugin: board\n---\n## New\n- [ ] Extra\n## Alpha\n- [ ] One\n## Beta\n- [ ] Two\n"
	if err := os.WriteFile(boardPath, []byte(external), 0o600); err != nil {
		t.Fatal(err)
	}
	m.refreshObservedPaths([]string{boardPath})
	answerPrompt(t, m, "Needle")

	if m.mode != ModePrompt || m.prompt == nil {
		t.Fatalf("mode=%v, want the draft kept after the board changed", m.mode)
	}
	if !strings.Contains(strings.ToLower(m.prompt.err), "changed") {
		t.Errorf("prompt error = %q, want an explanation of the changed board", m.prompt.err)
	}
	if readFile(t, boardPath) != external {
		t.Errorf("board = %q, want the externally changed revision preserved", readFile(t, boardPath))
	}
	if m.prompt.value != "Needle" {
		t.Errorf("draft = %q, want it retained", m.prompt.value)
	}
}

func TestPartialNoteRetryAsksWhenOriginalColumnDisappears(t *testing.T) {
	dir := t.TempDir()
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Remaining\n- [ ] Existing\n")
	m := newLegacyTestModel(t, Options{Paths: []string{board}})
	m.creation = &creationRequest{kind: "board-markdown", boardPath: m.board.path, columnTitle: "Removed", noteName: "Saved", notePath: writeNote(t, dir, "Saved.md", "")}
	before := readFile(t, board)
	if err := m.finishBoardMarkdownRetry(); err != errKeepPrompt {
		t.Fatalf("retry = %v, want explicit replacement destination", err)
	}
	expectPromptKind(t, m, "choose-column")
	if readFile(t, board) != before {
		t.Fatal("retry wrote to a different column before confirmation")
	}
}
