package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crow/tui/internal/workspace"
)

type completionJSON struct {
	NotePath     string `json:"notePath"`
	BoardPath    string `json:"boardPath"`
	NoteRecorded bool   `json:"noteRecorded"`
	NoteChanged  bool   `json:"noteChanged"`
	BoardMoved   bool   `json:"boardMoved"`
	AlreadyDone  bool   `json:"alreadyDone"`
	Error        string `json:"error"`
}

func TestCardCLICompleteRequiresNoteAndBoardRecordsAndIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	board := filepath.Join(dir, "Board.md")
	note := filepath.Join(dir, "Plan.md")
	boardText := "---\r\nkanban-plugin: board\r\n---\r\n## Todo\r\n- [ ] [[Plan]]\r\n## Done\r\n"
	noteText := "---\r\ntitle: Plan\r\nstatus: work\r\n---\r\n# Plan\r\n\r\nBody kept.\r\n"
	if err := os.WriteFile(board, []byte(boardText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(note, []byte(noteText), 0o600); err != nil {
		t.Fatal(err)
	}
	// Deliberately no CROW_CARD_NOTE/CROW_BOARD_PATH launch context.
	env := automationEnv(t, dir, nil)

	code, _, errOut := run(t, env, "card", "complete", "--result", "Implemented.")
	if code == 0 || !strings.Contains(errOut, "note") || !strings.Contains(errOut, "board") {
		t.Fatalf("missing paths = %d err=%q", code, errOut)
	}
	code, _, errOut = run(t, env, "card", "complete", "--note", note, "--board", board)
	if code == 0 || !strings.Contains(strings.ToLower(errOut), "result") {
		t.Fatalf("missing result = %d err=%q", code, errOut)
	}
	if got, _ := os.ReadFile(note); string(got) != noteText {
		t.Fatalf("validation failure changed note:\n%s", got)
	}
	if got, _ := os.ReadFile(board); string(got) != boardText {
		t.Fatalf("validation failure changed board:\n%s", got)
	}

	code, out, errOut := run(t, env, "card", "complete",
		"--note", note, "--board", board,
		"--result", "Implemented guarded completion.",
		"--verification", "go test ./internal/cli",
		"--limitations", "No live provider test.",
		"--json")
	if code != 0 {
		t.Fatalf("complete = %d out=%s err=%s", code, out, errOut)
	}
	var first completionJSON
	if err := json.Unmarshal([]byte(out), &first); err != nil {
		t.Fatalf("complete JSON = %q: %v", out, err)
	}
	if first.NotePath != note || first.BoardPath != board || !first.NoteRecorded || !first.NoteChanged || !first.BoardMoved || first.AlreadyDone {
		t.Fatalf("first = %+v", first)
	}
	updatedNote, _ := os.ReadFile(note)
	for _, want := range []string{
		"agent_status: done\r\n",
		"agent_status_detail: Implemented guarded completion.\r\n",
		"agent_result: Implemented guarded completion.\r\n",
		"agent_verification: go test ./internal/cli\r\n",
		"agent_limitations: No live provider test.\r\n",
		"status: work\r\n",
		"# Plan\r\n\r\nBody kept.\r\n",
	} {
		if !strings.Contains(string(updatedNote), want) {
			t.Errorf("note missing %q:\n%s", want, updatedNote)
		}
	}
	if strings.Contains(strings.ReplaceAll(string(updatedNote), "\r\n", ""), "\n") {
		t.Errorf("note line endings changed:\n%s", updatedNote)
	}
	updatedBoard, _ := os.ReadFile(board)
	if !strings.Contains(string(updatedBoard), "## Todo\r\n## Done\r\n- [ ] [[Plan]]\r\n") {
		t.Fatalf("board task not moved:\n%s", updatedBoard)
	}
	if strings.Contains(strings.ReplaceAll(string(updatedBoard), "\r\n", ""), "\n") {
		t.Errorf("board line endings changed:\n%s", updatedBoard)
	}

	// Exact retry is idempotent and leaves both files byte-identical.
	code, out, errOut = run(t, env, "card", "complete",
		"--note", note, "--board", board,
		"--result", "Implemented guarded completion.",
		"--verification", "go test ./internal/cli",
		"--limitations", "No live provider test.",
		"--json")
	if code != 0 {
		t.Fatalf("repeat complete = %d out=%s err=%s", code, out, errOut)
	}
	var second completionJSON
	if err := json.Unmarshal([]byte(out), &second); err != nil {
		t.Fatal(err)
	}
	if !second.NoteRecorded || second.NoteChanged || second.BoardMoved || !second.AlreadyDone {
		t.Fatalf("second = %+v", second)
	}
	if got, _ := os.ReadFile(note); string(got) != string(updatedNote) {
		t.Fatalf("repeat changed note:\n%s", got)
	}
	if got, _ := os.ReadFile(board); string(got) != string(updatedBoard) {
		t.Fatalf("repeat changed board:\n%s", got)
	}
}

func TestCardCLICompleteReportsPartialBoardFailureAndRetriesSafely(t *testing.T) {
	dir := t.TempDir()
	board := filepath.Join(dir, "Board.md")
	note := filepath.Join(dir, "Plan.md")
	duplicateDone := "---\nkanban-plugin: board\n---\n## Todo\n- [ ] [[Plan]]\n## Done\n- [ ] One\n## done \n- [ ] Two\n"
	if err := os.WriteFile(board, []byte(duplicateDone), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(note, []byte("---\ntitle: Plan\nstatus: work\n---\n# Plan\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := automationEnv(t, dir, map[string]string{"CROW_CARD_NOTE": note, "CROW_BOARD_PATH": board})

	code, out, errOut := run(t, env, "card", "complete", "--result", "Verified.", "--json")
	if code == 0 {
		t.Fatalf("duplicate Done succeeded: %s", out)
	}
	var partial completionJSON
	if err := json.Unmarshal([]byte(out), &partial); err != nil {
		t.Fatalf("partial JSON = %q: %v", out, err)
	}
	if !partial.NoteRecorded || !partial.NoteChanged || partial.BoardMoved || partial.Error == "" {
		t.Fatalf("partial = %+v", partial)
	}
	if !strings.Contains(errOut, "completion is recorded") || !strings.Contains(errOut, "board task was not moved") || !strings.Contains(strings.ToLower(errOut), "done") {
		t.Fatalf("partial stderr = %q", errOut)
	}
	if got, _ := os.ReadFile(board); string(got) != duplicateDone {
		t.Fatalf("failed move changed board:\n%s", got)
	}
	if got, _ := os.ReadFile(note); !strings.Contains(string(got), "agent_result: Verified.\n") {
		t.Fatalf("completion note was not retained:\n%s", got)
	}

	// The user resolves the duplicate heading outside Crow, then retries.
	fixedBoard := "---\nkanban-plugin: board\n---\n## Todo\n- [ ] [[Plan]]\n## Done\n- [ ] One\n- [ ] Two\n"
	if err := os.WriteFile(board, []byte(fixedBoard), 0o600); err != nil {
		t.Fatal(err)
	}
	noteBeforeRetry, _ := os.ReadFile(note)
	code, out, errOut = run(t, env, "card", "complete", "--result", "Verified.", "--json")
	if code != 0 {
		t.Fatalf("retry complete = %d out=%s err=%s", code, out, errOut)
	}
	var retry completionJSON
	if err := json.Unmarshal([]byte(out), &retry); err != nil {
		t.Fatal(err)
	}
	if !retry.NoteRecorded || retry.NoteChanged || !retry.BoardMoved || retry.AlreadyDone {
		t.Fatalf("retry = %+v", retry)
	}
	if got, _ := os.ReadFile(note); string(got) != string(noteBeforeRetry) {
		t.Fatalf("retry rewrote completed note:\n%s", got)
	}
	if got, _ := os.ReadFile(board); !strings.Contains(string(got), "## Todo\n## Done\n- [ ] [[Plan]]\n- [ ] One\n- [ ] Two\n") {
		t.Fatalf("retry board = \n%s", got)
	}
}

func TestCardCLICompleteHonorsNoteAndBoardLocks(t *testing.T) {
	dir := t.TempDir()
	board := filepath.Join(dir, "Board.md")
	note := filepath.Join(dir, "Plan.md")
	boardText := "---\nkanban-plugin: board\n---\n## Todo\n- [ ] [[Plan]]\n## Done\n"
	noteText := "---\ntitle: Plan\nstatus: work\n---\n# Plan\n"
	if err := os.WriteFile(board, []byte(boardText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(note, []byte(noteText), 0o600); err != nil {
		t.Fatal(err)
	}

	noteLocks := filepath.Join(dir, "note-lock.json")
	if err := os.WriteFile(noteLocks, []byte(`[{"path":`+strconvQuote(note)+`,"owner":"note owner","updated":"now"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	env := automationEnv(t, dir, map[string]string{
		"CROW_LOCK_FIXTURE": noteLocks,
		"CROW_CARD_NOTE":    note,
		"CROW_BOARD_PATH":   board,
	})
	code, out, errOut := run(t, env, "card", "complete", "--result", "Implemented.")
	if code == 0 || !strings.Contains(errOut, "note owner") || !strings.Contains(errOut, "not recorded") {
		t.Fatalf("locked note = %d out=%s err=%q", code, out, errOut)
	}
	if got, _ := os.ReadFile(note); string(got) != noteText {
		t.Fatalf("locked note changed:\n%s", got)
	}
	if got, _ := os.ReadFile(board); string(got) != boardText {
		t.Fatalf("locked-note failure changed board:\n%s", got)
	}

	boardLocks := filepath.Join(dir, "board-lock.json")
	if err := os.WriteFile(boardLocks, []byte(`[{"path":`+strconvQuote(board)+`,"owner":"board owner","updated":"now"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	env = automationEnv(t, dir, map[string]string{
		"CROW_LOCK_FIXTURE": boardLocks,
		"CROW_CARD_NOTE":    note,
		"CROW_BOARD_PATH":   board,
	})
	code, out, errOut = run(t, env, "card", "complete", "--result", "Implemented.", "--json")
	if code == 0 || !strings.Contains(errOut, "board owner") || !strings.Contains(errOut, "completion is recorded") || !strings.Contains(errOut, "board task was not moved") {
		t.Fatalf("locked board = %d out=%s err=%q", code, out, errOut)
	}
	var partial completionJSON
	if err := json.Unmarshal([]byte(out), &partial); err != nil {
		t.Fatalf("locked board JSON = %q: %v", out, err)
	}
	if !partial.NoteRecorded || partial.BoardMoved {
		t.Fatalf("locked board partial = %+v", partial)
	}
	if got, _ := os.ReadFile(note); !strings.Contains(string(got), "agent_status: done\n") {
		t.Fatalf("note completion was not persisted before board lock failure:\n%s", got)
	}
	if got, _ := os.ReadFile(board); string(got) != boardText {
		t.Fatalf("locked board changed:\n%s", got)
	}
}

func TestCardCLICompleteRejectsAmbiguousTaskAndMissingDone(t *testing.T) {
	dir := t.TempDir()
	board := filepath.Join(dir, "Board.md")
	note := filepath.Join(dir, "Plan.md")
	ambiguous := "---\nkanban-plugin: board\n---\n## Todo\n- [ ] [[Plan]]\n## Done\n- [ ] [[Plan]]\n"
	if err := os.WriteFile(board, []byte(ambiguous), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(note, []byte("---\ntitle: Plan\n---\n# Plan\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := automationEnv(t, dir, nil)
	code, _, errOut := run(t, env, "card", "complete", "--note", note, "--board", board, "--result", "Done.")
	if code == 0 || !strings.Contains(errOut, "more than one") || !strings.Contains(errOut, "not moved") {
		t.Fatalf("ambiguous task = %d err=%q", code, errOut)
	}
	if got, _ := os.ReadFile(board); string(got) != ambiguous {
		t.Fatalf("ambiguous task changed board:\n%s", got)
	}
}

func TestCardCLICompleteRetryWithOmittedOptionalFlagsPreservesEvidence(t *testing.T) {
	dir := t.TempDir()
	board := filepath.Join(dir, "Board.md")
	note := filepath.Join(dir, "Plan.md")
	boardText := "---\nkanban-plugin: board\n---\n## Done\n- [ ] [[Plan]]\n"
	noteText := strings.Join([]string{
		"---",
		"title: Plan",
		"status: work",
		"agent_status: done",
		"agent_status_detail: Implemented the change.",
		"agent_result: Implemented the change.",
		"agent_verification: go test ./...",
		"agent_limitations: No live provider run.",
		"agent_completed: 2026-12-21T09:00:00Z",
		"agent_updated: 2026-12-21T09:00:00Z",
		"---",
		"# Plan",
		"",
	}, "\n")
	if err := os.WriteFile(board, []byte(boardText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(note, []byte(noteText), 0o600); err != nil {
		t.Fatal(err)
	}
	env := automationEnv(t, dir, map[string]string{"CROW_CARD_NOTE": note, "CROW_BOARD_PATH": board})
	code, out, errOut := run(t, env, "card", "complete", "--result", "Implemented the change.", "--json")
	if code != 0 {
		t.Fatalf("complete = %d out=%s err=%s", code, out, errOut)
	}
	var outcome completionJSON
	if err := json.Unmarshal([]byte(out), &outcome); err != nil {
		t.Fatalf("JSON = %q: %v", out, err)
	}
	if !outcome.NoteRecorded || outcome.NoteChanged || outcome.BoardMoved || !outcome.AlreadyDone {
		t.Fatalf("outcome = %+v", outcome)
	}
	if got, _ := os.ReadFile(note); string(got) != noteText {
		t.Fatalf("retry with omitted optional flags changed note:\n%s", got)
	}
	if got, _ := os.ReadFile(board); string(got) != boardText {
		t.Fatalf("already-Done board changed:\n%s", got)
	}
}

func TestCardCLICompleteRejectsRetainedDraftThroughSymlinkedNotePath(t *testing.T) {
	dir := t.TempDir()
	realDir := filepath.Join(dir, "real")
	if err := os.MkdirAll(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	aliasDir := filepath.Join(dir, "alias")
	if err := os.Symlink(realDir, aliasDir); err != nil {
		t.Fatal(err)
	}
	board := filepath.Join(realDir, "Board.md")
	note := filepath.Join(realDir, "Plan.md")
	boardText := "---\nkanban-plugin: board\n---\n## Todo\n- [ ] [[Plan]]\n## Done\n"
	noteText := "---\ntitle: Plan\nstatus: work\n---\n# Plan\n"
	if err := os.WriteFile(board, []byte(boardText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(note, []byte(noteText), 0o600); err != nil {
		t.Fatal(err)
	}
	workspacePath := filepath.Join(dir, "workspace.json")
	ws := workspace.New()
	ws.AddDraft(workspace.Draft{
		ID: "draft-1", TargetPath: note, DraftPath: filepath.Join(dir, "draft.md"),
		TargetKind: "note", CreatedAt: "2026-12-21T09:00:00Z",
	})
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	env := automationEnv(t, dir, map[string]string{
		"CROW_WORKSPACE_PATH": workspacePath,
		"CROW_CARD_NOTE":      filepath.Join(aliasDir, "Plan.md"),
		"CROW_BOARD_PATH":     board,
	})
	code, out, errOut := run(t, env, "card", "complete", "--result", "Should not write.", "--json")
	if code == 0 || !strings.Contains(strings.ToLower(errOut), "draft") {
		t.Fatalf("draft through symlink = %d out=%s err=%q", code, out, errOut)
	}
	var outcome completionJSON
	if err := json.Unmarshal([]byte(out), &outcome); err != nil {
		t.Fatalf("JSON = %q: %v", out, err)
	}
	if outcome.NoteRecorded || outcome.NoteChanged || outcome.BoardMoved {
		t.Fatalf("outcome = %+v", outcome)
	}
	if got, _ := os.ReadFile(note); string(got) != noteText {
		t.Fatalf("retained-draft note changed:\n%s", got)
	}
	if got, _ := os.ReadFile(board); string(got) != boardText {
		t.Fatalf("retained-draft board changed:\n%s", got)
	}
}

func TestCardCLICompleteUsesWikiLinkNotStaleCardKeyAndPreservesSession(t *testing.T) {
	dir := t.TempDir()
	board := filepath.Join(dir, "Board.md")
	note := filepath.Join(dir, "nested", "Plan.md")
	if err := os.MkdirAll(filepath.Dir(note), 0o700); err != nil {
		t.Fatal(err)
	}
	boardText := strings.Join([]string{
		"---",
		"kanban-plugin: board",
		"---",
		"## Todo",
		"- [ ] Plan",
		"- [ ] Ship work [[nested/Plan|the plan]]",
		"## Done",
		"- [ ] Earlier",
		"",
	}, "\n")
	noteText := "---\ntitle: Plan\nagent_board: " + board + "\nagent_card: board:" + board + "#4\nagent_session: note:" + note + "\n---\n# Plan\n"
	if err := os.WriteFile(board, []byte(boardText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(note, []byte(noteText), 0o600); err != nil {
		t.Fatal(err)
	}
	env := automationEnv(t, dir, map[string]string{"CROW_CARD_NOTE": note, "CROW_BOARD_PATH": board})
	code, out, errOut := run(t, env, "card", "complete", "--result", "Moved the linked task.", "--json")
	if code != 0 {
		t.Fatalf("complete = %d out=%s err=%s", code, out, errOut)
	}
	updatedBoard, _ := os.ReadFile(board)
	if !strings.Contains(string(updatedBoard), "## Todo\n- [ ] Plan\n## Done\n- [ ] Ship work [[nested/Plan|the plan]]\n- [ ] Earlier\n") {
		t.Fatalf("wrong task moved:\n%s", updatedBoard)
	}
	updatedNote, _ := os.ReadFile(note)
	if !strings.Contains(string(updatedNote), "agent_card: board:"+board+"#4\n") ||
		!strings.Contains(string(updatedNote), "agent_session: note:"+note+"\n") {
		t.Fatalf("launch/session metadata changed:\n%s", updatedNote)
	}
}
