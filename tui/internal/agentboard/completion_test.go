package agentboard

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
)

func TestCompleteRecordsNoteAndMovesLinkedTaskToUniqueDone(t *testing.T) {
	dir := t.TempDir()
	boardPath := filepath.Join(dir, "Board.md")
	notePath := filepath.Join(dir, "Plan.md")
	boardText := strings.Join([]string{
		"---",
		"kanban-plugin: board",
		"---",
		"## Todo",
		"- [ ] First",
		"- [ ] [[Plan]]",
		"  Keep detail",
		"## Done",
		"- [ ] Earlier",
		"%% kanban:settings",
		"{\"kanban-plugin\":\"board\"}",
		"%%",
		"",
	}, "\r\n")
	noteText := strings.Join([]string{
		"---",
		"title: Plan",
		"status: work",
		"custom: keep me",
		"agent_status: working",
		"agent_status_detail: Implementing",
		"agent_board: /stale/board.md",
		"---",
		"# Plan",
		"",
		"Keep this body exactly.",
		"",
	}, "\r\n")
	writeFixture(t, boardPath, boardText)
	writeFixture(t, notePath, noteText)
	now := time.Date(2026, 12, 21, 9, 30, 0, 0, time.UTC)
	noteGuards, boardGuards := 0, 0

	result, err := Complete(CompleteRequest{
		NotePath: notePath, BoardPath: boardPath,
		Result: "Implemented the guarded completion path.", Verification: "go test ./internal/agentboard",
		Limitations: "Provider integration was not exercised.", Now: now,
		GuardNote:  func(string) error { noteGuards++; return nil },
		GuardBoard: func(string) error { boardGuards++; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.NoteRecorded || !result.NoteChanged || !result.BoardMoved || result.AlreadyDone {
		t.Fatalf("result = %+v, want note recorded/changed and board moved", result)
	}
	if result.NotePath != notePath || result.BoardPath != boardPath {
		t.Fatalf("paths = %q %q", result.NotePath, result.BoardPath)
	}
	if noteGuards != 2 || boardGuards != 2 {
		t.Fatalf("guards = note %d board %d, want two checks for each write", noteGuards, boardGuards)
	}

	updatedNote := readFixture(t, notePath)
	for key, want := range map[string]string{
		"title": "Plan", "status": "work", "custom": "keep me",
		"agent_status": string(StatusDone), "agent_status_detail": "Implemented the guarded completion path.",
		"agent_result":       "Implemented the guarded completion path.",
		"agent_verification": "go test ./internal/agentboard",
		"agent_limitations":  "Provider integration was not exercised.",
		"agent_completed":    now.Format(time.RFC3339), "agent_updated": now.Format(time.RFC3339),
	} {
		if got := scalarField(t, updatedNote, key); got != want {
			t.Errorf("note %s = %q, want %q\n%s", key, got, want, updatedNote)
		}
	}
	if !strings.HasSuffix(updatedNote, "# Plan\r\n\r\nKeep this body exactly.\r\n") {
		t.Errorf("body changed:\r\n%s", updatedNote)
	}
	if strings.Contains(strings.ReplaceAll(updatedNote, "\r\n", ""), "\n") {
		t.Errorf("note line endings changed:\r\n%s", updatedNote)
	}
	if got := scalarField(t, updatedNote, "agent_board"); got != "/stale/board.md" {
		t.Errorf("unrelated origin metadata changed: %q", got)
	}

	updatedBoard := readFixture(t, boardPath)
	if !strings.Contains(updatedBoard, "## Todo\r\n- [ ] First\r\n## Done\r\n- [ ] [[Plan]]\r\n  Keep detail\r\n- [ ] Earlier\r\n%% kanban:settings\r\n") {
		t.Fatalf("task was not moved with detail and unrelated text preserved:\r\n%s", updatedBoard)
	}
	if strings.Contains(strings.ReplaceAll(updatedBoard, "\r\n", ""), "\n") {
		t.Errorf("board line endings changed:\r\n%s", updatedBoard)
	}
	board := markdown.ParseBoard(updatedBoard)
	if len(board.Columns) != 2 || len(board.Columns[0].Cards) != 1 || len(board.Columns[1].Cards) != 2 {
		t.Fatalf("board structure = %+v", board.Columns)
	}
	if board.Columns[1].Cards[0].Checked {
		t.Fatal("completion checked the board task")
	}
}

func TestCompleteIsIdempotentWhenTaskIsAlreadyInDone(t *testing.T) {
	dir := t.TempDir()
	boardPath := filepath.Join(dir, "Board.md")
	notePath := filepath.Join(dir, "Plan.md")
	writeFixture(t, boardPath, "---\nkanban-plugin: board\n---\n## Done\n- [ ] [[Plan]]\n")
	writeFixture(t, notePath, "---\ntitle: Plan\nstatus: work\n---\n# Plan\n")
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	request := CompleteRequest{
		NotePath: notePath, BoardPath: boardPath, Result: "Done and verified.", Now: now,
	}

	first, err := Complete(request)
	if err != nil {
		t.Fatal(err)
	}
	if !first.NoteRecorded || !first.NoteChanged || first.BoardMoved || !first.AlreadyDone {
		t.Fatalf("first result = %+v", first)
	}
	boardBefore := readFixture(t, boardPath)
	noteBefore := readFixture(t, notePath)

	request.Now = now.Add(time.Hour)
	second, err := Complete(request)
	if err != nil {
		t.Fatal(err)
	}
	if !second.NoteRecorded || second.NoteChanged || second.BoardMoved || !second.AlreadyDone {
		t.Fatalf("second result = %+v", second)
	}
	if got := readFixture(t, boardPath); got != boardBefore {
		t.Fatalf("already-Done board was rewritten:\n%s", got)
	}
	if got := readFixture(t, notePath); got != noteBefore {
		t.Fatalf("unchanged completion note was rewritten:\n%s", got)
	}
}

func TestCompleteRejectsMissingOrDuplicateDoneAndRetriesWithoutDuplication(t *testing.T) {
	for _, test := range []struct {
		name      string
		boardText string
		wantErr   string
	}{
		{
			name:      "missing Done",
			boardText: "---\nkanban-plugin: board\n---\n## Todo\n- [ ] [[Plan]]\n## Archive\n- [ ] Old\n",
			wantErr:   "Done",
		},
		{
			name:      "duplicate Done",
			boardText: "---\nkanban-plugin: board\n---\n## Todo\n- [ ] [[Plan]]\n## Done\n- [ ] One\n##  done \n- [ ] Two\n",
			wantErr:   "duplicate",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			boardPath := filepath.Join(dir, "Board.md")
			notePath := filepath.Join(dir, "Plan.md")
			writeFixture(t, boardPath, test.boardText)
			writeFixture(t, notePath, "---\ntitle: Plan\nstatus: work\n---\n# Plan\n")
			result, err := Complete(CompleteRequest{
				NotePath: notePath, BoardPath: boardPath, Result: "Verified the change.",
				Now: time.Date(2026, 12, 21, 11, 0, 0, 0, time.UTC),
			})
			if err == nil {
				t.Fatal("expected a destination error")
			}
			if !strings.Contains(err.Error(), test.wantErr) && !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(test.wantErr)) {
				t.Fatalf("error = %v, want mention of %q", err, test.wantErr)
			}
			if !result.NoteRecorded || !result.NoteChanged || result.BoardMoved || result.AlreadyDone {
				t.Fatalf("partial result = %+v", result)
			}
			if got := readFixture(t, boardPath); got != test.boardText {
				t.Fatalf("board changed on failure:\n%s", got)
			}
			if got := scalarField(t, readFixture(t, notePath), "agent_result"); got != "Verified the change." {
				t.Fatalf("note completion was not retained: %q", got)
			}
		})
	}

	t.Run("retry after adding unique Done", func(t *testing.T) {
		dir := t.TempDir()
		boardPath := filepath.Join(dir, "Board.md")
		notePath := filepath.Join(dir, "Plan.md")
		writeFixture(t, boardPath, "---\nkanban-plugin: board\n---\n## Todo\n- [ ] [[Plan]]\n")
		writeFixture(t, notePath, "---\ntitle: Plan\nstatus: work\n---\n# Plan\n")
		request := CompleteRequest{
			NotePath: notePath, BoardPath: boardPath, Result: "Verified the change.",
			Now: time.Date(2026, 12, 21, 11, 0, 0, 0, time.UTC),
		}
		first, err := Complete(request)
		if err == nil {
			t.Fatal("expected missing Done to fail")
		}
		if !first.NoteRecorded || first.BoardMoved {
			t.Fatalf("first result = %+v", first)
		}
		noteAfterFailure := readFixture(t, notePath)

		// The user adds the unique column outside Crow, then retries.
		writeFixture(t, boardPath, "---\nkanban-plugin: board\n---\n## Todo\n- [ ] [[Plan]]\n## Done\n")
		request.Now = request.Now.Add(time.Hour)
		second, err := Complete(request)
		if err != nil {
			t.Fatal(err)
		}
		if !second.NoteRecorded || second.NoteChanged || !second.BoardMoved {
			t.Fatalf("retry result = %+v", second)
		}
		if got := readFixture(t, notePath); got != noteAfterFailure {
			t.Fatalf("retry duplicated note completion recording:\n%s", got)
		}
		board := markdown.ParseBoard(readFixture(t, boardPath))
		if len(board.Columns[0].Cards) != 0 || len(board.Columns[1].Cards) != 1 {
			t.Fatalf("retry board = %+v", board.Columns)
		}
	})
}

func TestCompleteRejectsDuplicateTaskLinksAndAmbiguousWikiResolution(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

	t.Run("duplicate linked tasks", func(t *testing.T) {
		dir := t.TempDir()
		boardPath := filepath.Join(dir, "Board.md")
		notePath := filepath.Join(dir, "Plan.md")
		original := "---\nkanban-plugin: board\n---\n## Todo\n- [ ] [[Plan]]\n## Done\n- [ ] [[Plan]]\n"
		writeFixture(t, boardPath, original)
		writeFixture(t, notePath, "---\ntitle: Plan\n---\n# Plan\n")
		result, err := Complete(CompleteRequest{NotePath: notePath, BoardPath: boardPath, Result: "Done.", Now: now})
		if err == nil || !strings.Contains(err.Error(), "more than one") {
			t.Fatalf("error = %v, want duplicate task link failure", err)
		}
		if !result.NoteRecorded || result.BoardMoved {
			t.Fatalf("result = %+v", result)
		}
		if got := readFixture(t, boardPath); got != original {
			t.Fatalf("ambiguous board was changed:\n%s", got)
		}
	})

	t.Run("ambiguous file name resolution", func(t *testing.T) {
		dir := t.TempDir()
		boardPath := filepath.Join(dir, "Board.md")
		notePath := filepath.Join(dir, "Plan.md")
		original := "---\nkanban-plugin: board\n---\n## Todo\n- [ ] [[Plan]]\n## Done\n"
		writeFixture(t, boardPath, original)
		writeFixture(t, notePath, "---\ntitle: Plan\n---\n# Plan\n")
		writeFixture(t, filepath.Join(dir, "nested", "Plan.md"), "# Other plan\n")
		result, err := Complete(CompleteRequest{NotePath: notePath, BoardPath: boardPath, Result: "Done.", Now: now})
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "ambiguous") {
			t.Fatalf("error = %v, want ambiguous wiki resolution", err)
		}
		if !result.NoteRecorded || result.BoardMoved {
			t.Fatalf("result = %+v", result)
		}
		if got := readFixture(t, boardPath); got != original {
			t.Fatalf("ambiguous board was changed:\n%s", got)
		}
	})
}

func TestCompleteFindsTaskByResolvedNoteLinkNotTitleOrStaleKey(t *testing.T) {
	dir := t.TempDir()
	boardPath := filepath.Join(dir, "Board.md")
	notePath := filepath.Join(dir, "nested", "Plan.md")
	original := strings.Join([]string{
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
	writeFixture(t, boardPath, original)
	originalNote := "---\ntitle: Plan\nagent_board: " + boardPath + "\nagent_card: board:" + boardPath + "#4\nagent_session: note:" + notePath + "\n---\n# Plan\n"
	writeFixture(t, notePath, originalNote)
	result, err := Complete(CompleteRequest{
		NotePath: notePath, BoardPath: boardPath, Result: "Moved the linked task.",
		Now: time.Date(2026, 12, 21, 13, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.BoardMoved || result.AlreadyDone {
		t.Fatalf("result = %+v", result)
	}
	updated := readFixture(t, boardPath)
	if !strings.Contains(updated, "## Todo\n- [ ] Plan\n") {
		t.Fatalf("title-matching unlinked task moved:\n%s", updated)
	}
	if !strings.Contains(updated, "## Done\n- [ ] Ship work [[nested/Plan|the plan]]\n- [ ] Earlier\n") {
		t.Fatalf("linked task was not resolved and moved:\n%s", updated)
	}
	updatedNote := readFixture(t, notePath)
	if got := scalarField(t, updatedNote, "agent_card"); got != "board:"+boardPath+"#4" {
		t.Fatalf("stale launch card key changed: %q", got)
	}
	if got := scalarField(t, updatedNote, "agent_session"); got != "note:"+notePath {
		t.Fatalf("stable session key changed: %q", got)
	}
}

func TestCompleteFailsClosedOnLockAndConcurrentEdits(t *testing.T) {
	now := time.Date(2026, 12, 21, 14, 0, 0, 0, time.UTC)

	t.Run("locked board records note and reports move failure", func(t *testing.T) {
		dir := t.TempDir()
		boardPath := filepath.Join(dir, "Board.md")
		notePath := filepath.Join(dir, "Plan.md")
		originalBoard := "---\nkanban-plugin: board\n---\n## Todo\n- [ ] [[Plan]]\n## Done\n"
		writeFixture(t, boardPath, originalBoard)
		writeFixture(t, notePath, "---\ntitle: Plan\nstatus: work\n---\n# Plan\n")
		result, err := Complete(CompleteRequest{
			NotePath: notePath, BoardPath: boardPath, Result: "Implemented.",
			GuardBoard: func(string) error { return errors.New("the board is locked by board owner") },
			Now:        now,
		})
		if err == nil || !strings.Contains(err.Error(), "completion is recorded") || !strings.Contains(err.Error(), "board task was not moved") || !strings.Contains(err.Error(), "board owner") {
			t.Fatalf("error = %v", err)
		}
		if !result.NoteRecorded || !result.NoteChanged || result.BoardMoved {
			t.Fatalf("result = %+v", result)
		}
		if got := readFixture(t, boardPath); got != originalBoard {
			t.Fatalf("locked board changed:\n%s", got)
		}
		if got := scalarField(t, readFixture(t, notePath), "agent_status"); got != string(StatusDone) {
			t.Fatalf("note completion was not recorded: %q", got)
		}
	})

	t.Run("locked note changes neither file", func(t *testing.T) {
		dir := t.TempDir()
		boardPath := filepath.Join(dir, "Board.md")
		notePath := filepath.Join(dir, "Plan.md")
		originalBoard := "---\nkanban-plugin: board\n---\n## Todo\n- [ ] [[Plan]]\n## Done\n"
		originalNote := "---\ntitle: Plan\nstatus: work\n---\n# Plan\n"
		writeFixture(t, boardPath, originalBoard)
		writeFixture(t, notePath, originalNote)
		result, err := Complete(CompleteRequest{
			NotePath: notePath, BoardPath: boardPath, Result: "Implemented.",
			GuardNote: func(string) error { return errors.New("the note is locked by note owner") },
			Now:       now,
		})
		if err == nil || !strings.Contains(err.Error(), "note owner") || !strings.Contains(err.Error(), "not recorded") {
			t.Fatalf("error = %v", err)
		}
		if result.NoteRecorded || result.BoardMoved {
			t.Fatalf("result = %+v", result)
		}
		if readFixture(t, notePath) != originalNote || readFixture(t, boardPath) != originalBoard {
			t.Fatal("locked note failure changed a file")
		}
	})

	t.Run("concurrent board edit preserves external edit and retry succeeds", func(t *testing.T) {
		dir := t.TempDir()
		boardPath := filepath.Join(dir, "Board.md")
		notePath := filepath.Join(dir, "Plan.md")
		originalBoard := "---\nkanban-plugin: board\n---\n## Todo\n- [ ] [[Plan]]\n## Done\n"
		writeFixture(t, boardPath, originalBoard)
		writeFixture(t, notePath, "---\ntitle: Plan\nstatus: work\n---\n# Plan\n")
		snapshot, err := safeio.Read(boardPath)
		if err != nil {
			t.Fatal(err)
		}
		external := "---\nkanban-plugin: board\nexternal: kept\n---\n## Todo\n- [ ] [[Plan]]\n## Done\n"
		boardGuards := 0
		result, err := Complete(CompleteRequest{
			NotePath: notePath, BoardPath: boardPath, Result: "Implemented.",
			GuardBoard: func(path string) error {
				boardGuards++
				if boardGuards == 2 {
					_, saveErr := safeio.Save(path, external, snapshot.Revision)
					return saveErr
				}
				return nil
			},
			Now: now,
		})
		if !errors.Is(err, safeio.ErrChanged) {
			t.Fatalf("error = %v, want revision conflict", err)
		}
		if !result.NoteRecorded || !result.NoteChanged || result.BoardMoved {
			t.Fatalf("result = %+v", result)
		}
		if got := readFixture(t, boardPath); got != external {
			t.Fatalf("external board edit was overwritten:\n%s", got)
		}
		if got := scalarField(t, readFixture(t, notePath), "agent_status"); got != string(StatusDone) {
			t.Fatalf("note completion was not recorded: %q", got)
		}

		retry, err := Complete(CompleteRequest{
			NotePath: notePath, BoardPath: boardPath, Result: "Implemented.", Now: now.Add(time.Minute),
		})
		if err != nil {
			t.Fatal(err)
		}
		if !retry.NoteRecorded || retry.NoteChanged || !retry.BoardMoved {
			t.Fatalf("retry result = %+v", retry)
		}
		updated := readFixture(t, boardPath)
		if !strings.Contains(updated, "external: kept\n") || !strings.Contains(updated, "## Done\n- [ ] [[Plan]]\n") {
			t.Fatalf("retry did not retain the external edit and move the card:\n%s", updated)
		}
		if strings.Count(updated, "[[Plan]]") != 1 {
			t.Fatalf("retry duplicated the task:\n%s", updated)
		}
	})

	t.Run("concurrent note edit changes neither file", func(t *testing.T) {
		dir := t.TempDir()
		boardPath := filepath.Join(dir, "Board.md")
		notePath := filepath.Join(dir, "Plan.md")
		originalBoard := "---\nkanban-plugin: board\n---\n## Todo\n- [ ] [[Plan]]\n## Done\n"
		originalNote := "---\ntitle: Plan\nstatus: work\n---\n# Plan\n"
		writeFixture(t, boardPath, originalBoard)
		writeFixture(t, notePath, originalNote)
		snapshot, err := safeio.Read(notePath)
		if err != nil {
			t.Fatal(err)
		}
		external := "---\ntitle: Plan\nstatus: work\nexternal: kept\n---\n# External\n"
		noteGuards := 0
		result, err := Complete(CompleteRequest{
			NotePath: notePath, BoardPath: boardPath, Result: "Implemented.",
			GuardNote: func(path string) error {
				noteGuards++
				if noteGuards == 2 {
					_, saveErr := safeio.Save(path, external, snapshot.Revision)
					return saveErr
				}
				return nil
			},
			Now: now,
		})
		if !errors.Is(err, safeio.ErrChanged) {
			t.Fatalf("error = %v, want revision conflict", err)
		}
		if result.NoteRecorded || result.BoardMoved {
			t.Fatalf("result = %+v", result)
		}
		if readFixture(t, notePath) != external || readFixture(t, boardPath) != originalBoard {
			t.Fatal("concurrent note edit was not preserved or board was touched")
		}
	})
}

func TestCompleteRejectsMalformedNoteAndUnsafeTargets(t *testing.T) {
	dir := t.TempDir()
	boardPath := filepath.Join(dir, "Board.md")
	notePath := filepath.Join(dir, "Plan.md")
	boardText := "---\nkanban-plugin: board\n---\n## Todo\n- [ ] [[Plan]]\n## Done\n"
	writeFixture(t, boardPath, boardText)
	writeFixture(t, notePath, "---\ntitle: [unclosed\n---\n# Plan\n")
	now := time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC)

	result, err := Complete(CompleteRequest{NotePath: notePath, BoardPath: boardPath, Result: "Implemented.", Now: now})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "front matter") {
		t.Fatalf("malformed note error = %v", err)
	}
	if result.NoteRecorded || result.BoardMoved {
		t.Fatalf("malformed note result = %+v", result)
	}
	if got := readFixture(t, notePath); got != "---\ntitle: [unclosed\n---\n# Plan\n" {
		t.Fatalf("malformed note changed: %q", got)
	}
	if got := readFixture(t, boardPath); got != boardText {
		t.Fatalf("board changed after malformed note: %q", got)
	}

	for _, request := range []CompleteRequest{
		{BoardPath: boardPath, Result: "Implemented."},
		{NotePath: notePath, Result: "Implemented."},
		{NotePath: notePath, BoardPath: boardPath},
		{NotePath: notePath, BoardPath: notePath, Result: "Implemented."},
	} {
		beforeNote := readFixture(t, notePath)
		beforeBoard := readFixture(t, boardPath)
		if _, err := Complete(request); err == nil {
			t.Fatalf("unsafe request %+v succeeded", request)
		}
		if readFixture(t, notePath) != beforeNote || readFixture(t, boardPath) != beforeBoard {
			t.Fatalf("unsafe request %+v changed a file", request)
		}
	}
}

func TestCompletePreservesSymlinksAndWritesResolvedTargets(t *testing.T) {
	now := time.Date(2026, 12, 21, 15, 30, 0, 0, time.UTC)

	t.Run("symlinked note", func(t *testing.T) {
		dir := t.TempDir()
		boardPath := filepath.Join(dir, "Board.md")
		targetPath := filepath.Join(dir, "Plan.md")
		aliasPath := filepath.Join(dir, "Alias.md")
		writeFixture(t, boardPath, "---\nkanban-plugin: board\n---\n## Todo\n- [ ] [[Plan]]\n## Done\n")
		writeFixture(t, targetPath, "---\ntitle: Plan\nstatus: work\n---\n# Plan\n")
		if err := os.Symlink(targetPath, aliasPath); err != nil {
			t.Fatal(err)
		}
		result, err := Complete(CompleteRequest{
			NotePath: aliasPath, BoardPath: boardPath, Result: "Implemented through a symlink.", Now: now,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !result.NoteRecorded || !result.NoteChanged || !result.BoardMoved {
			t.Fatalf("result = %+v", result)
		}
		info, err := os.Lstat(aliasPath)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode()&os.ModeSymlink == 0 {
			t.Fatal("the note symlink was replaced by a regular file")
		}
		if got := scalarField(t, readFixture(t, targetPath), "agent_status"); got != string(StatusDone) {
			t.Fatalf("target note agent_status = %q, want done", got)
		}
		if got := readFixture(t, boardPath); !strings.Contains(got, "## Todo\n## Done\n- [ ] [[Plan]]\n") {
			t.Fatalf("board task was not moved:\n%s", got)
		}
	})

	t.Run("symlinked board", func(t *testing.T) {
		dir := t.TempDir()
		realBoard := filepath.Join(dir, "RealBoard.md")
		aliasBoard := filepath.Join(dir, "Board.md")
		notePath := filepath.Join(dir, "Plan.md")
		writeFixture(t, realBoard, "---\nkanban-plugin: board\n---\n## Todo\n- [ ] [[Plan]]\n## Done\n")
		writeFixture(t, notePath, "---\ntitle: Plan\nstatus: work\n---\n# Plan\n")
		if err := os.Symlink(realBoard, aliasBoard); err != nil {
			t.Fatal(err)
		}
		result, err := Complete(CompleteRequest{
			NotePath: notePath, BoardPath: aliasBoard, Result: "Implemented with a board symlink.", Now: now,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !result.BoardMoved {
			t.Fatalf("result = %+v", result)
		}
		info, err := os.Lstat(aliasBoard)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode()&os.ModeSymlink == 0 {
			t.Fatal("the board symlink was replaced by a regular file")
		}
		if got := readFixture(t, realBoard); !strings.Contains(got, "## Todo\n## Done\n- [ ] [[Plan]]\n") {
			t.Fatalf("symlink target board was not moved:\n%s", got)
		}
	})
}

func TestCompleteGuardsCanonicalNotePathThroughSymlinkedParent(t *testing.T) {
	dir := t.TempDir()
	realDir := filepath.Join(dir, "real")
	if err := os.MkdirAll(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	aliasDir := filepath.Join(dir, "alias")
	if err := os.Symlink(realDir, aliasDir); err != nil {
		t.Fatal(err)
	}
	boardPath := filepath.Join(realDir, "Board.md")
	notePath := filepath.Join(realDir, "Plan.md")
	writeFixture(t, boardPath, "---\nkanban-plugin: board\n---\n## Todo\n- [ ] [[Plan]]\n## Done\n")
	writeFixture(t, notePath, "---\ntitle: Plan\nstatus: work\n---\n# Plan\n")
	wantGuardPath := resolvedPath(notePath)
	var noted []string
	result, err := Complete(CompleteRequest{
		NotePath: filepath.Join(aliasDir, "Plan.md"), BoardPath: boardPath,
		Result: "Implemented through a symlinked parent.", Now: time.Date(2026, 12, 21, 15, 45, 0, 0, time.UTC),
		GuardNote: func(path string) error { noted = append(noted, path); return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.NoteChanged || !result.BoardMoved || len(noted) != 2 {
		t.Fatalf("result = %+v, note guard paths = %v", result, noted)
	}
	for _, path := range noted {
		if path != wantGuardPath {
			t.Fatalf("note guard received %q, want canonical %q", path, wantGuardPath)
		}
	}
	if got := scalarField(t, readFixture(t, notePath), "agent_status"); got != string(StatusDone) {
		t.Fatalf("agent_status = %q", got)
	}
}

func TestCompleteRejectsExternalNoteClaimingVaultLink(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	if err := os.MkdirAll(filepath.Join(vault, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	boardPath := filepath.Join(vault, "Board.md")
	externalPath := filepath.Join(dir, "other", "Plan.md")
	boardText := "---\nkanban-plugin: board\n---\n## Todo\n- [ ] [[Plan]]\n## Done\n"
	externalText := "---\ntitle: Plan\nstatus: work\n---\n# Unrelated external note\n"
	writeFixture(t, boardPath, boardText)
	writeFixture(t, externalPath, externalText)

	result, err := Complete(CompleteRequest{
		NotePath: externalPath, BoardPath: boardPath, Result: "Should not complete.", Now: time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC),
	})
	if err == nil {
		t.Fatal("an external note claimed a dangling vault wiki link")
	}
	if result.NoteRecorded || result.NoteChanged || result.BoardMoved {
		t.Fatalf("result = %+v", result)
	}
	if got := readFixture(t, boardPath); got != boardText {
		t.Fatalf("unrelated vault card moved:\n%s", got)
	}
	if got := readFixture(t, externalPath); got != externalText {
		t.Fatalf("external note changed:\n%s", got)
	}
}

func TestCompleteIgnoresCodeEscapedAndCommentWikiLinks(t *testing.T) {
	now := time.Date(2026, 12, 21, 16, 15, 0, 0, time.UTC)
	noiseCards := []struct {
		name string
		card string
	}{
		{name: "inline code", card: "- [ ] Document `[[Plan]]` syntax"},
		{name: "escaped link", card: "- [ ] \\[[Plan]]"},
		{name: "html comment", card: "- [ ] <!-- [[Plan]] -->"},
		{name: "obsidian comment", card: "- [ ] %% [[Plan]] %%"},
	}
	for _, noise := range noiseCards {
		t.Run("only "+noise.name, func(t *testing.T) {
			dir := t.TempDir()
			boardPath := filepath.Join(dir, "Board.md")
			notePath := filepath.Join(dir, "Plan.md")
			boardText := "---\nkanban-plugin: board\n---\n## Todo\n" + noise.card + "\n## Done\n"
			noteText := "---\ntitle: Plan\nstatus: work\n---\n# Plan\n"
			writeFixture(t, boardPath, boardText)
			writeFixture(t, notePath, noteText)
			result, err := Complete(CompleteRequest{
				NotePath: notePath, BoardPath: boardPath, Result: "Should not complete.", Now: now,
			})
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), "no board task links") {
				t.Fatalf("error = %v, want no linked task", err)
			}
			if result.NoteRecorded || result.NoteChanged || result.BoardMoved {
				t.Fatalf("result = %+v", result)
			}
			if got := readFixture(t, boardPath); got != boardText {
				t.Fatalf("non-link card moved:\n%s", got)
			}
			if got := readFixture(t, notePath); got != noteText {
				t.Fatalf("unlinked note changed:\n%s", got)
			}
		})
	}

	for _, noise := range noiseCards {
		t.Run("real plus "+noise.name, func(t *testing.T) {
			dir := t.TempDir()
			boardPath := filepath.Join(dir, "Board.md")
			notePath := filepath.Join(dir, "Plan.md")
			writeFixture(t, boardPath, "---\nkanban-plugin: board\n---\n## Todo\n"+noise.card+"\n- [ ] [[Plan]]\n## Done\n")
			writeFixture(t, notePath, "---\ntitle: Plan\nstatus: work\n---\n# Plan\n")
			result, err := Complete(CompleteRequest{
				NotePath: notePath, BoardPath: boardPath, Result: "Completed the real link.", Now: now,
			})
			if err != nil {
				t.Fatal(err)
			}
			if !result.BoardMoved {
				t.Fatalf("result = %+v", result)
			}
			updated := readFixture(t, boardPath)
			want := "## Todo\n" + noise.card + "\n## Done\n- [ ] [[Plan]]\n"
			if !strings.Contains(updated, want) {
				t.Fatalf("expected only the real linked task to move, got:\n%s", updated)
			}
		})
	}
}

func TestCompleteResolvesNoteNamesContainingDots(t *testing.T) {
	now := time.Date(2026, 12, 21, 16, 30, 0, 0, time.UTC)

	t.Run("card created with dotted title", func(t *testing.T) {
		dir := t.TempDir()
		boardPath := filepath.Join(dir, "Board.md")
		writeFixture(t, boardPath, "---\nkanban-plugin: board\n---\n## Todo\n- [ ] Existing\n## Done\n")
		board := markdown.ParseBoard(readFixture(t, boardPath))
		created, err := Create(CreateRequest{
			BoardPath: boardPath, Title: "Plan v1.2", ColumnID: board.Columns[0].ID, Now: now,
		})
		if err != nil {
			t.Fatal(err)
		}
		result, err := Complete(CompleteRequest{
			NotePath: created.NotePath, BoardPath: boardPath, Result: "Completed dotted card.", Now: now.Add(time.Minute),
		})
		if err != nil {
			t.Fatal(err)
		}
		if !result.NoteRecorded || !result.NoteChanged || !result.BoardMoved {
			t.Fatalf("result = %+v", result)
		}
		if got := scalarField(t, readFixture(t, created.NotePath), "agent_status"); got != string(StatusDone) {
			t.Fatalf("agent_status = %q", got)
		}
		updated := readFixture(t, boardPath)
		if !strings.Contains(updated, "## Todo\n- [ ] Existing\n## Done\n- [ ] [[Plan v1.2]]\n") {
			t.Fatalf("dotted card was not moved to Done:\n%s", updated)
		}
	})

	t.Run("prefilled dotted note", func(t *testing.T) {
		dir := t.TempDir()
		boardPath := filepath.Join(dir, "Board.md")
		notePath := filepath.Join(dir, "Plan v1.2.md")
		writeFixture(t, boardPath, "---\nkanban-plugin: board\n---\n## Todo\n- [ ] [[Plan v1.2]]\n## Done\n")
		writeFixture(t, notePath, "---\ntitle: Plan v1.2\nstatus: work\n---\n# Plan v1.2\n")
		result, err := Complete(CompleteRequest{
			NotePath: notePath, BoardPath: boardPath, Result: "Completed dotted fixture.", Now: now,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !result.NoteChanged || !result.BoardMoved {
			t.Fatalf("result = %+v", result)
		}
		if got := readFixture(t, boardPath); !strings.Contains(got, "## Todo\n## Done\n- [ ] [[Plan v1.2]]\n") {
			t.Fatalf("dotted task was not moved:\n%s", got)
		}
	})
}

func TestCompleteRetryWithoutOptionalEvidencePreservesRecordedFields(t *testing.T) {
	dir := t.TempDir()
	boardPath := filepath.Join(dir, "Board.md")
	notePath := filepath.Join(dir, "Plan.md")
	writeFixture(t, boardPath, "---\nkanban-plugin: board\n---\n## Done\n- [ ] [[Plan]]\n")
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
	writeFixture(t, notePath, noteText)
	result, err := Complete(CompleteRequest{
		NotePath: notePath, BoardPath: boardPath, Result: "Implemented the change.",
		Now: time.Date(2026, 12, 21, 17, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.NoteRecorded || result.NoteChanged || result.BoardMoved || !result.AlreadyDone {
		t.Fatalf("result = %+v", result)
	}
	if got := readFixture(t, notePath); got != noteText {
		t.Fatalf("retry with omitted optional flags erased recorded evidence:\n%s", got)
	}
}

func TestCompleteDoesNotWriteUnlinkedNote(t *testing.T) {
	dir := t.TempDir()
	boardPath := filepath.Join(dir, "Board.md")
	notePath := filepath.Join(dir, "Unrelated.md")
	boardText := "---\nkanban-plugin: board\n---\n## Todo\n- [ ] [[Plan]]\n## Done\n"
	noteText := "---\ntitle: Unrelated\nstatus: work\n---\n# Unrelated\n\nOrdinary body.\n"
	writeFixture(t, boardPath, boardText)
	writeFixture(t, notePath, noteText)

	result, err := Complete(CompleteRequest{
		NotePath: notePath, BoardPath: boardPath, Result: "Should not be recorded.",
		Now: time.Date(2026, 12, 21, 17, 15, 0, 0, time.UTC),
	})
	if err == nil {
		t.Fatal("completion wrote metadata to a note with no linked board task")
	}
	if result.NoteRecorded || result.NoteChanged || result.BoardMoved {
		t.Fatalf("result = %+v", result)
	}
	if got := readFixture(t, notePath); got != noteText {
		t.Fatalf("unlinked note changed:\n%s", got)
	}
	if got := readFixture(t, boardPath); got != boardText {
		t.Fatalf("board changed:\n%s", got)
	}
}

func TestSetStatusDoneDoesNotMoveBoardTask(t *testing.T) {
	dir := t.TempDir()
	boardPath := filepath.Join(dir, "Board.md")
	notePath := filepath.Join(dir, "Plan.md")
	boardText := "---\nkanban-plugin: board\n---\n## Todo\n- [ ] [[Plan]]\n## Done\n"
	writeFixture(t, boardPath, boardText)
	writeFixture(t, notePath, "---\ntitle: Plan\nstatus: work\nagent_status: working\nagent_board: "+boardPath+"\nagent_card: board:"+boardPath+"#4\n---\n# Plan\n")
	result, err := SetStatus(StatusRequest{
		NotePath: notePath, Status: StatusDone, Detail: "Implementation done.",
		Now: time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Changed {
		t.Fatal("status did not change")
	}
	if got := readFixture(t, boardPath); got != boardText {
		t.Fatalf("agent_status done moved the board task:\n%s", got)
	}
	if got := scalarField(t, readFixture(t, notePath), "agent_status"); got != string(StatusDone) {
		t.Fatalf("agent_status = %q", got)
	}
	if got := scalarField(t, readFixture(t, notePath), "agent_result"); got != "" {
		t.Fatalf("status wrote an explicit completion result: %q", got)
	}
}
