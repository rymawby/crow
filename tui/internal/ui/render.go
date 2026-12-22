package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"

	"crow/tui/internal/agents"
	"crow/tui/internal/display"
	"crow/tui/internal/markdown"
)

// Midnight Aviary palette. These are the only colors the terminal interface
// uses; the native app keeps its own approved Prism tokens.
const (
	midnightNight    = "#101426"
	midnightElevated = "#202A46"
	midnightPaper    = "#F7F4FF"
	midnightMist     = "#B8C2E0"
	midnightCyan     = "#63E6E2"
	midnightCoral    = "#FF8FA3"
	midnightMango    = "#FFD166"
	midnightViolet   = "#B79CFF"
	midnightSky      = "#8EB8FF"
	midnightMint     = "#A9E5BB"
	midnightOrange   = "#FFB86B"
)

// laneBand builds a bright lane heading band. Bright accents always carry
// Night ink so headings read clearly against the quiet dark card bodies.
func laneBand(accent string) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(lipgloss.Color(midnightNight)).Background(lipgloss.Color(accent)).Bold(true)
}

var (
	prismTitle        = lipgloss.NewStyle().Foreground(lipgloss.Color(midnightCyan)).Background(lipgloss.Color(midnightNight)).Bold(true)
	prismFooter       = lipgloss.NewStyle().Foreground(lipgloss.Color(midnightPaper)).Background(lipgloss.Color(midnightNight))
	prismFooterKey    = lipgloss.NewStyle().Foreground(lipgloss.Color(midnightCyan)).Background(lipgloss.Color(midnightElevated)).Bold(true)
	prismMuted        = lipgloss.NewStyle().Foreground(lipgloss.Color(midnightMist))
	prismWarning      = lipgloss.NewStyle().Foreground(lipgloss.Color(midnightMango)).Bold(true)
	prismLane         = lipgloss.NewStyle().Foreground(lipgloss.Color(midnightPaper)).Background(lipgloss.Color(midnightElevated)).Bold(true)
	prismActiveLane   = laneBand(midnightCyan)
	prismLaneAccents  = []lipgloss.Style{laneBand(midnightSky), laneBand(midnightViolet), laneBand(midnightMango), laneBand(midnightMint), laneBand(midnightCoral)}
	prismLaneDone     = laneBand(midnightMint)
	prismLaneArchive  = laneBand(midnightMist)
	prismCard         = lipgloss.NewStyle().Foreground(lipgloss.Color(midnightPaper)).Background(lipgloss.Color(midnightElevated))
	prismCardTitle    = lipgloss.NewStyle().Foreground(lipgloss.Color(midnightPaper)).Background(lipgloss.Color(midnightElevated)).Bold(true)
	prismCardBody     = lipgloss.NewStyle().Foreground(lipgloss.Color(midnightMist)).Background(lipgloss.Color(midnightElevated))
	prismSelectedCard = lipgloss.NewStyle().Foreground(lipgloss.Color(midnightNight)).Background(lipgloss.Color(midnightCyan))
	prismCursor       = lipgloss.NewStyle().Background(lipgloss.Color(midnightCyan)).Foreground(lipgloss.Color(midnightNight))
	prismAccent       = lipgloss.NewStyle().Foreground(lipgloss.Color(midnightViolet)).Bold(true)
	prismInput        = lipgloss.NewStyle().Foreground(lipgloss.Color(midnightCyan)).Background(lipgloss.Color(midnightElevated)).Bold(true)
	prismAlert        = lipgloss.NewStyle().Foreground(lipgloss.Color(midnightCoral)).Bold(true)
)

// fitBlock fits a possibly ANSI-styled single line to an exact cell width
// without breaking escape sequences, preserving styles across split panes.
func fitBlock(value string, width int) string {
	if width <= 0 {
		return ""
	}
	if ansi.StringWidth(value) > width {
		value = ansi.Truncate(value, width, "")
	}
	if current := ansi.StringWidth(value); current < width {
		value += strings.Repeat(" ", width-current)
	}
	return value
}

// overlayCursorCell replaces the cell at col with a visible cursor glyph. The
// glyph may be ANSI-styled; the caller pads the result with fitBlock.
func overlayCursorCell(line string, col int, glyph string) string {
	if glyph == "" {
		return line
	}
	runes := []rune(line)
	if col < 0 {
		col = 0
	}
	for len(runes) <= col {
		runes = append(runes, ' ')
	}
	return string(runes[:col]) + glyph + string(runes[col+1:])
}

func (m *Model) View() tea.View {
	m.ensureVisible()
	content := m.render()
	view := tea.NewView(content)
	view.AltScreen = true
	view.WindowTitle = "Crow"
	if m.mode == ModeSession {
		if current, ok := m.currentSessionView(); ok {
			view.Cursor = m.sessionCursor(current)
			if m.sessionUsesMouse(current) {
				view.MouseMode = tea.MouseModeCellMotion
			}
		}
	}
	// The Active strip is clickable on every screen when tabs/overflow exist,
	// including session views whose child has not requested mouse reporting.
	if len(m.activeTabs) > 0 || m.activeTabsStale {
		view.MouseMode = tea.MouseModeCellMotion
	}
	return view
}

func (m *Model) render() string {
	switch m.mode {
	case ModeHelp:
		return m.renderHelp()
	case ModePalette:
		return m.renderPalette()
	case ModePrompt:
		return m.renderPrompt()
	case ModeConfirm:
		return m.renderConfirm()
	case ModeAction:
		return m.renderActionMenu()
	case ModeLeader:
		return m.renderLeader()
	case ModeLinks:
		return m.renderLinks()
	case ModeAgent:
		return m.renderAgent()
	case ModeAgentPrompts:
		return m.renderAgentPrompts()
	case ModeAgentPicker:
		return m.renderAgentPicker()
	case ModeBindings:
		return m.renderBindings()
	case ModeRules:
		return m.renderRules()
	case ModeScriptSplit:
		return m.renderScriptSplit()
	case ModeSession:
		return m.renderSession()
	case ModeNoteCollision:
		return m.renderNoteCollision()
	case ModeActiveTabs:
		return m.renderActiveTabs()
	case ModeDetail:
		return m.renderDetail()
	}
	if m.screen == ScreenBoard {
		return m.renderBoardScreen()
	}
	if m.screen == ScreenInbox {
		return m.renderInbox()
	}
	if m.screen == ScreenLinkage {
		return m.renderLinkage()
	}
	return m.renderWorkspaceScreen()
}

func (m *Model) bodyHeight() int {
	height := m.height
	if height <= 0 {
		height = 30
	}
	return max(3, height-4)
}

func (m *Model) ensureVisible() {
	if m.mode == ModeDetail {
		m.clampDetailScroll()
		return
	}
	if m.screen == ScreenInbox {
		// Inbox scroll is calculated from the mixed-height layout when drawn.
		return
	}
	rows := max(1, (m.bodyHeight()-2)/4)
	if m.screen == ScreenBoard && m.board != nil {
		columns := m.boardColumns()
		for len(m.board.scroll) < len(columns) {
			m.board.scroll = append(m.board.scroll, 0)
		}
		for index, cards := range columns {
			limit := max(0, len(cards)-rows)
			m.board.scroll[index] = clamp(m.board.scroll[index], 0, limit)
		}
		if m.board.selection.Col >= 0 && m.board.selection.Col < len(columns) {
			start := m.board.scroll[m.board.selection.Col]
			if m.board.selection.Row < start {
				start = m.board.selection.Row
			}
			if m.board.selection.Row >= start+rows {
				start = m.board.selection.Row - rows + 1
			}
			m.board.scroll[m.board.selection.Col] = clamp(start, 0, max(0, len(columns[m.board.selection.Col])-rows))
		}
		return
	}
	for len(m.scroll) < len(m.visibleWorkflows()) {
		m.scroll = append(m.scroll, 0)
	}
	for index := range m.visibleWorkflows() {
		cards := m.columnCards(index)
		limit := max(0, len(cards)-rows)
		m.scroll[index] = clamp(m.scroll[index], 0, limit)
	}
	if m.selection.Col >= 0 && m.selection.Col < len(m.visibleWorkflows()) {
		start := m.scroll[m.selection.Col]
		if m.selection.Row < start {
			start = m.selection.Row
		}
		if m.selection.Row >= start+rows {
			start = m.selection.Row - rows + 1
		}
		m.scroll[m.selection.Col] = clamp(start, 0, max(0, len(m.columnCards(m.selection.Col))-rows))
	}
}

func (m *Model) frame(title, status, body, footer string) string {
	width := m.width
	if width <= 0 {
		width = 100
	}
	height := m.height
	if height <= 0 {
		height = 30
	}
	bodyHeight := max(1, height-4)
	body = strings.TrimSuffix(body, "\n")
	bodyLines := strings.Split(body, "\n")
	if len(bodyLines) == 1 && bodyLines[0] == "" {
		bodyLines = nil
	}
	lines := make([]string, 0, height)
	title = strings.TrimPrefix(title, "✦ ")
	lines = append(lines, m.band(prismTitle, " ✦ "+title, width))
	lines = append(lines, m.activeStripLine(width))
	statusText := truncatePlain(display.SanitizeLine(status), width)
	if m.messageError && status != "" {
		statusText = m.paint(prismWarning, statusText)
	} else {
		statusText = m.paint(prismMuted, statusText)
	}
	lines = append(lines, statusText)
	for index := 0; index < bodyHeight; index++ {
		line := ""
		if index < len(bodyLines) {
			line = bodyLines[index]
			// Board rows contain only sanitized text and trusted Lip Gloss styles.
			if m.mode == ModeSession {
				// Session pane lines come from the host emulator and are
				// allowlist-sanitized before styling; preserve SGR/OSC8 styles.
				if strings.ContainsRune(line, '\x1b') {
					line = ansi.Truncate(line, width, "")
				} else {
					line = truncatePlain(display.SanitizeLine(line), width)
				}
			} else if m.mode != ModeNormal && m.mode != ModeFilter && m.mode != ModeLeader {
				line = truncatePlain(display.SanitizeLine(line), width)
				if strings.HasPrefix(line, "▶ ") {
					line = m.band(prismSelectedCard, line, width)
				} else {
					line = m.dialogLine(line, width)
				}
			}
		}
		lines = append(lines, line)
	}
	lines = append(lines, m.footerBand(footer, width))
	for len(lines) < height {
		lines = append(lines, "")
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	return strings.Join(lines, "\n")
}

func (m *Model) paint(style lipgloss.Style, text string) string {
	if !m.color || text == "" {
		return text
	}
	return style.Render(text)
}

func (m *Model) band(style lipgloss.Style, text string, width int) string {
	return m.paint(style, padPlain(display.SanitizeLine(text), width))
}

// footerBand turns each leading key into a compact cyan-on-elevated keycap.
// The sanitized plain text is fitted before styling, so key labels, exact cell
// widths and NO_COLOR output remain identical to the previous flat footer.
func (m *Model) footerBand(footer string, width int) string {
	plain := padPlain(display.SanitizeLine(" "+footer), width)
	if !m.color || plain == "" {
		return plain
	}
	groups := strings.Split(plain, "   ")
	var rendered strings.Builder
	for index, group := range groups {
		if index > 0 {
			rendered.WriteString(m.paint(prismFooter, "   "))
		}
		content := strings.TrimLeft(group, " ")
		rendered.WriteString(m.paint(prismFooter, group[:len(group)-len(content)]))
		if content == "" {
			continue
		}
		key, description, found := strings.Cut(content, " ")
		rendered.WriteString(m.paint(prismFooterKey, key))
		if found {
			rendered.WriteString(m.paint(prismFooter, " "+description))
		}
	}
	return rendered.String()
}

// dialogLine gives palette input, warnings and dialog headings their Midnight
// Aviary treatment after the frame has sanitized the plain text. Styling here
// keeps untrusted content sanitized while still reading as part of the system.
func (m *Model) dialogLine(line string, width int) string {
	if line == "" {
		return line
	}
	trimmed := strings.TrimLeft(line, " ")
	indent := line[:len(line)-len(trimmed)]
	switch {
	case trimmed == "":
		return line
	case strings.HasPrefix(trimmed, "✦ "):
		return indent + m.paint(prismAccent, trimmed)
	case strings.HasPrefix(trimmed, "> "):
		if !m.color {
			return line
		}
		return m.band(prismInput, line, width)
	case strings.HasPrefix(trimmed, "Warning: "):
		return indent + m.paint(prismWarning, trimmed)
	case strings.HasPrefix(trimmed, "Error: "):
		return indent + m.paint(prismAlert, trimmed)
	case strings.HasPrefix(trimmed, "Locked by "), strings.HasPrefix(trimmed, "Draft retained: "):
		return indent + m.paint(prismAlert, trimmed)
	case strings.HasPrefix(trimmed, "! "):
		return indent + m.paint(prismWarning, trimmed)
	}
	switch m.mode {
	case ModePalette:
		if styled, ok := m.stylePaletteRow(line); ok {
			return styled
		}
	case ModeAction:
		if styled, ok := m.styleActionRow(line); ok {
			return styled
		}
	case ModeLinks:
		if styled, ok := m.styleLinkRow(line); ok {
			return styled
		}
		if styled, ok := m.styleLinkChoiceRow(line); ok {
			return styled
		}
	case ModePrompt:
		if strings.HasPrefix(trimmed, "↑/↓ scroll choices") {
			return indent + m.paint(prismMuted, trimmed)
		}
	}
	return line
}

// styleActionRow gives unselected contextual-action rows the same Paper title
// and Mist detail hierarchy as palette results while preserving the textual
// (unavailable) suffix.
func (m *Model) styleActionRow(line string) (string, bool) {
	if !strings.HasPrefix(line, "  ") || len(line) <= 2 {
		return "", false
	}
	content := line[2:]
	suffix := ""
	if index := strings.Index(content, "  (unavailable)"); index >= 0 {
		suffix = content[index:]
		content = content[:index]
	}
	title, detail, found := strings.Cut(content, " · ")
	var out strings.Builder
	out.WriteString("  ")
	out.WriteString(m.paint(flightRowTitle, title))
	if found {
		out.WriteString(" · ")
		out.WriteString(m.paint(flightRowDetail, detail))
	}
	if suffix != "" {
		out.WriteString(m.paint(prismWarning, suffix))
	}
	return out.String(), true
}

// styleLinkRow colors an unselected wiki-link row: Cyan reference, status in
// Mint/Mango/Coral by meaning, and Mist path detail.
func (m *Model) styleLinkRow(line string) (string, bool) {
	if !strings.HasPrefix(line, "  [[") {
		return "", false
	}
	body := line[2:]
	end := strings.Index(body, "]]")
	if end < 0 {
		return "", false
	}
	reference := body[:end+2]
	rest := body[len(reference):]
	var out strings.Builder
	out.WriteString("  ")
	out.WriteString(m.paint(flightRowBoard, reference))
	pieces := strings.Split(rest, "  ")
	for index, piece := range pieces {
		if index > 0 {
			out.WriteString("  ")
		}
		if piece == "" {
			continue
		}
		style := flightRowDetail
		if index == 1 {
			switch piece {
			case "found":
				style = flightRowNote
			case "ambiguous":
				style = prismWarning
			default:
				style = flightRowRecovery
			}
		}
		out.WriteString(m.paint(style, piece))
	}
	return out.String(), true
}

// styleLinkChoiceRow colors an unselected explicit link target row while
// keeping the numbered textual marker and fragment.
func (m *Model) styleLinkChoiceRow(line string) (string, bool) {
	if !strings.HasPrefix(line, "  ") || len(line) <= 2 {
		return "", false
	}
	body := line[2:]
	dot := strings.Index(body, ". ")
	if dot <= 0 || dot > 2 {
		return "", false
	}
	for _, r := range body[:dot] {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	number := body[:dot+2]
	rest := body[dot+2:]
	label := rest
	fragment := ""
	if index := strings.Index(rest, "  #"); index >= 0 {
		label = rest[:index]
		fragment = rest[index:]
	}
	var out strings.Builder
	out.WriteString("  ")
	out.WriteString(m.paint(flightRowCommand, number))
	out.WriteString(m.paint(flightRowTitle, label))
	if fragment != "" {
		out.WriteString(m.paint(flightRowPath, fragment))
	}
	return out.String(), true
}

// laneAccent picks a deterministic bright heading band for the lane at its
// position in the board, so adjacent columns always differ and scrolling does
// not change a lane's identity. Active lanes keep their own accent with ●,
// leaving the cyan fill unique to the selected card. Unique Done and Archive
// lanes use Mint and Mist; duplicates keep position accents.
func laneAccent(position int, title string, duplicate bool) lipgloss.Style {
	if position < 0 {
		position = 0
	}
	style := prismLaneAccents[position%len(prismLaneAccents)]
	if !duplicate {
		switch strings.ToLower(strings.TrimSpace(title)) {
		case "done", "complete", "completed":
			style = prismLaneDone
		case "archive", "archived":
			style = prismLaneArchive
		}
	}
	return style
}

func (m *Model) laneHeader(text string, accent lipgloss.Style, width int) string {
	return m.band(accent, " "+text, width)
}

// cardSurface layers each card on its status surface. A selected card always
// uses the turquoise highlight; unselected cards keep their status tone.
func (m *Model) cardSurface(lines []string, selected bool, width int, tone agentStatusTone) []string {
	titleStyle, bodyStyle := agentCardSurfaceStyles(tone, selected)
	for index, line := range lines {
		style := bodyStyle
		if index == 0 {
			style = titleStyle
		}
		lines[index] = m.band(style, " "+line, width)
	}
	return append(lines, "")
}

func joinLanes(columns [][]string, width int) string {
	widths := make([]int, len(columns))
	for index := range widths {
		widths[index] = width
	}
	return joinLanesWidths(columns, widths)
}

// joinLanesWidths renders lanes at exact per-lane cell widths, preserving the
// 2-cell gap between lanes and keeping wide characters inside their lane.
func joinLanesWidths(columns [][]string, widths []int) string {
	var lanes []string
	gutter := strings.Repeat(" ", boardColumnGap)
	for index, column := range columns {
		if index > 0 {
			lanes = append(lanes, gutter)
		}
		width := 0
		if index < len(widths) {
			width = widths[index]
		}
		if width < 1 {
			width = 1
		}
		style := lipgloss.NewStyle().Width(width).MaxWidth(width)
		block := style.Render(strings.Join(column, "\n"))
		lanes = append(lanes, block)
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, lanes...)
}

func truncatePlain(value string, width int) string {
	if width <= 0 {
		return ""
	}
	if runewidth.StringWidth(value) <= width {
		return value
	}
	return runewidth.Truncate(value, width, "…")
}

func padPlain(value string, width int) string {
	if runewidth.StringWidth(value) >= width {
		return truncatePlain(value, width)
	}
	return value + strings.Repeat(" ", width-runewidth.StringWidth(value))
}

func wrapLine(value string, width int) []string {
	if width <= 0 {
		return []string{""}
	}
	if value == "" {
		return []string{""}
	}
	var result []string
	var builder strings.Builder
	current := 0
	for _, r := range value {
		cell := runewidth.RuneWidth(r)
		if current+cell > width && current > 0 {
			result = append(result, builder.String())
			builder.Reset()
			current = 0
		}
		builder.WriteRune(r)
		current += cell
	}
	result = append(result, builder.String())
	return result
}

func (m *Model) renderWorkspaceScreen() string {
	bodyHeight := m.bodyHeight()
	rows := max(1, (bodyHeight-2)/4)
	columns := m.visibleWorkflows()
	count := min(m.visibleColumnCount(), len(columns))
	start := clamp(m.colStart, 0, max(0, len(columns)-count))
	width := m.columnWidth()
	var rendered [][]string
	for index := start; index < start+count && index < len(columns); index++ {
		workflow := columns[index]
		cards := m.columnCards(index)
		active := index == m.selection.Col
		marker := "  "
		if active {
			marker = "● "
		}
		header := marker + workflow.Label() + fmt.Sprintf(" (%d)", len(cards))
		offset := 0
		if len(m.scroll) > index {
			offset = m.scroll[index]
		}
		if len(cards) > rows {
			header += fmt.Sprintf("  %d-%d", offset+1, min(offset+rows, len(cards)))
		}
		accent := laneAccent(index, workflow.Label(), false)
		lines := []string{m.laneHeader(header, accent, width), ""}
		if len(cards) == 0 {
			empty := "✦ — empty —"
			if m.hasActiveFilter() {
				empty = "⌕ no matches"
			}
			lines = append(lines, truncatePlain("  "+empty, width))
		} else {
			for row := offset; row < min(offset+rows, len(cards)); row++ {
				selected := active && row == m.selection.Row
				lines = append(lines, m.workspaceCardLines(cards[row], selected, width)...)
			}
		}
		rendered = append(rendered, lines)
	}
	body := joinLanes(rendered, width)
	if len(m.cards) > 0 && m.hasActiveFilter() && !m.anyCardsVisible() {
		panelWidth := min(m.width, 72)
		body = strings.Join([]string{
			m.band(prismWarning, "  No cards match the active filter.", panelWidth),
			m.band(prismCard, "  Ctrl+P → Clear Filter Text clears the text; Clear Saved View leaves the definition.", panelWidth),
			"",
			body,
		}, "\n")
	}
	if len(m.cards) == 0 && !m.hasActiveFilter() {
		panelWidth := min(m.width, 49)
		body = strings.Join([]string{
			m.band(prismLane, "  ✦ Add your first card", panelWidth),
			m.band(prismCard, "  a   Add a Markdown note", panelWidth),
			m.band(prismCard, "  o   Open a Kanban board", panelWidth),
			m.band(prismCard, "  n   Create a card", panelWidth),
			"",
			body,
		}, "\n")
	}
	title := "Crow · " + m.viewLabel()
	if m.view == allWork {
		title = "Crow · All work"
	}
	title += fmt.Sprintf(" · %d notes", len(m.cards))
	if len(m.ws.Vaults) > 0 {
		title += fmt.Sprintf(" · %d vaults", len(m.ws.Vaults))
	}
	if len(m.vaultUnavailable) == 1 {
		title += " · 1 vault unavailable"
	} else if len(m.vaultUnavailable) > 1 {
		title += fmt.Sprintf(" · %d vaults unavailable", len(m.vaultUnavailable))
	}
	status := m.statusLine()
	footer := "? help   Shift+←↑↓→ move   Enter open   Space leader   / filter   Ctrl+P palette"
	return m.frame(title, status, body, footer)
}

func (m *Model) workspaceCardLines(card Card, selected bool, width int) []string {
	marker := "  "
	if selected {
		marker = "▶ "
	}
	title := display.SanitizeLine(card.Projection.Title)
	if title == "" {
		title = display.SanitizeLine(card.Filename)
	}
	preview := display.SanitizeLine(card.Projection.Preview)
	var meta []string
	if indicator := m.workspaceCardIndicator(card); indicator != "" {
		meta = append(meta, indicator)
	}
	if card.Projection.Project != "" {
		meta = append(meta, card.Projection.Project)
	}
	meta = append(meta, card.Projection.Source)
	if len(card.Projection.Tags) > 0 {
		meta = append(meta, "#"+strings.Join(card.Projection.Tags, " #"))
	}
	if card.Locked != nil {
		meta = append(meta, "locked by "+card.Locked.Owner)
	}
	if card.Missing {
		preview = "missing · " + card.Err
		meta = append(meta, "file unavailable")
	}
	if card.Projection.Workflow != card.Status && card.Membership.Override == "" {
		meta = append(meta, "metadata mismatch")
	}
	if len(card.Projection.Warnings) > 0 {
		meta = append(meta, "metadata warning")
	}
	lines := []string{
		truncatePlain(marker+title, width),
		truncatePlain("   "+preview, width),
		truncatePlain("   "+strings.Join(meta, " · "), width),
	}
	if indicator := m.agentCardIndicator(card.Membership.ID, nil); indicator != "" {
		lines = append(lines, truncatePlain("   "+indicator, width))
	}
	if joined := m.agentJoinedLine(agents.Target{CardID: card.Membership.ID}, width); joined != "" {
		lines = append(lines, truncatePlain("   "+joined, width))
	}
	return m.cardSurface(lines, selected, width, m.agentCardStatusTone(card.Membership.ID, nil))
}

func (m *Model) statusLine() string {
	prefix := ""
	if summary := m.filterSummary(); summary != "" {
		prefix = summary + " · "
	}
	if m.message != "" {
		return prefix + m.message
	}
	if m.screen == ScreenBoard && m.board != nil {
		if item := m.selectedBoardItem(); item != nil {
			return prefix + "Focused board card: " + item.Text + " · " + m.board.path
		}
		return prefix + "No board card selected · " + m.board.path
	}
	if card := m.focusedCard(); card != nil {
		line := prefix + "Focused: " + card.Projection.Title + " · " + card.Status.Label() + " · " + card.Path
		if summary := m.agentJoinedSummary(agents.Target{CardID: card.Membership.ID}); summary != "Joined: none" {
			line += " · " + summary
		}
		return line
	}
	return prefix + fmt.Sprintf("%d notes · no card selected", len(m.cards))
}

func (m *Model) renderBoardScreen() string {
	if m.board == nil {
		return m.frame("Crow · Board", "No board is open.", "", "esc back")
	}
	columns := m.boardColumns()
	count, widths := boardColumnWidths(m.width, len(columns))
	count = min(count, len(columns))
	if len(widths) > count {
		widths = widths[:count]
	}
	start := clamp(m.board.colStart, 0, max(0, len(columns)-count))
	bodyHeight := m.bodyHeight()
	rows := max(1, (bodyHeight-2)/4)
	duplicateCount := map[string]int{}
	ordinals := make([]int, len(m.board.board.Columns))
	running := map[string]int{}
	for index, column := range m.board.board.Columns {
		duplicateCount[column.Title]++
		running[column.Title]++
		ordinals[index] = running[column.Title]
	}
	var rendered [][]string
	var renderedWidths []int
	for index := start; index < start+count && index < len(columns); index++ {
		laneWidth := widths[index-start]
		renderedWidths = append(renderedWidths, laneWidth)
		cards := columns[index]
		active := index == m.board.selection.Col
		marker := "  "
		if active {
			marker = "● "
		}
		title := m.board.board.Columns[index].Title
		duplicated := duplicateCount[title] > 1
		if duplicated {
			title = fmt.Sprintf("%s · %d", title, ordinals[index])
		}
		header := marker + title + fmt.Sprintf(" (%d)", len(cards))
		offset := 0
		if len(m.board.scroll) > index {
			offset = m.board.scroll[index]
		}
		if len(cards) > rows {
			header += fmt.Sprintf("  %d-%d", offset+1, min(offset+rows, len(cards)))
		}
		accent := laneAccent(index, m.board.board.Columns[index].Title, duplicated)
		lines := []string{m.laneHeader(header, accent, laneWidth), ""}
		if len(cards) == 0 {
			empty := "✦ — empty —"
			if strings.TrimSpace(m.board.filter) != "" {
				empty = "⌕ no matches"
			}
			lines = append(lines, truncatePlain("  "+empty, laneWidth))
		} else {
			for row := offset; row < min(offset+rows, len(cards)); row++ {
				selected := active && row == m.board.selection.Row
				lines = append(lines, m.boardCardLines(cards[row], selected, laneWidth)...)
			}
		}
		rendered = append(rendered, lines)
	}
	body := joinLanesWidths(rendered, renderedWidths)
	title := "Crow · Board · " + m.board.title
	if lock := m.boardLock(); lock != nil {
		title += " · LOCKED by " + lock.Owner
	}
	footer := "? help   Shift+←↑↓→ move   Enter open   Esc back   Ctrl+P palette"
	return m.frame(title, m.boardStatusLine(), body, footer)
}

func (m *Model) boardCardLines(item markdown.Item, selected bool, width int) []string {
	marker := "  "
	if selected {
		marker = "▶ "
	}
	check := ""
	if item.Checked {
		check = "✓ "
	}
	detail := ""
	if len(item.Details) > 0 {
		detail = item.Details[0]
	}
	meta := fmt.Sprintf("%d detail line(s)", len(item.Details))
	if indicator := m.boardTaskIndicator(0, item); indicator != "" {
		meta = indicator + " · " + meta
	}
	if lock := m.boardLock(); lock != nil {
		meta += " · locked by " + lock.Owner
	}
	lines := []string{
		truncatePlain(marker+check+display.SanitizeLine(item.Text), width),
		truncatePlain("   "+display.SanitizeLine(detail), width),
		truncatePlain("   "+meta, width),
	}
	if label := m.agentBoardItemIndicator(item); label != "" {
		lines = append(lines, truncatePlain("   "+label, width))
	}
	if joined := m.agentBoardItemJoinedLine(item, width); joined != "" {
		lines = append(lines, truncatePlain("   "+joined, width))
	}
	return m.cardSurface(lines, selected, width, m.agentBoardItemStatusTone(item))
}

func (m *Model) boardStatusLine() string {
	prefix := ""
	if summary := m.filterSummary(); summary != "" {
		prefix = summary + " · "
	}
	if m.message != "" {
		return prefix + m.message
	}
	if lock := m.boardLock(); lock != nil {
		return prefix + "Locked by " + lock.Owner + " (updated " + lock.Updated + "); reads and navigation work, writes are blocked."
	}
	item := m.selectedBoardItem()
	if item == nil {
		return prefix + fmt.Sprintf("%d board columns · no card selected · %s", len(m.board.board.Columns), m.board.path)
	}
	column := ""
	if m.board.selection.Col >= 0 && m.board.selection.Col < len(m.board.board.Columns) {
		column = m.board.board.Columns[m.board.selection.Col].Title
	}
	line := prefix + "Focused board card: " + item.Text + " · " + column + " · " + m.board.path
	if summary := m.agentJoinedSummary(m.agentTargetForBoardItem(*item)); summary != "Joined: none" {
		line += " · " + summary
	}
	return line
}

func (m *Model) renderDetail() string {
	if m.detail == nil {
		return m.frame("Crow", "No detail is open.", "", "esc back")
	}
	detail := m.detail
	bodyHeight := m.bodyHeight()
	isInbox := detail.inboxItem != nil || detail.kind == "inbox"
	var recovery []string
	if detail.lock != nil {
		recovery = append(recovery, "Locked by "+detail.lock.Owner+" · updated "+detail.lock.Updated+" · editing and moves are disabled")
	}
	if detail.draft != nil {
		recovery = append(recovery, "Draft retained: "+detail.draft.DraftPath)
	}
	for _, warning := range detail.warnings {
		recovery = append(recovery, "Warning: "+warning)
	}
	var details []string
	if detail.sourceURL != "" && !isInbox {
		details = append(details, "Source: "+detail.sourceURL)
	}
	var linkRows []string
	if len(detail.links) > 0 {
		found, ambiguous, missing := 0, 0, 0
		for _, link := range detail.links {
			switch link.status {
			case "found":
				found++
			case "ambiguous":
				ambiguous++
			default:
				missing++
			}
		}
		details = append(details, fmt.Sprintf("Links: %d found · %d ambiguous · %d missing", found, ambiguous, missing))
		for _, link := range detail.links {
			symbol := "!"
			switch link.status {
			case "found":
				symbol = "✓"
			case "ambiguous":
				symbol = "◆"
			}
			linkRows = append(linkRows, fmt.Sprintf("  %s [[%s]] → %s · %s", symbol, link.reference, link.status, link.detail))
		}
	}
	buildHeader := func(linkShow int) []string {
		var lines []string
		if m.message != "" {
			lines = append(lines, m.message)
		}
		if len(recovery) > 0 {
			lines = append(lines, "✦ Recovery")
			lines = append(lines, recovery...)
		}
		if len(details) > 0 || len(linkRows) > 0 {
			lines = append(lines, "✦ Details")
			lines = append(lines, details...)
			shown := min(linkShow, len(linkRows))
			lines = append(lines, linkRows[:shown]...)
			if remaining := len(linkRows) - shown; remaining > 0 {
				lines = append(lines, fmt.Sprintf("  … %d more link(s); press l", remaining))
			}
		}
		if isInbox {
			if len(details) == 0 && len(linkRows) == 0 {
				lines = append(lines, "✦ Details")
			}
		} else {
			lines = append(lines, "✦ Content")
		}
		return lines
	}
	headerBudget := max(2, bodyHeight-2)
	linkShow := min(3, len(linkRows))
	header := buildHeader(linkShow)
	for len(header) > headerBudget && linkShow > 0 {
		linkShow--
		header = buildHeader(linkShow)
	}
	content := m.detailLines()
	visible := max(1, bodyHeight-len(header))
	offset := clamp(detail.scroll, 0, max(0, len(content)-visible))
	detail.scroll = offset
	if detail.kind == "conflict" {
		content = append([]string(nil), content...)
		for index, line := range content {
			switch strings.TrimSpace(line) {
			case "CURRENT DISK VERSION", "RETAINED DRAFT":
				content[index] = "✦ " + line
			}
		}
	}
	var body strings.Builder
	for _, line := range header {
		body.WriteString(line)
		body.WriteString("\n")
	}
	for index := offset; index < min(offset+visible, len(content)); index++ {
		body.WriteString(content[index])
		body.WriteString("\n")
	}
	if len(content) > visible {
		body.WriteString(fmt.Sprintf("— lines %d-%d of %d —", offset+1, min(offset+visible, len(content)), len(content)))
	}
	title := "Crow · " + display.SanitizeLine(detail.title)
	if detail.kind == "conflict" {
		title = "Crow · Conflict — draft retained"
	}
	status := detail.subtitle
	if status != "" {
		status += " · "
	}
	status += detail.path
	footer := "esc back   j/k scroll"
	switch detail.kind {
	case "conflict":
		footer = "e reconcile draft   r reload disk (discard draft)   x discard draft   esc keep draft"
	case "draft":
		footer = "e reconcile against disk   x discard draft   j/k scroll   esc keep draft"
	case "board":
		if detail.editable {
			footer = "e edit card block   l links   j/k scroll   esc back"
		} else {
			footer = "l links   j/k scroll   esc back"
		}
	case "inbox":
		footer = "esc back   o open link   u source   1-9 open attachment   space actions   j/k scroll"
	default:
		if detail.editable {
			footer = "e edit   l links   a add to workspace   o open board   j/k scroll   esc back"
		} else {
			footer = "l links   a add to workspace   o open board   j/k scroll   esc back"
		}
	}
	return m.frame(title, status, body.String(), footer)
}

func (m *Model) renderHelp() string {
	body := strings.Join(m.helpLines(), "\n")
	return m.frame("Crow · Help", "Keyboard and installation reference", body, "? or esc close")
}

func (m *Model) renderPalette() string {
	items := m.rankedPaletteItems()
	width := m.width
	if width <= 0 {
		width = 100
	}
	var body strings.Builder
	query := ""
	if m.palette != nil {
		query = m.palette.query
	}
	body.WriteString("> " + query + "▏\n\n")
	start := 0
	if m.palette != nil && m.palette.cursor >= 6 {
		start = m.palette.cursor - 5
	}
	limit := max(1, m.bodyHeight()-4)
	for index := start; index < min(start+limit, len(items)); index++ {
		item := items[index]
		selected := m.palette != nil && index == m.palette.cursor
		body.WriteString(m.paletteRow(item, selected, width) + "\n")
	}
	title := "Crow · Command palette"
	status := "Type to search commands, boards, views and authorized notes."
	if m.palette != nil && m.palette.boardsOnly {
		title = "Crow · Jump to board"
		status = "Type to filter Kanban boards · enter opens"
	}
	scanning := m.palette != nil && m.palette.scanning
	if len(items) == 0 {
		if m.palette != nil && m.palette.boardsOnly {
			if scanning {
				body.WriteString("✦ Scanning authorized paths for Kanban boards…\n")
				body.WriteString("  Boards appear here as they are discovered; keep typing to narrow the list.\n")
			} else {
				body.WriteString("No Kanban boards are available. Esc closes the board jump.\n")
				body.WriteString("✦ Next: authorize a vault containing a Kanban board, or use Open Obsidian board.\n")
			}
		} else if scanning {
			body.WriteString("✦ Scanning authorized paths for Kanban boards…\n")
			body.WriteString("  Boards appear here as they are discovered; keep typing to narrow the list.\n")
		} else {
			body.WriteString("No matching destinations. Esc closes the palette.\n")
			body.WriteString("✦ Next: try a board title or command name; Ctrl+U clears the search.\n")
		}
	}
	if m.palette != nil {
		var hints []string
		if m.palette.notice != "" {
			hints = append(hints, m.palette.notice)
		}
		switch {
		case m.palette.scanning:
			hints = append(hints, fmt.Sprintf("Indexing authorized boards… %d/%d", m.palette.scanned, m.palette.total))
		case m.palette.total > 0:
			hints = append(hints, fmt.Sprintf("Indexed %d authorized Markdown files · %d board(s)", m.palette.total, m.palette.found))
		}
		if !m.palette.boardsOnly && query == "" && len(m.ws.RecentBoards) > paletteRecentOpeningLimit {
			hints = append(hints, fmt.Sprintf("showing %d of %d recents", paletteRecentOpeningLimit, len(m.ws.RecentBoards)))
		}
		if len(hints) > 0 {
			if m.palette.boardsOnly {
				status = strings.Join(hints, " · ") + " · type to filter"
			} else {
				status = strings.Join(hints, " · ") + " · type to search"
			}
		}
	}
	return m.frame(title, status, body.String(), "↑↓ move   enter open   esc close")
}

func (m *Model) renderPrompt() string {
	if m.prompt == nil {
		return m.frame("Crow", "No prompt is open.", "", "esc cancel")
	}
	if m.prompt.kind == "agent-intake" {
		return m.renderIntakePrompt()
	}
	runes := []rune(m.prompt.value)
	cursor := clamp(m.prompt.cursor, 0, len(runes))
	value := string(runes[:cursor]) + "▏" + string(runes[cursor:])
	body := "✦ " + m.prompt.title + "\n\n> " + value + "\n"
	if m.prompt.err != "" {
		body += "\nError: " + m.prompt.err + "\n"
	}
	if len(m.prompt.choices) > 0 {
		lines := strings.Split(m.prompt.hint, "\n")
		start := min(m.prompt.choiceScroll, len(lines)-1)
		end := min(len(lines), start+max(1, m.bodyHeight()-7))
		body += "\n" + strings.Join(lines[start:end], "\n") + "\n↑/↓ scroll choices"
	} else {
		body += "\n" + m.prompt.hint
	}
	return m.frame("Crow · "+m.prompt.title, "Enter confirms · Esc cancels", body, "enter confirm   esc cancel   ctrl+u clear")
}

func (m *Model) renderConfirm() string {
	if m.confirm == nil {
		return m.frame("Crow", "", "", "esc cancel")
	}
	body := wrapText(m.confirm.body, max(20, m.width-2))
	body += "\n\nEnter/y confirm   Esc/n cancel"
	return m.frame("Crow · "+m.confirm.title, "This action is explicit; source notes are never deleted silently.", body, "enter/y confirm   esc/n cancel")
}

func (m *Model) renderActionMenu() string {
	var body strings.Builder
	body.WriteString("✦ Contextual actions\n\n")
	if m.actionMenu != nil {
		visible := max(1, m.bodyHeight()-4)
		start := 0
		if m.actionMenu.cursor >= visible {
			start = m.actionMenu.cursor - visible + 2
		}
		for index := start; index < min(start+visible, len(m.actionMenu.items)); index++ {
			item := m.actionMenu.items[index]
			marker := "  "
			if index == m.actionMenu.cursor {
				marker = "▶ "
			}
			line := marker + item.Title
			if item.Detail != "" {
				line += " · " + item.Detail
			}
			if !item.Enabled {
				line += "  (unavailable)"
			}
			body.WriteString(line + "\n")
		}
	}
	return m.frame("Crow · Actions", "Workspace placement and board writes stay separate.", body.String(), "↑↓ move   enter choose   esc close")
}

func (m *Model) renderLinks() string {
	if m.links != nil && m.links.choosing {
		return m.renderLinkChooser()
	}
	var body strings.Builder
	body.WriteString("✦ Wiki links and embeds\n\n")
	items := m.linksItems()
	cursor := 0
	if m.links != nil {
		cursor = m.links.cursor
	}
	visible := max(1, m.bodyHeight()-5)
	start := 0
	if cursor >= visible {
		start = cursor - visible + 2
	}
	for index := start; index < min(start+visible, len(items)); index++ {
		item := items[index]
		marker := "  "
		if index == cursor {
			marker = "▶ "
		}
		line := fmt.Sprintf("%s[[%s]]  %s  %s", marker, item.reference, item.status, item.detail)
		if item.fragment != "" {
			line += "  #" + item.fragment
		}
		body.WriteString(line + "\n")
	}
	if len(items) == 0 {
		body.WriteString("No wiki links in this card.\n")
	}
	body.WriteString("\nAmbiguous links open an explicit chooser; missing links are not loaded from outside authorized paths.")
	return m.frame("Crow · Links", "Only workspace notes and authorized vault paths are resolved.", body.String(), "↑↓ move   enter open or choose   esc back")
}

func (m *Model) renderLinkChooser() string {
	var body strings.Builder
	link := m.links.choiceLink
	body.WriteString("✦ Choose an authorized target for [[" + display.SanitizeLine(link.reference) + "]]\n\n")
	choices := link.choices
	cursor := clamp(m.links.choiceCursor, 0, max(0, len(choices)-1))
	visible := max(1, m.bodyHeight()-5)
	start := 0
	if cursor >= visible {
		start = cursor - visible + 2
	}
	for index := start; index < min(start+visible, len(choices)); index++ {
		marker := "  "
		if index == cursor {
			marker = "▶ "
		}
		line := fmt.Sprintf("%s%d. %s", marker, index+1, display.SanitizeLine(choices[index].label))
		if link.fragment != "" {
			line += "  #" + display.SanitizeLine(link.fragment)
		}
		body.WriteString(line + "\n")
	}
	body.WriteString("\nOnly workspace notes and authorized vault paths are listed. Nothing is guessed or overwritten.")
	return m.frame("Crow · Choose link target", "This link has more than one authorized match.", body.String(), "↑↓ move   1-9 choose   enter open   esc cancel")
}

func wrapText(value string, width int) string {
	var lines []string
	for _, line := range strings.Split(value, "\n") {
		lines = append(lines, wrapLine(line, width)...)
	}
	return strings.Join(lines, "\n")
}
