// Package filing performs the guarded destination writes shared by the TUI and
// headless CLI: a workspace membership backed by Markdown, or one Obsidian
// board column through the task insertion path. A failed destination write
// leaves the Inbox row active.
package filing

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"crow/tui/internal/automation"
	"crow/tui/internal/capture"
	"crow/tui/internal/linkage"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
	"crow/tui/internal/workspace"
)

var (
	ErrCaptureFolder = errors.New("choose a capture folder before filing this card")
	ErrNotActive     = errors.New("that Inbox card is no longer active")
	ErrInvalidColumn = errors.New("that board column no longer exists")
)

// Result describes a successful filing or copy.
type Result struct {
	Item                capture.Item
	NotePath            string
	MembershipID        string
	BoardPath           string
	ColumnTitle         string
	ColumnID            int
	Workflow            string
	BoardItemID         *int
	Warning             string
	Copied              bool
	AlreadyCopied       bool
	Recovered           bool
	TransferID          string
	DestinationRevision string
}

// Committed describes a filing that became durable. Kind is "workflow",
// "board" or "copy"; Result carries the destination identity used by
// automation events.
type Committed struct {
	Kind     string
	Workflow markdown.Workflow
	Result   Result
}

// EventRevision is the stable source revision for committed automation events.
// A Copy to another destination needs its own revision so each committed
// destination can emit Destination Added once while repeated copies emit none.
func (c Committed) EventRevision() string {
	if c.Kind == "copy" && c.Result.TransferID != "" {
		return c.Result.Item.ID + ":copy:" + c.Result.TransferID
	}
	return c.Result.Item.ID
}

// Guard checks authorization (for example an advisory lock) immediately before
// a destination write.
type Guard func(path string) error

// Hook runs after a durable filing. Its failure is reported in Result.Warning
// and never rolls the filing back.
type Hook func(Committed) error

// ToWorkflowWithHook files an active Inbox card and then invokes the optional
// committed hook.
func ToWorkflowWithHook(ws *workspace.Workspace, workspacePath, itemID string, workflow markdown.Workflow, folder string, now time.Time, hook Hook) (Result, error) {
	return toWorkflow(ws, workspacePath, itemID, workflow, folder, now, hook)
}

// ToBoardAtRevisionWithHook files an active Inbox card at a captured board
// revision and then invokes the optional committed hook.
func ToBoardAtRevisionWithHook(ws *workspace.Workspace, workspacePath, itemID, boardPath string, columnIndex int, folder string, now time.Time, expected safeio.Revision, hook Hook) (Result, error) {
	return performTransfer(ws, workspacePath, itemID, boardPath, columnIndex, folder, now, &expected, nil, hook, "move", MoveOptions{})
}

// ToBoardAtRevisionGuardedWithHook adds an authorization check immediately
// before the journaled destination write.
func ToBoardAtRevisionGuardedWithHook(ws *workspace.Workspace, workspacePath, itemID, boardPath string, columnIndex int, folder string, now time.Time, expected safeio.Revision, guard Guard, hook Hook) (Result, error) {
	return performTransfer(ws, workspacePath, itemID, boardPath, columnIndex, folder, now, &expected, guard, hook, "move", MoveOptions{})
}

// ToBoardWithOptions moves an Inbox card to a board with explicit collision
// handling for a Crow-owned note.
func ToBoardWithOptions(ws *workspace.Workspace, workspacePath, itemID, boardPath string, columnIndex int, folder string, now time.Time, options MoveOptions) (Result, error) {
	return performTransfer(ws, workspacePath, itemID, boardPath, columnIndex, folder, now, nil, nil, nil, "move", options)
}

// ToBoardAtRevisionWithOptions binds a move with collision handling to the
// reviewed board revision.
func ToBoardAtRevisionWithOptions(ws *workspace.Workspace, workspacePath, itemID, boardPath string, columnIndex int, folder string, now time.Time, expected safeio.Revision, options MoveOptions) (Result, error) {
	return performTransfer(ws, workspacePath, itemID, boardPath, columnIndex, folder, now, &expected, nil, nil, "move", options)
}

// ToBoardAtRevisionGuardedWithOptions adds a pre-write guard and collision
// handling for the terminal UI/CLI.
func ToBoardAtRevisionGuardedWithOptions(ws *workspace.Workspace, workspacePath, itemID, boardPath string, columnIndex int, folder string, now time.Time, expected safeio.Revision, guard Guard, hook Hook, options MoveOptions) (Result, error) {
	return performTransfer(ws, workspacePath, itemID, boardPath, columnIndex, folder, now, &expected, guard, hook, "move", options)
}

// CopyToBoard copies an active Inbox capture into a board column without
// filing or removing the capture.
func CopyToBoard(ws *workspace.Workspace, workspacePath, itemID, boardPath string, columnIndex int, folder string, now time.Time) (Result, error) {
	return performTransfer(ws, workspacePath, itemID, boardPath, columnIndex, folder, now, nil, nil, nil, "copy", MoveOptions{})
}

// CopyToBoardWithHook copies into a board and invokes the optional committed
// hook after a durable destination write.
func CopyToBoardWithHook(ws *workspace.Workspace, workspacePath, itemID, boardPath string, columnIndex int, folder string, now time.Time, hook Hook) (Result, error) {
	return performTransfer(ws, workspacePath, itemID, boardPath, columnIndex, folder, now, nil, nil, hook, "copy", MoveOptions{})
}

// CopyToBoardAtRevision binds the copy to the reviewed board revision.
func CopyToBoardAtRevision(ws *workspace.Workspace, workspacePath, itemID, boardPath string, columnIndex int, folder string, now time.Time, expected safeio.Revision) (Result, error) {
	return performTransfer(ws, workspacePath, itemID, boardPath, columnIndex, folder, now, &expected, nil, nil, "copy", MoveOptions{})
}

// CopyToBoardAtRevisionWithHook binds the copy to the reviewed revision and
// invokes the optional committed hook only after a durable destination write.
func CopyToBoardAtRevisionWithHook(ws *workspace.Workspace, workspacePath, itemID, boardPath string, columnIndex int, folder string, now time.Time, expected safeio.Revision, hook Hook) (Result, error) {
	return performTransfer(ws, workspacePath, itemID, boardPath, columnIndex, folder, now, &expected, nil, hook, "copy", MoveOptions{})
}

// CopyToBoardAtRevisionGuardedWithHook adds an authorization check immediately
// before the journaled destination write.
func CopyToBoardAtRevisionGuardedWithHook(ws *workspace.Workspace, workspacePath, itemID, boardPath string, columnIndex int, folder string, now time.Time, expected safeio.Revision, guard Guard, hook Hook) (Result, error) {
	return performTransfer(ws, workspacePath, itemID, boardPath, columnIndex, folder, now, &expected, guard, hook, "copy", MoveOptions{})
}

// ToWorkflow files an active Inbox card into a workflow destination.
func ToWorkflow(ws *workspace.Workspace, workspacePath, itemID string, workflow markdown.Workflow, folder string, now time.Time) (Result, error) {
	return toWorkflow(ws, workspacePath, itemID, workflow, folder, now, nil)
}

func toWorkflow(ws *workspace.Workspace, workspacePath, itemID string, workflow markdown.Workflow, folder string, now time.Time, hook Hook) (Result, error) {
	item, ok := activeItem(ws, itemID)
	if !ok {
		return Result{}, ErrNotActive
	}
	if folder == "" {
		folder = ws.CaptureFolder
	}
	text := capture.BackingText(item)
	notePath, _, err := ensureNote(folder, item, text)
	if err != nil {
		return Result{}, err
	}
	previous := item
	record, hadRecord := ws.InboxRequests[item.RequestID]

	file, added := ws.AddFile(capture.NewID(), notePath, workflow)
	if !added {
		for index := range ws.Files {
			if ws.Files[index].ID == file.ID {
				ws.Files[index].Override = workflow
				file = ws.Files[index]
				break
			}
		}
	}
	ws.MarkInboxFiled(item.ID, workflow.Label(), false, notePath, "", nil, notePath, "", now)
	if err := ws.Save(workspacePath); err != nil {
		restoreItem(ws, previous, record, hadRecord)
		return Result{}, fmt.Errorf("the destination could not be saved: %w", err)
	}
	filed, _ := ws.InboxItem(item.ID)
	result := Result{Item: filed, NotePath: notePath, MembershipID: file.ID, Workflow: string(workflow)}
	if warning := runHook(hook, Committed{Kind: "workflow", Workflow: workflow, Result: result}); warning != "" {
		result.Warning = warning
	}
	return result, nil
}

// ToBoard files an active Inbox card into a column of an explicit Obsidian
// board. The board path identifies one source file; columnIndex is its
// positional identity in the current revision.
func ToBoard(ws *workspace.Workspace, workspacePath, itemID, boardPath string, columnIndex int, folder string, now time.Time) (Result, error) {
	return performTransfer(ws, workspacePath, itemID, boardPath, columnIndex, folder, now, nil, nil, nil, "move", MoveOptions{})
}

// ToBoardWithHook files into a board and then invokes the optional committed
// hook. The caller that already displayed a revision should use
// ToBoardAtRevisionWithHook instead.
func ToBoardWithHook(ws *workspace.Workspace, workspacePath, itemID, boardPath string, columnIndex int, folder string, now time.Time, hook Hook) (Result, error) {
	return performTransfer(ws, workspacePath, itemID, boardPath, columnIndex, folder, now, nil, nil, hook, "move", MoveOptions{})
}

// ToBoardAtRevision requires the column index to belong to the same board
// revision the user saw when choosing their destination.
func ToBoardAtRevision(ws *workspace.Workspace, workspacePath, itemID, boardPath string, columnIndex int, folder string, now time.Time, expected safeio.Revision) (Result, error) {
	return performTransfer(ws, workspacePath, itemID, boardPath, columnIndex, folder, now, &expected, nil, nil, "move", MoveOptions{})
}

func canonicalBoardPath(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", errors.New("choose an Obsidian board before filing")
	}
	absolute, err := filepath.Abs(raw)
	if err != nil {
		return "", err
	}
	return filepath.Clean(absolute), nil
}

// boardIdentityPath resolves symlinks for identity comparisons without
// changing the path a caller explicitly targeted for its destination record.
func boardIdentityPath(raw string) string {
	absolute, err := filepath.Abs(raw)
	if err != nil {
		return filepath.Clean(raw)
	}
	if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
		absolute = resolved
	}
	return filepath.Clean(absolute)
}

func columnOccurrence(board markdown.Board, index int) int {
	if index < 0 || index >= len(board.Columns) {
		return 0
	}
	title := board.Columns[index].Title
	occurrence := 0
	for prior := 0; prior <= index; prior++ {
		if board.Columns[prior].Title == title {
			occurrence++
		}
	}
	return occurrence
}

func findColumnIdentity(board markdown.Board, title string, occurrence int) int {
	if occurrence < 1 {
		occurrence = 1
	}
	seen := 0
	for index, column := range board.Columns {
		if column.Title != title {
			continue
		}
		seen++
		if seen == occurrence {
			return index
		}
	}
	return -1
}

func findCopyRecord(item capture.Item, boardPath, columnTitle string, occurrence int) (capture.TransferRecord, bool) {
	identity := boardIdentityPath(boardPath)
	for _, record := range item.Copies {
		if boardIdentityPath(record.BoardPath) != identity {
			continue
		}
		if record.ColumnTitle == columnTitle && record.ColumnOccurrence == occurrence {
			return record, true
		}
	}
	return capture.TransferRecord{}, false
}

// reconcileInboxTransfer resolves a journaled transfer before a new attempt.
// It reports reconciled=true only when the earlier board write committed and
// its Inbox completion has now been recorded (and its hook dispatched).
func reconcileInboxTransfer(ws *workspace.Workspace, workspacePath, itemID string, now time.Time, hook Hook) (bool, Result, error) {
	item, ok := ws.InboxItem(itemID)
	if !ok || item.PendingTransfer == nil {
		return false, Result{}, nil
	}
	pending := *item.PendingTransfer
	snapshot, err := safeio.Read(pending.BoardPath)
	if err != nil {
		return false, Result{}, fmt.Errorf("the pending transfer to %s cannot be verified because the board is unavailable; choose another destination or retry: %w", pending.BoardPath, err)
	}
	committed := false
	currentRevision := snapshot.Revision.String()
	switch {
	case currentRevision == pending.PlannedRevision:
		committed = true
	case currentRevision == pending.ReviewedRevision:
		committed = false
	default:
		return false, Result{}, fmt.Errorf("the board at %s changed after an interrupted transfer; Crow cannot verify whether it committed. The capture and transfer record were kept for review", pending.BoardPath)
	}
	if pending.NoteMove != nil {
		if committed {
			if err := finalizePlannedNoteMoveCommitted(pending.NoteMove); err != nil {
				return false, Result{}, fmt.Errorf("the committed move needs review before it can be finalized: %w", err)
			}
		} else if err := rollbackPlannedNoteMove(pending.NoteMove); err != nil {
			return false, Result{}, fmt.Errorf("the interrupted note move could not be rolled back safely; the transfer was kept for review: %w", err)
		}
	}
	previous := item
	record, hadRecord := ws.InboxRequests[item.RequestID]
	if !committed {
		ws.SetInboxPendingTransfer(itemID, nil)
		if err := ws.Save(workspacePath); err != nil {
			restoreItem(ws, previous, record, hadRecord)
			return false, Result{}, fmt.Errorf("the previous transfer could not be cleared: %w", err)
		}
		return false, Result{}, nil
	}
	board := markdown.ParseBoard(snapshot.Text)
	columnID := pending.ColumnID
	if index := findColumnIdentity(board, pending.ColumnTitle, pending.ColumnOccurrence); index >= 0 {
		columnID = board.Columns[index].ID
	}
	newItemID := locateInserted(snapshot.Text, columnID, pending.TaskText)
	title := strings.TrimSuffix(filepath.Base(pending.BoardPath), filepath.Ext(pending.BoardPath))
	label := title + " · " + pending.ColumnTitle
	previousRuns := append([]automation.Run(nil), ws.Automation.Runs...)
	restoreRuns := func() { ws.Automation.Runs = previousRuns }
	insertedLines := pendingTransferInsertedLines(pending)
	if err := remapBoardAutomationRuns(ws, pending.BoardPath, remapInsertedLines(columnID, insertedLines), nil); err != nil {
		restoreRuns()
		return false, Result{}, fmt.Errorf("the board was updated, but task-scoped automation history could not be migrated safely; retry will recover after clearing the blocking run (%w); the capture and transfer record were kept for review", err)
	}
	if pending.Kind == "copy" {
		copyRecord := capture.TransferRecord{
			ID: pending.ID, Kind: "copy", BoardPath: pending.BoardPath,
			ColumnTitle: pending.ColumnTitle, ColumnOccurrence: pending.ColumnOccurrence,
			ColumnID: columnID, BoardItemID: newItemID, DestinationRevision: currentRevision,
			CompletedAt: linkage.Time{Time: now.UTC()},
		}
		if !ws.AddInboxCopy(itemID, copyRecord) {
			restoreRuns()
			restoreItem(ws, previous, record, hadRecord)
			return false, Result{}, ErrNotActive
		}
		if err := ws.Save(workspacePath); err != nil {
			restoreRuns()
			restoreItem(ws, previous, record, hadRecord)
			return false, Result{}, fmt.Errorf("the committed copy could not be recorded: %w", err)
		}
		updated, _ := ws.InboxItem(itemID)
		result := Result{
			Item: updated, BoardPath: pending.BoardPath, ColumnTitle: pending.ColumnTitle,
			ColumnID: columnID, BoardItemID: newItemID, Copied: true, Recovered: true,
			TransferID: copyRecord.ID, DestinationRevision: currentRevision,
		}
		if updated.NotePath != "" {
			result.NotePath = updated.NotePath
		}
		if warning := runHook(hook, Committed{Kind: "copy", Result: result}); warning != "" {
			result.Warning = warning
		}
		return true, result, nil
	}
	ws.MarkInboxFiled(itemID, label, true, pending.BoardPath, "", newItemID, "", currentRevision, now)
	ws.SetInboxPendingTransfer(itemID, nil)
	if err := ws.Save(workspacePath); err != nil {
		restoreRuns()
		restoreItem(ws, previous, record, hadRecord)
		return false, Result{}, fmt.Errorf("the recovered move could not be recorded: %w", err)
	}
	filed, _ := ws.InboxItem(itemID)
	result := Result{
		Item: filed, BoardPath: pending.BoardPath, ColumnTitle: pending.ColumnTitle,
		ColumnID: columnID, BoardItemID: newItemID, Recovered: true,
		DestinationRevision: currentRevision,
	}
	if filed.NotePath != "" {
		result.NotePath = filed.NotePath
	}
	if warning := runHook(hook, Committed{Kind: "board", Result: result}); warning != "" {
		result.Warning = warning
	}
	return true, result, nil
}

func performTransfer(ws *workspace.Workspace, workspacePath, itemID, boardPath string, columnIndex int, folder string, now time.Time, expected *safeio.Revision, guard Guard, hook Hook, kind string, options MoveOptions) (Result, error) {
	item, ok := ws.InboxItem(itemID)
	if !ok {
		return Result{}, ErrNotActive
	}
	if item.PendingTransfer != nil {
		reconciled, result, err := reconcileInboxTransfer(ws, workspacePath, itemID, now, hook)
		if err != nil {
			return Result{}, err
		}
		if reconciled {
			return result, nil
		}
		item, ok = ws.InboxItem(itemID)
		if !ok {
			return Result{}, ErrNotActive
		}
	}
	if item.IsFiled() {
		return Result{}, ErrNotActive
	}
	canonical, err := canonicalBoardPath(boardPath)
	if err != nil {
		return Result{}, err
	}
	snapshot, err := safeio.Read(canonical)
	if err != nil {
		return Result{}, fmt.Errorf("the board could not be read: %w", err)
	}
	if !markdown.IsKanbanBoard(snapshot.Text) {
		return Result{}, errors.New("the destination lacks an Obsidian Kanban board marker")
	}
	board := markdown.ParseBoard(snapshot.Text)
	if columnIndex < 0 || columnIndex >= len(board.Columns) {
		return Result{}, ErrInvalidColumn
	}
	column := board.Columns[columnIndex]
	occurrence := columnOccurrence(board, columnIndex)
	if kind == "copy" {
		if record, ok := findCopyRecord(item, canonical, column.Title, occurrence); ok {
			result := Result{
				Item: item, BoardPath: canonical, ColumnTitle: record.ColumnTitle,
				ColumnID: record.ColumnID, BoardItemID: record.BoardItemID,
				Copied: true, AlreadyCopied: true, TransferID: record.ID,
				DestinationRevision: record.DestinationRevision,
			}
			if item.NotePath != "" {
				result.NotePath = item.NotePath
			}
			return result, nil
		}
	}
	if expected != nil && snapshot.Revision != *expected {
		return Result{}, errors.New("the board changed on disk; reload it and choose the destination again")
	}
	if guard != nil {
		if err := guard(canonical); err != nil {
			return Result{}, fmt.Errorf("the destination is blocked: %w", err)
		}
	}
	if err := checkPendingTransferForBoard(ws, canonical, "transfer"); err != nil {
		return Result{}, err
	}
	if err := materializeNote(item); err != nil {
		return Result{}, err
	}
	item, _ = ws.InboxItem(itemID)
	var notePlan *capture.PendingNoteMove
	taskText := ""
	if kind == "move" {
		planned, plannedText, planErr := planInboxNoteMove(ws, item, canonical, options)
		if planErr != nil {
			return Result{}, planErr
		}
		notePlan = planned
		taskText = plannedText
	}
	if taskText == "" {
		var taskErr error
		taskText, taskErr = boardTaskText(item)
		if taskErr != nil {
			return Result{}, taskErr
		}
	}
	var updated string
	if item.TaskSource != nil {
		updated, err = markdown.InsertTaskBlock(snapshot.Text, column.ID, taskText)
	} else {
		updated, err = markdown.InsertTask(snapshot.Text, column.ID, taskText)
	}
	if err != nil {
		return Result{}, fmt.Errorf("the card could not be inserted: %w", err)
	}
	if notePlan != nil {
		if rewritten, changed := RewriteReferencesInFile(updated, canonical, notePlan.OldPath, notePlan.NewPath); changed {
			updated = rewritten
		}
	}
	insertedLines := markdown.LineCount(updated) - markdown.LineCount(snapshot.Text)
	if err := validateInboxBoardInsertState(ws, canonical, board, column, insertedLines); err != nil {
		return Result{}, err
	}
	pruneOrphanedBoardTaskState(ws, canonical, board)
	plannedSum := sha256.Sum256([]byte(updated))
	plannedRevision := safeio.Revision(plannedSum).String()
	pending := &capture.PendingTransfer{
		ID: capture.NewID(), Kind: kind, BoardPath: canonical,
		ColumnTitle: column.Title, ColumnOccurrence: occurrence, ColumnID: column.ID,
		ReviewedRevision: snapshot.Revision.String(), PlannedRevision: plannedRevision,
		TaskText: taskText, InsertedLines: insertedLines, NoteMove: notePlan,
		CreatedAt: linkage.Time{Time: now.UTC()},
	}
	previous := item
	record, hadRecord := ws.InboxRequests[item.RequestID]
	ws.SetInboxPendingTransfer(itemID, pending)
	if err := ws.Save(workspacePath); err != nil {
		restoreItem(ws, previous, record, hadRecord)
		return Result{}, fmt.Errorf("the transfer could not be prepared: %w", err)
	}
	if guard != nil {
		if err := guard(canonical); err != nil {
			ws.SetInboxPendingTransfer(itemID, nil)
			if saveErr := ws.Save(workspacePath); saveErr != nil {
				restoreItem(ws, previous, record, hadRecord)
			}
			return Result{}, fmt.Errorf("the destination is blocked: %w", err)
		}
	}
	var appliedNoteMove *appliedNoteMove
	if pending.NoteMove != nil {
		var rollbackFailed bool
		appliedNoteMove, rollbackFailed, err = applyNoteMove(pending.NoteMove, options)
		if err != nil {
			if rollbackFailed {
				ws.SetInboxPendingTransfer(itemID, pending)
			} else {
				ws.SetInboxPendingTransfer(itemID, nil)
			}
			if saveErr := ws.Save(workspacePath); saveErr != nil {
				restoreItem(ws, previous, record, hadRecord)
			}
			return Result{}, err
		}
	}
	rollbackApplied := func() error {
		if appliedNoteMove == nil {
			return nil
		}
		return rollbackAppliedNoteMove(appliedNoteMove)
	}
	if options.BeforeBoardSave != nil {
		if hookErr := options.BeforeBoardSave(); hookErr != nil {
			rollbackErr := rollbackApplied()
			ws.SetInboxPendingTransfer(itemID, nil)
			if saveErr := ws.Save(workspacePath); saveErr != nil {
				restoreItem(ws, previous, record, hadRecord)
			}
			if rollbackErr != nil {
				ws.SetInboxPendingTransfer(itemID, pending)
				_ = ws.Save(workspacePath)
				return Result{}, fmt.Errorf("%v; rollback failed: %v", hookErr, rollbackErr)
			}
			return Result{}, hookErr
		}
	}
	written, err := safeio.Save(canonical, updated, snapshot.Revision)
	if err != nil {
		rollbackErr := rollbackApplied()
		ws.SetInboxPendingTransfer(itemID, nil)
		if saveErr := ws.Save(workspacePath); saveErr != nil {
			restoreItem(ws, previous, record, hadRecord)
		}
		if rollbackErr != nil {
			ws.SetInboxPendingTransfer(itemID, pending)
			_ = ws.Save(workspacePath)
			return Result{}, fmt.Errorf("the board could not be saved (%v), and the note move rollback failed: %w", err, rollbackErr)
		}
		if errors.Is(err, safeio.ErrChanged) {
			return Result{}, fmt.Errorf("the board changed on disk; the Inbox card was kept: %w", err)
		}
		return Result{}, fmt.Errorf("the board could not be saved; the Inbox card was kept: %w", err)
	}
	newItemID := locateInserted(updated, column.ID, taskText)
	title := strings.TrimSuffix(filepath.Base(canonical), filepath.Ext(canonical))
	label := title + " · " + column.Title
	currentRevision := written.Revision.String()
	previousRuns := append([]automation.Run(nil), ws.Automation.Runs...)
	restoreRuns := func() { ws.Automation.Runs = previousRuns }
	if err := remapBoardAutomationRuns(ws, canonical, remapInsertedLines(column.ID, pending.InsertedLines), nil); err != nil {
		restoreRuns()
		ws.SetInboxPendingTransfer(itemID, nil)
		if saveErr := ws.Save(workspacePath); saveErr != nil {
			restoreItem(ws, previous, record, hadRecord)
		}
		rollbackErr := rollbackBoard(canonical, snapshot.Text, written.Revision)
		if rollbackErr != nil {
			ws.SetInboxPendingTransfer(itemID, pending)
			if saveErr := ws.Save(workspacePath); saveErr != nil {
				restoreItem(ws, previous, record, hadRecord)
			}
			return Result{}, fmt.Errorf("task-scoped automation history could not be shifted safely (%v); the board was updated and a retry will recover without duplicating the task: %v", err, rollbackErr)
		}
		if noteRollbackErr := rollbackApplied(); noteRollbackErr != nil {
			ws.SetInboxPendingTransfer(itemID, pending)
			_ = ws.Save(workspacePath)
			return Result{}, fmt.Errorf("task-scoped automation history could not be shifted safely (%v); the board was restored but the note rollback needs review: %w", err, noteRollbackErr)
		}
		return Result{}, fmt.Errorf("task-scoped automation history could not be shifted safely; the board was restored: %w", err)
	}
	if kind == "copy" {
		copyRecord := capture.TransferRecord{
			ID: pending.ID, Kind: "copy", BoardPath: canonical,
			ColumnTitle: column.Title, ColumnOccurrence: occurrence, ColumnID: column.ID,
			BoardItemID: newItemID, DestinationRevision: currentRevision,
			CompletedAt: linkage.Time{Time: now.UTC()},
		}
		if !ws.AddInboxCopy(itemID, copyRecord) {
			restoreRuns()
			restoreItem(ws, previous, record, hadRecord)
			_ = rollbackBoard(canonical, snapshot.Text, written.Revision)
			return Result{}, ErrNotActive
		}
		if err := ws.Save(workspacePath); err != nil {
			restoreRuns()
			restoreItem(ws, previous, record, hadRecord)
			rollbackErr := rollbackBoard(canonical, snapshot.Text, written.Revision)
			if rollbackErr != nil {
				ws.SetInboxPendingTransfer(itemID, pending)
				return Result{}, fmt.Errorf("the Inbox could not be saved: %v; the board was updated and a retry will recover without duplicating the task: %v", err, rollbackErr)
			}
			return Result{}, fmt.Errorf("the Inbox could not be saved; the board was restored: %w", err)
		}
		updatedItem, _ := ws.InboxItem(itemID)
		result := Result{
			Item: updatedItem, BoardPath: canonical, ColumnTitle: column.Title,
			ColumnID: column.ID, BoardItemID: newItemID, Copied: true,
			TransferID: copyRecord.ID, DestinationRevision: currentRevision,
		}
		if updatedItem.NotePath != "" {
			result.NotePath = updatedItem.NotePath
		}
		if warning := runHook(hook, Committed{Kind: "copy", Result: result}); warning != "" {
			result.Warning = warning
		}
		return result, nil
	}
	if appliedNoteMove != nil {
		if removeErr := removeMovedSource(appliedNoteMove); removeErr != nil {
			rollbackErr := rollbackBoard(canonical, snapshot.Text, written.Revision)
			noteRollbackErr := rollbackApplied()
			if rollbackErr == nil && noteRollbackErr == nil {
				ws.SetInboxPendingTransfer(itemID, nil)
				if saveErr := ws.Save(workspacePath); saveErr != nil {
					restoreRuns()
					restoreItem(ws, previous, record, hadRecord)
				}
				return Result{}, fmt.Errorf("the note move could not be completed; the board and notes were restored: %w", removeErr)
			}
			ws.SetInboxPendingTransfer(itemID, pending)
			_ = ws.Save(workspacePath)
			return Result{}, fmt.Errorf("the note move could not be completed (%v); board rollback=%v note rollback=%v; the transfer was kept for review", removeErr, rollbackErr, noteRollbackErr)
		}
	}
	ws.MarkInboxFiled(itemID, label, true, canonical, "", newItemID, "", currentRevision, now)
	ws.SetInboxPendingTransfer(itemID, nil)
	if err := ws.Save(workspacePath); err != nil {
		restoreRuns()
		restoreItem(ws, previous, record, hadRecord)
		rollbackErr := rollbackBoard(canonical, snapshot.Text, written.Revision)
		if rollbackErr != nil {
			ws.SetInboxPendingTransfer(itemID, pending)
			if saveErr := ws.Save(workspacePath); saveErr != nil {
				restoreItem(ws, previous, record, hadRecord)
			}
			return Result{}, fmt.Errorf("the Inbox could not be saved: %v; the board was updated and a retry will recover without duplicating the task: %v", err, rollbackErr)
		}
		if noteRollbackErr := rollbackApplied(); noteRollbackErr != nil {
			ws.SetInboxPendingTransfer(itemID, pending)
			if saveErr := ws.Save(workspacePath); saveErr != nil {
				restoreItem(ws, previous, record, hadRecord)
			}
			return Result{}, fmt.Errorf("the Inbox could not be saved: %v; the board was restored but the note rollback needs review: %w", err, noteRollbackErr)
		}
		return Result{}, fmt.Errorf("the Inbox could not be saved; the board was restored: %w", err)
	}
	filed, _ := ws.InboxItem(itemID)
	result := Result{
		Item: filed, BoardPath: canonical, ColumnTitle: column.Title,
		ColumnID: column.ID, BoardItemID: newItemID, DestinationRevision: currentRevision,
	}
	if filed.NotePath != "" {
		result.NotePath = filed.NotePath
	}
	if warning := runHook(hook, Committed{Kind: "board", Result: result}); warning != "" {
		result.Warning = warning
	}
	return result, nil
}

func runHook(hook Hook, committed Committed) string {
	if hook == nil {
		return ""
	}
	if err := hook(committed); err != nil {
		return "The destination was kept, but its automation did not run: " + err.Error()
	}
	return ""
}

func activeItem(ws *workspace.Workspace, itemID string) (capture.Item, bool) {
	item, ok := ws.InboxItem(itemID)
	if !ok || item.IsFiled() {
		return capture.Item{}, false
	}
	return item, true
}

func pendingTransferInsertedLines(pending capture.PendingTransfer) int {
	if pending.InsertedLines > 0 {
		return pending.InsertedLines
	}
	normalized := strings.ReplaceAll(pending.TaskText, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	lines := strings.Split(normalized, "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return 0
	}
	return len(lines)
}

func boardTaskText(item capture.Item) (string, error) {
	if item.TaskSource != nil {
		text, err := item.TaskSource.Markdown()
		if err != nil {
			return "", fmt.Errorf("the captured board task cannot be reconstructed: %w", err)
		}
		return text, nil
	}
	if item.NotePath != "" {
		if info, err := os.Stat(item.NotePath); err == nil && info.Mode().IsRegular() {
			name := strings.TrimSuffix(filepath.Base(item.NotePath), filepath.Ext(item.NotePath))
			return "[[" + name + "]]", nil
		}
	}
	return capture.BoardTaskText(item), nil
}

// materializeNote fills a still-empty note created by newMarkdown. A note with
// user edits is left untouched.
func materializeNote(item capture.Item) error {
	if item.NotePath == "" {
		return nil
	}
	info, err := os.Stat(item.NotePath)
	if err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
		return nil
	}
	snapshot, err := safeio.Read(item.NotePath)
	if err != nil {
		return err
	}
	_, err = safeio.Save(item.NotePath, capture.BackingText(item), snapshot.Revision)
	return err
}

// ensureNote returns an existing note for the item, materializes a still-empty
// newMarkdown note, or creates a unique backing note. It never overwrites user
// edits and reuses an identical existing note on retry.
func ensureNote(folder string, item capture.Item, text string) (string, bool, error) {
	if item.NotePath != "" {
		if info, err := os.Stat(item.NotePath); err == nil && info.Mode().IsRegular() {
			if info.Size() == 0 {
				snapshot, err := safeio.Read(item.NotePath)
				if err != nil {
					return "", false, err
				}
				if _, err := safeio.Save(item.NotePath, text, snapshot.Revision); err != nil {
					return "", false, err
				}
			}
			return item.NotePath, false, nil
		}
	}
	if strings.TrimSpace(folder) == "" {
		return "", false, ErrCaptureFolder
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return "", false, fmt.Errorf("the capture folder could not be prepared: %w", err)
	}
	slug := slugify(item.Title)
	candidates := []string{filepath.Join(folder, slug+".md")}
	for attempt := 2; attempt <= 100; attempt++ {
		candidates = append(candidates, filepath.Join(folder, fmt.Sprintf("%s-%d.md", slug, attempt)))
	}
	for _, candidate := range candidates {
		info, err := os.Lstat(candidate)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return "", false, err
		}
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		data, err := os.ReadFile(candidate)
		if err == nil && string(data) == text {
			return candidate, false, nil
		}
	}
	for _, candidate := range candidates {
		if _, err := os.Lstat(candidate); err == nil {
			continue
		}
		handle, err := os.OpenFile(candidate, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			continue
		}
		if _, err := handle.WriteString(text); err != nil {
			handle.Close()
			_ = os.Remove(candidate)
			return "", false, err
		}
		if err := handle.Sync(); err != nil {
			handle.Close()
			_ = os.Remove(candidate)
			return "", false, err
		}
		if err := handle.Close(); err != nil {
			_ = os.Remove(candidate)
			return "", false, err
		}
		return candidate, true, nil
	}
	return "", false, errors.New("could not choose a unique capture note name")
}

func restoreItem(ws *workspace.Workspace, previous capture.Item, record capture.RequestRecord, hadRecord bool) {
	for index := range ws.InboxItems {
		if ws.InboxItems[index].ID == previous.ID {
			ws.InboxItems[index] = previous
			break
		}
	}
	if previous.RequestID == "" {
		return
	}
	if hadRecord {
		ws.InboxRequests[previous.RequestID] = record
	} else {
		delete(ws.InboxRequests, previous.RequestID)
	}
}

func rollbackBoard(path, text string, revision safeio.Revision) error {
	_, err := safeio.Save(path, text, revision)
	return err
}

func locateInserted(boardText string, columnID int, taskText string) *int {
	first := strings.Split(strings.ReplaceAll(strings.ReplaceAll(taskText, "\r\n", "\n"), "\r", "\n"), "\n")[0]
	first = strings.TrimSpace(first)
	if len(first) >= 6 && (strings.HasPrefix(first, "- [") || strings.HasPrefix(first, "* [")) &&
		first[4] == ']' && (first[3] == ' ' || first[3] == 'x' || first[3] == 'X') &&
		(first[5] == ' ' || first[5] == '\t') {
		first = strings.TrimSpace(first[6:])
	}
	board := markdown.ParseBoard(boardText)
	for _, column := range board.Columns {
		if column.ID != columnID {
			continue
		}
		for _, item := range column.Cards {
			if strings.TrimSpace(item.Text) == first {
				id := item.ID
				return &id
			}
		}
	}
	return nil
}

func slugify(value string) string {
	var builder strings.Builder
	dash := false
	for _, r := range strings.ToLower(value) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			builder.WriteRune(r)
			dash = false
		} else if !dash && builder.Len() > 0 {
			builder.WriteRune('-')
			dash = true
		}
	}
	result := strings.Trim(builder.String(), "-")
	if len([]rune(result)) > 60 {
		result = string([]rune(result)[:60])
	}
	if result == "" {
		result = "card"
	}
	return result
}
