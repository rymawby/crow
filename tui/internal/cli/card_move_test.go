package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crow/tui/internal/safeio"
)

type cardMoveJSON struct {
	NotePath     string `json:"notePath"`
	BoardPath    string `json:"boardPath"`
	Destination  string `json:"destination"`
	SourceColumn string `json:"sourceColumn"`
	Moved        bool   `json:"moved"`
	AlreadyThere bool   `json:"alreadyThere"`
	Error        string `json:"error"`
}

func TestCardCLIMoveUsesLaunchContextPreservesBytesAndIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	board := filepath.Join(dir, "Board.md")
	note := filepath.Join(dir, "Plan.md")
	boardText := "---\r\nkanban-plugin: board\r\n---\r\n## Spec\r\n- [x] Keep\r\n- [ ] [[Plan]]\r\n  Detail\r\n## Do\r\n- [ ] Other\r\n%% kanban:settings\r\n{}\r\n%%\r\n"
	noteText := "---\r\ntitle: Plan\r\nstatus: work\r\n---\r\n# Plan\r\n"
	if err := os.WriteFile(board, []byte(boardText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(note, []byte(noteText), 0o600); err != nil {
		t.Fatal(err)
	}
	revision, err := safeio.Read(board)
	if err != nil {
		t.Fatal(err)
	}
	env := automationEnv(t, dir, map[string]string{"CROW_CARD_NOTE": note, "CROW_BOARD_PATH": board})

	code, out, errOut := run(t, env, "card", "move", "--to", "  do ", "--expected", revision.Revision.String(), "--json")
	if code != 0 {
		t.Fatalf("move = %d out=%s err=%s", code, out, errOut)
	}
	var first cardMoveJSON
	if err := json.Unmarshal([]byte(out), &first); err != nil {
		t.Fatalf("move JSON = %q: %v", out, err)
	}
	if first.NotePath != note || first.BoardPath != board || first.Destination != "Do" || first.SourceColumn != "Spec" || !first.Moved || first.AlreadyThere {
		t.Fatalf("first = %+v", first)
	}
	updatedBoard, _ := os.ReadFile(board)
	wantBoard := "---\r\nkanban-plugin: board\r\n---\r\n## Spec\r\n- [x] Keep\r\n## Do\r\n- [ ] [[Plan]]\r\n  Detail\r\n- [ ] Other\r\n%% kanban:settings\r\n{}\r\n%%\r\n"
	if string(updatedBoard) != wantBoard {
		t.Fatalf("board after move:\n%q", updatedBoard)
	}
	if got, _ := os.ReadFile(note); string(got) != noteText {
		t.Fatalf("note changed:\n%s", got)
	}

	code, out, errOut = run(t, env, "card", "move", "--to", "DO", "--json")
	if code != 0 {
		t.Fatalf("idempotent move = %d out=%s err=%s", code, out, errOut)
	}
	var second cardMoveJSON
	if err := json.Unmarshal([]byte(out), &second); err != nil {
		t.Fatal(err)
	}
	if second.Moved || !second.AlreadyThere {
		t.Fatalf("second = %+v", second)
	}
	if got, _ := os.ReadFile(board); string(got) != wantBoard {
		t.Fatalf("idempotent move rewrote board:\n%s", got)
	}
}

func TestCardCLIMoveFailsClosedOnMissingDestinationStaleRevisionAndLock(t *testing.T) {
	dir := t.TempDir()
	board := filepath.Join(dir, "Board.md")
	note := filepath.Join(dir, "Plan.md")
	boardText := "---\nkanban-plugin: board\n---\n## Spec\n- [ ] [[Plan]]\n## Do\n"
	if err := os.WriteFile(board, []byte(boardText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(note, []byte("---\ntitle: Plan\n---\n# Plan\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := automationEnv(t, dir, map[string]string{"CROW_CARD_NOTE": note, "CROW_BOARD_PATH": board})
	code, _, errOut := run(t, env, "card", "move", "--to", "Done")
	if code == 0 || !strings.Contains(errOut, "Done") {
		t.Fatalf("missing destination = %d err=%q", code, errOut)
	}
	code, _, errOut = run(t, env, "card", "move", "--to", "Do", "--expected", "0100000000000000000000000000000000000000000000000000000000000000")
	if code == 0 || !strings.Contains(strings.ToLower(errOut), "changed") {
		t.Fatalf("stale revision = %d err=%q", code, errOut)
	}
	if got, _ := os.ReadFile(board); string(got) != boardText {
		t.Fatalf("failed move changed board:\n%s", got)
	}

	lockFixture := filepath.Join(dir, "locks.json")
	if err := os.WriteFile(lockFixture, []byte(`[{"path":`+strconvQuote(board)+`,"owner":"board owner","updated":"now"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	env = automationEnv(t, dir, map[string]string{
		"CROW_LOCK_FIXTURE": lockFixture,
		"CROW_CARD_NOTE":    note,
		"CROW_BOARD_PATH":   board,
	})
	code, _, errOut = run(t, env, "card", "move", "--to", "Do")
	if code == 0 || !strings.Contains(errOut, "board owner") {
		t.Fatalf("locked move = %d err=%q", code, errOut)
	}
	if got, _ := os.ReadFile(board); string(got) != boardText {
		t.Fatalf("locked move changed board:\n%s", got)
	}
}
