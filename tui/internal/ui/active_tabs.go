package ui

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/mattn/go-runewidth"

	"crow/tui/internal/display"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
	"crow/tui/internal/sessions"
)

// activeTab is one committed active-agent-session tab derived from the
// selected standalone board and the live host snapshot. Identity is the
// canonical note/session key, never a board line id or title.
type activeTab struct {
	Order         int
	Number        int
	Key           string
	NotePath      string
	Title         string
	BoardPath     string
	CardText      string
	Column        string
	Provider      string
	Activity      string
	Mode          string
	Focus         string
	WorkingFolder string
	Project       string
	EditorLive    bool
	AgentLive     bool
	Interrupted   bool
}

type activeBoardRead struct {
	path       string
	generation int
	snapshot   safeio.Snapshot
	board      markdown.Board
	err        error
}

type activeStripHit struct {
	start    int
	end      int
	tabIndex int // -1 means open the active tab list / overflow
}

func (m *Model) setActiveBoardSource(path string, snapshot safeio.Snapshot, board markdown.Board) {
	m.activeBoardGeneration++
	m.activeBoardPath = path
	m.activeBoardSnapshot = snapshot
	m.activeBoard = board
	m.activeBoardLoaded = true
	m.activeBoardErr = ""
	m.recomputeActiveTabs()
}

func (m *Model) syncActiveBoardSourceFromCurrentBoard() {
	if m.board == nil {
		return
	}
	if m.activeBoardPath != "" && !samePathish(m.activeBoardPath, m.board.path) {
		return
	}
	m.setActiveBoardSource(m.board.path, m.board.snapshot, m.board.board)
}

func (m *Model) clearActiveBoardSource() {
	m.activeBoardGeneration++
	m.activeBoardPath = ""
	m.activeBoardSnapshot = safeio.Snapshot{}
	m.activeBoard = markdown.Board{}
	m.activeBoardLoaded = false
	m.activeBoardErr = ""
	m.recomputeActiveTabs()
}

// reloadActiveBoardSourceFromDisk re-reads only the selected board source for
// active-tab eligibility. It never changes screen, selection or source files.
func (m *Model) reloadActiveBoardSourceFromDisk() error {
	path := m.activeBoardPath
	if path == "" {
		m.recomputeActiveTabs()
		return nil
	}
	m.activeBoardGeneration++
	snapshot, err := safeio.Read(path)
	if err == nil && !markdown.IsKanbanBoard(snapshot.Text) {
		err = errors.New("the selected board no longer contains the Obsidian Kanban marker")
	}
	if err != nil {
		m.activeBoardLoaded = false
		m.activeBoardErr = err.Error()
		m.recomputeActiveTabs()
		return err
	}
	m.activeBoardSnapshot = snapshot
	m.activeBoard = markdown.ParseBoard(snapshot.Text)
	m.activeBoardLoaded = true
	m.activeBoardErr = ""
	m.recomputeActiveTabs()
	return nil
}

func (m *Model) applyActiveBoardRead(read *activeBoardRead) {
	if read == nil || read.path != m.activeBoardPath || read.generation != m.activeBoardGeneration {
		// A board edit, source switch or explicit reload happened after this
		// async read started; never let the older board restore an obsolete
		// tab projection/order/numbering.
		return
	}
	if read.err != nil {
		m.activeBoardLoaded = false
		m.activeBoardErr = read.err.Error()
	} else {
		m.activeBoardSnapshot = read.snapshot
		m.activeBoard = read.board
		m.activeBoardLoaded = true
		m.activeBoardErr = ""
	}
	m.recomputeActiveTabs()
}

func (m *Model) markActiveTabsHostUnavailable(reason string) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "session host unavailable"
	}
	m.activeTabsHostStale = true
	m.activeTabsHostError = reason
	m.recomputeActiveTabs()
}

// applySessionHostSnapshot records an authoritative host response and clears
// any stale/unavailable marker before recomputing the committed tabs.
func (m *Model) applySessionHostSnapshot(snapshot sessions.Snapshot) {
	m.activeTabsHostStale = false
	m.activeTabsHostError = ""
	m.activeTabsHostSeen = true
	m.updateSessionSnapshot(snapshot)
}

func (m *Model) recomputeActiveTabs() {
	m.activeTabsGeneration++
	m.activeTabsStale = false
	m.activeTabsStaleReason = ""
	if m.activeBoardPath == "" {
		m.activeTabs = nil
		m.activeTabsIssues = nil
		return
	}
	if m.activeTabsHostStale {
		m.activeTabs = nil
		m.activeTabsIssues = nil
		m.activeTabsStale = true
		m.activeTabsStaleReason = m.activeTabsHostError
		if m.activeTabsStaleReason == "" {
			m.activeTabsStaleReason = "session host unavailable"
		}
		return
	}
	if !m.activeBoardLoaded || m.activeBoardErr != "" {
		m.activeTabs = nil
		m.activeTabsIssues = nil
		m.activeTabsStale = true
		m.activeTabsStaleReason = "selected board unavailable"
		if m.activeBoardErr != "" {
			m.activeTabsStaleReason += ": " + m.activeBoardErr
		}
		return
	}
	tabs, issues := m.buildActiveTabs()
	m.activeTabs = tabs
	m.activeTabsIssues = issues
}

func provisionalWithoutLinkedCard(view sessions.SessionView) bool {
	if view.Kind != sessions.SessionKindProvisional {
		return false
	}
	return view.Intake == nil || !view.Intake.Associated || strings.TrimSpace(view.NotePath) == ""
}

func sessionMatchesNote(view sessions.SessionView, canonical string) bool {
	if canonical == "" {
		return false
	}
	expected := sessions.NoteKey(canonical)
	if strings.TrimSpace(view.Key) == expected {
		return true
	}
	return strings.TrimSpace(view.NotePath) != "" && sessions.NoteKey(view.NotePath) == expected
}

func (m *Model) hostSessionMatchesForNote(canonical string) []sessions.SessionView {
	if m.sessionSnapshot == nil || canonical == "" {
		return nil
	}
	var matches []sessions.SessionView
	for _, view := range m.sessionSnapshot.Sessions {
		if sessionMatchesNote(view, canonical) {
			matches = append(matches, view)
		}
	}
	return matches
}

func (m *Model) buildActiveTabs() ([]activeTab, []string) {
	boardPath := m.activeBoardPath
	var tabs []activeTab
	var issues []string
	seen := map[string]bool{}
	for _, column := range m.activeBoard.Columns {
		heading := strings.TrimSpace(column.Title)
		eligible := strings.EqualFold(heading, "Do") || strings.EqualFold(heading, "In Progress")
		for _, item := range column.Cards {
			tab, ok, issue := m.resolveActiveTabCard(boardPath, column, item, eligible, seen)
			if issue != "" {
				issues = append(issues, issue)
			}
			if ok {
				tabs = append(tabs, tab)
			}
		}
	}
	for index := range tabs {
		tabs[index].Order = index + 1
		if index < 9 {
			tabs[index].Number = index + 1
		} else {
			tabs[index].Number = 0
		}
	}
	return tabs, issues
}

func (m *Model) resolveActiveTabCard(boardPath string, column markdown.Column, item markdown.Item, eligible bool, seen map[string]bool) (activeTab, bool, string) {
	cardLabel := display.SanitizeLine(strings.TrimSpace(item.Text))
	if cardLabel == "" {
		cardLabel = "card"
	}
	path, linked, err := m.boardTaskLinkedNoteFor(boardPath, item)
	if !linked {
		if eligible {
			return activeTab{}, false, fmt.Sprintf("card %q has no linked note", cardLabel)
		}
		return activeTab{}, false, ""
	}
	if err != nil {
		if eligible {
			return activeTab{}, false, fmt.Sprintf("card %q: %s", cardLabel, display.SanitizeLine(err.Error()))
		}
		return activeTab{}, false, ""
	}
	canonical, err := canonicalPath(path)
	if err != nil {
		if eligible {
			return activeTab{}, false, fmt.Sprintf("card %q: note inaccessible: %s", cardLabel, display.SanitizeLine(err.Error()))
		}
		return activeTab{}, false, ""
	}
	matches := m.hostSessionMatchesForNote(canonical)
	if len(matches) == 0 {
		if eligible {
			return activeTab{}, false, fmt.Sprintf("card %q has no live agent session", cardLabel)
		}
		return activeTab{}, false, ""
	}
	if len(matches) > 1 {
		if eligible {
			return activeTab{}, false, fmt.Sprintf("card %q has ambiguous host sessions; not guessing", cardLabel)
		}
		return activeTab{}, false, ""
	}
	view := matches[0]
	if provisionalWithoutLinkedCard(view) {
		if eligible {
			return activeTab{}, false, fmt.Sprintf("card %q has a provisional session without an associated linked note", cardLabel)
		}
		return activeTab{}, false, ""
	}
	if view.Interrupted {
		if eligible {
			return activeTab{}, false, fmt.Sprintf("card %q session is interrupted; not attaching automatically", cardLabel)
		}
		return activeTab{}, false, ""
	}
	if !view.AgentLive {
		if eligible {
			return activeTab{}, false, fmt.Sprintf("card %q session is exited or not live", cardLabel)
		}
		return activeTab{}, false, ""
	}
	if strings.TrimSpace(view.Key) == "" {
		if eligible {
			return activeTab{}, false, fmt.Sprintf("card %q session has no usable stable identity", cardLabel)
		}
		return activeTab{}, false, ""
	}
	if !eligible {
		return activeTab{}, false, fmt.Sprintf("card %q is in column %q; only Do and In Progress are eligible", cardLabel, strings.TrimSpace(column.Title))
	}
	expected := sessions.NoteKey(canonical)
	if seen[expected] || seen[view.Key] {
		return activeTab{}, false, ""
	}
	seen[expected] = true
	seen[view.Key] = true
	title := strings.TrimSpace(view.Title)
	if title == "" {
		title = titleFor(canonical)
	}
	tab := activeTab{
		Key: view.Key, NotePath: canonical, Title: display.SanitizeLine(title),
		BoardPath: boardPath, CardText: cardLabel, Column: strings.TrimSpace(column.Title),
		Provider: view.Provider, Activity: string(view.Activity), Mode: view.Mode, Focus: view.Focus,
		WorkingFolder: view.WorkingFolder, Project: view.Project,
		EditorLive: view.EditorLive, AgentLive: view.AgentLive, Interrupted: view.Interrupted,
	}
	return tab, true, ""
}

// currentSessionViewForKey returns a live/cached host view by exact stable key.
func (m *Model) currentSessionViewForKey(key string) (sessions.SessionView, bool) {
	if m.sessionSnapshot == nil || key == "" {
		return sessions.SessionView{}, false
	}
	for _, view := range m.sessionSnapshot.Sessions {
		if view.Key == key {
			return view, true
		}
	}
	return sessions.SessionView{}, false
}

func (m *Model) currentActiveTabIndex() int {
	if m.mode != ModeSession || m.sessionKey == "" {
		return -1
	}
	view, ok := m.currentSessionView()
	key := m.sessionKey
	if ok {
		key = view.Key
	}
	for index, tab := range m.activeTabs {
		if tab.Key == key {
			return index
		}
	}
	return -1
}

func (m *Model) findActiveTabIndex(key string) int {
	if key == "" {
		return -1
	}
	for index, tab := range m.activeTabs {
		if tab.Key == key {
			return index
		}
	}
	return -1
}

func (m *Model) activateActiveTabIndex(index int) tea.Cmd {
	if index < 0 || index >= len(m.activeTabs) {
		return nil
	}
	return m.activateActiveTab(m.activeTabs[index])
}

func (m *Model) cycleActiveTab(delta int) tea.Cmd {
	if m.activeTabsStale {
		m.setMessage("Active tabs are unavailable (stale): "+display.SanitizeLine(m.activeTabsStaleReason)+". No session was attached.", true)
		return nil
	}
	if len(m.activeTabs) == 0 {
		reason := "No active agent tabs in Do or In Progress on the selected board."
		if len(m.activeTabsIssues) > 0 {
			reason = fmt.Sprintf("No active agent tabs (%d excluded). Open the Active list (%s) for reasons.", len(m.activeTabsIssues), m.keybindings.TabList)
		} else if m.activeBoardPath == "" {
			reason = "No active agent tabs: no board selected."
		}
		m.setMessage(reason, false)
		return nil
	}
	current := m.currentActiveTabIndex()
	target := 0
	if current < 0 {
		if delta < 0 {
			target = len(m.activeTabs) - 1
		}
	} else {
		target = (current + delta%len(m.activeTabs) + len(m.activeTabs)) % len(m.activeTabs)
		if target == current {
			return nil
		}
	}
	return m.activateActiveTabIndex(target)
}

func (m *Model) openActiveTabNumber(number int) tea.Cmd {
	if number < 1 || number > 9 {
		return nil
	}
	if m.activeTabsStale {
		m.setMessage("Active tabs are unavailable (stale): "+display.SanitizeLine(m.activeTabsStaleReason)+". No session was attached.", true)
		return nil
	}
	for index, tab := range m.activeTabs {
		if tab.Number == number {
			return m.activateActiveTabIndex(index)
		}
	}
	m.setMessage(fmt.Sprintf("No active tab numbered %d.", number), false)
	return nil
}

// activateActiveTab revalidates the selected board and live host session before
// attaching. A late change, exit or ambiguity stays on the current screen and
// never launches a replacement provider/editor.
func (m *Model) activateActiveTab(target activeTab) tea.Cmd {
	if m.activeTabsStale {
		m.setMessage("Active tabs are unavailable (stale): "+display.SanitizeLine(m.activeTabsStaleReason)+". No session was attached.", true)
		return nil
	}
	if m.mode == ModeSession && m.sessionKey == target.Key {
		return nil
	}
	if err := m.reloadActiveBoardSourceFromDisk(); err != nil {
		m.setMessage("Active tab unavailable: the selected board could not be read: "+display.SanitizeLine(err.Error())+". No session was attached.", true)
		return nil
	}
	client := m.sessionClient
	if client == nil {
		attached, ok := sessions.AttachExisting(m.sessionRoot)
		if !ok {
			m.markActiveTabsHostUnavailable("no running session host")
			m.setMessage("Active tab unavailable: no running session host. No provider or editor was started.", true)
			return nil
		}
		client = attached
		m.sessionClient = client
	}
	snapshot, err := client.Do(sessions.Request{Op: "snapshot"})
	if err != nil {
		m.markActiveTabsHostUnavailable("session host unavailable: " + err.Error())
		m.setMessage("Active tab unavailable: session host unavailable. No session was attached.", true)
		return nil
	}
	if snapshot.Error != "" {
		m.markActiveTabsHostUnavailable("session host unavailable: " + snapshot.Error)
		m.setMessage("Active tab unavailable: "+display.SanitizeLine(snapshot.Error)+". No session was attached.", true)
		return nil
	}
	m.sessionSnapshotVersion++
	m.applySessionHostSnapshot(snapshot.Snapshot)
	index := m.findActiveTabIndex(target.Key)
	if index < 0 || m.activeTabsStale {
		m.setMessage("Active tab "+display.SanitizeLine(target.Title)+" is no longer available (the card moved, the session exited or its identity became ambiguous). Staying on the current screen; no replacement was started.", true)
		return nil
	}
	tab := m.activeTabs[index]
	if tab.Key != target.Key || tab.NotePath != target.NotePath {
		m.setMessage("Active tab identity changed before attachment; staying on the current screen and not guessing.", true)
		return nil
	}
	m.activeTabActivationGeneration++
	attach, err := client.Do(sessions.Request{Op: "attach-agent", Key: tab.Key})
	if err != nil {
		m.markActiveTabsHostUnavailable("session host unavailable: " + err.Error())
		m.setMessage("Active tab unavailable: session host unavailable; staying on the current screen.", true)
		return nil
	}
	if attach.Error != "" {
		m.sessionSnapshotVersion++
		if refreshed, refreshErr := client.Do(sessions.Request{Op: "snapshot"}); refreshErr == nil && refreshed.Error == "" {
			m.applySessionHostSnapshot(refreshed.Snapshot)
		}
		m.setMessage("Active tab "+display.SanitizeLine(tab.Title)+" could not be attached: "+display.SanitizeLine(attach.Error)+". Staying on the current screen.", true)
		return nil
	}
	m.sessionSnapshotVersion++
	if attach.Snapshot.Sessions != nil {
		m.applySessionHostSnapshot(attach.Snapshot)
	}
	view, ok := m.currentSessionViewForKey(tab.Key)
	if !ok || view.Interrupted || !view.AgentLive {
		m.setMessage("Active tab "+display.SanitizeLine(tab.Title)+" is no longer live; staying on the current screen and not starting a replacement.", true)
		return nil
	}
	m.sessionKey = tab.Key
	m.mode = ModeSession
	m.sessionHistoryOpen = false
	m.sessionHistoryPos = 0
	m.syncSessionResize()
	if current, ok := m.currentSessionView(); ok {
		m.sessionWasEditorLive = current.EditorLive
		m.sessionWasKey = current.Key
	}
	return m.sessionPollCmd()
}

// --- Keybindings and shortcut matching -------------------------------------

func safeGlobalTabBinding(binding string) bool {
	value := strings.ToLower(strings.TrimSpace(binding))
	if value == "" || strings.ContainsAny(value, " \t") || value == "leader" {
		return false
	}
	for _, part := range strings.Split(value, "+") {
		switch part {
		case "ctrl", "control", "alt", "meta", "super", "cmd", "command", "shift", "hyper":
			return true
		}
	}
	// Function keys are unambiguous without a modifier.
	if strings.HasPrefix(value, "f") && len(value) > 1 {
		for _, r := range value[1:] {
			if r < '0' || r > '9' {
				return false
			}
		}
		return true
	}
	return false
}

func activeTabChord(msg tea.KeyPressMsg) (string, int, bool) {
	mod := msg.Mod &^ (tea.ModCapsLock | tea.ModNumLock | tea.ModScrollLock)
	if mod != tea.ModSuper|tea.ModShift {
		return "", 0, false
	}
	isBracket := func(candidates []rune, left bool) bool {
		for _, r := range candidates {
			if left && (r == '[' || r == '{') {
				return true
			}
			if !left && (r == ']' || r == '}') {
				return true
			}
		}
		return false
	}
	candidates := []rune{msg.Code, msg.ShiftedCode, msg.BaseCode}
	candidates = append(candidates, []rune(msg.Text)...)
	if isBracket(candidates, true) {
		return "prev", 0, true
	}
	if isBracket(candidates, false) {
		return "next", 0, true
	}
	digit := 0
	for _, r := range candidates {
		switch {
		case r >= '1' && r <= '9':
			digit = int(r - '0')
		case r >= '!' && r <= '(':
			digit = int(r - '!' + 1)
		}
		if digit > 0 {
			return "number", digit, true
		}
	}
	return "", 0, false
}

func (m *Model) activeTabNavigationBlocked() (bool, string) {
	if m.mode == ModeSession {
		if view, ok := m.currentSessionView(); ok {
			if view.Conflict != nil {
				return true, "Resolve the session conflict before switching active tabs."
			}
			if m.sessionHistoryOpen {
				return true, "Close session history before switching active tabs."
			}
		}
		return false, ""
	}
	switch m.mode {
	case ModeNormal, ModeActiveTabs:
		if m.mode == ModeNormal && m.screen == ScreenWorkspace && m.detail != nil && (m.detail.kind == "conflict" || m.detail.kind == "draft") {
			return true, "Resolve the retained draft or conflict before switching active tabs."
		}
		return false, ""
	case ModeDetail:
		if m.detail != nil && (m.detail.kind == "conflict" || m.detail.kind == "draft") {
			return true, "Resolve the retained draft or conflict before switching active tabs."
		}
		return false, ""
	case ModeScriptSplit:
		if m.script != nil && m.script.dirty() {
			return true, "Save or discard the script edit before switching active tabs."
		}
		return false, ""
	default:
		return true, "Finish or close the open dialog before switching active tabs."
	}
}

func (m *Model) openActiveTabList() {
	m.activeTabListCursor = clamp(m.currentActiveTabIndex(), 0, max(0, len(m.activeTabs)-1))
	m.mode = ModeActiveTabs
}

func (m *Model) handleActiveTabListKey(msg tea.KeyPressMsg) tea.Cmd {
	if msg.Code == tea.KeyEscape || msg.Text == "q" || msg.Text == "Q" {
		m.mode = ModeNormal
		return nil
	}
	count := len(m.activeTabs)
	if count == 0 {
		if msg.Code == tea.KeyEnter {
			m.setMessage("No active agent tabs in Do or In Progress on the selected board.", false)
		}
		return nil
	}
	switch {
	case msg.Code == tea.KeyUp || msg.Text == "k":
		m.activeTabListCursor = (m.activeTabListCursor - 1 + count) % count
	case msg.Code == tea.KeyDown || msg.Text == "j":
		m.activeTabListCursor = (m.activeTabListCursor + 1) % count
	case msg.Code == tea.KeyHome || msg.Text == "g":
		m.activeTabListCursor = 0
	case msg.Code == tea.KeyEnd || msg.Text == "G":
		m.activeTabListCursor = count - 1
	case msg.Text >= "1" && msg.Text <= "9" && msg.Mod == 0:
		index := int(msg.Text[0] - '1')
		if index < count {
			m.activeTabListCursor = index
		}
	case msg.Code == tea.KeyEnter:
		index := clamp(m.activeTabListCursor, 0, count-1)
		if blocked, reason := m.activeTabNavigationBlocked(); blocked {
			m.setMessage(reason, true)
			return nil
		}
		m.activeTabListCursor = index
		tab := m.activeTabs[index]
		// Selecting the already-displayed live session closes the list without
		// reattaching or resetting anything.
		if m.sessionKey == tab.Key && m.currentSessionIsActiveTabKey(tab.Key) {
			m.mode = ModeSession
			return nil
		}
		// activateActiveTab switches to ModeSession only after the exact live
		// session attaches; on failure the list remains open with the notice.
		return m.activateActiveTab(tab)
	}
	return nil
}

func (m *Model) currentSessionIsActiveTabKey(key string) bool {
	if key == "" || m.sessionSnapshot == nil {
		return false
	}
	view, ok := m.currentSessionViewForKey(key)
	if !ok {
		return false
	}
	return m.sessionKey == view.Key && view.AgentLive && !view.Interrupted
}

// handleActiveTabShortcut intercepts Crow-window tab shortcuts before any
// modal or child pane sees the key. It returns handled=true when the key was a
// tab command (including a consumed shortcut blocked by a modal/conflict).
func (m *Model) handleActiveTabShortcut(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	if m.mode == ModeActiveTabs {
		return m.handleActiveTabListKey(msg), true
	}
	action, number, chord := activeTabChord(msg)
	tabList := safeGlobalTabBinding(m.keybindings.TabList) && m.sessionBindingMatches(m.keybindings.TabList, msg)
	prevBinding := safeGlobalTabBinding(m.keybindings.PreviousTab) && m.sessionBindingMatches(m.keybindings.PreviousTab, msg)
	nextBinding := safeGlobalTabBinding(m.keybindings.NextTab) && m.sessionBindingMatches(m.keybindings.NextTab, msg)
	if !chord && !tabList && !prevBinding && !nextBinding {
		return nil, false
	}
	if blocked, reason := m.activeTabNavigationBlocked(); blocked {
		m.setMessage(reason, true)
		return nil, true
	}
	if tabList {
		m.openActiveTabList()
		return nil, true
	}
	if chord {
		switch action {
		case "prev":
			return m.cycleActiveTab(-1), true
		case "next":
			return m.cycleActiveTab(1), true
		case "number":
			return m.openActiveTabNumber(number), true
		}
	}
	if prevBinding {
		return m.cycleActiveTab(-1), true
	}
	if nextBinding {
		return m.cycleActiveTab(1), true
	}
	return nil, true
}

// --- Active strip rendering ------------------------------------------------

func (m *Model) currentTabIndexForStrip() int {
	if m.mode != ModeSession || m.sessionKey == "" {
		return -1
	}
	key := m.sessionKey
	if view, ok := m.currentSessionView(); ok {
		key = view.Key
	}
	for index, tab := range m.activeTabs {
		if tab.Key == key {
			return index
		}
	}
	return -1
}

func activeTabLabel(tab activeTab, current bool) string {
	marker := ""
	if current {
		marker = "▶"
	}
	if tab.Number > 0 {
		return fmt.Sprintf("%s%d:%s", marker, tab.Number, tab.Title)
	}
	return fmt.Sprintf("%s%s", marker, tab.Title)
}

func (m *Model) activeStripTextAndHits(maxWidth int) (string, []activeStripHit) {
	if maxWidth < 4 {
		maxWidth = 4
	}
	if m.activeBoardPath == "" {
		return truncatePlain("Active: none · no board selected", maxWidth), nil
	}
	if m.activeTabsStale {
		text := "Active: unavailable (stale)"
		if reason := strings.TrimSpace(m.activeTabsStaleReason); reason != "" {
			text += " · " + reason
		}
		return truncatePlain(text, maxWidth), []activeStripHit{{start: 0, end: min(maxWidth, 19), tabIndex: -1}}
	}
	if !m.activeBoardLoaded || m.activeBoardErr != "" {
		return truncatePlain("Active: unavailable (stale) · selected board unavailable", maxWidth), nil
	}
	if len(m.activeTabs) == 0 {
		text := "Active: none"
		if len(m.activeTabsIssues) > 0 {
			text += fmt.Sprintf(" · %d excluded", len(m.activeTabsIssues))
		}
		return truncatePlain(text, maxWidth), nil
	}
	current := m.currentTabIndexForStrip()
	prefix := "Active: "
	// Try the full strip first.
	var parts []string
	for index, tab := range m.activeTabs {
		parts = append(parts, activeTabLabel(tab, index == current))
	}
	full := prefix + strings.Join(parts, "  ")
	if runewidth.StringWidth(full) <= maxWidth {
		return full, m.stripHitsForLabels(prefix, prefix, parts, true, maxWidth)
	}
	if current >= 0 {
		label := activeTabLabel(m.activeTabs[current], true)
		labelMax := maxWidth - runewidth.StringWidth(prefix)
		compact := prefix
		cue := ""
		others := len(m.activeTabs) - 1
		if others > 0 {
			cue = fmt.Sprintf(" +%d", others)
		}
		labelBudget := max(1, labelMax-runewidth.StringWidth(cue))
		displayLabel := truncatePlain(label, labelBudget)
		compact = prefix + displayLabel + cue
		if runewidth.StringWidth(compact) > maxWidth {
			compact = truncatePlain(prefix+label, maxWidth)
		}
		hits := []activeStripHit{{start: runewidth.StringWidth(prefix), end: runewidth.StringWidth(prefix) + runewidth.StringWidth(displayLabel), tabIndex: current}}
		if cue != "" {
			cueStart := runewidth.StringWidth(prefix + displayLabel)
			hits = append(hits, activeStripHit{start: cueStart, end: min(maxWidth, cueStart+runewidth.StringWidth(cue)), tabIndex: -1})
		}
		return compact, hits
	}
	// No current tab: show as many ordered labels as fit plus an overflow cue.
	for count := len(m.activeTabs) - 1; count >= 1; count-- {
		shown := make([]string, 0, count)
		for index := 0; index < count; index++ {
			shown = append(shown, activeTabLabel(m.activeTabs[index], false))
		}
		cue := fmt.Sprintf(" +%d", len(m.activeTabs)-count)
		candidate := prefix + strings.Join(shown, "  ") + cue
		if runewidth.StringWidth(candidate) <= maxWidth {
			return candidate, m.stripHitsForLabelsWithCue(prefix, shown, count, maxWidth)
		}
	}
	compact := fmt.Sprintf("Active: 1/%d", len(m.activeTabs))
	return truncatePlain(compact, maxWidth), []activeStripHit{{start: 0, end: min(maxWidth, runewidth.StringWidth(compact)), tabIndex: -1}}
}

func (m *Model) stripHitsForLabels(prefix, used string, labels []string, _ bool, maxWidth int) []activeStripHit {
	var hits []activeStripHit
	cursor := runewidth.StringWidth(prefix)
	for index, label := range labels {
		width := runewidth.StringWidth(label)
		hits = append(hits, activeStripHit{start: cursor, end: min(maxWidth, cursor+width), tabIndex: index})
		cursor += width + 2
	}
	return hits
}

func (m *Model) stripHitsForLabelsWithCue(prefix string, labels []string, count, maxWidth int) []activeStripHit {
	var hits []activeStripHit
	cursor := runewidth.StringWidth(prefix)
	for index := 0; index < count && index < len(labels); index++ {
		width := runewidth.StringWidth(labels[index])
		hits = append(hits, activeStripHit{start: cursor, end: min(maxWidth, cursor+width), tabIndex: index})
		cursor += width + 2
	}
	hits = append(hits, activeStripHit{start: max(0, cursor-2), end: maxWidth, tabIndex: -1})
	return hits
}

// activeStripLine renders the compact labelled Active strip on the dedicated
// row directly beneath the title on every screen, including dialogs and
// full-screen/split sessions, without changing the modal body or title width.
func (m *Model) activeStripLine(width int) string {
	if width <= 0 {
		width = 100
	}
	strip, hits := m.activeStripTextAndHits(width)
	strip = padPlain(display.SanitizeLine(strip), width)
	m.activeStripHits = make([]activeStripHit, 0, len(hits))
	for _, hit := range hits {
		if hit.start < width && hit.end > hit.start {
			m.activeStripHits = append(m.activeStripHits, activeStripHit{start: hit.start, end: min(width, hit.end), tabIndex: hit.tabIndex})
		}
	}
	return m.band(prismLane, strip, width)
}

func (m *Model) handleActiveStripMouse(msg tea.MouseMsg) bool {
	click, ok := msg.(tea.MouseClickMsg)
	if !ok || click.Button != tea.MouseLeft || click.Y != 1 {
		return false
	}
	width := m.width
	if width <= 0 {
		width = 100
	}
	// Recompute the hit map from the committed snapshot so a click matches
	// the current labels and shortcut targets.
	_, hits := m.activeStripTextAndHits(width)
	for _, hit := range hits {
		if click.X < hit.start || click.X >= hit.end {
			continue
		}
		if m.mode == ModeActiveTabs {
			return true
		}
		if hit.tabIndex >= 0 {
			if blocked, reason := m.activeTabNavigationBlocked(); blocked {
				m.setMessage(reason, true)
				return true
			}
			if hit.tabIndex < len(m.activeTabs) {
				m.activateActiveTabIndex(hit.tabIndex)
			}
			return true
		}
		if blocked, reason := m.activeTabNavigationBlocked(); blocked {
			m.setMessage(reason, true)
			return true
		}
		m.openActiveTabList()
		return true
	}
	return false
}

// --- Active tab list surface -----------------------------------------------

func (m *Model) renderActiveTabs() string {
	var body strings.Builder
	body.WriteString("✦ Active agent tabs\n\n")
	if m.activeBoardPath == "" {
		body.WriteString("No board is selected. Open a standalone Kanban board; its Do and In Progress cards supply the tabs.\n")
	} else {
		body.WriteString("Board: " + display.SanitizeLine(homePath(m.activeBoardPath)) + "\n")
		body.WriteString("Eligibility: live, non-interrupted agent sessions linked from Do or In Progress cards.\n\n")
	}
	if m.activeTabsStale {
		body.WriteString("! Unavailable (stale): " + display.SanitizeLine(m.activeTabsStaleReason) + "\n")
		body.WriteString("! Activation is disabled until a fresh authoritative snapshot is available. No session was started.\n")
	}
	if len(m.activeTabs) == 0 && !m.activeTabsStale {
		body.WriteString("Active: none\n")
	}
	available := max(4, m.bodyHeight()-6)
	start := 0
	if m.activeTabListCursor >= available {
		start = m.activeTabListCursor - available + 1
	}
	current := m.currentTabIndexForStrip()
	for index := start; index < len(m.activeTabs) && index < start+available; index++ {
		tab := m.activeTabs[index]
		marker := "  "
		if index == m.activeTabListCursor {
			marker = "▶ "
		}
		number := "   "
		if tab.Number > 0 {
			number = fmt.Sprintf("%d. ", tab.Number)
		}
		state := "live"
		if index == current {
			state = "current"
		} else if tab.Activity != "" && tab.Activity != string(sessions.ActivityNeutral) {
			state = tab.Activity
		}
		line := fmt.Sprintf("%s%s%s · %s · %s", marker, number, tab.Title, state, tab.Provider)
		if tab.Number == 0 {
			line += " · no number shortcut"
		}
		body.WriteString(truncatePlain(display.SanitizeLine(line), m.width) + "\n")
		context := fmt.Sprintf("   note %s · board %s / %s", filepath.Base(tab.NotePath), filepath.Base(tab.BoardPath), tab.Column)
		body.WriteString(truncatePlain(display.SanitizeLine(context), m.width) + "\n")
	}
	if len(m.activeTabsIssues) > 0 {
		body.WriteString("\nExcluded / unavailable cards:\n")
		for _, issue := range m.activeTabsIssues {
			body.WriteString(truncatePlain("! "+display.SanitizeLine(issue), m.width) + "\n")
		}
	}
	footer := "↑↓ select   enter open   esc close   " + m.keybindings.PreviousTab + "/" + m.keybindings.NextTab + " cycle"
	return m.frame("Crow · Active tabs", "Switch to an exact live session; opening a tab never starts or resets a provider.", body.String(), footer)
}
