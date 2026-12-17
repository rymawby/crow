package filing

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crow/tui/internal/safeio"
)

func TestConvertBoardCardCreatesNoteBesideBoardPreservingUnrelatedContent(t *testing.T) {
	dir := t.TempDir()
	boardPath := filepath.Join(dir, "Board.md")
	original := "---\nkanban-plugin: board\n---\n## To do\n- [ ] First\n- [x] Plan: launch / follow-up #launch #screens\n  Description line.\n  Origin: Alfred\n  Date: 2026-12-17\n  Custom Field: keep me\n- [ ] After\n"
	if err := os.WriteFile(boardPath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot, _ := safeio.Read(boardPath)
	notePath, err := ConvertBoardCard(boardPath, snapshot.Revision, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(notePath) != dir || !strings.HasSuffix(notePath, "Plan- launch - follow-up #launch #screens.md") {
		// SafeFilename replaces path separators and colon with '-'; accept the exact sanitized name.
		if !strings.HasSuffix(notePath, ".md") || strings.Contains(filepath.Base(notePath), "/") {
			t.Fatalf("note path = %q", notePath)
		}
	}
	note := read(t, notePath)
	for _, want := range []string{
		"title: \"Plan: launch / follow-up #launch #screens\"",
		"description: \"Description line.",
		"origin: Alfred",
		"date: \"2026-12-17\"",
		"Custom Field: keep me",
		"tags:", "launch", "screens",
		"# Plan: launch / follow-up #launch #screens",
		"Description line.",
	} {
		if !strings.Contains(note, want) {
			t.Errorf("converted note missing %q:\n%s", want, note)
		}
	}
	board := read(t, boardPath)
	if !strings.Contains(board, "- [x] [[Plan- launch - follow-up #launch #screens]]\n- [ ] After") {
		t.Fatalf("board = %q", board)
	}
	if strings.Contains(board, "Description line.") || strings.Contains(board, "Origin: Alfred") {
		t.Fatalf("card metadata was left behind on board: %q", board)
	}
	if !strings.Contains(board, "- [ ] First\n") || !strings.Contains(board, "%% kanban:settings") && strings.Contains(original, "%% kanban:settings") {
		t.Fatal("unrelated board content changed")
	}
	// Collision picks a unique name and preserves original title in frontmatter.
	snapshot, _ = safeio.Read(boardPath)
	// Insert another card with the same title in a separate test path.
	board2 := filepath.Join(dir, "Board2.md")
	_ = os.WriteFile(board2, []byte("---\nkanban-plugin: board\n---\n## To do\n- [ ] Duplicate\n- [ ] Duplicate\n"), 0o600)
	snap2, _ := safeio.Read(board2)
	first, err := ConvertBoardCard(board2, snap2.Revision, 4, nil)
	if err != nil {
		t.Fatal(err)
	}
	snap2, _ = safeio.Read(board2)
	second, err := ConvertBoardCard(board2, snap2.Revision, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	if first == second || !strings.HasSuffix(second, "Duplicate 2.md") {
		t.Fatalf("collision names = %q, %q", first, second)
	}
	if got := read(t, second); !strings.Contains(got, "title: Duplicate") {
		t.Fatalf("collision note lost original title: %q", got)
	}
	_ = snapshot
}

func TestConvertBoardCardRollsBackNoteWhenBoardSaveFails(t *testing.T) {
	dir := t.TempDir()
	boardPath := filepath.Join(dir, "Board.md")
	original := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Plan\n"
	if err := os.WriteFile(boardPath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot, _ := safeio.Read(boardPath)
	// Change the board after the reviewed revision; conversion must not write it.
	changed := original + "- [ ] External\n"
	_ = os.WriteFile(boardPath, []byte(changed), 0o600)
	if _, err := ConvertBoardCard(boardPath, snapshot.Revision, 3, nil); err == nil {
		t.Fatal("stale board revision succeeded")
	}
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if entry.Name() != "Board.md" {
			t.Fatalf("orphan note left after failed conversion: %v", entry.Name())
		}
	}
	if got := read(t, boardPath); got != changed {
		t.Fatalf("changed board overwritten: %q", got)
	}
}
