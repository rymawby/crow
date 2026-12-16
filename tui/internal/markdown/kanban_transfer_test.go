package markdown

import "testing"

func TestInsertTaskBlockPreservesExactTaskBlockAndUnrelatedLineEndings(t *testing.T) {
	destination := "---\r\nkanban-plugin: board\r\n---\r\n## Queue\r\n- [ ] Existing\r\n## Done\r\n- [x] Old\r\n"
	block := "- [x] Moved\n  detail [[Link]]\n\t- [ ] nested\n"
	updated, err := InsertTaskBlock(destination, 3, block)
	if err != nil {
		t.Fatal(err)
	}
	want := "---\r\nkanban-plugin: board\r\n---\r\n## Queue\r\n- [x] Moved\n  detail [[Link]]\n\t- [ ] nested\n- [ ] Existing\r\n## Done\r\n- [x] Old\r\n"
	if updated != want {
		t.Fatalf("updated = %q, want %q", updated, want)
	}
	board := ParseBoard(updated)
	if len(board.Columns) != 2 || len(board.Columns[0].Cards) != 2 || board.Columns[0].Cards[0].ID != 4 {
		t.Fatalf("inserted board structure = %#v", board)
	}
}

func TestInsertTaskBlockHandlesColumnsWithoutFinalNewline(t *testing.T) {
	updated, err := InsertTaskBlock("## Queue", 0, "- [ ] Moved\n  detail\n")
	if err != nil {
		t.Fatal(err)
	}
	if want := "## Queue\n- [ ] Moved\n  detail"; updated != want {
		t.Fatalf("updated = %q, want %q", updated, want)
	}
	updated, err = InsertTaskBlock("## Queue\r\n- [ ] Existing", 0, "- [ ] Moved\n  detail")
	if err != nil {
		t.Fatal(err)
	}
	if want := "## Queue\r\n- [ ] Moved\n  detail\r\n- [ ] Existing"; updated != want {
		t.Fatalf("updated = %q, want %q", updated, want)
	}
	if _, err := InsertTaskBlock("## Queue\n", 0, "not a task"); err == nil {
		t.Fatal("invalid task block was inserted")
	}
}
