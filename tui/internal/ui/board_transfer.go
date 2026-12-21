package ui

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/agents"
	"crow/tui/internal/automation"
	"crow/tui/internal/display"
	"crow/tui/internal/filing"
	"crow/tui/internal/handoff"
	"crow/tui/internal/host"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
	"crow/tui/internal/workspace"
)

type boardTransferState struct {
	kind             string
	sourcePath       string
	sourceRevision   safeio.Revision
	sourceItemID     int
	sourceCardText   string
	moveState        filing.BoardMoveState
	boards           []inboxBoardCandidate
	boardPath        string
	boardTitle       string
	reviewedRevision safeio.Revision
	board            markdown.Board
	columns          []inboxColumnCandidate
}

func (m *Model) agentTargetHasData(target agents.Target) bool {
	if m.ws == nil {
		return false
	}
	if m.ws.AgentState.Draft(target) != nil {
		return true
	}
	if len(m.ws.AgentState.Joins(target).Items) > 0 {
		return true
	}
	if len(m.ws.AgentState.Sessions(target)) > 0 {
		return true
	}
	return m.ws.AgentState.HasRestore(target)
}

func (m *Model) runtimeBoardItem(runtime *agentRuntime, cardID, boardPath string) (int, string, bool) {
	if runtime == nil {
		return 0, "", false
	}
	target := runtime.spec.Target
	if target.CardID == cardID && target.ItemID != nil {
		return *target.ItemID, runtime.spec.Title, true
	}
	if strings.TrimSpace(boardPath) != "" && strings.TrimSpace(runtime.spec.Path) != "" &&
		samePathish(runtime.spec.Path, boardPath) && runtime.spec.BoardItemID > 0 {
		return runtime.spec.BoardItemID, runtime.spec.Title, true
	}
	return 0, "", false
}

// boardRuntimeConflict blocks a transfer that would renumber a card with a
// live in-memory agent process. The process target carries the old line id, so
// preserving it is not safe across a board line insertion or removal.
func (m *Model) boardRuntimeConflict(cardID, boardPath string, match func(int) bool) error {
	seen := map[*agentRuntime]bool{}
	check := func(runtime *agentRuntime) error {
		if runtime == nil || seen[runtime] {
			return nil
		}
		seen[runtime] = true
		itemID, title, ok := m.runtimeBoardItem(runtime, cardID, boardPath)
		if !ok || !match(itemID) {
			return nil
		}
		if strings.TrimSpace(title) == "" {
			title = "This card"
		}
		return fmt.Errorf("card “%s” on %s has an active agent process; stop or close it before moving",
			display.SanitizeLine(title), display.SanitizeLine(titleFor(boardPath)))
	}
	if err := check(m.agent); err != nil {
		return err
	}
	for _, runtime := range m.agentRuntimes {
		if err := check(runtime); err != nil {
			return err
		}
	}
	return nil
}

func (m *Model) boardMoveGuard() filing.Guard {
	return func(path string) error { return m.checkWriteLock(path) }
}

func (m *Model) boardMoveHooks() filing.BoardMoveHooks {
	return filing.BoardMoveHooks{
		Destination:   m.boardMoveDestinationCommitted,
		SourceRemoved: m.boardMoveSourceRemoved,
	}
}

func (m *Model) boardAutomationEnabled() bool {
	ws, err := workspace.Load(m.workspacePath)
	if err != nil {
		return false
	}
	return ws.Automation.Acknowledgment.Enabled
}

func (m *Model) dispatchBoardMoveEvent(event automation.Event, revision string) error {
	if !m.boardAutomationEnabled() {
		return nil
	}
	h, err := m.automationHost()
	if err != nil {
		return err
	}
	outcome, err := h.DispatchCommitted(event, revision)
	if err != nil {
		return err
	}
	if outcome.Warning != "" {
		return errors.New(outcome.Warning)
	}
	return nil
}

func (m *Model) boardMoveDestinationCommitted(result filing.BoardMoveResult) error {
	var event automation.Event
	if result.Kind == filing.BoardMoveKindInbox {
		if result.InboxItem == nil {
			return nil
		}
		event = host.CaptureEvent(*result.InboxItem)
	} else {
		cardBody := result.SourceCardText
		if text, ok := boardItemTextAtPath(result.DestinationPath, result.DestinationItemID); ok {
			cardBody = text
		}
		occurrence, occurrences := boardColumnPositionAtPath(result.DestinationPath, result.DestinationColumnID, result.DestinationColumnTitle)
		event = automation.Event{
			Kind:             automation.EventAdded,
			CardKey:          handoff.BoardKey(result.DestinationPath, result.DestinationItemID),
			ColumnID:         "board:" + result.DestinationPath + "#" + strconv.Itoa(result.DestinationColumnID),
			ColumnName:       result.DestinationColumnTitle,
			ColumnOccurrence: occurrence, ColumnOccurrences: occurrences,
			Title:      result.SourceCardText,
			SourcePath: result.DestinationPath, CardText: cardBody,
		}
	}
	return m.dispatchBoardMoveEvent(event, "boardmove:"+result.TransferID+":destination")
}

func (m *Model) boardMoveSourceRemoved(result filing.BoardMoveResult) error {
	cardBody := result.SourceCardText
	if text, ok := boardItemTextAtPath(result.SourcePath, result.SourceItemID); ok {
		cardBody = text
	}
	occurrence, occurrences := boardColumnPositionAtPath(result.SourcePath, result.SourceColumnID, result.SourceColumnTitle)
	event := automation.Event{
		Kind:             automation.EventRemoved,
		CardKey:          handoff.BoardKey(result.SourcePath, result.SourceItemID),
		ColumnID:         "board:" + result.SourcePath + "#" + strconv.Itoa(result.SourceColumnID),
		ColumnName:       result.SourceColumnTitle,
		ColumnOccurrence: occurrence, ColumnOccurrences: occurrences,
		Title:      result.SourceCardText,
		SourcePath: result.SourcePath, CardText: cardBody,
	}
	return m.dispatchBoardMoveEvent(event, "boardmove:"+result.TransferID+":source")
}

func (m *Model) boardMovePreflight(kind string, item markdown.Item) (filing.BoardMoveState, error) {
	state := filing.BoardMoveState{
		SourceAutomationKey: handoff.BoardKey(m.board.path, item.ID),
	}
	if err := m.boardRuntimeConflict(m.boardCardIdentityForPath(m.board.path), m.board.path, func(id int) bool {
		return id > item.ID
	}); err != nil {
		return state, err
	}
	hasRuns := false
	for _, run := range m.ws.Automation.Runs {
		if run.CardKey != state.SourceAutomationKey {
			continue
		}
		hasRuns = true
		if run.Active() {
			return state, errors.New("an automation or T3 Code run is in progress; movement is blocked")
		}
	}
	if kind == filing.BoardMoveKindInbox && hasRuns {
		return state, errors.New("this card has task-scoped automation history that cannot move to Inbox; clear it or move the card to another board first")
	}
	if _, linked := m.linkedNoteForTask(item.Text); linked {
		// A linked-note task keeps note session state under the note identity.
		return state, nil
	}
	target := m.agentTargetForBoardItem(item)
	state.SourceAgentKey = target.Key()
	for _, runtime := range m.agentRuntimes {
		if runtime != nil && runtime.spec.Target.Key() == target.Key() {
			return state, errors.New("this card has an active agent process; stop or close it before moving the card")
		}
	}
	if m.agent != nil && m.agent.spec.Target.Key() == target.Key() {
		return state, errors.New("this card has an active agent process; stop or close it before moving the card")
	}
	if m.ws.AgentState.Draft(target) != nil {
		return state, errors.New("this card has an unsaved agent draft; save or discard it before moving the card")
	}
	if kind == filing.BoardMoveKindInbox && (len(m.ws.AgentState.Joins(target).Items) > 0 ||
		len(m.ws.AgentState.Sessions(target)) > 0 || m.ws.AgentState.HasRestore(target)) {
		return state, errors.New("this card has task-scoped agent state (joins or sessions) that cannot move to Inbox; clear it or move the card to another board first")
	}
	return state, nil
}

func (m *Model) prepareBoardMoveDestinationState(state *boardTransferState, column inboxColumnCandidate) (filing.BoardMoveState, error) {
	move := state.moveState
	newItemID := column.ColumnID + 1
	destinationPath := state.boardPath
	move.DestinationAutomationKey = handoff.BoardKey(destinationPath, newItemID)
	for _, run := range m.ws.Automation.Runs {
		if run.CardKey == move.DestinationAutomationKey {
			return move, errors.New("the destination has task-scoped automation state at the target position; choose another column or clear it first")
		}
	}
	cardID := m.boardCardIdentityForPath(destinationPath)
	destinationTarget := agents.Target{CardID: cardID, ItemID: &newItemID}
	if boardItemAt(state.board, newItemID) != nil && m.agentTargetHasData(destinationTarget) {
		return move, errors.New("the destination has conflicting task-scoped agent state at the target position; clear it before retrying")
	}
	if err := m.boardRuntimeConflict(cardID, destinationPath, func(id int) bool {
		return id > column.ColumnID
	}); err != nil {
		return move, err
	}
	if move.SourceAgentKey != "" {
		move.DestinationAgentKey = destinationTarget.Key()
		move.DestinationAgentCardID = cardID
	}
	return move, nil
}

func (m *Model) beginBoardTransfer(kind string) {
	if m.screen != ScreenBoard || m.board == nil {
		m.setMessage("Open a board card before moving it.", true)
		return
	}
	if m.reconcileBoardMovesForSource(m.board.path) {
		return
	}
	item := m.selectedBoardItem()
	if item == nil {
		m.setMessage("No board card is selected.", true)
		return
	}
	sourcePath := m.board.path
	if err := m.checkWriteLock(sourcePath); err != nil {
		m.setMessage("Move blocked: "+display.SanitizeLine(err.Error())+". Nothing was moved.", true)
		return
	}
	snapshot, err := safeio.Read(sourcePath)
	if err != nil {
		m.setMessage("The source board is unavailable; nothing was moved: "+display.SanitizeLine(err.Error()), true)
		return
	}
	if snapshot.Revision != m.board.snapshot.Revision {
		m.setMessage("The source board changed on disk; nothing was moved. Press r to reload and try again.", true)
		return
	}
	freshBoard := markdown.ParseBoard(snapshot.Text)
	if freshItem := boardItemAt(freshBoard, item.ID); freshItem == nil || freshItem.Text != item.Text {
		m.setMessage("The selected board card changed on disk; nothing was moved. Press r to reload and try again.", true)
		return
	}
	if m.blockMoveForActiveRun() {
		return
	}
	moveState, err := m.boardMovePreflight(kind, *item)
	if err != nil {
		m.setMessage("Move blocked: "+display.SanitizeLine(err.Error()), true)
		return
	}
	if kind == filing.BoardMoveKindInbox {
		m.commitBoardMove(kind, sourcePath, snapshot.Revision, item.ID, "", safeio.Revision{}, -1, moveState)
		return
	}
	boards := m.transferBoards(sourcePath)
	if len(boards) == 0 {
		m.setMessage("No other Kanban boards are available for Move to board. Open Obsidian board (Ctrl+P) first, then choose Move to board again.", true)
		return
	}
	state := &boardTransferState{
		kind:           kind,
		sourcePath:     sourcePath,
		sourceRevision: snapshot.Revision,
		sourceItemID:   item.ID,
		sourceCardText: item.Text,
		moveState:      moveState,
		boards:         boards,
	}
	m.boardTransfer = state
	items := make([]leaderItem, 0, len(boards))
	for index, candidate := range boards {
		number := index + 1
		label := fmt.Sprintf("%d  %s · %s", number, display.SanitizeLine(candidate.Title), candidate.Group)
		if !candidate.Available {
			label += " · unavailable"
			if candidate.Reason != "" {
				label += " (" + display.SanitizeLine(candidate.Reason) + ")"
			}
		}
		items = append(items, leaderItem{
			key: strconv.Itoa(number), label: label,
			action: fmt.Sprintf("board-transfer-board:%d", index),
		})
	}
	m.leader = &leaderMenu{
		target: m.leaderTarget(),
		pages: []leaderPage{{
			path: "Space", label: "Move to board",
			items: paginateNumberedLeader(items, "More boards"),
		}},
	}
	m.mode = ModeLeader
}

func boardItemAt(board markdown.Board, itemID int) *markdown.Item {
	for _, column := range board.Columns {
		for _, card := range column.Cards {
			if card.ID == itemID {
				found := card
				return &found
			}
		}
	}
	return nil
}

func (m *Model) selectBoardTransferBoard(index int, path, key string) tea.Cmd {
	state := m.boardTransfer
	if state == nil || index < 0 || index >= len(state.boards) {
		return nil
	}
	previous := state.boards[index]
	candidate := m.inspectInboxBoard(previous.Path, previous.Title, previous.Group)
	state.boards[index] = candidate
	if !candidate.Available {
		m.setMessage("Board “"+display.SanitizeLine(candidate.Title)+"” cannot receive a transfer: "+display.SanitizeLine(candidate.Reason)+". Choose another destination or use Open Obsidian board (Ctrl+P).", true)
		return nil
	}
	if samePathish(candidate.Path, state.sourcePath) {
		m.setMessage("Choose a different board for Move to board; same-board column moves stay in Space m.", true)
		return nil
	}
	if len(candidate.Board.Columns) == 0 {
		m.setMessage("Board “"+display.SanitizeLine(candidate.Title)+"” has no columns. Add a column or choose another destination; Open Obsidian board (Ctrl+P) opens boards.", true)
		return nil
	}
	counts := map[string]int{}
	for _, column := range candidate.Board.Columns {
		counts[column.Title]++
	}
	running := map[string]int{}
	columns := make([]inboxColumnCandidate, 0, len(candidate.Board.Columns))
	for columnIndex, column := range candidate.Board.Columns {
		running[column.Title]++
		columns = append(columns, inboxColumnCandidate{
			Index:      columnIndex,
			ID:         column.ID,
			ColumnID:   column.ID,
			Title:      column.Title,
			Occurrence: running[column.Title],
			Total:      counts[column.Title],
			CardCount:  len(column.Cards),
		})
	}
	state.boardPath = candidate.Path
	state.boardTitle = candidate.Title
	state.reviewedRevision = candidate.Snapshot.Revision
	state.board = candidate.Board
	state.columns = columns
	items := make([]leaderItem, 0, len(columns))
	for columnIndex, column := range columns {
		number := columnIndex + 1
		title := display.SanitizeLine(column.Title)
		if column.Total > 1 {
			title += fmt.Sprintf(" · %d", column.Occurrence)
		}
		label := fmt.Sprintf("%d  %s (%d)", number, title, column.CardCount)
		items = append(items, leaderItem{
			key: strconv.Itoa(number), label: label,
			action: fmt.Sprintf("board-transfer-column:%d", columnIndex),
		})
	}
	m.leader.pages = append(m.leader.pages, leaderPage{
		path: path + " " + key, label: "Choose column",
		items: paginateNumberedLeader(items, "More columns"),
	})
	return nil
}

func (m *Model) selectBoardTransferColumn(index int) tea.Cmd {
	state := m.boardTransfer
	if state == nil || index < 0 || index >= len(state.columns) {
		return nil
	}
	column := state.columns[index]
	copyState := *state
	moveState, err := m.prepareBoardMoveDestinationState(&copyState, column)
	if err != nil {
		m.closeLeader()
		m.setMessage("Move blocked: "+display.SanitizeLine(err.Error()), true)
		return nil
	}
	m.boardTransfer = nil
	m.closeLeader()
	if m.blockMoveForActiveRun() {
		return nil
	}
	m.commitBoardMove(filing.BoardMoveKindBoard, copyState.sourcePath, copyState.sourceRevision, copyState.sourceItemID,
		copyState.boardPath, copyState.reviewedRevision, column.Index, moveState)
	return nil
}

func (m *Model) commitBoardMove(kind, sourcePath string, sourceRevision safeio.Revision, sourceItemID int, destinationPath string, destinationRevision safeio.Revision, columnIndex int, state filing.BoardMoveState) {
	preferredCol, preferredRow := 0, 0
	if m.board != nil {
		preferredCol, preferredRow = m.board.selection.Col, m.board.selection.Row
	}
	request := filing.BoardMoveRequest{
		SourcePath:             sourcePath,
		SourceRevision:         sourceRevision,
		SourceItemID:           sourceItemID,
		DestinationPath:        destinationPath,
		DestinationRevision:    destinationRevision,
		DestinationColumnIndex: columnIndex,
		InboxOrigin:            "Board",
		State:                  state,
		Now:                    m.now(),
	}
	result, err := filing.MoveBoardCard(m.ws, m.workspacePath, request, m.boardMoveGuard(), m.boardMoveHooks())
	m.reloadWorkspaceFromDisk()
	m.recordBoardMoveObservations(result)
	if m.board != nil && samePathish(m.board.path, sourcePath) {
		_ = m.reloadBoardSnapshot(sourcePath)
		m.focusValidBoardCard(preferredCol, preferredRow)
	}
	if err != nil {
		m.setMessage(boardMoveErrorText(err, result), true)
		return
	}
	message := describeCompletedBoardMove(result)
	if result.Warning != "" {
		message = display.SanitizeLine(result.Warning) + " · " + message
	}
	m.setMessage(message, result.Warning != "")
}

func boardMoveErrorText(err error, result filing.BoardMoveResult) string {
	raw := display.SanitizeLine(err.Error())
	lower := strings.ToLower(err.Error())
	if result.Incomplete || strings.Contains(lower, "incomplete move") {
		if strings.HasPrefix(lower, "incomplete move") && len(raw) > 0 {
			return strings.ToUpper(raw[:1]) + raw[1:]
		}
		return "Incomplete move: " + raw
	}
	switch {
	case strings.Contains(lower, "changed on disk") || strings.Contains(lower, "changed after") || strings.Contains(lower, "changed before"):
		return "Board changed on disk; nothing was moved. Choose the destination again or reload and retry."
	case strings.Contains(lower, "locked") || strings.Contains(lower, "blocked"):
		return "Move blocked: " + raw + ". Nothing was moved."
	case strings.Contains(lower, "marker"):
		return "Board is no longer a marked Kanban board; nothing was moved. Choose the destination again or use Open Board."
	case strings.Contains(lower, "unavailable") || strings.Contains(lower, "inaccessible") || strings.Contains(lower, "could not be read") || strings.Contains(lower, "no such file"):
		return "Board is missing or inaccessible; nothing was moved. Choose the destination again or use Open Board."
	case strings.Contains(lower, "same-board") || strings.Contains(lower, "different board"):
		return raw
	default:
		return "Could not move: " + raw + ". Nothing was moved."
	}
}

func describeCompletedBoardMove(result filing.BoardMoveResult) string {
	title := strings.TrimSpace(result.SourceCardText)
	if result.InboxItem != nil && strings.TrimSpace(result.InboxItem.Title) != "" {
		title = result.InboxItem.Title
	}
	if title == "" {
		title = "card"
	}
	if result.Kind == filing.BoardMoveKindInbox {
		if result.Recovered {
			return "Recovered the move of “" + display.SanitizeLine(title) + "” to Inbox; no duplicate capture was written."
		}
		return "Moved “" + display.SanitizeLine(title) + "” to Inbox and removed it from " + display.SanitizeLine(titleFor(result.SourcePath)) + ". Linked notes were kept."
	}
	destination := titleFor(result.DestinationPath) + " · " + result.DestinationColumnTitle
	if result.Recovered {
		return "Recovered the move of “" + display.SanitizeLine(title) + "” to " + display.SanitizeLine(destination) + "; no duplicate card was written."
	}
	return "Moved “" + display.SanitizeLine(title) + "” to " + display.SanitizeLine(destination) + ". Linked notes were kept."
}

func (m *Model) focusValidBoardCard(preferredCol, preferredRow int) {
	if m.board == nil {
		return
	}
	columns := m.boardColumns()
	if len(columns) == 0 {
		m.board.selection = position{}
		return
	}
	col := clamp(preferredCol, 0, len(columns)-1)
	if len(columns[col]) > 0 {
		row := clamp(preferredRow, 0, len(columns[col])-1)
		m.board.selection = position{Col: col, Row: row}
	} else {
		found := -1
		for offset := 1; offset < len(columns); offset++ {
			if right := col + offset; right < len(columns) && len(columns[right]) > 0 {
				found = right
				break
			}
			if left := col - offset; left >= 0 && len(columns[left]) > 0 {
				found = left
				break
			}
		}
		if found >= 0 {
			m.board.selection = position{Col: found, Row: 0}
		} else {
			m.board.selection = position{Col: col, Row: 0}
		}
	}
	m.board.activeColumn = m.board.selection.Col
	m.adjustBoardColumns()
}

func (m *Model) recordBoardMoveObservations(result filing.BoardMoveResult) {
	if m.observer == nil {
		return
	}
	record := func(path string) {
		if strings.TrimSpace(path) == "" {
			return
		}
		snapshot, err := safeio.Read(path)
		if err != nil || !markdown.IsKanbanBoard(snapshot.Text) {
			return
		}
		m.observer.RecordBoard(host.ObservationBoardTarget(path, snapshot.Text, snapshot.Revision.String()))
	}
	if result.DestinationCommitted && result.DestinationPath != "" {
		record(result.DestinationPath)
	}
	if result.SourceRemoved && result.SourcePath != "" {
		record(result.SourcePath)
	}
}

func (m *Model) reconcileBoardMovesForSource(sourcePath string) bool {
	if m.ws == nil || len(m.ws.PendingBoardTransfers) == 0 {
		return false
	}
	outcomes := filing.ReconcileBoardTransfers(m.ws, m.workspacePath, sourcePath, m.boardMoveGuard(), m.boardMoveHooks(), m.now())
	if len(outcomes) == 0 {
		return false
	}
	m.reloadWorkspaceFromDisk()
	if m.board != nil && samePathish(m.board.path, sourcePath) {
		preferredCol, preferredRow := m.board.selection.Col, m.board.selection.Row
		if err := m.reloadBoardSnapshot(sourcePath); err == nil {
			m.focusValidBoardCard(preferredCol, preferredRow)
		}
	}
	var messages []string
	isError := false
	handled := false
	for _, outcome := range outcomes {
		if outcome.Cleared {
			continue
		}
		handled = true
		if outcome.Err != nil {
			messages = append(messages, boardMoveOutcomeError(outcome.Err))
			isError = true
			continue
		}
		if outcome.Result.Recovered {
			messages = append(messages, describeCompletedBoardMove(outcome.Result))
		}
	}
	if !handled {
		return false
	}
	if len(messages) > 0 {
		m.setMessage(strings.Join(messages, " · "), isError)
	}
	return true
}

func boardMoveOutcomeError(err error) string {
	raw := display.SanitizeLine(err.Error())
	if strings.HasPrefix(strings.ToLower(raw), "incomplete move") && len(raw) > 0 {
		return strings.ToUpper(raw[:1]) + raw[1:]
	}
	return raw
}

func (m *Model) reconcileBoardMovesOnStartup() {
	if len(m.ws.PendingBoardTransfers) == 0 {
		return
	}
	var preferredCol, preferredRow int
	if m.board != nil {
		preferredCol, preferredRow = m.board.selection.Col, m.board.selection.Row
	}
	outcomes := filing.ReconcileBoardTransfers(m.ws, m.workspacePath, "", m.boardMoveGuard(), m.boardMoveHooks(), m.now())
	if len(outcomes) == 0 {
		return
	}
	m.reloadWorkspaceFromDisk()
	if m.board != nil && strings.TrimSpace(m.board.path) != "" {
		path := m.board.path
		if err := m.reloadBoardSnapshot(path); err == nil {
			m.focusValidBoardCard(preferredCol, preferredRow)
		}
	}
	var messages []string
	isError := false
	for _, outcome := range outcomes {
		switch {
		case outcome.Err != nil:
			messages = append(messages, boardMoveOutcomeError(outcome.Err))
			isError = true
		case outcome.Cleared:
			messages = append(messages, "Cleared an interrupted move that had not written either file.")
		case outcome.Result.Recovered:
			messages = append(messages, describeCompletedBoardMove(outcome.Result))
		}
	}
	if len(messages) > 0 {
		m.setMessage(strings.Join(messages, " · "), isError)
	}
}
