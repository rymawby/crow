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

func mustSnapshot(t *testing.T, path string) safeio.Snapshot {
	t.Helper()
	snapshot, err := safeio.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func TestMoveBoardCardToAnotherBoardPreservesExactBlockAndUnrelatedBytes(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	sourcePath := filepath.Join(dir, "Source.md")
	destinationPath := filepath.Join(dir, "Destination.md")
	linkedPath := filepath.Join(dir, "Linked.md")
	source := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Keep\n- [x] Move me [[Linked]]\n  detail line\n\t- [ ] nested\n- [ ] Same\n- [ ] Same\n## Later\n- [ ] Tail\n\n%% kanban:settings\n```\n{}\n```\n%%\n"
	destination := "---\r\nkanban-plugin: board\r\n---\r\n## Queue\r\n- [ ] Existing\r\n## Queue\r\n"
	linked := "# Linked\n\nNever rewrite this note.\n"
	for path, text := range map[string]string{sourcePath: source, destinationPath: destination, linkedPath: linked} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ws := workspace.New()
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	sourceSnapshot := mustSnapshot(t, sourcePath)
	destinationSnapshot := mustSnapshot(t, destinationPath)
	block, err := markdown.TaskMarkdown(sourceSnapshot.Text, 5)
	if err != nil {
		t.Fatal(err)
	}
	var phases []string
	result, err := MoveBoardCard(ws, workspacePath, BoardMoveRequest{
		SourcePath: sourcePath, SourceRevision: sourceSnapshot.Revision, SourceItemID: 5,
		DestinationPath: destinationPath, DestinationRevision: destinationSnapshot.Revision, DestinationColumnIndex: 1,
		Now: time.Unix(10, 0),
	}, nil, BoardMoveHooks{
		Destination: func(got BoardMoveResult) error {
			phases = append(phases, "destination")
			if got.DestinationColumnTitle != "Queue" || got.DestinationColumnOccurrence != 2 {
				t.Errorf("destination hook result = %#v", got)
			}
			return nil
		},
		SourceRemoved: func(got BoardMoveResult) error {
			phases = append(phases, "source")
			if !got.SourceRemoved || !got.DestinationCommitted {
				t.Errorf("source hook result = %#v", got)
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.DestinationCommitted || !result.SourceRemoved || result.Recovered || result.Incomplete {
		t.Fatalf("result = %#v", result)
	}
	if strings.Join(phases, ",") != "destination,source" {
		t.Fatalf("hook phases = %v", phases)
	}
	sourceAfter := read(t, sourcePath)
	if strings.Contains(sourceAfter, "Move me") || strings.Contains(sourceAfter, "detail line") || strings.Contains(sourceAfter, "nested") {
		t.Fatalf("source block was not removed cleanly:\n%s", sourceAfter)
	}
	if strings.Count(sourceAfter, "- [ ] Same") != 2 || !strings.Contains(sourceAfter, "- [ ] Keep\n") ||
		!strings.Contains(sourceAfter, "## Later\n- [ ] Tail\n") || !strings.Contains(sourceAfter, "%% kanban:settings") {
		t.Fatalf("source unrelated content changed:\n%s", sourceAfter)
	}
	destinationAfter := read(t, destinationPath)
	if !strings.HasSuffix(destinationAfter, "## Queue\r\n"+block) || !strings.Contains(destinationAfter, "## Queue\r\n- [ ] Existing\r\n## Queue\r\n") {
		t.Fatalf("destination did not receive exact block at top of the second duplicate column:\n%s", destinationAfter)
	}
	if !strings.Contains(destinationAfter, "## Queue\r\n\r\n") && strings.Count(destinationAfter, "## Queue") != 2 {
		t.Fatalf("duplicate headings changed:\n%s", destinationAfter)
	}
	if read(t, linkedPath) != linked {
		t.Fatal("linked note bytes changed")
	}
	reloaded, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.PendingBoardTransfers) != 0 {
		t.Fatalf("completed transfer left journal records: %#v", reloaded.PendingBoardTransfers)
	}
}

func TestMoveBoardCardToInboxStoresStructuredSourceAndRoundTripsExactly(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	sourcePath := filepath.Join(dir, "Source.md")
	destinationPath := filepath.Join(dir, "Destination.md")
	block := "- [X] Task [[Linked]]\r\n  detail [[Linked]]\r\n\t- [ ] nested\r\n"
	source := "---\r\nkanban-plugin: board\r\n---\r\n## To do\r\n" + block + "- [ ] Other\r\n"
	destination := "---\nkanban-plugin: board\n---\n## Done\n- [ ] Existing\n"
	if err := os.WriteFile(sourcePath, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destinationPath, []byte(destination), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	sourceSnapshot := mustSnapshot(t, sourcePath)
	result, err := MoveBoardCard(ws, workspacePath, BoardMoveRequest{
		SourcePath: sourcePath, SourceRevision: sourceSnapshot.Revision, SourceItemID: 4,
		Now: time.Unix(10, 0),
	}, nil, BoardMoveHooks{})
	if err != nil {
		t.Fatal(err)
	}
	if result.InboxItem == nil || result.InboxItem.Title != "Task [[Linked]]" {
		t.Fatalf("inbox result = %#v", result.InboxItem)
	}
	if strings.Contains(result.InboxItem.Title, "[X]") || strings.Contains(result.InboxItem.Body, "[X] Task") {
		t.Fatalf("Inbox capture exposed raw checkbox syntax: title=%q body=%q", result.InboxItem.Title, result.InboxItem.Body)
	}
	if !strings.Contains(result.InboxItem.Body, "detail [[Linked]]") || !strings.Contains(result.InboxItem.Body, "- [ ] nested") {
		t.Fatalf("Inbox body lost detail/link representation: %q", result.InboxItem.Body)
	}
	if result.InboxItem.TaskSource == nil || !result.InboxItem.TaskSource.Checked ||
		result.InboxItem.TaskSource.Prefix != "- [X] " || result.InboxItem.TaskSource.FirstLineEnding != "\r\n" {
		t.Fatalf("structured source = %#v", result.InboxItem.TaskSource)
	}
	if got := read(t, sourcePath); strings.Contains(got, "Task [[Linked]]") || !strings.Contains(got, "- [ ] Other\r\n") {
		t.Fatalf("source after move to Inbox = %q", got)
	}
	reloaded, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	inbox := reloaded.ActiveInbox()
	if len(inbox) != 1 || inbox[0].TaskSource == nil {
		t.Fatalf("persisted Inbox state = %#v", inbox)
	}
	// Existing Inbox-to-board transfer reconstructs the complete original block,
	// including checkbox spelling, indentation and line endings.
	reloadedSnapshot, err := safeio.Read(destinationPath)
	if err != nil {
		t.Fatal(err)
	}
	transferred, err := ToBoardAtRevision(reloaded, workspacePath, inbox[0].ID, destinationPath, 0, "", time.Unix(11, 0), reloadedSnapshot.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if transferred.BoardItemID == nil || *transferred.BoardItemID != 4 {
		t.Fatalf("Inbox-to-board did not locate the reconstructed checked task: %#v", transferred.BoardItemID)
	}
	destinationAfter := read(t, destinationPath)
	if !strings.Contains(destinationAfter, "## Done\n"+block+"- [ ] Existing\n") {
		t.Fatalf("Inbox-to-board did not reconstruct exact block:\n%q", destinationAfter)
	}
}

func TestPartiallyCommittedBoardMoveReportsIncompleteThenRecoversOnce(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	sourcePath := filepath.Join(dir, "Source.md")
	destinationPath := filepath.Join(dir, "Destination.md")
	source := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Moving\n  detail\n- [ ] Keep\n"
	destination := "---\nkanban-plugin: board\n---\n## Done\n- [ ] Existing\n"
	if err := os.WriteFile(sourcePath, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destinationPath, []byte(destination), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	locked := false
	guard := func(path string) error {
		if locked && sameCanonical(path, sourcePath) {
			return os.ErrPermission
		}
		return nil
	}
	// The lock appears after the destination write and before source removal.
	result, err := MoveBoardCard(ws, workspacePath, BoardMoveRequest{
		SourcePath: sourcePath, SourceRevision: mustSnapshot(t, sourcePath).Revision, SourceItemID: 4,
		DestinationPath: destinationPath, DestinationRevision: mustSnapshot(t, destinationPath).Revision, DestinationColumnIndex: 0,
		Now: time.Unix(10, 0),
	}, guard, BoardMoveHooks{
		Destination: func(BoardMoveResult) error {
			locked = true
			return nil
		},
	})
	if err == nil || !result.Incomplete || !result.DestinationCommitted || result.SourceRemoved {
		t.Fatalf("incomplete result = %#v err=%v", result, err)
	}
	if !strings.Contains(read(t, destinationPath), "## Done\n- [ ] Moving\n  detail\n- [ ] Existing\n") {
		t.Fatalf("destination write missing: %q", read(t, destinationPath))
	}
	if read(t, sourcePath) != source {
		t.Fatal("source was changed despite the lock")
	}
	persisted, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(persisted.PendingBoardTransfers) != 1 {
		t.Fatalf("journal records = %#v, want one incomplete move", persisted.PendingBoardTransfers)
	}
	// Retry while still locked keeps the record and changes nothing.
	locked = true
	outcomes := ReconcileBoardTransfers(persisted, workspacePath, sourcePath, guard, BoardMoveHooks{}, time.Unix(11, 0))
	if len(outcomes) != 1 || outcomes[0].Err == nil || outcomes[0].Cleared {
		t.Fatalf("locked retry outcomes = %#v", outcomes)
	}
	if strings.Count(read(t, destinationPath), "Moving") != 1 {
		t.Fatalf("locked retry duplicated destination: %q", read(t, destinationPath))
	}
	// Release the lock and retry: source is removed exactly once, destination stays one.
	locked = false
	sourceHookCalls := 0
	outcomes = ReconcileBoardTransfers(persisted, workspacePath, sourcePath, guard, BoardMoveHooks{
		SourceRemoved: func(BoardMoveResult) error {
			sourceHookCalls++
			return nil
		},
	}, time.Unix(12, 0))
	if len(outcomes) != 1 || outcomes[0].Err != nil || !outcomes[0].Result.Recovered || !outcomes[0].Result.SourceRemoved {
		t.Fatalf("recovery outcomes = %#v", outcomes)
	}
	if sourceHookCalls != 1 {
		t.Fatalf("source hook calls = %d, want 1", sourceHookCalls)
	}
	if got := read(t, sourcePath); strings.Contains(got, "Moving") || !strings.Contains(got, "- [ ] Keep") {
		t.Fatalf("source after recovery = %q", got)
	}
	if got := read(t, destinationPath); strings.Count(got, "- [ ] Moving") != 1 || !strings.Contains(got, "## Done\n- [ ] Moving\n  detail\n- [ ] Existing\n") {
		t.Fatalf("destination after recovery = %q", got)
	}
	final, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(final.PendingBoardTransfers) != 0 {
		t.Fatalf("recovery did not clear journal: %#v", final.PendingBoardTransfers)
	}
	// Another retry must do nothing and create no duplicate.
	again := ReconcileBoardTransfers(final, workspacePath, "", guard, BoardMoveHooks{}, time.Unix(13, 0))
	if len(again) != 0 || strings.Count(read(t, destinationPath), "Moving") != 1 {
		t.Fatalf("second recovery = %#v/%q", again, read(t, destinationPath))
	}
}

func TestAmbiguousInterruptedBoardMoveStaysPendingForReview(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	sourcePath := filepath.Join(dir, "Source.md")
	destinationPath := filepath.Join(dir, "Destination.md")
	source := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Moving\n- [ ] Same\n- [ ] Same\n"
	destination := "---\nkanban-plugin: board\n---\n## Done\n- [ ] Existing\n"
	if err := os.WriteFile(sourcePath, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destinationPath, []byte(destination), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	sourceSnap := mustSnapshot(t, sourcePath)
	destSnap := mustSnapshot(t, destinationPath)
	block, err := markdown.TaskMarkdown(source, 4)
	if err != nil {
		t.Fatal(err)
	}
	removed, err := markdown.RemoveTask(source, 4)
	if err != nil {
		t.Fatal(err)
	}
	updatedDest, err := markdown.InsertTaskBlock(destination, 3, block)
	if err != nil {
		t.Fatal(err)
	}
	record := workspace.BoardTransfer{
		ID: "interrupted-ambiguous", Kind: BoardMoveKindBoard,
		SourcePath: sourcePath, SourceColumnID: 2, SourceColumnTitle: "To do", SourceItemID: 4,
		SourceCardText: "Moving", SourceReviewedRevision: sourceSnap.Revision.String(),
		SourcePlannedRevision: sha256String(removed),
		SourceTaskHash:        sha256String(block),
		DestinationPath:       destinationPath, DestinationColumnID: 3, DestinationColumnTitle: "Done",
		DestinationColumnOccurrence: 1, DestinationItemID: 4,
		DestinationReviewedRevision: destSnap.Revision.String(),
		DestinationPlannedRevision:  sha256String(updatedDest),
		DestinationTaskHash:         sha256String(block),
		CreatedAt:                   linkage.Time{Time: time.Unix(10, 0)},
	}
	ws.AddBoardTransfer(record)
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	// Destination was written, then an external edit changed the source before
	// source removal. Recovery must keep the record and never delete or reinsert.
	if err := os.WriteFile(destinationPath, []byte(updatedDest), 0o600); err != nil {
		t.Fatal(err)
	}
	external := source + "- [ ] External edit\n"
	if err := os.WriteFile(sourcePath, []byte(external), 0o600); err != nil {
		t.Fatal(err)
	}
	outcomes := ReconcileBoardTransfers(ws, workspacePath, "", nil, BoardMoveHooks{}, time.Unix(12, 0))
	if len(outcomes) != 1 || outcomes[0].Err == nil || outcomes[0].Cleared {
		t.Fatalf("ambiguous outcomes = %#v", outcomes)
	}
	if !strings.Contains(strings.ToLower(outcomes[0].Err.Error()), "review") {
		t.Fatalf("ambiguous error = %v, want review guidance", outcomes[0].Err)
	}
	if read(t, sourcePath) != external {
		t.Fatalf("ambiguous recovery overwrote source: %q", read(t, sourcePath))
	}
	if strings.Count(read(t, destinationPath), "- [ ] Moving") != 1 {
		t.Fatalf("ambiguous recovery duplicated destination: %q", read(t, destinationPath))
	}
	reloaded, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.PendingBoardTransfers) != 1 {
		t.Fatalf("ambiguous record was dropped: %#v", reloaded.PendingBoardTransfers)
	}
}

func TestUncommittedPendingBoardMoveClearsWithoutWriting(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	sourcePath := filepath.Join(dir, "Source.md")
	destinationPath := filepath.Join(dir, "Destination.md")
	source := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Keep\n"
	destination := "---\nkanban-plugin: board\n---\n## Done\n"
	if err := os.WriteFile(sourcePath, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destinationPath, []byte(destination), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	block, err := markdown.TaskMarkdown(source, 4)
	if err != nil {
		t.Fatal(err)
	}
	removed, err := markdown.RemoveTask(source, 4)
	if err != nil {
		t.Fatal(err)
	}
	updatedDest, err := markdown.InsertTaskBlock(destination, 3, block)
	if err != nil {
		t.Fatal(err)
	}
	insertedBlock, err := markdown.TaskMarkdown(updatedDest, 4)
	if err != nil {
		t.Fatal(err)
	}
	ws.AddBoardTransfer(workspace.BoardTransfer{
		ID: "uncommitted", Kind: BoardMoveKindBoard,
		SourcePath: sourcePath, SourceColumnID: 2, SourceColumnTitle: "To do", SourceItemID: 4,
		SourceCardText: "Keep", SourceReviewedRevision: mustSnapshot(t, sourcePath).Revision.String(),
		SourcePlannedRevision: sha256String(removed), SourceTaskHash: sha256String(block),
		DestinationPath: destinationPath, DestinationColumnID: 3, DestinationColumnTitle: "Done",
		DestinationColumnOccurrence: 1, DestinationItemID: 4,
		DestinationReviewedRevision: mustSnapshot(t, destinationPath).Revision.String(),
		DestinationPlannedRevision:  sha256String(updatedDest), DestinationTaskHash: sha256String(insertedBlock),
	})
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	outcomes := ReconcileBoardTransfers(ws, workspacePath, "", nil, BoardMoveHooks{}, time.Unix(20, 0))
	if len(outcomes) != 1 || outcomes[0].Err != nil || !outcomes[0].Cleared {
		t.Fatalf("outcomes = %#v", outcomes)
	}
	if read(t, sourcePath) != source || read(t, destinationPath) != destination {
		t.Fatal("uncommitted reconciliation wrote a board")
	}
	reloaded, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.PendingBoardTransfers) != 0 {
		t.Fatalf("uncommitted record was kept: %#v", reloaded.PendingBoardTransfers)
	}
}

func TestRecoveryFinalizesWhenSourceWasRemovedButJournalRemained(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	sourcePath := filepath.Join(dir, "Source.md")
	destinationPath := filepath.Join(dir, "Destination.md")
	source := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Moving\n- [ ] Keep\n"
	destination := "---\nkanban-plugin: board\n---\n## Done\n"
	block, err := markdown.TaskMarkdown(source, 4)
	if err != nil {
		t.Fatal(err)
	}
	removed, err := markdown.RemoveTask(source, 4)
	if err != nil {
		t.Fatal(err)
	}
	updatedDest, err := markdown.InsertTaskBlock(destination, 3, block)
	if err != nil {
		t.Fatal(err)
	}
	insertedBlock, err := markdown.TaskMarkdown(updatedDest, 4)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sourcePath, []byte(removed), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destinationPath, []byte(updatedDest), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	ws.AddBoardTransfer(workspace.BoardTransfer{
		ID: "removed-pending", Kind: BoardMoveKindBoard,
		SourcePath: sourcePath, SourceColumnID: 2, SourceColumnTitle: "To do", SourceItemID: 4,
		SourceCardText: "Moving", SourceReviewedRevision: sha256String(source),
		SourcePlannedRevision: sha256String(removed), SourceTaskHash: sha256String(block),
		DestinationPath: destinationPath, DestinationColumnID: 3, DestinationColumnTitle: "Done",
		DestinationColumnOccurrence: 1, DestinationItemID: 4,
		DestinationReviewedRevision: sha256String(destination),
		DestinationPlannedRevision:  sha256String(updatedDest), DestinationTaskHash: sha256String(insertedBlock),
	})
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	sourceHooks := 0
	outcomes := ReconcileBoardTransfers(ws, workspacePath, "", nil, BoardMoveHooks{
		SourceRemoved: func(BoardMoveResult) error { sourceHooks++; return nil },
	}, time.Unix(30, 0))
	if len(outcomes) != 1 || outcomes[0].Err != nil || !outcomes[0].Result.Recovered || sourceHooks != 1 {
		t.Fatalf("outcomes = %#v hooks=%d", outcomes, sourceHooks)
	}
	if strings.Count(read(t, destinationPath), "Moving") != 1 || strings.Contains(read(t, sourcePath), "Moving") {
		t.Fatalf("final recovery files source=%q dest=%q", read(t, sourcePath), read(t, destinationPath))
	}
	reloaded, err := workspace.Load(workspacePath)
	if err != nil || len(reloaded.PendingBoardTransfers) != 0 {
		t.Fatalf("journal after final recovery = %#v err=%v", reloaded.PendingBoardTransfers, err)
	}
}

func TestMoveBoardCardToInboxInterruptedRecoveryAndNoDuplicateCapture(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	sourcePath := filepath.Join(dir, "Source.md")
	source := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Capture me\n  body\n- [ ] Keep\n"
	if err := os.WriteFile(sourcePath, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	locked := false
	guard := func(path string) error {
		if locked && sameCanonical(path, sourcePath) {
			return os.ErrPermission
		}
		return nil
	}
	result, err := MoveBoardCard(ws, workspacePath, BoardMoveRequest{
		SourcePath: sourcePath, SourceRevision: mustSnapshot(t, sourcePath).Revision, SourceItemID: 4,
		Now: time.Unix(40, 0),
	}, guard, BoardMoveHooks{
		Destination: func(BoardMoveResult) error {
			locked = true
			return nil
		},
	})
	if err == nil || !result.Incomplete || !result.DestinationCommitted || result.SourceRemoved {
		t.Fatalf("incomplete inbox result = %#v err=%v", result, err)
	}
	loaded, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.ActiveInbox()) != 1 || len(loaded.PendingBoardTransfers) != 1 {
		t.Fatalf("incomplete inbox workspace = active:%#v pending:%#v", loaded.ActiveInbox(), loaded.PendingBoardTransfers)
	}
	if strings.Contains(read(t, sourcePath), "Capture me") == false {
		t.Fatal("source changed despite lock")
	}
	locked = false
	outcomes := ReconcileBoardTransfers(loaded, workspacePath, sourcePath, guard, BoardMoveHooks{}, time.Unix(41, 0))
	if len(outcomes) != 1 || outcomes[0].Err != nil || !outcomes[0].Result.Recovered || !outcomes[0].Result.SourceRemoved {
		t.Fatalf("inbox recovery outcomes = %#v", outcomes)
	}
	final, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(final.ActiveInbox()) != 1 || len(final.PendingBoardTransfers) != 0 {
		t.Fatalf("final inbox state = active:%#v pending:%#v", final.ActiveInbox(), final.PendingBoardTransfers)
	}
	if got := read(t, sourcePath); strings.Contains(got, "Capture me") || !strings.Contains(got, "- [ ] Keep") {
		t.Fatalf("source after inbox recovery = %q", got)
	}
}

func TestBoardMoveDestinationWriteFailureLeavesNoTransferOrSourceChange(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	sourcePath := filepath.Join(dir, "Source.md")
	destinationPath := filepath.Join(dir, "Destination.md")
	source := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Moving\n"
	destination := "---\nkanban-plugin: board\n---\n## Done\n"
	if err := os.WriteFile(sourcePath, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destinationPath, []byte(destination), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	// Change the destination after review but before commit.
	if err := os.WriteFile(destinationPath, []byte(destination+"- [ ] External\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := MoveBoardCard(ws, workspacePath, BoardMoveRequest{
		SourcePath: sourcePath, SourceRevision: mustSnapshot(t, sourcePath).Revision, SourceItemID: 4,
		DestinationPath: destinationPath, DestinationRevision: safeio.Revision(sha256.Sum256([]byte(destination))), DestinationColumnIndex: 0,
	}, nil, BoardMoveHooks{})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "changed") {
		t.Fatalf("stale destination error = %v", err)
	}
	if read(t, sourcePath) != source || read(t, destinationPath) != destination+"- [ ] External\n" {
		t.Fatal("stale destination move changed a board")
	}
	reloaded, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.PendingBoardTransfers) != 0 {
		t.Fatalf("failed preparation left journal: %#v", reloaded.PendingBoardTransfers)
	}
}

func TestBoardMoveToBoardRejectsSameBoard(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	boardPath := filepath.Join(dir, "Board.md")
	text := "---\nkanban-plugin: board\n---\n## A\n- [ ] Task\n## B\n"
	if err := os.WriteFile(boardPath, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	_, err := MoveBoardCard(ws, workspacePath, BoardMoveRequest{
		SourcePath: boardPath, SourceRevision: mustSnapshot(t, boardPath).Revision, SourceItemID: 3,
		DestinationPath: boardPath, DestinationRevision: mustSnapshot(t, boardPath).Revision, DestinationColumnIndex: 1,
	}, nil, BoardMoveHooks{})
	if err == nil {
		t.Fatal("same-board transfer was accepted")
	}
	if got := read(t, boardPath); got != text {
		t.Fatalf("same-board rejection changed board: %q", got)
	}
}

func sha256String(text string) string {
	return safeio.Revision(sha256.Sum256([]byte(text))).String()
}

func sameCanonical(left, right string) bool {
	a, errA := filepath.Abs(left)
	b, errB := filepath.Abs(right)
	if errA != nil || errB != nil {
		return left == right
	}
	if resolved, err := filepath.EvalSymlinks(a); err == nil {
		a = resolved
	}
	if resolved, err := filepath.EvalSymlinks(b); err == nil {
		b = resolved
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// read is shared by copy_test.go in this package.
var _ = capture.Item{}

func TestInterruptedBoardMoveWithAmbiguousDestinationKeepsRecord(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	sourcePath := filepath.Join(dir, "Source.md")
	destinationPath := filepath.Join(dir, "Destination.md")
	source := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Moving\n- [ ] Keep\n"
	destination := "---\nkanban-plugin: board\n---\n## Done\n"
	if err := os.WriteFile(sourcePath, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destinationPath, []byte(destination+"- [ ] External\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	block, err := markdown.TaskMarkdown(source, 4)
	if err != nil {
		t.Fatal(err)
	}
	removed, err := markdown.RemoveTask(source, 4)
	if err != nil {
		t.Fatal(err)
	}
	plannedDest, err := markdown.InsertTaskBlock(destination, 3, block)
	if err != nil {
		t.Fatal(err)
	}
	insertedBlock, err := markdown.TaskMarkdown(plannedDest, 4)
	if err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	ws.AddBoardTransfer(workspace.BoardTransfer{
		ID: "ambiguous-destination", Kind: BoardMoveKindBoard,
		SourcePath: sourcePath, SourceColumnID: 2, SourceColumnTitle: "To do", SourceItemID: 4,
		SourceCardText: "Moving", SourceReviewedRevision: sha256String(source),
		SourcePlannedRevision: sha256String(removed), SourceTaskHash: sha256String(block),
		DestinationPath: destinationPath, DestinationColumnID: 3, DestinationColumnTitle: "Done",
		DestinationColumnOccurrence: 1, DestinationItemID: 4,
		DestinationReviewedRevision: sha256String(destination),
		DestinationPlannedRevision:  sha256String(plannedDest),
		DestinationTaskHash:         sha256String(insertedBlock),
	})
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	outcomes := ReconcileBoardTransfers(ws, workspacePath, "", nil, BoardMoveHooks{}, time.Unix(50, 0))
	if len(outcomes) != 1 || outcomes[0].Err == nil || outcomes[0].Cleared {
		t.Fatalf("ambiguous destination outcomes = %#v", outcomes)
	}
	if !strings.Contains(strings.ToLower(outcomes[0].Err.Error()), "review") {
		t.Fatalf("ambiguous destination error = %v", outcomes[0].Err)
	}
	if read(t, sourcePath) != source || read(t, destinationPath) != destination+"- [ ] External\n" {
		t.Fatal("ambiguous destination reconciliation overwrote a board")
	}
	reloaded, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.PendingBoardTransfers) != 1 {
		t.Fatalf("ambiguous destination record dropped: %#v", reloaded.PendingBoardTransfers)
	}
}
