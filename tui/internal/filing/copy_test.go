package filing

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crow/tui/internal/capture"
	"crow/tui/internal/linkage"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
	"crow/tui/internal/workspace"
)

func TestCopyToBoardKeepsCaptureActivePreservesRepresentationAndDispatchesCopy(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	boardPath := filepath.Join(dir, "Board.md")
	original := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Existing\n## Done\n\n%% kanban:settings\n```\n{}\n```\n%%\n"
	if err := os.WriteFile(boardPath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	attachment := filepath.Join(dir, "capture.png")
	if err := os.WriteFile(attachment, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	request := capture.Request{Title: "Reading", Origin: "Alfred", Body: "Selected body", SourceURL: "https://example.test/a"}
	item := ws.CommitCapture(request, "Reading", "", nil, []capture.Attachment{{ID: "a", Name: "capture.png", Path: attachment, ByteCount: 3, IsImage: true}}, time.Unix(1, 0))
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	var committed []Committed
	result, err := CopyToBoardAtRevisionWithHook(ws, workspacePath, item.ID, boardPath, 1, "", time.Unix(2, 0), mustRevision(t, boardPath), func(value Committed) error {
		committed = append(committed, value)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Copied || result.AlreadyCopied || result.Recovered {
		t.Fatalf("result flags = %+v", result)
	}
	board := read(t, boardPath)
	if !strings.Contains(board, "## Done\n- [ ] Reading\n  Selected body\n  [example.test](https://example.test/a)\n  ![capture.png](<file://"+attachment+">)\n  Origin: Alfred\n") {
		t.Fatalf("copy did not preserve capture representation at top of Done:\n%s", board)
	}
	if !strings.Contains(board, "- [ ] Existing") || !strings.Contains(board, "%% kanban:settings") {
		t.Fatal("copy changed unrelated board content")
	}
	if len(ws.ActiveInbox()) != 1 || len(ws.FiledInbox()) != 0 {
		t.Fatalf("copy changed Inbox active/filed state: active=%#v filed=%#v", ws.ActiveInbox(), ws.FiledInbox())
	}
	copied, ok := ws.InboxItem(item.ID)
	if !ok {
		t.Fatal("copy source item disappeared")
	}
	if copied.IsFiled() || copied.DestinationLabel != "" || copied.DestinationPath != "" || copied.NotePath != "" {
		t.Fatalf("copy wrote filing metadata on the Inbox item: %#v", copied)
	}
	if len(copied.Copies) != 1 || copied.Copies[0].ColumnTitle != "Done" || copied.Copies[0].ColumnOccurrence != 1 {
		t.Fatalf("copy record = %#v", copied.Copies)
	}
	if len(committed) != 1 || committed[0].Kind != "copy" || committed[0].Result.ColumnTitle != "Done" {
		t.Fatalf("committed hooks = %#v", committed)
	}
	if committed[0].EventRevision() == item.ID || committed[0].EventRevision() == "" {
		t.Fatalf("copy event revision = %q, want a destination/transfer-specific revision", committed[0].EventRevision())
	}
	reloaded, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	reopened, _ := reloaded.InboxItem(item.ID)
	if len(reopened.Copies) != 1 || reopened.IsFiled() {
		t.Fatalf("reloaded copy record = %#v", reopened)
	}
}

func TestRepeatCopyToSameDestinationIsSafeAcrossRelaunchAndDifferentDestinationStillCopies(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	boardPath := filepath.Join(dir, "Board.md")
	original := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Existing\n## Done\n"
	if err := os.WriteFile(boardPath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	item := ws.CommitCapture(capture.Request{Title: "Reading", Body: "Selected"}, "Reading", "", nil, nil, time.Unix(1, 0))
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	reviewed := mustRevision(t, boardPath)
	if _, err := CopyToBoardAtRevision(ws, workspacePath, item.ID, boardPath, 1, "", time.Unix(2, 0), reviewed); err != nil {
		t.Fatal(err)
	}
	afterFirst := read(t, boardPath)
	// Repeating the confirmation with the original reviewed revision still
	// recognizes the durable copy record and writes nothing.
	hookCalls := 0
	repeat, err := CopyToBoardAtRevisionWithHook(ws, workspacePath, item.ID, boardPath, 1, "", time.Unix(3, 0), reviewed, func(Committed) error {
		hookCalls++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !repeat.AlreadyCopied || hookCalls != 0 {
		t.Fatalf("repeat = %+v hookCalls=%d, want AlreadyCopied with no hook", repeat, hookCalls)
	}
	if got := read(t, boardPath); got != afterFirst || strings.Count(got, "Reading") != 1 {
		t.Fatalf("repeat copy duplicated or rewrote the board:\n%s", got)
	}
	// A fresh process recognizes the same destination identity too.
	reloaded, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	again, err := CopyToBoardAtRevisionWithHook(reloaded, workspacePath, item.ID, boardPath, 1, "", time.Unix(4, 0), mustRevision(t, boardPath), func(Committed) error {
		hookCalls++
		return nil
	})
	if err != nil || !again.AlreadyCopied || hookCalls != 0 {
		t.Fatalf("relaunched repeat = %+v err=%v hookCalls=%d", again, err, hookCalls)
	}
	// A different column stays available.
	result, err := CopyToBoardAtRevision(reloaded, workspacePath, item.ID, boardPath, 0, "", time.Unix(5, 0), mustRevision(t, boardPath))
	if err != nil {
		t.Fatal(err)
	}
	if result.AlreadyCopied || result.ColumnTitle != "To do" {
		t.Fatalf("different column result = %+v", result)
	}
	board := read(t, boardPath)
	if !strings.Contains(board, "## To do\n- [ ] Reading\n  Selected\n- [ ] Existing") || !strings.Contains(board, "## Done\n- [ ] Reading") {
		t.Fatalf("different column copy board = %q", board)
	}
	active, _ := reloaded.InboxItem(item.ID)
	if len(active.Copies) != 2 {
		t.Fatalf("copies = %#v, want two destinations", active.Copies)
	}
}

func TestMoveToBoardRecordsFiledHistoryAndDoesNotDuplicateOnRetry(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	boardPath := filepath.Join(dir, "Board.md")
	original := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Existing\n## Done\n"
	if err := os.WriteFile(boardPath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	item := ws.CommitCapture(capture.Request{Title: "Reading", Body: "Selected"}, "Reading", "", nil, nil, time.Unix(1, 0))
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	var committed []Committed
	result, err := ToBoardAtRevisionWithHook(ws, workspacePath, item.ID, boardPath, 1, "", time.Unix(2, 0), mustRevision(t, boardPath), func(value Committed) error {
		committed = append(committed, value)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Workflow != "" || result.ColumnTitle != "Done" || len(committed) != 1 || committed[0].Kind != "board" {
		t.Fatalf("move result = %+v committed=%#v", result, committed)
	}
	if len(ws.ActiveInbox()) != 0 || len(ws.FiledInbox()) != 1 {
		t.Fatalf("move Inbox state: active=%#v filed=%#v", ws.ActiveInbox(), ws.FiledInbox())
	}
	filed := ws.FiledInbox()[0]
	if !filed.DestinationIsBoard || filed.DestinationPath != boardPath || filed.DestinationLabel != "Board · Done" {
		t.Fatalf("filed history = %#v", filed)
	}
	if _, err := ToBoardAtRevisionWithHook(ws, workspacePath, item.ID, boardPath, 1, "", time.Unix(3, 0), mustRevision(t, boardPath), func(Committed) error {
		t.Fatal("hook ran for an already-filed retry")
		return nil
	}); err == nil {
		t.Fatal("a retry after a completed move succeeded again")
	}
	if got := read(t, boardPath); strings.Count(got, "Reading") != 1 {
		t.Fatalf("move retry duplicated the task:\n%s", got)
	}
}

func TestInterruptedCopyAndMoveRecoverWithoutDuplicateWrites(t *testing.T) {
	for _, kind := range []string{"copy", "move"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			workspacePath := filepath.Join(dir, "workspace.json")
			boardPath := filepath.Join(dir, "Board.md")
			original := "---\nkanban-plugin: board\n---\n## To do\n## Done\n- [ ] Existing\n"
			if err := os.WriteFile(boardPath, []byte(original), 0o600); err != nil {
				t.Fatal(err)
			}
			snapshot, err := safeio.Read(boardPath)
			if err != nil {
				t.Fatal(err)
			}
			task := "Reading\nSelected"
			updated, err := markdown.InsertTask(snapshot.Text, 3, task)
			if err != nil {
				t.Fatal(err)
			}
			planned := sha256.Sum256([]byte(updated))
			ws := workspace.New()
			item := ws.CommitCapture(capture.Request{Title: "Reading", Body: "Selected"}, "Reading", "", nil, nil, time.Unix(1, 0))
			ws.InboxItems[0].PendingTransfer = &capture.PendingTransfer{
				ID:               "pending-" + kind,
				Kind:             kind,
				BoardPath:        boardPath,
				ColumnTitle:      "Done",
				ColumnOccurrence: 1,
				ColumnID:         3,
				ReviewedRevision: snapshot.Revision.String(),
				PlannedRevision:  safeio.Revision(planned).String(),
				TaskText:         task,
				CreatedAt:        linkage.Time{Time: time.Unix(2, 0)},
			}
			if err := ws.Save(workspacePath); err != nil {
				t.Fatal(err)
			}
			// The board write happened, then the process stopped before the
			// Inbox completion write.
			if err := os.WriteFile(boardPath, []byte(updated), 0o600); err != nil {
				t.Fatal(err)
			}
			hookCalls := 0
			hook := func(value Committed) error {
				hookCalls++
				if kind == "copy" && value.Kind != "copy" {
					t.Errorf("recovered copy hook kind = %q", value.Kind)
				}
				if kind == "move" && value.Kind != "board" {
					t.Errorf("recovered move hook kind = %q", value.Kind)
				}
				return nil
			}
			if kind == "copy" {
				result, err := CopyToBoardAtRevisionWithHook(ws, workspacePath, item.ID, boardPath, 1, "", time.Unix(3, 0), mustRevision(t, boardPath), hook)
				if err != nil {
					t.Fatal(err)
				}
				if !result.Recovered || hookCalls != 1 {
					t.Fatalf("recovered copy result = %+v hookCalls=%d", result, hookCalls)
				}
				reloaded, err := workspace.Load(workspacePath)
				if err != nil {
					t.Fatal(err)
				}
				loaded, _ := reloaded.InboxItem(item.ID)
				if loaded.IsFiled() || loaded.PendingTransfer != nil || len(loaded.Copies) != 1 {
					t.Fatalf("recovered copy item = %#v", loaded)
				}
			} else {
				result, err := ToBoardAtRevisionWithHook(ws, workspacePath, item.ID, boardPath, 1, "", time.Unix(3, 0), mustRevision(t, boardPath), hook)
				if err != nil {
					t.Fatal(err)
				}
				if !result.Recovered || hookCalls != 1 {
					t.Fatalf("recovered move result = %+v hookCalls=%d", result, hookCalls)
				}
				reloaded, err := workspace.Load(workspacePath)
				if err != nil {
					t.Fatal(err)
				}
				if len(reloaded.ActiveInbox()) != 0 || len(reloaded.FiledInbox()) != 1 {
					t.Fatalf("recovered move Inbox state = active:%#v filed:%#v", reloaded.ActiveInbox(), reloaded.FiledInbox())
				}
				if loaded := reloaded.FiledInbox()[0]; loaded.PendingTransfer != nil {
					t.Fatalf("recovered move kept pending transfer: %#v", loaded)
				}
			}
			if got := read(t, boardPath); strings.Count(got, "Reading") != 1 {
				t.Fatalf("recovered %s duplicated the board task:\n%s", kind, got)
			}
		})
	}
}

func TestUncommittedPendingTransferIsClearedAndRetriedOnce(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	boardPath := filepath.Join(dir, "Board.md")
	original := "---\nkanban-plugin: board\n---\n## To do\n"
	if err := os.WriteFile(boardPath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot, _ := safeio.Read(boardPath)
	ws := workspace.New()
	item := ws.CommitCapture(capture.Request{Title: "Reading"}, "Reading", "", nil, nil, time.Unix(1, 0))
	ws.InboxItems[0].PendingTransfer = &capture.PendingTransfer{
		ID:               "pending-copy",
		Kind:             "copy",
		BoardPath:        boardPath,
		ColumnTitle:      "To do",
		ColumnOccurrence: 1,
		ColumnID:         2,
		ReviewedRevision: snapshot.Revision.String(),
		PlannedRevision:  strings.Repeat("0", 64),
		TaskText:         "Reading",
		CreatedAt:        linkage.Time{Time: time.Unix(2, 0)},
	}
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	result, err := CopyToBoardAtRevision(ws, workspacePath, item.ID, boardPath, 0, "", time.Unix(3, 0), snapshot.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if result.AlreadyCopied || result.Recovered || !result.Copied {
		t.Fatalf("result = %+v", result)
	}
	board := read(t, boardPath)
	if strings.Count(board, "Reading") != 1 || !strings.Contains(board, "## To do\n- [ ] Reading\n") {
		t.Fatalf("retry board = %q", board)
	}
	loaded, _ := ws.InboxItem(item.ID)
	if loaded.PendingTransfer != nil || len(loaded.Copies) != 1 {
		t.Fatalf("retried item = %#v", loaded)
	}
}

func TestCopyToBoardWithExistingNoteKeepsNoteBytesAndUsesNoteLink(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	boardPath := filepath.Join(dir, "Board.md")
	if err := os.WriteFile(boardPath, []byte("---\nkanban-plugin: board\n---\n## To do\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(dir, "reading.md")
	noteText := "# Reading\n\nUser edits stay untouched.\n"
	if err := os.WriteFile(notePath, []byte(noteText), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	item := ws.CommitCapture(capture.Request{Title: "Reading", Body: "Selected"}, "Reading", notePath, nil, nil, time.Unix(1, 0))
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	if _, err := CopyToBoardAtRevision(ws, workspacePath, item.ID, boardPath, 0, "", time.Unix(2, 0), mustRevision(t, boardPath)); err != nil {
		t.Fatal(err)
	}
	if got := read(t, boardPath); !strings.Contains(got, "## To do\n- [ ] [[reading]]\n") {
		t.Fatalf("copy board = %q, want existing note link at top", got)
	}
	if got := read(t, notePath); got != noteText {
		t.Fatalf("copy changed existing note bytes: %q", got)
	}
}

func TestInterruptedMoveDoesNotClaimAnUnrelatedMatchingTask(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	boardPath := filepath.Join(dir, "Board.md")
	before := "---\nkanban-plugin: board\n---\n## Done\n"
	planned := before + "- [ ] Reading\n"
	actual := before + "- [ ] Reading\n  Independently added.\n"
	if err := os.WriteFile(boardPath, []byte(actual), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	item := ws.CommitCapture(capture.Request{Title: "Reading"}, "Reading", "", nil, nil, time.Unix(1, 0))
	ws.SetInboxPendingTransfer(item.ID, &capture.PendingTransfer{
		ID: "interrupted", Kind: "move", BoardPath: boardPath, ColumnTitle: "Done", ColumnOccurrence: 1, ColumnID: 3,
		ReviewedRevision: safeio.Revision(sha256.Sum256([]byte(before))).String(),
		PlannedRevision:  safeio.Revision(sha256.Sum256([]byte(planned))).String(),
		TaskText:         "Reading",
	})
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	_, err := CopyToBoard(ws, workspacePath, item.ID, boardPath, 0, "", time.Unix(2, 0))
	current, _ := ws.InboxItem(item.ID)
	if err == nil || current.IsFiled() || current.PendingTransfer == nil {
		t.Fatalf("ambiguous destination was treated as committed: err=%v filed=%v pending=%v", err, current.IsFiled(), current.PendingTransfer != nil)
	}
}
