package ui

import (
	"os"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/markdown"
)

// historyEntry is one previous destination: a standalone board path or a
// workspace view, plus the focus and detail needed to restore it. History is
// per running window and never persisted.
type historyEntry struct {
	view           string
	board          string
	selection      position
	boardSelection position
	detailKind     string
	detailPath     string
	detailItemID   int
	detailScroll   int
}

func (entry historyEntry) hasDetail() bool {
	return entry.detailKind != ""
}

func (entry historyEntry) matches(other historyEntry) bool {
	return entry.view == other.view &&
		entry.board == other.board &&
		entry.selection == other.selection &&
		entry.boardSelection == other.boardSelection &&
		entry.detailKind == other.detailKind &&
		entry.detailPath == other.detailPath &&
		entry.detailItemID == other.detailItemID
}

func (m *Model) currentDestination() (historyEntry, bool) {
	var entry historyEntry
	switch {
	case m.screen == ScreenBoard && m.board != nil:
		entry.board = m.board.path
		entry.boardSelection = m.board.selection
	case m.screen == ScreenWorkspace:
		entry.view = m.view
		entry.selection = m.selection
	default:
		return historyEntry{}, false
	}
	if m.detail != nil {
		switch m.detail.kind {
		case "note", "vault", "board":
			entry.detailKind = m.detail.kind
			entry.detailPath = m.detail.path
			entry.detailItemID = m.detail.boardItemID
			entry.detailScroll = m.detail.scroll
		}
	}
	return entry, true
}

// rememberDestination records where navigation is leaving from. It is skipped
// while a Back step is running so Back never creates new entries.
func (m *Model) rememberDestination() {
	if m.navigatingBack {
		return
	}
	entry, ok := m.currentDestination()
	if !ok {
		return
	}
	if len(m.history) > 0 && m.history[len(m.history)-1].matches(entry) {
		return
	}
	m.history = append(m.history, entry)
}

func (m *Model) boardAvailable(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return markdown.IsKanbanBoard(string(data))
}

// goBack retraces standalone boards and workspace views. Unreachable entries are
// skipped. It restores the destination's focus and open detail where possible,
// and reports when no earlier destination remains.
func (m *Model) goBack() tea.Cmd {
	if len(m.history) == 0 {
		m.setMessage("There is nowhere to go back to.", false)
		return nil
	}
	current, _ := m.currentDestination()
	for len(m.history) > 0 {
		entry := m.history[len(m.history)-1]
		m.history = m.history[:len(m.history)-1]
		if entry.matches(current) {
			continue
		}
		m.navigatingBack = true
		if entry.board != "" {
			if m.boardAvailable(entry.board) {
				err := m.openBoard(entry.board, true)
				m.navigatingBack = false
				if err == nil {
					m.restoreHistoryState(entry)
					m.setMessage("Went back to the previous destination.", false)
					return nil
				}
				continue
			}
			m.navigatingBack = false
			continue
		}
		if m.validView(entry.view) {
			m.setView(entry.view)
			m.restoreHistoryState(entry)
			m.setMessage("Went back to the previous destination.", false)
			m.navigatingBack = false
			return nil
		}
		m.navigatingBack = false
	}
	m.setMessage("There is nowhere to go back to; the remaining destinations are unavailable.", false)
	return nil
}

func (m *Model) restoreHistoryState(entry historyEntry) {
	if entry.board != "" && m.board != nil {
		m.board.selection = entry.boardSelection
		m.clampSelection()
		m.adjustBoardColumns()
	} else if entry.view != "" {
		m.selection = entry.selection
		m.clampSelection()
		m.adjustColumns()
	}
	if !entry.hasDetail() {
		return
	}
	switch entry.detailKind {
	case "note":
		if card := m.cardByPath(entry.detailPath); card != nil {
			m.buildNoteDetail(card)
		} else {
			m.openVaultNote(entry.detailPath)
		}
	case "vault":
		m.openVaultNote(entry.detailPath)
	case "board":
		if m.board == nil || !samePathish(m.board.path, entry.detailPath) {
			return
		}
		m.detail = nil
		if m.boardItemByID(entry.detailItemID) == nil {
			return
		}
		m.board.selection = boardPositionForID(m.board.board, entry.detailItemID)
		m.adjustBoardColumns()
		m.openBoardDetail()
	}
	if m.detail != nil {
		m.detail.scroll = entry.detailScroll
		m.clampDetailScroll()
		m.mode = ModeDetail
	}
}
