package ui

import (
	"errors"
	"path/filepath"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/display"
	"crow/tui/internal/locks"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
	"crow/tui/internal/vaults"
	"crow/tui/internal/workspace"
)

func (m *Model) activeFilter() string {
	if m.screen == ScreenBoard && m.board != nil {
		return m.board.filter
	}
	return m.filter
}

func (m *Model) setActiveFilter(value string) {
	if m.screen == ScreenBoard && m.board != nil {
		m.board.filter = value
		return
	}
	m.filter = value
}

func (m *Model) openBoard(path string, record bool) error {
	path, err := canonicalPath(path)
	if err != nil {
		return err
	}
	snapshot, err := safeio.Read(path)
	if err != nil {
		return err
	}
	if !markdown.IsKanbanBoard(snapshot.Text) {
		return errors.New("that file does not contain the Obsidian Kanban marker")
	}
	authorizedVault := false
	if vault, ok := vaults.EnclosingVault(path); ok && !m.hasVault(vault) {
		m.ws.AddVault(newID(), vault)
		authorizedVault = true
	}
	if record {
		m.rememberDestination()
		m.ws.RecordOpenBoard(path, titleFor(path))
		m.ws.CurrentBoardPath = path
	}
	m.ws.RecordRecentBoard(path, titleFor(path))
	if record {
		if !m.saveWorkspace() {
			return errors.New("the board could not be recorded in the workspace")
		}
	} else {
		_ = m.ws.Save(m.workspacePath)
	}
	if m.screen != ScreenBoard {
		m.boardReturn = m.screen
	}
	parsed := markdown.ParseBoard(snapshot.Text)
	m.board = &boardState{
		path:         path,
		title:        titleFor(path),
		snapshot:     snapshot,
		board:        parsed,
		activeColumn: -1,
	}
	m.setActiveBoardSource(path, snapshot, parsed)
	m.screen = ScreenBoard
	m.mode = ModeNormal
	m.detail = nil
	m.board.selection = firstBoardPosition(m.board.board)
	m.board.colStart = 0
	m.board.scroll = nil
	m.setMessage("Opened board "+display.SanitizeLine(filepath.Base(path))+". Esc returns to "+m.boardReturnLabel()+".", false)
	if authorizedVault {
		m.setMessage("Opened board "+display.SanitizeLine(filepath.Base(path))+" and connected its enclosing vault.", false)
		m.refresh()
	}
	m.adjustBoardColumns()
	return nil
}

// closeOpenBoard removes a board from the open list without deleting it. If it
// was the current board, switch to the last remaining open board or the
// workspace.
func (m *Model) closeOpenBoard(path string) {
	wasCurrent := m.screen == ScreenBoard && m.board != nil && samePathish(m.board.path, path)
	if !m.ws.RemoveOpenBoard(path) {
		m.setMessage("That board is no longer in the open list.", false)
		return
	}
	if !m.saveWorkspace() {
		return
	}
	if wasCurrent {
		if remaining := len(m.ws.OpenBoards); remaining > 0 {
			if err := m.openBoard(m.ws.OpenBoards[remaining-1].Path, true); err == nil {
				m.setMessage("Closed the board. Opened the last remaining board; its file was kept.", false)
				return
			}
		}
		m.returnFromBoard()
		m.clearActiveBoardSource()
		m.setMessage("Closed the board. Returned to "+m.boardReturnLabel()+"; its file was kept.", false)
		return
	}
	m.setMessage("Closed the board entry. Its file was kept.", false)
}

func samePathish(first, second string) bool {
	a, errA := canonicalPath(first)
	b, errB := canonicalPath(second)
	if errA != nil || errB != nil {
		return first == second
	}
	return a == b
}

func (m *Model) hasVault(path string) bool {
	target, err := canonicalPath(path)
	if err != nil {
		target = path
	}
	for _, vault := range m.ws.Vaults {
		candidate, err := canonicalPath(vault.Path)
		if err != nil {
			candidate = vault.Path
		}
		if candidate == target {
			return true
		}
	}
	return false
}

func firstBoardPosition(board markdown.Board) position {
	for col, column := range board.Columns {
		if len(column.Cards) > 0 {
			return position{Col: col, Row: 0}
		}
	}
	return position{}
}

// boardReturnLabel names the real screen a board returns to when it is closed
// or left. Normal public boards return to Inbox (or the screen they came from);
// the aggregate workspace label is retained only for the internal legacy route.
func (m *Model) boardBackTitle() string {
	switch m.boardReturn {
	case ScreenLinkage:
		return "Back to Linkage"
	case ScreenWorkspace:
		return "Back to workspace"
	default:
		return "Back to Inbox"
	}
}

func (m *Model) boardReturnLabel() string {
	switch m.boardReturn {
	case ScreenLinkage:
		return "Linkage"
	case ScreenWorkspace:
		return "the workspace"
	default:
		return "Inbox"
	}
}

// returnFromBoard leaves the current standalone board without exposing the
// retired aggregate status board. It returns to the originating real screen.
func (m *Model) returnFromBoard() {
	target := m.boardReturn
	if target == ScreenBoard || target > ScreenLinkage {
		target = ScreenInbox
	}
	m.rememberDestination()
	m.board = nil
	m.mode = ModeNormal
	m.detail = nil
	m.ws.CurrentBoardPath = ""
	_ = m.ws.Save(m.workspacePath)
	switch target {
	case ScreenWorkspace:
		m.screen = ScreenWorkspace
		m.clampSelection()
		m.adjustColumns()
		m.setMessage("Workspace board. Opened Obsidian boards are listed in the palette (ctrl+p).", false)
	case ScreenLinkage:
		m.screen = ScreenLinkage
		m.setMessage("Linkage history · Enter opens. 1-5 copy or loop, m opens all actions, s sends to Inbox.", false)
	default:
		m.screen = ScreenInbox
		m.inboxReturn = ScreenInbox
		m.setMessage(inboxHint, false)
	}
}

func (m *Model) rebuildBoard(path string) error {
	if err := m.reloadBoardSnapshot(path); err != nil {
		return err
	}
	m.screen = ScreenBoard
	return nil
}

// reloadBoardSnapshot refreshes the in-memory board from disk without changing
// the active screen. Observation uses it when the board is not visible so a
// later Escape does not show a stale board.
func (m *Model) reloadBoardSnapshot(path string) error {
	snapshot, err := safeio.Read(path)
	if err != nil {
		return err
	}
	if !markdown.IsKanbanBoard(snapshot.Text) {
		return errors.New("the file no longer contains the Obsidian Kanban marker")
	}
	if m.board == nil {
		m.board = &boardState{activeColumn: -1}
	}
	parsed := markdown.ParseBoard(snapshot.Text)
	m.board.path = path
	m.board.title = titleFor(path)
	m.board.snapshot = snapshot
	m.board.board = parsed
	if m.activeBoardPath == "" || samePathish(m.activeBoardPath, path) || m.screen == ScreenBoard {
		m.setActiveBoardSource(path, snapshot, parsed)
	}
	m.clampSelection()
	m.adjustBoardColumns()
	return nil
}

func (m *Model) boardColumns() [][]markdown.Item {
	if m.board == nil {
		return nil
	}
	// Filtering changes visibility only and preserves column order and identity.
	filtered := markdown.FilterBoard(m.board.board, m.board.filter)
	columns := make([][]markdown.Item, len(filtered.Columns))
	for index, column := range filtered.Columns {
		columns[index] = column.Cards
	}
	return columns
}

func (m *Model) selectedBoardColumn() []markdown.Item {
	columns := m.boardColumns()
	if m.board == nil || m.board.selection.Col < 0 || m.board.selection.Col >= len(columns) {
		return nil
	}
	return columns[m.board.selection.Col]
}

func (m *Model) selectedBoardItem() *markdown.Item {
	items := m.selectedBoardColumn()
	if m.board == nil || len(items) == 0 || m.board.selection.Row < 0 || m.board.selection.Row >= len(items) {
		return nil
	}
	item := items[m.board.selection.Row]
	return &item
}

func (m *Model) boardItemByID(id int) *markdown.Item {
	if m.board == nil {
		return nil
	}
	for _, column := range m.board.board.Columns {
		for _, item := range column.Cards {
			if item.ID == id {
				found := item
				return &found
			}
		}
	}
	return nil
}

func (m *Model) boardLock() *locks.Lock {
	if m.board == nil {
		return nil
	}
	return locks.Match(m.locks, m.board.path)
}

const (
	boardColumnMinWidth = 22
	boardColumnGap      = 2
)

// boardColumnWidths computes visible column count and per-lane display widths
// from the actual terminal width, a readable minimum lane width and 2-cell
// gaps. It is capped only by the board's own column count, never by the legacy
// five-workflow lanes, and distributes remainder cells when columns fit.
func boardColumnWidths(width, total int) (int, []int) {
	if width <= 0 {
		width = 100
	}
	if total <= 0 {
		return 0, nil
	}
	if width < 1 {
		width = 1
	}
	count := (width + boardColumnGap) / (boardColumnMinWidth + boardColumnGap)
	if count < 1 {
		count = 1
	}
	if count > total {
		count = total
	}
	available := width - boardColumnGap*(count-1)
	if available < count {
		available = count
	}
	base := available / count
	remainder := available % count
	widths := make([]int, count)
	for index := range widths {
		widths[index] = base
		if index < remainder {
			widths[index]++
		}
	}
	return count, widths
}

func (m *Model) visibleColumnCount() int {
	if m.screen == ScreenBoard && m.board != nil {
		count, _ := boardColumnWidths(m.width, len(m.board.board.Columns))
		return count
	}
	width := m.width
	if width <= 0 {
		width = 100
	}
	const minWidth = 22
	const gap = 2
	count := width / (minWidth + gap)
	if count < 1 {
		count = 1
	}
	if count > len(markdown.Workflows) {
		count = len(markdown.Workflows)
	}
	return count
}

func (m *Model) columnWidth() int {
	if m.screen == ScreenBoard && m.board != nil {
		_, widths := boardColumnWidths(m.width, len(m.board.board.Columns))
		if len(widths) == 0 {
			return 0
		}
		return widths[0]
	}
	width := m.width
	if width <= 0 {
		width = 100
	}
	count := m.visibleColumnCount()
	const gap = 2
	available := width - gap*(count-1)
	value := available / count
	if value < 18 {
		value = 18
	}
	if value > 44 {
		value = 44
	}
	return value
}

func (m *Model) adjustColumns() {
	columns := m.visibleWorkflows()
	if len(columns) == 0 {
		m.colStart = 0
		return
	}
	count := m.visibleColumnCount()
	if count > len(columns) {
		count = len(columns)
	}
	m.selection.Col = clamp(m.selection.Col, 0, len(columns)-1)
	if m.selection.Col < m.colStart {
		m.colStart = m.selection.Col
	}
	if m.selection.Col >= m.colStart+count {
		m.colStart = m.selection.Col - count + 1
	}
	m.colStart = clamp(m.colStart, 0, max(0, len(columns)-count))
}

func (m *Model) adjustBoardColumns() {
	if m.board == nil {
		return
	}
	columns := m.board.board.Columns
	if len(columns) == 0 {
		m.board.colStart = 0
		m.board.activeColumn = -1
		return
	}
	count, _ := boardColumnWidths(m.width, len(columns))
	m.board.selection.Col = clamp(m.board.selection.Col, 0, len(columns)-1)
	m.board.activeColumn = clamp(m.board.activeColumn, -1, len(columns)-1)
	if m.board.selection.Col < m.board.colStart {
		m.board.colStart = m.board.selection.Col
	}
	if m.board.selection.Col >= m.board.colStart+count {
		m.board.colStart = m.board.selection.Col - count + 1
	}
	m.board.colStart = clamp(m.board.colStart, 0, max(0, len(columns)-count))
}

// activeBoardColumnIndex returns the explicitly active column or -1 when the
// board was opened, filtered or reloaded without a user selecting a column.
func (m *Model) activeBoardColumnIndex() int {
	if m.board == nil || m.board.activeColumn < 0 || m.board.activeColumn >= len(m.board.board.Columns) {
		return -1
	}
	return m.board.activeColumn
}

func (m *Model) moveSelected(dx, dy int) {
	if m.screen == ScreenBoard {
		m.moveBoard(dx, dy)
		return
	}
	card := m.focusedCard()
	if card == nil {
		m.setMessage("No card is selected.", false)
		return
	}
	if card.Locked != nil {
		m.setMessage("Locked by "+display.SanitizeLine(card.Locked.Owner)+"; move and edit are disabled.", true)
		return
	}
	if m.blockMoveForActiveRun() {
		return
	}
	workflows := m.visibleWorkflows()
	if dx != 0 {
		target := m.selection.Col + dx
		if target < 0 || target >= len(workflows) {
			m.setMessage("No column in that direction in this view.", false)
			return
		}
		workflow := workflows[target]
		index := -1
		var item workspace.File
		for i, file := range m.ws.Files {
			if file.ID == card.Membership.ID {
				index = i
				item = file
				break
			}
		}
		if index < 0 {
			m.setMessage("That membership no longer exists.", true)
			return
		}
		m.ws.Files = append(m.ws.Files[:index], m.ws.Files[index+1:]...)
		item.Override = workflow
		m.ws.Files = append([]workspace.File{item}, m.ws.Files...)
		if !m.saveWorkspace() {
			return
		}
		m.refresh()
		m.selection = position{Col: target}
		m.adjustColumns()
		m.setMessage("Moved to "+workflow.Label()+". Workspace placement changed; the source note was not rewritten.", false)
		m.dispatchMoveEvents(workspaceAutomationEvent(*card, card.Status), workspaceAutomationEvent(*card, workflow))
		return
	}
	if dy != 0 {
		cards := m.columnCards(m.selection.Col)
		neighbor := m.selection.Row + dy
		if neighbor < 0 || neighbor >= len(cards) {
			m.setMessage("No card in that direction.", false)
			return
		}
		first, second := -1, -1
		for i, file := range m.ws.Files {
			if file.ID == card.Membership.ID {
				first = i
			}
			if file.ID == cards[neighbor].Membership.ID {
				second = i
			}
		}
		if first < 0 || second < 0 {
			m.setMessage("The card order could not be resolved.", true)
			return
		}
		m.ws.Files[first], m.ws.Files[second] = m.ws.Files[second], m.ws.Files[first]
		if !m.saveWorkspace() {
			return
		}
		m.refresh()
		m.selection.Row = neighbor
		m.adjustColumns()
		m.setMessage("Reordered work. The source note was not rewritten.", false)
	}
}

func (m *Model) moveBoard(dx, dy int) {
	if m.board == nil {
		return
	}
	if lock := m.boardLock(); lock != nil {
		m.setMessage("Board locked by "+display.SanitizeLine(lock.Owner)+"; moves are disabled.", true)
		return
	}
	item := m.selectedBoardItem()
	if item == nil {
		m.setMessage("No board card is selected.", false)
		return
	}
	if m.blockMoveForActiveRun() {
		return
	}
	oldRow := m.board.selection.Row
	columns := m.board.board.Columns
	destination := m.board.selection.Col
	vertical := 0
	if dx != 0 {
		destination += dx
		if destination < 0 || destination >= len(columns) {
			m.setMessage("No board column in that direction.", false)
			return
		}
	}
	if dy != 0 {
		vertical = dy
	}
	source := boardAutomationEvent(m.board.path, columns, columns[m.board.selection.Col], *item)
	previousDestinationColumnID := columns[destination].ID
	updated, err := markdown.MoveTask(m.board.snapshot.Text, item.ID, columns[destination].ID, vertical)
	if err != nil {
		m.setMessage("The card could not be moved: "+err.Error(), true)
		return
	}
	if err := m.commitBoard(updated); err != nil {
		return
	}
	m.board.selection = position{Col: destination, Row: 0}
	if dx == 0 && vertical != 0 {
		m.board.selection.Row = oldRow + vertical
	}
	m.board.selection.Row = clamp(m.board.selection.Row, 0, max(0, len(m.selectedBoardColumn())-1))
	m.board.activeColumn = destination
	m.adjustBoardColumns()
	m.setMessage("Moved board card. Only the board file was rewritten.", false)
	if dx != 0 {
		m.dispatchBoardMove(source, destination, previousDestinationColumnID)
	}
}

func (m *Model) commitBoard(updated string) error {
	if m.board == nil {
		return errors.New("no board is open")
	}
	if err := m.checkWriteLock(m.board.path); err != nil {
		m.setMessage("Board save blocked: "+err.Error(), true)
		return err
	}
	snapshot, err := safeio.Save(m.board.path, updated, m.board.snapshot.Revision)
	if err != nil {
		if errors.Is(err, safeio.ErrChanged) {
			m.setMessage("Board changed on disk; your change was not applied. Press r to reload.", true)
		} else {
			m.setMessage("Board save failed: "+err.Error(), true)
		}
		return err
	}
	m.board.snapshot = snapshot
	m.board.board = markdown.ParseBoard(snapshot.Text)
	m.syncActiveBoardSourceFromCurrentBoard()
	m.clampSelection()
	m.refresh()
	m.recordObservedBoard()
	return nil
}

func (m *Model) removeSelectedBoardCard() {
	item := m.selectedBoardItem()
	if item == nil {
		m.setMessage("No board card is selected.", false)
		return
	}
	target := m.agentTargetForBoardItem(*item)
	if lock := m.boardLock(); lock != nil {
		m.setMessage("Board locked by "+display.SanitizeLine(lock.Owner)+"; removal is disabled.", true)
		return
	}
	updated, err := markdown.RemoveTask(m.board.snapshot.Text, item.ID)
	if err != nil {
		m.setMessage("The card could not be removed: "+err.Error(), true)
		return
	}
	if target.ItemID != nil {
		// A plain task owns its task-scoped state. Linked-note tasks share the
		// note's identity, so removing one card must not discard the note's
		// history or joins. Stop its runtime before rewriting the board so an
		// unconfirmed editor write leaves both the card and the runtime intact.
		if !m.stopAgentRuntimesForTarget(target) {
			return
		}
	}
	if err := m.commitBoard(updated); err != nil {
		return
	}
	if target.ItemID != nil {
		m.ws.AgentState.RemoveTarget(target)
	}
	m.clampSelection()
	m.board.activeColumn = m.board.selection.Col
	m.setMessage("Removed board card. Linked notes were not deleted.", false)
}

func (m *Model) boardColumnIndex(id int) int {
	if m.board == nil {
		return 0
	}
	for index, column := range m.board.board.Columns {
		if column.ID == id {
			return index
		}
	}
	return clamp(m.board.selection.Col, 0, max(0, len(m.board.board.Columns)-1))
}

func (m *Model) openBoardFromSelected() tea.Cmd {
	card := m.focusedCard()
	if card == nil || m.screen == ScreenBoard {
		return nil
	}
	snapshot, err := safeio.Read(card.Path)
	if err != nil {
		m.setMessage("The file could not be read: "+err.Error(), true)
		return nil
	}
	if !markdown.IsKanbanBoard(snapshot.Text) {
		m.setMessage("This note does not have the Obsidian Kanban marker.", true)
		return nil
	}
	if err := m.openBoard(card.Path, true); err != nil {
		m.setMessage(err.Error(), true)
	}
	return nil
}

func (m *Model) workspaceContains(path string) (workspace.File, bool) {
	return m.membershipFor(path)
}
