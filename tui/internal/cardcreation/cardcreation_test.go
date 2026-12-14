package cardcreation

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crow/tui/internal/markdown"
)

func TestValidateTitleRejectsBlankSeparatorsAndDots(t *testing.T) {
	for _, invalid := range []string{"   ", "a/b", "a\\b", "a:b", "a\x00b", "one\ntwo", "one\rtwo", ".", ".."} {
		if _, err := ValidateTitle(invalid); err == nil {
			t.Errorf("ValidateTitle(%q) accepted an invalid title", invalid)
		}
	}
	got, err := ValidateTitle("  Plan notes  ")
	if err != nil {
		t.Fatal(err)
	}
	if got != "Plan notes" {
		t.Fatalf("title = %q, want Plan notes", got)
	}
}

func TestSafeFilenameDerivesFromTheFirstLine(t *testing.T) {
	cases := map[string]string{
		"# Meeting notes\nBody":       "Meeting notes",
		"Plan: launch / review\nBody": "Plan- launch - review",
		"   \nBody":                   "Untitled",
		"- [ ] Task title\nBody":      "Task title",
		"> Quoted title":              "Quoted title",
		"  ...Trailing dots...  ":     "Trailing dots",
		"a?b*c\"d<e>f|g":              "a-b-c-d-e-f-g",
		"##  Multiple hashes":         "Multiple hashes",
	}
	for input, want := range cases {
		if got := SafeFilename(input); got != want {
			t.Errorf("SafeFilename(%q) = %q, want %q", input, got, want)
		}
	}
	long := strings.Repeat("a", 120)
	if got := SafeFilename(long); len([]rune(got)) != 100 {
		t.Errorf("long filename length = %d, want 100", len([]rune(got)))
	}
}

func TestAvailableNameUsesSpaceSuffixFromTwo(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"Meeting notes.md", "Meeting notes 2.md"} {
		if err := os.WriteFile(filepath.Join(root, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := AvailableName("Meeting notes", root, exists); got != "Meeting notes 3" {
		t.Fatalf("available name = %q, want Meeting notes 3", got)
	}
	if got := AvailableName("Meeting notes.md", root, exists); got != "Meeting notes 3" {
		t.Fatalf("extension should be stripped before suffixing: %q", got)
	}
	if got := AvailableName("Fresh", root, exists); got != "Fresh" {
		t.Fatalf("fresh name = %q, want Fresh", got)
	}
}

func TestCreateNotePreservesAuthoredTextAndNeverOverwrites(t *testing.T) {
	root := t.TempDir()
	authored := "Meeting notes\nKeep the authored body."
	first, err := CreateNote(root, "Meeting notes", authored)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(first) != "Meeting notes.md" {
		t.Fatalf("first path = %q", first)
	}
	data, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != authored {
		t.Fatalf("note content = %q, want the authored text", data)
	}
	second, err := CreateNote(root, "Meeting notes", "Second body")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(second) != "Meeting notes 2.md" {
		t.Fatalf("second path = %q, want a numeric suffix", second)
	}
	original, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	if string(original) != authored {
		t.Fatal("the first note was overwritten")
	}
}

func TestCreateNoteRequiresAnExistingFolderAndPreservesDraftOnFailure(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	if _, err := CreateNote(missing, "Plan", "Body"); !errors.Is(err, ErrUnusableFolder) {
		t.Fatalf("error = %v, want ErrUnusableFolder", err)
	}
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a failed capture must not create the remembered folder silently")
	}
}

func TestCreateNoteAtRetryReusesTheSavedFile(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "Plan.md")
	created, err := CreateNoteAt(path, "")
	if err != nil || !created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
	if err := os.WriteFile(path, []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	created, err = CreateNoteAt(path, "")
	if err != nil || created {
		t.Fatalf("retry created = %v, err = %v, want reuse", created, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "kept" {
		t.Fatal("a retry must not overwrite the saved note")
	}
}

func TestInsertTextCardUsesExactColumnTopAndReturnsIdentity(t *testing.T) {
	source := "---\nkanban-plugin: board\n---\n## Same\n- [ ] Alpha\n  detail\n## Same\n- [ ] Beta\n"
	board := markdown.ParseBoard(source)
	result, err := InsertTextCard(source, board.Columns[1].ID, "New task\nA note about it", "")
	if err != nil {
		t.Fatal(err)
	}
	want := "---\nkanban-plugin: board\n---\n## Same\n- [ ] Alpha\n  detail\n## Same\n- [ ] New task\n  A note about it\n- [ ] Beta\n"
	if result.Markdown != want {
		t.Fatalf("markdown = %q, want %q", result.Markdown, want)
	}
	parsed := markdown.ParseBoard(result.Markdown)
	if len(parsed.Columns[1].Cards) != 2 || parsed.Columns[1].Cards[0].Text != "New task" {
		t.Fatalf("second column = %#v", parsed.Columns[1].Cards)
	}
	if result.ItemID != parsed.Columns[1].Cards[0].ID {
		t.Fatalf("item ID = %d, want %d", result.ItemID, parsed.Columns[1].Cards[0].ID)
	}
}

func TestInsertTextCardReportsFilteredVisibility(t *testing.T) {
	source := "## Do\n- [ ] Visible card\n"
	board := markdown.ParseBoard(source)
	hidden, err := InsertTextCard(source, board.Columns[0].ID, "Visible card", "nothing matches")
	if err != nil {
		t.Fatal(err)
	}
	if !hidden.Hidden {
		t.Fatal("a card hidden by the active filter must report Hidden")
	}
	shown, err := InsertTextCard(source, board.Columns[0].ID, "Visible card", "visible")
	if err != nil {
		t.Fatal(err)
	}
	if shown.Hidden {
		t.Fatal("a matching card must not report Hidden")
	}
	detail, err := InsertTextCard(source, board.Columns[0].ID, "Title\nneedle detail", "needle")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Hidden {
		t.Fatal("a match in the card's own details must keep it visible")
	}
}

func TestInsertLinkedNoteCardWritesAWikiTask(t *testing.T) {
	source := "## Backlog\n"
	board := markdown.ParseBoard(source)
	result, err := InsertLinkedNoteCard(source, board.Columns[0].ID, "Plan", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Markdown, "- [ ] [[Plan]]") {
		t.Fatalf("markdown = %q, want a linked task", result.Markdown)
	}
	if LinkedTaskText("Plan") != "[[Plan]]" {
		t.Fatalf("linked text = %q", LinkedTaskText("Plan"))
	}
}

func TestInsertRejectsEmptyTextAndUnknownColumns(t *testing.T) {
	source := "## Do\n"
	if _, err := InsertTextCard(source, markdown.ParseBoard(source).Columns[0].ID, "   ", ""); !errors.Is(err, ErrEmptyText) {
		t.Fatalf("error = %v, want ErrEmptyText", err)
	}
	if _, err := InsertTextCard(source, 999, "Card", ""); !errors.Is(err, markdown.ErrInvalidTarget) {
		t.Fatalf("error = %v, want ErrInvalidTarget", err)
	}
}

func TestResolveBoardTargetAppliesActiveVisibleAndZeroColumnRules(t *testing.T) {
	zero := ResolveBoardTarget(markdown.Board{}, -1, "")
	if !zero.NeedsAddColumn {
		t.Fatal("a zero-column board must request Add Column")
	}

	board := markdown.ParseBoard("## Empty\n## Matching\n- [ ] Card\n")
	if got := ResolveBoardTarget(board, 0, "card"); got.ColumnID != board.Columns[0].ID || got.NeedsAddColumn || got.NeedsColumnChoice {
		t.Fatalf("an active column must win even when hidden: %#v", got)
	}
	if got := ResolveBoardTarget(board, -1, "card"); got.ColumnID != board.Columns[1].ID {
		t.Fatalf("first visible column = %#v, want Matching", got)
	}
	if got := ResolveBoardTarget(board, -1, ""); got.ColumnID != board.Columns[0].ID {
		t.Fatalf("without a filter the first column wins: %#v", got)
	}
	if got := ResolveBoardTarget(board, -1, "nothing"); !got.NeedsColumnChoice {
		t.Fatalf("all hidden without an active column must request the chooser: %#v", got)
	}
}

func TestInsertAtGroupTopKeepsMembershipOrder(t *testing.T) {
	type member struct {
		ID     string
		Status markdown.Workflow
	}
	status := func(m member) markdown.Workflow { return m.Status }
	items := []member{
		{"a", markdown.Work},
		{"b", markdown.Done},
		{"c", markdown.Work},
	}
	updated := InsertAtGroupTop(items, member{"new", markdown.Work}, status, markdown.Work)
	if len(updated) != 4 || updated[0].ID != "new" || updated[1].ID != "a" || updated[2].ID != "b" || updated[3].ID != "c" {
		t.Fatalf("updated = %#v, want new first in Work order", updated)
	}
	if items[0].ID != "a" {
		t.Fatal("InsertAtGroupTop mutated its input")
	}
	appended := InsertAtGroupTop(items, member{"later", markdown.Backlog}, status, markdown.Backlog)
	if appended[len(appended)-1].ID != "later" {
		t.Fatalf("empty group should append: %#v", appended)
	}
	if got := InsertAtGroupTop([]member{}, member{"only", markdown.Work}, status, markdown.Work); len(got) != 1 || got[0].ID != "only" {
		t.Fatalf("empty list = %#v", got)
	}
}

func TestPartiallySavedAndCollisionErrorsAreActionable(t *testing.T) {
	note := filepath.Join(t.TempDir(), "Plan.md")
	partial := PartiallySavedError{Message: "The board could not be updated.", NotePath: note}
	if !strings.Contains(partial.Error(), note) {
		t.Fatalf("partial error = %q, want the note path", partial.Error())
	}
	collision := RequiresNameError{Proposed: "Plan 2"}
	if !strings.Contains(collision.Error(), "Plan 2") {
		t.Fatalf("collision error = %q", collision.Error())
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
