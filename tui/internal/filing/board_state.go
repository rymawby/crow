package filing

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"crow/tui/internal/handoff"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
	"crow/tui/internal/workspace"
)

// boardCardIdentityForPath mirrors the terminal UI's stable board card
// identity: a workspace membership ID when the board is a member, otherwise a
// canonical board path identity.
func boardCardIdentityForPath(ws *workspace.Workspace, path string) string {
	identity := boardIdentityPath(path)
	if ws != nil {
		for _, file := range ws.Files {
			if boardIdentityPath(file.Path) == identity {
				return file.ID
			}
		}
	}
	return "board:" + identity
}

func parseBoardAgentKey(key, cardID string) (int, bool) {
	prefix := cardID + "#"
	if !strings.HasPrefix(key, prefix) {
		return 0, false
	}
	itemID, err := strconv.Atoi(key[len(prefix):])
	if err != nil || itemID < 0 {
		return 0, false
	}
	return itemID, true
}

// boardAgentStateAt finds meaningful task-scoped agent state for one board
// position predicate. Empty target placeholders are not meaningful state.
func boardAgentStateAt(ws *workspace.Workspace, cardID string, match func(int) bool) (int, bool) {
	if ws == nil {
		return 0, false
	}
	for key, state := range ws.AgentState.Targets {
		if !targetStateHasData(state) {
			continue
		}
		if itemID, ok := parseBoardAgentKey(key, cardID); ok && match(itemID) {
			return itemID, true
		}
		if state.Draft != nil && state.Draft.CardID == cardID && state.Draft.BoardItemID != nil && match(*state.Draft.BoardItemID) {
			return *state.Draft.BoardItemID, true
		}
		for _, session := range state.Sessions {
			if session.CardID == cardID && session.BoardItemID != nil && match(*session.BoardItemID) {
				return *session.BoardItemID, true
			}
		}
	}
	return 0, false
}

func boardWorkspaceDraftAt(ws *workspace.Workspace, boardPath string, match func(int) bool) (int, bool) {
	if ws == nil {
		return 0, false
	}
	canonical := boardIdentityPath(boardPath)
	for _, draft := range ws.Drafts {
		if draft.TargetKind != "board" || boardIdentityPath(draft.TargetPath) != canonical {
			continue
		}
		// ItemID 0 predates exact board drafts and cannot be placed safely.
		if draft.ItemID <= 0 || match(draft.ItemID) {
			return draft.ItemID, true
		}
	}
	return 0, false
}

// boardCardPositions reports the source line positions that currently hold a
// task card. Task-scoped agent state keyed to any other line is orphaned: it
// cannot belong to a card that exists on this revision, so it must neither
// block a line shift nor be reassigned to a newly inserted card.
func boardCardPositions(board markdown.Board) map[int]bool {
	positions := map[int]bool{}
	for _, column := range board.Columns {
		for _, card := range column.Cards {
			positions[card.ID] = true
		}
	}
	return positions
}

// pruneOrphanedBoardTaskState removes task-scoped agent state and exact board
// drafts whose line positions no longer hold a card on the board. Workspace-
// level state for a board file itself (no BoardItemID) and note-keyed state are
// left unchanged. Legacy drafts without an exact positive item ID are kept so a
// later write can still fail closed.
func pruneOrphanedBoardTaskState(ws *workspace.Workspace, boardPath string, board markdown.Board) {
	if ws == nil {
		return
	}
	positions := boardCardPositions(board)
	cardID := boardCardIdentityForPath(ws, boardPath)
	for key, state := range ws.AgentState.Targets {
		if !targetStateHasData(state) {
			continue
		}
		relevant := false
		attached := false
		if itemID, ok := parseBoardAgentKey(key, cardID); ok {
			relevant = true
			if positions[itemID] {
				attached = true
			}
		}
		if state.Draft != nil && state.Draft.CardID == cardID && state.Draft.BoardItemID != nil {
			relevant = true
			if positions[*state.Draft.BoardItemID] {
				attached = true
			}
		}
		for _, session := range state.Sessions {
			if session.CardID == cardID && session.BoardItemID != nil {
				relevant = true
				if positions[*session.BoardItemID] {
					attached = true
				}
			}
		}
		if relevant && !attached {
			delete(ws.AgentState.Targets, key)
		}
	}
	canonical := boardIdentityPath(boardPath)
	kept := ws.Drafts[:0]
	for _, draft := range ws.Drafts {
		if draft.TargetKind == "board" && boardIdentityPath(draft.TargetPath) == canonical && draft.ItemID > 0 && !positions[draft.ItemID] {
			continue
		}
		kept = append(kept, draft)
	}
	ws.Drafts = kept
}

func boardShiftLocationLabel(board markdown.Board, itemID int) string {
	for _, column := range board.Columns {
		for _, card := range column.Cards {
			if card.ID == itemID {
				return fmt.Sprintf("card %q", card.Text)
			}
		}
	}
	for _, column := range board.Columns {
		if column.ID == itemID {
			return fmt.Sprintf("column %q", column.Title)
		}
	}
	return fmt.Sprintf("line position %d", itemID)
}

func boardShiftPrefix(role, boardPath string, board markdown.Board, itemID int) string {
	position := "later source"
	if role == "destination" {
		position = "destination"
	}
	return fmt.Sprintf("%s %s on %s", position, boardShiftLocationLabel(board, itemID), filepath.Base(boardPath))
}

func boardShiftAction(verb, role string) string {
	action := "clear or migrate it before moving this card"
	if role == "destination" {
		action = "clear it or choose another destination"
	}
	if verb == "transfer" {
		action = "clear it before transferring or choose another destination"
		if role != "destination" {
			action = "clear it before transferring"
		}
	}
	return action
}

func shiftedBoardStateError(verb, role, boardPath string, board markdown.Board, itemID int, kind string) error {
	description := "task-scoped agent state"
	switch kind {
	case "automation":
		description = "task-scoped automation history"
	case "draft":
		description = "a retained board draft"
	}
	return fmt.Errorf("the %s is blocked: %s has %s that would be renumbered by this %s; %s",
		verb, boardShiftPrefix(role, boardPath, board, itemID), description, verb, boardShiftAction(verb, role))
}

func shiftedBoardAutomationError(verb, role, boardPath string, board markdown.Board, itemID int, reason string) error {
	return fmt.Errorf("the %s is blocked: %s has %s that would be renumbered by this %s; %s",
		verb, boardShiftPrefix(role, boardPath, board, itemID), reason, verb, boardShiftAction(verb, role))
}

// checkShiftedBoardState blocks a board line insertion or removal whenever a
// shifted position carries task-scoped agent state or a retained board draft.
// Those keys are source line positions and are not migrated across transfers.
func checkShiftedBoardState(ws *workspace.Workspace, boardPath string, board markdown.Board, match func(int) bool, role, verb string) error {
	cardID := boardCardIdentityForPath(ws, boardPath)
	positions := boardCardPositions(board)
	if itemID, ok := boardAgentStateAt(ws, cardID, func(id int) bool {
		return positions[id] && match(id)
	}); ok {
		return shiftedBoardStateError(verb, role, boardPath, board, itemID, "agent")
	}
	if itemID, ok := boardWorkspaceDraftAt(ws, boardPath, func(id int) bool {
		return positions[id] && match(id)
	}); ok {
		return shiftedBoardStateError(verb, role, boardPath, board, itemID, "draft")
	}
	return nil
}

func remapInsertedLines(columnID, insertedLines int) func(int) (int, bool) {
	return func(id int) (int, bool) {
		if id <= columnID {
			return id, true
		}
		if insertedLines <= 0 {
			return 0, false
		}
		return id + insertedLines, true
	}
}

func remapRemovedLines(itemID, removedLines int) func(int) (int, bool) {
	return func(id int) (int, bool) {
		if id < itemID {
			return id, true
		}
		if removedLines <= 0 {
			return 0, false
		}
		if id >= itemID+removedLines {
			return id - removedLines, true
		}
		return 0, false
	}
}

type boardItemRef struct {
	path   string
	itemID int
}

func (r *boardItemRef) matchesKey(key string) bool {
	if r == nil {
		return false
	}
	path, itemID, ok := handoff.BoardLocation(key)
	if !ok {
		return false
	}
	return itemID == r.itemID && boardIdentityPath(path) == boardIdentityPath(r.path)
}

func automationKeysEquivalent(first, second string) bool {
	if first == second {
		return true
	}
	firstPath, firstID, firstOK := handoff.BoardLocation(first)
	secondPath, secondID, secondOK := handoff.BoardLocation(second)
	if !firstOK || !secondOK {
		return false
	}
	return firstID == secondID && boardIdentityPath(firstPath) == boardIdentityPath(secondPath)
}

func automationKeyMatchesItem(key, boardPath string, itemID int) bool {
	path, id, ok := handoff.BoardLocation(key)
	if !ok {
		return false
	}
	return id == itemID && boardIdentityPath(path) == boardIdentityPath(boardPath)
}

// validateBoardAutomationShift checks that every affected tracked automation
// run can move with its card. Completed history is remapped; active runs and
// unmappable positions block instead of being reassigned silently.
func validateBoardAutomationShift(ws *workspace.Workspace, boardPath string, board markdown.Board, remap func(int) (int, bool), skip *boardItemRef, role, verb string) error {
	if ws == nil {
		return nil
	}
	canonical := boardIdentityPath(boardPath)
	check := func(runActive bool, key string, skip bool) error {
		if skip {
			return nil
		}
		path, itemID, ok := handoff.BoardLocation(key)
		if !ok || boardIdentityPath(path) != canonical {
			return nil
		}
		newID, ok := remap(itemID)
		if !ok {
			return shiftedBoardAutomationError(verb, role, boardPath, board, itemID, "task-scoped automation history at a removed or unmappable position")
		}
		if newID == itemID {
			return nil
		}
		if runActive {
			return shiftedBoardAutomationError(verb, role, boardPath, board, itemID, "an active automation or T3 Code run")
		}
		return nil
	}
	for _, run := range ws.Automation.Runs {
		if err := check(run.Active(), run.CardKey, skip.matchesKey(run.CardKey)); err != nil {
			return err
		}
		if err := check(run.Active(), run.ColumnID, false); err != nil {
			return err
		}
	}
	return nil
}

// remapBoardAutomationRuns rewrites tracked automation run card and column keys
// after a board line insertion or removal. It validates all changes before
// mutating so a failed call leaves the run list untouched.
func remapBoardAutomationRuns(ws *workspace.Workspace, boardPath string, remap func(int) (int, bool), skip *boardItemRef) error {
	if ws == nil {
		return nil
	}
	canonical := boardIdentityPath(boardPath)
	type change struct {
		index    int
		cardKey  string
		columnID string
	}
	var changes []change
	remapKey := func(runActive bool, key string, skip bool) (string, error) {
		if skip {
			return key, nil
		}
		path, itemID, ok := handoff.BoardLocation(key)
		if !ok || boardIdentityPath(path) != canonical {
			return key, nil
		}
		newID, ok := remap(itemID)
		if !ok {
			return "", fmt.Errorf("task-scoped automation history at line %d on %s cannot be renumbered safely", itemID, filepath.Base(boardPath))
		}
		if newID == itemID {
			return key, nil
		}
		if runActive {
			return "", fmt.Errorf("an active automation or T3 Code run at line %d on %s blocks this change", itemID, filepath.Base(boardPath))
		}
		return handoff.BoardKey(path, newID), nil
	}
	for index := range ws.Automation.Runs {
		run := ws.Automation.Runs[index]
		newCardKey, err := remapKey(run.Active(), run.CardKey, skip.matchesKey(run.CardKey))
		if err != nil {
			return err
		}
		newColumnID, err := remapKey(run.Active(), run.ColumnID, false)
		if err != nil {
			return err
		}
		if newCardKey != run.CardKey || newColumnID != run.ColumnID {
			changes = append(changes, change{index: index, cardKey: newCardKey, columnID: newColumnID})
		}
	}
	for _, item := range changes {
		ws.Automation.Runs[item.index].CardKey = item.cardKey
		ws.Automation.Runs[item.index].ColumnID = item.columnID
	}
	return nil
}

func pendingTransferTouchingBoard(ws *workspace.Workspace, boardPath string) bool {
	if ws == nil {
		return false
	}
	canonical := boardIdentityPath(boardPath)
	for _, record := range ws.PendingBoardTransfers {
		if record.SourcePath != "" && boardIdentityPath(record.SourcePath) == canonical {
			return true
		}
		if record.DestinationPath != "" && boardIdentityPath(record.DestinationPath) == canonical {
			return true
		}
	}
	for _, item := range ws.InboxItems {
		if item.PendingTransfer != nil && boardIdentityPath(item.PendingTransfer.BoardPath) == canonical {
			return true
		}
	}
	return false
}

func checkPendingTransferForBoard(ws *workspace.Workspace, boardPath, verb string) error {
	if !pendingTransferTouchingBoard(ws, boardPath) {
		return nil
	}
	action := "moving cards"
	if verb == "transfer" {
		action = "transferring to this board"
	}
	return fmt.Errorf("the %s is blocked: another interrupted move or Inbox transfer involves %s; reconcile it before %s",
		verb, filepath.Base(boardPath), action)
}

func validateSelectedBoardState(ws *workspace.Workspace, record workspace.BoardTransfer, verb string) error {
	sourceCardID := boardCardIdentityForPath(ws, record.SourcePath)
	selectedKey := sourceCardID + "#" + strconv.Itoa(record.SourceItemID)
	direct := ws.AgentState.Targets[selectedKey]
	if targetStateHasData(direct) {
		if direct.Draft != nil {
			return fmt.Errorf("the %s is blocked: this card has an unsaved agent draft that cannot be migrated; save or discard it before moving the card", verb)
		}
		if record.Kind == BoardMoveKindInbox {
			return fmt.Errorf("the %s is blocked: this card has task-scoped agent state that cannot move to Inbox; clear it or move the card to another board first", verb)
		}
		if record.SourceAgentKey != selectedKey || record.DestinationAgentKey == "" {
			return fmt.Errorf("the %s is blocked: this card has task-scoped agent state that cannot be migrated safely; clear it before moving the card", verb)
		}
	} else if _, ok := boardAgentStateAt(ws, sourceCardID, func(id int) bool { return id == record.SourceItemID }); ok {
		return fmt.Errorf("the %s is blocked: this card has task-scoped agent state that cannot be migrated safely; clear it before moving the card", verb)
	}
	if _, ok := boardWorkspaceDraftAt(ws, record.SourcePath, func(id int) bool { return id == record.SourceItemID || id <= 0 }); ok {
		return fmt.Errorf("the %s is blocked: this card has a retained board edit draft; save or discard it before moving the card", verb)
	}
	sourceAutoKey := boardAutomationKey(record.SourcePath, record.SourceItemID)
	for _, run := range ws.Automation.Runs {
		if !automationKeyMatchesItem(run.CardKey, record.SourcePath, record.SourceItemID) &&
			!automationKeysEquivalent(run.CardKey, record.SourceAutomationKey) {
			continue
		}
		if run.Active() {
			return fmt.Errorf("the %s is blocked: this card has an active automation or T3 Code run; finish or clear it before moving the card", verb)
		}
		if record.Kind == BoardMoveKindInbox {
			return fmt.Errorf("the %s is blocked: this card has task-scoped automation history that cannot move to Inbox; clear it or move the card to another board first", verb)
		}
		if !automationKeysEquivalent(record.SourceAutomationKey, sourceAutoKey) ||
			record.DestinationAutomationKey == "" || automationKeysEquivalent(record.DestinationAutomationKey, record.SourceAutomationKey) {
			return fmt.Errorf("the %s is blocked: this card has task-scoped automation history that cannot be migrated safely; clear it before moving the card", verb)
		}
	}
	return nil
}

func selectedAutomationSkip(record workspace.BoardTransfer) *boardItemRef {
	if record.SourceAutomationKey == "" || !automationKeyMatchesItem(record.SourceAutomationKey, record.SourcePath, record.SourceItemID) {
		return nil
	}
	return &boardItemRef{path: record.SourcePath, itemID: record.SourceItemID}
}

// validateBoardMoveStateBeforeWrite blocks a board transfer before the journal
// or either file changes if selected or shifted task-scoped state cannot move
// with its card.
func validateBoardMoveStateBeforeWrite(ws *workspace.Workspace, record workspace.BoardTransfer, sourceBoard, destinationBoard markdown.Board) error {
	if err := validateSelectedBoardState(ws, record, "move"); err != nil {
		return err
	}
	if err := checkShiftedBoardState(ws, record.SourcePath, sourceBoard, func(id int) bool {
		return id > record.SourceItemID
	}, "source", "move"); err != nil {
		return err
	}
	if err := validateBoardAutomationShift(ws, record.SourcePath, sourceBoard, remapRemovedLines(record.SourceItemID, record.SourceRemovedLines), selectedAutomationSkip(record), "source", "move"); err != nil {
		return err
	}
	if record.Kind == BoardMoveKindBoard {
		if err := checkShiftedBoardState(ws, record.DestinationPath, destinationBoard, func(id int) bool {
			return id > record.DestinationColumnID
		}, "destination", "move"); err != nil {
			return err
		}
		if err := validateBoardAutomationShift(ws, record.DestinationPath, destinationBoard, remapInsertedLines(record.DestinationColumnID, record.DestinationInsertedLines), nil, "destination", "move"); err != nil {
			return err
		}
	}
	return nil
}

// validateInboxBoardInsertState applies the same destination shift guard to an
// Inbox Copy or Move into a board column.
func validateInboxBoardInsertState(ws *workspace.Workspace, boardPath string, board markdown.Board, column markdown.Column, insertedLines int) error {
	if err := checkShiftedBoardState(ws, boardPath, board, func(id int) bool {
		return id > column.ID
	}, "destination", "transfer"); err != nil {
		return err
	}
	return validateBoardAutomationShift(ws, boardPath, board, remapInsertedLines(column.ID, insertedLines), nil, "destination", "transfer")
}

func destinationBoardInsertedLines(record workspace.BoardTransfer, destinationText string) int {
	if record.DestinationInsertedLines > 0 {
		return record.DestinationInsertedLines
	}
	if block, err := markdown.TaskMarkdown(destinationText, record.DestinationItemID); err == nil {
		return markdown.LineCount(block)
	}
	return 0
}

// validateBoardTransferFinalState rechecks the exact state migration
// preconditions before a journal record is finalized or a source removal is
// performed. Recovery keeps ambiguous records instead of reassigning state to a
// different line position.
func validateBoardTransferFinalState(ws *workspace.Workspace, record workspace.BoardTransfer) error {
	if err := validateSelectedBoardState(ws, record, "move"); err != nil {
		return err
	}
	sourceSnapshot, err := safeio.Read(record.SourcePath)
	if err != nil {
		return fmt.Errorf("the source board is unavailable while checking task-scoped state: %w", err)
	}
	sourceBoard := markdown.ParseBoard(sourceSnapshot.Text)
	if err := checkShiftedBoardState(ws, record.SourcePath, sourceBoard, func(id int) bool {
		return id > record.SourceItemID
	}, "source", "move"); err != nil {
		return err
	}
	if err := validateBoardAutomationShift(ws, record.SourcePath, sourceBoard, remapRemovedLines(record.SourceItemID, record.SourceRemovedLines), selectedAutomationSkip(record), "source", "move"); err != nil {
		return err
	}
	if record.Kind != BoardMoveKindBoard {
		return nil
	}
	destinationSnapshot, err := safeio.Read(record.DestinationPath)
	if err != nil {
		return fmt.Errorf("the destination board is unavailable while checking task-scoped state: %w", err)
	}
	destinationBoard := markdown.ParseBoard(destinationSnapshot.Text)
	destinationCardID := boardCardIdentityForPath(ws, record.DestinationPath)
	destinationPositions := boardCardPositions(destinationBoard)
	if itemID, ok := boardAgentStateAt(ws, destinationCardID, func(id int) bool {
		return destinationPositions[id] && id > record.DestinationColumnID
	}); ok {
		return shiftedBoardStateError("move", "destination", record.DestinationPath, destinationBoard, itemID, "agent")
	}
	if itemID, ok := boardWorkspaceDraftAt(ws, record.DestinationPath, func(id int) bool {
		return destinationPositions[id] && id > record.DestinationColumnID
	}); ok {
		return shiftedBoardStateError("move", "destination", record.DestinationPath, destinationBoard, itemID, "draft")
	}
	if !record.DestinationStateMigrated {
		if err := validateBoardAutomationShift(ws, record.DestinationPath, destinationBoard,
			remapInsertedLines(record.DestinationColumnID, destinationBoardInsertedLines(record, destinationSnapshot.Text)),
			nil, "destination", "move"); err != nil {
			return err
		}
	}
	return nil
}

// applyDestinationBoardShiftState remaps completed destination automation
// history after the destination board write commits. It must run before the
// destination hook creates new runs for the inserted card.
func applyDestinationBoardShiftState(ws *workspace.Workspace, record workspace.BoardTransfer) error {
	if record.Kind != BoardMoveKindBoard || record.DestinationPath == "" {
		return nil
	}
	snapshot, err := safeio.Read(record.DestinationPath)
	if err != nil {
		return fmt.Errorf("the destination board is unavailable while moving task-scoped automation state: %w", err)
	}
	board := markdown.ParseBoard(snapshot.Text)
	inserted := destinationBoardInsertedLines(record, snapshot.Text)
	remap := remapInsertedLines(record.DestinationColumnID, inserted)
	if err := validateBoardAutomationShift(ws, record.DestinationPath, board, remap, nil, "destination", "move"); err != nil {
		return err
	}
	return remapBoardAutomationRuns(ws, record.DestinationPath, remap, nil)
}
