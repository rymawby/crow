package agentboard

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
)

func intakeTestBoard(t *testing.T, dir string) (string, string, safeio.Revision, int, int) {
	t.Helper()
	boardPath := filepath.Join(dir, "Board.md")
	text := "---\nkanban-plugin: board\n---\n## Doing\n- [ ] Existing\n## Doing\n- [ ] Later\n## Spec\n- [ ] Draft\n"
	writeFixture(t, boardPath, text)
	snapshot, err := safeio.Read(boardPath)
	if err != nil {
		t.Fatal(err)
	}
	board := markdown.ParseBoard(snapshot.Text)
	return boardPath, snapshot.Text, snapshot.Revision, board.Columns[1].ID, board.Columns[2].ID
}

func readIntakeJournalFile(t *testing.T, journalDir, operationID string) map[string]any {
	t.Helper()
	path := filepath.Join(journalDir, "intake-"+operationID+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	return decoded
}

func TestIntakeJournalPersistsBeforeSideEffectsAndIsIdempotent(t *testing.T) {
	root := t.TempDir()
	boardPath, originalBoard, revision, exactColumn, _ := intakeTestBoard(t, root)
	journalDir := filepath.Join(root, "state", "intake")
	journal, err := NewIntakeJournal(journalDir)
	if err != nil {
		t.Fatal(err)
	}
	beforeDir, err := os.Stat(journalDir)
	if err != nil {
		t.Fatal(err)
	}
	if beforeDir.Mode().Perm() != 0o700 {
		t.Fatalf("journal directory mode = %o, want 700", beforeDir.Mode().Perm())
	}
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	guardCalls := 0
	request := IntakeCreateRequest{
		OperationID: "intake-op-1",
		BoardPath:   boardPath,
		ColumnID:    exactColumn,
		Expected:    revision,
		Title:       "  Draft launch notes  ",
		Request:     "Write a specification for the launch rollout.",
		Intent:      IntakeSpecification,
		Now:         now,
	}
	request.Guard = func(path string) error {
		guardCalls++
		if guardCalls == 2 {
			if path != boardPath {
				t.Errorf("guard path = %q, want board path", path)
			}
			if current := readFixture(t, boardPath); current != originalBoard {
				t.Fatalf("board changed before the journal reached creating:\n%s", current)
			}
			if _, statErr := os.Stat(filepath.Join(root, "Draft launch notes.md")); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("note existed before side effects: %v", statErr)
			}
			record := readIntakeJournalFile(t, journalDir, request.OperationID)
			if record["operation_id"] != request.OperationID {
				t.Errorf("persisted operation_id = %v", record["operation_id"])
			}
			if record["board_revision"] != revision.String() {
				t.Errorf("persisted board_revision = %v, want %s", record["board_revision"], revision.String())
			}
			if got, ok := record["column_id"].(float64); !ok || int(got) != exactColumn {
				t.Errorf("persisted column_id = %v, want %d", record["column_id"], exactColumn)
			}
			if record["title"] != "Draft launch notes" {
				t.Errorf("persisted title = %v", record["title"])
			}
			if record["request"] != request.Request {
				t.Errorf("persisted request = %v", record["request"])
			}
			if record["intent"] != "specification" {
				t.Errorf("persisted intent = %v", record["intent"])
			}
			if record["phase"] != "creating" {
				t.Errorf("persisted phase = %v, want creating", record["phase"])
			}
			info, statErr := os.Stat(filepath.Join(journalDir, "intake-"+request.OperationID+".json"))
			if statErr != nil {
				t.Fatal(statErr)
			}
			if info.Mode().Perm() != 0o600 {
				t.Errorf("journal record mode = %o, want 600", info.Mode().Perm())
			}
		}
		return nil
	}

	result, err := journal.Create(request)
	if err != nil {
		t.Fatal(err)
	}
	if result.OperationID != request.OperationID || result.BoardPath != boardPath {
		t.Fatalf("result identity = %+v", result)
	}
	if filepath.Base(result.NotePath) != "Draft launch notes.md" || result.NoteName != "Draft launch notes" {
		t.Fatalf("note path = %q, name = %q", result.NotePath, result.NoteName)
	}
	if result.ColumnID != exactColumn {
		t.Fatalf("result column = %d, want %d", result.ColumnID, exactColumn)
	}
	if result.BoardRevision == revision {
		t.Fatal("result did not record the post-save board revision")
	}
	if guardCalls < 2 {
		t.Fatalf("guard calls = %d, want checks before creation", guardCalls)
	}
	updatedBoard := readFixture(t, boardPath)
	if !strings.Contains(updatedBoard, "## Doing\n- [ ] Existing\n## Doing\n- [ ] [[Draft launch notes]]\n- [ ] Later") {
		t.Fatalf("the exact duplicate column did not receive the linked card:\n%s", updatedBoard)
	}
	note := readFixture(t, result.NotePath)
	if strings.Contains(note, request.OperationID) {
		t.Fatal("private operation id leaked into the note")
	}
	if strings.Contains(updatedBoard, request.OperationID) {
		t.Fatal("private operation id leaked into the board")
	}
	if got := scalarField(t, note, "title"); got != "Draft launch notes" {
		t.Errorf("note title = %q", got)
	}
	if got := scalarField(t, note, "origin"); got != "board" {
		t.Errorf("note origin = %q", got)
	}
	if got := scalarField(t, note, "agent_status"); got != string(StatusWorking) {
		t.Errorf("note agent_status = %q", got)
	}
	if got := scalarField(t, note, "agent_board"); got != boardPath {
		t.Errorf("note agent_board = %q", got)
	}
	if got := scalarField(t, note, "agent_column"); got != result.ColumnKey {
		t.Errorf("note agent_column = %q, want %q", got, result.ColumnKey)
	}

	lookup, err := journal.Lookup(request.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if lookup.Phase != IntakePhaseCompleted {
		t.Fatalf("lookup phase = %q, want completed", lookup.Phase)
	}
	if lookup.BoardRevision != revision || lookup.ColumnID != exactColumn || lookup.ColumnTitle != "Doing" {
		t.Fatalf("lookup = %+v", lookup)
	}
	if lookup.Title != "Draft launch notes" || lookup.Request != request.Request || lookup.Intent != IntakeSpecification {
		t.Fatalf("lookup request fields = %+v", lookup)
	}
	if lookup.Result == nil || !reflect.DeepEqual(*lookup.Result, result) {
		t.Fatalf("lookup result = %+v, want %+v", lookup.Result, result)
	}

	replayed, err := journal.Create(request)
	if err != nil {
		t.Fatal(err)
	}
	if replayed != result {
		t.Fatalf("replayed result = %+v, want %+v", replayed, result)
	}
	if got := readFixture(t, boardPath); got != updatedBoard {
		t.Fatalf("idempotent replay changed the board:\n%s", got)
	}
	if got := readFixture(t, result.NotePath); got != note {
		t.Fatal("idempotent replay changed the note")
	}
	if count := strings.Count(readFixture(t, boardPath), "[[Draft launch notes]]"); count != 1 {
		t.Fatalf("linked task count = %d, want 1", count)
	}

	for _, mutate := range []struct {
		name string
		edit func(*IntakeCreateRequest)
	}{
		{"title", func(r *IntakeCreateRequest) { r.Title = "Another title" }},
		{"request", func(r *IntakeCreateRequest) { r.Request = "Different request" }},
		{"intent", func(r *IntakeCreateRequest) { r.Intent = IntakeImplementation }},
		{"column", func(r *IntakeCreateRequest) { r.ColumnID = exactColumn + 1 }},
		{"revision", func(r *IntakeCreateRequest) { r.Expected = safeio.Revision{1} }},
		{"board", func(r *IntakeCreateRequest) { r.BoardPath = filepath.Join(root, "Other.md") }},
	} {
		t.Run("reused operation id with changed "+mutate.name, func(t *testing.T) {
			changed := request
			changed.Guard = nil
			mutate.edit(&changed)
			_, err := journal.Create(changed)
			if !errors.Is(err, ErrIntakeOperationConflict) {
				t.Fatalf("error = %v, want ErrIntakeOperationConflict", err)
			}
			if got := readFixture(t, boardPath); got != updatedBoard {
				t.Fatal("conflicting operation id changed the board")
			}
			if _, statErr := os.Stat(filepath.Join(root, "Another.md")); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("conflicting operation id created another board: %v", statErr)
			}
		})
	}
}

func TestIntakeJournalRefusesUncertainCrashWindowWithoutDuplicating(t *testing.T) {
	root := t.TempDir()
	boardPath, originalBoard, revision, exactColumn, _ := intakeTestBoard(t, root)
	journalDir := filepath.Join(root, "journal")
	journal, err := NewIntakeJournal(journalDir)
	if err != nil {
		t.Fatal(err)
	}
	request := IntakeCreateRequest{
		OperationID: "crash-op",
		BoardPath:   boardPath,
		ColumnID:    exactColumn,
		Expected:    revision,
		Title:       "Crash window",
		Request:     "Start work on the crash window.",
		Intent:      IntakeImplementation,
	}
	calls := 0
	request.Guard = func(string) error {
		calls++
		if calls == 2 {
			panic("simulated process crash before note creation")
		}
		return nil
	}
	func() {
		defer func() {
			if recovered := recover(); recovered == nil {
				t.Fatal("expected the simulated crash to stop the call")
			}
		}()
		_, _ = journal.Create(request)
	}()
	if got := readFixture(t, boardPath); got != originalBoard {
		t.Fatalf("crash window changed the board:\n%s", got)
	}
	if _, statErr := os.Stat(filepath.Join(root, "Crash window.md")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("crash window created a note: %v", statErr)
	}
	record := readIntakeJournalFile(t, journalDir, request.OperationID)
	if record["phase"] != "creating" {
		t.Fatalf("crash left phase = %v, want creating", record["phase"])
	}

	restarted, err := NewIntakeJournal(journalDir)
	if err != nil {
		t.Fatal(err)
	}
	guardCalled := false
	request.Guard = func(string) error {
		guardCalled = true
		return nil
	}
	_, err = restarted.Create(request)
	if !errors.Is(err, ErrIntakeUncertain) {
		t.Fatalf("retry error = %v, want ErrIntakeUncertain", err)
	}
	if guardCalled {
		t.Fatal("uncertain retry invoked the guard before refusing")
	}
	if got := readFixture(t, boardPath); got != originalBoard {
		t.Fatalf("uncertain retry changed the board:\n%s", got)
	}
	if _, statErr := os.Stat(filepath.Join(root, "Crash window.md")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("uncertain retry created a note: %v", statErr)
	}
	lookup, err := restarted.Lookup(request.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if lookup.Phase != IntakePhaseCreating {
		t.Fatalf("lookup phase = %q, want creating", lookup.Phase)
	}
}

func TestIntakeJournalMarksCreateFailureUncertainAndRefusesRetry(t *testing.T) {
	root := t.TempDir()
	boardPath, originalBoard, revision, exactColumn, _ := intakeTestBoard(t, root)
	journal, err := NewIntakeJournal(filepath.Join(root, "journal"))
	if err != nil {
		t.Fatal(err)
	}
	guardErr := errors.New("board is locked by another editor")
	request := IntakeCreateRequest{
		OperationID: "guard-error-op",
		BoardPath:   boardPath,
		ColumnID:    exactColumn,
		Expected:    revision,
		Title:       "Guarded work",
		Request:     "Fix the guarded work item.",
		Intent:      IntakeImplementation,
	}
	calls := 0
	request.Guard = func(string) error {
		calls++
		if calls == 2 {
			return guardErr
		}
		return nil
	}
	_, err = journal.Create(request)
	if !errors.Is(err, ErrIntakeUncertain) || !errors.Is(err, guardErr) {
		t.Fatalf("error = %v, want uncertain joined with guard error", err)
	}
	lookup, err := journal.Lookup(request.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if lookup.Phase != IntakePhaseUncertain || !strings.Contains(lookup.Error, guardErr.Error()) {
		t.Fatalf("lookup = %+v, want uncertain with error detail", lookup)
	}
	if got := readFixture(t, boardPath); got != originalBoard {
		t.Fatalf("failed creation changed the board:\n%s", got)
	}
	if _, statErr := os.Stat(filepath.Join(root, "Guarded work.md")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("failed creation created a note: %v", statErr)
	}
	request.Guard = func(string) error {
		t.Fatal("guard must not run on an uncertain retry")
		return nil
	}
	_, err = journal.Create(request)
	if !errors.Is(err, ErrIntakeUncertain) {
		t.Fatalf("retry error = %v, want ErrIntakeUncertain", err)
	}
	if got := readFixture(t, boardPath); got != originalBoard {
		t.Fatalf("uncertain retry changed the board:\n%s", got)
	}
}

func TestIntakeJournalStaleRevisionIsRefusedBeforeSideEffects(t *testing.T) {
	root := t.TempDir()
	boardPath, originalBoard, revision, exactColumn, _ := intakeTestBoard(t, root)
	journalDir := filepath.Join(root, "journal")
	journal, err := NewIntakeJournal(journalDir)
	if err != nil {
		t.Fatal(err)
	}
	external := originalBoard + "External edit from another writer.\n"
	writeFixture(t, boardPath, external)
	_, err = journal.Create(IntakeCreateRequest{
		OperationID: "stale-op",
		BoardPath:   boardPath,
		ColumnID:    exactColumn,
		Expected:    revision,
		Title:       "Stale work",
		Request:     "Create against the stale revision.",
		Intent:      IntakeSpecification,
	})
	if !errors.Is(err, safeio.ErrChanged) {
		t.Fatalf("error = %v, want safeio.ErrChanged", err)
	}
	if got := readFixture(t, boardPath); got != external {
		t.Fatalf("stale rejection changed the board:\n%s", got)
	}
	if _, statErr := os.Stat(filepath.Join(root, "Stale work.md")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("stale rejection created a note: %v", statErr)
	}
	if entries, err := os.ReadDir(journalDir); err != nil || len(entries) != 0 {
		t.Fatalf("stale rejection left journal entries %v, err = %v", entries, err)
	}
	if _, err := journal.Lookup("stale-op"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("lookup error = %v, want os.ErrNotExist", err)
	}
}

func TestIntakeJournalAllowsRetryFromPlannedPhase(t *testing.T) {
	root := t.TempDir()
	boardPath, _, revision, exactColumn, _ := intakeTestBoard(t, root)
	journalDir := filepath.Join(root, "journal")
	journal, err := NewIntakeJournal(journalDir)
	if err != nil {
		t.Fatal(err)
	}
	opID := "planned-op"
	record := intakeRecord{
		Version:       intakeJournalVersion,
		OperationID:   opID,
		BoardPath:     boardPath,
		BoardRevision: revision.String(),
		ColumnID:      exactColumn,
		ColumnTitle:   "Doing",
		Title:         "Planned work",
		Request:       "Create after a crash while only planned.",
		Intent:        "specification",
		Phase:         IntakePhasePlanned,
	}
	if err := journal.saveRecord(record); err != nil {
		t.Fatal(err)
	}
	result, err := journal.Create(IntakeCreateRequest{
		OperationID: opID,
		BoardPath:   boardPath,
		ColumnID:    exactColumn,
		Expected:    revision,
		Title:       "Planned work",
		Request:     record.Request,
		Intent:      IntakeSpecification,
	})
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(result.NotePath) != "Planned work.md" {
		t.Fatalf("note path = %q", result.NotePath)
	}
	if got := readFixture(t, boardPath); strings.Count(got, "[[Planned work]]") != 1 {
		t.Fatalf("planned retry did not create exactly one task:\n%s", got)
	}
}

func TestIntakeJournalCollisionsAreSuffixedAndOperationIdsAreSafe(t *testing.T) {
	root := t.TempDir()
	boardPath, _, revision, exactColumn, _ := intakeTestBoard(t, root)
	existingPath := filepath.Join(root, "Plan.md")
	writeFixture(t, existingPath, "keep this authored note\n")
	journalDir := filepath.Join(root, "journal")
	journal, err := NewIntakeJournal(journalDir)
	if err != nil {
		t.Fatal(err)
	}
	base := IntakeCreateRequest{
		BoardPath: boardPath,
		ColumnID:  exactColumn,
		Expected:  revision,
		Title:     "Plan",
		Request:   "Draft the plan.",
		Intent:    IntakeSpecification,
	}
	first := base
	first.OperationID = "plan-op-1"
	firstResult, err := journal.Create(first)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(firstResult.NotePath) != "Plan 2.md" {
		t.Fatalf("first collision note = %q, want Plan 2.md", firstResult.NotePath)
	}
	if got := readFixture(t, existingPath); got != "keep this authored note\n" {
		t.Fatalf("existing note changed: %q", got)
	}
	second := base
	second.OperationID = "plan-op-2"
	afterFirst, err := safeio.Read(boardPath)
	if err != nil {
		t.Fatal(err)
	}
	second.Expected = afterFirst.Revision
	secondResult, err := journal.Create(second)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(secondResult.NotePath) != "Plan 3.md" {
		t.Fatalf("second collision note = %q, want Plan 3.md", secondResult.NotePath)
	}
	if got := readFixture(t, existingPath); got != "keep this authored note\n" {
		t.Fatalf("existing note changed after second collision: %q", got)
	}
	boardText := readFixture(t, boardPath)
	for _, want := range []string{"[[Plan 2]]", "[[Plan 3]]"} {
		if !strings.Contains(boardText, want) {
			t.Errorf("board missing %q:\n%s", want, boardText)
		}
	}

	beforeBoard := readFixture(t, boardPath)
	outside := filepath.Join(root, "escape.json")
	invalidIDs := []string{
		"", ".", "..", "../escape", "a/b", `a\b`, ".hidden", "id\x00bad",
		strings.Repeat("a", 129),
	}
	for _, opID := range invalidIDs {
		invalid := base
		invalid.OperationID = opID
		invalid.Title = "Must not exist"
		invalid.Request = "Reject this operation id."
		if _, err := journal.Create(invalid); err == nil {
			t.Errorf("operation id %q was accepted", opID)
		}
	}
	if got := readFixture(t, boardPath); got != beforeBoard {
		t.Fatal("invalid operation ids changed the board")
	}
	if _, statErr := os.Stat(outside); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("operation id wrote outside the journal directory: %v", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(root, "Must not exist.md")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("invalid operation id created a note: %v", statErr)
	}
	entries, err := os.ReadDir(journalDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("journal entries = %d, want only the two valid operations", len(entries))
	}

	conflict := base
	conflict.OperationID = first.OperationID
	conflict.Title = "Another plan"
	_, err = journal.Create(conflict)
	if !errors.Is(err, ErrIntakeOperationConflict) {
		t.Fatalf("operation id collision error = %v, want ErrIntakeOperationConflict", err)
	}

	idOne, err := NewIntakeOperationID()
	if err != nil {
		t.Fatal(err)
	}
	idTwo, err := NewIntakeOperationID()
	if err != nil {
		t.Fatal(err)
	}
	if idOne == idTwo {
		t.Fatal("generated operation ids collided")
	}
	for _, id := range []string{idOne, idTwo} {
		if err := validateIntakeOperationID(id); err != nil {
			t.Errorf("generated operation id %q rejected: %v", id, err)
		}
	}
}

func TestIntakeJournalFailsClosedOnCorruptionAndPersistenceErrors(t *testing.T) {
	t.Run("corrupt record", func(t *testing.T) {
		root := t.TempDir()
		boardPath, originalBoard, revision, exactColumn, _ := intakeTestBoard(t, root)
		journalDir := filepath.Join(root, "journal")
		journal, err := NewIntakeJournal(journalDir)
		if err != nil {
			t.Fatal(err)
		}
		recordPath, err := journal.recordPath("corrupt-op")
		if err != nil {
			t.Fatal(err)
		}
		writeFixture(t, recordPath, "{not valid json")
		_, err = journal.Create(IntakeCreateRequest{
			OperationID: "corrupt-op",
			BoardPath:   boardPath,
			ColumnID:    exactColumn,
			Expected:    revision,
			Title:       "Corrupt",
			Request:     "Do not continue from a corrupt record.",
			Intent:      IntakeOther,
		})
		if !errors.Is(err, ErrIntakeCorruptRecord) {
			t.Fatalf("error = %v, want ErrIntakeCorruptRecord", err)
		}
		if got := readFixture(t, boardPath); got != originalBoard {
			t.Fatal("corrupt record changed the board")
		}
		if _, statErr := os.Stat(filepath.Join(root, "Corrupt.md")); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("corrupt record created a note: %v", statErr)
		}
	})

	t.Run("journal write failure before side effects", func(t *testing.T) {
		root := t.TempDir()
		boardPath, originalBoard, revision, exactColumn, _ := intakeTestBoard(t, root)
		journalDir := filepath.Join(root, "journal")
		journal, err := NewIntakeJournal(journalDir)
		if err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(journalDir, 0o700)
		request := IntakeCreateRequest{
			OperationID: "unwritable-before-op",
			BoardPath:   boardPath,
			ColumnID:    exactColumn,
			Expected:    revision,
			Title:       "Unwritable",
			Request:     "Fail before create when the journal cannot be saved.",
			Intent:      IntakeOther,
		}
		request.Guard = func(string) error {
			return os.Chmod(journalDir, 0o500)
		}
		_, err = journal.Create(request)
		if !errors.Is(err, ErrIntakePersistence) {
			t.Fatalf("error = %v, want ErrIntakePersistence", err)
		}
		if got := readFixture(t, boardPath); got != originalBoard {
			t.Fatal("journal persistence failure changed the board")
		}
		if _, statErr := os.Stat(filepath.Join(root, "Unwritable.md")); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("journal persistence failure created a note: %v", statErr)
		}
	})

	t.Run("completion journal write failure fails closed and never duplicates", func(t *testing.T) {
		root := t.TempDir()
		boardPath, originalBoard, revision, exactColumn, _ := intakeTestBoard(t, root)
		journalDir := filepath.Join(root, "journal")
		journal, err := NewIntakeJournal(journalDir)
		if err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(journalDir, 0o700)
		request := IntakeCreateRequest{
			OperationID: "unwritable-after-op",
			BoardPath:   boardPath,
			ColumnID:    exactColumn,
			Expected:    revision,
			Title:       "Created but unrecorded",
			Request:     "Keep the card and note when journal completion fails.",
			Intent:      IntakeImplementation,
		}
		calls := 0
		request.Guard = func(string) error {
			calls++
			if calls == 3 {
				return os.Chmod(journalDir, 0o500)
			}
			return nil
		}
		result, err := journal.Create(request)
		if !errors.Is(err, ErrIntakePersistence) {
			t.Fatalf("error = %v, want ErrIntakePersistence", err)
		}
		if result.NotePath == "" || filepath.Base(result.NotePath) != "Created but unrecorded.md" {
			t.Fatalf("result after failed completion = %+v", result)
		}
		if _, statErr := os.Stat(result.NotePath); statErr != nil {
			t.Fatalf("created note is missing: %v", statErr)
		}
		if got := readFixture(t, boardPath); got == originalBoard || strings.Count(got, "[[Created but unrecorded]]") != 1 {
			t.Fatalf("board did not keep exactly one card:\n%s", got)
		}
		if err := os.Chmod(journalDir, 0o700); err != nil {
			t.Fatal(err)
		}
		lookup, err := journal.Lookup(request.OperationID)
		if err != nil {
			t.Fatal(err)
		}
		if lookup.Phase != IntakePhaseCreating {
			t.Fatalf("phase after failed completion = %q, want creating", lookup.Phase)
		}
		request.Guard = func(string) error {
			t.Fatal("uncertain retry must not invoke guard")
			return nil
		}
		_, err = journal.Create(request)
		if !errors.Is(err, ErrIntakeUncertain) {
			t.Fatalf("retry error = %v, want ErrIntakeUncertain", err)
		}
		if got := readFixture(t, boardPath); strings.Count(got, "[[Created but unrecorded]]") != 1 {
			t.Fatalf("retry duplicated the card:\n%s", got)
		}
		if _, statErr := os.Stat(filepath.Join(root, "Created but unrecorded 2.md")); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("retry created another note: %v", statErr)
		}
	})
}

func TestIntakeJournalValidationRejectsBadRequestsWithoutSideEffects(t *testing.T) {
	root := t.TempDir()
	boardPath, originalBoard, revision, exactColumn, _ := intakeTestBoard(t, root)
	journal, err := NewIntakeJournal(filepath.Join(root, "journal"))
	if err != nil {
		t.Fatal(err)
	}
	base := IntakeCreateRequest{
		OperationID: "valid-op",
		BoardPath:   boardPath,
		ColumnID:    exactColumn,
		Expected:    revision,
		Title:       "Valid title",
		Request:     "Do the work.",
		Intent:      IntakeOther,
	}
	writeFixture(t, filepath.Join(root, "Plain.md"), "not a kanban board\n")
	cases := []struct {
		name string
		edit func(*IntakeCreateRequest)
	}{
		{"blank request", func(r *IntakeCreateRequest) { r.Request = " \n\t " }},
		{"blank title", func(r *IntakeCreateRequest) { r.Title = "   " }},
		{"path title", func(r *IntakeCreateRequest) { r.Title = "../escape" }},
		{"unknown intent", func(r *IntakeCreateRequest) { r.Intent = IntakeKind(99) }},
		{"zero revision", func(r *IntakeCreateRequest) { r.Expected = safeio.Revision{} }},
		{"negative column", func(r *IntakeCreateRequest) { r.ColumnID = -1 }},
		{"missing column", func(r *IntakeCreateRequest) { r.ColumnID = 99999 }},
		{"non-kanban board", func(r *IntakeCreateRequest) { r.BoardPath = filepath.Join(root, "Plain.md") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := base
			tc.edit(&request)
			if _, err := journal.Create(request); err == nil {
				t.Fatal("invalid request was accepted")
			}
			if got := readFixture(t, boardPath); got != originalBoard {
				t.Fatal("invalid request changed the board")
			}
		})
	}
	entries, err := os.ReadDir(filepath.Join(root, "journal"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("invalid requests left %d journal entries", len(entries))
	}
}
