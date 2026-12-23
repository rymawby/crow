package ui

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/agents"
	"crow/tui/internal/automation"
	"crow/tui/internal/capture"
	"crow/tui/internal/display"
	"crow/tui/internal/filters"
	"crow/tui/internal/host"
	"crow/tui/internal/inboxattr"
	"crow/tui/internal/linkage"
	"crow/tui/internal/locks"
	"crow/tui/internal/markdown"
	"crow/tui/internal/observation"
	"crow/tui/internal/safeio"
	"crow/tui/internal/sessions"
	"crow/tui/internal/vaults"
	"crow/tui/internal/workspace"
	"crow/tui/platform/bookmarks"
	platformcapture "crow/tui/platform/capture"
	"crow/tui/platform/clipboard"
)

type Screen int

const (
	ScreenWorkspace Screen = iota
	ScreenBoard
	ScreenInbox
	ScreenLinkage
)

type Mode int

const (
	ModeNormal Mode = iota
	ModeDetail
	ModeHelp
	ModePalette
	ModeFilter
	ModePrompt
	ModeConfirm
	ModeAction
	ModeLeader
	ModeLinks
	ModeAgent
	ModeAgentPrompts
	ModeAgentPicker
	ModeBindings
	ModeRules
	ModeScriptSplit
	ModeSession
	ModeNoteCollision
	ModeActiveTabs
)

type Options struct {
	WorkspacePath   string
	Paths           []string
	LockPath        string
	DraftsDir       string
	Editor          func(string) tea.Cmd
	Reveal          func(string) error
	NoColor         bool
	Now             func() time.Time
	Opener          linkage.Opener
	Clipboard       linkage.Clipboard
	Capturer        linkage.Capturer
	Bookmarks       linkage.BookmarkResolver
	StagingRoot     string
	AttachmentsRoot string

	// ObsidianAvailable reports whether an installed Obsidian application can
	// handle an obsidian:// URL. Tests inject a deterministic probe; the
	// production default only inspects installed application paths.
	ObsidianAvailable func() bool

	// Agent process and state boundaries. Tests inject a starter and executable
	// check; production uses a real PTY and installed provider CLIs.
	AgentStarter            agents.Starter
	AgentLauncher           func(provider agents.ProviderID, conversationID string, resume bool, outerSandbox bool) (string, []string)
	AgentExecutable         func(string) bool
	AgentIsolationEnv       agents.IsolationEnv
	AgentConversationFinder func(cwd string, since time.Time) string
	AgentStagingRoot        string
	AgentDraftsDir          string
	AgentPromptFolder       string
	AgentDefaultProvider    agents.ProviderID
	// AgentEditorExecutable probes the embedded editor (nvim). It is separate
	// from AgentExecutable so a provider-available fixture does not force a real
	// editor; production probes exec.LookPath("nvim").
	AgentEditorExecutable func(string) bool

	// Observation boundaries and periods. Tests inject a script executor and
	// a short debounce; production uses the automation host defaults.
	AutomationScripts   automation.ScriptExecutor
	AutomationLauncher  automation.T3Launcher
	ObservationDebounce time.Duration

	// Persistent interactive session host boundaries. Tests may inject a host
	// client/keybindings/project mapping path; production defaults use the
	// detached crow host and files beside the workspace.
	SessionHost      *sessions.Client
	SessionRoot      string
	SessionInProcess bool
	KeybindingsPath  string
	ProjectsPath     string
}

type position struct {
	Col int
	Row int
}

type Card struct {
	Membership workspace.File
	Path       string
	Filename   string
	Projection markdown.Projection
	Status     markdown.Workflow
	Snapshot   safeio.Snapshot
	Missing    bool
	Err        string
	Locked     *locks.Lock
}

type boardState struct {
	savedViewID string
	path        string
	title       string
	snapshot    safeio.Snapshot
	board       markdown.Board
	filter      string
	selection   position
	// activeColumn is the index of a column the user explicitly selected or
	// navigated into. It is -1 on board open. Card creation uses it instead of
	// the cursor so an all-hidden board with no active column offers the full
	// board chooser.
	activeColumn int
	colStart     int
	scroll       []int
}

type detailState struct {
	kind        string
	title       string
	path        string
	subtitle    string
	text        string
	warnings    []string
	sourceURL   string
	editable    bool
	scroll      int
	boardItemID int
	membership  string
	draft       *workspace.Draft
	lock        *locks.Lock
	links       []linkView
	inboxItemID string
	inboxItem   *capture.Item
	attachments []capture.Attachment
}

type linkView struct {
	reference string
	ref       vaults.Reference
	status    string
	path      string
	detail    string
	fragment  string
	choices   []linkChoice
}

type linkChoice struct {
	path  string
	label string
}

type actionItem struct {
	ID      string
	Title   string
	Detail  string
	Key     string
	Enabled bool
}

type actionMenuState struct {
	items  []actionItem
	cursor int
}

type promptState struct {
	choices      []string
	choiceScroll int
	savedNote    string
	pendingID    string
	kind         string
	title        string
	value        string
	cursor       int
	err          string
	hint         string
}

type confirmState struct {
	title  string
	body   string
	action string
}

type paletteItem struct {
	ID      string
	Title   string
	Detail  string
	Kind    string
	Enabled bool
	Reason  string

	// Recent marks a row that belongs to the Recent Boards section and its
	// zero-based position in the persisted recent list. The empty-query list
	// shows only the first entries; queries search the whole list.
	Recent     bool
	RecentRank int
}

type paletteState struct {
	query  string
	cursor int
	items  []paletteItem
	// boardsOnly turns the palette surface into the Inbox board jump: only
	// Board destinations are ranked, while discovery and activation share the
	// same background/revalidation path as the command palette.
	boardsOnly bool

	// Background discovery state. The command catalog is usable while
	// authorized Markdown is still being examined for Kanban markers.
	highlightID     string
	discoveryIndex  int
	discoveredCount int
	scanning        bool
	scanned         int
	total           int
	found           int
	// notice reports a target that changed before activation. It stays visible
	// in the palette until the next query edit or arrow move.
	notice string
}

// paletteDiscoveryToken lets the UI stop an in-flight discovery batch at the
// next file boundary when the palette closes or is replaced.
type paletteDiscoveryToken struct {
	mu       sync.Mutex
	stopFlag bool
}

func (t *paletteDiscoveryToken) cancel() {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.stopFlag = true
	t.mu.Unlock()
}

func (t *paletteDiscoveryToken) cancelled() bool {
	if t == nil {
		return true
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.stopFlag
}

type linksState struct {
	cursor       int
	choosing     bool
	choiceCursor int
	choiceLink   linkView
}

type pendingEdit struct {
	kind            string
	targetPath      string
	draftPath       string
	draftID         string
	revision        safeio.Revision
	baseline        string
	boardItemID     int
	targetText      string
	membershipID    string
	recovery        bool
	draftTextAtOpen string
}

type Model struct {
	opts              Options
	workspacePath     string
	ws                *workspace.Workspace
	locks             []locks.Lock
	lockFixture       locks.Provider
	screen            Screen
	mode              Mode
	view              string
	filter            string
	width             int
	height            int
	cards             []Card
	selection         position
	colStart          int
	scroll            []int
	board             *boardState
	detail            *detailState
	actionMenu        *actionMenuState
	leader            *leaderMenu
	prompt            *promptState
	confirm           *confirmState
	palette           *paletteState
	paletteProbe      func(string) bool
	paletteToken      *paletteDiscoveryToken
	paletteGen        int
	links             *linksState
	bindings          *bindingState
	rules             *ruleReviewState
	automationEdit    *automationEditState
	script            *scriptEditorState
	scriptTicking     bool
	message           string
	messageError      bool
	editor            func(string) tea.Cmd
	reveal            func(string) error
	obsidianAvailable func() bool
	now               func() time.Time
	draftsDir         string
	quit              bool
	color             bool
	vaultIndex        *vaults.Index
	vaultExclusions   vaults.Exclusions
	authorized        []string
	vaultUnavailable  []string
	pending           *pendingEdit
	history           []historyEntry
	navigatingBack    bool
	filterSelectAll   bool
	filterDraft       *filterDraft
	standaloneDraft   *standaloneViewDraft
	creation          *creationRequest
	intake            *intakeDraft

	inboxCursor            int
	inboxTab               int
	inboxScroll            int
	inboxReturn            Screen
	boardReturn            Screen
	inboxTarget            *capture.Item
	inboxTransfer          *inboxTransferState
	inboxAttr              map[inboxAttributionSource]inboxattr.Context
	inboxAttrGeneration    int
	inboxAttrScanning      bool
	inboxAttrDirty         bool
	inboxAttrEnsurePending bool
	inboxAttrLastScan      time.Time
	inboxAttrRead          func(string) (string, error)
	boardTransfer          *boardTransferState
	linkageCursor          int
	linkageFilter          string
	linkageReturn          Screen
	linkageTarget          *linkage.Entry
	opener                 linkage.Opener
	clipboard              linkage.Clipboard
	capturer               linkage.Capturer
	bookmarks              linkage.BookmarkResolver
	stagingRoot            string
	attachments            string
	pendingFile            *pendingFileTarget
	pendingDone            *pendingCompleteTarget

	agent                *agentRuntime
	agentRuntimes        map[string]*agentRuntime
	agentPrompts         *agents.PromptMenu
	agentPromptReturn    Mode
	agentPicker          *agentPickerState
	agentStarter         agents.Starter
	agentLauncher        func(agents.ProviderID, string, bool, bool) (string, []string)
	agentExecutable      func(string) bool
	agentIsolationEnv    agents.IsolationEnv
	agentFinder          func(cwd string, since time.Time) string
	agentStagingRoot     string
	agentDraftsDir       string
	agentPromptFolder    string
	agentDefaultProvider agents.ProviderID
	agentDraftEdit       *agentDraftEdit
	agentTicking         bool
	pendingAgentDiscard  *agents.Target
	agentEditorExec      func(string) bool
	spinnerFrame         int

	sessionsEnabled          bool
	sessionClient            *sessions.Client
	sessionRoot              string
	sessionSnapshot          *sessions.Snapshot
	sessionSnapshotVersion   int
	sessionSnapshotChangeGen int
	sessionKey               string
	sessionTicking           bool
	sessionTickPending       bool
	sessionHistoryOpen       bool
	sessionLastResize        string
	sessionMousePane         string
	sessionMouseKey          string
	sessionWasEditorLive     bool
	sessionWasKey            string
	sessionHistoryPos        int
	keybindings              sessions.Keybindings
	projectsPath             string
	pendingProjectOpen       *sessionTarget
	noteCollision            *noteCollisionState
	mergeResolve             *mergeChoiceState
	pendingInboxLink         string

	// Selected standalone-board source and committed active-session tabs.
	activeBoardGeneration         int
	activeBoardPath               string
	activeBoardSnapshot           safeio.Snapshot
	activeBoard                   markdown.Board
	activeBoardLoaded             bool
	activeBoardErr                string
	activeTabIO                   activeTabIOHooks
	activeTabs                    []activeTab
	activeTabsIssues              []string
	activeTabsGeneration          int
	activeTabsProjectionPending   bool
	activeTabsProjectionNextRun   int
	activeTabsProjectionRunning   int
	activeTabsProjectionToken     *activeTabCancelToken
	activeTabsStale               bool
	activeTabsStaleReason         string
	activeTabsHostStale           bool
	activeTabsHostError           string
	activeTabsHostSeen            bool
	activeTabListCursor           int
	activeTabActivationGeneration int
	activeTabActivationToken      *activeTabCancelToken
	activeStripHits               []activeStripHit

	observer                 *observation.Coordinator
	observationTicking       bool
	observationScanning      bool
	observationError         string
	observationSuppressed    int
	observationDebounceValue time.Duration
	workspaceReloadPending   bool
	automationScripts        automation.ScriptExecutor
	automationLauncher       automation.T3Launcher
	t3Polling                bool
	t3Ticking                bool
	t3Poller                 func() (host.PollResult, error)
	t3Pending                *t3PendingHandoff
}

type pendingCompleteTarget struct {
	id    string
	title string
}

type editorFinishedMsg struct{ err error }

const allWork = "All work"

var viewNames = []string{allWork, "Triage", "Backlog", "Work", "Done", "Archive"}

func New(opts Options) (*Model, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.WorkspacePath == "" {
		path, err := workspace.DefaultPath(os.Getenv, runtime.GOOS)
		if err != nil {
			return nil, err
		}
		opts.WorkspacePath = path
	}
	ws, err := workspace.Load(opts.WorkspacePath)
	if err != nil {
		return nil, err
	}
	m := &Model{
		opts:          opts,
		workspacePath: opts.WorkspacePath,
		ws:            ws,
		screen:        ScreenInbox,
		mode:          ModeNormal,
		inboxReturn:   ScreenInbox,
		boardReturn:   ScreenInbox,
		linkageReturn: ScreenInbox,
		view:          ws.LastView,
		width:         100,
		height:        30,
		now:           opts.Now,
		editor:        opts.Editor,
		color:         !opts.NoColor && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb",
	}
	m.observer = observation.NewCoordinator()
	m.automationScripts = opts.AutomationScripts
	m.automationLauncher = opts.AutomationLauncher
	m.observationDebounceValue = opts.ObservationDebounce
	if !m.validView(m.view) {
		m.view = allWork
	}
	if m.editor == nil {
		m.editor = runExternalEditor
	}
	if opts.Reveal != nil {
		m.reveal = opts.Reveal
	} else {
		m.reveal = systemReveal
	}
	if opts.Opener != nil {
		m.opener = opts.Opener
	} else {
		m.opener = systemOpener{goos: runtime.GOOS}
	}
	if opts.ObsidianAvailable != nil {
		m.obsidianAvailable = opts.ObsidianAvailable
	} else {
		m.obsidianAvailable = systemObsidianAvailable
	}
	if opts.Clipboard != nil {
		m.clipboard = opts.Clipboard
	} else {
		m.clipboard = clipboard.New(runtime.GOOS)
	}
	if opts.Capturer != nil {
		m.capturer = opts.Capturer
	} else {
		m.capturer = platformcapture.Provider(runtime.GOOS, os.Getenv, nil)
	}
	if opts.Bookmarks != nil {
		m.bookmarks = opts.Bookmarks
	} else {
		m.bookmarks = bookmarks.FromEnv(runtime.GOOS, os.Getenv)
	}
	m.stagingRoot = opts.StagingRoot
	if m.stagingRoot == "" {
		m.stagingRoot, _ = capture.DefaultStagingRoot(os.Getenv, runtime.GOOS)
	}
	m.attachments = opts.AttachmentsRoot
	if m.attachments == "" {
		m.attachments, _ = capture.DefaultAttachmentsRoot(os.Getenv, runtime.GOOS)
	}
	m.draftsDir = opts.DraftsDir
	if m.draftsDir == "" {
		m.draftsDir = filepath.Join(filepath.Dir(opts.WorkspacePath), "drafts")
	}
	for _, draft := range ws.Drafts {
		dir, err := filepath.Abs(m.draftsDir)
		if err != nil {
			return nil, err
		}
		path, err := filepath.Abs(draft.DraftPath)
		if err != nil {
			return nil, err
		}
		name := filepath.Base(path)
		if filepath.Dir(path) != dir || !strings.HasPrefix(name, "draft-") ||
			filepath.Ext(name) != ".md" || sameExistingFile(path, draft.TargetPath) {
			return nil, errors.New("workspace contains an invalid draft path; workspace and source files were left untouched")
		}
	}
	if err := os.MkdirAll(m.draftsDir, 0o700); err != nil {
		return nil, fmt.Errorf("prepare draft folder: %w", err)
	}
	lockPath := opts.LockPath
	if lockPath == "" {
		lockPath = os.Getenv("CROW_LOCK_FIXTURE")
	}
	if lockPath != "" {
		loaded, err := (locks.Fixture{Path: lockPath}).Locks()
		if err != nil {
			return nil, fmt.Errorf("read CROW_LOCK_FIXTURE: %w", err)
		}
		m.locks = loaded
		m.lockFixture = locks.Fixture{Path: lockPath}
	}
	changed, explicitBoard := m.applyInitialPaths(opts.Paths)
	if changed {
		if err := m.ws.Save(m.workspacePath); err != nil {
			m.setMessage("Workspace could not be saved: "+err.Error(), true)
		}
	}
	m.configureAgent(opts)
	m.configureSessions(opts)
	if err := m.validateAgentDrafts(); err != nil {
		return nil, err
	}
	m.refresh()
	if current := m.ws.CurrentBoardPath; current != "" {
		if err := m.openBoard(current, false); err != nil {
			m.setMessage("Board could not be opened: "+err.Error(), true)
			m.ws.CurrentBoardPath = ""
			_ = m.ws.Save(m.workspacePath)
		}
	}
	m.reconcileBoardMovesOnStartup()
	// Establish the observation baseline synchronously at launch so a capture
	// that arrives while the first screen is rendering is not folded into an
	// offline-edit baseline.
	if scan, err := m.observationScanNow(); err == nil {
		m.observationCoordinator().Observe(scan, m.now())
	}
	// An explicit board argument takes precedence. The Linkage launcher
	// otherwise overrides ordinary restoration of a remembered board.
	if os.Getenv("CROW_START_SCREEN") == "linkage" && !explicitBoard {
		m.screen = ScreenLinkage
		m.mode = ModeNormal
		m.linkageReturn = ScreenInbox
		m.linkageCursor = 0
		m.setMessage("Linkage history · Enter opens. 1-5 copy or loop, m opens all actions, s sends to Inbox.", false)
	}
	if pending := len(m.ws.AgentState.Drafts()); pending > 0 && m.message == "" {
		m.setMessage(fmt.Sprintf("Recovered %d unsaved agent draft(s). Open the palette (Ctrl+P) and choose Recover agent draft; no provider was started.", pending), false)
	}
	if m.screen == ScreenInbox && m.message == "" {
		m.setMessage(inboxHint, false)
	}
	return m, nil
}

func validView(value string) bool {
	for _, name := range viewNames {
		if value == name {
			return true
		}
	}
	return false
}

// validView also accepts a saved filter ID, which is a first-class view.
func (m *Model) validView(value string) bool {
	if validView(value) {
		return true
	}
	if value == "" {
		return false
	}
	_, ok := m.ws.Filters.ByID(value)
	return ok
}

func (m *Model) activeSavedFilter() *filters.Filter {
	if m.ws == nil || m.view == "" {
		return nil
	}
	filter, ok := m.ws.Filters.ByID(m.view)
	if !ok {
		return nil
	}
	return &filter
}

func (m *Model) vaultPaths() []string {
	paths := make([]string, 0, len(m.ws.Vaults))
	for _, vault := range m.ws.Vaults {
		paths = append(paths, vault.Path)
	}
	return paths
}

func (m *Model) applyInitialPaths(paths []string) (changed, explicitBoard bool) {
	for _, raw := range paths {
		path, err := canonicalPath(raw)
		if err != nil {
			m.setMessage("Could not add "+display.SanitizeLine(raw)+": "+err.Error(), true)
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			m.setMessage("Could not add "+display.SanitizeLine(raw)+": "+err.Error(), true)
			continue
		}
		if info.IsDir() {
			if _, added := m.ws.AddVault(newID(), path); added {
				changed = true
			}
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			m.setMessage("Could not read "+display.SanitizeLine(path)+": "+err.Error(), true)
			continue
		}
		if !strings.EqualFold(filepath.Ext(path), ".md") {
			m.setMessage("Skipped "+display.SanitizeLine(filepath.Base(path))+": only Markdown files are supported.", true)
			continue
		}
		if markdown.IsKanbanBoard(string(data)) {
			m.ws.RecordOpenBoard(path, titleFor(path))
			m.ws.CurrentBoardPath = path
			explicitBoard = true
			changed = true
			continue
		}
		if _, exists := m.membershipFor(path); exists {
			continue
		}
		if _, added := m.ws.AddFile(newID(), path, ""); added {
			changed = true
		}
	}
	return changed, explicitBoard
}

func (m *Model) Init() tea.Cmd {
	cmds := []tea.Cmd{m.observationTickCmd(), m.t3StatusTickCmd()}
	if cmd := m.startupSessionPollCmd(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if cmd := m.takePendingActiveTabsCmd(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	return tea.Batch(cmds...)
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg.(type) {
	case tea.KeyPressMsg, tea.MouseMsg, tea.PasteMsg:
		// New user input supersedes an in-flight tab activation so a late host
		// response cannot yank focus back or bypass a just-opened modal.
		m.cancelPendingActiveTabActivation()
	}
	model, cmd := m.update(msg)
	if pending := m.takePendingActiveTabsCmd(); pending != nil {
		if cmd == nil {
			cmd = pending
		} else {
			cmd = tea.Batch(cmd, pending)
		}
	}
	return model, cmd
}

func (m *Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.adjustColumns()
		m.adjustBoardColumns()
		m.ensureVisible()
		return m, nil
	case tea.KeyPressMsg:
		cmd := m.handleKey(msg)
		m.ensureVisible()
		return m, cmd
	case tea.MouseMsg:
		if cmd, handled := m.handleActiveStripMouse(msg); handled {
			return m, cmd
		}
		if m.mode == ModeSession {
			m.handleSessionMouse(msg)
		}
		return m, nil
	case tea.PasteMsg:
		if m.mode == ModeSession {
			return m, m.handleSessionPaste(msg.Content)
		}
		cmd := m.handlePaste(msg.Content)
		m.ensureVisible()
		return m, cmd
	case agentTickMsg:
		m.agentTicking = false
		m.spinnerFrame++
		m.pollAgents()
		if m.agentTickNeeded() {
			return m, m.agentTickCmd()
		}
		return m, nil
	case scriptTickMsg:
		m.scriptTicking = false
		if m.script != nil && m.script.terminal != nil {
			state := m.script.terminal.Check(m.now())
			if state.Kind == agents.ProcessExited {
				m.script.terminalNote = "Shell ended. ctrl+t starts another; the script itself was not run."
			}
			if state.Live() {
				return m, m.scriptTickCmd()
			}
		}
		return m, nil
	case editorFinishedMsg:
		if m.automationEdit != nil {
			return m, m.finishAutomationEdit(msg.err)
		}
		if m.agentDraftEdit != nil {
			return m, m.finishAgentDraftEdit(msg.err)
		}
		return m, m.finishEdit(msg.err)
	case observationTickMsg:
		m.observationTicking = false
		var commands []tea.Cmd
		if cmd := m.observationScanCmd(); cmd != nil {
			commands = append(commands, cmd)
		}
		// Escape from a board can land on the Active Inbox without any session
		// tick scheduled. Use the slower observation tick as a fallback kick
		// so discovery never depends on the entry route.
		if (m.screen == ScreenInbox && m.inboxTab == 0 || m.activeBoardPath != "") && !m.sessionTickPending && !m.sessionTicking {
			if cmd := m.sessionPollCmd(); cmd != nil {
				commands = append(commands, cmd)
			}
		}
		if m.screen == ScreenInbox || (m.detail != nil && m.detail.kind == "inbox") {
			if cmd := m.inboxAttributionCmd(); cmd != nil {
				commands = append(commands, cmd)
			}
		}
		if cmd := m.observationTickCmd(); cmd != nil {
			commands = append(commands, cmd)
		}
		return m, tea.Batch(commands...)
	case observationScanMsg:
		m.observationScanning = false
		if msg.err != nil {
			if m.observationError != msg.err.Error() {
				m.observationError = msg.err.Error()
				if m.canSetObservationMessage() {
					m.setMessage("External observation is unavailable: "+msg.err.Error(), true)
				}
			}
			return m, nil
		}
		m.observationError = ""
		return m, m.applyObservation(msg.scan)
	case observationDispatchMsg:
		return m, m.finishObservationDispatch(msg)
	case t3StatusTickMsg:
		m.t3Ticking = false
		var commands []tea.Cmd
		if !m.t3Polling && m.t3TrackingNeeded() {
			if cmd := m.t3StatusCmd(); cmd != nil {
				commands = append(commands, cmd)
			}
		}
		if cmd := m.t3StatusTickCmd(); cmd != nil {
			commands = append(commands, cmd)
		}
		return m, tea.Batch(commands...)
	case t3StatusMsg:
		return m, m.finishT3Status(msg)
	case paletteDiscoveryMsg:
		return m, m.finishPaletteDiscovery(msg)
	case inboxAttributionMsg:
		return m, m.finishInboxAttribution(msg)
	case activeTabProjectionMsg:
		// The only command returned for a projection message is the next
		// pending projection, never a tick or child input command.
		return m, m.finishActiveTabProjection(msg)
	case activeBoardReloadMsg:
		return m, m.finishActiveBoardReload(msg)
	case activeTabPreparedMsg:
		return m, m.finishActiveTabPrepared(msg)
	case activeTabAttachMsg:
		return m, m.finishActiveTabAttach(msg)
	case sessionPollMsg:
		return m, m.finishSessionPoll(msg)
	case sessionTickMsg:
		m.sessionTickPending = false
		if !m.sessionPollNeeded() {
			return m, nil
		}
		return m, m.sessionPollCmd()
	}
	return m, nil
}

func (m *Model) quitModel() tea.Cmd {
	if m.script != nil && m.script.dirty() {
		m.requestCloseScriptSplit()
		return nil
	}
	m.stopScriptTerminal()
	if m.agentRuntimesLive() > 0 {
		m.confirm = &confirmState{
			title: "Agent runs are active",
			body: "An agent run is still active. Stay keeps it running. " +
				"Stop runs and quit stops every live provider process; completed conversation history is kept.",
			action: "quit-agent-runs",
		}
		m.mode = ModeConfirm
		return nil
	}
	if len(m.agentRuntimes) > 0 && !m.stopAllAgentRuntimes() {
		return nil
	}
	m.quit = true
	return tea.Quit
}

func (m *Model) handleKey(msg tea.KeyPressMsg) tea.Cmd {
	key := msg.Text
	if msg.Mod&tea.ModCtrl != 0 && msg.Code == 'c' {
		if m.mode == ModeScriptSplit && m.script != nil && m.script.focus == scriptTerminalFocus {
			// In the interactive shell, ctrl+c belongs to the shell, not to
			// Crow's quit path.
			return m.handleScriptKey(msg)
		}
		return m.quitModel()
	}
	if cmd, handled := m.handleActiveTabShortcut(msg); handled {
		return cmd
	}
	switch m.mode {
	case ModeHelp:
		switch {
		case key == "?" || msg.Code == tea.KeyEscape:
			m.mode = ModeNormal
		case key == "q":
			return m.quitModel()
		}
		return nil
	case ModePalette:
		return m.handlePaletteKey(msg)
	case ModeFilter:
		return m.handleFilterKey(msg)
	case ModePrompt:
		return m.handlePromptKey(msg)
	case ModeConfirm:
		return m.handleConfirmKey(msg)
	case ModeAction:
		return m.handleActionKey(msg)
	case ModeLeader:
		return m.handleLeaderKey(msg)
	case ModeLinks:
		return m.handleLinksKey(msg)
	case ModeAgent:
		return m.handleAgentKey(msg)
	case ModeAgentPrompts:
		return m.handleAgentPromptKey(msg)
	case ModeAgentPicker:
		return m.handleAgentPickerKey(msg)
	case ModeBindings:
		return m.handleBindingKey(msg)
	case ModeRules:
		return m.handleRuleKey(msg)
	case ModeScriptSplit:
		return m.handleScriptKey(msg)
	case ModeSession:
		return m.handleSessionKey(msg)
	case ModeNoteCollision:
		return m.handleNoteCollisionKey(msg)
	case ModeActiveTabs:
		return m.handleActiveTabListKey(msg)
	case ModeDetail:
		return m.handleDetailKey(msg)
	default:
		return m.handleNormalKey(msg)
	}
}

// isBoardDeleteShortcut recognizes Shift+Backspace/Delete for removing the
// focused standalone-board card. Plain Backspace and Command/Ctrl chords
// remain non-destructive so they do not clash with terminal or OS bindings.
func isBoardDeleteShortcut(msg tea.KeyPressMsg, mod tea.KeyMod) bool {
	if msg.Code != tea.KeyBackspace && msg.Code != tea.KeyDelete {
		return false
	}
	return mod == tea.ModShift
}

func (m *Model) handleNormalKey(msg tea.KeyPressMsg) tea.Cmd {
	key := msg.Text
	if m.screen == ScreenInbox {
		return m.handleInboxKey(msg)
	}
	if m.screen == ScreenLinkage {
		return m.handleLinkageKey(msg)
	}
	if isPaletteShortcut(msg) {
		return m.openPalette()
	}
	mod := msg.Mod &^ (tea.ModCapsLock | tea.ModNumLock | tea.ModScrollLock)
	if m.screen == ScreenBoard && isBoardDeleteShortcut(msg, mod) {
		m.removeSelectedBoardCard()
		return nil
	}
	// Shift+arrows are the card-movement binding; plain arrows navigate and
	// Command/Meta chords stay available to the terminal/OS without clashing.
	if mod == tea.ModShift {
		switch msg.Code {
		case tea.KeyLeft:
			m.moveSelected(-1, 0)
			return nil
		case tea.KeyRight:
			m.moveSelected(1, 0)
			return nil
		case tea.KeyUp:
			m.moveSelected(0, -1)
			return nil
		case tea.KeyDown:
			m.moveSelected(0, 1)
			return nil
		}
	}
	if mod&(tea.ModSuper|tea.ModMeta) != 0 {
		return nil
	}
	if msg.Mod&tea.ModAlt != 0 {
		return nil
	}
	if msg.Mod&tea.ModCtrl != 0 {
		switch msg.Code {
		case 'l':
			m.openLinkage()
			return nil
		}
		return nil
	}
	if key == "?" {
		m.mode = ModeHelp
		return nil
	}
	if m.isLeaderKey(msg) {
		m.openLeader()
		return nil
	}
	switch key {
	case "q":
		return m.quitModel()
	case "/":
		m.mode = ModeFilter
		return nil
	case "v":
		if m.screen == ScreenWorkspace {
			m.cycleView(1)
		}
		return nil
	case "V":
		if m.screen == ScreenWorkspace {
			m.cycleView(-1)
		}
		return nil
	case "r":
		return m.reloadCurrent()
	case "a":
		m.openPrompt("add-file", "Add Markdown file", "", "Enter adds a membership; the source stays in place.")
		return nil
	case "o":
		m.openPrompt("open-board", "Open Obsidian board", "", "Enter a path to a Markdown file with the kanban-plugin marker.")
		return nil
	case "n":
		m.beginNewCard()
		return nil
	case "i":
		return m.openInbox()
	case "m":
		m.openActions()
		return nil
	case "b":
		if m.screen == ScreenBoard {
			m.returnFromBoard()
			return nil
		}
	case "e":
		if m.openSelectedDetail() {
			return m.startEdit()
		}
		return nil
	case "enter":
		return m.openSelectedOrActiveSession()
	case "tab":
		m.moveSelection(1, 0)
		return nil
	}
	if msg.Code == tea.KeyEnter {
		return m.openSelectedOrActiveSession()
	}
	if msg.Code == tea.KeyEscape {
		if m.activeFilter() != "" {
			m.setActiveFilter("")
			return nil
		}
		if m.screen == ScreenBoard {
			m.returnFromBoard()
		}
		return nil
	}
	if msg.Code == tea.KeyTab {
		if msg.Mod&tea.ModShift != 0 {
			m.moveSelection(-1, 0)
		} else {
			m.moveSelection(1, 0)
		}
		return nil
	}
	if shiftedKey(msg, 'h') {
		m.moveSelected(-1, 0)
		return nil
	}
	if shiftedKey(msg, 'l') {
		m.moveSelected(1, 0)
		return nil
	}
	if shiftedKey(msg, 'k') {
		m.moveSelected(0, -1)
		return nil
	}
	if shiftedKey(msg, 'j') {
		m.moveSelected(0, 1)
		return nil
	}

	switch msg.Code {
	case tea.KeyLeft:
		m.moveSelection(-1, 0)
	case tea.KeyRight:
		m.moveSelection(1, 0)
	case tea.KeyUp:
		m.moveSelection(0, -1)
	case tea.KeyDown:
		m.moveSelection(0, 1)
	case tea.KeyPgUp:
		m.moveSelection(0, -pageSize(m.height))
	case tea.KeyPgDown:
		m.moveSelection(0, pageSize(m.height))
	case tea.KeyHome:
		m.moveSelection(-100, 0)
	case tea.KeyEnd:
		m.moveSelection(100, 0)
	default:
		switch key {
		case "h":
			m.moveSelection(-1, 0)
		case "l":
			m.moveSelection(1, 0)
		case "j":
			m.moveSelection(0, 1)
		case "k":
			m.moveSelection(0, -1)
		}
	}
	return nil
}

func shiftedKey(msg tea.KeyPressMsg, letter rune) bool {
	if msg.Text == strings.ToUpper(string(letter)) {
		return true
	}
	return msg.Mod == tea.ModShift && msg.Code == letter
}

func pageSize(height int) int {
	if height <= 4 {
		return 1
	}
	return height - 4
}

func (m *Model) moveSelection(dx, dy int) {
	if m.screen == ScreenBoard && m.board != nil {
		columns := m.boardColumns()
		if len(columns) == 0 {
			return
		}
		if dx != 0 {
			m.board.selection.Col = clamp(m.board.selection.Col+dx, 0, len(columns)-1)
			m.board.selection.Row = 0
			m.board.activeColumn = m.board.selection.Col
		}
		if dy != 0 {
			cards := columns[m.board.selection.Col]
			if len(cards) == 0 {
				m.board.selection.Row = 0
			} else {
				m.board.selection.Row = clamp(m.board.selection.Row+dy, 0, len(cards)-1)
			}
			m.board.activeColumn = m.board.selection.Col
		}
		m.adjustBoardColumns()
		return
	}
	columns := m.visibleWorkflows()
	if len(columns) == 0 {
		return
	}
	if dx != 0 {
		m.selection.Col = clamp(m.selection.Col+dx, 0, len(columns)-1)
		m.selection.Row = 0
	}
	if dy != 0 {
		cards := m.columnCards(m.selection.Col)
		if len(cards) == 0 {
			m.selection.Row = 0
		} else {
			m.selection.Row = clamp(m.selection.Row+dy, 0, len(cards)-1)
		}
	}
	m.adjustColumns()
}

func (m *Model) visibleWorkflows() []markdown.Workflow {
	if m.view == allWork || m.view == "" {
		return append([]markdown.Workflow(nil), markdown.Workflows...)
	}
	if m.activeSavedFilter() != nil {
		// A saved filter groups by the full workflow; its criteria narrow cards,
		// not columns.
		return append([]markdown.Workflow(nil), markdown.Workflows...)
	}
	if parsed, ok := markdown.ParseWorkflow(m.view); ok {
		return []markdown.Workflow{parsed}
	}
	return append([]markdown.Workflow(nil), markdown.Workflows...)
}

func (m *Model) columnCards(index int) []Card {
	workflows := m.visibleWorkflows()
	if index < 0 || index >= len(workflows) {
		return nil
	}
	workflow := workflows[index]
	var result []Card
	for _, card := range m.cards {
		if card.Status != workflow {
			continue
		}
		if !m.cardVisible(card) {
			continue
		}
		result = append(result, card)
	}
	return result
}

// cardVisible applies the active saved filter criteria and then the transient
// text search. Text matches only the projected title and preview.
func (m *Model) cardVisible(card Card) bool {
	candidate := filters.Candidate{
		Title:     card.Projection.Title,
		Preview:   card.Projection.Preview,
		Project:   card.Projection.Project,
		Source:    card.Projection.Source,
		Tags:      card.Projection.Tags,
		Status:    card.Status,
		Locked:    card.Locked != nil,
		Available: !card.Missing,
		Filename:  card.Filename,
	}
	if saved := m.activeSavedFilter(); saved != nil && !saved.Matches(candidate) {
		return false
	}
	if query := strings.TrimSpace(m.filter); query != "" {
		content := candidate.Title + " " + candidate.Preview
		return strings.Contains(strings.ToLower(content), strings.ToLower(query))
	}
	return true
}

func (m *Model) focusedCard() *Card {
	if m.screen == ScreenBoard {
		item := m.selectedBoardItem()
		if item == nil {
			return nil
		}
		card := &Card{Projection: markdown.Projection{Title: item.Text}}
		return card
	}
	cards := m.columnCards(m.selection.Col)
	if len(cards) == 0 || m.selection.Row < 0 || m.selection.Row >= len(cards) {
		return nil
	}
	return &cards[m.selection.Row]
}

func (m *Model) selectFirstCard() {
	workflows := m.visibleWorkflows()
	for col := range workflows {
		if len(m.columnCards(col)) > 0 {
			m.selection = position{Col: col, Row: 0}
			m.adjustColumns()
			return
		}
	}
}

func (m *Model) cardByTitle(title string) *Card {
	for i := range m.cards {
		if m.cards[i].Projection.Title == title {
			return &m.cards[i]
		}
	}
	return nil
}

func (m *Model) reloadLocks() error {
	if m.lockFixture == nil {
		return nil
	}
	current, err := m.lockFixture.Locks()
	if err != nil {
		return fmt.Errorf("read CROW_LOCK_FIXTURE: %w", err)
	}
	m.locks = current
	return nil
}

func (m *Model) checkWriteLock(path string) error {
	if err := m.reloadLocks(); err != nil {
		return err
	}
	if lock := locks.Match(m.locks, path); lock != nil {
		return fmt.Errorf("locked by %s", lock.Owner)
	}
	return nil
}

func (m *Model) refresh() {
	if err := m.reloadLocks(); err != nil {
		m.setMessage(err.Error(), true)
	}
	for len(m.scroll) < len(m.visibleWorkflows()) {
		m.scroll = append(m.scroll, 0)
	}
	cards := make([]Card, 0, len(m.ws.Files))
	for _, file := range m.ws.Files {
		card := Card{
			Membership: file,
			Path:       file.Path,
			Filename:   filepath.Base(file.Path),
		}
		snapshot, err := safeio.Read(file.Path)
		if err != nil {
			card.Missing = true
			card.Err = err.Error()
			card.Projection = markdown.Parse("", card.Filename)
		} else {
			card.Snapshot = snapshot
			card.Projection = markdown.Parse(snapshot.Text, card.Filename)
		}
		card.Status = effectiveStatus(file, card.Projection)
		card.Locked = locks.Match(m.locks, file.Path)
		cards = append(cards, card)
	}
	m.cards = cards
	m.rebuildVaultIndex()
	m.clampSelection()
	m.adjustColumns()
	m.refreshInboxAttribution()
}

func effectiveStatus(file workspace.File, projection markdown.Projection) markdown.Workflow {
	if file.Override != "" {
		if parsed, ok := markdown.ParseWorkflow(string(file.Override)); ok {
			return parsed
		}
	}
	return projection.Workflow
}

func (m *Model) rebuildVaultIndex() {
	var roots []string
	for _, vault := range m.ws.Vaults {
		roots = append(roots, vault.Path)
	}
	// Include an enclosing vault's Excluded files setting for individually
	// added notes even when that vault was not connected as a whole.
	exclusionRoots := append([]string(nil), roots...)
	for _, card := range m.cards {
		if root, ok := vaults.EnclosingVault(card.Path); ok {
			exclusionRoots = append(exclusionRoots, root)
		}
	}
	if m.board != nil {
		if root, ok := vaults.EnclosingVault(m.board.path); ok {
			exclusionRoots = append(exclusionRoots, root)
		}
	}
	m.vaultExclusions = vaults.LoadExclusions(exclusionRoots)

	var candidates []string
	seen := map[string]bool{}
	add := func(path string) {
		canonical, err := canonicalPath(path)
		if err != nil {
			return
		}
		if m.vaultExclusions.Excludes(canonical) {
			return
		}
		if !seen[canonical] {
			seen[canonical] = true
			candidates = append(candidates, canonical)
		}
	}
	for _, card := range m.cards {
		if !card.Missing {
			add(card.Path)
		}
	}
	if m.board != nil {
		add(m.board.path)
	}
	for _, board := range m.ws.OpenBoards {
		if _, err := os.Stat(board.Path); err == nil {
			add(board.Path)
		}
	}
	m.vaultUnavailable = nil
	for _, vault := range m.ws.Vaults {
		files, err := vaults.IndexFiles(vault.Path)
		if err != nil {
			m.vaultUnavailable = append(m.vaultUnavailable, vault.Path)
			continue
		}
		for _, file := range files {
			add(file)
		}
	}
	m.authorized = candidates
	m.vaultIndex = vaults.NewIndex(candidates, roots)
	if m.activeBoardPath != "" {
		m.recomputeActiveTabs()
	}
}

func (m *Model) clampSelection() {
	columns := m.visibleWorkflows()
	m.selection.Col = clamp(m.selection.Col, 0, max(0, len(columns)-1))
	cards := m.columnCards(m.selection.Col)
	if len(cards) == 0 {
		m.selection.Row = 0
	} else {
		m.selection.Row = clamp(m.selection.Row, 0, len(cards)-1)
	}
	if m.board != nil {
		boardColumns := m.boardColumns()
		m.board.selection.Col = clamp(m.board.selection.Col, 0, max(0, len(boardColumns)-1))
		boardCards := m.selectedBoardColumn()
		if len(boardCards) == 0 {
			m.board.selection.Row = 0
		} else {
			m.board.selection.Row = clamp(m.board.selection.Row, 0, len(boardCards)-1)
		}
	}
}

func (m *Model) setView(name string) {
	// Aggregate workflow views are retained only for the legacy internal
	// workspace screen; public runtime navigation never enters that board.
	// Go Back may restore a legacy workspace history entry from a board that
	// was opened while that internal compatibility screen was active.
	if m.screen != ScreenWorkspace {
		if !(m.screen == ScreenBoard && m.navigatingBack && m.boardReturn == ScreenWorkspace) {
			return
		}
		m.screen = ScreenWorkspace
		m.board = nil
		m.ws.CurrentBoardPath = ""
		m.mode = ModeNormal
		m.detail = nil
	}
	if !m.validView(name) {
		return
	}
	if !m.navigatingBack {
		m.rememberDestination()
	}
	m.view = name
	m.ws.LastView = name
	m.clampSelection()
	m.adjustColumns()
	_ = m.ws.Save(m.workspacePath)
}

func (m *Model) viewOrder() []string {
	names := append([]string(nil), viewNames...)
	for _, filter := range m.ws.Filters {
		names = append(names, filter.ID)
	}
	return names
}

func (m *Model) cycleView(direction int) {
	names := m.viewOrder()
	index := 0
	for i, name := range names {
		if name == m.view {
			index = i
			break
		}
	}
	index = (index + direction + len(names)) % len(names)
	m.setView(names[index])
}

// clearFilters returns to the active saved filter's parent and clears only the
// transient text. It never deletes the saved definition.
func (m *Model) clearFilters() {
	if current := m.activeSavedFilter(); current != nil {
		parent := m.ws.Filters.ParentOf(current.ID, filters.DefaultParentView)
		m.filter = ""
		m.setView(parent)
		return
	}
	m.filter = ""
	m.setMessage("Filter cleared. The active view is unchanged.", false)
}

func (m *Model) clearFilterText() {
	m.setActiveFilter("")
	m.filterSelectAll = false
	m.clampSelection()
	m.adjustColumns()
	m.setMessage("Filter text cleared. The active view and its saved definition are unchanged.", false)
}

func (m *Model) setMessage(text string, isError bool) {
	m.message = text
	m.messageError = isError
}

func (m *Model) reloadCurrent() tea.Cmd {
	if m.screen == ScreenBoard && m.board != nil {
		if err := m.rebuildBoard(m.board.path); err != nil {
			m.setMessage("Board reload failed: "+err.Error(), true)
			return nil
		}
		m.setMessage("Reloaded board from disk.", false)
		return nil
	}
	m.refresh()
	m.setMessage("Reloaded notes from disk.", false)
	return m.inboxAttributionCmd()
}

func (m *Model) saveWorkspace() bool {
	if err := m.ws.Save(m.workspacePath); err != nil {
		m.setMessage("Workspace save failed: "+err.Error(), true)
		return false
	}
	return true
}

func (m *Model) addPath(raw string) error {
	path, err := canonicalPath(raw)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return errors.New("that path is a folder; add it as a vault instead")
	}
	if !strings.EqualFold(filepath.Ext(path), ".md") {
		return errors.New("only Markdown files can be added")
	}
	if _, exists := m.membershipFor(path); exists {
		m.selectCardByPath(path)
		m.setMessage("That file is already on the board.", false)
		return nil
	}
	if _, added := m.ws.AddFile(newID(), path, ""); added {
		if !m.saveWorkspace() {
			return errors.New("the membership could not be saved")
		}
		m.refresh()
		m.selectCardByPath(path)
		m.setMessage("Added "+display.SanitizeLine(filepath.Base(path))+". The file stays in place.", false)
	}
	return nil
}

func (m *Model) addVault(raw string) error {
	path, err := canonicalPath(raw)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("a vault selection must be a folder")
	}
	if _, added := m.ws.AddVault(newID(), path); added {
		if !m.saveWorkspace() {
			return errors.New("the vault could not be saved")
		}
		m.refresh()
		m.setMessage("Authorized vault "+display.SanitizeLine(filepath.Base(path))+". Notes were indexed, not added as cards.", false)
	} else {
		m.setMessage("That vault is already authorized.", false)
	}
	return nil
}

func (m *Model) selectCardByPath(path string) {
	for index, card := range m.cards {
		if !sameExistingFile(card.Path, path) {
			continue
		}
		workflows := m.visibleWorkflows()
		for col, workflow := range workflows {
			if workflow != card.Status {
				continue
			}
			row := 0
			for _, candidate := range m.columnCards(col) {
				if candidate.Membership.ID == m.cards[index].Membership.ID {
					m.selection = position{Col: col, Row: row}
					m.adjustColumns()
					return
				}
				row++
			}
		}
	}
}

func (m *Model) removeMembership() {
	card := m.focusedCard()
	if card == nil || m.screen == ScreenBoard {
		return
	}
	agentTarget := agents.Target{CardID: card.Membership.ID}
	draft := m.ws.AgentState.Draft(agentTarget)
	if !m.stopAgentRuntimesForTarget(agentTarget) {
		return
	}
	if !m.ws.RemoveFile(card.Membership.ID) {
		m.setMessage("The membership was no longer present.", true)
		return
	}
	m.ws.AgentState.RemoveTarget(agentTarget)
	if !m.saveWorkspace() {
		return
	}
	if draft != nil {
		_ = os.Remove(draft.Path)
	}
	m.refresh()
	m.setMessage("Removed "+display.SanitizeLine(card.Filename)+" from the workspace. The Markdown file was kept.", false)
}

func (m *Model) relocateMembership(raw string) error {
	card := m.focusedCard()
	if card == nil || m.screen == ScreenBoard {
		return errors.New("no workspace card is selected")
	}
	path, err := canonicalPath(raw)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.IsDir() || !strings.EqualFold(filepath.Ext(path), ".md") {
		return errors.New("choose an existing Markdown file")
	}
	for i := range m.ws.Files {
		if m.ws.Files[i].ID == card.Membership.ID {
			m.ws.Files[i].Path = path
			if !m.saveWorkspace() {
				return errors.New("the relocated membership could not be saved")
			}
			m.refresh()
			m.selectCardByPath(path)
			m.setMessage("Relocated membership to "+display.SanitizeLine(path)+".", false)
			return nil
		}
	}
	return errors.New("the membership was no longer present")
}

func (m *Model) newCardFolder() string {
	return m.ws.NewNoteFolder
}

func (m *Model) setNewCardFolder(path string) error {
	path, err := canonicalPath(path)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return errors.New("the new-card folder is not a folder")
	}
	m.ws.NewNoteFolder = path
	if !m.saveWorkspace() {
		return errors.New("the folder could not be saved")
	}
	return nil
}

func (m *Model) addAuthorizedPath(path string) error {
	if _, exists := m.membershipFor(path); exists {
		m.setMessage("That note is already in the workspace.", false)
		return nil
	}
	if _, added := m.ws.AddFile(newID(), path, ""); !added {
		m.setMessage("That note is already in the workspace.", false)
		return nil
	}
	if !m.saveWorkspace() {
		return errors.New("the membership could not be saved")
	}
	m.refresh()
	m.setMessage("Added linked note to the workspace: "+display.SanitizeLine(filepath.Base(path))+".", false)
	return nil
}

func newID() string {
	data := make([]byte, 16)
	if _, err := rand.Read(data); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(data)
}

func sameExistingFile(first, second string) bool {
	a, err := os.Stat(first)
	if err != nil {
		return false
	}
	b, err := os.Stat(second)
	if err != nil {
		return false
	}
	return os.SameFile(a, b)
}

func (m *Model) membershipFor(path string) (workspace.File, bool) {
	canonical, err := canonicalPath(path)
	if err != nil {
		canonical = path
	}
	for _, file := range m.ws.Files {
		candidate, err := canonicalPath(file.Path)
		if err != nil {
			candidate = file.Path
		}
		if candidate == canonical || sameExistingFile(file.Path, path) {
			return file, true
		}
	}
	return workspace.File{}, false
}

func canonicalPath(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", errors.New("path is empty")
	}
	if value == "~" || strings.HasPrefix(value, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		value = filepath.Join(home, strings.TrimPrefix(value, "~"))
	}
	absolute, err := filepath.Abs(value)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
		absolute = resolved
	}
	return filepath.Clean(absolute), nil
}

func titleFor(path string) string {
	return strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
}

func runExternalEditor(path string) tea.Cmd {
	editor := os.Getenv("VISUAL")
	if strings.TrimSpace(editor) == "" {
		editor = os.Getenv("EDITOR")
	}
	if strings.TrimSpace(editor) == "" {
		editor = "vi"
	}
	command := editorCommand(editor, path)
	return tea.ExecProcess(command, func(err error) tea.Msg { return editorFinishedMsg{err: err} })
}

// editorCommand passes the note path as one argv element. It never invokes a
// shell, so spaces, quotes and metacharacters in a note name stay data.
func editorCommand(editor, path string) *exec.Cmd {
	fields := strings.Fields(editor)
	if len(fields) == 0 {
		fields = []string{"vi"}
	}
	parts := append([]string{}, fields[1:]...)
	parts = append(parts, path)
	return exec.Command(fields[0], parts...)
}

func clamp(value, low, high int) int {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
