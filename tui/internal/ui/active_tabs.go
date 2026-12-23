package ui

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"
	"github.com/mattn/go-runewidth"

	"crow/tui/internal/display"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
	"crow/tui/internal/sessions"
	"crow/tui/internal/vaults"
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

type activeTabCancelToken struct {
	cancelled atomic.Bool
}

func (t *activeTabCancelToken) cancel() {
	if t != nil {
		t.cancelled.Store(true)
	}
}

func (t *activeTabCancelToken) isCancelled() bool {
	return t != nil && t.cancelled.Load()
}

type activeTabProjectionMsg struct {
	run        int
	generation int
	tabs       []activeTab
	issues     []string
	cancelled  bool
}

type activeBoardReloadMsg struct {
	read *activeBoardRead
}

type activeTabPreparedMsg struct {
	generation        int
	boardPath         string
	boardGeneration   int
	baseBoardRevision int
	baseSession       int
	vaultIndex        *vaults.Index
	target            activeTab
	boardRead         *activeBoardRead
	snapshot          sessions.Snapshot
	client            *sessions.Client
	tabs              []activeTab
	issues            []string
	noHost            bool
	hostErr           error
	hostErrText       string
	cancelled         bool
}

type activeTabAttachMsg struct {
	generation        int
	boardPath         string
	boardGeneration   int
	baseBoardRevision int
	baseSession       int
	vaultIndex        *vaults.Index
	target            activeTab
	attach            sessions.Response
	refresh           *sessions.Response
	hostErr           error
	cancelled         bool
}

type activeStripHit struct {
	start    int
	end      int
	tabIndex int // -1 means open the active tab list / overflow
}

func (m *Model) commitActiveBoardSource(path string, snapshot safeio.Snapshot, board markdown.Board, loaded bool, errText string) {
	changed := m.activeBoardPath != path || m.activeBoardLoaded != loaded || m.activeBoardErr != errText ||
		m.activeBoardSnapshot.Text != snapshot.Text || m.activeBoardSnapshot.Revision != snapshot.Revision
	m.activeBoardPath = path
	m.activeBoardSnapshot = snapshot
	m.activeBoard = board
	m.activeBoardLoaded = loaded
	m.activeBoardErr = errText
	if changed {
		m.activeBoardSourceRevision++
	}
}

func (m *Model) setActiveBoardSource(path string, snapshot safeio.Snapshot, board markdown.Board) {
	sourceChanged := m.activeBoardPath != "" && !samePathish(m.activeBoardPath, path)
	if sourceChanged {
		m.activeTabs = nil
		m.activeTabsIssues = nil
		m.activeTabsProjectionPending = false
		m.cancelActiveTabProjection()
	}
	m.activeBoardGeneration++
	m.commitActiveBoardSource(path, snapshot, board, true, "")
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
	m.commitActiveBoardSource("", safeio.Snapshot{}, markdown.Board{}, false, "")
	m.activeTabs = nil
	m.activeTabsIssues = nil
	m.cancelPendingActiveTabActivation()
	m.recomputeActiveTabs()
}

// reloadActiveBoardSourceCmd re-reads only the selected board source for
// active-tab eligibility off the UI goroutine. The generation captured with
// the request makes a later source switch, local board edit or newer reload
// discard this older result.
func (m *Model) reloadActiveBoardSourceCmd() tea.Cmd {
	path := m.activeBoardPath
	if path == "" {
		return nil
	}
	m.activeBoardGeneration++
	generation := m.activeBoardGeneration
	m.invalidateActiveTabsProjection()
	hooks := m.activeTabHooks()
	return func() tea.Msg {
		read := &activeBoardRead{path: path, generation: generation}
		snapshot, err := hooks.readBoard(path)
		if err == nil && !markdown.IsKanbanBoard(snapshot.Text) {
			err = errors.New("the selected board no longer contains the Obsidian Kanban marker")
		}
		if err != nil {
			read.err = err
		} else {
			read.snapshot = snapshot
			read.board = markdown.ParseBoard(snapshot.Text)
		}
		return activeBoardReloadMsg{read: read}
	}
}

func (m *Model) finishActiveBoardReload(msg activeBoardReloadMsg) tea.Cmd {
	m.applyActiveBoardRead(msg.read)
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
		m.commitActiveBoardSource(m.activeBoardPath, m.activeBoardSnapshot, m.activeBoard, false, read.err.Error())
	} else {
		m.commitActiveBoardSource(read.path, read.snapshot, read.board, true, "")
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

// applySessionHostSnapshotFields records an authoritative host response and
// clears any stale/unavailable marker without scheduling tab projection.
func (m *Model) applySessionHostSnapshotFields(snapshot sessions.Snapshot) {
	m.activeTabsHostStale = false
	m.activeTabsHostError = ""
	m.activeTabsHostSeen = true
	m.updateSessionSnapshotFields(snapshot)
}

// applySessionHostSnapshot records an authoritative host response and clears
// any stale/unavailable marker before recomputing the committed tabs.
func (m *Model) applySessionHostSnapshot(snapshot sessions.Snapshot) {
	m.applySessionHostSnapshotFields(snapshot)
	m.recomputeActiveTabs()
}

func (m *Model) cancelActiveTabProjection() {
	if m.activeTabsProjectionToken != nil {
		m.activeTabsProjectionToken.cancel()
		m.activeTabsProjectionToken = nil
	}
}

func (m *Model) invalidateActiveTabsProjection() {
	m.activeTabsGeneration++
	m.cancelActiveTabProjection()
	m.activeTabsProjectionPending = false
}

func (m *Model) recomputeActiveTabs() {
	m.invalidateActiveTabsProjection()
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
	// Keep the previously committed tab snapshot until the background
	// projection for this generation commits. Activation always revalidates
	// the board and host before attaching to a target.
	m.activeTabsProjectionPending = true
}

func (m *Model) takePendingActiveTabsCmd() tea.Cmd {
	if !m.activeTabsProjectionPending {
		return nil
	}
	if m.activeBoardPath == "" || m.activeTabsStale || !m.activeBoardLoaded || m.activeBoardErr != "" || m.activeTabsHostStale {
		m.activeTabsProjectionPending = false
		return nil
	}
	m.activeTabsProjectionPending = false
	m.activeTabsProjectionNextRun++
	run := m.activeTabsProjectionNextRun
	m.activeTabsProjectionRunning = run
	token := &activeTabCancelToken{}
	m.activeTabsProjectionToken = token
	generation := m.activeTabsGeneration
	boardPath := m.activeBoardPath
	board := m.activeBoard
	vaultIndex := m.vaultIndex
	snapshot := sessions.Snapshot{}
	if m.sessionSnapshot != nil {
		snapshot.Sessions = append([]sessions.SessionView(nil), m.sessionSnapshot.Sessions...)
	}
	hooks := m.activeTabHooks()
	return func() tea.Msg {
		tabs, issues, cancelled := projectActiveTabs(token, hooks, vaultIndex, boardPath, board, snapshot.Sessions)
		return activeTabProjectionMsg{
			run: run, generation: generation, tabs: tabs, issues: issues, cancelled: cancelled,
		}
	}
}

func (m *Model) finishActiveTabProjection(msg activeTabProjectionMsg) tea.Cmd {
	if msg.run != m.activeTabsProjectionRunning {
		// A newer projection has already been launched; this older completion
		// must never disturb its running state or its committed snapshot.
		return nil
	}
	m.activeTabsProjectionRunning = 0
	m.activeTabsProjectionToken = nil
	if msg.cancelled || msg.generation != m.activeTabsGeneration {
		if m.activeTabsProjectionPending {
			return m.takePendingActiveTabsCmd()
		}
		return nil
	}
	if m.activeBoardPath == "" || m.activeTabsStale || !m.activeBoardLoaded || m.activeBoardErr != "" || m.activeTabsHostStale {
		return nil
	}
	m.activeTabs = msg.tabs
	m.activeTabsIssues = msg.issues
	m.activeTabsProjectionPending = false
	return nil
}

func (m *Model) commitPreparedActiveTabs(tabs []activeTab, issues []string) {
	m.invalidateActiveTabsProjection()
	m.activeTabsProjectionRunning = 0
	m.activeTabsStale = false
	m.activeTabsStaleReason = ""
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

// activeTabProblemInSnapshot validates only meaningful identity and live state
// for a tab against one host snapshot. Ordinary terminal/editor line, cursor,
// activity and timestamp changes intentionally do not make a target stale.
func activeTabProblemInSnapshot(tab activeTab, snapshot *sessions.Snapshot) string {
	if snapshot == nil {
		return "the session host snapshot is unavailable"
	}
	var matches []sessions.SessionView
	for _, view := range snapshot.Sessions {
		if sessionMatchesNote(view, tab.NotePath) {
			matches = append(matches, view)
		}
	}
	if len(matches) == 0 {
		return "the session exited or is no longer available"
	}
	if len(matches) > 1 {
		return "the session identity became ambiguous"
	}
	view := matches[0]
	if view.Key != tab.Key {
		return "the session identity changed"
	}
	if strings.TrimSpace(view.NotePath) != "" && sessions.NoteKey(view.NotePath) != sessions.NoteKey(tab.NotePath) {
		return "the session note identity changed"
	}
	if provisionalWithoutLinkedCard(view) {
		return "the session has no associated linked note"
	}
	if strings.TrimSpace(view.Key) == "" {
		return "the session has no usable stable identity"
	}
	if view.Interrupted {
		return "the session is interrupted"
	}
	if !view.AgentLive {
		return "the session exited or is no longer live"
	}
	return ""
}

type activeTabProjector struct {
	token      *activeTabCancelToken
	hooks      activeTabIOHooks
	vaultIndex *vaults.Index
	boardPath  string
	sessions   []sessions.SessionView
}

func (p activeTabProjector) hostSessionMatchesForNote(canonical string) []sessions.SessionView {
	if canonical == "" {
		return nil
	}
	var matches []sessions.SessionView
	for _, view := range p.sessions {
		if sessionMatchesNote(view, canonical) {
			matches = append(matches, view)
		}
	}
	return matches
}

func projectActiveTabs(token *activeTabCancelToken, hooks activeTabIOHooks, vaultIndex *vaults.Index, boardPath string, board markdown.Board, hostSessions []sessions.SessionView) ([]activeTab, []string, bool) {
	p := activeTabProjector{
		token: token, hooks: hooks, vaultIndex: vaultIndex, boardPath: boardPath, sessions: hostSessions,
	}
	var tabs []activeTab
	var issues []string
	seen := map[string]bool{}
	for _, column := range board.Columns {
		heading := strings.TrimSpace(column.Title)
		eligible := strings.EqualFold(heading, "Do") || strings.EqualFold(heading, "In Progress")
		for _, item := range column.Cards {
			if token.isCancelled() {
				return nil, nil, true
			}
			tab, ok, issue := p.resolveCard(column, item, eligible, seen)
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
	return tabs, issues, false
}

func (p activeTabProjector) linkedNoteFor(item markdown.Item) (path string, linked bool, err error) {
	refs := vaults.ParseReferences(item.Text)
	if len(refs) == 0 {
		return "", false, nil
	}
	if len(refs) > 1 {
		return "", true, errors.New("this board card links to more than one note; resolve it to one wiki link first")
	}
	reference := refs[0]
	if strings.TrimSpace(reference.Target) == "" {
		return "", true, errors.New("this board card links to a local heading rather than a note; it cannot be opened as a card note")
	}
	if strings.TrimSpace(p.boardPath) == "" {
		return "", true, errors.New("no board is open")
	}
	if p.vaultIndex != nil {
		resolution := p.vaultIndex.Resolve(reference, p.boardPath)
		switch resolution.Status {
		case vaults.Ambiguous:
			return "", true, errors.New("the linked note is ambiguous in the authorized vaults; qualify the wiki link with a path")
		case vaults.Found:
			if _, statErr := p.hooks.stat(resolution.Path); statErr != nil {
				return "", true, fmt.Errorf("the linked note is missing or inaccessible: %w", statErr)
			}
			return resolution.Path, true, nil
		}
	}
	target := strings.TrimSpace(reference.Target)
	target = strings.TrimSuffix(target, ".md")
	if target == "" || strings.HasPrefix(target, "/") {
		return "", true, errors.New("the linked note is missing or outside the board folder")
	}
	candidate := filepath.Join(filepath.Dir(p.boardPath), filepath.FromSlash(target))
	if !strings.EqualFold(filepath.Ext(candidate), ".md") {
		candidate += ".md"
	}
	if info, statErr := p.hooks.stat(candidate); statErr == nil && info.Mode().IsRegular() {
		return candidate, true, nil
	}
	return "", true, errors.New("the linked note is missing from the authorized vaults and board folder")
}

func (p activeTabProjector) resolveCard(column markdown.Column, item markdown.Item, eligible bool, seen map[string]bool) (activeTab, bool, string) {
	cardLabel := display.SanitizeLine(strings.TrimSpace(item.Text))
	if cardLabel == "" {
		cardLabel = "card"
	}
	path, linked, err := p.linkedNoteFor(item)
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
	canonical, err := p.hooks.canonical(path)
	if err != nil {
		if eligible {
			return activeTab{}, false, fmt.Sprintf("card %q: note inaccessible: %s", cardLabel, display.SanitizeLine(err.Error()))
		}
		return activeTab{}, false, ""
	}
	matches := p.hostSessionMatchesForNote(canonical)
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
		BoardPath: p.boardPath, CardText: cardLabel, Column: strings.TrimSpace(column.Title),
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

func (m *Model) endActiveTabActivation() {
	if m.activeTabActivationToken != nil {
		m.activeTabActivationToken.cancel()
		m.activeTabActivationToken = nil
	}
	m.activeTabActivationGeneration++
}

func (m *Model) cancelPendingActiveTabActivation() {
	if m.activeTabActivationToken == nil {
		return
	}
	m.endActiveTabActivation()
}

// activateActiveTab starts an off-UI activation that revalidates the selected
// board and live host session before attaching. A newer activation, user input,
// modal/conflict guard, board change or late response cannot switch or reroute
// input; failures stay on the current screen and launch no replacement.
func (m *Model) activateActiveTab(target activeTab) tea.Cmd {
	if m.activeTabsStale {
		m.setMessage("Active tabs are unavailable (stale): "+display.SanitizeLine(m.activeTabsStaleReason)+". No session was attached.", true)
		return nil
	}
	if m.mode == ModeSession && m.sessionKey == target.Key {
		return nil
	}
	if blocked, reason := m.activeTabNavigationBlocked(); blocked {
		m.setMessage(reason, true)
		return nil
	}
	if m.activeBoardPath == "" {
		m.setMessage("Active tab unavailable: no board is selected. No session was attached.", true)
		return nil
	}
	m.cancelPendingActiveTabActivation()
	m.activeTabActivationGeneration++
	generation := m.activeTabActivationGeneration
	token := &activeTabCancelToken{}
	m.activeTabActivationToken = token
	m.activeBoardGeneration++
	boardGeneration := m.activeBoardGeneration
	baseBoardRevision := m.activeBoardSourceRevision
	boardPath := m.activeBoardPath
	baseSession := m.sessionSnapshotVersion
	vaultIndex := m.vaultIndex
	client := m.sessionClient
	root := m.sessionRoot
	hooks := m.activeTabHooks()
	return func() tea.Msg {
		msg := activeTabPreparedMsg{
			generation: generation, boardPath: boardPath, boardGeneration: boardGeneration,
			baseBoardRevision: baseBoardRevision, baseSession: baseSession, vaultIndex: vaultIndex, target: target,
		}
		if token.isCancelled() {
			msg.cancelled = true
			return msg
		}
		c := client
		if c == nil {
			attached, ok := hooks.attachExisting(root)
			if !ok {
				msg.noHost = true
				return msg
			}
			c = attached
		}
		msg.client = c
		if token.isCancelled() {
			msg.cancelled = true
			return msg
		}
		snapshot, err := hooks.sessionDo(c, sessions.Request{Op: "snapshot"})
		if err != nil {
			msg.hostErr = err
			return msg
		}
		if snapshot.Error != "" {
			msg.hostErrText = snapshot.Error
			return msg
		}
		msg.snapshot = snapshot.Snapshot
		if token.isCancelled() {
			msg.cancelled = true
			return msg
		}
		// Read the board after the potentially slow host response so a stale
		// board cannot authorize attachment on late activation completion.
		read := &activeBoardRead{path: boardPath, generation: boardGeneration}
		boardSnapshot, err := hooks.readBoard(boardPath)
		if err == nil && !markdown.IsKanbanBoard(boardSnapshot.Text) {
			err = errors.New("the selected board no longer contains the Obsidian Kanban marker")
		}
		if err != nil {
			read.err = err
		} else {
			read.snapshot = boardSnapshot
			read.board = markdown.ParseBoard(boardSnapshot.Text)
		}
		msg.boardRead = read
		if read.err != nil {
			return msg
		}
		if token.isCancelled() {
			msg.cancelled = true
			return msg
		}
		tabs, issues, cancelled := projectActiveTabs(token, hooks, vaultIndex, boardPath, read.board, snapshot.Snapshot.Sessions)
		if cancelled {
			msg.cancelled = true
			return msg
		}
		msg.tabs = tabs
		msg.issues = issues
		return msg
	}
}

func (m *Model) finishActiveTabPrepared(msg activeTabPreparedMsg) tea.Cmd {
	if msg.cancelled || msg.generation != m.activeTabActivationGeneration || m.activeTabActivationToken == nil {
		return nil
	}
	if m.activeTabsHostStale || m.activeTabsStale {
		reason := m.activeTabsStaleReason
		if m.activeTabsHostStale {
			reason = m.activeTabsHostError
		}
		m.endActiveTabActivation()
		m.setMessage("Active tabs are unavailable (stale): "+display.SanitizeLine(reason)+". No session was attached.", true)
		return nil
	}
	if blocked, reason := m.activeTabNavigationBlocked(); blocked {
		m.endActiveTabActivation()
		m.setMessage(reason, true)
		return nil
	}
	if msg.boardPath != m.activeBoardPath || msg.boardGeneration != m.activeBoardGeneration ||
		msg.baseSession != m.sessionSnapshotVersion || msg.vaultIndex != m.vaultIndex {
		m.endActiveTabActivation()
		m.setMessage("Active tab changed before attachment; staying on the current screen and not guessing.", true)
		return nil
	}
	if msg.noHost {
		m.endActiveTabActivation()
		m.markActiveTabsHostUnavailable("no running session host")
		m.setMessage("Active tab unavailable: no running session host. No provider or editor was started.", true)
		return nil
	}
	if msg.hostErr != nil {
		m.endActiveTabActivation()
		m.markActiveTabsHostUnavailable("session host unavailable: " + msg.hostErr.Error())
		m.setMessage("Active tab unavailable: session host unavailable. No session was attached.", true)
		return nil
	}
	if msg.hostErrText != "" {
		m.endActiveTabActivation()
		m.markActiveTabsHostUnavailable("session host unavailable: " + msg.hostErrText)
		m.setMessage("Active tab unavailable: "+display.SanitizeLine(msg.hostErrText)+". No session was attached.", true)
		return nil
	}
	if msg.boardRead == nil {
		m.endActiveTabActivation()
		m.setMessage("Active tab unavailable: the selected board could not be read. No session was attached.", true)
		return nil
	}
	if msg.boardRead.err != nil {
		m.applyActiveBoardRead(msg.boardRead)
		m.endActiveTabActivation()
		m.setMessage("Active tab unavailable: the selected board could not be read: "+display.SanitizeLine(msg.boardRead.err.Error())+". No session was attached.", true)
		return nil
	}

	if msg.baseBoardRevision != m.activeBoardSourceRevision &&
		(m.activeBoardPath != msg.boardPath || !m.activeBoardLoaded || m.activeBoardErr != "" ||
			m.activeBoardSnapshot.Revision != msg.boardRead.snapshot.Revision || m.activeBoardSnapshot.Text != msg.boardRead.snapshot.Text) {
		m.endActiveTabActivation()
		m.setMessage("Active tab changed before attachment; staying on the current screen and not guessing.", true)
		return nil
	}
	var preparedTab activeTab
	preparedOK := false
	for _, candidate := range msg.tabs {
		if candidate.Key == msg.target.Key && candidate.NotePath == msg.target.NotePath {
			preparedTab = candidate
			preparedOK = true
			break
		}
	}
	if !preparedOK {
		m.endActiveTabActivation()
		m.setMessage("Active tab "+display.SanitizeLine(msg.target.Title)+" is no longer available (the card moved, the session exited or its identity became ambiguous). Staying on the current screen; no replacement was started.", true)
		return nil
	}
	if problem := activeTabProblemInSnapshot(preparedTab, m.sessionSnapshot); problem != "" {
		m.endActiveTabActivation()
		m.setMessage("Active tab "+display.SanitizeLine(preparedTab.Title)+" is no longer available ("+problem+"). Staying on the current screen; no replacement was started.", true)
		return nil
	}

	m.sessionSnapshotVersion++
	m.applySessionHostSnapshotFields(msg.snapshot)
	m.activeBoardGeneration++
	m.commitActiveBoardSource(msg.boardPath, msg.boardRead.snapshot, msg.boardRead.board, true, "")
	m.commitPreparedActiveTabs(msg.tabs, msg.issues)
	if msg.client != nil && m.sessionClient == nil {
		m.sessionClient = msg.client
	}
	index := m.findActiveTabIndex(msg.target.Key)
	if index < 0 || m.activeTabsStale {
		m.endActiveTabActivation()
		m.setMessage("Active tab "+display.SanitizeLine(msg.target.Title)+" is no longer available (the card moved, the session exited or its identity became ambiguous). Staying on the current screen; no replacement was started.", true)
		return nil
	}
	tab := m.activeTabs[index]
	if tab.Key != msg.target.Key || tab.NotePath != msg.target.NotePath {
		m.endActiveTabActivation()
		m.setMessage("Active tab identity changed before attachment; staying on the current screen and not guessing.", true)
		return nil
	}
	if m.mode == ModeSession && m.sessionKey == tab.Key {
		m.endActiveTabActivation()
		return nil
	}
	postBoardGeneration := m.activeBoardGeneration
	postBoardRevision := m.activeBoardSourceRevision
	postSession := m.sessionSnapshotVersion
	postVault := m.vaultIndex
	activationToken := m.activeTabActivationToken
	hooks := m.activeTabHooks()
	attachClient := msg.client
	if attachClient == nil {
		attachClient = m.sessionClient
	}
	if attachClient == nil {
		m.endActiveTabActivation()
		m.markActiveTabsHostUnavailable("no running session host")
		m.setMessage("Active tab unavailable: no running session host. No provider or editor was started.", true)
		return nil
	}
	return func() tea.Msg {
		attachMsg := activeTabAttachMsg{
			generation: msg.generation, boardPath: msg.boardPath, boardGeneration: postBoardGeneration,
			baseBoardRevision: postBoardRevision, baseSession: postSession, vaultIndex: postVault, target: tab,
		}
		if activationToken.isCancelled() {
			attachMsg.cancelled = true
			return attachMsg
		}
		attach, err := hooks.sessionDo(attachClient, sessions.Request{Op: "attach-agent", Key: tab.Key})
		if err != nil {
			attachMsg.hostErr = err
			return attachMsg
		}
		attachMsg.attach = attach
		if attach.Error != "" {
			if refreshed, refreshErr := hooks.sessionDo(attachClient, sessions.Request{Op: "snapshot"}); refreshErr == nil && refreshed.Error == "" {
				attachMsg.refresh = &refreshed
			}
		}
		attachMsg.cancelled = activationToken.isCancelled()
		return attachMsg
	}
}

func (m *Model) finishActiveTabAttach(msg activeTabAttachMsg) tea.Cmd {
	if msg.cancelled || msg.generation != m.activeTabActivationGeneration || m.activeTabActivationToken == nil {
		return nil
	}
	if blocked, reason := m.activeTabNavigationBlocked(); blocked {
		m.endActiveTabActivation()
		m.setMessage(reason, true)
		return nil
	}
	if m.activeTabsHostStale || m.activeTabsStale {
		reason := m.activeTabsStaleReason
		if m.activeTabsHostStale {
			reason = m.activeTabsHostError
		}
		m.endActiveTabActivation()
		m.setMessage("Active tabs are unavailable (stale): "+display.SanitizeLine(reason)+". No session was attached.", true)
		return nil
	}
	if msg.boardPath != m.activeBoardPath || msg.boardGeneration != m.activeBoardGeneration ||
		msg.baseBoardRevision != m.activeBoardSourceRevision ||
		msg.baseSession != m.sessionSnapshotVersion || msg.vaultIndex != m.vaultIndex {
		m.endActiveTabActivation()
		m.setMessage("Active tab changed before attachment; staying on the current screen and not guessing.", true)
		return nil
	}
	index := m.findActiveTabIndex(msg.target.Key)
	if index < 0 || m.activeTabsStale {
		m.endActiveTabActivation()
		m.setMessage("Active tab "+display.SanitizeLine(msg.target.Title)+" is no longer available (the card moved, the session exited or its identity became ambiguous). Staying on the current screen; no replacement was started.", true)
		return nil
	}
	tab := m.activeTabs[index]
	if tab.Key != msg.target.Key || tab.NotePath != msg.target.NotePath {
		m.endActiveTabActivation()
		m.setMessage("Active tab identity changed before attachment; staying on the current screen and not guessing.", true)
		return nil
	}
	if m.mode == ModeSession && m.sessionKey == tab.Key {
		m.endActiveTabActivation()
		return nil
	}
	if problem := activeTabProblemInSnapshot(tab, m.sessionSnapshot); problem != "" {
		m.endActiveTabActivation()
		m.setMessage("Active tab "+display.SanitizeLine(tab.Title)+" is no longer available ("+problem+"). Staying on the current screen; no replacement was started.", true)
		return nil
	}
	if msg.hostErr != nil {
		m.endActiveTabActivation()
		m.markActiveTabsHostUnavailable("session host unavailable: " + msg.hostErr.Error())
		m.setMessage("Active tab unavailable: session host unavailable; staying on the current screen.", true)
		return nil
	}
	if msg.attach.Error != "" {
		m.endActiveTabActivation()
		m.sessionSnapshotVersion++
		if msg.refresh != nil && msg.refresh.Error == "" {
			m.applySessionHostSnapshot(msg.refresh.Snapshot)
		}
		m.setMessage("Active tab "+display.SanitizeLine(tab.Title)+" could not be attached: "+display.SanitizeLine(msg.attach.Error)+". Staying on the current screen.", true)
		return nil
	}
	m.endActiveTabActivation()
	m.sessionSnapshotVersion++
	if msg.attach.Snapshot.Sessions != nil {
		m.applySessionHostSnapshot(msg.attach.Snapshot)
	}
	if problem := activeTabProblemInSnapshot(tab, m.sessionSnapshot); problem != "" {
		m.setMessage("Active tab "+display.SanitizeLine(tab.Title)+" is no longer available ("+problem+"); staying on the current screen and not starting a replacement.", true)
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

func (m *Model) handleActiveStripMouse(msg tea.MouseMsg) (tea.Cmd, bool) {
	click, ok := msg.(tea.MouseClickMsg)
	if !ok || click.Button != tea.MouseLeft || click.Y != 1 {
		return nil, false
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
			return nil, true
		}
		if hit.tabIndex >= 0 {
			if blocked, reason := m.activeTabNavigationBlocked(); blocked {
				m.setMessage(reason, true)
				return nil, true
			}
			if hit.tabIndex < len(m.activeTabs) {
				return m.activateActiveTabIndex(hit.tabIndex), true
			}
			return nil, true
		}
		if blocked, reason := m.activeTabNavigationBlocked(); blocked {
			m.setMessage(reason, true)
			return nil, true
		}
		m.openActiveTabList()
		return nil, true
	}
	return nil, false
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
