package agentboard

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crow/tui/internal/frontmatter"
	"crow/tui/internal/handoff"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
)

func writeFixture(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFixture(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func scalarField(t *testing.T, text, key string) string {
	t.Helper()
	document, err := frontmatter.Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range document.Fields {
		if field.Key == key {
			return frontmatter.Display(field.Node)
		}
	}
	return ""
}

func TestCreateAgentCardBuildsLinkedNoteWithOriginAndLifecycle(t *testing.T) {
	dir := t.TempDir()
	boardPath := filepath.Join(dir, "Delivery.md")
	boardText := "---\nkanban-plugin: board\n---\n## Doing\n- [ ] Existing\n## Doing\n- [ ] Later\n"
	writeFixture(t, boardPath, boardText)
	existing := filepath.Join(dir, "Ship agent board.md")
	writeFixture(t, existing, "keep this note\n")
	snapshot, err := safeio.Read(boardPath)
	if err != nil {
		t.Fatal(err)
	}
	board := markdown.ParseBoard(boardText)
	secondDuplicate := board.Columns[1]
	now := time.Date(2026, 12, 18, 12, 30, 0, 0, time.UTC)

	result, err := Create(CreateRequest{
		BoardPath: boardPath, Title: "Ship agent board", ColumnID: secondDuplicate.ID,
		Expected: snapshot.Revision, SessionKey: "note:test-session", Now: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(result.NotePath) != "Ship agent board 2.md" {
		t.Fatalf("note path = %q, want a collision-free suffix", result.NotePath)
	}
	if readFixture(t, existing) != "keep this note\n" {
		t.Fatal("the existing note was overwritten")
	}
	updatedBoard := readFixture(t, boardPath)
	if !strings.Contains(updatedBoard, "## Doing\n- [ ] Existing\n## Doing\n- [ ] [[Ship agent board 2]]\n- [ ] Later") {
		t.Fatalf("the exact duplicate column did not receive the linked card:\n%s", updatedBoard)
	}
	note := readFixture(t, result.NotePath)
	if got := scalarField(t, note, "title"); got != "Ship agent board" {
		t.Errorf("title = %q", got)
	}
	if got := scalarField(t, note, "origin"); got != "board" {
		t.Errorf("origin = %q", got)
	}
	if got := scalarField(t, note, "agent_status"); got != string(StatusInputRequired) {
		t.Errorf("agent_status = %q", got)
	}
	if got := scalarField(t, note, "agent_board"); got != boardPath {
		t.Errorf("agent_board = %q, want %q", got, boardPath)
	}
	if got := scalarField(t, note, "agent_card"); got != handoff.BoardKey(boardPath, result.ItemID) {
		t.Errorf("agent_card = %q, want the inserted card key", got)
	}
	if got := scalarField(t, note, "agent_column"); got != handoff.BoardKey(boardPath, secondDuplicate.ID) {
		t.Errorf("agent_column = %q", got)
	}
	if got := scalarField(t, note, "agent_session"); got != "note:test-session" {
		t.Errorf("agent_session = %q", got)
	}
	if got := scalarField(t, note, "agent_created"); got != now.Format(time.RFC3339) {
		t.Errorf("agent_created = %q", got)
	}
	if got := scalarField(t, note, "status"); got != "" {
		t.Errorf("workflow status was invented: %q", got)
	}
	for _, want := range []string{"# Ship agent board", "## Activity", "input_required"} {
		if !strings.Contains(note, want) {
			t.Errorf("note missing %q:\n%s", want, note)
		}
	}
}

func TestCreateAgentCardRollsBackOnlyItsNewNoteWhenBoardChanges(t *testing.T) {
	dir := t.TempDir()
	boardPath := filepath.Join(dir, "Board.md")
	writeFixture(t, boardPath, "---\nkanban-plugin: board\n---\n## Doing\n- [ ] Existing\n")
	snapshot, err := safeio.Read(boardPath)
	if err != nil {
		t.Fatal(err)
	}
	columnID := markdown.ParseBoard(snapshot.Text).Columns[0].ID
	external := snapshot.Text + "External edit retained.\n"
	calls := 0
	guard := func(path string) error {
		calls++
		if calls == 2 {
			_, err := safeio.Save(path, external, snapshot.Revision)
			return err
		}
		return nil
	}
	_, err = Create(CreateRequest{BoardPath: boardPath, Title: "New work", ColumnID: columnID, Expected: snapshot.Revision, Guard: guard})
	if !errors.Is(err, safeio.ErrChanged) {
		t.Fatalf("error = %v, want the board revision conflict", err)
	}
	if got := readFixture(t, boardPath); got != external {
		t.Fatalf("the external board edit was overwritten:\n%s", got)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "New work.md")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("the unlinked new note was not rolled back: %v", statErr)
	}
	if calls < 2 {
		t.Fatalf("guard calls = %d, want a second check before saving", calls)
	}
}

func TestSetStatusPreservesWorkflowMetadataBodyAndCRLF(t *testing.T) {
	dir := t.TempDir()
	notePath := filepath.Join(dir, "Note.md")
	body := "# Note\r\n\r\nKeep this body exactly.\r\n"
	original := "---\r\ntitle: Note\r\nstatus: work\r\ncustom: [one, two]\r\nagent_status: input_required\r\n---\r\n" + body
	writeFixture(t, notePath, original)
	now := time.Date(2026, 12, 18, 13, 0, 0, 0, time.UTC)
	guardCalls := 0
	result, err := SetStatus(StatusRequest{
		NotePath: notePath, Status: StatusDone, Detail: "Verified the result.",
		BoardPath: "/vault/Board.md", CardKey: "board:/vault/Board.md#8", SessionKey: "note:/vault/Note.md",
		Now: now, Guard: func(string) error { guardCalls++; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Changed {
		t.Fatal("status update reported no change")
	}
	updated := readFixture(t, notePath)
	for _, want := range []string{
		"status: work\r\n", "custom: [one, two]\r\n", "agent_status: done\r\n",
		"agent_status_detail: Verified the result.\r\n", "agent_board: /vault/Board.md\r\n",
		"agent_card: board:/vault/Board.md#8\r\n", "agent_session: note:/vault/Note.md\r\n",
		"agent_updated: \"2026-12-18T13:00:00Z\"\r\n",
	} {
		if !strings.Contains(updated, want) {
			t.Errorf("updated note missing %q:\n%s", want, updated)
		}
	}
	if !strings.HasSuffix(updated, body) {
		t.Errorf("body changed:\n%s", updated)
	}
	if strings.Contains(strings.ReplaceAll(updated, "\r\n", ""), "\n") {
		t.Error("status update introduced mixed line endings")
	}
	if guardCalls != 2 {
		t.Errorf("guard calls = %d, want before-read and before-save checks", guardCalls)
	}

	beforeInvalid := updated
	_, err = SetStatus(StatusRequest{NotePath: notePath, Status: Status("completed")})
	if err == nil || !strings.Contains(err.Error(), "input_required") {
		t.Fatalf("invalid status error = %v", err)
	}
	if got := readFixture(t, notePath); got != beforeInvalid {
		t.Fatal("invalid status changed the note")
	}
}

func TestSetStatusDoesNotOverwriteConcurrentNoteEdit(t *testing.T) {
	dir := t.TempDir()
	notePath := filepath.Join(dir, "Note.md")
	writeFixture(t, notePath, "---\ntitle: Note\nagent_status: working\n---\n# Note\n")
	snapshot, err := safeio.Read(notePath)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	external := "---\ntitle: Note\nagent_status: working\ncustom: external\n---\n# External\n"
	_, err = SetStatus(StatusRequest{
		NotePath: notePath, Status: StatusDone,
		Guard: func(path string) error {
			calls++
			if calls == 2 {
				_, saveErr := safeio.Save(path, external, snapshot.Revision)
				return saveErr
			}
			return nil
		},
	})
	if !errors.Is(err, safeio.ErrChanged) {
		t.Fatalf("error = %v, want a revision conflict", err)
	}
	if got := readFixture(t, notePath); got != external {
		t.Fatalf("external note edit was overwritten: %q", got)
	}
}
