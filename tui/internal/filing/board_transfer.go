package filing

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"crow/tui/internal/agents"
	"crow/tui/internal/capture"
	"crow/tui/internal/handoff"
	"crow/tui/internal/linkage"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
	"crow/tui/internal/workspace"
)

const (
	BoardMoveKindInbox = "inbox"
	BoardMoveKindBoard = "board"
)

// BoardMoveState carries plain task-scoped identities that survive a
// board-to-board move. Linked-note tasks leave these empty and keep their note
// identity untouched.
type BoardMoveState struct {
	SourceAgentKey           string
	DestinationAgentKey      string
	DestinationAgentCardID   string
	SourceAutomationKey      string
	DestinationAutomationKey string
}

type BoardMoveRequest struct {
	SourcePath             string
	SourceRevision         safeio.Revision
	SourceItemID           int
	DestinationPath        string
	DestinationRevision    safeio.Revision
	DestinationColumnIndex int
	InboxOrigin            string
	State                  BoardMoveState
	Now                    time.Time
}

type BoardMoveResult struct {
	TransferID                   string
	Kind                         string
	SourcePath                   string
	SourceItemID                 int
	SourceColumnID               int
	SourceColumnTitle            string
	SourceCardText               string
	SourceReviewedRevision       string
	SourceRemovedRevision        string
	DestinationPath              string
	DestinationColumnID          int
	DestinationColumnTitle       string
	DestinationColumnOccurrence  int
	DestinationItemID            int
	DestinationReviewedRevision  string
	DestinationCommittedRevision string
	InboxItem                    *capture.Item
	Recovered                    bool
	Incomplete                   bool
	SourceRemoved                bool
	DestinationCommitted         bool
	Warning                      string
}

type BoardMoveHooks struct {
	Destination   func(BoardMoveResult) error
	SourceRemoved func(BoardMoveResult) error
}

type BoardMoveOutcome struct {
	Result  BoardMoveResult
	Err     error
	Cleared bool
}

func boardMoveRevision(text string) string {
	sum := sha256.Sum256([]byte(text))
	return safeio.Revision(sum).String()
}

func boardAutomationKey(path string, itemID int) string {
	return handoff.BoardKey(boardIdentityPath(path), itemID)
}

func resultFromBoardTransfer(record workspace.BoardTransfer) BoardMoveResult {
	return BoardMoveResult{
		TransferID:                  record.ID,
		Kind:                        record.Kind,
		SourcePath:                  record.SourcePath,
		SourceItemID:                record.SourceItemID,
		SourceColumnID:              record.SourceColumnID,
		SourceColumnTitle:           record.SourceColumnTitle,
		SourceCardText:              record.SourceCardText,
		SourceReviewedRevision:      record.SourceReviewedRevision,
		DestinationPath:             record.DestinationPath,
		DestinationColumnID:         record.DestinationColumnID,
		DestinationColumnTitle:      record.DestinationColumnTitle,
		DestinationColumnOccurrence: record.DestinationColumnOccurrence,
		DestinationItemID:           record.DestinationItemID,
		DestinationReviewedRevision: record.DestinationReviewedRevision,
		InboxItem:                   record.InboxItem,
	}
}

func appendBoardMoveWarning(current string, err error) string {
	if err == nil {
		return current
	}
	if strings.TrimSpace(current) == "" {
		return err.Error()
	}
	return current + " · " + err.Error()
}

func reloadFilingWorkspace(ws *workspace.Workspace, workspacePath string) error {
	loaded, err := workspace.Load(workspacePath)
	if err != nil {
		return err
	}
	*ws = *loaded
	return nil
}

func invokeBoardMoveHook(hook func(BoardMoveResult) error, result *BoardMoveResult, ws *workspace.Workspace, workspacePath string) {
	if hook == nil {
		return
	}
	if err := hook(*result); err != nil {
		result.Warning = appendBoardMoveWarning(result.Warning, err)
	}
	if err := reloadFilingWorkspace(ws, workspacePath); err != nil {
		result.Warning = appendBoardMoveWarning(result.Warning, fmt.Errorf("workspace reload failed: %w", err))
	}
}

func clearPreparedBoardTransfer(ws *workspace.Workspace, workspacePath, id string) error {
	ws.RemoveBoardTransfer(id)
	if err := ws.Save(workspacePath); err != nil {
		_ = reloadFilingWorkspace(ws, workspacePath)
		return err
	}
	return nil
}

func boardGuardError(guard Guard, paths ...string) error {
	if guard == nil {
		return nil
	}
	for _, path := range paths {
		if path == "" {
			continue
		}
		if err := guard(path); err != nil {
			return fmt.Errorf("the transfer is blocked: %w", err)
		}
	}
	return nil
}

func finalizeBoardTransfer(ws *workspace.Workspace, workspacePath string, record workspace.BoardTransfer) error {
	if err := reloadFilingWorkspace(ws, workspacePath); err != nil {
		return err
	}
	if _, ok := ws.BoardTransfer(record.ID); !ok {
		return nil
	}
	if err := validateBoardTransferFinalState(ws, record); err != nil {
		return fmt.Errorf("the move record was kept for review: %w", err)
	}
	if record.Kind == BoardMoveKindBoard && !record.DestinationStateMigrated {
		if err := applyDestinationBoardShiftState(ws, record); err != nil {
			_ = reloadFilingWorkspace(ws, workspacePath)
			return fmt.Errorf("the move record was kept for review: %w", err)
		}
		record.DestinationStateMigrated = true
	}
	ws.RemoveBoardTransfer(record.ID)
	if err := migrateBoardTransferState(ws, record); err != nil {
		_ = reloadFilingWorkspace(ws, workspacePath)
		return fmt.Errorf("the move record was kept for review: %w", err)
	}
	if err := remapBoardAutomationRuns(ws, record.SourcePath, remapRemovedLines(record.SourceItemID, record.SourceRemovedLines), nil); err != nil {
		_ = reloadFilingWorkspace(ws, workspacePath)
		return fmt.Errorf("the move record was kept for review: %w", err)
	}
	if err := ws.Save(workspacePath); err != nil {
		_ = reloadFilingWorkspace(ws, workspacePath)
		return err
	}
	return nil
}

func targetStateHasData(state *agents.TargetState) bool {
	if state == nil {
		return false
	}
	return state.Draft != nil || len(state.Joins.Items) > 0 || len(state.Sessions) > 0 || state.T3Restore != nil || state.ActiveSessionID != ""
}

func intPointer(value int) *int {
	copied := value
	return &copied
}

func migrateBoardTransferState(ws *workspace.Workspace, record workspace.BoardTransfer) error {
	if record.SourceAgentKey != "" && record.DestinationAgentKey != "" && record.SourceAgentKey != record.DestinationAgentKey {
		if ws.AgentState.Targets == nil {
			ws.AgentState.Targets = map[string]*agents.TargetState{}
		}
		if state, ok := ws.AgentState.Targets[record.SourceAgentKey]; ok && state != nil {
			if state.Draft != nil {
				return errors.New("this card has an unsaved agent draft that cannot be migrated")
			}
			if existing, exists := ws.AgentState.Targets[record.DestinationAgentKey]; exists && existing != nil && targetStateHasData(existing) {
				return errors.New("the destination has conflicting task-scoped agent state; the move record was kept for review")
			}
			for index := range state.Sessions {
				state.Sessions[index].CardID = record.DestinationAgentCardID
				state.Sessions[index].BoardItemID = intPointer(record.DestinationItemID)
			}
			ws.AgentState.Targets[record.DestinationAgentKey] = state
			delete(ws.AgentState.Targets, record.SourceAgentKey)
		}
	} else if record.Kind == BoardMoveKindInbox && record.SourceAgentKey != "" {
		if state, ok := ws.AgentState.Targets[record.SourceAgentKey]; ok {
			if targetStateHasData(state) {
				return errors.New("this card has task-scoped agent state that cannot move to Inbox")
			}
			delete(ws.AgentState.Targets, record.SourceAgentKey)
		}
	}
	if record.Kind == BoardMoveKindInbox {
		for _, run := range ws.Automation.Runs {
			if automationKeyMatchesItem(run.CardKey, record.SourcePath, record.SourceItemID) ||
				(record.SourceAutomationKey != "" && automationKeysEquivalent(run.CardKey, record.SourceAutomationKey)) {
				return errors.New("this card has task-scoped automation history that cannot move to Inbox")
			}
		}
		return nil
	}
	if record.SourceAutomationKey != "" && record.DestinationAutomationKey != "" && !automationKeysEquivalent(record.SourceAutomationKey, record.DestinationAutomationKey) {
		for _, run := range ws.Automation.Runs {
			if automationKeysEquivalent(run.CardKey, record.SourceAutomationKey) && run.Active() {
				return errors.New("an active automation or T3 Code run prevents migrating this card")
			}
		}
		columnID := handoff.BoardKey(boardIdentityPath(record.DestinationPath), record.DestinationColumnID)
		for index := range ws.Automation.Runs {
			run := &ws.Automation.Runs[index]
			if !automationKeysEquivalent(run.CardKey, record.SourceAutomationKey) || run.Active() {
				continue
			}
			run.CardKey = record.DestinationAutomationKey
			run.ColumnID = columnID
			if run.IsManual() {
				run.CardTitle = record.SourceCardText
				run.CardRevision = record.DestinationPlannedRevision
			}
		}
	}
	return nil
}

// MoveBoardCard moves one task block from a standalone board to Inbox or to
// another board column. It journals exact source/destination revisions and
// hashes before the first write, checks locks immediately before each write,
// revalidates both files before source removal, never rolls back an externally
// changed file, and invokes hooks only at durable commit boundaries.
func MoveBoardCard(ws *workspace.Workspace, workspacePath string, request BoardMoveRequest, guard Guard, hooks BoardMoveHooks) (BoardMoveResult, error) {
	now := request.Now
	if now.IsZero() {
		now = time.Now()
	}
	sourcePath, err := canonicalBoardPath(request.SourcePath)
	if err != nil {
		return BoardMoveResult{}, err
	}
	sourceSnapshot, err := safeio.Read(sourcePath)
	if err != nil {
		return BoardMoveResult{}, fmt.Errorf("the source board could not be read: %w", err)
	}
	if sourceSnapshot.Revision != request.SourceRevision {
		return BoardMoveResult{}, errors.New("the source board changed on disk; nothing was moved")
	}
	if !markdown.IsKanbanBoard(sourceSnapshot.Text) {
		return BoardMoveResult{}, errors.New("the source file lacks an Obsidian Kanban board marker")
	}
	sourceBoard := markdown.ParseBoard(sourceSnapshot.Text)
	sourceColumn := markdown.Column{}
	sourceItem := markdown.Item{}
	found := false
	for _, column := range sourceBoard.Columns {
		for _, item := range column.Cards {
			if item.ID == request.SourceItemID {
				sourceColumn = column
				sourceItem = item
				found = true
				break
			}
		}
		if found {
			break
		}
	}
	if !found {
		return BoardMoveResult{}, markdown.ErrInvalidTarget
	}
	block, err := markdown.TaskMarkdown(sourceSnapshot.Text, request.SourceItemID)
	if err != nil {
		return BoardMoveResult{}, err
	}
	sourceRemovedText, err := markdown.RemoveTask(sourceSnapshot.Text, request.SourceItemID)
	if err != nil {
		return BoardMoveResult{}, err
	}
	record := workspace.BoardTransfer{
		ID:                       capture.NewID(),
		SourcePath:               sourcePath,
		SourceColumnID:           sourceColumn.ID,
		SourceColumnTitle:        sourceColumn.Title,
		SourceItemID:             request.SourceItemID,
		SourceCardText:           sourceItem.Text,
		SourceReviewedRevision:   sourceSnapshot.Revision.String(),
		SourcePlannedRevision:    boardMoveRevision(sourceRemovedText),
		SourceTaskHash:           boardMoveRevision(block),
		SourceRemovedLines:       markdown.LineCount(sourceSnapshot.Text) - markdown.LineCount(sourceRemovedText),
		SourceAgentKey:           request.State.SourceAgentKey,
		SourceAutomationKey:      request.State.SourceAutomationKey,
		DestinationAgentKey:      request.State.DestinationAgentKey,
		DestinationAgentCardID:   request.State.DestinationAgentCardID,
		DestinationAutomationKey: request.State.DestinationAutomationKey,
		CreatedAt:                linkage.Time{Time: now.UTC()},
	}
	if record.SourceAutomationKey == "" {
		record.SourceAutomationKey = boardAutomationKey(sourcePath, sourceItem.ID)
	}
	var plannedDestinationText string
	var destinationBoard markdown.Board
	if strings.TrimSpace(request.DestinationPath) == "" {
		source, parseErr := capture.ParseTaskBlock(block)
		if parseErr != nil {
			return BoardMoveResult{}, fmt.Errorf("the board task could not be converted for Inbox: %w", parseErr)
		}
		origin := strings.TrimSpace(request.InboxOrigin)
		if origin == "" {
			origin = "Board"
		}
		item := capture.Item{
			ID:                 capture.NewID(),
			Title:              source.DisplayTitle(),
			Origin:             origin,
			Body:               source.DisplayBody(),
			CapturedAt:         linkage.Time{Time: now.UTC()},
			ReferenceAvailable: true,
			TaskSource:         &source,
		}
		record.Kind = BoardMoveKindInbox
		record.InboxItem = &item
	} else {
		destinationPath, pathErr := canonicalBoardPath(request.DestinationPath)
		if pathErr != nil {
			return BoardMoveResult{}, pathErr
		}
		if boardIdentityPath(destinationPath) == boardIdentityPath(sourcePath) {
			return BoardMoveResult{}, errors.New("choose a different board for Move to board; same-board column moves are unchanged")
		}
		destinationSnapshot, readErr := safeio.Read(destinationPath)
		if readErr != nil {
			return BoardMoveResult{}, fmt.Errorf("the destination board could not be read: %w", readErr)
		}
		if destinationSnapshot.Revision != request.DestinationRevision {
			return BoardMoveResult{}, errors.New("the destination board changed on disk; nothing was moved")
		}
		if !markdown.IsKanbanBoard(destinationSnapshot.Text) {
			return BoardMoveResult{}, errors.New("the destination lacks an Obsidian Kanban board marker")
		}
		destinationBoard = markdown.ParseBoard(destinationSnapshot.Text)
		if request.DestinationColumnIndex < 0 || request.DestinationColumnIndex >= len(destinationBoard.Columns) {
			return BoardMoveResult{}, ErrInvalidColumn
		}
		column := destinationBoard.Columns[request.DestinationColumnIndex]
		updated, insertErr := markdown.InsertTaskBlock(destinationSnapshot.Text, column.ID, block)
		if insertErr != nil {
			return BoardMoveResult{}, fmt.Errorf("the card could not be inserted: %w", insertErr)
		}
		destinationItemID := column.ID + 1
		insertedBoard := markdown.ParseBoard(updated)
		inserted := false
		for _, candidateColumn := range insertedBoard.Columns {
			for _, candidate := range candidateColumn.Cards {
				if candidate.ID == destinationItemID && candidate.Text == sourceItem.Text {
					inserted = true
				}
			}
		}
		if !inserted {
			return BoardMoveResult{}, errors.New("the card could not be placed at the top of the chosen column")
		}
		insertedBlock, blockErr := markdown.TaskMarkdown(updated, destinationItemID)
		if blockErr != nil {
			return BoardMoveResult{}, blockErr
		}
		record.Kind = BoardMoveKindBoard
		record.DestinationPath = destinationPath
		record.DestinationColumnID = column.ID
		record.DestinationColumnTitle = column.Title
		record.DestinationColumnOccurrence = columnOccurrence(destinationBoard, request.DestinationColumnIndex)
		record.DestinationItemID = destinationItemID
		record.DestinationReviewedRevision = destinationSnapshot.Revision.String()
		record.DestinationPlannedRevision = boardMoveRevision(updated)
		record.DestinationTaskHash = boardMoveRevision(insertedBlock)
		record.DestinationInsertedLines = markdown.LineCount(updated) - markdown.LineCount(destinationSnapshot.Text)
		if record.DestinationAutomationKey == "" {
			record.DestinationAutomationKey = boardAutomationKey(destinationPath, destinationItemID)
		}
		plannedDestinationText = updated
	}
	if err := checkPendingTransferForBoard(ws, sourcePath, "move"); err != nil {
		return BoardMoveResult{}, err
	}
	if record.Kind == BoardMoveKindBoard {
		if err := checkPendingTransferForBoard(ws, record.DestinationPath, "move"); err != nil {
			return BoardMoveResult{}, err
		}
	}
	if err := validateBoardMoveStateBeforeWrite(ws, record, sourceBoard, destinationBoard); err != nil {
		return BoardMoveResult{}, err
	}
	pruneOrphanedBoardTaskState(ws, sourcePath, sourceBoard)
	if record.Kind == BoardMoveKindBoard {
		pruneOrphanedBoardTaskState(ws, record.DestinationPath, destinationBoard)
	}
	ws.AddBoardTransfer(record)
	if err := ws.Save(workspacePath); err != nil {
		ws.RemoveBoardTransfer(record.ID)
		return BoardMoveResult{}, fmt.Errorf("the move could not be prepared: %w", err)
	}
	result := resultFromBoardTransfer(record)
	if record.Kind == BoardMoveKindInbox {
		return finishInboxBoardMove(ws, workspacePath, record, result, guard, hooks, now)
	}
	return finishBoardMove(ws, workspacePath, record, result, plannedDestinationText, guard, hooks, now)
}

func validateSourceIntact(record workspace.BoardTransfer) (safeio.Snapshot, string, error) {
	snapshot, err := safeio.Read(record.SourcePath)
	if err != nil {
		return safeio.Snapshot{}, "", fmt.Errorf("the source board is unavailable: %w", err)
	}
	if snapshot.Revision.String() != record.SourceReviewedRevision {
		return safeio.Snapshot{}, "", errors.New("the source board changed on disk")
	}
	block, err := markdown.TaskMarkdown(snapshot.Text, record.SourceItemID)
	if err != nil || boardMoveRevision(block) != record.SourceTaskHash {
		return safeio.Snapshot{}, "", errors.New("the source task no longer matches the recorded position and block")
	}
	removed, err := markdown.RemoveTask(snapshot.Text, record.SourceItemID)
	if err != nil || boardMoveRevision(removed) != record.SourcePlannedRevision {
		return safeio.Snapshot{}, "", errors.New("the source board does not match the recorded planned removal")
	}
	return snapshot, removed, nil
}

func validateDestinationReviewed(record workspace.BoardTransfer) (safeio.Snapshot, error) {
	snapshot, err := safeio.Read(record.DestinationPath)
	if err != nil {
		return safeio.Snapshot{}, fmt.Errorf("the destination board is unavailable: %w", err)
	}
	if snapshot.Revision.String() != record.DestinationReviewedRevision {
		return safeio.Snapshot{}, errors.New("the destination board changed on disk")
	}
	return snapshot, nil
}

func validateDestinationCommitted(record workspace.BoardTransfer) (safeio.Snapshot, error) {
	snapshot, err := safeio.Read(record.DestinationPath)
	if err != nil {
		return safeio.Snapshot{}, fmt.Errorf("the destination board is unavailable: %w", err)
	}
	if snapshot.Revision.String() != record.DestinationPlannedRevision {
		return safeio.Snapshot{}, errors.New("the destination board changed after its recorded write")
	}
	block, err := markdown.TaskMarkdown(snapshot.Text, record.DestinationItemID)
	if err != nil || boardMoveRevision(block) != record.DestinationTaskHash {
		return safeio.Snapshot{}, errors.New("the destination task identity does not match the recorded block")
	}
	return snapshot, nil
}

func finishBoardMove(ws *workspace.Workspace, workspacePath string, record workspace.BoardTransfer, result BoardMoveResult, plannedDestinationText string, guard Guard, hooks BoardMoveHooks, now time.Time) (BoardMoveResult, error) {
	sourceSnapshot, removedText, err := validateSourceIntact(record)
	if err != nil {
		clearErr := clearPreparedBoardTransfer(ws, workspacePath, record.ID)
		if clearErr != nil {
			return result, fmt.Errorf("%v; the move journal could not be cleared: %w", err, clearErr)
		}
		return result, fmt.Errorf("%v; nothing was moved", err)
	}
	destinationSnapshot, err := validateDestinationReviewed(record)
	if err != nil {
		clearErr := clearPreparedBoardTransfer(ws, workspacePath, record.ID)
		if clearErr != nil {
			return result, fmt.Errorf("%v; the move journal could not be cleared: %w", err, clearErr)
		}
		return result, fmt.Errorf("%v; nothing was moved", err)
	}
	if err := boardGuardError(guard, record.SourcePath, record.DestinationPath); err != nil {
		clearErr := clearPreparedBoardTransfer(ws, workspacePath, record.ID)
		if clearErr != nil {
			return result, fmt.Errorf("%w; the move journal could not be cleared: %v", err, clearErr)
		}
		return result, fmt.Errorf("%w; nothing was moved", err)
	}
	writtenDest, err := safeio.Save(record.DestinationPath, plannedDestinationText, destinationSnapshot.Revision)
	if err != nil {
		clearErr := clearPreparedBoardTransfer(ws, workspacePath, record.ID)
		if clearErr != nil {
			return result, fmt.Errorf("the destination board could not be saved: %v; the move journal remains: %w", err, clearErr)
		}
		if errors.Is(err, safeio.ErrChanged) {
			return result, fmt.Errorf("the destination board changed on disk; nothing was moved: %w", err)
		}
		return result, fmt.Errorf("the destination board could not be saved; nothing was moved: %w", err)
	}
	result.DestinationCommitted = true
	result.DestinationCommittedRevision = writtenDest.Revision.String()
	if record.Kind == BoardMoveKindBoard && !record.DestinationStateMigrated {
		if err := applyDestinationBoardShiftState(ws, record); err != nil {
			result.Incomplete = true
			return result, fmt.Errorf("incomplete move: the destination received the card, but task-scoped automation state could not be shifted safely (%v); the move record was kept for review", err)
		}
		record.DestinationStateMigrated = true
		ws.SetBoardTransfer(record)
		if err := ws.Save(workspacePath); err != nil {
			_ = reloadFilingWorkspace(ws, workspacePath)
			result.Incomplete = true
			return result, fmt.Errorf("incomplete move: the destination received the card, but its shifted task-scoped state could not be recorded (%v); retry will finish without duplicating the card", err)
		}
	}
	invokeBoardMoveHook(hooks.Destination, &result, ws, workspacePath)

	// Revalidate both locations and locks immediately before the destructive
	// source removal. A failure here leaves the destination committed and the
	// source intact with the journal kept as an incomplete move.
	if sourceSnapshot, removedText, err = validateSourceIntact(record); err != nil {
		result.Incomplete = true
		return result, fmt.Errorf("incomplete move: the destination received the card, but the source changed before removal; the move record was kept for review and neither file was overwritten: %w", err)
	}
	if _, err = validateDestinationCommitted(record); err != nil {
		result.Incomplete = true
		return result, fmt.Errorf("incomplete move: the destination received the card, but the destination changed before source removal; the move record was kept for review: %w", err)
	}
	if err = boardGuardError(guard, record.SourcePath, record.DestinationPath); err != nil {
		result.Incomplete = true
		return result, fmt.Errorf("incomplete move: the destination received the card, but source removal is blocked (%v); retry after the block clears: the move record was kept", err)
	}
	if err = validateBoardTransferFinalState(ws, record); err != nil {
		result.Incomplete = true
		return result, fmt.Errorf("incomplete move: the destination received the card, but task-scoped state cannot be preserved safely (%v); the move record was kept for review", err)
	}
	writtenSource, err := safeio.Save(record.SourcePath, removedText, sourceSnapshot.Revision)
	if err != nil {
		result.Incomplete = true
		if errors.Is(err, safeio.ErrChanged) {
			return result, fmt.Errorf("incomplete move: the destination received the card, but the source changed before removal; the move record was kept for review: %w", err)
		}
		return result, fmt.Errorf("incomplete move: the destination received the card, but the source board could not be updated (%v); retry will finish without duplicating the destination: the move record was kept", err)
	}
	result.SourceRemoved = true
	result.SourceRemovedRevision = writtenSource.Revision.String()
	if err := finalizeBoardTransfer(ws, workspacePath, record); err != nil {
		result.Incomplete = true
		return result, fmt.Errorf("incomplete move: both boards were updated, but the completion record could not be saved; retry will finish without writing a duplicate: %w", err)
	}
	invokeBoardMoveHook(hooks.SourceRemoved, &result, ws, workspacePath)
	return result, nil
}

func finishInboxBoardMove(ws *workspace.Workspace, workspacePath string, record workspace.BoardTransfer, result BoardMoveResult, guard Guard, hooks BoardMoveHooks, now time.Time) (BoardMoveResult, error) {
	sourceSnapshot, removedText, err := validateSourceIntact(record)
	if err != nil {
		clearErr := clearPreparedBoardTransfer(ws, workspacePath, record.ID)
		if clearErr != nil {
			return result, fmt.Errorf("%v; the move journal could not be cleared: %w", err, clearErr)
		}
		return result, fmt.Errorf("%v; nothing was moved", err)
	}
	if err := boardGuardError(guard, record.SourcePath); err != nil {
		clearErr := clearPreparedBoardTransfer(ws, workspacePath, record.ID)
		if clearErr != nil {
			return result, fmt.Errorf("%w; the move journal could not be cleared: %v", err, clearErr)
		}
		return result, fmt.Errorf("%w; nothing was moved", err)
	}
	if record.InboxItem == nil {
		_ = clearPreparedBoardTransfer(ws, workspacePath, record.ID)
		return result, errors.New("the Inbox capture plan is missing; nothing was moved")
	}
	ws.AddInboxItem(*record.InboxItem)
	committed := record
	committed.InboxCommitted = true
	ws.SetBoardTransfer(committed)
	if err := ws.Save(workspacePath); err != nil {
		_ = reloadFilingWorkspace(ws, workspacePath)
		return result, fmt.Errorf("the Inbox capture could not be saved; the source board was kept: %w", err)
	}
	record = committed
	result.InboxItem = record.InboxItem
	result.DestinationCommitted = true
	invokeBoardMoveHook(hooks.Destination, &result, ws, workspacePath)

	if sourceSnapshot, removedText, err = validateSourceIntact(record); err != nil {
		result.Incomplete = true
		return result, fmt.Errorf("incomplete move: the card was added to Inbox, but the source changed before removal; the move record was kept for review and neither file was overwritten: %w", err)
	}
	if err = boardGuardError(guard, record.SourcePath); err != nil {
		result.Incomplete = true
		return result, fmt.Errorf("incomplete move: the card was added to Inbox, but source removal is blocked (%v); retry after the block clears: the move record was kept", err)
	}
	if err = validateBoardTransferFinalState(ws, record); err != nil {
		result.Incomplete = true
		return result, fmt.Errorf("incomplete move: the card was added to Inbox, but task-scoped state cannot be preserved safely (%v); the move record was kept for review", err)
	}
	writtenSource, err := safeio.Save(record.SourcePath, removedText, sourceSnapshot.Revision)
	if err != nil {
		result.Incomplete = true
		if errors.Is(err, safeio.ErrChanged) {
			return result, fmt.Errorf("incomplete move: the card was added to Inbox, but the source changed before removal; the move record was kept for review: %w", err)
		}
		return result, fmt.Errorf("incomplete move: the card was added to Inbox, but the source board could not be updated (%v); retry will finish without duplicating the capture: the move record was kept", err)
	}
	result.SourceRemoved = true
	result.SourceRemovedRevision = writtenSource.Revision.String()
	if err := finalizeBoardTransfer(ws, workspacePath, record); err != nil {
		result.Incomplete = true
		return result, fmt.Errorf("incomplete move: the card was added to Inbox and removed from the board, but the completion record could not be saved; retry will finish without writing a duplicate: %w", err)
	}
	invokeBoardMoveHook(hooks.SourceRemoved, &result, ws, workspacePath)
	return result, nil
}

// ReconcileBoardTransfers resolves journaled moves. A non-empty sourcePath
// limits reconciliation to records for that board. Uncommitted records clear
// without board writes; committed destinations complete missing source
// removals; ambiguous revisions keep the record and require explicit review.
func ReconcileBoardTransfers(ws *workspace.Workspace, workspacePath, sourcePath string, guard Guard, hooks BoardMoveHooks, now time.Time) []BoardMoveOutcome {
	if now.IsZero() {
		now = time.Now()
	}
	filter := ""
	if strings.TrimSpace(sourcePath) != "" {
		if canonical, err := canonicalBoardPath(sourcePath); err == nil {
			filter = boardIdentityPath(canonical)
		} else {
			filter = boardIdentityPath(sourcePath)
		}
	}
	initial := ws.BoardTransfers()
	var ids []string
	for _, record := range initial {
		if filter != "" && boardIdentityPath(record.SourcePath) != filter {
			continue
		}
		ids = append(ids, record.ID)
	}
	var outcomes []BoardMoveOutcome
	for _, id := range ids {
		if err := reloadFilingWorkspace(ws, workspacePath); err != nil {
			outcomes = append(outcomes, BoardMoveOutcome{Err: err})
			continue
		}
		record, ok := ws.BoardTransfer(id)
		if !ok {
			continue
		}
		outcomes = append(outcomes, reconcileBoardTransfer(ws, workspacePath, record, guard, hooks, now))
	}
	return outcomes
}

func inboxItemMatchesPlan(current, planned capture.Item) bool {
	if current.ID != planned.ID || current.Title != planned.Title || current.Body != planned.Body ||
		current.Origin != planned.Origin || current.SourceURL != planned.SourceURL || current.RawLink != planned.RawLink ||
		current.NotePath != planned.NotePath || current.ReferenceAvailable != planned.ReferenceAvailable ||
		current.IsFiled() || len(current.Attachments) != len(planned.Attachments) {
		return false
	}
	if (current.TaskSource == nil) != (planned.TaskSource == nil) {
		return false
	}
	if planned.TaskSource != nil {
		currentText, errCurrent := current.TaskSource.Markdown()
		plannedText, errPlanned := planned.TaskSource.Markdown()
		if errCurrent != nil || errPlanned != nil || currentText != plannedText {
			return false
		}
	}
	return true
}

func reconcileBoardTransfer(ws *workspace.Workspace, workspacePath string, record workspace.BoardTransfer, guard Guard, hooks BoardMoveHooks, now time.Time) BoardMoveOutcome {
	result := resultFromBoardTransfer(record)
	base := func() BoardMoveOutcome {
		return BoardMoveOutcome{Result: result}
	}
	// Source status: intact (exact reviewed revision and block identity),
	// removed (exact planned revision), or ambiguous/unavailable.
	sourceSnapshot, err := safeio.Read(record.SourcePath)
	if err != nil {
		result.Incomplete = true
		outcome := base()
		outcome.Result = result
		outcome.Err = fmt.Errorf("incomplete move needs review: the source board is unavailable; the move record was kept: %w", err)
		return outcome
	}
	sourceState := "ambiguous"
	switch sourceSnapshot.Revision.String() {
	case record.SourceReviewedRevision:
		block, blockErr := markdown.TaskMarkdown(sourceSnapshot.Text, record.SourceItemID)
		if blockErr != nil || boardMoveRevision(block) != record.SourceTaskHash {
			break
		}
		removed, removeErr := markdown.RemoveTask(sourceSnapshot.Text, record.SourceItemID)
		if removeErr != nil || boardMoveRevision(removed) != record.SourcePlannedRevision {
			break
		}
		sourceState = "intact"
	case record.SourcePlannedRevision:
		sourceState = "removed"
	}
	// Destination status.
	destinationState := "ambiguous"
	var destinationDetail string
	if record.Kind == BoardMoveKindInbox {
		if record.InboxItem == nil {
			destinationDetail = "the Inbox capture plan is missing"
		} else {
			item, exists := ws.InboxItem(record.InboxItem.ID)
			switch {
			case record.InboxCommitted && !exists:
				destinationDetail = "the committed Inbox capture is no longer present"
			case record.InboxCommitted && !inboxItemMatchesPlan(item, *record.InboxItem):
				destinationDetail = "the committed Inbox capture changed after the interrupted move"
			case record.InboxCommitted:
				destinationState = "committed"
				result.InboxItem = record.InboxItem
			case exists:
				destinationDetail = "an Inbox capture with the recorded identity exists without a committed marker"
			default:
				destinationState = "uncommitted"
			}
		}
	} else {
		destSnapshot, readErr := safeio.Read(record.DestinationPath)
		if readErr != nil {
			destinationDetail = "the destination board is unavailable: " + readErr.Error()
		} else {
			switch destSnapshot.Revision.String() {
			case record.DestinationReviewedRevision:
				destinationState = "uncommitted"
			case record.DestinationPlannedRevision:
				block, blockErr := markdown.TaskMarkdown(destSnapshot.Text, record.DestinationItemID)
				if blockErr == nil && boardMoveRevision(block) == record.DestinationTaskHash {
					destinationState = "committed"
					result.DestinationCommittedRevision = destSnapshot.Revision.String()
				} else {
					destinationDetail = "the destination task identity does not match the recorded block"
				}
			default:
				destinationDetail = "the destination board changed after the interrupted move"
			}
		}
	}
	if sourceState == "ambiguous" || destinationState == "ambiguous" {
		result.Incomplete = true
		outcome := base()
		outcome.Result = result
		if destinationDetail == "" {
			destinationDetail = "the source board changed after the interrupted move or its recorded task identity no longer resolves"
		}
		outcome.Err = fmt.Errorf("incomplete move needs review: %s; the move record was kept and neither file was overwritten", destinationDetail)
		return outcome
	}
	if destinationState == "uncommitted" && sourceState == "intact" {
		if err := clearPreparedBoardTransfer(ws, workspacePath, record.ID); err != nil {
			outcome := base()
			outcome.Result = result
			outcome.Err = fmt.Errorf("the uncommitted move record could not be cleared: %w", err)
			return outcome
		}
		return BoardMoveOutcome{Result: result, Cleared: true}
	}
	if destinationState == "uncommitted" && sourceState == "removed" {
		result.Incomplete = true
		outcome := base()
		outcome.Result = result
		outcome.Err = errors.New("incomplete move needs review: the source task was removed but no destination commit was recorded; the move record was kept for explicit review")
		return outcome
	}
	// Destination committed; continue or finalize source removal.
	result.DestinationCommitted = true
	if record.Kind == BoardMoveKindBoard && !record.DestinationStateMigrated {
		if err := applyDestinationBoardShiftState(ws, record); err != nil {
			result.Incomplete = true
			outcome := base()
			outcome.Result = result
			outcome.Err = fmt.Errorf("incomplete move needs review: %w; the move record was kept for explicit review", err)
			return outcome
		}
		record.DestinationStateMigrated = true
		ws.SetBoardTransfer(record)
		if err := ws.Save(workspacePath); err != nil {
			_ = reloadFilingWorkspace(ws, workspacePath)
			result.Incomplete = true
			outcome := base()
			outcome.Result = result
			outcome.Err = fmt.Errorf("incomplete move: the destination was already written, but its shifted task-scoped state could not be recorded (%v); retry will finish without duplicating the card", err)
			return outcome
		}
	}
	if validateErr := validateBoardTransferFinalState(ws, record); validateErr != nil {
		result.Incomplete = true
		outcome := base()
		outcome.Result = result
		outcome.Err = fmt.Errorf("incomplete move needs review: %w; the move record was kept and neither file was overwritten", validateErr)
		return outcome
	}
	invokeBoardMoveHook(hooks.Destination, &result, ws, workspacePath)
	if sourceState == "intact" {
		// Revalidate exact source and destination after any hook work.
		if _, removed, validateErr := validateSourceIntact(record); validateErr != nil {
			result.Incomplete = true
			outcome := base()
			outcome.Result = result
			outcome.Err = fmt.Errorf("incomplete move needs review: %w; the move record was kept and neither file was overwritten", validateErr)
			return outcome
		} else {
			if record.Kind == BoardMoveKindBoard {
				if _, destErr := validateDestinationCommitted(record); destErr != nil {
					result.Incomplete = true
					outcome := base()
					outcome.Result = result
					outcome.Err = fmt.Errorf("incomplete move needs review: %w; the move record was kept", destErr)
					return outcome
				}
				if guardErr := boardGuardError(guard, record.SourcePath, record.DestinationPath); guardErr != nil {
					result.Incomplete = true
					outcome := base()
					outcome.Result = result
					outcome.Err = fmt.Errorf("incomplete move: source removal is blocked (%v); retry after the block clears: the move record was kept", guardErr)
					return outcome
				}
			} else if guardErr := boardGuardError(guard, record.SourcePath); guardErr != nil {
				result.Incomplete = true
				outcome := base()
				outcome.Result = result
				outcome.Err = fmt.Errorf("incomplete move: source removal is blocked (%v); retry after the block clears: the move record was kept", guardErr)
				return outcome
			}
			if validateErr := validateBoardTransferFinalState(ws, record); validateErr != nil {
				result.Incomplete = true
				outcome := base()
				outcome.Result = result
				outcome.Err = fmt.Errorf("incomplete move needs review: %w; the move record was kept and neither file was overwritten", validateErr)
				return outcome
			}
			// Re-read source right before the destructive write.
			freshSource, readErr := safeio.Read(record.SourcePath)
			if readErr != nil || freshSource.Revision != sourceSnapshot.Revision {
				result.Incomplete = true
				outcome := base()
				outcome.Result = result
				outcome.Err = errors.New("incomplete move needs review: the source board changed before removal; the move record was kept and neither file was overwritten")
				return outcome
			}
			writtenSource, saveErr := safeio.Save(record.SourcePath, removed, freshSource.Revision)
			if saveErr != nil {
				result.Incomplete = true
				outcome := base()
				outcome.Result = result
				if errors.Is(saveErr, safeio.ErrChanged) {
					outcome.Err = fmt.Errorf("incomplete move needs review: the source board changed before removal; the move record was kept: %w", saveErr)
				} else {
					outcome.Err = fmt.Errorf("incomplete move: the source board could not be updated (%v); retry will finish without duplicating the destination: the move record was kept", saveErr)
				}
				return outcome
			}
			result.SourceRemoved = true
			result.SourceRemovedRevision = writtenSource.Revision.String()
		}
	} else {
		result.SourceRemoved = true
	}
	if err := finalizeBoardTransfer(ws, workspacePath, record); err != nil {
		result.Incomplete = true
		outcome := base()
		outcome.Result = result
		outcome.Err = fmt.Errorf("incomplete move: the move files are complete, but its completion record could not be saved; retry will finish without writing a duplicate: %w", err)
		return outcome
	}
	result.Recovered = true
	outcome := BoardMoveOutcome{Result: result}
	invokeBoardMoveHook(hooks.SourceRemoved, &result, ws, workspacePath)
	outcome.Result = result
	return outcome
}
