package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/mattn/go-runewidth"

	"crow/tui/internal/display"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
)

// Flight Deck result accents extend the Midnight Aviary palette for palette
// kind variety without changing the shared palette constants.
const (
	flightSky  = "#8EB8FF"
	flightMint = "#A9E5BB"
)

var (
	flightRowTitle    = lipgloss.NewStyle().Foreground(lipgloss.Color(midnightPaper)).Bold(true)
	flightRowDetail   = lipgloss.NewStyle().Foreground(lipgloss.Color(midnightMist))
	flightRowPath     = lipgloss.NewStyle().Foreground(lipgloss.Color(midnightMist))
	flightRowRecent   = lipgloss.NewStyle().Foreground(lipgloss.Color(flightMint)).Bold(true)
	flightRowBoard    = lipgloss.NewStyle().Foreground(lipgloss.Color(midnightCyan)).Bold(true)
	flightRowCommand  = lipgloss.NewStyle().Foreground(lipgloss.Color(midnightViolet)).Bold(true)
	flightRowView     = lipgloss.NewStyle().Foreground(lipgloss.Color(flightSky)).Bold(true)
	flightRowNote     = lipgloss.NewStyle().Foreground(lipgloss.Color(flightMint)).Bold(true)
	flightRowRecovery = lipgloss.NewStyle().Foreground(lipgloss.Color(midnightCoral)).Bold(true)
	flightRowReason   = lipgloss.NewStyle().Foreground(lipgloss.Color(midnightMango)).Bold(true)
)

const (
	// paletteRecentOpeningLimit is the short Recent Boards section shown with
	// an empty query. Recents beyond it stay searchable.
	paletteRecentOpeningLimit = 5
	// paletteDiscoveryBatchSize bounds one off-goroutine discovery batch so
	// key handling stays responsive between batches.
	paletteDiscoveryBatchSize = 64
)

// paletteDiscoveryMsg reports one batch of authorized board discovery.
type paletteDiscoveryMsg struct {
	generation int
	items      []paletteItem
	scanned    int
	total      int
	found      int
	rest       []string
	done       bool
	canceled   bool
}

func (m *Model) openPalette() tea.Cmd {
	return m.openPaletteSurface(false)
}

// openBoardJump opens the palette surface restricted to Kanban board
// destinations. It is the Inbox quick-jump list, backed by the same
// background discovery and pre-activation marker check as the palette.
func (m *Model) openBoardJump() tea.Cmd {
	return m.openPaletteSurface(true)
}

func (m *Model) openPaletteSurface(boardsOnly bool) tea.Cmd {
	m.cancelPaletteDiscovery()
	m.paletteGen++
	m.palette = &paletteState{discoveryIndex: -1, boardsOnly: boardsOnly}
	m.palette.items = m.buildPaletteItems()
	m.palette.cursor = firstEnabledPaletteItem(m.rankedPaletteItems())
	m.mode = ModePalette
	return m.startPaletteDiscovery()
}

// isPaletteShortcut recognizes the terminal forms of the command palette
// chord: Ctrl+P, Command/Super+P, Ctrl+Shift+P (for remappers that swap
// Command and Control), and the terminal-friendly uppercase P. Option is
// reserved for text composition and never opens the palette.
func isPaletteShortcut(msg tea.KeyPressMsg) bool {
	if msg.Mod&tea.ModAlt != 0 {
		return false
	}
	isP := msg.Code == 'p' || msg.Code == 'P' || msg.Text == "p" || msg.Text == "P"
	if !isP {
		return false
	}
	mod := msg.Mod &^ (tea.ModCapsLock | tea.ModNumLock | tea.ModScrollLock)
	switch {
	case mod == 0:
		return msg.Code == 'P' || msg.Text == "P"
	case mod == tea.ModShift:
		return msg.Code == 'P' || msg.Text == "P"
	case mod&tea.ModCtrl != 0:
		return true
	case mod&tea.ModSuper != 0:
		return true
	case mod&tea.ModMeta != 0:
		return true
	default:
		return false
	}
}

func (m *Model) cancelPaletteDiscovery() {
	if m.paletteToken != nil {
		m.paletteToken.cancel()
		m.paletteToken = nil
	}
}

// startPaletteDiscovery snapshots the authorized Markdown paths that are not
// already represented by an open board or a recent entry. The first batch runs
// off the UI goroutine; BuildPaletteItems itself performs no vault-wide reads.
func (m *Model) startPaletteDiscovery() tea.Cmd {
	known := map[string]bool{}
	for _, item := range m.palette.items {
		if strings.HasPrefix(item.ID, "board:") {
			known[cleanPalettePath(strings.TrimPrefix(item.ID, "board:"))] = true
		}
	}
	paths := make([]string, 0, len(m.authorized))
	for _, path := range m.authorized {
		if !strings.EqualFold(filepath.Ext(path), ".md") {
			continue
		}
		if m.vaultExclusions.Excludes(path) {
			continue
		}
		if known[cleanPalettePath(path)] {
			continue
		}
		paths = append(paths, path)
	}
	m.palette.total = len(paths)
	if len(paths) == 0 {
		return nil
	}
	m.palette.scanning = true
	m.paletteToken = &paletteDiscoveryToken{}
	return m.paletteDiscoveryCmd(m.paletteGen, m.paletteToken, paths, 0, len(paths), 0, m.paletteBoardProbe())
}

func cleanPalettePath(path string) string {
	if canonical, err := canonicalPath(path); err == nil {
		return canonical
	}
	return filepath.Clean(path)
}

func (m *Model) paletteDiscoveryCmd(generation int, token *paletteDiscoveryToken, paths []string, scanned, total, found int, probe func(string) bool) tea.Cmd {
	if token == nil {
		return nil
	}
	return func() tea.Msg {
		msg := paletteDiscoveryMsg{generation: generation, scanned: scanned, total: total, found: found}
		count := min(paletteDiscoveryBatchSize, len(paths))
		for _, path := range paths[:count] {
			if token.cancelled() {
				msg.canceled = true
				return msg
			}
			if !probe(path) {
				continue
			}
			title := titleFor(path)
			msg.items = append(msg.items,
				paletteItem{ID: "board:" + path, Title: title, Detail: path, Kind: "Board", Enabled: true},
			)
			msg.found++
		}
		msg.scanned = scanned + count
		msg.rest = paths[count:]
		msg.done = len(msg.rest) == 0
		return msg
	}
}

func (m *Model) finishPaletteDiscovery(msg paletteDiscoveryMsg) tea.Cmd {
	if m.palette == nil || msg.generation != m.paletteGen {
		return nil
	}
	if msg.canceled {
		m.palette.scanning = false
		m.paletteToken = nil
		return nil
	}
	m.palette.scanned = msg.scanned
	m.palette.total = msg.total
	m.palette.found = msg.found
	if msg.done {
		m.palette.scanning = false
		m.paletteToken = nil
	} else {
		m.palette.scanning = true
	}
	if len(msg.items) > 0 {
		present := make(map[string]bool, len(m.palette.items))
		for _, item := range m.palette.items {
			present[item.ID] = true
		}
		extra := make([]paletteItem, 0, len(msg.items))
		for _, item := range msg.items {
			if present[item.ID] {
				continue
			}
			present[item.ID] = true
			extra = append(extra, item)
		}
		if len(extra) > 0 {
			at := m.palette.discoveryIndex + m.palette.discoveredCount
			m.palette.items = insertPaletteItems(m.palette.items, at, extra)
			m.palette.discoveredCount += len(extra)
			m.restorePaletteCursor()
		}
	}
	if msg.done || len(msg.rest) == 0 {
		return nil
	}
	return m.paletteDiscoveryCmd(msg.generation, m.paletteToken, msg.rest, msg.scanned, msg.total, m.palette.found, m.paletteBoardProbe())
}

func insertPaletteItems(items []paletteItem, at int, extra []paletteItem) []paletteItem {
	at = clamp(at, 0, len(items))
	out := make([]paletteItem, 0, len(items)+len(extra))
	out = append(out, items[:at]...)
	out = append(out, extra...)
	out = append(out, items[at:]...)
	return out
}

// restorePaletteCursor keeps a row the user chose with the arrow keys while
// background results arrive. Without a manual choice it highlights the first
// enabled result of the current query.
func (m *Model) restorePaletteCursor() {
	if m.palette == nil {
		return
	}
	items := m.rankedPaletteItems()
	if m.palette.highlightID != "" {
		for index, item := range items {
			if item.ID == m.palette.highlightID && item.Enabled {
				m.palette.cursor = index
				return
			}
		}
	}
	m.palette.cursor = firstEnabledPaletteItem(items)
}

func (m *Model) openPaletteWithQuery(query string) tea.Cmd {
	cmd := m.openPalette()
	m.palette.query = query
	m.palette.highlightID = ""
	m.palette.cursor = firstEnabledPaletteItem(m.rankedPaletteItems())
	return cmd
}

func (m *Model) paletteBoardProbe() func(string) bool {
	if m.paletteProbe != nil {
		return m.paletteProbe
	}
	return readablePaletteBoard
}

func readablePaletteBoard(path string) bool {
	snapshot, err := safeio.Read(path)
	return err == nil && markdown.IsKanbanBoard(snapshot.Text)
}

func firstEnabledPaletteItem(items []paletteItem) int {
	for index, item := range items {
		if item.Enabled {
			return index
		}
	}
	return 0
}

func duplicateCounts(values []string) map[string]int {
	counts := map[string]int{}
	for _, value := range values {
		counts[value]++
	}
	return counts
}

func (m *Model) buildPaletteItems() []paletteItem {
	var items []paletteItem
	add := func(item paletteItem) {
		if item.Kind == "" {
			item.Kind = "Command"
		}
		items = append(items, item)
	}
	command := func(id, title, detail string, enabled bool, reason string) {
		add(paletteItem{ID: id, Title: title, Detail: detail, Kind: "Command", Enabled: enabled, Reason: reason})
	}

	// Aggregate workflow views, filters and startup home are retired from
	// public runtime navigation. They remain reachable only through the
	// internal legacy ScreenWorkspace compatibility surface.
	legacyWorkspace := m.screen == ScreenWorkspace
	command("cmd:create-board", "Create New Board…", "Zero-column Obsidian Kanban file", true, "")
	command("cmd:add-file", "Add Markdown Files…", "Workspace membership", true, "")
	if m.screen == ScreenBoard || legacyWorkspace {
		command("cmd:focus-filter", "Focus Filter", "Select all text for replacement", true, "")
		clearEnabled := strings.TrimSpace(m.activeFilter()) != ""
		clearReason := ""
		if !clearEnabled {
			clearReason = "Filter is already empty"
		}
		command("cmd:clear-filter", "Clear Filter Text", "Keep the current board", clearEnabled, clearReason)
	} else {
		command("cmd:focus-filter", "Focus Filter", "Filter the focused card wall or board", true, "")
		command("cmd:clear-filter", "Clear Filter Text", "Keep the active view", false, "Inbox has no board filter")
	}
	if legacyWorkspace {
		savedEnabled := m.activeSavedFilter() != nil
		savedReason := ""
		if !savedEnabled {
			savedReason = "No saved view is active"
		}
		command("cmd:clear-saved-filter", "Clear Saved View", "Return to the parent view", savedEnabled, savedReason)
	}
	if m.screen == ScreenBoard && m.board != nil {
		saveEnabled := strings.TrimSpace(m.board.filter) != ""
		reason := ""
		if !saveEnabled {
			reason = "Filter is already empty"
		}
		command("cmd:save-board-view", "Save Current Filter as a View…", "Reusable board text view", saveEnabled, reason)
	} else if legacyWorkspace {
		command("cmd:save-filter", "Save Current Filter as a View…", "Named aggregate filter", true, "")
	}
	columnReason := "Open a standalone board to add a column"
	columnEnabled := m.screen == ScreenBoard && m.board != nil
	if columnEnabled && m.boardLock() != nil {
		columnEnabled = false
		columnReason = "Board is locked"
	}
	command("cmd:add-column", "Add Column…", "Append a level-two heading", columnEnabled, columnReason)
	jumpEnabled := columnEnabled && len(m.board.board.Columns) > 0
	jumpReason := columnReason
	if columnEnabled && !jumpEnabled {
		jumpReason = "This board has no columns"
	}
	command("cmd:jump-column", "Jump to Column", "Reveal a column and its first card", jumpEnabled, jumpReason)
	backEnabled := len(m.history) > 0
	backReason := ""
	if !backEnabled {
		backReason = "Nowhere to go back"
	}
	command("cmd:back", "Go Back to Previous Board", "Retrace boards and views", backEnabled, backReason)
	command("cmd:new-card", "New card", "Text card or backing note", true, "")
	command("cmd:automation-rules", "Rules and scripts…", "Inspect rules and edit plaintext sources", true, "")
	command("cmd:automation-bindings", "Review column bindings", "Rebind stale board-column automation selectors", true, "")
	newAgentEnabled := m.sessionsEnabled && m.screen == ScreenBoard && m.board != nil && m.boardLock() == nil
	newAgentReason := ""
	if !m.sessionsEnabled {
		newAgentReason = "Persistent agent sessions are unavailable"
	} else if m.screen != ScreenBoard || m.board == nil {
		newAgentReason = "Open a standalone Kanban board first"
	} else if lock := m.boardLock(); lock != nil {
		newAgentReason = "Board is locked by " + lock.Owner
	}
	command("cmd:agent-new", "New agent session", "Create a linked card/note in this board · Space n a", newAgentEnabled, newAgentReason)
	intakeDetail := "Natural-language request · Space n w"
	if m.screen == ScreenBoard && m.board != nil {
		intakeDetail = "Natural-language request on " + display.SanitizeLine(m.board.title) + " · Space n w"
	}
	command("cmd:agent-intake", "New card with agent", intakeDetail, newAgentEnabled, newAgentReason)
	agentReason, agentEnabled := m.agentEligibility()
	command("cmd:agent-open", "Open agent session", "Focused card or task · Space Shift+A", agentEnabled, agentReason)
	joinEnabled := true
	joinReason := ""
	if _, err := m.agentTarget(); err != nil {
		joinEnabled = false
		joinReason = err.Error()
	}
	command("cmd:agent-join-prompt", "Join prompt…", "Snapshot into this card's joined items", joinEnabled, joinReason)
	command("cmd:agent-join-file", "Join file…", "Read-only reference context", joinEnabled, joinReason)
	command("cmd:agent-remove-join", "Remove last joined item", "", joinEnabled, joinReason)
	command("cmd:agent-clear-joins", "Clear joined items", "Source files are kept", joinEnabled, joinReason)
	if target, err := m.agentTarget(); err == nil && m.ws.AgentState.HasRestore(target) {
		command("cmd:agent-restore-joins", "Restore joined prompts", "From the last accepted T3 handoff", true, "")
	}
	command("cmd:agent-prompts-folder", "Set agent prompt folder…", m.promptFolder(), true, "")
	sessionEnabled := false
	sessionReason := joinReason
	if sessionEnabledTarget, err := m.agentTarget(); err == nil {
		sessionCount := len(m.ws.AgentState.Sessions(sessionEnabledTarget))
		sessionEnabled = sessionCount > 0
		if sessionEnabled {
			sessionReason = fmt.Sprintf("%d recorded conversation(s)", sessionCount)
		} else {
			sessionReason = "No earlier sessions for this card"
		}
	}
	command("cmd:agent-sessions", "Switch agent session…", "Provider-scoped history", sessionEnabled, sessionReason)
	activeDetail := fmt.Sprintf("%d live in Do/In Progress · %s or %s/%s", len(m.activeTabs), m.keybindings.PreviousTab, m.keybindings.NextTab, m.keybindings.TabList)
	command("cmd:active-tabs", "Active tabs…", activeDetail, true, "")
	command("cmd:agent-default-provider", "Set default agent provider…", m.agentDefaultProvider.Title(), true, "")
	command("cmd:new-markdown", "New Markdown card", "Empty note referenced by a card", true, "")
	command("cmd:add-vault", "Add vault folder", "Authorized discovery", true, "")
	command("cmd:open-board-prompt", "Open Obsidian board", "Explicit board", true, "")
	command("cmd:inbox", "Inbox", "Active and filed captures", true, "")
	command("cmd:linkage", "Linkage history", "Import and open references", true, "")
	command("cmd:link-import", "Import Linkage history", "Read the preferences plist", true, "")
	command("cmd:set-capture-folder", "Set Inbox capture folder", "Backing notes and filed cards", true, "")
	command("cmd:refresh", "Refresh from disk", "", true, "")
	command("cmd:help", "Keyboard help", "", true, "")
	command("cmd:quit", "Quit Crow", "", true, "")
	if card := m.focusedCard(); card != nil && m.screen == ScreenWorkspace {
		command("cmd:remove-membership", "Remove from workspace", card.Filename, true, "")
		command("cmd:relocate", "Relocate membership", card.Filename, true, "")
	}

	if legacyWorkspace {
		for _, name := range viewNames {
			add(paletteItem{ID: "view:" + name, Title: name, Kind: "View", Enabled: true})
		}

		names := make([]string, 0, len(m.ws.Filters))
		for _, filter := range m.ws.Filters {
			names = append(names, filter.Name)
		}
		counts := duplicateCounts(names)
		for _, filter := range m.ws.Filters {
			detail := ""
			if counts[filter.Name] > 1 {
				detail = filter.ParentOr("All work")
			}
			add(paletteItem{ID: "filter:" + filter.ID, Title: filter.Name, Detail: detail, Kind: "Filter", Enabled: true})
			command("filter-edit:"+filter.ID, "Edit saved view: "+filter.Name+"…", detail, true, "")
			command("filter-rename:"+filter.ID, "Rename saved view: "+filter.Name+"…", filter.ID, true, "")
			command("filter-remove:"+filter.ID, "Remove saved view: "+filter.Name, "Keeps notes and board files", true, "")
		}
	}

	viewNamesByLabel := make([]string, 0, len(m.ws.StandaloneViews))
	for _, view := range m.ws.StandaloneViews {
		viewNamesByLabel = append(viewNamesByLabel, view.Name)
	}
	viewCounts := duplicateCounts(viewNamesByLabel)
	for _, view := range m.ws.StandaloneViews {
		detail := titleFor(view.BoardPath)
		if viewCounts[view.Name] > 1 {
			detail = titleFor(view.BoardPath) + " · " + view.BoardPath
		}
		add(paletteItem{ID: "sview:" + view.ID, Title: view.Name, Detail: detail, Kind: "View", Enabled: true})
		command("sview-edit:"+view.ID, "Edit saved board view: "+view.Name+"…", detail, true, "")
		command("sview-rename:"+view.ID, "Rename saved board view: "+view.Name+"…", titleFor(view.BoardPath), true, "")
		command("sview-remove:"+view.ID, "Remove saved board view: "+view.Name, "Keeps the board file", true, "")
	}

	seenBoards := map[string]bool{}
	addBoard := func(path, title string, recentRank int) {
		clean := filepath.Clean(path)
		if m.vaultExclusions.Excludes(path) || seenBoards[clean] {
			return
		}
		seenBoards[clean] = true
		recent := recentRank >= 0
		enabled := true
		reason := ""
		if !readablePaletteBoard(path) {
			enabled = false
			reason = "File unavailable or no longer a Kanban board"
		}
		if strings.TrimSpace(title) == "" {
			title = titleFor(path)
		}
		detail := path
		if recent {
			detail = "Recent · " + path
		}
		add(paletteItem{
			ID: "board:" + path, Title: title, Detail: detail, Kind: "Board",
			Enabled: enabled, Reason: reason, Recent: recent, RecentRank: recentRank,
		})
		if !recent {
			command("board-close:"+path, "Close board: "+title, "The board file is kept", true, "")
			return
		}
		add(paletteItem{
			ID: "recent-remove:" + path, Title: "Remove from Recents: " + title,
			Detail: path, Kind: "Command", Enabled: true, Recent: true, RecentRank: recentRank,
		})
		if !enabled {
			add(paletteItem{
				ID: "recent-locate:" + path, Title: "Locate board: " + title,
				Detail: "Choose its new path", Kind: "Command", Enabled: true, Recent: true, RecentRank: recentRank,
			})
		}
	}
	for _, board := range m.ws.OpenBoards {
		addBoard(board.Path, board.Title, -1)
	}
	for index, recent := range m.ws.RecentBoards {
		addBoard(recent.Path, recent.Title, index)
	}
	// Authorized boards that Crow has never opened arrive from the background
	// discovery batch at this insertion point. Nothing here reads vault-wide
	// Markdown synchronously.
	if m.palette != nil {
		m.palette.discoveryIndex = len(items)
		m.palette.discoveredCount = 0
	}

	if m.screen == ScreenBoard && m.board != nil {
		counts := duplicateCounts(columnTitles(m.board.board))
		running := map[string]int{}
		for index, column := range m.board.board.Columns {
			running[column.Title]++
			title := column.Title
			if counts[column.Title] > 1 {
				title = strings.TrimSpace(title) + " · " + strconv.Itoa(running[column.Title])
			}
			add(paletteItem{
				ID:      "column:" + strconv.Itoa(column.ID),
				Title:   title,
				Detail:  "Column " + strconv.Itoa(index+1),
				Kind:    "Column",
				Enabled: true,
			})
		}
	}

	for _, vault := range m.ws.Vaults {
		command("vault-remove:"+vault.Path, "Remove vault authorization: "+titleFor(vault.Path), vault.Path, true, "")
	}
	for _, draft := range m.ws.Drafts {
		add(paletteItem{ID: "draft:" + draft.ID, Title: "Recover draft: " + titleFor(draft.TargetPath), Detail: draft.TargetPath, Kind: "Draft", Enabled: true})
	}
	for _, draft := range m.ws.AgentState.Drafts() {
		detail := draft.TargetPath
		if draft.TargetKind == "board" {
			detail = "Board task · " + detail
		}
		title := draft.Title
		if strings.TrimSpace(title) == "" {
			title = titleFor(draft.TargetPath)
		}
		add(paletteItem{ID: "agent-draft:" + draft.Key(), Title: "Recover agent draft: " + title, Detail: detail, Kind: "Draft", Enabled: true})
	}
	for _, path := range m.authorized {
		if !strings.EqualFold(filepath.Ext(path), ".md") {
			continue
		}
		if m.vaultExclusions.Excludes(path) {
			continue
		}
		// Workspace members are discoverable notes too; the aggregate board is
		// retired, so ordinary palette discovery/detail is how they stay reachable.
		add(paletteItem{ID: "note:" + path, Title: titleFor(path), Detail: path, Kind: "Note", Enabled: true})
	}
	return items
}

func columnTitles(board markdown.Board) []string {
	titles := make([]string, 0, len(board.Columns))
	for _, column := range board.Columns {
		titles = append(titles, column.Title)
	}
	return titles
}

func (m *Model) rankedPaletteItems() []paletteItem {
	if m.palette == nil {
		return nil
	}
	query := strings.TrimSpace(m.palette.query)
	items := append([]paletteItem(nil), m.palette.items...)
	if m.palette.boardsOnly {
		boards := make([]paletteItem, 0, len(items))
		for _, item := range items {
			if item.Kind == "Board" && strings.HasPrefix(item.ID, "board:") {
				boards = append(boards, item)
			}
		}
		items = boards
	}
	if query == "" {
		if m.palette.boardsOnly {
			// The quick-jump list shows every known board so a single key
			// followed by arrows or a short query reaches any of them.
			return items
		}
		// The opening list keeps the catalog order and a short Recent Boards
		// section. Authorized notes are search-only and older recents stay in
		// items so a nonempty query can find them.
		capped := make([]paletteItem, 0, len(items))
		for _, item := range items {
			if item.Kind == "Note" {
				continue
			}
			if item.Recent && item.RecentRank >= paletteRecentOpeningLimit {
				continue
			}
			capped = append(capped, item)
		}
		return capped
	}
	kindOrder := map[string]int{"Command": 0, "View": 1, "Filter": 2, "Board": 3, "Column": 4, "Note": 5, "Draft": 6}
	ranks := make(map[string]int, len(items))
	var filtered []paletteItem
	for _, item := range items {
		if rank, ok := paletteRank(query, item.Title); ok {
			ranks[item.ID] = rank
			filtered = append(filtered, item)
		}
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		left, right := filtered[i], filtered[j]
		if ranks[left.ID] != ranks[right.ID] {
			return ranks[left.ID] < ranks[right.ID]
		}
		if kindOrder[left.Kind] != kindOrder[right.Kind] {
			return kindOrder[left.Kind] < kindOrder[right.Kind]
		}
		return strings.ToLower(left.Title) < strings.ToLower(right.Title)
	})
	return filtered
}

func paletteRank(query, title string) (int, bool) {
	query = strings.ToLower(strings.TrimSpace(query))
	title = strings.ToLower(strings.TrimSpace(title))
	if query == "" {
		return 0, true
	}
	if title == query {
		return 0, true
	}
	if strings.HasPrefix(title, query) {
		return 1, true
	}
	words := strings.Fields(query)
	all := true
	for _, word := range words {
		if !strings.Contains(title, word) {
			all = false
			break
		}
	}
	if all {
		return 2, true
	}
	cursor := 0
	for _, r := range query {
		if r == ' ' {
			continue
		}
		found := strings.IndexRune(title[cursor:], r)
		if found < 0 {
			return 0, false
		}
		cursor += found + len(string(r))
	}
	return 3, true
}

func (m *Model) handlePaletteKey(msg tea.KeyPressMsg) tea.Cmd {
	if m.palette == nil {
		m.mode = ModeNormal
		return nil
	}
	if msg.Code == tea.KeyEscape {
		m.cancelPaletteDiscovery()
		m.mode = ModeNormal
		m.palette = nil
		return nil
	}
	items := m.rankedPaletteItems()
	if msg.Code == tea.KeyEnter {
		if len(items) == 0 {
			return nil
		}
		item := items[clamp(m.palette.cursor, 0, len(items)-1)]
		if !item.Enabled {
			if item.Reason != "" {
				m.setMessage(item.Reason, false)
			}
			return nil
		}
		if item.Kind == "Board" {
			if reason, ok := m.revalidatePaletteBoard(item.ID); !ok {
				m.palette.notice = "Board changed before opening. Choose another result."
				m.setMessage("Board changed before opening: "+reason+". Choose another result.", true)
				return nil
			}
		}
		m.cancelPaletteDiscovery()
		m.palette = nil
		m.mode = ModeNormal
		return m.dispatchPalette(item.ID)
	}
	if msg.Mod&tea.ModCtrl != 0 {
		if msg.Code == 'u' {
			m.palette.query = ""
			m.palette.highlightID = ""
			m.palette.notice = ""
			m.palette.cursor = firstEnabledPaletteItem(m.rankedPaletteItems())
		}
		return nil
	}
	switch msg.Code {
	case tea.KeyUp:
		m.movePaletteCursor(items, -1)
	case tea.KeyDown:
		m.movePaletteCursor(items, 1)
	case tea.KeyBackspace:
		runes := []rune(m.palette.query)
		if len(runes) > 0 {
			m.palette.query = string(runes[:len(runes)-1])
			m.palette.highlightID = ""
			m.palette.notice = ""
			m.palette.cursor = firstEnabledPaletteItem(m.rankedPaletteItems())
		}
	default:
		if msg.Text != "" {
			m.palette.query += msg.Text
			m.palette.highlightID = ""
			m.palette.notice = ""
			m.palette.cursor = firstEnabledPaletteItem(m.rankedPaletteItems())
		}
	}
	return nil
}

// revalidatePaletteBoard rechecks a board's marker immediately before
// activation. A target that changed while discovery was arriving is disabled
// with a reason instead of being opened, so the user must choose again.
func (m *Model) revalidatePaletteBoard(id string) (string, bool) {
	path := strings.TrimPrefix(id, "board:")
	if readablePaletteBoard(path) {
		return "", true
	}
	const reason = "File unavailable or no longer a Kanban board"
	for index := range m.palette.items {
		if m.palette.items[index].ID == id {
			m.palette.items[index].Enabled = false
			m.palette.items[index].Reason = reason
			break
		}
	}
	return reason, false
}

func (m *Model) movePaletteCursor(items []paletteItem, direction int) {
	if len(items) == 0 {
		return
	}
	cursor := m.palette.cursor
	for step := 0; step < len(items); step++ {
		cursor = (cursor + direction + len(items)) % len(items)
		if items[cursor].Enabled {
			m.palette.cursor = cursor
			m.palette.highlightID = items[cursor].ID
			m.palette.notice = ""
			return
		}
	}
}

func (m *Model) dispatchPalette(id string) tea.Cmd {
	legacyWorkspace := m.screen == ScreenWorkspace
	switch {
	case strings.HasPrefix(id, "view:"):
		if legacyWorkspace {
			m.setView(strings.TrimPrefix(id, "view:"))
		}
	case strings.HasPrefix(id, "filter:"):
		if legacyWorkspace {
			m.setView(strings.TrimPrefix(id, "filter:"))
		}
	case strings.HasPrefix(id, "filter-edit:"):
		if legacyWorkspace {
			m.beginEditFilter(strings.TrimPrefix(id, "filter-edit:"))
		}
	case strings.HasPrefix(id, "filter-rename:"):
		if !legacyWorkspace {
			return nil
		}
		filterID := strings.TrimPrefix(id, "filter-rename:")
		name := filterID
		if filter, ok := m.ws.Filters.ByID(filterID); ok {
			name = filter.Name
		}
		m.openPrompt("rename-filter", "Rename saved view", name, "Duplicate names are allowed; identity is the stable ID.")
		m.prompt.pendingID = filterID
	case strings.HasPrefix(id, "filter-remove:"):
		if !legacyWorkspace {
			return nil
		}
		filterID := strings.TrimPrefix(id, "filter-remove:")
		m.confirm = &confirmState{
			title:  "Remove saved view",
			body:   "Remove this saved filter definition? Notes and board files are not changed.",
			action: "remove-filter:" + filterID,
		}
		m.mode = ModeConfirm
	case strings.HasPrefix(id, "sview:"):
		m.applyStandaloneView(strings.TrimPrefix(id, "sview:"))
	case strings.HasPrefix(id, "sview-edit:"):
		m.beginEditStandaloneView(strings.TrimPrefix(id, "sview-edit:"))
	case strings.HasPrefix(id, "sview-rename:"):
		viewID := strings.TrimPrefix(id, "sview-rename:")
		name := ""
		if view, ok := m.ws.StandaloneView(viewID); ok {
			name = view.Name
		}
		m.openPrompt("rename-sview", "Rename saved board view", name, "Only the saved name changes; the board file is untouched.")
		m.prompt.pendingID = viewID
	case strings.HasPrefix(id, "sview-remove:"):
		viewID := strings.TrimPrefix(id, "sview-remove:")
		m.confirm = &confirmState{
			title:  "Remove saved board view",
			body:   "Remove this saved board view? The board file and its tasks are not changed.",
			action: "sview-remove:" + viewID,
		}
		m.mode = ModeConfirm
	case strings.HasPrefix(id, "recent-remove:"):
		path := strings.TrimPrefix(id, "recent-remove:")
		if m.ws.RemoveRecentBoard(path) && m.saveWorkspace() {
			m.setMessage("Removed the board from Recents. Its file was not changed.", false)
		}
	case strings.HasPrefix(id, "recent-locate:"):
		old := strings.TrimPrefix(id, "recent-locate:")
		m.openPrompt("locate-board", "Locate board", old, "Enter the board's current path. Its Kanban marker is validated before opening.")
		m.prompt.pendingID = old
	case strings.HasPrefix(id, "board-close:"):
		m.closeOpenBoard(strings.TrimPrefix(id, "board-close:"))
	case strings.HasPrefix(id, "board:"):
		if err := m.openBoard(strings.TrimPrefix(id, "board:"), true); err != nil {
			m.setMessage(err.Error(), true)
		}
	case strings.HasPrefix(id, "column:"):
		if m.board != nil {
			if columnID, err := strconv.Atoi(strings.TrimPrefix(id, "column:")); err == nil {
				m.selectBoardColumn(columnID)
			}
		}
	case strings.HasPrefix(id, "note:"):
		m.openVaultNote(strings.TrimPrefix(id, "note:"))
	case strings.HasPrefix(id, "vault-remove:"):
		path := strings.TrimPrefix(id, "vault-remove:")
		m.confirm = &confirmState{
			title:  "Remove vault authorization",
			body:   "Stop authorizing " + path + " for discovery and links? Its files are not deleted and existing memberships are kept.",
			action: "remove-vault:" + path,
		}
		m.mode = ModeConfirm
	case strings.HasPrefix(id, "agent-draft:"):
		return m.openRecoveredAgent(strings.TrimPrefix(id, "agent-draft:"))
	case strings.HasPrefix(id, "draft:"):
		target := strings.TrimPrefix(id, "draft:")
		for _, draft := range m.ws.Drafts {
			if draft.ID == target {
				m.openDraft(draft)
				return nil
			}
		}
		m.setMessage("That draft is no longer recorded.", false)
	default:
		switch id {
		case "cmd:create-board":
			m.beginNewBoard()
		case "cmd:add-file":
			m.openPrompt("add-file", "Add Markdown file", "", "Enter adds a membership; the source stays in place.")
		case "cmd:focus-filter":
			m.mode = ModeFilter
			m.filterSelectAll = true
		case "cmd:clear-filter":
			m.clearFilterText()
		case "cmd:clear-saved-filter":
			if m.activeSavedFilter() == nil {
				m.setMessage("No saved view is active.", false)
			} else {
				m.clearFilters()
			}
		case "cmd:save-filter":
			if m.screen == ScreenWorkspace {
				m.beginSaveFilter()
			}
		case "cmd:save-board-view":
			m.beginSaveBoardView()
		case "cmd:add-column":
			m.beginAddColumn()
		case "cmd:jump-column":
			m.beginJumpColumn()
		case "cmd:back":
			if m.screen == ScreenWorkspace || m.screen == ScreenBoard {
				return m.goBack()
			}
		case "cmd:add-vault":
			m.openPrompt("add-vault", "Add vault folder", "", "Authorized notes are indexed for links, not added as cards.")
		case "cmd:open-board-prompt":
			m.openPrompt("open-board", "Open Obsidian board", "", "Requires the kanban-plugin marker in front matter.")
		case "cmd:new-card":
			m.beginNewCard()
		case "cmd:automation-rules":
			m.openRuleReview()
		case "cmd:automation-bindings":
			m.openBindingReview()
		case "cmd:agent-new":
			_, cmd := m.runAgentAction("agent-new")
			return cmd
		case "cmd:agent-intake":
			_, cmd := m.runAgentAction("agent-intake")
			return cmd
		case "cmd:agent-open":
			_, cmd := m.runAgentAction("agent-open")
			return cmd
		case "cmd:agent-join-prompt":
			m.runAgentAction("join-prompt")
		case "cmd:agent-join-file":
			m.runAgentAction("join-file")
		case "cmd:agent-remove-join":
			m.runAgentAction("join-remove-last")
		case "cmd:agent-clear-joins":
			m.runAgentAction("join-clear")
		case "cmd:agent-restore-joins":
			m.runAgentAction("restore-joins")
		case "cmd:agent-prompts-folder":
			m.openPrompt("agent-prompts-folder", "Agent prompt folder", m.promptFolder(), "Markdown prompt files are listed in filename order. The built-in prompt always remains.")
		case "cmd:agent-sessions":
			m.openAgentSessionPicker()
		case "cmd:active-tabs":
			m.openActiveTabList()
		case "cmd:agent-default-provider":
			spec := agentSpec{}
			if resolved, err := m.agentSpecForSelection(); err == nil {
				spec = resolved
			}
			m.openAgentProviderPicker(agentProviderDefault, spec, nil, ModeNormal)
		case "cmd:new-markdown":
			m.beginNewMarkdownCard()
		case "cmd:inbox":
			return m.openInbox()
		case "cmd:linkage":
			m.openLinkage()
		case "cmd:link-import":
			m.importLinkage()
		case "cmd:set-capture-folder":
			m.openPrompt("set-capture-folder", "Inbox capture folder", m.ws.CaptureFolder, "Captured cards and filed notes are created here.")
		case "cmd:refresh":
			m.reloadCurrent()
		case "cmd:help":
			m.mode = ModeHelp
		case "cmd:quit":
			return m.quitModel()
		case "cmd:remove-membership":
			return m.runAction("remove-membership")
		case "cmd:relocate":
			return m.runAction("relocate")
		}
	}
	return nil
}

func (m *Model) paletteItemTitle(item paletteItem) string {
	title := display.SanitizeLine(item.Title)
	// Put the disabled reason before the path detail so narrow terminals keep
	// the actionable explanation visible instead of truncating it away.
	if !item.Enabled && item.Reason != "" {
		title += "  — " + display.SanitizeLine(item.Reason)
	}
	if item.Detail != "" {
		title += " · " + display.SanitizeLine(item.Detail)
	}
	return title
}

// paletteKindIcon gives each result kind a textual Flight Deck cue. These are
// plain glyphs so NO_COLOR keeps the same identification without color.
func paletteKindIcon(item paletteItem) rune {
	if item.Kind == "Draft" {
		return '!'
	}
	switch item.Kind {
	case "Board":
		return '▤'
	case "Command":
		return '›'
	case "View", "Column":
		return '◆'
	case "Note", "Filter":
		return '▣'
	}
	return '›'
}

func isPaletteIcon(r rune) bool {
	switch r {
	case '▤', '›', '◆', '▣', '!':
		return true
	}
	return false
}

func flightRowKindStyle(icon rune) lipgloss.Style {
	switch icon {
	case '▤':
		return flightRowBoard
	case '◆':
		return flightRowView
	case '▣':
		return flightRowNote
	case '!':
		return flightRowRecovery
	}
	return flightRowCommand
}

func paletteDetailIsPath(detail string) bool {
	if detail == "" || strings.Contains(detail, " · ") {
		return false
	}
	if strings.HasPrefix(detail, "/") || strings.HasPrefix(detail, "~/") || strings.HasPrefix(detail, "~\\") || strings.HasPrefix(detail, "…/") {
		return true
	}
	return strings.HasSuffix(strings.ToLower(detail), ".md") && (strings.Contains(detail, "/") || strings.Contains(detail, "\\"))
}

// paletteItemMeta separates the scannable label from path detail. Disabled
// reasons and the Recent marker come before the path so fitting a narrow line
// never drops the explanation to make room for an absolute path.
func paletteItemMeta(item paletteItem) (label, path string) {
	detail := display.SanitizeLine(strings.TrimSpace(item.Detail))
	if strings.HasPrefix(detail, "Recent · ") {
		detail = strings.TrimSpace(strings.TrimPrefix(detail, "Recent · "))
	}
	detailIsPath := item.Kind == "Board" || item.Kind == "Note" || paletteDetailIsPath(detail)
	if !item.Enabled {
		reason := display.SanitizeLine(item.Reason)
		if reason == "" {
			if detailIsPath {
				return "", detail
			}
			return detail, ""
		}
		label = "! " + reason
		if detailIsPath {
			return label, detail
		}
		return label, ""
	}
	if item.Recent && item.Kind == "Board" {
		return "Recent ·", detail
	}
	if detailIsPath {
		return "", detail
	}
	return detail, ""
}

// paletteDisplayPath replaces the user's home directory with ~ and
// middle-shortens long paths so the filename stays visible. It operates on
// sanitized text and measures runewidth cells for wide characters.
func paletteDisplayPath(path string, maxWidth int) string {
	clean := display.SanitizeLine(strings.TrimSpace(path))
	if clean == "" {
		return ""
	}
	if maxWidth <= 0 {
		maxWidth = 40
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		home = filepath.Clean(home)
		if cleanPath := filepath.Clean(clean); cleanPath == home {
			clean = "~"
		} else if strings.HasPrefix(cleanPath, home+string(filepath.Separator)) {
			clean = "~" + cleanPath[len(home):]
		}
	}
	if runewidth.StringWidth(clean) <= maxWidth && strings.Count(clean, string(filepath.Separator)) <= 2 {
		return clean
	}
	sep := string(filepath.Separator)
	parts := strings.Split(clean, sep)
	root := ""
	rest := parts
	if len(parts) > 0 {
		switch parts[0] {
		case "":
			root = sep
			rest = parts[1:]
		case "~":
			root = "~" + sep
			rest = parts[1:]
		}
	}
	names := make([]string, 0, len(rest))
	for _, name := range rest {
		if name != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return truncatePlain(root, maxWidth)
	}
	candidate := root + "…" + sep + names[len(names)-1]
	if len(names) >= 2 {
		two := root + "…" + sep + names[len(names)-2] + sep + names[len(names)-1]
		if runewidth.StringWidth(two) <= maxWidth {
			candidate = two
		}
	}
	if runewidth.StringWidth(candidate) > maxWidth {
		return truncatePlain(candidate, maxWidth)
	}
	return candidate
}

// paletteRow renders one result as a single plain, width-aware line. The
// frame sanitizes and fits it before dialogLine adds Aviary segment colors, so
// NO_COLOR output, paging and wide-character handling stay identical.
func (m *Model) paletteRow(item paletteItem, selected bool, width int) string {
	if width <= 0 {
		width = 100
	}
	marker := "  "
	if selected {
		marker = "▶ "
	}
	icon := paletteKindIcon(item)
	prefix := marker + string(icon) + " "
	title := display.SanitizeLine(item.Title)
	badge := "[" + display.SanitizeLine(item.Kind) + "]"
	label, path := paletteItemMeta(item)
	reserve := 0
	switch {
	case label != "":
		reserve = min(runewidth.StringWidth(label), 24)
	case path != "":
		reserve = 10
	}
	titleRoom := width - runewidth.StringWidth(prefix) - runewidth.StringWidth(badge) - 5 - reserve
	if titleRoom < 8 {
		titleRoom = 8
	}
	title = truncatePlain(title, titleRoom)
	var line strings.Builder
	line.WriteString(prefix)
	line.WriteString(title)
	line.WriteString(" · ")
	line.WriteString(badge)
	labelComplete := true
	if label != "" {
		separator := "  "
		room := width - runewidth.StringWidth(line.String()) - len(separator)
		if room <= 0 {
			labelComplete = false
		} else {
			line.WriteString(separator)
			piece := truncatePlain(label, room)
			line.WriteString(piece)
			labelComplete = piece == label
		}
	}
	if path != "" && labelComplete {
		connector := "  "
		if strings.HasPrefix(label, "Recent") {
			connector = " "
		}
		room := width - runewidth.StringWidth(line.String()) - len(connector)
		if room >= 10 {
			line.WriteString(connector)
			line.WriteString(paletteDisplayPath(path, room))
		}
	}
	return line.String()
}

// stylePaletteRow colors the sanitized, width-fitted result row produced by
// paletteRow. Selected rows are cyan bands handled by the frame before this
// runs; unselected rows keep colored title, kind and path segments.
func (m *Model) stylePaletteRow(line string) (string, bool) {
	if !strings.HasPrefix(line, "  ") {
		return "", false
	}
	rest := line[2:]
	icon, size := utf8.DecodeRuneInString(rest)
	if size == 0 || size >= len(rest) || rest[size] != ' ' || !isPaletteIcon(icon) {
		return "", false
	}
	kindStyle := flightRowKindStyle(icon)
	body := rest[size+1:]
	title := body
	badge := ""
	meta := ""
	if index := strings.Index(body, " · ["); index >= 0 {
		title = body[:index]
		badgePart := body[index+len(" · "):]
		if closeIndex := strings.Index(badgePart, "]"); closeIndex >= 0 {
			badge = badgePart[:closeIndex+1]
			meta = badgePart[closeIndex+1:]
		} else {
			badge = badgePart
		}
	}
	var out strings.Builder
	out.WriteString("  ")
	out.WriteString(m.paint(kindStyle, string(icon)))
	out.WriteByte(' ')
	out.WriteString(m.paint(flightRowTitle, title))
	if badge != "" {
		out.WriteString(" · ")
		out.WriteString(m.paint(kindStyle, badge))
	}
	if meta != "" {
		separator := ""
		content := meta
		if strings.HasPrefix(content, "  ") {
			separator = "  "
			content = content[2:]
		}
		out.WriteString(separator)
		out.WriteString(m.stylePaletteMeta(content))
	}
	return out.String(), true
}

func (m *Model) stylePaletteMeta(content string) string {
	switch {
	case strings.HasPrefix(content, "! "):
		if index := strings.Index(content, "  "); index >= 0 {
			return m.paint(flightRowReason, content[:index]) +
				content[index:index+2] +
				m.paint(flightRowPath, content[index+2:])
		}
		return m.paint(flightRowReason, content)
	case strings.HasPrefix(content, "Recent ·"):
		const recent = "Recent ·"
		rest := content[len(recent):]
		return m.paint(flightRowRecent, recent) + m.paint(flightRowPath, rest)
	case content != "":
		return m.paint(flightRowPath, content)
	}
	return content
}
