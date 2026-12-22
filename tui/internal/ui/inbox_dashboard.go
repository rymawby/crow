package ui

import (
	"cmp"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/mattn/go-runewidth"

	"crow/tui/internal/display"
	"crow/tui/internal/markdown"
	"crow/tui/internal/sessions"
)

const recentCompletionWindow = 24 * time.Hour

// Midnight Aviary tokens for the Inbox card wall. Section-specific accents stay
// local while the shared frame and leader use the core palette in render.go.
var (
	aviaryCard = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#F7F4FF")).
			Background(lipgloss.Color("#202A46"))
	aviaryCardSecondary = lipgloss.NewStyle().
				Foreground(lipgloss.Color("#B8C2E0")).
				Background(lipgloss.Color("#202A46"))
	aviaryCardSelected = lipgloss.NewStyle().
				Foreground(lipgloss.Color("#101426")).
				Background(lipgloss.Color("#63E6E2"))
	aviaryCardCanvas = lipgloss.NewStyle().Background(lipgloss.Color("#101426"))

	aviaryCaptureBand = lipgloss.NewStyle().
				Foreground(lipgloss.Color("#101426")).
				Background(lipgloss.Color("#63E6E2")).
				Bold(true)
	aviaryWorkingBand = lipgloss.NewStyle().
				Foreground(lipgloss.Color("#101426")).
				Background(lipgloss.Color("#B79CFF")).
				Bold(true)
	aviaryAttentionBand = lipgloss.NewStyle().
				Foreground(lipgloss.Color("#101426")).
				Background(lipgloss.Color("#FF8FA3")).
				Bold(true)
	aviaryAttentionMark = lipgloss.NewStyle().
				Foreground(lipgloss.Color("#101426")).
				Background(lipgloss.Color("#FFD166")).
				Bold(true)
	aviaryBoardsBand = lipgloss.NewStyle().
				Foreground(lipgloss.Color("#101426")).
				Background(lipgloss.Color("#FFD166")).
				Bold(true)
	aviaryFiledBand = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#101426")).
			Background(lipgloss.Color("#A9E5BB")).
			Bold(true)

	aviaryCyanText   = lipgloss.NewStyle().Foreground(lipgloss.Color("#63E6E2"))
	aviaryMistText   = lipgloss.NewStyle().Foreground(lipgloss.Color("#B8C2E0"))
	aviaryMangoText  = lipgloss.NewStyle().Foreground(lipgloss.Color("#FFD166"))
	aviaryVioletText = lipgloss.NewStyle().Foreground(lipgloss.Color("#B79CFF"))
	aviarySkyText    = lipgloss.NewStyle().Foreground(lipgloss.Color("#8EB8FF"))
	aviaryMintText   = lipgloss.NewStyle().Foreground(lipgloss.Color("#A9E5BB"))
)

type inboxSection struct {
	title, empty string
	rows         []inboxRow
}

func (m *Model) inboxSections() []inboxSection {
	captures := inboxSection{title: "Captures", empty: "No active Inbox cards.", rows: m.inboxCaptureRows()}
	if m.inboxTab != 0 {
		return []inboxSection{{title: "Filed", empty: "No filed Inbox cards yet.", rows: captures.rows}}
	}
	working := inboxSection{title: "Working", empty: "No active agents"}
	attention := inboxSection{title: "Needs attention", empty: "No sessions to review"}
	boards := inboxSection{title: "Recent boards", empty: "No recent boards"}
	if m.sessionSnapshot != nil {
		cutoff := m.opts.Now().Add(-recentCompletionWindow)
		doneNotes := inboxDoneNoteNames(m.sessionSnapshot.Sessions)
		for i := range m.sessionSnapshot.Sessions {
			view := &m.sessionSnapshot.Sessions[i]
			// Work whose board card sits in Done is finished and stays off the dashboard.
			if doneNotes[noteBaseName(view.NotePath)] {
				continue
			}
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

var wikiLinkTarget = regexp.MustCompile(`\[\[([^\]|#]+)`)

// inboxDoneNoteNames returns the note names linked from any card in a Done
// column of the boards that launched the given sessions. Boards are read once
// per call; an unreadable board simply contributes nothing.
func inboxDoneNoteNames(views []sessions.SessionView) map[string]bool {
	done := map[string]bool{}
	seen := map[string]bool{}
	for i := range views {
		boardPath, ok := boardPathFromCardKey(views[i].CardKey)
		if !ok || seen[boardPath] {
			continue
		}
		seen[boardPath] = true
		data, err := os.ReadFile(boardPath)
		if err != nil {
			continue
		}
		for _, column := range markdown.ParseBoard(string(data)).Columns {
			if !strings.EqualFold(strings.TrimSpace(column.Title), "done") {
				continue
			}
			for _, card := range column.Cards {
				for _, match := range wikiLinkTarget.FindAllStringSubmatch(card.Text, -1) {
					done[strings.TrimSpace(match[1])] = true
				}
			}
		}
	}
	return done
}

// boardPathFromCardKey parses "board:<path>#<line id>" into the board path.
func boardPathFromCardKey(key string) (string, bool) {
	rest, ok := strings.CutPrefix(key, "board:")
	if !ok {
		return "", false
	}
	if i := strings.LastIndex(rest, "#"); i >= 0 {
		rest = rest[:i]
	}
	return rest, rest != ""
}

func noteBaseName(path string) string {
	return strings.TrimSuffix(filepath.Base(path), ".md")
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
	accent     lipgloss.Style
	empty      string
	emptyStyle lipgloss.Style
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
			empty := inboxEmptyCopy(label)
			if symbol := inboxSectionSymbol(section.title); symbol != "" {
				empty = symbol + " " + empty
			}
			layout = append(layout, inboxBlock{
				height:     1,
				empty:      empty,
				emptyStyle: inboxEmptyStyle(section.title),
			})
			continue
		}
		columns := m.inboxWallColumns()
		for start := 0; start < len(section.rows); start += columns {
			end := min(start+columns, len(section.rows))
			block := inboxBlock{start: len(rows), end: len(rows) + end - start, height: inboxTileHeight}
			if start == 0 && section.title != "" {
				block.heading = section.title
				block.accent = inboxSectionBand(section.title)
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
		style := block.emptyStyle
		if style.GetForeground() == nil {
			style = aviaryMistText
		}
		return []string{m.paint(style, truncatePlain(block.empty, width))}
	}
	var lines []string
	if block.heading != "" {
		lines = append(lines, m.inboxSectionHeading(block.heading, block.accent, width))
	}
	columns := m.inboxWallColumns()
	tileWidth := inboxTileWidth(width, columns)
	var cells [][]string
	for i, row := range rows {
		cells = append(cells, m.inboxCardTile(row, block.start+i == m.inboxCursor, tileWidth))
	}
	return append(lines, strings.Split(joinInboxCardRow(cells, tileWidth, columns), "\n")...)
}

func inboxSectionBand(title string) lipgloss.Style {
	switch title {
	case "Captures":
		return aviaryCaptureBand
	case "Working":
		return aviaryWorkingBand
	case "Needs attention":
		return aviaryAttentionBand
	case "Recent boards":
		return aviaryBoardsBand
	case "Filed":
		return aviaryFiledBand
	}
	return prismLane
}

func inboxSectionSymbol(title string) string {
	switch title {
	case "Captures":
		return "●"
	case "Working":
		return "◆"
	case "Needs attention":
		return "!"
	case "Recent boards":
		return "▤"
	case "Filed":
		return "✓"
	}
	return ""
}

func inboxEmptyStyle(title string) lipgloss.Style {
	switch title {
	case "Captures":
		return aviaryCyanText
	case "Working":
		return aviaryVioletText
	case "Needs attention":
		return aviaryMangoText
	case "Recent boards":
		return aviarySkyText
	case "Filed":
		return aviaryMintText
	}
	return aviaryMistText
}

func inboxEmptyCopy(label string) string {
	switch label {
	case "No active Inbox cards.":
		return label + " Press n to add one, or b to jump to a board."
	case "No filed Inbox cards yet.":
		return label + " File an active card to keep its history here."
	case "Working · No active agents":
		return label + ". Start one from a card or open a session."
	case "Needs attention · No sessions to review":
		return label + ". Choose a card or board to keep work moving."
	case "Recent boards · No recent boards":
		return label + ". Press b to find or open a board."
	}
	return label
}

func (m *Model) inboxSectionHeading(title string, band lipgloss.Style, width int) string {
	label := title
	if symbol := inboxSectionSymbol(title); symbol != "" {
		label = symbol + " " + title
	}
	if title != "Needs attention" {
		return m.band(band, " "+label, width)
	}
	padded := padPlain(" "+label, width)
	if !m.color {
		return padded
	}
	marker, rest, ok := strings.Cut(padded, "!")
	if !ok {
		return m.paint(band, padded)
	}
	return m.paint(aviaryAttentionMark, marker+"!") + m.paint(band, rest)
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

// inboxCardSurface layers Inbox cards on the Midnight Aviary canvas: four
// content lines on an elevated surface plus an explicit blank canvas line.
// Selection replaces the surface with cyan and Night text while keeping the
// marker visible without color.
func (m *Model) inboxCardSurface(lines []string, selected bool, width int) []string {
	out := make([]string, 0, len(lines)+1)
	for index, line := range lines {
		style := aviaryCardSecondary
		if selected {
			style = aviaryCardSelected.Bold(true)
		} else {
			if index == 0 {
				style = aviaryCard.Bold(true)
			}
		}
		out = append(out, m.band(style, " "+line, width))
	}
	return append(out, m.band(aviaryCardCanvas, "", width))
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
	meta := []string{inboxAttributionLabel(m.inboxSessionAttribution(view))}
	if view.Provider != "" {
		meta = append(meta, display.SanitizeLine(view.Provider))
	}
	lines := []string{
		truncatePlain(inboxCardMarker(selected)+display.SanitizeLine(title), contentWidth),
		truncatePlain("   "+inboxSessionGlyph(view)+" "+display.SanitizeLine(status), contentWidth),
		truncatePlain("   "+strings.Join(meta, " · "), contentWidth),
		"",
	}
	return m.inboxSessionCardSurface(lines, selected, width, sessionViewStatusTone(view))
}

// inboxSessionCardSurface uses the turquoise highlight for a selected session
// card and its status surface otherwise, leaving the trailing blank row on the
// Inbox canvas.
func (m *Model) inboxSessionCardSurface(lines []string, selected bool, width int, tone agentStatusTone) []string {
	titleStyle, bodyStyle := agentCardSurfaceStyles(tone, selected)
	out := make([]string, 0, len(lines)+1)
	for index, line := range lines {
		style := bodyStyle
		if index == 0 {
			style = titleStyle
		}
		out = append(out, m.band(style, " "+line, width))
	}
	return append(out, m.band(aviaryCardCanvas, "", width))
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
	location := truncateInboxPathSuffix(display.SanitizeLine(filepath.Dir(boardPath)), max(1, contentWidth-5))
	titleLine := inboxCardMarker(selected) + display.SanitizeLine(title)
	if width < 68 && location != "" {
		// Narrow single-column walls can be vertically clipped by the mandatory
		// Active strip row; keep the location's final component discoverable with
		// the title instead of truncating it away behind the title.
		marker := inboxCardMarker(selected)
		folder := display.SanitizeLine(filepath.Base(filepath.Dir(boardPath)))
		if folder == "" || folder == "." {
			folder = location
		}
		suffix := " · " + folder
		suffixWidth := runewidth.StringWidth(suffix)
		titleBudget := contentWidth - runewidth.StringWidth(marker) - suffixWidth
		if titleBudget >= 4 {
			titleLine = marker + truncatePlain(display.SanitizeLine(title), titleBudget) + suffix
		} else {
			titleLine += suffix
		}
	}
	lines := []string{
		truncatePlain(titleLine, contentWidth),
		truncatePlain("   ▤ "+location, contentWidth),
		"",
		"",
	}
	return m.inboxCardSurface(lines, selected, width)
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
