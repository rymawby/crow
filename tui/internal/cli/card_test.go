package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCardCLICreateAndStatusUseLaunchContext(t *testing.T) {
	dir := t.TempDir()
	board := filepath.Join(dir, "Board.md")
	boardText := "---\nkanban-plugin: board\n---\n## Todo\n- [ ] Existing\n## Doing\n- [ ] Current\n"
	if err := os.WriteFile(board, []byte(boardText), 0o600); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{
		"CROW_BOARD_PATH":   board,
		"CROW_BOARD_COLUMN": "2",
	}
	env := automationEnv(t, dir, values)
	code, out, errOut := run(t, env, "card", "create", "--title", "Track agent work", "--json")
	if code != 0 {
		t.Fatalf("create = %d out=%s err=%s", code, out, errOut)
	}
	var created struct {
		NotePath  string `json:"notePath"`
		BoardPath string `json:"boardPath"`
		CardKey   string `json:"cardKey"`
		ColumnKey string `json:"columnKey"`
		ItemID    int    `json:"itemID"`
	}
	if err := json.Unmarshal([]byte(out), &created); err != nil {
		t.Fatalf("create JSON = %q: %v", out, err)
	}
	if created.NotePath == "" || created.BoardPath != board || created.CardKey == "" || created.ColumnKey == "" || created.ItemID == 0 {
		t.Fatalf("create identity = %+v", created)
	}
	updatedBoard, err := os.ReadFile(board)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(updatedBoard), "## Doing\n- [ ] [[Track agent work]]\n- [ ] Current") {
		t.Fatalf("board did not use the launch column:\n%s", updatedBoard)
	}

	values["CROW_CARD_NOTE"] = created.NotePath
	values["CROW_CARD_KEY"] = created.CardKey
	values["CROW_COLUMN_KEY"] = created.ColumnKey
	values["CROW_SESSION_KEY"] = "note:test-cli-session"
	code, out, errOut = run(t, env, "card", "status", "--status", "working", "--detail", "Implementing from the CLI", "--json")
	if code != 0 {
		t.Fatalf("status = %d out=%s err=%s", code, out, errOut)
	}
	note, err := os.ReadFile(created.NotePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"agent_status: working", "agent_status_detail: Implementing from the CLI",
		"agent_board: " + board, "agent_card: " + created.CardKey,
		"agent_column: " + created.ColumnKey, "agent_session: note:test-cli-session",
	} {
		if !strings.Contains(string(note), want) {
			t.Errorf("note missing %q:\n%s", want, note)
		}
	}

	beforeInvalid := string(note)
	code, _, errOut = run(t, env, "card", "status", "--status", "finished")
	if code == 0 || !strings.Contains(errOut, "input_required") {
		t.Fatalf("invalid status = %d err=%q", code, errOut)
	}
	afterInvalid, _ := os.ReadFile(created.NotePath)
	if string(afterInvalid) != beforeInvalid {
		t.Fatal("invalid CLI status changed the note")
	}
}

func TestCardCLIHonorsBoardAndNoteLocks(t *testing.T) {
	dir := t.TempDir()
	board := filepath.Join(dir, "Board.md")
	if err := os.WriteFile(board, []byte("---\nkanban-plugin: board\n---\n## Todo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(dir, "Existing.md")
	original := "---\ntitle: Existing\nstatus: work\nagent_status: input_required\n---\n# Existing\n"
	if err := os.WriteFile(note, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	fixture := filepath.Join(dir, "locks.json")
	locks := `[{"path":` + strconvQuote(board) + `,"owner":"board owner","updated":"now"},{"path":` + strconvQuote(note) + `,"owner":"note owner","updated":"now"}]`
	if err := os.WriteFile(fixture, []byte(locks), 0o600); err != nil {
		t.Fatal(err)
	}
	env := automationEnv(t, dir, map[string]string{
		"CROW_LOCK_FIXTURE": fixture,
		"CROW_CARD_NOTE":    note,
	})
	code, _, errOut := run(t, env, "card", "create", "--board", board, "--column", "1", "--title", "Blocked")
	if code == 0 || !strings.Contains(errOut, "board owner") {
		t.Fatalf("locked create = %d err=%q", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(dir, "Blocked.md")); !os.IsNotExist(err) {
		t.Fatalf("locked create left a note: %v", err)
	}
	code, _, errOut = run(t, env, "card", "status", "--status", "working")
	if code == 0 || !strings.Contains(errOut, "note owner") {
		t.Fatalf("locked status = %d err=%q", code, errOut)
	}
	updated, _ := os.ReadFile(note)
	if string(updated) != original {
		t.Fatal("locked status changed the note")
	}
}

func strconvQuote(value string) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}
