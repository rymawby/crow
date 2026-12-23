package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/agents"
	"crow/tui/internal/capture"
	"crow/tui/internal/display"
	"crow/tui/internal/filing"
	"crow/tui/internal/handoff"
	"crow/tui/internal/locks"
	"crow/tui/internal/markdown"
	"crow/tui/internal/projects"
	"crow/tui/internal/safeio"
	"crow/tui/internal/sessions"
	"crow/tui/internal/vaults"
	"crow/tui/internal/workspace"
)

type sessionTickMsg struct{}

type sessionPollMsg struct {
	snapshot        sessions.Snapshot
	snapshotVersion int
	client          *sessions.Client
	activeBoard     *activeBoardRead
	noHost          bool
	err             error
}

const (
	sessionActivePollInterval = 120 * time.Millisecond
	sessionIdlePollInterval   = time.Second
)

type sessionTarget struct {
	Key         string
	CardKey     string
	Title       string
	NotePath    string
	BoardPath   string
	ColumnKey   string
	BoardColumn int
	Project     string
}

func (m *Model) configureSessions(opts Options) {
	m.sessionsEnabled = opts.AgentStarter == nil || opts.SessionHost != nil
	m.sessionRoot = strings.TrimSpace(opts.SessionRoot)
	if m.sessionRoot == "" {
		m.sessionRoot = strings.TrimSpace(os.Getenv("CROW_SESSION_ROOT"))
	}
	if m.sessionRoot == "" {
		m.sessionRoot = filepath.Join(filepath.Dir(m.workspacePath), "sessions")
	}
	keyPath := opts.KeybindingsPath
	if keyPath == "" {
		keyPath = sessions.DefaultKeybindingsPath(m.workspacePath, os.Getenv)
	}
	bindings, err := sessions.LoadKeybindings(keyPath)
	if err != nil {
		m.setMessage("Keybindings could not be loaded ("+err.Error()+"); using defaults.", true)
		bindings = sessions.DefaultKeybindings()
	}
	m.keybindings = bindings
	m.projectsPath = opts.ProjectsPath
	if m.projectsPath == "" {
		m.projectsPath = projects.DefaultPath(m.workspacePath, os.Getenv)
	}
	if opts.SessionHost != nil {
		m.sessionClient = opts.SessionHost
	}
}

func (m *Model) initialSessionPollCmd() tea.Cmd {
	if !m.sessionsEnabled {
		return nil
	}
	// Passive Inbox discovery and refreshes only attach to a running host.
	// Startup rehydration uses startupSessionPollCmd and explicit opens keep
	// using ensureSessionClient.
	return m.sessionPollCmd()
}

// startupSessionPollCmd is Model.Init's one-time recovery path: as in HEAD, an
// existing sessions/state.json may start the host service so persisted
// sessions are marked interrupted. The host does not start providers or
// editors on its own. Periodic and refresh discovery must never call this.
func (m *Model) startupSessionPollCmd() tea.Cmd {
	if !m.sessionsEnabled {
		return nil
	}
	if m.sessionClient == nil {
		if _, err := os.Stat(filepath.Join(m.sessionRoot, "state.json")); err != nil {
			return nil
		}
	}
	if _, err := m.ensureSessionClient(); err != nil {
		return nil
	}
	return m.sessionPollCmd()
}

func (m *Model) ensureSessionClient() (*sessions.Client, error) {
	if m.sessionClient != nil {
		return m.sessionClient, nil
	}
	if !m.sessionsEnabled {
		return nil, errors.New("the persistent session host is disabled in this injected legacy session")
	}
	opts := sessions.Options{
		Root:          m.sessionRoot,
		WorkspacePath: m.workspacePath,
		InProcess:     m.opts.SessionInProcess,
	}
	if m.opts.AgentExecutable != nil {
		opts.ExecutableExists = m.opts.AgentExecutable
	}
	if m.opts.AgentLauncher != nil {
		// The legacy launcher signature is not compatible with the host's
		// note-context launcher; only inject it for the legacy panel.
	}
	client, err := sessions.Ensure(m.sessionRoot, m.workspacePath, opts)
	if err != nil {
		return nil, err
	}
	m.sessionClient = client
	return client, nil
}

func (m *Model) sessionPollNeeded() bool {
	if !m.sessionsEnabled {
		return false
	}
	if m.mode == ModeSession {
		return true
	}
	if m.screen == ScreenInbox && m.inboxTab == 0 {
		return true
	}
	if m.activeBoardPath != "" {
		return true
	}
	return m.sessionSnapshot != nil && len(m.sessionSnapshot.Sessions) > 0
}

func (m *Model) sessionPollInterval() time.Duration {
	if m.sessionClient == nil || m.sessionSnapshot == nil || len(m.sessionSnapshot.Sessions) == 0 {
		return sessionIdlePollInterval
	}
	return sessionActivePollInterval
}

func (m *Model) scheduleSessionPoll() tea.Cmd {
	if !m.sessionPollNeeded() || m.sessionTickPending || m.sessionTicking {
		return nil
	}
	m.sessionTickPending = true
	return tea.Tick(m.sessionPollInterval(), func(time.Time) tea.Msg { return sessionTickMsg{} })
}

func (m *Model) sessionPollCmd() tea.Cmd {
	if !m.sessionsEnabled || m.sessionTicking {
		return nil
	}
	m.sessionTicking = true
	client := m.sessionClient
	version := m.sessionSnapshotVersion
	root := m.sessionRoot
	activeBoardPath := m.activeBoardPath
	activeBoardGeneration := m.activeBoardGeneration
	hooks := m.activeTabHooks()
	return func() tea.Msg {
		var boardRead *activeBoardRead
		if activeBoardPath != "" {
			boardRead = &activeBoardRead{path: activeBoardPath, generation: activeBoardGeneration}
			snapshot, err := hooks.readBoard(activeBoardPath)
			if err != nil {
				boardRead.err = err
			} else if !markdown.IsKanbanBoard(snapshot.Text) {
				boardRead.err = errors.New("the selected board no longer contains the Obsidian Kanban marker")
			} else {
				boardRead.snapshot = snapshot
				boardRead.board = markdown.ParseBoard(snapshot.Text)
			}
		}
		if client == nil {
			attached, ok := hooks.attachExisting(root)
			if !ok {
				return sessionPollMsg{snapshotVersion: version, activeBoard: boardRead, noHost: true}
			}
			client = attached
		}
		resp, err := hooks.sessionDo(client, sessions.Request{Op: "snapshot"})
		if err != nil {
			return sessionPollMsg{snapshotVersion: version, client: client, activeBoard: boardRead, err: err}
		}
		if resp.Error != "" {
			return sessionPollMsg{snapshotVersion: version, client: client, activeBoard: boardRead, err: errors.New(resp.Error)}
		}
		return sessionPollMsg{snapshot: resp.Snapshot, snapshotVersion: version, client: client, activeBoard: boardRead}
	}
}

func (m *Model) finishSessionPoll(msg sessionPollMsg) tea.Cmd {
	m.sessionTicking = false
	if msg.snapshotVersion != m.sessionSnapshotVersion {
		// A local focus/resize/input request produced a newer snapshot while
		// this poll was in flight; never let the older snapshot overwrite it.
		return m.scheduleSessionPoll()
	}
	if msg.activeBoard != nil {
		m.applyActiveBoardRead(msg.activeBoard)
	}
	if msg.noHost || msg.err != nil {
		// A missing or vanished host must not leave stale working rows behind.
		// Keep idle discovery alive while the Active Inbox remains open so a
		// host started by another Crow client is picked up without launching
		// anything passively.
		hadSessions := m.sessionSnapshot != nil && len(m.sessionSnapshot.Sessions) > 0
		if msg.err != nil {
			m.markActiveTabsHostUnavailable("session host unavailable: " + msg.err.Error())
		} else if hadSessions || m.activeTabsHostSeen {
			m.markActiveTabsHostUnavailable("no running session host")
		}
		if msg.err != nil && m.mode == ModeSession {
			return m.scheduleSessionPoll()
		}
		m.updateSessionSnapshot(sessions.Snapshot{})
		if m.opts.SessionHost == nil {
			m.sessionClient = nil
		}
		if msg.err != nil {
			m.setMessage("Session host unavailable: "+msg.err.Error(), true)
		} else if hadSessions {
			m.setMessage("Session host unavailable: no running host.", true)
		}
		return tea.Batch(m.scheduleSessionPoll(), m.inboxAttributionCmd())
	}
	if msg.client != nil && m.sessionClient == nil {
		m.sessionClient = msg.client
	}
	m.applySessionHostSnapshot(msg.snapshot)
	// The host is reachable again; drop only the stale connection error.
	// Leave unrelated messages (reloads, board notices) untouched.
	if m.messageError && strings.HasPrefix(m.message, "Session host unavailable:") {
		m.setMessage("", false)
	}
	if m.mode == ModeSession {
		if view, ok := m.currentSessionView(); !ok {
			// The session vanished; return to the underlying screen without
			// stopping anything that might still be running elsewhere.
			m.mode = ModeNormal
			m.sessionKey = ""
			m.sessionHistoryOpen = false
		} else if view.Mode == sessions.ModeEditorFull && m.sessionWasKey == view.Key && m.sessionWasEditorLive && !view.EditorLive && view.Conflict == nil {
			// Quitting the full-screen editor returns to Crow (the board). Any
			// separate agent session keeps running in the host.
			m.detachSessionView()
			m.setMessage("Neovim exited; returned to Crow. Any agent session keeps running.", false)
			m.sessionWasEditorLive = false
		} else {
			m.sessionWasEditorLive = view.EditorLive
			m.sessionWasKey = view.Key
		}
	}
	if len(msg.snapshot.Sessions) > 0 {
		m.spinnerFrame++
	}
	return tea.Batch(m.scheduleSessionPoll(), m.inboxAttributionCmd())
}

func (m *Model) sessionRequest(req sessions.Request) sessions.Response {
	client, err := m.ensureSessionClient()
	if err != nil {
		m.setMessage(err.Error(), true)
		return sessions.Response{Error: err.Error()}
	}
	resp, err := client.Do(req)
	if err != nil {
		m.setMessage("Session host error: "+err.Error(), true)
		return sessions.Response{Error: err.Error()}
	}
	m.sessionSnapshotVersion++
	if resp.Error == "" {
		m.applySessionHostSnapshot(resp.Snapshot)
	} else {
		m.updateSessionSnapshot(resp.Snapshot)
	}
	if resp.Error != "" {
		m.setMessage(resp.Error, true)
	} else if resp.Message != "" {
		m.setMessage(resp.Message, false)
	}
	return resp
}

func (m *Model) updateSessionSnapshot(snapshot sessions.Snapshot) {
	m.updateSessionSnapshotFields(snapshot)
	m.recomputeActiveTabs()
}

func (m *Model) updateSessionSnapshotFields(snapshot sessions.Snapshot) {
	onDashboard := m.screen == ScreenInbox && m.inboxTab == 0
	var focused string
	if onDashboard {
		focused = m.selectedInboxRow().identity()
	}
	if m.sessionSnapshot == nil || !reflect.DeepEqual(*m.sessionSnapshot, snapshot) {
		m.sessionSnapshotChangeGen++
	}
	m.sessionSnapshot = &snapshot
	if m.sessionKey != "" {
		exact := false
		for _, view := range snapshot.Sessions {
			if view.Key == m.sessionKey {
				exact = true
				break
			}
		}
		if !exact {
			if alias, ok := uniqueSessionAlias(&snapshot, m.sessionKey); ok {
				m.sessionKey = alias.Key
			}
		}
	}
	if onDashboard {
		m.restoreInboxFocus(focused)
	}
	m.ensureInboxAttribution()
}

// sessionAliasMatches reports whether an associated provisional session
// explicitly records key as its former provisional identity. Title, card and
// board context are never treated as aliases.
func sessionAliasMatches(view sessions.SessionView, key string) bool {
	if key == "" || view.Key == key || view.Kind != sessions.SessionKindProvisional || view.Intake == nil {
		return false
	}
	if !view.Intake.Associated || strings.TrimSpace(view.Intake.ProvisionalKey) == "" {
		return false
	}
	return view.Intake.ProvisionalKey == key
}

// uniqueSessionAlias resolves one associated provisional alias, refusing
// ambiguous snapshots instead of guessing which conversation owns the old key.
func uniqueSessionAlias(snapshot *sessions.Snapshot, key string) (sessions.SessionView, bool) {
	if snapshot == nil || key == "" {
		return sessions.SessionView{}, false
	}
	var matched *sessions.SessionView
	for index := range snapshot.Sessions {
		view := &snapshot.Sessions[index]
		if !sessionAliasMatches(*view, key) {
			continue
		}
		if matched != nil {
			return sessions.SessionView{}, false
		}
		matched = view
	}
	if matched == nil {
		return sessions.SessionView{}, false
	}
	return *matched, true
}

func (m *Model) currentSessionView() (sessions.SessionView, bool) {
	if m.sessionSnapshot == nil || m.sessionKey == "" {
		return sessions.SessionView{}, false
	}
	for _, view := range m.sessionSnapshot.Sessions {
		if view.Key == m.sessionKey {
			return view, true
		}
	}
	if alias, ok := uniqueSessionAlias(m.sessionSnapshot, m.sessionKey); ok {
		return alias, true
	}
	return sessions.SessionView{}, false
}

func (m *Model) hostSessionForNote(notePath string) *sessions.SessionView {
	if m.sessionSnapshot == nil || strings.TrimSpace(notePath) == "" {
		return nil
	}
	key := sessions.NoteKey(notePath)
	for index := range m.sessionSnapshot.Sessions {
		view := &m.sessionSnapshot.Sessions[index]
		if view.Key == key || samePathish(view.NotePath, notePath) {
			return view
		}
	}
	return nil
}

// --- Target resolution and conversion --------------------------------------

func (m *Model) boardTaskLinkedNote(item markdown.Item) (path string, linked bool, err error) {
	if m.board == nil {
		if refs := vaults.ParseReferences(item.Text); len(refs) > 0 {
			return "", true, errors.New("no board is open")
		}
		return "", false, nil
	}
	return m.boardTaskLinkedNoteFor(m.board.path, item)
}

func (m *Model) boardTaskLinkedNoteFor(boardPath string, item markdown.Item) (path string, linked bool, err error) {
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
	if strings.TrimSpace(boardPath) == "" {
		return "", true, errors.New("no board is open")
	}
	if m.vaultIndex != nil {
		resolution := m.vaultIndex.Resolve(reference, boardPath)
		switch resolution.Status {
		case vaults.Ambiguous:
			return "", true, errors.New("the linked note is ambiguous in the authorized vaults; qualify the wiki link with a path")
		case vaults.Found:
			if _, statErr := os.Stat(resolution.Path); statErr != nil {
				return "", true, fmt.Errorf("the linked note is missing or inaccessible: %w", statErr)
			}
			return resolution.Path, true, nil
		}
	}
	// A link may resolve relative to the board folder even when that folder is
	// not an indexed vault.
	target := strings.TrimSpace(reference.Target)
	target = strings.TrimSuffix(target, ".md")
	if target == "" || strings.HasPrefix(target, "/") {
		return "", true, errors.New("the linked note is missing or outside the board folder")
	}
	candidate := filepath.Join(filepath.Dir(boardPath), filepath.FromSlash(target))
	if !strings.EqualFold(filepath.Ext(candidate), ".md") {
		candidate += ".md"
	}
	if info, statErr := os.Stat(candidate); statErr == nil && info.Mode().IsRegular() {
		return candidate, true, nil
	}
	return "", true, errors.New("the linked note is missing from the authorized vaults and board folder")
}

func (m *Model) convertSelectedBoardCard() (string, error) {
	if m.board == nil {
		return "", errors.New("no board is open")
	}
	item := m.selectedBoardItem()
	if item == nil {
		return "", errors.New("select a board card first")
	}
	guard := func(path string) error { return m.checkWriteLock(path) }
	notePath, err := filing.ConvertBoardCard(m.board.path, m.board.snapshot.Revision, item.ID, guard)
	if err != nil {
		return "", err
	}
	_ = m.reloadBoardSnapshot(m.board.path)
	m.refresh()
	m.recordObservedBoard()
	m.setMessage("Converted the card to "+display.SanitizeLine(filepath.Base(notePath))+"; the card now links the note.", false)
	return notePath, nil
}

func (m *Model) sessionBoardColumn(itemID int) (markdown.Column, int, bool) {
	if m.board == nil {
		return markdown.Column{}, 0, false
	}
	for columnIndex, column := range m.board.board.Columns {
		for _, item := range column.Cards {
			if item.ID == itemID {
				return column, columnIndex + 1, true
			}
		}
	}
	return markdown.Column{}, 0, false
}

func (m *Model) resolveSessionTarget(allowConvert bool) (sessionTarget, error) {
	switch m.screen {
	case ScreenBoard:
		if m.board == nil {
			return sessionTarget{}, errors.New("no board is open")
		}
		item := m.selectedBoardItem()
		if item == nil {
			return sessionTarget{}, errors.New("select a board card first")
		}
		if lock := m.boardLock(); lock != nil {
			return sessionTarget{}, errors.New("the board is locked by " + lock.Owner)
		}
		path, linked, err := m.boardTaskLinkedNote(*item)
		if err != nil {
			return sessionTarget{}, err
		}
		if !linked {
			if !allowConvert {
				return sessionTarget{}, errors.New("this board card is not linked to a note")
			}
			path, err = m.convertSelectedBoardCard()
			if err != nil {
				return sessionTarget{}, err
			}
		}
		canonical, err := canonicalPath(path)
		if err != nil {
			return sessionTarget{}, err
		}
		if lock := locks.Match(m.locks, canonical); lock != nil {
			return sessionTarget{}, errors.New("the linked note is locked by " + lock.Owner)
		}
		snapshot, err := safeio.Read(canonical)
		if err != nil {
			return sessionTarget{}, fmt.Errorf("the linked note is missing or inaccessible: %w", err)
		}
		projection := markdown.Parse(snapshot.Text, filepath.Base(canonical))
		title := strings.TrimSpace(projection.Title)
		if title == "" {
			title = titleFor(canonical)
		}
		column, boardColumn, ok := m.sessionBoardColumn(item.ID)
		if !ok {
			return sessionTarget{}, errors.New("the originating board card is no longer available")
		}
		cardKey := handoff.BoardKey(m.board.path, item.ID)
		return sessionTarget{
			Key: sessions.NoteKey(canonical), CardKey: cardKey, Title: title, NotePath: canonical,
			BoardPath: m.board.path, ColumnKey: handoff.BoardKey(m.board.path, column.ID), BoardColumn: boardColumn,
		}, nil
	case ScreenInbox:
		row := m.selectedInboxRow()
		if row.item == nil {
			return sessionTarget{}, errors.New("select an Inbox card with a linked note first")
		}
		return m.sessionTargetForInboxItem(*row.item)
	default:
		card := m.focusedCard()
		if card == nil {
			return sessionTarget{}, errors.New("select an available card first")
		}
		if card.Missing {
			return sessionTarget{}, errors.New("the source file is missing or inaccessible")
		}
		if card.Locked != nil {
			return sessionTarget{}, errors.New("the source file is locked by " + card.Locked.Owner)
		}
		canonical, err := canonicalPath(card.Path)
		if err != nil {
			return sessionTarget{}, err
		}
		if _, err := safeio.Read(canonical); err != nil {
			return sessionTarget{}, fmt.Errorf("the source file is missing or inaccessible: %w", err)
		}
		return sessionTarget{Key: sessions.NoteKey(canonical), CardKey: card.Membership.ID, Title: card.Projection.Title, NotePath: canonical}, nil
	}
}

func (m *Model) sessionTargetForInboxItem(item capture.Item) (sessionTarget, error) {
	if strings.TrimSpace(item.NotePath) == "" {
		return sessionTarget{}, errors.New("this Inbox card has no linked Markdown note yet")
	}
	canonical, err := canonicalPath(item.NotePath)
	if err != nil {
		return sessionTarget{}, err
	}
	if lock := locks.Match(m.locks, canonical); lock != nil {
		return sessionTarget{}, errors.New("the Inbox note is locked by " + lock.Owner)
	}
	if _, err := safeio.Read(canonical); err != nil {
		return sessionTarget{}, fmt.Errorf("the Inbox note is missing or inaccessible: %w", err)
	}
	return sessionTarget{Key: sessions.NoteKey(canonical), CardKey: "inbox:" + item.ID, Title: item.Title, NotePath: canonical}, nil
}

func (m *Model) startHostEditCard() tea.Cmd {
	target, err := m.resolveSessionTarget(true)
	if err != nil {
		m.setMessage(err.Error(), true)
		return nil
	}
	return m.startHostEditTarget(target)
}

func (m *Model) startHostEditItem(itemNotePath, title, itemID string) tea.Cmd {
	if strings.TrimSpace(itemNotePath) == "" {
		m.setMessage("This Inbox card has no linked Markdown note yet; create or retry its note first.", true)
		return nil
	}
	canonical, err := canonicalPath(itemNotePath)
	if err != nil {
		m.setMessage(err.Error(), true)
		return nil
	}
	if lock := locks.Match(m.locks, canonical); lock != nil {
		m.setMessage("The Inbox note is locked by "+lock.Owner, true)
		return nil
	}
	if _, err := safeio.Read(canonical); err != nil {
		m.setMessage("The Inbox note is missing or inaccessible: "+err.Error(), true)
		return nil
	}
	target := sessionTarget{Key: sessions.NoteKey(canonical), CardKey: "inbox:" + itemID, Title: title, NotePath: canonical}
	return m.startHostEditTarget(target)
}

func (m *Model) startHostEditTarget(target sessionTarget) tea.Cmd {
	if _, err := m.ensureSessionClient(); err != nil {
		m.setMessage(err.Error(), true)
		return nil
	}
	resp := m.sessionRequest(sessions.Request{
		Op: "open-editor", Key: target.Key, CardKey: target.CardKey,
		Title: target.Title, NotePath: target.NotePath, BoardPath: target.BoardPath,
		ColumnKey: target.ColumnKey, BoardColumn: target.BoardColumn,
	})
	if resp.Error != "" {
		return nil
	}
	if resp.Snapshot.Sessions != nil {
		m.sessionKey = target.Key
		m.mode = ModeSession
		m.sessionHistoryOpen = false
		m.sessionHistoryPos = 0
		m.syncSessionResize()
		if view, ok := m.currentSessionView(); ok {
			m.sessionWasEditorLive = view.EditorLive
			m.sessionWasKey = view.Key
		}
		if strings.Contains(resp.Message, "interrupted") {
			m.setMessage(resp.Message, true)
		} else if m.message == "" {
			m.setMessage("Neovim full-screen on "+display.SanitizeLine(filepath.Base(target.NotePath))+". ctrl+b returns without quitting it.", false)
		}
	}
	return m.sessionPollCmd()
}

func (m *Model) openHostAgentSession() tea.Cmd {
	target, err := m.resolveSessionTarget(true)
	if err != nil {
		m.setMessage(err.Error(), true)
		return nil
	}
	return m.openHostAgentTarget(target)
}

func (m *Model) openHostAgentTarget(target sessionTarget) tea.Cmd {
	snapshot, err := safeio.Read(target.NotePath)
	if err != nil {
		m.setMessage("The note could not be read for project resolution: "+err.Error(), true)
		return nil
	}
	folder, project, err := projects.Resolve(snapshot.Text, target.NotePath, m.projectsPath)
	if err != nil {
		var missing *projects.MissingError
		if errors.As(err, &missing) {
			target.Project = missing.Project
			m.pendingProjectOpen = &target
			m.openPrompt("project-folder", fmt.Sprintf("Project folder for %q", missing.Project), "", "Enter the existing folder for this project. The mapping is saved locally in project-folders.json; nothing is guessed.")
			return nil
		}
		m.setMessage(err.Error(), true)
		return nil
	}
	target.Project = project
	return m.openHostAgentWithFolder(target, folder)
}

func (m *Model) openHostAgentWithFolder(target sessionTarget, folder string) tea.Cmd {
	provider := m.persistentDefaultProvider()
	if _, err := m.ensureSessionClient(); err != nil {
		m.setMessage(err.Error(), true)
		return nil
	}
	resp := m.sessionRequest(sessions.Request{
		Op: "open-agent", Key: target.Key, CardKey: target.CardKey, Title: target.Title,
		NotePath: target.NotePath, BoardPath: target.BoardPath, ColumnKey: target.ColumnKey,
		BoardColumn: target.BoardColumn, WorkingFolder: folder, Project: target.Project,
		Provider: provider,
	})
	if resp.Error != "" {
		return nil
	}
	m.sessionKey = target.Key
	m.mode = ModeSession
	m.sessionHistoryOpen = false
	m.sessionHistoryPos = 0
	m.syncSessionResize()
	if view, ok := m.currentSessionView(); ok {
		m.sessionWasEditorLive = view.EditorLive
		m.sessionWasKey = view.Key
	}
	return m.sessionPollCmd()
}

func (m *Model) persistentDefaultProvider() agents.ProviderID {
	if m.agentDefaultProvider == "" {
		return agents.ProviderPi
	}
	return m.agentDefaultProvider
}

// --- Session input ----------------------------------------------------------

func (m *Model) sessionBindingMatches(binding string, msg tea.KeyPressMsg) bool {
	value := strings.ToLower(strings.TrimSpace(binding))
	if value == "" || strings.ContainsAny(value, " \t") || value == "leader" {
		return false
	}
	parts := strings.Split(value, "+")
	needCtrl, needShift, needAlt := false, false, false
	needSuper, needMeta, needHyper := false, false, false
	key := ""
	for _, part := range parts {
		switch part {
		case "ctrl", "control":
			needCtrl = true
		case "shift":
			needShift = true
		case "alt":
			needAlt = true
		case "meta":
			needMeta = true
		case "super", "cmd", "command":
			needSuper = true
		case "hyper":
			needHyper = true
		default:
			if key != "" {
				return false
			}
			key = part
		}
	}
	mod := msg.Mod &^ (tea.ModCapsLock | tea.ModNumLock | tea.ModScrollLock)
	hasCtrl := mod&tea.ModCtrl != 0
	hasShift := mod&tea.ModShift != 0
	hasAlt := mod&tea.ModAlt != 0
	hasSuper := mod&tea.ModSuper != 0
	hasMeta := mod&tea.ModMeta != 0
	hasHyper := mod&tea.ModHyper != 0
	if needCtrl != hasCtrl || needShift != hasShift ||
		needSuper != hasSuper || needHyper != hasHyper {
		return false
	}
	switch {
	case needAlt && needMeta:
		if !hasAlt || !hasMeta {
			return false
		}
	case needAlt:
		if !hasAlt || hasMeta {
			return false
		}
	case needMeta:
		// "meta" was historically an alias for Alt in keybindings.json.
		// Keep accepting ordinary Alt events while also accepting the
		// distinct Meta modifier for explicit new bindings.
		if !hasAlt && !hasMeta {
			return false
		}
	default:
		if hasAlt || hasMeta {
			return false
		}
	}
	switch key {
	case "space":
		return msg.Code == tea.KeySpace || msg.Text == " "
	case "tab":
		return msg.Code == tea.KeyTab
	case "enter", "return":
		return msg.Code == tea.KeyEnter
	case "esc", "escape":
		return msg.Code == tea.KeyEscape
	case "backspace":
		return msg.Code == tea.KeyBackspace
	case "delete":
		return msg.Code == tea.KeyDelete
	case "left":
		return msg.Code == tea.KeyLeft
	case "right":
		return msg.Code == tea.KeyRight
	case "up":
		return msg.Code == tea.KeyUp
	case "down":
		return msg.Code == tea.KeyDown
	case "home":
		return msg.Code == tea.KeyHome
	case "end":
		return msg.Code == tea.KeyEnd
	case "pgup", "pageup":
		return msg.Code == tea.KeyPgUp
	case "pgdown", "pagedown":
		return msg.Code == tea.KeyPgDown
	}
	if len(key) == 1 {
		code := rune(key[0])
		msgCode := msg.Code
		if msgCode >= 'A' && msgCode <= 'Z' {
			msgCode = msgCode - 'A' + 'a'
		}
		if msgCode == code || strings.EqualFold(msg.Text, key) {
			return true
		}
		// With Shift held, a shifted bracket/digit variant may arrive as the
		// shifted rune while Code reports the unshifted key.
		if msg.ShiftedCode != 0 && strings.EqualFold(string(msg.ShiftedCode), key) {
			return true
		}
	}
	return strings.EqualFold(msg.Text, key) || strings.EqualFold(msg.String(), value)
}

func (m *Model) handleSessionKey(msg tea.KeyPressMsg) tea.Cmd {
	view, ok := m.currentSessionView()
	if !ok {
		m.mode = ModeNormal
		return nil
	}
	if m.sessionHistoryOpen {
		return m.handleSessionHistoryKey(msg, view)
	}
	if view.Conflict != nil {
		switch msg.Text {
		case "1":
			m.sessionRequest(sessions.Request{Op: "resolve-conflict", Key: view.Key, Resolution: "keep-editor"})
			m.setMessage("Kept the Neovim version and wrote it to the note.", false)
		case "2":
			m.sessionRequest(sessions.Request{Op: "resolve-conflict", Key: view.Key, Resolution: "keep-disk"})
			m.setMessage("Kept the disk version; Neovim was asked to reload it.", false)
		case "3":
			m.sessionRequest(sessions.Request{Op: "resolve-conflict", Key: view.Key, Resolution: "keep-both"})
			m.setMessage("Kept the disk note and saved the Neovim version as a conflict copy.", false)
		}
		if m.sessionBindingMatches(m.keybindings.ReturnBoard, msg) {
			m.detachSessionView()
		}
		return nil
	}
	if m.sessionBindingMatches(m.keybindings.PaneSwitch, msg) {
		if view.Mode == sessions.ModeAgent {
			return nil
		}
		next := sessions.PaneEditor
		if view.Focus == sessions.PaneEditor {
			next = sessions.PaneAgent
		}
		m.sessionRequest(sessions.Request{Op: "focus", Key: view.Key, Pane: next})
		return nil
	}
	if m.sessionBindingMatches(m.keybindings.ReturnBoard, msg) {
		m.detachSessionView()
		return nil
	}
	if m.sessionBindingMatches(m.keybindings.ReturnSplit, msg) {
		if view.Mode == sessions.ModeAgent {
			return nil
		}
		if view.Mode != sessions.ModeSplit {
			m.sessionRequest(sessions.Request{Op: "set-mode", Key: view.Key, Mode: sessions.ModeSplit})
			m.syncSessionResize()
		}
		return nil
	}
	if m.sessionBindingMatches(m.keybindings.ResetEditor, msg) {
		if view.Mode == sessions.ModeAgent {
			return nil
		}
		m.sessionRequest(sessions.Request{Op: "reset-editor", Key: view.Key})
		return nil
	}
	if m.sessionBindingMatches(m.keybindings.ResetAgent, msg) {
		m.sessionRequest(sessions.Request{Op: "reset-agent", Key: view.Key})
		return nil
	}
	if m.sessionBindingMatches(m.keybindings.ResetBoth, msg) {
		m.sessionRequest(sessions.Request{Op: "reset-both", Key: view.Key})
		return nil
	}
	if m.sessionBindingMatches(m.keybindings.History, msg) {
		m.sessionHistoryOpen = true
		m.sessionHistoryPos = max(0, len(view.History)-1)
		return nil
	}
	if view.Interrupted {
		if msg.Text == "r" || msg.Code == tea.KeyEnter {
			m.sessionRequest(sessions.Request{Op: "fresh-start", Key: view.Key})
			m.syncSessionResize()
		}
		return nil
	}
	if view.Conflict != nil {
		return nil
	}
	data := agentKeyBytes(msg)
	if len(data) > 0 {
		m.sessionRequest(sessions.Request{Op: "input", Key: view.Key, Pane: view.Focus, Data: data})
	}
	return nil
}

func (m *Model) handleSessionPaste(content string) tea.Cmd {
	if m.sessionHistoryOpen || content == "" {
		return nil
	}
	view, ok := m.currentSessionView()
	if !ok || view.Interrupted || view.Conflict != nil {
		return nil
	}
	m.sessionRequest(sessions.Request{Op: "paste", Key: view.Key, Pane: view.Focus, Data: []byte(content)})
	return nil
}

func (m *Model) handleSessionHistoryKey(msg tea.KeyPressMsg, view sessions.SessionView) tea.Cmd {
	switch {
	case msg.Code == tea.KeyEscape || msg.Text == "q":
		m.sessionHistoryOpen = false
	case msg.Code == tea.KeyUp || msg.Text == "k":
		m.sessionHistoryPos = max(0, m.sessionHistoryPos-1)
	case msg.Code == tea.KeyDown || msg.Text == "j":
		m.sessionHistoryPos = min(max(0, len(view.History)-1), m.sessionHistoryPos+1)
	case msg.Code == tea.KeyEnter:
		if len(view.History) == 0 {
			return nil
		}
		pos := clamp(m.sessionHistoryPos, 0, len(view.History)-1)
		entry := view.History[pos]
		m.sessionHistoryOpen = false
		if !entry.Restorable {
			m.setMessage("This history entry is transcript-only ("+display.SanitizeLine(entry.Note)+") and cannot be resumed.", true)
			return nil
		}
		m.sessionRequest(sessions.Request{Op: "resume-history", Key: view.Key, HistoryID: entry.ID})
		return nil
	}
	return nil
}

func (m *Model) detachSessionView() {
	m.mode = ModeNormal
	m.sessionHistoryOpen = false
	m.sessionMousePane = ""
	m.sessionMouseKey = ""
	if m.screen == ScreenInbox {
		m.setMessage("Returned to Inbox. Any live session panes keep running.", false)
		return
	}
	m.setMessage("Returned to the board. The session keeps running in the background.", false)
}

// --- Size and rendering -----------------------------------------------------

const sessionPaneSeparator = " │ "

type sessionPaneLayout struct {
	editorCols      int
	editorRows      int
	editorOriginCol int
	editorOriginRow int
	agentCols       int
	agentRows       int
	agentOriginCol  int
	agentOriginRow  int
	splitWide       bool
	width           int
	headerRows      int
}

func (m *Model) sessionHeaderRows(view sessions.SessionView) int {
	rows := 3
	if view.Interrupted {
		rows++
	}
	if view.Conflict != nil {
		rows++
	}
	if m.message != "" {
		rows++
	}
	return rows
}

func (m *Model) sessionLayout(view sessions.SessionView) sessionPaneLayout {
	width := m.width
	if width <= 0 {
		width = 100
	}
	frameHeight := m.height
	if frameHeight <= 0 {
		frameHeight = 30
	}
	bodyHeight := max(1, frameHeight-4)
	headerRows := m.sessionHeaderRows(view)
	if view.Conflict != nil || view.Interrupted {
		return sessionPaneLayout{width: width, headerRows: headerRows}
	}
	remaining := max(1, bodyHeight-headerRows)
	// Frame rows: title, Active strip, status, then body headerRows.
	bodyTop := 3 + headerRows
	paneTop := bodyTop + 1 // the focused pane band occupies one row
	if view.Mode == sessions.ModeEditorFull {
		rows := max(1, remaining-1)
		return sessionPaneLayout{
			editorCols: max(1, width), editorRows: rows,
			editorOriginCol: 0, editorOriginRow: paneTop,
			width: width, headerRows: headerRows,
		}
	}
	if view.Mode == sessions.ModeAgent {
		rows := max(1, remaining-1)
		return sessionPaneLayout{
			agentCols: max(1, width), agentRows: rows,
			agentOriginCol: 0, agentOriginRow: paneTop,
			width: width, headerRows: headerRows,
		}
	}
	if width >= 92 {
		editorCols := max(30, width/2)
		agentCols := max(20, width-editorCols-3)
		rows := max(1, remaining-1)
		return sessionPaneLayout{
			editorCols: editorCols, editorRows: rows,
			editorOriginCol: 0, editorOriginRow: paneTop,
			agentCols: agentCols, agentRows: rows,
			agentOriginCol: editorCols + 3, agentOriginRow: paneTop,
			splitWide: true, width: width, headerRows: headerRows,
		}
	}
	usable := max(2, remaining-2)
	editorRows := max(1, usable/2)
	agentRows := max(1, usable-editorRows)
	editorCols := max(1, width)
	return sessionPaneLayout{
		editorCols: editorCols, editorRows: editorRows,
		editorOriginCol: 0, editorOriginRow: paneTop,
		agentCols: editorCols, agentRows: agentRows,
		agentOriginCol: 0, agentOriginRow: paneTop + editorRows + 1,
		width: width, headerRows: headerRows,
	}
}

func (m *Model) syncSessionResize() {
	view, ok := m.currentSessionView()
	if !ok || m.sessionClient == nil {
		return
	}
	layout := m.sessionLayout(view)
	if view.Conflict != nil || view.Interrupted {
		return
	}
	key := fmt.Sprintf("%s|%d|%s|%d,%d,%d,%d", view.Key, m.width, view.Mode, layout.editorCols, layout.editorRows, layout.agentCols, layout.agentRows)
	if key == m.sessionLastResize {
		return
	}
	m.sessionLastResize = key
	m.sessionRequest(sessions.Request{
		Op: "resize", Key: view.Key,
		EditorCols: layout.editorCols, EditorRows: layout.editorRows,
		AgentCols: layout.agentCols, AgentRows: layout.agentRows,
	})
}

func (m *Model) renderSession() string {
	view, ok := m.currentSessionView()
	if !ok {
		return m.frame("Crow · Session", "No live session selected.", "The session host has no matching card session.", m.keybindings.ReturnBoard+" back")
	}
	m.syncSessionResize()
	// Re-read the view after resize refreshed the snapshot.
	if updated, found := m.currentSessionView(); found {
		view = updated
	}
	width := m.width
	if width <= 0 {
		width = 100
	}
	if m.sessionHistoryOpen {
		return m.renderSessionHistory(view)
	}
	target := strings.TrimSpace(view.Title)
	if target == "" {
		if view.NotePath == "" || view.Kind == sessions.SessionKindProvisional {
			target = "Intake conversation"
		} else {
			target = "Session"
		}
	}
	target = display.SanitizeLine(target)
	if view.NotePath != "" {
		target += " · note " + display.SanitizeLine(filepath.Base(view.NotePath)) +
			" · " + display.SanitizeLine(homePath(view.NotePath))
	} else if view.BoardPath != "" {
		target += " · board " + display.SanitizeLine(filepath.Base(view.BoardPath)) +
			" · " + display.SanitizeLine(homePath(view.BoardPath))
	}
	header := []string{
		"✦ Session · " + target,
	}
	meta := "Mode: " + view.Mode + " · Focus: " + strings.ToUpper(view.Focus)
	if view.Provider != "" {
		meta += " · Provider: " + display.SanitizeLine(view.Provider)
	}
	if view.WorkingFolder != "" {
		meta += " · Folder: " + display.SanitizeLine(view.WorkingFolder)
		if view.Project != "" {
			meta += " · Project: " + display.SanitizeLine(view.Project)
		}
	}
	header = append(header, meta)
	status := "Activity: " + sessionActivityLabel(view)
	if view.Intake != nil {
		if view.Intake.PromptState != "" {
			status += " · Intake: " + display.SanitizeLine(string(view.Intake.PromptState))
		}
		if view.Intake.PromptError != "" {
			status += " · " + display.SanitizeLine(view.Intake.PromptError)
		}
	}
	if view.StatusMessage != "" {
		status += " · " + display.SanitizeLine(view.StatusMessage)
	}
	header = append(header, status)
	if view.Interrupted {
		header = append(header, "! INTERRUPTED · the previous host or machine did not survive. Saved files and history were preserved; unsaved in-memory state is not claimed. Press r to start fresh.")
	}
	if view.Conflict != nil {
		header = append(header, "! CONFLICT · the note changed on disk while Neovim has unsaved edits. Both versions are preserved: 1 keep Neovim · 2 keep disk · 3 keep both")
	}
	if m.message != "" {
		header = append(header, "Status: "+display.SanitizeLine(m.message))
	}
	layout := m.sessionLayout(view)
	body := append([]string{}, header...)
	if view.Conflict != nil {
		body = append(body, m.renderSessionConflict(view, width, layout)...)
	} else if view.Interrupted {
		body = append(body, m.renderSessionHistoryList(view, width, max(2, m.bodyHeight()-len(header)-1))...)
	} else if view.Mode == sessions.ModeEditorFull {
		body = append(body, m.agentPaneBand(" NVIM · "+display.SanitizeLine(filepath.Base(view.NotePath)), width, true))
		body = append(body, sessionPaneLines(view.EditorLines, layout.editorCols, layout.editorRows)...)
	} else if view.Mode == sessions.ModeAgent {
		body = append(body, m.agentPaneBand(" AGENT · "+display.SanitizeLine(view.Provider), layout.agentCols, true))
		body = append(body, sessionPaneLines(view.AgentLines, layout.agentCols, layout.agentRows)...)
	} else if layout.splitWide {
		editorActive := view.Focus == sessions.PaneEditor
		agentActive := view.Focus == sessions.PaneAgent
		body = append(body, m.agentPaneBand(" NVIM", layout.editorCols, editorActive)+sessionPaneSeparator+m.agentPaneBand(" AGENT · "+display.SanitizeLine(view.Provider), layout.agentCols, agentActive))
		editorLines := sessionPaneLines(view.EditorLines, layout.editorCols, layout.editorRows)
		agentLines := sessionPaneLines(view.AgentLines, layout.agentCols, layout.agentRows)
		for row := 0; row < layout.editorRows; row++ {
			left := ""
			if row < len(editorLines) {
				left = editorLines[row]
			}
			right := ""
			if row < len(agentLines) {
				right = agentLines[row]
			}
			body = append(body, fitBlock(left, layout.editorCols)+sessionPaneSeparator+fitBlock(right, layout.agentCols))
		}
	} else {
		editorActive := view.Focus == sessions.PaneEditor
		agentActive := view.Focus == sessions.PaneAgent
		body = append(body, m.agentPaneBand(" NVIM", width, editorActive))
		body = append(body, sessionPaneLines(view.EditorLines, layout.editorCols, layout.editorRows)...)
		body = append(body, m.agentPaneBand(" AGENT · "+display.SanitizeLine(view.Provider), width, agentActive))
		body = append(body, sessionPaneLines(view.AgentLines, layout.agentCols, layout.agentRows)...)
	}
	titleName := strings.TrimSpace(view.Title)
	if titleName == "" {
		if view.NotePath == "" || view.Kind == sessions.SessionKindProvisional {
			titleName = "Intake conversation"
		} else {
			titleName = "Session"
		}
	}
	titleText := "Crow · Session · " + display.SanitizeLine(titleName)
	if view.Provider != "" {
		titleText += " · " + strings.ToUpper(view.Provider)
	}
	if view.Conflict != nil {
		titleText += " · CONFLICT"
	} else if view.Interrupted {
		titleText += " · INTERRUPTED"
	}
	footer := m.sessionFooter(view)
	return m.frame(titleText, sessionActivityLabel(view), strings.Join(body, "\n"), footer)
}

func sessionActivityLabel(view sessions.SessionView) string {
	if view.Interrupted {
		return "interrupted"
	}
	switch view.Activity {
	case sessions.ActivityWorking:
		return "working"
	case sessions.ActivityWaiting:
		return "waiting for input"
	case sessions.ActivityCompleted:
		return "completed"
	case sessions.ActivityError:
		return "error"
	default:
		if view.AgentLive {
			return "active"
		}
		return "neutral"
	}
}

func (m *Model) sessionFooter(view sessions.SessionView) string {
	kb := m.keybindings
	back := kb.ReturnBoard + " board"
	if m.screen == ScreenInbox {
		back = kb.ReturnBoard + " Inbox"
	}
	if view.Conflict != nil {
		return "1 keep Neovim · 2 keep disk · 3 keep both · " + back
	}
	if view.Interrupted {
		return "r start fresh · " + back + " · " + kb.History + " history"
	}
	if view.Mode == sessions.ModeAgent {
		return strings.Join([]string{kb.ResetAgent + " reset agent", kb.History + " history", back}, " · ")
	}
	parts := []string{kb.PaneSwitch + " switch pane"}
	if view.Mode != sessions.ModeSplit {
		parts = append(parts, kb.ReturnSplit+" split")
	}
	parts = append(parts, back, kb.ResetEditor+" reset editor", kb.ResetAgent+" reset agent", kb.History+" history")
	return strings.Join(parts, " · ")
}

func sessionPaneLines(lines []string, width, rows int) []string {
	result := make([]string, 0, rows)
	for index := 0; index < rows; index++ {
		line := ""
		if index < len(lines) {
			line = display.SanitizeStyledLine(lines[index])
		}
		result = append(result, fitBlock(line, width))
	}
	return result
}

func (m *Model) renderSessionConflict(view sessions.SessionView, width int, layout sessionPaneLayout) []string {
	conflict := view.Conflict
	if conflict == nil {
		return nil
	}
	var result []string
	result = append(result, "Disk: "+display.SanitizeLine(conflict.DiskSnapshotPath)+" · Neovim: "+display.SanitizeLine(conflict.LocalSnapshotPath))
	if conflict.QueryError != "" {
		result = append(result, "Query error: "+display.SanitizeLine(conflict.QueryError))
	}
	if width >= 92 {
		leftWidth := max(30, width/2)
		rightWidth := max(20, width-leftWidth-3)
		result = append(result, m.agentPaneBand(" DISK VERSION", leftWidth, false)+" "+m.agentPaneBand(" NEOVIM UNSAVED VERSION", rightWidth, false))
		diskLines := wrapText(display.Sanitize(conflict.DiskText), leftWidth)
		localLines := wrapText(display.Sanitize(conflict.LocalText), rightWidth)
		diskSplit := strings.Split(diskLines, "\n")
		localSplit := strings.Split(localLines, "\n")
		rows := min(max(len(diskSplit), len(localSplit)), max(4, m.bodyHeight()-8))
		for index := 0; index < rows; index++ {
			left, right := "", ""
			if index < len(diskSplit) {
				left = diskSplit[index]
			}
			if index < len(localSplit) {
				right = localSplit[index]
			}
			result = append(result, fitBlock(truncatePlain(left, leftWidth), leftWidth)+" │ "+fitBlock(truncatePlain(right, rightWidth), rightWidth))
		}
		return result
	}
	result = append(result, "--- Disk version ---")
	result = append(result, strings.Split(wrapText(display.Sanitize(conflict.DiskText), width), "\n")...)
	result = append(result, "--- Neovim unsaved version ---")
	result = append(result, strings.Split(wrapText(display.Sanitize(conflict.LocalText), width), "\n")...)
	return result
}

func (m *Model) renderSessionHistory(view sessions.SessionView) string {
	body := m.renderSessionHistoryList(view, m.width, max(3, m.bodyHeight()-4))
	return m.frame("Crow · Session history · "+display.SanitizeLine(view.Title), "Previous conversations for this card. Restorable entries resume with the recorded provider identity.", strings.Join(body, "\n"), "↑↓ select · enter resume · esc close")
}

func (m *Model) renderSessionHistoryList(view sessions.SessionView, width, rows int) []string {
	if len(view.History) == 0 {
		return []string{truncatePlain("✦ No previous conversations for this card.", width)}
	}
	pos := clamp(m.sessionHistoryPos, 0, len(view.History)-1)
	result := []string{truncatePlain("✦ Previous conversations", width)}
	for index := len(view.History) - 1; index >= 0; index-- {
		entry := view.History[index]
		marker := "  "
		if index == pos {
			marker = "▶ "
		}
		state := "○ transcript only"
		if entry.Restorable {
			state = "✓ resumable"
		}
		line := fmt.Sprintf("%s%s · %s · %s · %s", marker, state, entry.Provider, entry.StartedAt.Format("2006-01-02 15:04"), entry.Note)
		result = append(result, truncatePlain(display.SanitizeLine(line), width))
		if index == pos {
			result = append(result, truncatePlain("   conversation: "+display.SanitizeLine(entry.ConversationID), width))
			result = append(result, truncatePlain("   transcript: "+display.SanitizeLine(entry.TranscriptPath), width))
		}
		if len(result) >= rows {
			break
		}
	}
	return result
}

func (m *Model) sessionPaneRect(view sessions.SessionView, layout sessionPaneLayout, pane string) (originX, originY, cols, rows int, ok bool) {
	if view.Mode == sessions.ModeEditorFull {
		if pane != sessions.PaneEditor || layout.editorCols <= 0 || layout.editorRows <= 0 {
			return 0, 0, 0, 0, false
		}
		return layout.editorOriginCol, layout.editorOriginRow, layout.editorCols, layout.editorRows, true
	}
	switch pane {
	case sessions.PaneEditor:
		if layout.editorCols <= 0 || layout.editorRows <= 0 {
			return 0, 0, 0, 0, false
		}
		return layout.editorOriginCol, layout.editorOriginRow, layout.editorCols, layout.editorRows, true
	case sessions.PaneAgent:
		if layout.agentCols <= 0 || layout.agentRows <= 0 {
			return 0, 0, 0, 0, false
		}
		return layout.agentOriginCol, layout.agentOriginRow, layout.agentCols, layout.agentRows, true
	default:
		return 0, 0, 0, 0, false
	}
}

func (m *Model) sessionPaneAt(view sessions.SessionView, layout sessionPaneLayout, x, y int) (pane string, localX, localY int, ok bool) {
	if ox, oy, cols, rows, found := m.sessionPaneRect(view, layout, sessions.PaneEditor); found &&
		x >= ox && x < ox+cols && y >= oy && y < oy+rows {
		return sessions.PaneEditor, x - ox, y - oy, true
	}
	if ox, oy, cols, rows, found := m.sessionPaneRect(view, layout, sessions.PaneAgent); found &&
		x >= ox && x < ox+cols && y >= oy && y < oy+rows {
		return sessions.PaneAgent, x - ox, y - oy, true
	}
	return "", 0, 0, false
}

func (m *Model) sessionCursor(view sessions.SessionView) *tea.Cursor {
	if m.sessionHistoryOpen || view.Conflict != nil || view.Interrupted {
		return nil
	}
	pane := view.Focus
	if view.Mode == sessions.ModeEditorFull {
		pane = sessions.PaneEditor
	} else if view.Mode == sessions.ModeAgent {
		pane = sessions.PaneAgent
	}
	cursor := view.EditorCursor
	if pane == sessions.PaneAgent {
		cursor = view.AgentCursor
	}
	if !cursor.OK || cursor.Hidden {
		return nil
	}
	layout := m.sessionLayout(view)
	originX, originY, cols, rows, ok := m.sessionPaneRect(view, layout, pane)
	if !ok || rows <= 0 || cols <= 0 {
		return nil
	}
	if cursor.Row < 0 || cursor.Row >= rows {
		return nil
	}
	column := clamp(cursor.Col, 0, cols-1)
	shape := tea.CursorBlock
	switch cursor.Shape {
	case "bar":
		shape = tea.CursorBar
	case "underline":
		shape = tea.CursorUnderline
	}
	return &tea.Cursor{
		Position: tea.Position{X: originX + column, Y: originY + cursor.Row},
		Shape:    shape,
		Blink:    cursor.Blink,
	}
}

func (m *Model) sessionUsesMouse(view sessions.SessionView) bool {
	if m.sessionHistoryOpen || view.Conflict != nil || view.Interrupted {
		return false
	}
	if view.Mode == sessions.ModeEditorFull {
		return view.EditorLive && view.EditorMouse
	}
	return (view.EditorLive && view.EditorMouse) || (view.AgentLive && view.AgentMouse)
}

func sessionMouseAction(msg tea.MouseMsg) string {
	switch msg.(type) {
	case tea.MouseClickMsg:
		return "press"
	case tea.MouseReleaseMsg:
		return "release"
	case tea.MouseMotionMsg:
		return "motion"
	case tea.MouseWheelMsg:
		return "wheel"
	default:
		return ""
	}
}

func sessionMouseButton(button tea.MouseButton) string {
	switch button {
	case tea.MouseLeft:
		return "left"
	case tea.MouseMiddle:
		return "middle"
	case tea.MouseRight:
		return "right"
	case tea.MouseWheelUp:
		return "wheel-up"
	case tea.MouseWheelDown:
		return "wheel-down"
	case tea.MouseWheelLeft:
		return "wheel-left"
	case tea.MouseWheelRight:
		return "wheel-right"
	case tea.MouseBackward:
		return "backward"
	case tea.MouseForward:
		return "forward"
	case tea.MouseButton10:
		return "button10"
	case tea.MouseButton11:
		return "button11"
	default:
		return ""
	}
}

func sessionMouseMods(mod tea.KeyMod) []string {
	var mods []string
	if mod&tea.ModShift != 0 {
		mods = append(mods, "shift")
	}
	if mod&tea.ModAlt != 0 {
		mods = append(mods, "alt")
	}
	if mod&tea.ModCtrl != 0 {
		mods = append(mods, "ctrl")
	}
	return mods
}

func (m *Model) handleSessionMouse(msg tea.MouseMsg) {
	if m.sessionHistoryOpen {
		return
	}
	view, ok := m.currentSessionView()
	if !ok || view.Interrupted || view.Conflict != nil {
		return
	}
	action := sessionMouseAction(msg)
	if action == "" {
		return
	}
	mouse := msg.Mouse()
	layout := m.sessionLayout(view)
	var pane string
	var localX, localY int
	if action == "motion" || action == "release" {
		if m.sessionMouseKey == view.Key && m.sessionMousePane != "" {
			if ox, oy, cols, rows, found := m.sessionPaneRect(view, layout, m.sessionMousePane); found {
				pane = m.sessionMousePane
				localX = clamp(mouse.X-ox, 0, cols-1)
				localY = clamp(mouse.Y-oy, 0, rows-1)
			}
		}
	}
	if pane == "" {
		pane, localX, localY, ok = m.sessionPaneAt(view, layout, mouse.X, mouse.Y)
		if !ok {
			return
		}
	}
	if (pane == sessions.PaneEditor && !view.EditorLive) || (pane == sessions.PaneAgent && !view.AgentLive) {
		return
	}
	if action == "press" {
		if view.Mode == sessions.ModeSplit && view.Focus != pane {
			m.sessionRequest(sessions.Request{Op: "focus", Key: view.Key, Pane: pane})
		}
		m.sessionMousePane = pane
		m.sessionMouseKey = view.Key
	}
	if action == "release" {
		m.sessionMousePane = ""
		m.sessionMouseKey = ""
	}
	m.sessionRequest(sessions.Request{
		Op: "mouse", Key: view.Key, Pane: pane,
		Mouse: &sessions.MouseInput{
			X: localX, Y: localY,
			Button: sessionMouseButton(mouse.Button),
			Action: action,
			Mods:   sessionMouseMods(mouse.Mod),
		},
	})
}

func (m *Model) hostSessionView(notePath, cardKey string) *sessions.SessionView {
	var view *sessions.SessionView
	if notePath != "" {
		view = m.hostSessionForNote(notePath)
	}
	// A line-based board key is only a launch snapshot. Once a card resolves
	// to a note, never attach a different note's session by a shifted line ID.
	if view == nil && notePath == "" && m.sessionSnapshot != nil && cardKey != "" {
		for index := range m.sessionSnapshot.Sessions {
			candidate := &m.sessionSnapshot.Sessions[index]
			if candidate.CardKey == cardKey || candidate.Key == cardKey {
				view = candidate
				break
			}
		}
	}
	return view
}

// hostAgentIndicator returns the live persistent-host activity cue for a card
// if one exists; it never guesses when activity is unknown (neutral active).
func (m *Model) hostAgentIndicator(notePath, cardKey string) string {
	view := m.hostSessionView(notePath, cardKey)
	if view == nil {
		return ""
	}
	provider := strings.ToUpper(view.Provider)
	if view.Interrupted {
		return "! Agent · interrupted"
	}
	switch view.Activity {
	case sessions.ActivityWorking:
		return m.spinnerGlyph() + " Agent · working"
	case sessions.ActivityWaiting:
		return "○ Agent · waiting"
	case sessions.ActivityCompleted:
		return "✓ Agent · completed"
	case sessions.ActivityError:
		return "! Agent · error"
	default:
		if view.AgentLive {
			if provider != "" {
				return "● Agent · active (" + provider + ")"
			}
			return "● Agent · active"
		}
	}
	return ""
}

func (m *Model) linkInboxExistingNote(itemID, raw string) error {
	canonical, err := canonicalPath(raw)
	if err != nil {
		return err
	}
	info, err := os.Stat(canonical)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("choose an existing Markdown note inside an authorized vault")
	}
	if !strings.EqualFold(filepath.Ext(canonical), ".md") {
		return errors.New("only Markdown notes can be linked")
	}
	authorized := false
	for _, vault := range m.ws.Vaults {
		root, err := canonicalPath(vault.Path)
		if err != nil {
			continue
		}
		if canonical == root || strings.HasPrefix(canonical, root+string(filepath.Separator)) {
			authorized = true
			break
		}
	}
	if !authorized {
		return errors.New("that note is not inside an authorized vault; add its vault first or capture it as a Crow-owned note")
	}
	item, ok := m.ws.InboxItem(itemID)
	if !ok || item.IsFiled() {
		return errors.New("that Inbox card is no longer active")
	}
	err = workspace.Mutate(m.workspacePath, func(loaded *workspace.Workspace) error {
		for index := range loaded.InboxItems {
			if loaded.InboxItems[index].ID != itemID {
				continue
			}
			if loaded.InboxItems[index].IsFiled() {
				return errors.New("that Inbox card is no longer active")
			}
			loaded.InboxItems[index].NotePath = canonical
			loaded.InboxItems[index].NoteKind = "existing"
			loaded.InboxItems[index].NoteError = ""
			return nil
		}
		return errors.New("that Inbox card no longer exists")
	})
	if err != nil {
		return err
	}
	m.reloadWorkspaceFromDisk()
	m.setMessage("Linked the Inbox card to existing note "+display.SanitizeLine(filepath.Base(canonical))+". Moving the card will leave that note in place.", false)
	return nil
}

func (m *Model) isLeaderKey(msg tea.KeyPressMsg) bool {
	leader := m.keybindings.Leader
	if strings.TrimSpace(leader) == "" {
		leader = "space"
	}
	if !strings.Contains(leader, "+") && strings.ToLower(strings.TrimSpace(leader)) != "space" {
		return len([]rune(strings.TrimSpace(leader))) == 1 && strings.EqualFold(msg.Text, strings.TrimSpace(leader))
	}
	return m.sessionBindingMatches(leader, msg)
}

func (m *Model) sessionContextActions() []actionItem {
	if !m.sessionsEnabled || m.sessionSnapshot == nil {
		return nil
	}
	var view *sessions.SessionView
	if target, err := m.resolveSessionTarget(false); err == nil {
		if byNote := m.hostSessionForNote(target.NotePath); byNote != nil {
			copy := *byNote
			view = &copy
		}
	}
	if view == nil {
		return nil
	}
	items := []actionItem{
		{ID: "session-reset-editor", Title: "Reset editor (Neovim) immediately", Detail: "Restart Neovim on the same note; no confirmation", Enabled: true},
		{ID: "session-reset-agent", Title: "Reset agent conversation", Detail: "Start a new conversation; previous stays in history", Enabled: true},
		{ID: "session-reset-both", Title: "Reset editor and agent", Detail: "Immediate editor reset and new agent conversation", Enabled: true},
	}
	if view.Provider != "" {
		items = append(items, actionItem{
			ID: "session-restart-default-provider", Title: "Restart agent with default provider (" + m.persistentDefaultProvider().Title() + ")",
			Detail: "Stop the current agent and keep its conversation in history", Enabled: true,
		})
	}
	if view.Interrupted {
		items = append(items, actionItem{ID: "session-fresh-start", Title: "Start a fresh session", Detail: "Previous host was interrupted; saved files and history remain", Enabled: true})
	}
	if len(view.History) > 0 {
		items = append(items, actionItem{ID: "session-history", Title: "Session history…", Detail: fmt.Sprintf("%d previous conversation(s)", len(view.History)), Enabled: true})
	}
	return items
}

func (m *Model) runSessionAction(id string) bool {
	if !strings.HasPrefix(id, "session-") {
		return false
	}
	if id == "session-history" {
		view, ok := m.currentSessionView()
		if !ok {
			target, err := m.resolveSessionTarget(false)
			if err != nil {
				m.setMessage(err.Error(), true)
				return true
			}
			if host := m.hostSessionForNote(target.NotePath); host != nil {
				m.sessionKey = host.Key
				view = *host
				ok = true
				m.mode = ModeSession
				m.syncSessionResize()
			}
		}
		if !ok {
			m.setMessage("No session history is available for the selected card.", false)
			return true
		}
		m.sessionHistoryOpen = true
		m.sessionHistoryPos = max(0, len(view.History)-1)
		return true
	}
	view, ok := m.currentSessionView()
	if !ok {
		target, err := m.resolveSessionTarget(false)
		if err != nil {
			m.setMessage(err.Error(), true)
			return true
		}
		host := m.hostSessionForNote(target.NotePath)
		if host == nil {
			m.setMessage("No live Neovim/agent session exists for the selected card.", false)
			return true
		}
		m.sessionKey = host.Key
		view = *host
		ok = true
	}
	if !ok {
		return true
	}
	if id == "session-restart-default-provider" {
		response := m.sessionRequest(sessions.Request{Op: "restart-agent-provider", Key: view.Key, Provider: m.persistentDefaultProvider()})
		if response.Error == "unknown session request restart-agent-provider" {
			m.setMessage("The detached session host needs updating. Save edits and finish active agents before restarting it.", true)
		}
		return true
	}
	op := map[string]string{
		"session-reset-editor": "reset-editor",
		"session-reset-agent":  "reset-agent",
		"session-reset-both":   "reset-both",
		"session-fresh-start":  "fresh-start",
	}[id]
	if op == "" {
		return false
	}
	m.sessionRequest(sessions.Request{Op: op, Key: view.Key})
	return true
}
