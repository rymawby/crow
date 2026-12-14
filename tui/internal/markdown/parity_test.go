package markdown

import (
	"strings"
	"testing"
)

func TestParseBoardIgnoresFrontMatterColumnsAndCards(t *testing.T) {
	source := "---\ndescription: |\n  ## Not a column\n  - [ ] Not a card\nkanban-plugin: board\n---\n## Real\n- [ ] Card\n"
	board := ParseBoard(source)
	if len(board.Columns) != 1 || board.Columns[0].Title != "Real" {
		t.Fatalf("columns = %#v, want only Real", board.Columns)
	}
	if len(board.Columns[0].Cards) != 1 || board.Columns[0].Cards[0].Text != "Card" {
		t.Fatalf("cards = %#v, want only Card", board.Columns[0].Cards)
	}
	if board.Columns[0].ID != 6 {
		t.Errorf("column ID = %d, want its line index 6", board.Columns[0].ID)
	}
}

func TestUnclosedFrontMatterStillParsesLikeAThematicBreak(t *testing.T) {
	board := ParseBoard("---\n## Column\n- [ ] Card\n")
	if len(board.Columns) != 1 || board.Columns[0].Title != "Column" {
		t.Fatalf("columns = %#v, want the heading parsed when front matter never closes", board.Columns)
	}
}

func TestIndentedHeadingStaysInsideItsCard(t *testing.T) {
	source := "## Do\n- [ ] Card\n  ## Subsection\n  - [ ] Nested task\n- [ ] Next\n"
	board := ParseBoard(source)
	if len(board.Columns) != 1 || board.Columns[0].Title != "Do" {
		t.Fatalf("columns = %#v, want only Do", board.Columns)
	}
	if len(board.Columns[0].Cards) != 2 {
		t.Fatalf("cards = %#v, want two", board.Columns[0].Cards)
	}
	assertStrings(t, "details", board.Columns[0].Cards[0].Details, []string{"## Subsection", "- [ ] Nested task"})
}

func TestTaskWithTabAfterCheckboxIsACard(t *testing.T) {
	source := "## Do\n- [ ]\tTabbed task\n- [x]\tChecked task\n"
	board := ParseBoard(source)
	if len(board.Columns[0].Cards) != 2 {
		t.Fatalf("cards = %#v, want two tab-separated tasks", board.Columns[0].Cards)
	}
	if board.Columns[0].Cards[0].Text != "Tabbed task" || board.Columns[0].Cards[0].Checked {
		t.Errorf("first card = %#v", board.Columns[0].Cards[0])
	}
	if board.Columns[0].Cards[1].Text != "Checked task" || !board.Columns[0].Cards[1].Checked {
		t.Errorf("second card = %#v", board.Columns[0].Cards[1])
	}
	edited, err := EditTaskText(source, board.Columns[0].Cards[0].ID, "Renamed")
	if err != nil {
		t.Fatal(err)
	}
	if want := "## Do\n- [ ]\tRenamed\n- [x]\tChecked task\n"; edited != want {
		t.Errorf("edited = %q, want %q", edited, want)
	}
}

func TestFencedCardContentIsRetainedButNotParsedStructurally(t *testing.T) {
	source := "## Do\n- [ ] Card\n  ```go\n  ## not a column\n  - [ ] not a card\n  ```\n- [ ] Next\n"
	board := ParseBoard(source)
	if len(board.Columns) != 1 || board.Columns[0].Title != "Do" {
		t.Fatalf("columns = %#v, want only Do", board.Columns)
	}
	if texts(board.Columns[0].Cards)[0] != "Card" || len(board.Columns[0].Cards) != 2 {
		t.Fatalf("cards = %#v, want Card and Next", board.Columns[0].Cards)
	}
	assertStrings(t, "details", board.Columns[0].Cards[0].Details, []string{"```go", "## not a column", "- [ ] not a card", "```"})
}

func TestFenceClosesOnlyWithTheSameMarkerAndLength(t *testing.T) {
	source := "## Do\n- [ ] Card\n  ```\n  - [ ] hidden\n  ~~~\n  - [ ] still hidden\n  ```\n- [ ] Next\n"
	board := ParseBoard(source)
	if len(board.Columns[0].Cards) != 2 {
		t.Fatalf("cards = %#v, want Card and Next", board.Columns[0].Cards)
	}
	assertStrings(t, "details", board.Columns[0].Cards[0].Details, []string{"```", "- [ ] hidden", "~~~", "- [ ] still hidden", "```"})
}

func TestTopLevelFenceIsNotCardDetail(t *testing.T) {
	source := "## Do\n- [ ] Card\n```\n  ## fake heading\n  - [ ] fake card\n```\n- [ ] Next\n"
	board := ParseBoard(source)
	if len(board.Columns) != 1 || len(board.Columns[0].Cards) != 2 {
		t.Fatalf("board = %#v, want Do with Card and Next", board)
	}
	if len(board.Columns[0].Cards[0].Details) != 0 {
		t.Fatalf("top-level fence content must not attach to a card: %#v", board.Columns[0].Cards[0].Details)
	}
}

func TestFilterBoardPreservesColumnsAndFiltersOwnMarkdown(t *testing.T) {
	board := ParseBoard("## Do\n- [ ] Alpha\n  needle detail\n- [ ] Beta\n## Done\n- [ ] Gamma\n")
	filtered := FilterBoard(board, "NEEDLE")
	if len(filtered.Columns) != 2 || filtered.Columns[0].Title != "Do" || filtered.Columns[1].Title != "Done" {
		t.Fatalf("columns = %#v, want both original columns", filtered.Columns)
	}
	if texts(filtered.Columns[0].Cards)[0] != "Alpha" || len(filtered.Columns[0].Cards) != 1 {
		t.Fatalf("Do cards = %#v, want only Alpha", filtered.Columns[0].Cards)
	}
	if len(filtered.Columns[1].Cards) != 0 {
		t.Fatalf("Done should keep no cards: %#v", filtered.Columns[1].Cards)
	}
	if again := FilterBoard(board, "   "); len(again.Columns[0].Cards) != 2 {
		t.Fatal("a blank filter should keep every card")
	}
}

func TestTaskMatchesTitleAndDetailsOnly(t *testing.T) {
	item := Item{Text: "Alpha", Details: []string{"needle detail"}}
	if !TaskMatches(item, "alpha") || !TaskMatches(item, "NEEDLE") {
		t.Fatal("task matching should be case-insensitive over title and details")
	}
	if TaskMatches(item, "gamma") {
		t.Fatal("task matching must not match unrelated text")
	}
}

func TestNewBoardTemplateIsAZeroColumnMarkedBoard(t *testing.T) {
	if !IsKanbanBoard(NewBoardTemplate) {
		t.Fatalf("template did not carry the marker: %q", NewBoardTemplate)
	}
	board := ParseBoard(NewBoardTemplate)
	if len(board.Columns) != 0 {
		t.Fatalf("template columns = %#v, want zero", board.Columns)
	}
	added, err := AddColumn(NewBoardTemplate, "Backlog")
	if err != nil {
		t.Fatal(err)
	}
	parsed := ParseBoard(added)
	if len(parsed.Columns) != 1 || parsed.Columns[0].Title != "Backlog" {
		t.Fatalf("added columns = %#v", parsed.Columns)
	}
	if !strings.HasPrefix(added, NewBoardTemplate) {
		t.Errorf("AddColumn must preserve the front matter bytes: %q", added)
	}
}
