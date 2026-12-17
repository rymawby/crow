package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/display"
	"crow/tui/internal/filing"
	"crow/tui/internal/host"
	"crow/tui/internal/locks"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
)

// inboxBoardCandidate is one destination in the Inbox transfer chooser. It is
// resolved from the workspace's current, open and recent standalone boards. A
// candidate remains visible when unavailable so selecting it can explain why
// it cannot receive a write.
type inboxBoardCandidate struct {
	Path      string
	Title     string
	Group     string
	Available bool
	Reason    string
	Snapshot  safeio.Snapshot
	Board     markdown.Board
}

type inboxColumnCandidate struct {
	Index      int
	ID         int
	ColumnID   int
	Title      string
	Occurrence int
	Total      int
	CardCount  int
}

type inboxTransferState struct {
	kind             string
	itemID           string
	boards           []inboxBoardCandidate
	boardPath        string
	boardTitle       string
	reviewedRevision safeio.Revision
	board            markdown.Board
	columns          []inboxColumnCandidate
}

func (m *Model) openInboxLeader() {
	m.inboxTarget = nil
	row := m.selectedInboxRow()
	var root []leaderItem
	switch {
	case row.pending != nil:
		if row.pending.Reserved {
			root = append(root,
				leaderItem{key: "x", label: "Cancel interrupted capture…", action: "inbox-remove"},
			)
		} else {
			root = append(root,
				leaderItem{key: "c", label: "Complete capture", action: "inbox-resume:" + row.pending.ID},
				leaderItem{key: "x", label: "Cancel incomplete capture…", action: "inbox-cancel:" + row.pending.ID},
			)
		}
	case row.item != nil:
		item := *row.item
		if !item.IsFiled() {
			root = append(root,
				leaderItem{key: "c", label: "Copy to board", action: "inbox-copy-board"},
				leaderItem{key: "m", label: "Move to board", action: "inbox-move-board"},
			)
		}
		root = append(root, leaderItem{key: "d", label: "Open card detail", action: "inbox-detail"})
		if item.RawLink != "" {
			root = append(root, leaderItem{key: "o", label: "Open Linkage reference", action: "inbox-open-link"})
		}
		if item.SourceURL != "" {
			root = append(root, leaderItem{key: "u", label: "Open web source", action: "inbox-open-source"})
		}
		if len(item.Attachments) > 0 {
			var attachments []leaderItem
			for index, attachment := range item.Attachments {
				attachments = append(attachments,
					leaderItem{key: strconv.Itoa(index + 1), label: "Open attachment: " + display.SanitizeLine(attachment.Name), action: fmt.Sprintf("inbox-attachment:%d", index)},
				)
			}
			root = append(root, leaderItem{key: "a", label: "Attachments", children: attachments})
		}
		if !item.IsFiled() {
			root = append(root, leaderItem{key: "x", label: "Remove from Inbox…", action: "inbox-remove"})
		} else if !item.DestinationIsBoard && item.DestinationPath != "" {
			root = append(root, leaderItem{key: "p", label: "Open filed note", action: "inbox-open-destination"})
		}
	}
	filesKey := "f"
	if hasOpenBoards := len(m.openBoardsLeaderItems()) > 0; hasOpenBoards {
		boardsKey := "o"
		for _, item := range root {
			if item.key == boardsKey {
				boardsKey = "b"
				break
			}
		}
		root = append(root, leaderItem{key: boardsKey, label: "Open boards", children: m.openBoardsLeaderItems()})
	}
	root = append(root,
		leaderItem{key: filesKey, label: "Files", children: leaderItems(
			leaderItem{key: "a", label: "Add Markdown file", action: "add-file"},
			leaderItem{key: "v", label: "Add vault folder", action: "add-vault"},
			leaderItem{key: "o", label: "Open Kanban board", action: "open-board-prompt"},
			leaderItem{key: "r", label: "Reload from disk", action: "refresh"},
		)},
		leaderItem{key: "u", label: "Automations", children: leaderItems(
			leaderItem{key: "s", label: "Automation status", action: "automation-status"},
			leaderItem{key: "r", label: "Rules and scripts…", action: "automation-rules"},
			leaderItem{key: "a", label: "Acknowledge changes…", action: "automation-acknowledge"},
			leaderItem{key: "b", label: "Review column bindings…", action: "automation-bindings"},
		)},
		leaderItem{key: "i", label: "Import Linkage history", action: "inbox-import-linkage"},
		leaderItem{key: "l", label: "Linkage history", action: "inbox-linkage"},
		leaderItem{key: "?", label: "Keyboard help", action: "help"},
	)
	m.leader = &leaderMenu{
		target: m.leaderTarget(),
		pages:  []leaderPage{{path: "Space", label: "Inbox", items: leaderItems(root...)}},
	}
	m.mode = ModeLeader
}

func (m *Model) beginInboxTransfer(kind, itemID string) {
	item, ok := m.ws.InboxItem(itemID)
	if !ok || item.IsFiled() {
		m.setMessage("That Inbox card is no longer active.", true)
		return
	}
	m.inboxTransfer = nil
	boards := m.inboxTransferBoards()
	if len(boards) == 0 {
		m.setMessage("No Kanban boards are available for Inbox transfer. Open Obsidian board (Ctrl+P) first, then choose Copy or Move again.", true)
		return
	}
	state := &inboxTransferState{kind: kind, itemID: itemID, boards: boards}
	m.inboxTransfer = state
	m.inboxTarget = nil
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
			action: fmt.Sprintf("inbox-transfer-board:%d", index),
		})
	}
	label := "Copy to board"
	if kind == "move" {
		label = "Move to board"
	}
	m.leader = &leaderMenu{
		target: m.leaderTarget(),
		pages: []leaderPage{{
			path: "Space", label: label,
			items: paginateNumberedLeader(items, "More boards"),
		}},
	}
	m.mode = ModeLeader
}

func (m *Model) inboxTransferBoards() []inboxBoardCandidate {
	return m.transferBoards("")
}

func (m *Model) transferBoards(excludeRawPath string) []inboxBoardCandidate {
	seen := map[string]bool{}
	exclude := ""
	if strings.TrimSpace(excludeRawPath) != "" {
		if canonical, err := canonicalPath(excludeRawPath); err == nil {
			exclude = canonical
		} else {
			exclude = filepath.Clean(excludeRawPath)
		}
	}
	var boards []inboxBoardCandidate
	add := func(rawPath, title, group string) {
		if strings.TrimSpace(rawPath) == "" {
			return
		}
		canonical, err := canonicalPath(rawPath)
		if err != nil {
			canonical = filepath.Clean(rawPath)
		}
		if exclude != "" && canonical == exclude {
			return
		}
		if seen[canonical] {
			return
		}
		seen[canonical] = true
		if strings.TrimSpace(title) == "" {
			title = titleFor(canonical)
		}
		boards = append(boards, m.inspectInboxBoard(canonical, title, group))
	}
	current := strings.TrimSpace(m.ws.CurrentBoardPath)
	if current != "" {
		title := ""
		for _, open := range m.ws.OpenBoards {
			if samePathish(open.Path, current) && strings.TrimSpace(open.Title) != "" {
				title = open.Title
				break
			}
		}
		if title == "" && m.board != nil && samePathish(m.board.path, current) {
			title = m.board.title
		}
		if title == "" {
			title = titleFor(current)
		}
		add(current, title, "Current")
	} else if m.board != nil && strings.TrimSpace(m.board.path) != "" {
		add(m.board.path, m.board.title, "Current")
	}
	for _, board := range m.ws.OpenBoards {
		add(board.Path, board.Title, "Open")
	}
	for _, recent := range m.ws.RecentBoards {
		add(recent.Path, recent.Title, "Recent")
	}
	return boards
}

func (m *Model) inspectInboxBoard(path, title, group string) inboxBoardCandidate {
	candidate := inboxBoardCandidate{Path: path, Title: title, Group: group}
	if strings.TrimSpace(candidate.Title) == "" {
		candidate.Title = titleFor(path)
	}
	snapshot, err := safeio.Read(path)
	if err != nil {
		if os.IsNotExist(err) {
			candidate.Reason = "missing or inaccessible"
		} else {
			candidate.Reason = "missing or inaccessible: " + err.Error()
		}
		return candidate
	}
	if !markdown.IsKanbanBoard(snapshot.Text) {
		candidate.Reason = "missing the Obsidian Kanban marker"
		return candidate
	}
	if err := m.reloadLocks(); err != nil {
		candidate.Reason = "locks could not be checked: " + err.Error()
		return candidate
	}
	if lock := locks.Match(m.locks, path); lock != nil {
		candidate.Reason = "locked by " + lock.Owner
		return candidate
	}
	candidate.Available = true
	candidate.Snapshot = snapshot
	candidate.Board = markdown.ParseBoard(snapshot.Text)
	return candidate
}

func (m *Model) selectInboxTransferBoard(index int, path, key string) tea.Cmd {
	state := m.inboxTransfer
	if state == nil || index < 0 || index >= len(state.boards) {
		return nil
	}
	item, ok := m.ws.InboxItem(state.itemID)
	if !ok || item.IsFiled() {
		m.inboxTransfer = nil
		m.closeLeader()
		m.setMessage("That Inbox card is no longer active.", true)
		return nil
	}
	previous := state.boards[index]
	candidate := m.inspectInboxBoard(previous.Path, previous.Title, previous.Group)
	state.boards[index] = candidate
	if !candidate.Available {
		m.setMessage("Board “"+display.SanitizeLine(candidate.Title)+"” cannot receive a transfer: "+display.SanitizeLine(candidate.Reason)+". Choose another destination or use Open Obsidian board (Ctrl+P).", true)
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
			action: fmt.Sprintf("inbox-transfer-column:%d", columnIndex),
		})
	}
	m.leader.pages = append(m.leader.pages, leaderPage{
		path: path + " " + key, label: "Choose column",
		items: paginateNumberedLeader(items, "More columns"),
	})
	return nil
}

func (m *Model) selectInboxTransferColumn(index int) tea.Cmd {
	state := m.inboxTransfer
	if state == nil || index < 0 || index >= len(state.columns) {
		return nil
	}
	item, ok := m.ws.InboxItem(state.itemID)
	if !ok || item.IsFiled() {
		m.inboxTransfer = nil
		m.closeLeader()
		m.setMessage("That Inbox card is no longer active.", true)
		return nil
	}
	kind := state.kind
	itemID := state.itemID
	boardPath := state.boardPath
	column := state.columns[index]
	if err := m.boardRuntimeConflict(m.boardCardIdentityForPath(boardPath), boardPath, func(id int) bool {
		return id > column.ColumnID
	}); err != nil {
		m.inboxTransfer = nil
		m.closeLeader()
		m.setMessage("Transfer blocked: "+display.SanitizeLine(err.Error()), true)
		return nil
	}
	columnIndex := column.Index
	reviewed := state.reviewedRevision
	m.inboxTransfer = nil
	m.closeLeader()
	m.commitInboxTransfer(kind, itemID, boardPath, columnIndex, reviewed)
	return nil
}

func (m *Model) commitInboxTransfer(kind, itemID, boardPath string, columnIndex int, reviewed safeio.Revision) {
	m.commitInboxTransferWithOptions(kind, itemID, boardPath, columnIndex, reviewed, filing.MoveOptions{})
}

func (m *Model) commitInboxTransferWithOptions(kind, itemID, boardPath string, columnIndex int, reviewed safeio.Revision, options filing.MoveOptions) {
	guard := func(path string) error { return m.checkWriteLock(path) }
	var result filing.Result
	var err error
	switch kind {
	case "copy":
		result, err = filing.CopyToBoardAtRevisionGuardedWithHook(m.ws, m.workspacePath, itemID, boardPath, columnIndex, m.ws.CaptureFolder, m.now(), reviewed, guard, m.automationFilingCommitted)
	case "move":
		result, err = filing.ToBoardAtRevisionGuardedWithOptions(m.ws, m.workspacePath, itemID, boardPath, columnIndex, m.ws.CaptureFolder, m.now(), reviewed, guard, m.automationFilingCommitted, options)
	default:
		err = fmt.Errorf("unknown transfer %q", kind)
	}
	m.mode = ModeNormal
	m.detail = nil
	m.inboxTarget = nil
	if err != nil {
		var collision *filing.NoteCollisionError
		if errors.As(err, &collision) {
			m.noteCollision = &noteCollisionState{kind: kind, itemID: itemID, boardPath: boardPath, columnIndex: columnIndex, reviewed: reviewed, collision: collision}
			m.mode = ModeNoteCollision
			m.screen = ScreenInbox
			m.setMessage("A note already exists at the destination. Choose Replace, Merge, Create new or cancel; nothing was changed yet.", false)
			return
		}
		m.reloadWorkspaceFromDisk()
		m.screen = ScreenInbox
		m.setMessage(inboxTransferErrorMessage(err), true)
		return
	}
	if snapshot, readErr := safeio.Read(result.BoardPath); readErr == nil && m.observer != nil {
		m.observer.RecordBoard(host.ObservationBoardTarget(result.BoardPath, snapshot.Text, snapshot.Revision.String()))
	}
	if m.board != nil && samePathish(m.board.path, result.BoardPath) {
		if reloadErr := m.reloadBoardSnapshot(result.BoardPath); reloadErr == nil {
			m.screen = ScreenInbox
		}
	}
	m.screen = ScreenInbox
	m.inboxCursor = clamp(m.inboxCursor, 0, max(0, len(m.inboxRows())-1))
	m.inboxScroll = 0
	title := result.Item.Title
	if latest, ok := m.ws.InboxItem(itemID); ok && strings.TrimSpace(latest.Title) != "" {
		title = latest.Title
	}
	destination := titleFor(result.BoardPath) + " · " + result.ColumnTitle
	var message string
	if kind == "copy" {
		switch {
		case result.AlreadyCopied:
			message = "Already copied “" + display.SanitizeLine(title) + "” to " + display.SanitizeLine(destination) + "; no duplicate card was written."
		case result.Recovered:
			message = "Recovered the committed copy of “" + display.SanitizeLine(title) + "” in " + display.SanitizeLine(destination) + "; no duplicate card was written."
		default:
			message = "Copied “" + display.SanitizeLine(title) + "” to " + display.SanitizeLine(destination) + ". The Inbox capture stays Active."
		}
	} else if result.Recovered {
		message = "Recovered the committed move of “" + display.SanitizeLine(title) + "” to " + display.SanitizeLine(destination) + "; no duplicate card was written."
	} else {
		message = "Moved “" + display.SanitizeLine(title) + "” to " + display.SanitizeLine(destination) + " and filed the Inbox capture."
	}
	if result.Warning != "" {
		message = display.SanitizeLine(result.Warning) + " · " + message
	}
	m.setMessage(message, result.Warning != "")
}

func inboxTransferErrorMessage(err error) string {
	raw := display.SanitizeLine(err.Error())
	lower := strings.ToLower(err.Error())
	switch {
	case strings.Contains(lower, "board was updated") || strings.Contains(lower, "retry will recover"):
		return "The board was updated but Inbox state could not be saved; retry to recover without writing a duplicate task."
	case strings.Contains(lower, "changed on disk"):
		return "Board changed on disk; nothing was written. Choose the destination again or retry."
	case strings.Contains(lower, "locked") || strings.Contains(lower, "blocked"):
		return "Transfer blocked: " + raw + ". Nothing was written; choose another destination or retry."
	case strings.Contains(lower, "marker"):
		return "Board is no longer a marked Kanban board; nothing was written. Choose the destination again or use Open Board."
	case strings.Contains(lower, "could not be read") || strings.Contains(lower, "inaccessible") || strings.Contains(lower, "no such file"):
		return "Board is missing or inaccessible; nothing was written. Choose the destination again or use Open Board."
	case strings.Contains(lower, "no longer active"):
		return "That Inbox card is no longer active."
	default:
		return "Could not transfer: " + raw + ". Nothing was written; choose the destination again or retry."
	}
}
