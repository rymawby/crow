package ui

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/mattn/go-runewidth"

	"crow/tui/internal/display"
	"crow/tui/internal/sessions"
)

const recentCompletionWindow = 24 * time.Hour

type inboxSection struct {
	title, empty string
	rows         []inboxRow
}

func (m *Model) inboxSections() []inboxSection {
	captures := inboxSection{title: "Captures", empty: "No active Inbox cards.", rows: m.inboxCaptureRows()}
	if m.inboxTab != 0 {
		return []inboxSection{{empty: "No filed Inbox cards yet.", rows: captures.rows}}
	}
	working := inboxSection{title: "Working", empty: "No active agents"}
	attention := inboxSection{title: "Needs attention", empty: "No sessions to review"}
	boards := inboxSection{title: "Recent boards", empty: "No recent boards"}
	if m.sessionSnapshot != nil {
		cutoff := m.opts.Now().Add(-recentCompletionWindow)
		for i := range m.sessionSnapshot.Sessions {
			view := &m.sessionSnapshot.Sessions[i]
			row := inboxRow{session: view}
			switch {
			case view.Conflict != nil,
				view.Interrupted && view.Provider != "",
				view.Activity == sessions.ActivityError,
				view.Activity == sessions.ActivityWaiting && view.AgentLive,
				view.Activity == sessions.ActivityCompleted && !inboxActivityTime(view).Before(cutoff):
				attention.rows = append(attention.rows, row)
			case view.AgentLive && (view.Activity == sessions.ActivityNeutral || view.Activity == sessions.ActivityWorking):
				working.rows = append(working.rows, row)
			}
		}
		for _, rows := range [][]inboxRow{working.rows, attention.rows} {
			slices.SortFunc(rows, func(a, b inboxRow) int {
				if order := inboxActivityTime(b.session).Compare(inboxActivityTime(a.session)); order != 0 {
					return order
				}
				return cmp.Compare(a.session.Key, b.session.Key)
			})
		}
	}
	for i := range m.ws.RecentBoards {
		boards.rows = append(boards.rows, inboxRow{board: &m.ws.RecentBoards[i]})
	}
	return []inboxSection{captures, working, attention, boards}
}

func inboxActivityTime(view *sessions.SessionView) time.Time {
	if view.Conflict != nil {
		return view.Conflict.DetectedAt
	}
	if !view.ActivityAt.IsZero() {
		return view.ActivityAt
	}
	return view.UpdatedAt
}

func (row inboxRow) identity() string {
	switch {
	case row.item != nil:
		return "capture:" + row.item.ID
	case row.pending != nil:
		return "pending:" + row.pending.ID
	case row.session != nil:
		return "session:" + row.session.Key
	case row.board != nil:
		return "board:" + row.board.Path
	}
	return ""
}

func (m *Model) restoreInboxFocus(identity string) {
	rows := m.inboxRows()
	if identity != "" {
		for i, row := range rows {
			if row.identity() == identity {
				m.inboxCursor = i
				return
			}
		}
	}
	m.inboxCursor = clamp(m.inboxCursor, 0, max(0, len(rows)-1))
}

func (m *Model) openInboxSession(key string) tea.Cmd {
	// A fresh snapshot reconnects the view without an open/reset request that
	// could start a provider or editor after the original process has exited.
	resp := m.sessionRequest(sessions.Request{Op: "snapshot"})
	if resp.Error != "" {
		return nil
	}
	m.sessionKey = key
	view, ok := m.currentSessionView()
	if !ok {
		m.sessionKey = ""
		m.setMessage("That session is no longer available.", true)
		return nil
	}
	m.mode = ModeSession
	m.sessionHistoryOpen = false
	m.sessionWasEditorLive = view.EditorLive
	m.sessionWasKey = view.Key
	m.syncSessionResize()
	return m.sessionPollCmd()
}

// Each visual row is either a row of section cards or an empty section. The
// first row of a section carries its heading when present.
type inboxBlock struct {
	start, end int
	height     int
	heading    string
	empty      string
}

func (m *Model) inboxLayout() ([]inboxRow, []inboxBlock) {
	var rows []inboxRow
	var layout []inboxBlock
	for i, section := range m.inboxSections() {
		if len(section.rows) == 0 {
			label := section.empty
			if i > 0 {
				label = section.title + " · " + label
			}
			layout = append(layout, inboxBlock{height: 1, empty: label})
			continue
		}
		columns := m.inboxWallColumns()
		for start := 0; start < len(section.rows); start += columns {
			end := min(start+columns, len(section.rows))
			block := inboxBlock{start: len(rows), end: len(rows) + end - start, height: inboxTileHeight}
			if start == 0 && section.title != "" {
				block.heading = section.title
				block.height++
			}
			layout = append(layout, block)
			rows = append(rows, section.rows[start:end]...)
		}
	}
	return rows, layout
}

func (m *Model) renderInboxBody() string {
	rows, layout := m.inboxLayout()
	width := m.width
	if width <= 0 {
		width = 100
	}
	m.inboxCursor = clamp(m.inboxCursor, 0, max(0, len(rows)-1))
	height := m.bodyHeight()
	total := 0
	for _, block := range layout {
		if m.inboxCursor >= block.start && m.inboxCursor < block.end {
			m.inboxScroll = clamp(m.inboxScroll, max(0, total+min(height, block.height)-height), total)
		}
		total += block.height
	}
	m.inboxScroll = clamp(m.inboxScroll, 0, max(0, total-height))
	var lines []string
	start := 0
	for _, block := range layout {
		end := start + block.height
		if end > m.inboxScroll && start < m.inboxScroll+height {
			blockLines := m.renderInboxBlock(block, rows[block.start:block.end], width)
			lines = append(lines, blockLines[max(0, m.inboxScroll-start):min(block.height, m.inboxScroll+height-start)]...)
		}
		start = end
	}
	return strings.Join(lines, "\n")
}

func (m *Model) renderInboxBlock(block inboxBlock, rows []inboxRow, width int) []string {
	if block.empty != "" {
		return []string{m.paint(prismMuted, truncatePlain(block.empty, width))}
	}
	var lines []string
	if block.heading != "" {
		lines = append(lines, m.band(prismLane, " "+block.heading, width))
	}
	columns := m.inboxWallColumns()
	tileWidth := inboxTileWidth(width, columns)
	var cells [][]string
	for i, row := range rows {
		cells = append(cells, m.inboxCardTile(row, block.start+i == m.inboxCursor, tileWidth))
	}
	return append(lines, strings.Split(joinInboxCardRow(cells, tileWidth, columns), "\n")...)
}

func inboxCardMarker(selected bool) string {
	if selected {
		return "▶ "
	}
	return "  "
}

func inboxCardContentWidth(width int) int {
	return max(1, width-1)
}

func (m *Model) inboxSessionCardTile(view *sessions.SessionView, selected bool, width int) []string {
	contentWidth := inboxCardContentWidth(width)
	title := view.Title
	if strings.TrimSpace(title) == "" {
		title = titleFor(view.NotePath)
	}
	status := sessionActivityLabel(*view)
	if view.Conflict != nil {
		status = "edit conflict"
	}
	var meta []string
	if view.Provider != "" {
		meta = append(meta, display.SanitizeLine(view.Provider))
	}
	if view.Project != "" {
		meta = append(meta, display.SanitizeLine(view.Project))
	}
	lines := []string{
		truncatePlain(inboxCardMarker(selected)+display.SanitizeLine(title), contentWidth),
		truncatePlain("   "+inboxSessionGlyph(view)+" "+display.SanitizeLine(status), contentWidth),
		truncatePlain("   "+strings.Join(meta, " · "), contentWidth),
		"",
	}
	return m.cardSurface(lines, selected, width)
}

func inboxSessionGlyph(view *sessions.SessionView) string {
	if view.Conflict != nil {
		return "!"
	}
	if view.Interrupted {
		return "!"
	}
	switch view.Activity {
	case sessions.ActivityWorking:
		return "●"
	case sessions.ActivityWaiting:
		return "◆"
	case sessions.ActivityCompleted:
		return "✓"
	case sessions.ActivityError:
		return "!"
	default:
		if view.AgentLive {
			return "○"
		}
		return "·"
	}
}

func (m *Model) inboxBoardCardTile(boardPath, boardTitle string, selected bool, width int) []string {
	contentWidth := inboxCardContentWidth(width)
	title := boardTitle
	if strings.TrimSpace(title) == "" {
		title = titleFor(boardPath)
	}
	location := truncateInboxPathSuffix(display.SanitizeLine(filepath.Dir(boardPath)), max(1, contentWidth-3))
	lines := []string{
		truncatePlain(inboxCardMarker(selected)+display.SanitizeLine(title), contentWidth),
		truncatePlain("   "+location, contentWidth),
		"",
		"",
	}
	return m.cardSurface(lines, selected, width)
}

func truncateInboxPathSuffix(value string, width int) string {
	if width <= 0 {
		return ""
	}
	if runewidth.StringWidth(value) <= width {
		return value
	}
	if width == 1 {
		return "…"
	}
	budget := width - runewidth.StringWidth("…")
	runes := []rune(value)
	start := len(runes)
	used := 0
	for index := len(runes) - 1; index >= 0; index-- {
		runeWidth := runewidth.RuneWidth(runes[index])
		if runeWidth < 0 {
			runeWidth = 0
		}
		if used+runeWidth > budget {
			break
		}
		used += runeWidth
		start = index
	}
	return "…" + string(runes[start:])
}
