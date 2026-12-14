package markdown

import "testing"

func TestTaskPayloadPreservesOriginalIndentationAndLineEndings(t *testing.T) {
	source := "## One\r\n- [ ] Task\r\n  detail\r\n\r\n  more\r\n- [ ] Other\r\n## Two\r\n"
	got, err := TaskMarkdown(source, 1)
	if err != nil {
		t.Fatal(err)
	}
	if want := "- [ ] Task\r\n  detail\r\n\r\n  more\r\n"; got != want {
		t.Errorf("task = %q, want %q", got, want)
	}
	if _, err := TaskMarkdown(source, 0); err == nil {
		t.Error("expected a heading line to be rejected as a task")
	}
}

func TestEditAndRemovePreserveOtherCardsAndLinkedNoteReferences(t *testing.T) {
	source := "## Do\r\n- [ ] [[Linked]]\r\n  detail\r\n- [x] Other\r\n## Done\r\n"
	edited, err := EditTaskText(source, 1, "Renamed")
	if err != nil {
		t.Fatal(err)
	}
	if want := "## Do\r\n- [ ] Renamed\r\n  detail\r\n- [x] Other\r\n## Done\r\n"; edited != want {
		t.Errorf("edited = %q, want %q", edited, want)
	}
	removed, err := RemoveTask(source, 1)
	if err != nil {
		t.Fatal(err)
	}
	if want := "## Do\r\n- [x] Other\r\n## Done\r\n"; removed != want {
		t.Errorf("removed = %q, want %q", removed, want)
	}
	if _, err := RemoveTask(source, 0); err == nil {
		t.Error("expected a heading line to be rejected")
	}
	if _, err := EditTaskText(source, 1, "bad\n## injected"); err == nil {
		t.Error("expected multi-line inline text to be rejected")
	}
}

func TestIgnoresFencedHeadingsAndNestedTasksStayInTheirCard(t *testing.T) {
	board := ParseBoard("## Do\n- [ ] Parent\n  - [ ] Child\n```\n## Not a column\n- [ ] Not a card\n```\n## Done\n- [X] Complete\n")
	if len(board.Columns) != 2 || board.Columns[0].Title != "Do" || board.Columns[1].Title != "Done" {
		t.Fatalf("columns = %#v, want Do and Done", board.Columns)
	}
	if len(board.Columns[0].Cards) != 1 {
		t.Fatalf("cards = %#v, want one", board.Columns[0].Cards)
	}
	assertStrings(t, "details", board.Columns[0].Cards[0].Details, []string{"- [ ] Child"})
	if !board.Columns[1].Cards[0].Checked {
		t.Error("checked card should be marked checked")
	}
}

func TestColumnsKeepDuplicateNamesAndNestedContent(t *testing.T) {
	board := ParseBoard("## Do\n- [ ] [[Popscreen Kanban]]\n  ![[Other#^card]]\n## Archive\n- [x] Done\n## Archive\n- [ ] Later\n")
	if len(board.Columns) != 3 {
		t.Fatalf("columns = %d, want 3", len(board.Columns))
	}
	assertStrings(t, "titles", []string{board.Columns[0].Title, board.Columns[1].Title, board.Columns[2].Title}, []string{"Do", "Archive", "Archive"})
	assertStrings(t, "details", board.Columns[0].Cards[0].Details, []string{"![[Other#^card]]"})
	if board.Columns[1].ID == board.Columns[2].ID {
		t.Error("duplicate headings must be distinct columns")
	}
}

func TestMovePreservesContinuationsAndDuplicateHeadings(t *testing.T) {
	source := "---\nkanban-plugin: board\n---\n## Same\n- [ ] Alpha\n  detail\n\n## Same\n- [x] Beta\n\n%% footer %%\n"
	board := ParseBoard(source)
	got, err := MoveTask(source, board.Columns[0].Cards[0].ID, board.Columns[1].ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := "---\nkanban-plugin: board\n---\n## Same\n\n## Same\n- [ ] Alpha\n  detail\n- [x] Beta\n\n%% footer %%\n"
	if got != want {
		t.Errorf("moved = %q, want %q", got, want)
	}
}

func TestMoveFromLaterColumnInsertsBeforeExistingCards(t *testing.T) {
	source := "## Left\n- [ ] First\n- [ ] Second\n## Right\n- [ ] Moving\n  nested\n- [ ] Remains\n"
	board := ParseBoard(source)
	updated, err := MoveTask(source, board.Columns[1].Cards[0].ID, board.Columns[0].ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := "## Left\n- [ ] Moving\n  nested\n- [ ] First\n- [ ] Second\n## Right\n- [ ] Remains\n"
	if updated != want {
		t.Errorf("updated = %q, want %q", updated, want)
	}
	result := ParseBoard(updated)
	assertStrings(t, "texts", []string{result.Columns[0].Cards[0].Text, result.Columns[0].Cards[1].Text, result.Columns[0].Cards[2].Text}, []string{"Moving", "First", "Second"})
}

func TestRepeatedMoveKeepsSameCardAtTop(t *testing.T) {
	source := "## One\n- [ ] Moving\n- [ ] Other\n## Two\n- [ ] Existing\n## Three\n- [ ] Last\n"
	initial := ParseBoard(source)
	once, err := MoveTask(source, initial.Columns[0].Cards[0].ID, initial.Columns[1].ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	intermediate := ParseBoard(once)
	twice, err := MoveTask(once, intermediate.Columns[1].Cards[0].ID, intermediate.Columns[2].ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	result := ParseBoard(twice)
	if len(result.Columns) != 3 {
		t.Fatalf("columns = %d, want 3", len(result.Columns))
	}
	assertStrings(t, "col1", texts(result.Columns[0].Cards), []string{"Other"})
	assertStrings(t, "col2", texts(result.Columns[1].Cards), []string{"Existing"})
	assertStrings(t, "col3", texts(result.Columns[2].Cards), []string{"Moving", "Last"})
}

func TestCRLFAndEmptyTargetMove(t *testing.T) {
	source := "## One\r\n- [ ] A\r\n  detail\r\n## Two\r\n"
	board := ParseBoard(source)
	got, err := MoveTask(source, board.Columns[0].Cards[0].ID, board.Columns[1].ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if want := "## One\r\n## Two\r\n- [ ] A\r\n  detail\r\n"; got != want {
		t.Errorf("moved = %q, want %q", got, want)
	}
}

func TestLastLineWithoutNewline(t *testing.T) {
	source := "## One\n## Two\n- [ ] Last"
	board := ParseBoard(source)
	got, err := MoveTask(source, board.Columns[1].Cards[0].ID, board.Columns[0].ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if want := "## One\n- [ ] Last\n## Two"; got != want {
		t.Errorf("moved = %q, want %q", got, want)
	}
}

func TestReorderPreservesCardDetailsAndLineEndings(t *testing.T) {
	source := "## Queue\r\n- [ ] First\r\n  first detail\r\n- [ ] Second\r\n  second detail\r\n- [ ] Third\r\n"
	board := ParseBoard(source)
	down, err := MoveTask(source, board.Columns[0].Cards[0].ID, board.Columns[0].ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if want := "## Queue\r\n- [ ] Second\r\n  second detail\r\n- [ ] First\r\n  first detail\r\n- [ ] Third\r\n"; down != want {
		t.Errorf("down = %q, want %q", down, want)
	}
	updated := ParseBoard(down)
	back, err := MoveTask(down, updated.Columns[0].Cards[1].ID, updated.Columns[0].ID, -1)
	if err != nil {
		t.Fatal(err)
	}
	if back != source {
		t.Errorf("up = %q, want original %q", back, source)
	}
	if _, err := MoveTask(source, board.Columns[0].Cards[0].ID, board.Columns[0].ID, -1); err == nil {
		t.Error("expected moving the first card up to fail")
	}
}

func TestInsertTaskKeepsIndentationAndBoardSettings(t *testing.T) {
	source := "## To do\n- [ ] One\n\n%% kanban:settings\n```\n```\n%%\n"
	board := ParseBoard(source)
	got, err := InsertTask(source, board.Columns[0].ID, "two\nnotes\n  already indented")
	if err != nil {
		t.Fatal(err)
	}
	board = ParseBoard(got)
	if len(board.Columns) != 1 || len(board.Columns[0].Cards) != 2 {
		t.Fatalf("unexpected board: %#v", board)
	}
	if board.Columns[0].Cards[0].Text != "two" {
		t.Errorf("new card = %q, want two", board.Columns[0].Cards[0].Text)
	}
	assertStrings(t, "details", board.Columns[0].Cards[0].Details, []string{"notes", "already indented"})
	if !contains(got, "\n  already indented") {
		t.Errorf("inserted indentation was not preserved: %q", got)
	}
	if !contains(got, "%% kanban:settings") {
		t.Error("board settings block was not preserved")
	}
}

func TestAddColumnBeforeSettingsPreservesBytes(t *testing.T) {
	source := "## One\n- [ ] A\n\n%% kanban:settings\n```\n```\n%%\n"
	got, err := AddColumn(source, "Two")
	if err != nil {
		t.Fatal(err)
	}
	want := "## One\n- [ ] A\n## Two\n\n%% kanban:settings\n```\n```\n%%\n"
	if got != want {
		t.Errorf("added = %q, want %q", got, want)
	}
	if _, err := AddColumn(source, "bad\nname"); err == nil {
		t.Error("expected a newline in a column name to be rejected")
	}
}

func TestLocateBoardFragmentFindsColumnsCardsAndBlocks(t *testing.T) {
	source := "---\nkanban-plugin: board\n---\n" +
		"## Later\n- [ ] First\n- [ ] Second ^card2\n  ## Nested heading\n" +
		"## Target\n- [ ] Wanted\n```\n## Hidden heading\n- [ ] fake ^hidden\n```\n"
	column, ok := LocateBoardFragment(source, "Target")
	if !ok || column.ColumnID != 7 || column.ItemID != -1 {
		t.Fatalf("column target = %#v, %v; want the Target heading", column, ok)
	}
	card, ok := LocateBoardFragment(source, "^card2")
	if !ok || card.ItemID != 5 || card.ColumnID != -1 {
		t.Fatalf("block target = %#v, %v; want Second", card, ok)
	}
	nested, ok := LocateBoardFragment(source, "Nested heading")
	if !ok || nested.ItemID != 5 {
		t.Fatalf("nested heading target = %#v, %v; want its containing card", nested, ok)
	}
	if _, ok := LocateBoardFragment(source, "Hidden heading"); ok {
		t.Error("a fenced heading was located")
	}
	if _, ok := LocateBoardFragment(source, "^hidden"); ok {
		t.Error("a fenced block was located")
	}
	if _, ok := LocateBoardFragment(source, "Missing"); ok {
		t.Error("a missing fragment was located")
	}
}

func texts(items []Item) []string {
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = item.Text
	}
	return out
}

func contains(value, part string) bool {
	for i := 0; i+len(part) <= len(value); i++ {
		if value[i:i+len(part)] == part {
			return true
		}
	}
	return false
}
