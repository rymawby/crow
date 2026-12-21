package ui

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"crow/tui/internal/agents"
	"crow/tui/internal/display"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
	"crow/tui/internal/vaults"
)

// agentFocus is the input owner inside the open agent panel. Escape is sent to
// the provider when the terminal owns focus and dismisses the panel when the
// draft or panel owns focus.
type agentFocus int

const (
	agentFocusTerminal agentFocus = iota
	agentFocusDraft
)

type agentTickMsg struct{}

type agentDraftEdit struct {
	runtime *agentRuntime
	path    string
}

// agentSpec is the resolved, isolated target for one session. Base is the
// target content captured when the session opened; file writes always compare
// the captured revision before replacing anything.
type agentSpec struct {
	Target      agents.Target
	Title       string
	Kind        string
	Path        string
	MemberID    string
	BoardItemID int
	Base        string
	Revision    safeio.Revision
}

type agentRuntime struct {
	spec             agentSpec
	host             *agents.Terminal
	isolation        agents.Isolation
	record           agents.SessionRecord
	draft            string
	fileBase         string
	agentBase        string
	delivered        map[string]bool
	prefillSent      bool
	userTyped        bool
	review           *agents.Review
	conflicts        []agents.EditConflict
	undo             string
	mode             agents.EditMode
	focus            agentFocus
	scroll           int
	status           string
	stagingDir       string
	draftPath        string
	stagedReferences map[string]string
	startedAt        time.Time
	lastProcessKind  agents.ProcessKind
	recovered        bool
	// runActive is true while a submitted turn is in flight. It is set on
	// submit and cleared once the provider leaves its running state, so the
	// "working" claim ends when the turn finishes, not only when the process
	// exits.
	runActive bool

	// nvim is the embedded Neovim editor for the Crow draft. It edits the
	// staging edit.md; pollAgentNvim merges its writes back into draft. It runs
	// unsandboxed (the user's own editor) and is started explicitly with ctrl+e.
	nvim     *agents.Terminal
	nvimPath string
	nvimLast string
	nvimNote string
}

func (m *Model) configureAgent(opts Options) {
	m.agentRuntimes = map[string]*agentRuntime{}
	m.agentStarter = opts.AgentStarter
	if m.agentStarter == nil {
		m.agentStarter = agents.PTYStarter{}
	}
	m.agentLauncher = opts.AgentLauncher
	if m.agentLauncher == nil {
		m.agentLauncher = agents.LaunchArgsWithSandbox
	}
	m.agentIsolationEnv = opts.AgentIsolationEnv
	if m.agentIsolationEnv.GOOS == "" {
		m.agentIsolationEnv = agents.DefaultIsolationEnv()
	}
	m.agentExecutable = opts.AgentExecutable
	if m.agentExecutable == nil {
		m.agentExecutable = func(name string) bool {
			_, err := exec.LookPath(name)
			return err == nil
		}
	}
	m.agentEditorExec = opts.AgentEditorExecutable
	if m.agentEditorExec == nil {
		m.agentEditorExec = func(name string) bool {
			_, err := exec.LookPath(name)
			return err == nil
		}
	}
	m.agentDefaultProvider = opts.AgentDefaultProvider
	if m.agentDefaultProvider == "" {
		m.agentDefaultProvider = m.ws.AgentDefaultProvider
	}
	if m.agentDefaultProvider == "" {
		m.agentDefaultProvider = agents.ProviderPi
		if opts.AgentStarter != nil && opts.SessionHost == nil {
			m.agentDefaultProvider = agents.ProviderCodex
		}
	}
	m.agentStagingRoot = opts.AgentStagingRoot
	if m.agentStagingRoot == "" {
		m.agentStagingRoot = filepath.Join(filepath.Dir(m.workspacePath), "agent-sessions")
	}
	m.agentDraftsDir = opts.AgentDraftsDir
	if m.agentDraftsDir == "" {
		m.agentDraftsDir = filepath.Join(filepath.Dir(m.workspacePath), "agent-drafts")
	}
	m.agentPromptFolder = opts.AgentPromptFolder
	if m.agentPromptFolder == "" {
		m.agentPromptFolder = m.ws.AgentPromptFolder
	}
	if m.agentPromptFolder == "" {
		m.agentPromptFolder = strings.TrimSpace(os.Getenv("CROW_AGENT_PROMPTS_PATH"))
	}
	m.agentFinder = opts.AgentConversationFinder
	if m.agentFinder == nil {
		root := strings.TrimSpace(os.Getenv("CODEX_HOME"))
		if root == "" {
			if home, err := os.UserHomeDir(); err == nil {
				root = filepath.Join(home, ".codex")
			}
		}
		root = filepath.Join(root, "sessions")
		m.agentFinder = func(cwd string, since time.Time) string {
			id, err := agents.NewestCodexConversation(root, since, cwd)
			if err != nil {
				return ""
			}
			return id
		}
	}
}

func (m *Model) agentTickCmd() tea.Cmd {
	if m.agentTicking {
		return nil
	}
	m.agentTicking = true
	return tea.Tick(250*time.Millisecond, func(time.Time) tea.Msg { return agentTickMsg{} })
}

// stopAgentHost stops a runtime that may never have reached the host stage. It
// also stops the embedded editor, which is tied to the same session and staging
// directory. The editor is flushed first so an unwritten Neovim buffer is not
// silently killed. It returns false without stopping the host when the editor
// write cannot be confirmed, so every caller can keep the original runtime
// reachable and inform the user instead of discarding the unsaved buffer.
func (m *Model) stopAgentHost(runtime *agentRuntime) bool {
	if runtime == nil {
		return true
	}
	if !m.stopAgentNvim(runtime) {
		m.noteAgentStopFailure(runtime)
		return false
	}
	if runtime.host != nil {
		runtime.host.Stop()
	}
	return true
}

// keepAgentRuntimeReachable ensures a runtime whose teardown failed remains in
// the runtime map and visible in the agent panel.
func (m *Model) keepAgentRuntimeReachable(runtime *agentRuntime) {
	if runtime == nil {
		return
	}
	if m.agentRuntimes == nil {
		m.agentRuntimes = map[string]*agentRuntime{}
	}
	if runtime.record.ID != "" {
		m.agentRuntimes[runtime.record.ID] = runtime
	}
	m.agent = runtime
	m.mode = ModeAgent
}

func (m *Model) noteAgentStopFailure(runtime *agentRuntime) {
	if runtime == nil {
		return
	}
	if strings.TrimSpace(runtime.nvimNote) == "" {
		runtime.nvimNote = "Neovim did not confirm that its buffer was written."
	}
	runtime.status = "Session kept open: " + runtime.nvimNote
	m.setMessage(runtime.status, true)
}

// stopAgentRuntimesForTarget stops every runtime for a target and reports
// whether all of them stopped. A runtime whose editor could not be flushed is
// kept in the map and made reachable; removal callers must abort their state
// changes when this returns false.
func (m *Model) stopAgentRuntimesForTarget(target agents.Target) bool {
	stoppedAll := true
	for id, runtime := range m.agentRuntimes {
		if runtime == nil || runtime.spec.Target.Key() != target.Key() {
			continue
		}
		if !m.stopAgentHost(runtime) {
			stoppedAll = false
			m.keepAgentRuntimeReachable(runtime)
			continue
		}
		delete(m.agentRuntimes, id)
		if m.agent == runtime {
			m.agent = nil
			if m.mode == ModeAgent {
				m.mode = ModeNormal
			}
		}
	}
	return stoppedAll
}

func (m *Model) agentTickNeeded() bool {
	if m.agent != nil || m.agentRuntimesLive() > 0 {
		return true
	}
	for _, runtime := range m.agentRuntimes {
		if m.nvimLive(runtime) {
			return true
		}
	}
	return false
}

func (m *Model) agentRuntimesLive() int {
	count := 0
	for _, runtime := range m.agentRuntimes {
		if runtime != nil && runtime.host != nil && runtime.host.State().Live() {
			count++
		}
	}
	return count
}

func (m *Model) stopAllAgentRuntimes() bool {
	stoppedAll := true
	for id, runtime := range m.agentRuntimes {
		if runtime == nil {
			delete(m.agentRuntimes, id)
			continue
		}
		live := runtime.host != nil && runtime.host.State().Live()
		if !m.stopAgentHost(runtime) {
			stoppedAll = false
			m.keepAgentRuntimeReachable(runtime)
			continue
		}
		if live {
			m.ws.AgentState.SetSessionStatus(runtime.record.ID, agents.SessionInterrupted)
			runtime.record.Status = agents.SessionInterrupted
		}
		delete(m.agentRuntimes, id)
		if m.agent == runtime {
			m.agent = nil
		}
	}
	if stoppedAll {
		m.agentRuntimes = map[string]*agentRuntime{}
		m.agent = nil
	}
	_ = m.saveWorkspace()
	return stoppedAll
}

// --- Target and eligibility -------------------------------------------------

func (m *Model) boardCardIdentity() string {
	if m.board == nil {
		return ""
	}
	return m.boardCardIdentityForPath(m.board.path)
}

func (m *Model) boardCardIdentityForPath(path string) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	if member, ok := m.membershipFor(path); ok {
		return member.ID
	}
	canonical, err := canonicalPath(path)
	if err != nil {
		canonical = filepath.Clean(path)
	}
	return "board:" + canonical
}

// linkedNoteForTask resolves a board task whose text is exactly one wiki link
// to an authorized note. A linked note keeps its own identity and draft.
func (m *Model) linkedNoteForTask(text string) (string, bool) {
	if m.vaultIndex == nil || m.board == nil {
		return "", false
	}
	references := vaults.ParseReferences(text)
	if len(references) != 1 {
		return "", false
	}
	resolution := m.vaultIndex.Resolve(references[0], m.board.path)
	if resolution.Status != vaults.Found || resolution.Path == "" {
		return "", false
	}
	return resolution.Path, true
}

func (m *Model) agentTargetForBoardItem(item markdown.Item) agents.Target {
	if path, ok := m.linkedNoteForTask(item.Text); ok {
		if member, ok := m.membershipFor(path); ok {
			return agents.Target{CardID: member.ID}
		}
		canonical, err := canonicalPath(path)
		if err != nil {
			canonical = filepath.Clean(path)
		}
		return agents.Target{CardID: "note:" + canonical}
	}
	itemID := item.ID
	return agents.Target{CardID: m.boardCardIdentity(), ItemID: &itemID}
}

func (m *Model) agentTarget() (agents.Target, error) {
	if m.screen != ScreenWorkspace && m.screen != ScreenBoard {
		return agents.Target{}, errors.New("open a workspace card or board task before joining or opening a session")
	}
	if m.screen == ScreenBoard && m.board != nil {
		item := m.selectedBoardItem()
		if item == nil {
			return agents.Target{}, errors.New("select a board card before joining or opening a session")
		}
		return m.agentTargetForBoardItem(*item), nil
	}
	card := m.focusedCard()
	if card == nil || card.Missing {
		return agents.Target{}, errors.New("select an available workspace card first")
	}
	return agents.Target{CardID: card.Membership.ID}, nil
}

func (m *Model) agentSpecForSelection() (agentSpec, error) {
	if m.screen != ScreenWorkspace && m.screen != ScreenBoard {
		return agentSpec{}, errors.New("open a workspace card or board task before opening a session")
	}
	if m.screen == ScreenBoard && m.board != nil {
		item := m.selectedBoardItem()
		if item == nil {
			return agentSpec{}, errors.New("select a board card before opening a session")
		}
		if path, ok := m.linkedNoteForTask(item.Text); ok {
			// A linked note resolved from an authorized vault is editable through
			// the isolated note session even when it is not a workspace card.
			memberID := ""
			if member, inWorkspace := m.membershipFor(path); inWorkspace {
				memberID = member.ID
			}
			snapshot, err := safeio.Read(path)
			if err != nil {
				return agentSpec{}, err
			}
			projection := markdown.Parse(snapshot.Text, filepath.Base(path))
			return agentSpec{
				Target: m.agentTargetForBoardItem(*item), Title: projection.Title,
				Kind: "note", Path: path, MemberID: memberID,
				Base: snapshot.Text, Revision: snapshot.Revision,
			}, nil
		}
		if lock := m.boardLock(); lock != nil {
			return agentSpec{}, errors.New("the board is locked by " + lock.Owner)
		}
		snapshot, err := safeio.Read(m.board.path)
		if err != nil {
			return agentSpec{}, err
		}
		block, err := markdown.TaskMarkdown(snapshot.Text, item.ID)
		if err != nil {
			return agentSpec{}, err
		}
		return agentSpec{
			Target: m.agentTargetForBoardItem(*item), Title: item.Text,
			Kind: "board", Path: m.board.path, BoardItemID: item.ID,
			Base: block, Revision: snapshot.Revision,
		}, nil
	}
	card := m.focusedCard()
	if card == nil {
		return agentSpec{}, errors.New("select a workspace card first")
	}
	if card.Missing {
		return agentSpec{}, errors.New("the source file is unavailable")
	}
	if card.Locked != nil {
		return agentSpec{}, errors.New("the source file is locked by " + card.Locked.Owner)
	}
	snapshot, err := safeio.Read(card.Path)
	if err != nil {
		return agentSpec{}, err
	}
	return agentSpec{
		Target: agents.Target{CardID: card.Membership.ID}, Title: card.Projection.Title,
		Kind: "note", Path: card.Path, MemberID: card.Membership.ID,
		Base: snapshot.Text, Revision: snapshot.Revision,
	}, nil
}

func (m *Model) agentEligibility() (string, bool) {
	if _, err := m.agentSpecForSelection(); err != nil {
		return err.Error(), false
	}
	return "", true
}

// --- Opening, sessions and providers ---------------------------------------

func (m *Model) agentProviderCapabilities() []agents.ProviderCapability {
	return agents.CapabilitiesIn(m.agentExecutable, m.agentIsolationEnv)
}

func (m *Model) agentProviderCapability(provider agents.ProviderID) agents.ProviderCapability {
	for _, capability := range m.agentProviderCapabilities() {
		if capability.Provider == provider {
			return capability
		}
	}
	return agents.ProviderCapability{
		Provider:          provider,
		UnavailableReason: "The provider adapter is not supported.",
	}
}

// defaultAgentProvider reports the configured default without substituting
// another adapter. An unavailable default produces its specific reason so the
// caller can offer an explicit selection instead of a silent switch.
func (m *Model) defaultAgentProvider() (agents.ProviderID, error) {
	provider := m.agentDefaultProvider
	if provider == "" {
		provider = agents.ProviderPi
	}
	capability := m.agentProviderCapability(provider)
	if capability.Available {
		return provider, nil
	}
	reason := capability.UnavailableReason
	if reason == "" {
		reason = provider.Title() + " is unavailable."
	}
	return provider, errors.New(reason)
}

func (m *Model) newConversationID(provider agents.ProviderID) string {
	if provider == agents.ProviderOpenCode {
		return "ses_" + newID()
	}
	return ""
}

func (m *Model) agentOpen() tea.Cmd {
	spec, err := m.agentSpecForSelection()
	if err != nil {
		m.setMessage(err.Error(), true)
		return nil
	}
	state := &m.ws.AgentState
	record := state.ActiveSession(spec.Target)
	if record == nil {
		provider, providerErr := m.defaultAgentProvider()
		if providerErr != nil {
			m.setMessage(providerErr.Error(), true)
			m.openAgentProviderPicker(agentProviderNewSession, spec, nil, ModeNormal)
			return nil
		}
		created := state.NewSession(spec.Target, provider, m.newConversationID(provider), spec.Title)
		record = &created
		if !m.saveWorkspace() {
			return nil
		}
	}
	if capability := m.agentProviderCapability(record.Provider); !capability.Available {
		m.setMessage(capability.UnavailableReason, true)
		m.openAgentProviderPicker(agentProviderNewSession, spec, m.agentRuntimeForTarget(spec.Target), ModeNormal)
		return nil
	}
	return m.showAgentRecord(*record, spec)
}

// showAgentRecord reattaches a live process or starts exactly one process for
// the target. Switching records stops the previous process but carries its
// unsaved draft, undo state, review and pending joins into the new session.
func (m *Model) showAgentRecord(record agents.SessionRecord, spec agentSpec) tea.Cmd {
	if runtime, ok := m.agentRuntimes[record.ID]; ok && runtime != nil {
		decision := agents.DecideReopen(runtime.host.State(), record.Provider, record.ConversationID)
		if decision.Kind == agents.ReopenReuse {
			if !m.stopOtherAgentRuntimesForTarget(spec.Target, record.ID) {
				return m.agentTickCmd()
			}
			m.ws.AgentState.SetActiveSession(spec.Target, record.ID)
			runtime.spec.Title = spec.Title
			runtime.record = record
			if runtime.status == "" {
				runtime.status = "Live session reattached."
			}
			_ = m.saveWorkspace()
			m.agent = runtime
			m.mode = ModeAgent
			return m.agentTickCmd()
		}
	}
	previous, ok := m.stopAgentRuntimesForTargetPreservingDraft(spec.Target)
	if !ok {
		return m.agentTickCmd()
	}
	m.ws.AgentState.SetActiveSession(spec.Target, record.ID)
	runtime := m.startAgentRuntimeWithRecovery(record, spec, record.ConversationID != "", previous, true)
	if runtime == nil {
		return nil
	}
	m.agent = runtime
	m.mode = ModeAgent
	if !runtime.isolation.Enforced && runtime.isolation.Reason != "" {
		m.setMessage(runtime.status, true)
	}
	return m.agentTickCmd()
}

func (m *Model) agentRuntimeForTarget(target agents.Target) *agentRuntime {
	if m.agent != nil && m.agent.spec.Target.Key() == target.Key() {
		return m.agent
	}
	for _, runtime := range m.agentRuntimes {
		if runtime != nil && runtime.spec.Target.Key() == target.Key() {
			return runtime
		}
	}
	return nil
}

// stopAgentRuntimesForTargetPreservingDraft stops every process for the target
// and returns one runtime so the caller can carry the unsaved work product into
// the replacement. A still-live conversation is marked interrupted and its
// provider identity is captured first so history stays reopenable.
func (m *Model) stopAgentRuntimesForTargetPreservingDraft(target agents.Target) (*agentRuntime, bool) {
	var previous *agentRuntime
	stoppedAll := true
	for id, runtime := range m.agentRuntimes {
		if runtime == nil || runtime.spec.Target.Key() != target.Key() {
			continue
		}
		live := runtime.host != nil && runtime.host.State().Live()
		if live {
			m.captureAgentConversation(runtime)
		}
		if !m.stopAgentHost(runtime) {
			stoppedAll = false
			m.keepAgentRuntimeReachable(runtime)
			continue
		}
		if live {
			m.ws.AgentState.SetSessionStatus(runtime.record.ID, agents.SessionInterrupted)
			runtime.record.Status = agents.SessionInterrupted
		}
		delete(m.agentRuntimes, id)
		if runtime == m.agent || previous == nil {
			previous = runtime
		}
		if m.agent == runtime {
			m.agent = nil
		}
	}
	if !stoppedAll {
		return nil, false
	}
	return previous, true
}

// stopOtherAgentRuntimesForTarget keeps exactly one process for a target even
// if an older build or a rapid reopen left a stale runtime behind. It returns
// false and keeps the failing runtime reachable when a stale editor cannot be
// flushed.
func (m *Model) stopOtherAgentRuntimesForTarget(target agents.Target, keepID string) bool {
	stoppedAll := true
	for id, runtime := range m.agentRuntimes {
		if id == keepID || runtime == nil || runtime.spec.Target.Key() != target.Key() {
			continue
		}
		m.captureAgentConversation(runtime)
		live := runtime.host != nil && runtime.host.State().Live()
		if !m.stopAgentHost(runtime) {
			stoppedAll = false
			m.keepAgentRuntimeReachable(runtime)
			continue
		}
		if live {
			m.ws.AgentState.SetSessionStatus(runtime.record.ID, agents.SessionInterrupted)
			runtime.record.Status = agents.SessionInterrupted
		}
		delete(m.agentRuntimes, id)
		if m.agent == runtime {
			m.agent = m.agentRuntimes[keepID]
		}
	}
	return stoppedAll
}

func (m *Model) captureAgentConversation(runtime *agentRuntime) {
	if runtime == nil || runtime.record.ConversationID != "" {
		return
	}
	if runtime.record.Provider != agents.ProviderCodex || runtime.stagingDir == "" {
		return
	}
	if found := m.agentFinder(runtime.stagingDir, runtime.startedAt); found != "" {
		runtime.record.ConversationID = found
		m.ws.AgentState.SetConversation(runtime.record.ID, runtime.record.Provider, found)
	}
}

func (m *Model) agentTerminalSize() (int, int) {
	width := m.width
	if width <= 0 {
		width = 100
	}
	height := m.bodyHeight()
	columns := max(40, width*3/5-3)
	rows := max(8, height-6)
	return columns, rows
}

// --- Embedded Neovim editor ------------------------------------------------

// agentEditorSize sizes the embedded editor pane. At wide widths the editor
// takes the larger share (editing is the point) with the terminal beside it; at
// narrow widths both panes share the body height so they can stack.
func (m *Model) agentEditorSize() (int, int) {
	width := m.width
	if width <= 0 {
		width = 100
	}
	height := m.bodyHeight()
	if width >= 92 {
		columns := max(30, width/2)
		return columns, max(8, height-6)
	}
	return max(20, width-2), max(8, height/2-3)
}

func (m *Model) agentNvimAvailable() bool {
	return agents.NvimAvailable(m.agentEditorExec)
}

func (m *Model) nvimLive(runtime *agentRuntime) bool {
	return runtime != nil && runtime.nvim != nil && runtime.nvim.State().Live()
}

// startAgentNvim opens the embedded Neovim on a Crow-owned draft copy inside
// staging. Neovim is the user's editor: it loads the host configuration, is
// never passed the original note, and runs unsandboxed like the external editor.
func (m *Model) startAgentNvim(runtime *agentRuntime) {
	if runtime == nil {
		return
	}
	if runtime.nvim != nil && !runtime.nvim.State().Live() {
		runtime.nvim = nil
	}
	if runtime.nvim != nil {
		return
	}
	if !m.agentNvimAvailable() {
		runtime.nvimNote = "Neovim is not installed. The draft still opens in the external editor with e."
		return
	}
	if runtime.stagingDir == "" {
		runtime.nvimNote = "The staging directory is unavailable, so Neovim could not start."
		return
	}
	runtime.nvimPath = filepath.Join(runtime.stagingDir, "edit.md")
	if err := writeStagedFile(runtime.nvimPath, []byte(runtime.draft), 0o600); err != nil {
		runtime.nvimNote = "The draft could not be prepared for Neovim: " + err.Error()
		return
	}
	runtime.nvimLast = runtime.draft
	columns, rows := m.agentEditorSize()
	runtime.nvim = agents.NewTerminal(agents.TerminalOptions{
		Starter: m.agentStarter, Width: columns, Height: rows, Now: m.now, ReadyImmediately: true,
	})
	launch := agents.NvimLaunch(runtime.nvimPath, columns, rows)
	launch.Dir = runtime.stagingDir
	launch.Env = os.Environ()
	if err := runtime.nvim.Start(launch); err != nil {
		runtime.nvim = nil
		runtime.nvimNote = "Neovim could not start: " + err.Error()
		return
	}
	runtime.nvimNote = "Neovim edits the draft. :w updates the Crow draft; ctrl+s writes the note."
}

func (m *Model) stopAgentNvim(runtime *agentRuntime) bool {
	if runtime == nil || runtime.nvim == nil {
		return true
	}
	if !m.flushAgentNvim(runtime) {
		return false
	}
	runtime.nvim.Stop()
	runtime.nvim = nil
	return true
}

func (m *Model) toggleAgentNvim(runtime *agentRuntime) {
	if runtime == nil {
		return
	}
	if m.nvimLive(runtime) {
		if m.stopAgentNvim(runtime) {
			runtime.nvimNote = "Neovim stopped. ctrl+e reopens it on the draft."
		} else {
			if strings.TrimSpace(runtime.nvimNote) == "" {
				runtime.nvimNote = "Neovim did not confirm that its buffer was written."
			}
			runtime.status = "Neovim kept open: " + runtime.nvimNote
			m.setMessage(runtime.status, true)
		}
		return
	}
	m.startAgentNvim(runtime)
}

// pollAgentNvim merges Neovim's writes to edit.md into the Crow draft using the
// same line-hunk merge as the provider, so a provider merge and a Neovim edit
// never overwrite each other. Nothing here writes the original note. A read or
// persistence failure rolls the merge back and is returned so callers cannot
// treat an unsaved buffer as confirmed.
func (m *Model) pollAgentNvim(runtime *agentRuntime) error {
	if runtime == nil || runtime.nvimPath == "" {
		return nil
	}
	data, err := os.ReadFile(runtime.nvimPath)
	if err != nil {
		runtime.nvimNote = "Neovim's buffer could not be read back from the editor file: " + err.Error() + ". The draft was kept."
		runtime.status = runtime.nvimNote
		return err
	}
	proposed := string(data)
	if proposed == runtime.nvimLast {
		return nil
	}
	result := agents.Merge(runtime.nvimLast, proposed, runtime.draft)
	oldDraft := runtime.draft
	oldUndo := runtime.undo
	oldConflicts := runtime.conflicts
	oldLast := runtime.nvimLast
	oldStatus := runtime.status
	if result.HasChanges() {
		runtime.draft = result.Text
		runtime.undo = result.UndoText
		runtime.nvimLast = proposed
		runtime.status = fmt.Sprintf("Neovim edit applied to the Crow draft · %d change(s). Not saved.", result.AppliedCount)
	} else {
		runtime.nvimLast = proposed
		runtime.status = "Neovim did not change the draft."
	}
	if len(result.Conflicts) > 0 {
		conflicts := append([]agents.EditConflict(nil), runtime.conflicts...)
		runtime.conflicts = append(conflicts, result.Conflicts...)
		runtime.status = fmt.Sprintf("Neovim edit: %d change(s) applied; %d conflict(s) kept for review.", result.AppliedCount, len(result.Conflicts))
	}
	if err := m.persistAgentDraft(runtime); err != nil {
		runtime.draft = oldDraft
		runtime.undo = oldUndo
		runtime.conflicts = oldConflicts
		runtime.nvimLast = oldLast
		runtime.status = oldStatus
		runtime.nvimNote = "Neovim's edit could not be recorded durably: " + err.Error() + ". The draft was kept unchanged."
		runtime.status = runtime.nvimNote
		return err
	}
	return nil
}

// nvimSyncTimeout bounds how long a forced editor write may take to confirm.
// It is a package variable so tests can shrink it; production keeps the default.
var nvimSyncTimeout = 2 * time.Second

// nvimSyncCommand builds the single command line that writes Neovim's buffer
// and records the outcome in the exact ack sidecar for edit.md. The current
// buffer path is first required to resolve to the Crow draft, so a user who
// switched to another buffer never writes or acknowledges that other file. The
// ack path is explicit rather than derived from the current buffer. `silent!`
// suppresses the error message while still setting v:errmsg; resetting
// v:errmsg first makes the empty-check a faithful success signal rather than a
// stale leftover from an earlier error.
func nvimSyncCommand(nvimPath, nonce string) string {
	ackPath := nvimSyncAckPath(nvimPath, nonce)
	expected := vimStringLiteral(nvimPath)
	ack := vimStringLiteral(ackPath)
	temp := vimStringLiteral(ackPath + ".tmp")
	return "\x1b:let v:errmsg = '' | if resolve(expand('%:p')) !=# resolve(" + expected + ") | call writefile(['FAIL: the current buffer is not the Crow draft'], " + temp + ") | else | silent! write | call writefile([(empty(v:errmsg) ? 'OK' : 'FAIL: ' . v:errmsg)], " + temp + ") | endif | call rename(" + temp + ", " + ack + ")\r"
}

func vimStringLiteral(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func nvimSyncAckPath(nvimPath, nonce string) string {
	return nvimPath + ".sync-" + nonce
}

// flushAgentNvim asks Neovim to write its buffer to edit.md and waits for a
// real acknowledgment before merging the result into the Crow draft. It returns
// true only when the write is confirmed; on any error, a read-only/write
// failure, or a timeout it returns false and leaves the editor buffer alone.
// Callers must then fail closed: never save a stale draft, kill the editor,
// overwrite edit.md or reload the buffer.
func (m *Model) flushAgentNvim(runtime *agentRuntime) bool {
	if runtime == nil || runtime.nvim == nil {
		return true
	}
	if runtime.nvimPath == "" {
		runtime.nvimNote = "The editor file path is unavailable, so Neovim's buffer cannot be confirmed. Nothing was saved or overwritten."
		return false
	}
	if !runtime.nvim.State().Live() {
		runtime.nvimNote = "Neovim exited before confirming its buffer was written. Nothing was saved or overwritten."
		return false
	}
	nonce := agents.NewID()
	ackPath := nvimSyncAckPath(runtime.nvimPath, nonce)
	if _, err := runtime.nvim.Write([]byte(nvimSyncCommand(runtime.nvimPath, nonce))); err != nil {
		runtime.nvimNote = "Neovim did not accept the save command: " + err.Error()
		return false
	}
	deadline := time.Now().Add(nvimSyncTimeout)
	for {
		if !m.nvimLive(runtime) {
			runtime.nvimNote = "Neovim exited before confirming its buffer was written. Nothing was saved or overwritten."
			return false
		}
		data, err := os.ReadFile(ackPath)
		if err == nil {
			// The sidecar path can become visible before its bytes are fully
			// written (for example during a direct write or truncate). Wait for
			// one complete acknowledgement line rather than treating an empty
			// or partial observation as a failed editor write.
			raw := string(data)
			if strings.HasSuffix(raw, "\n") {
				content := strings.TrimSpace(raw)
				if content == "OK" || content == "FAIL" || strings.HasPrefix(content, "FAIL:") {
					_ = os.Remove(ackPath)
					if content == "OK" {
						if err := m.pollAgentNvim(runtime); err != nil {
							runtime.nvimNote = "Neovim acknowledged the write, but the Crow draft could not be updated: " + runtime.nvimNote
							return false
						}
						return true
					}
					detail := strings.TrimSpace(strings.TrimPrefix(content, "FAIL:"))
					if detail != "" {
						runtime.nvimNote = "Neovim could not write its buffer (" + detail + "). The draft was kept unsaved."
					} else {
						runtime.nvimNote = "Neovim could not write its buffer. The draft was kept unsaved."
					}
					return false
				}
			}
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			runtime.nvimNote = "The editor write acknowledgment could not be read: " + err.Error()
			return false
		}
		if time.Now().After(deadline) {
			runtime.nvimNote = "Neovim did not confirm the buffer write in time. Nothing was saved, killed or overwritten."
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// refreshAgentNvim writes the merged Crow draft back into the editor file and
// reloads Neovim's buffer, so a provider merge that changed the draft is
// visible in the editor instead of leaving it on a stale base. The editor's own
// unsaved edits are flushed first; if that flush is unconfirmed the overwrite
// and the :e! reload are skipped, because both would destroy the unsaved
// buffer.
func (m *Model) refreshAgentNvim(runtime *agentRuntime) {
	if runtime == nil || runtime.nvimPath == "" {
		return
	}
	if runtime.nvim != nil && !m.flushAgentNvim(runtime) {
		runtime.status = "Editor refresh skipped: " + runtime.nvimNote
		m.setMessage(runtime.status, true)
		return
	}
	if err := writeStagedFile(runtime.nvimPath, []byte(runtime.draft), 0o600); err != nil {
		runtime.nvimNote = "The draft could not be written to the editor file: " + err.Error()
		return
	}
	runtime.nvimLast = runtime.draft
	if m.nvimLive(runtime) {
		if _, err := runtime.nvim.Write([]byte("\x1b:e!\r")); err != nil {
			runtime.nvimNote = "Neovim did not accept the reload: " + err.Error()
		}
	}
}

func (m *Model) startAgentRuntime(record agents.SessionRecord, spec agentSpec, resume bool, previous *agentRuntime) *agentRuntime {
	return m.startAgentRuntimeWithRecovery(record, spec, resume, previous, false)
}

func (m *Model) startAgentRuntimeWithRecovery(record agents.SessionRecord, spec agentSpec, resume bool, previous *agentRuntime, recoverDraft bool) *agentRuntime {
	state := &m.ws.AgentState
	if record.Provider == agents.ProviderOpenCode && record.ConversationID == "" {
		record.ConversationID = m.newConversationID(record.Provider)
		state.SetConversation(record.ID, record.Provider, record.ConversationID)
	}
	runtime := &agentRuntime{
		spec: spec, record: record,
		draft: spec.Base, fileBase: spec.Base, agentBase: spec.Base,
		delivered: map[string]bool{}, mode: record.EditMode,
		focus: agentFocusTerminal, status: "Starting provider…",
		stagedReferences: map[string]string{},
	}
	if previous != nil {
		previousSpec := previous.spec
		previousSpec.Title = spec.Title
		runtime.spec = previousSpec
		runtime.draft = previous.draft
		runtime.fileBase = previous.fileBase
		runtime.undo = previous.undo
		runtime.conflicts = previous.conflicts
		runtime.review = previous.review
		runtime.delivered = previous.delivered
		runtime.mode = previous.mode
		if runtime.delivered == nil {
			runtime.delivered = map[string]bool{}
		}
	}
	if runtime.mode == "" {
		runtime.mode = agents.EditDirect
	}
	if recoverDraft && previous == nil {
		m.hydrateAgentDraft(runtime, spec)
	}
	if err := m.prepareAgentStaging(runtime); err != nil {
		runtime.status = "The session could not be prepared: " + err.Error()
		m.agentRuntimes[record.ID] = runtime
		return runtime
	}
	columns, rows := m.agentTerminalSize()
	runtime.host = agents.NewTerminal(agents.TerminalOptions{
		Starter: m.agentStarter, Width: columns, Height: rows, Now: m.now,
	})
	runtime.startedAt = m.now()

	// Fail closed: a provider is never started without an enforced boundary.
	runtime.isolation = agents.PlanIsolation(m.agentIsolationRequest(runtime), m.agentIsolationEnv)
	if !runtime.isolation.Enforced {
		runtime.status = "The provider was not started: " + runtime.isolation.Reason
		m.agentStartRefused(runtime)
		return runtime
	}
	if err := runtime.isolation.Prepare(); err != nil {
		runtime.status = "The provider was not started: Crow could not apply process isolation: " + err.Error()
		m.agentStartRefused(runtime)
		return runtime
	}
	executable, args := m.agentLauncher(record.Provider, record.ConversationID, resume, runtime.isolation.Enforced)
	executable, args, err := runtime.isolation.Command(executable, args)
	if err != nil {
		runtime.status = "The provider was not started: " + err.Error()
		m.agentStartRefused(runtime)
		return runtime
	}
	env := append([]string{}, os.Environ()...)
	env = append(env,
		"TMPDIR="+runtime.stagingDir,
		"CROW_AGENT_DRAFT="+runtime.draftPath,
		"CROW_AGENT_SESSION="+record.ID,
		"CROW_AGENT_PROVIDER="+string(record.Provider),
	)
	launch := agents.Launch{
		Executable: executable, Args: args, Dir: runtime.stagingDir,
		Env: env, Columns: columns, Rows: rows,
	}
	if err := runtime.host.Start(launch); err != nil {
		runtime.status = "The provider could not start: " + err.Error() + ". Press r to retry or n for a new session."
	}
	state.SetSessionStatus(record.ID, agents.SessionIdle)
	runtime.record.Status = agents.SessionIdle
	m.agentRuntimes[record.ID] = runtime
	_ = m.saveWorkspace()
	return runtime
}

// agentStartRefused records a failed start without ever installing a process.
func (m *Model) agentStartRefused(runtime *agentRuntime) {
	m.ws.AgentState.SetSessionStatus(runtime.record.ID, agents.SessionFailed)
	runtime.record.Status = agents.SessionFailed
	m.agentRuntimes[runtime.record.ID] = runtime
	_ = m.saveWorkspace()
}

// agentIsolationRequest names the paths this launch must protect. The provider
// gets the Crow-managed staging workspace; the original note or board and every
// joined file remain closed.
func (m *Model) agentIsolationRequest(runtime *agentRuntime) agents.IsolationRequest {
	joins := m.ws.AgentState.Joins(runtime.spec.Target)
	references := make([]string, 0, len(joins.Items))
	staged := make([]string, 0, len(joins.Items))
	for _, item := range joins.Items {
		if item.Kind != agents.JoinFile {
			continue
		}
		references = append(references, item.Path)
		if path, ok := runtime.stagedReferences[item.Path]; ok {
			staged = append(staged, path)
		}
	}
	return agents.IsolationRequest{
		Originals:        []string{runtime.spec.Path},
		References:       references,
		StagedReferences: staged,
		ReadOnlyDirs:     []string{filepath.Join(runtime.stagingDir, "references")},
		WritableDir:      runtime.stagingDir,
		ProfilePath:      filepath.Join(runtime.stagingDir, "isolation.sb"),
	}
}

func (m *Model) prepareAgentStaging(runtime *agentRuntime) error {
	dir := filepath.Join(m.agentStagingRoot, runtime.record.ID)
	if err := ensureStagingDirectory(dir); err != nil {
		return err
	}
	runtime.stagingDir = dir
	runtime.draftPath = filepath.Join(dir, "draft.md")
	if err := writeStagedFile(runtime.draftPath, []byte(runtime.draft), 0o600); err != nil {
		return err
	}
	instructions := "# Crow agent session\n\nEdit only `draft.md`. Crow merges its changes into an unsaved editor draft and only an explicit Save writes the original Markdown. Read-only reference copies live under `references/`.\n"
	if err := writeStagedFile(filepath.Join(dir, "AGENTS.md"), []byte(instructions), 0o600); err != nil {
		return err
	}
	references := filepath.Join(dir, "references")
	if err := ensureStagingDirectory(references); err != nil {
		return err
	}
	joins := m.ws.AgentState.Joins(runtime.spec.Target)
	for index, item := range joins.Items {
		if item.Kind != agents.JoinFile {
			continue
		}
		data, err := os.ReadFile(item.Path)
		if err != nil {
			continue
		}
		name := fmt.Sprintf("%02d-%s", index+1, filepath.Base(item.Path))
		staged := filepath.Join(references, name)
		if err := writeStagedReference(staged, data); err == nil {
			runtime.stagedReferences[item.Path] = staged
		}
	}
	return nil
}

// writeStagedReference replaces an earlier read-only copy atomically. The
// provider can write inside staging, so a stale entry may be a symlink aimed at
// a protected file; renaming a fresh file over it replaces the link instead of
// writing through it.
func writeStagedReference(path string, data []byte) error {
	return writeStagedFile(path, data, 0o400)
}

// writeStagedFile writes through a fresh temporary file in the destination
// directory and renames it over the target. A provider-created symlink at the
// target is replaced, never followed.
func writeStagedFile(path string, data []byte, perm os.FileMode) error {
	temp, err := os.CreateTemp(filepath.Dir(path), ".crow-write-*")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	remove := func() { _ = os.Remove(tempName) }
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		remove()
		return err
	}
	if err := temp.Chmod(perm); err != nil {
		_ = temp.Close()
		remove()
		return err
	}
	if err := temp.Close(); err != nil {
		remove()
		return err
	}
	if err := os.Rename(tempName, path); err != nil {
		remove()
		return err
	}
	return nil
}

// ensureStagingDirectory creates a real directory and refuses to follow a
// symlink at that exact path. A provider can write inside staging, not its
// parent, so this closes the restart path where a stale link could redirect
// Crow's writes.
func ensureStagingDirectory(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.New("the agent staging path is not a real directory")
	}
	return nil
}

// stageAgentJoinFiles copies a reference that was joined after the session
// opened. The profile make the references directory read-only, so the provider
// still receives context without a writable original.
func (m *Model) stageAgentJoinFiles(runtime *agentRuntime, joins agents.JoinStack) {
	if runtime.stagingDir == "" {
		return
	}
	references := filepath.Join(runtime.stagingDir, "references")
	if err := ensureStagingDirectory(references); err != nil {
		return
	}
	for _, item := range joins.Items {
		if item.Kind != agents.JoinFile {
			continue
		}
		if _, ok := runtime.stagedReferences[item.Path]; ok {
			continue
		}
		data, err := os.ReadFile(item.Path)
		if err != nil {
			continue
		}
		name := fmt.Sprintf("%02d-%s", len(runtime.stagedReferences)+1, filepath.Base(item.Path))
		staged := filepath.Join(references, name)
		if err := writeStagedReference(staged, data); err == nil {
			runtime.stagedReferences[item.Path] = staged
		}
	}
}

func (m *Model) agentDeliveryStack(runtime *agentRuntime, stack agents.JoinStack) agents.JoinStack {
	items := make([]agents.JoinItem, len(stack.Items))
	copy(items, stack.Items)
	for index := range items {
		if items[index].Kind != agents.JoinFile {
			continue
		}
		if staged, ok := runtime.stagedReferences[items[index].Path]; ok {
			items[index].Path = staged
		}
	}
	return agents.JoinStack{Items: items}
}

// --- Polling, delivery and submission --------------------------------------

func (m *Model) pollAgents() {
	for _, runtime := range m.agentRuntimes {
		if runtime == nil || runtime.host == nil {
			continue
		}
		state := runtime.host.Check(m.now())
		if state.Kind != runtime.lastProcessKind {
			runtime.lastProcessKind = state.Kind
			switch state.Kind {
			case agents.ProcessReady:
				if runtime.status == "" || strings.HasPrefix(runtime.status, "Starting") {
					runtime.status = "Ready — edit the prompt, then Send."
				}
				m.deliverAgentPrefill(runtime)
			case agents.ProcessExited:
				m.finishAgentProcess(runtime, state)
			case agents.ProcessFailed:
				runtime.status = "The provider could not start: " + state.Reason + ". Press r to retry or n for a new session."
				m.ws.AgentState.SetSessionStatus(runtime.record.ID, agents.SessionFailed)
				runtime.record.Status = agents.SessionFailed
				_ = m.saveWorkspace()
			}
		}
		// A submitted turn is over once the host is no longer running, so the
		// "working" claim is cleared when the provider returns to its prompt
		// instead of only when the process exits.
		runFinished := false
		if runtime.runActive && runtime.host.State().Kind != agents.ProcessRunning {
			runtime.runActive = false
			runFinished = true
			if runtime.record.Status == agents.SessionRunning {
				runtime.record.Status = agents.SessionIdle
				m.ws.AgentState.SetSessionStatus(runtime.record.ID, agents.SessionIdle)
				_ = m.saveWorkspace()
				runtime.status = "Turn finished — the provider is ready for input."
			}
		}
		m.pollAgentDraft(runtime)
		m.pollAgentNvim(runtime)
		if runFinished {
			m.refreshAgentNvim(runtime)
		}
		if runtime.nvim != nil && !runtime.nvim.State().Live() && !strings.HasPrefix(runtime.nvimNote, "Neovim exited") {
			runtime.nvimNote = "Neovim exited. ctrl+e restarts it on the draft."
			runtime.status = runtime.nvimNote
			m.setMessage(runtime.nvimNote, true)
		}
	}
}

func (m *Model) finishAgentProcess(runtime *agentRuntime, state agents.ProcessState) {
	status := agents.SessionFinished
	exit := ""
	if state.ExitCode != nil && *state.ExitCode != 0 {
		status = agents.SessionInterrupted
		exit = fmt.Sprintf(" (exit %d)", *state.ExitCode)
	}
	runtime.record.Status = status
	m.ws.AgentState.SetSessionStatus(runtime.record.ID, status)
	if runtime.record.Provider == agents.ProviderCodex && runtime.record.ConversationID == "" {
		if found := m.agentFinder(runtime.stagingDir, runtime.startedAt); found != "" {
			runtime.record.ConversationID = found
			m.ws.AgentState.SetConversation(runtime.record.ID, runtime.record.Provider, found)
		}
	}
	_ = m.saveWorkspace()
	runtime.status = "Session ended" + exit + " · Press r to retry or n for a new session."
}

func (m *Model) deliverAgentPrefill(runtime *agentRuntime) {
	if runtime.prefillSent {
		return
	}
	runtime.prefillSent = true
	if runtime.userTyped {
		runtime.status = "Composer already has input · ctrl+o inserts newly joined prompts."
		return
	}
	joins := m.ws.AgentState.Joins(runtime.spec.Target)
	m.stageAgentJoinFiles(runtime, joins)
	joins = m.agentDeliveryStack(runtime, joins)
	plan := agents.PlanPrefill(joins, len(m.ws.AgentState.Sessions(runtime.spec.Target)) <= 1, !runtime.userTyped, runtime.spec.Title)
	switch plan.Kind {
	case agents.PrefillReady:
		if ok, err := runtime.host.Paste(plan.Text); ok {
			for _, id := range plan.JoinIDs {
				runtime.delivered[id] = true
			}
			runtime.status = "Prompt ready — edit, then Send."
		} else {
			runtime.status = "Joined prompts could not be delivered: " + err.Error() + ". They were kept."
		}
	case agents.PrefillOfferInsert:
		runtime.status = "Joined prompts are ready to insert with ctrl+o."
	}
}

func (m *Model) insertAgentJoins(runtime *agentRuntime) {
	joins := m.ws.AgentState.Joins(runtime.spec.Target)
	m.stageAgentJoinFiles(runtime, joins)
	joins = m.agentDeliveryStack(runtime, joins)
	plan := agents.PlanInsertion(joins, runtime.spec.Title, runtime.delivered, runtime.host.State())
	if !plan.Available {
		runtime.status = plan.Reason
		return
	}
	if ok, err := runtime.host.Paste(plan.Text); ok {
		for _, id := range plan.IDs {
			runtime.delivered[id] = true
		}
		runtime.status = fmt.Sprintf("Inserted %d joined item(s) — edit, then Send.", len(plan.IDs))
	} else {
		runtime.status = "Joined prompts could not be inserted: " + err.Error() + ". They were kept."
	}
}

// submitAgent is called only after the user explicitly pressed Return in the
// terminal. The batch is consumed only after the PTY accepted the Return.
func (m *Model) submitAgent(runtime *agentRuntime) {
	ok, err := runtime.host.Submit()
	if !ok {
		runtime.status = "The prompt was not submitted: " + err.Error()
		return
	}
	ids := make([]string, 0, len(runtime.delivered))
	for id := range runtime.delivered {
		ids = append(ids, id)
	}
	consumed := 0
	if len(ids) > 0 {
		consumed = len(m.ws.AgentState.ConsumeJoins(runtime.spec.Target, ids))
		runtime.delivered = map[string]bool{}
		_ = m.saveWorkspace()
	}
	runtime.record.Status = agents.SessionRunning
	m.ws.AgentState.SetSessionStatus(runtime.record.ID, agents.SessionRunning)
	runtime.host.BeginRun()
	runtime.runActive = runtime.host.State().Kind == agents.ProcessRunning
	_ = m.saveWorkspace()
	runtime.userTyped = false
	if consumed > 0 {
		runtime.status = fmt.Sprintf("Submitted · consumed %d joined item(s).", consumed)
	} else {
		runtime.status = "Submitted."
	}
}

func (m *Model) pollAgentDraft(runtime *agentRuntime) {
	if runtime.draftPath == "" {
		return
	}
	data, err := os.ReadFile(runtime.draftPath)
	if err != nil {
		return
	}
	proposed := string(data)
	if proposed == runtime.agentBase {
		return
	}
	if runtime.mode == agents.EditReview {
		if runtime.review != nil && runtime.review.Proposed == proposed {
			return
		}
		runtime.review = agents.NewReview(runtime.agentBase, proposed, runtime.draft)
		if runtime.review.HasChanges() {
			runtime.status = fmt.Sprintf("Review pending · %d change(s) · ctrl+y apply · ctrl+x reject.", runtime.review.Result.AppliedCount)
		} else {
			runtime.status = "Review pending · conflicting changes need your attention."
		}
		m.persistAgentDraft(runtime)
		return
	}
	result := agents.Merge(runtime.agentBase, proposed, runtime.draft)
	runtime.conflicts = result.Conflicts
	if result.HasChanges() {
		runtime.draft = result.Text
		runtime.undo = result.UndoText
		runtime.agentBase = proposed
		runtime.status = fmt.Sprintf("Applied to Crow draft · %d change(s). Not saved.", result.AppliedCount)
	} else {
		runtime.agentBase = proposed
		runtime.status = "The provider response did not change the draft."
	}
	if len(result.Conflicts) > 0 {
		runtime.status = fmt.Sprintf("Applied %d change(s); %d conflict(s) kept your text for review.", result.AppliedCount, len(result.Conflicts))
	}
	m.persistAgentDraft(runtime)
}

func (m *Model) agentUndo(runtime *agentRuntime) {
	if runtime.undo == "" {
		runtime.status = "There is no applied agent edit to undo."
		return
	}
	runtime.draft = runtime.undo
	runtime.undo = ""
	runtime.conflicts = nil
	runtime.agentBase = runtime.draft
	_ = os.WriteFile(runtime.draftPath, []byte(runtime.draft), 0o600)
	runtime.status = "Undid the last applied agent edit. Not saved."
	m.persistAgentDraft(runtime)
}

func (m *Model) applyAgentReview(runtime *agentRuntime) {
	if runtime.review == nil {
		runtime.status = "There is no agent review to apply."
		return
	}
	result := runtime.review.ResolvedResult(runtime.draft)
	if !result.HasChanges() {
		runtime.status = "The review no longer applies cleanly; your current draft was kept."
		return
	}
	runtime.draft = result.Text
	runtime.undo = result.UndoText
	runtime.conflicts = nil
	runtime.agentBase = runtime.review.Proposed
	runtime.review = nil
	runtime.status = fmt.Sprintf("Applied reviewed change · %d hunk(s). Not saved.", result.AppliedCount)
	m.persistAgentDraft(runtime)
}

func (m *Model) rejectAgentReview(runtime *agentRuntime) {
	if runtime.review == nil {
		runtime.status = "There is no agent review to reject."
		return
	}
	runtime.review = nil
	runtime.agentBase = runtime.draft
	_ = os.WriteFile(runtime.draftPath, []byte(runtime.draft), 0o600)
	runtime.status = "Rejected the agent review. Your draft was kept."
	m.persistAgentDraft(runtime)
}

func (m *Model) toggleAgentMode(runtime *agentRuntime) {
	if runtime.mode == agents.EditReview {
		runtime.mode = agents.EditDirect
	} else {
		runtime.mode = agents.EditReview
	}
	runtime.record.EditMode = runtime.mode
	m.ws.AgentState.SetEditMode(runtime.record.ID, runtime.mode)
	_ = m.saveWorkspace()
	runtime.status = "Edit mode: " + string(runtime.mode) + "."
	if m.ws.AgentState.Draft(runtime.spec.Target) != nil {
		m.persistAgentDraft(runtime)
	}
}

// --- Saving and manual draft editing ---------------------------------------

func (m *Model) saveAgentDraft(runtime *agentRuntime) {
	// Capture any unwritten Neovim buffer before saving, so ctrl+s never writes
	// a draft that is stale relative to the embedded editor. An unconfirmed
	// flush fails the save closed instead of writing a stale draft.
	if !m.flushAgentNvim(runtime) {
		runtime.status = "Save blocked: Neovim's buffer could not be confirmed written. The draft was kept."
		m.setMessage(runtime.status, true)
		return
	}
	if err := m.checkWriteLock(runtime.spec.Path); err != nil {
		runtime.status = "Save blocked: " + err.Error() + ". The draft was kept."
		m.setMessage(runtime.status, true)
		return
	}
	switch runtime.spec.Kind {
	case "board":
		snapshot, err := safeio.Read(runtime.spec.Path)
		if err != nil {
			runtime.status = "Save failed: " + err.Error() + ". The draft was kept."
			m.setMessage(runtime.status, true)
			return
		}
		if snapshot.Revision != runtime.spec.Revision {
			runtime.status = "Save blocked: the board changed on disk. The draft was kept."
			m.setMessage(runtime.status, true)
			return
		}
		updated, err := markdown.ReplaceTask(snapshot.Text, runtime.spec.BoardItemID, runtime.draft)
		if err != nil {
			runtime.status = "The board card could not be updated: " + err.Error() + ". The draft was kept."
			m.setMessage(runtime.status, true)
			return
		}
		saved, err := safeio.Save(runtime.spec.Path, safeio.PreservingLineEndings(updated, snapshot.Text), snapshot.Revision)
		if err != nil {
			m.agentSaveError(runtime, err)
			return
		}
		runtime.spec.Revision = saved.Revision
		runtime.spec.Base = runtime.draft
		runtime.fileBase = runtime.draft
		runtime.undo = ""
		m.clearAgentDraftRecord(runtime.spec.Target)
		m.refresh()
		if m.board != nil && m.board.path == runtime.spec.Path {
			_ = m.rebuildBoard(runtime.spec.Path)
		}
		runtime.status = "Saved the board card. Only its block changed."
		m.setMessage(runtime.status, false)
	default:
		saved, err := safeio.Save(runtime.spec.Path, safeio.PreservingLineEndings(runtime.draft, runtime.spec.Base), runtime.spec.Revision)
		if err != nil {
			m.agentSaveError(runtime, err)
			return
		}
		runtime.spec.Revision = saved.Revision
		runtime.spec.Base = runtime.draft
		runtime.fileBase = runtime.draft
		runtime.undo = ""
		m.clearAgentDraftRecord(runtime.spec.Target)
		m.refresh()
		runtime.status = "Saved " + filepath.Base(runtime.spec.Path) + "."
		m.setMessage(runtime.status, false)
	}
}

func (m *Model) agentSaveError(runtime *agentRuntime, err error) {
	if errors.Is(err, safeio.ErrChanged) {
		runtime.status = "Save blocked: the file changed on disk after the session opened. The draft was kept."
	} else {
		runtime.status = "Save failed: " + err.Error() + ". The draft was kept."
	}
	m.setMessage(runtime.status, true)
}

func (m *Model) editAgentDraft(runtime *agentRuntime) tea.Cmd {
	if runtime.stagingDir == "" {
		runtime.status = "The staging directory is unavailable."
		return nil
	}
	path := filepath.Join(runtime.stagingDir, "manual-draft.md")
	if err := os.WriteFile(path, []byte(runtime.draft), 0o600); err != nil {
		runtime.status = "The draft could not be prepared: " + err.Error()
		return nil
	}
	m.agentDraftEdit = &agentDraftEdit{runtime: runtime, path: path}
	return m.editor(path)
}

func (m *Model) finishAgentDraftEdit(editorErr error) tea.Cmd {
	edit := m.agentDraftEdit
	m.agentDraftEdit = nil
	if edit == nil {
		return nil
	}
	if editorErr != nil {
		edit.runtime.status = "The editor failed: " + editorErr.Error() + ". The draft was kept."
		return nil
	}
	data, err := os.ReadFile(edit.path)
	if err != nil {
		edit.runtime.status = "The edited draft could not be read: " + err.Error()
		return nil
	}
	edit.runtime.draft = string(data)
	edit.runtime.undo = ""
	edit.runtime.agentBase = edit.runtime.draft
	_ = os.WriteFile(edit.runtime.draftPath, []byte(edit.runtime.draft), 0o600)
	edit.runtime.status = "Draft edited. ctrl+s saves; nothing was written to the source."
	m.persistAgentDraft(edit.runtime)
	return nil
}

func (m *Model) restartAgent(runtime *agentRuntime) {
	if runtime == nil {
		return
	}
	if !m.stopAgentHost(runtime) {
		m.keepAgentRuntimeReachable(runtime)
		return
	}
	delete(m.agentRuntimes, runtime.record.ID)
	m.cleanupRecoveredStaging(runtime)
	if spec, err := m.agentSpecForSelection(); err == nil && spec.Target.Key() == runtime.spec.Target.Key() {
		runtime.spec = spec
	}
	replacement := m.startAgentRuntime(runtime.record, runtime.spec, runtime.record.ConversationID != "", runtime)
	if replacement == nil {
		return
	}
	m.agent = replacement
}

func (m *Model) newAgentSession(runtime *agentRuntime) {
	if runtime == nil {
		return
	}
	if runtime.record.Status == agents.SessionRunning || (runtime.host != nil && runtime.host.State().Kind == agents.ProcessRunning) {
		runtime.status = "Finish or stop the running provider before starting a new session."
		return
	}
	spec := runtime.spec
	if fresh, err := m.agentSpecForSelection(); err == nil && fresh.Target.Key() == runtime.spec.Target.Key() {
		spec = fresh
	}
	provider, providerErr := m.defaultAgentProvider()
	if providerErr != nil {
		m.setMessage(providerErr.Error(), true)
		m.openAgentProviderPicker(agentProviderNewSession, spec, runtime, ModeAgent)
		return
	}
	m.startNewAgentSession(spec, runtime, provider)
}

// agentProviderPurpose distinguishes an explicit per-target switch, a new
// session that needs a provider because the default is unavailable, and a
// Settings-only default change that never starts a process.
type agentProviderPurpose int

const (
	agentProviderSwitch agentProviderPurpose = iota
	agentProviderNewSession
	agentProviderDefault
)

type agentPickerKind int

const (
	agentPickerProviders agentPickerKind = iota
	agentPickerSessions
)

type agentPickerRow struct {
	ID      string
	Title   string
	Detail  string
	Enabled bool
}

type agentPickerState struct {
	kind       agentPickerKind
	purpose    agentProviderPurpose
	rows       []agentPickerRow
	cursor     int
	returnMode Mode
	spec       *agentSpec
	previous   *agentRuntime
	target     agents.Target
}

func (m *Model) openAgentProviderPicker(purpose agentProviderPurpose, spec agentSpec, previous *agentRuntime, returnMode Mode) {
	current := m.agentDefaultProvider
	if previous != nil && previous.record.Provider != "" {
		current = previous.record.Provider
	}
	rows := make([]agentPickerRow, 0, 3)
	cursor := 0
	for _, capability := range m.agentProviderCapabilities() {
		if purpose == agentProviderDefault && m.sessionsEnabled && capability.Provider == agents.ProviderPi {
			capability.Available = true
			capability.UnavailableReason = ""
			capability.VerificationNote = "Persistent sessions; install Pi before opening."
		}
		detail := capability.UnavailableReason
		if capability.Available {
			detail = "available"
			if capability.VerificationNote != "" {
				detail += " · " + capability.VerificationNote
			}
		} else if detail == "" {
			detail = "unavailable"
		}
		if capability.Provider == current {
			cursor = len(rows)
		}
		rows = append(rows, agentPickerRow{
			ID: string(capability.Provider), Title: capability.Provider.Title(),
			Detail: detail, Enabled: capability.Available,
		})
	}
	m.agentPicker = &agentPickerState{
		kind: agentPickerProviders, purpose: purpose, rows: rows,
		cursor: cursor, returnMode: returnMode, spec: &spec, previous: previous,
		target: spec.Target,
	}
	m.mode = ModeAgentPicker
}

func (m *Model) openAgentSessionPicker() {
	target, err := m.agentTarget()
	if err != nil {
		m.setMessage(err.Error(), true)
		return
	}
	sessions := m.ws.AgentState.Sessions(target)
	if len(sessions) == 0 {
		m.setMessage("This card has no earlier sessions yet. Open a session or press n for a new one.", false)
		return
	}
	activeID := ""
	if active := m.ws.AgentState.ActiveSession(target); active != nil {
		activeID = active.ID
	}
	rows := make([]agentPickerRow, 0, len(sessions))
	cursor := 0
	for _, record := range sessions {
		title := record.Provider.Title()
		if record.Title != "" {
			title += " · " + display.SanitizeLine(record.Title)
		}
		if record.ID == activeID {
			title += " · active"
			cursor = len(rows)
		}
		detail := string(record.Status)
		if record.ConversationID != "" {
			detail += " · resumable"
		} else {
			detail += " · no conversation identity"
		}
		if !record.CreatedAt.IsZero() {
			detail += " · " + record.CreatedAt.Local().Format("2006-01-02 15:04")
		}
		rows = append(rows, agentPickerRow{ID: record.ID, Title: title, Detail: detail, Enabled: true})
	}
	returnMode := ModeNormal
	if m.agent != nil {
		returnMode = ModeAgent
	}
	m.agentPicker = &agentPickerState{
		kind: agentPickerSessions, rows: rows, cursor: cursor,
		returnMode: returnMode, target: target,
	}
	m.mode = ModeAgentPicker
}

func (m *Model) closeAgentPicker() {
	if m.agentPicker == nil {
		m.mode = ModeNormal
		return
	}
	returnMode := m.agentPicker.returnMode
	m.agentPicker = nil
	if returnMode == ModeAgent && m.agent == nil {
		returnMode = ModeNormal
	}
	m.mode = returnMode
}

func (m *Model) handleAgentPickerKey(msg tea.KeyPressMsg) tea.Cmd {
	picker := m.agentPicker
	if picker == nil {
		m.mode = ModeNormal
		return nil
	}
	switch msg.Code {
	case tea.KeyEscape:
		m.closeAgentPicker()
		return nil
	case tea.KeyUp:
		m.moveAgentPicker(-1)
		return nil
	case tea.KeyDown:
		m.moveAgentPicker(1)
		return nil
	case tea.KeyEnter:
		return m.chooseAgentPickerRow()
	}
	switch msg.Text {
	case "q":
		m.closeAgentPicker()
	case "k":
		m.moveAgentPicker(-1)
	case "j":
		m.moveAgentPicker(1)
	default:
		if len(msg.Text) == 1 && msg.Text[0] >= '1' && msg.Text[0] <= '9' {
			index := int(msg.Text[0] - '1')
			if index < len(picker.rows) {
				picker.cursor = index
				return m.chooseAgentPickerRow()
			}
		}
	}
	return nil
}

func (m *Model) moveAgentPicker(delta int) {
	picker := m.agentPicker
	if picker == nil || len(picker.rows) == 0 {
		return
	}
	count := len(picker.rows)
	for step := 1; step <= count; step++ {
		index := ((picker.cursor+delta*step)%count + count) % count
		if picker.rows[index].Enabled {
			picker.cursor = index
			return
		}
	}
}

func (m *Model) chooseAgentPickerRow() tea.Cmd {
	picker := m.agentPicker
	if picker == nil || picker.cursor < 0 || picker.cursor >= len(picker.rows) {
		return nil
	}
	row := picker.rows[picker.cursor]
	if !row.Enabled {
		if row.Detail != "" {
			m.setMessage(row.Title+" is unavailable: "+row.Detail, true)
		}
		return nil
	}
	if picker.kind == agentPickerSessions {
		return m.chooseAgentSession(row.ID)
	}
	return m.chooseAgentProvider(row.ID)
}

func (m *Model) chooseAgentProvider(id string) tea.Cmd {
	picker := m.agentPicker
	if picker == nil {
		return nil
	}
	provider := agents.ProviderID(id)
	purpose := picker.purpose
	spec := agentSpec{}
	if picker.spec != nil {
		spec = *picker.spec
	}
	previous := picker.previous
	m.closeAgentPicker()
	if purpose == agentProviderDefault {
		m.setAgentDefaultProvider(provider)
		return nil
	}
	if purpose == agentProviderSwitch {
		m.switchAgentProvider(previous, provider)
		return m.agentTickCmd()
	}
	m.startNewAgentSession(spec, previous, provider)
	return m.agentTickCmd()
}

func (m *Model) openAgentProviderForRuntime(runtime *agentRuntime) tea.Cmd {
	if runtime == nil {
		return nil
	}
	if runtime.record.Status == agents.SessionRunning || (runtime.host != nil && runtime.host.State().Kind == agents.ProcessRunning) {
		runtime.status = "Finish or stop the running provider before switching providers."
		return nil
	}
	spec := runtime.spec
	if fresh, err := m.agentSpecForSelection(); err == nil && fresh.Target.Key() == runtime.spec.Target.Key() {
		spec = fresh
	}
	m.openAgentProviderPicker(agentProviderSwitch, spec, runtime, ModeAgent)
	return nil
}

func (m *Model) setAgentDefaultProvider(provider agents.ProviderID) {
	previous := m.ws.AgentDefaultProvider
	m.ws.AgentDefaultProvider = provider
	if !m.saveWorkspace() {
		m.ws.AgentDefaultProvider = previous
		return
	}
	m.agentDefaultProvider = provider
	m.setMessage("Default agent provider set to "+provider.Title()+". New sessions use it; existing history keeps its recorded provider.", false)
}

func (m *Model) startNewAgentSession(spec agentSpec, previous *agentRuntime, provider agents.ProviderID) {
	capability := m.agentProviderCapability(provider)
	if !capability.Available {
		reason := capability.UnavailableReason
		if reason == "" {
			reason = provider.Title() + " is unavailable."
		}
		m.setMessage(reason, true)
		if previous != nil {
			previous.status = reason
		}
		return
	}
	if previous != nil && (previous.record.Status == agents.SessionRunning || (previous.host != nil && previous.host.State().Kind == agents.ProcessRunning)) {
		previous.status = "Finish or stop the running provider before starting a new session."
		return
	}
	if previous != nil {
		m.captureAgentConversation(previous)
	}
	stopped, ok := m.stopAgentRuntimesForTargetPreservingDraft(spec.Target)
	if !ok {
		return
	}
	if previous == nil {
		previous = stopped
	}
	record := m.ws.AgentState.NewSession(spec.Target, provider, m.newConversationID(provider), spec.Title)
	if !m.saveWorkspace() {
		return
	}
	runtime := m.startAgentRuntime(record, spec, false, previous)
	if runtime == nil {
		return
	}
	m.agent = runtime
	m.mode = ModeAgent
}

func (m *Model) switchAgentProvider(runtime *agentRuntime, provider agents.ProviderID) {
	if runtime == nil {
		return
	}
	if runtime.record.Status == agents.SessionRunning || (runtime.host != nil && runtime.host.State().Kind == agents.ProcessRunning) {
		runtime.status = "Finish or stop the running provider before switching providers."
		return
	}
	if provider == runtime.record.Provider {
		runtime.status = "Already using " + provider.Title() + ". Choose another provider to switch."
		return
	}
	capability := m.agentProviderCapability(provider)
	if !capability.Available {
		reason := capability.UnavailableReason
		if reason == "" {
			reason = provider.Title() + " is unavailable."
		}
		runtime.status = reason
		m.setMessage(reason, true)
		return
	}
	spec := runtime.spec
	previous, ok := m.stopAgentRuntimesForTargetPreservingDraft(spec.Target)
	if !ok {
		return
	}
	if previous == nil {
		previous = runtime
	}
	record := m.ws.AgentState.NewSession(spec.Target, provider, m.newConversationID(provider), spec.Title)
	if !m.saveWorkspace() {
		m.agent = runtime
		return
	}
	replacement := m.startAgentRuntime(record, spec, false, previous)
	if replacement == nil {
		m.agent = runtime
		return
	}
	replacement.status = "Switched to " + provider.Title() + ". The previous conversation is kept in session history."
	m.agent = replacement
	m.mode = ModeAgent
}

func (m *Model) chooseAgentSession(id string) tea.Cmd {
	picker := m.agentPicker
	if picker == nil {
		return nil
	}
	target := picker.target
	spec, err := m.agentSpecForSelection()
	if err != nil || spec.Target.Key() != target.Key() {
		m.closeAgentPicker()
		m.setMessage("Return to the card before switching sessions.", true)
		return nil
	}
	record := m.ws.AgentState.Session(id)
	if record == nil || record.CardID != target.CardID || !sameAgentItem(record.BoardItemID, target.ItemID) {
		m.closeAgentPicker()
		m.setMessage("That session no longer belongs to this card.", true)
		return nil
	}
	capability := m.agentProviderCapability(record.Provider)
	if !capability.Available {
		reason := capability.UnavailableReason
		if reason == "" {
			reason = record.Provider.Title() + " is unavailable."
		}
		returnMode := picker.returnMode
		m.closeAgentPicker()
		m.setMessage(reason, true)
		m.openAgentProviderPicker(agentProviderNewSession, spec, m.agentRuntimeForTarget(target), returnMode)
		return nil
	}
	if m.agent != nil && m.agent.record.ID == id && m.agent.host != nil && m.agent.host.State().Live() {
		m.closeAgentPicker()
		m.mode = ModeAgent
		return m.agentTickCmd()
	}
	m.closeAgentPicker()
	return m.showAgentRecord(*record, spec)
}

func sameAgentItem(left, right *int) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

// --- Input routing ----------------------------------------------------------

func (m *Model) detachAgent() {
	m.agent = nil
	m.mode = ModeNormal
	m.agentDraftEdit = nil
}

func (m *Model) handleAgentKey(msg tea.KeyPressMsg) tea.Cmd {
	runtime := m.agent
	if runtime == nil {
		m.mode = ModeNormal
		return nil
	}
	if msg.Mod&tea.ModCtrl != 0 {
		switch msg.Code {
		case '\\':
			m.detachAgent()
			return nil
		case 's':
			m.saveAgentDraft(runtime)
			return nil
		case 'z':
			m.agentUndo(runtime)
			return nil
		case 'r':
			m.restartAgent(runtime)
			return m.agentTickCmd()
		case 'n':
			m.newAgentSession(runtime)
			return m.agentTickCmd()
		case 'o':
			m.insertAgentJoins(runtime)
			return nil
		case 'v':
			m.toggleAgentMode(runtime)
			return nil
		case 'y':
			m.applyAgentReview(runtime)
			return nil
		case 'x':
			m.rejectAgentReview(runtime)
			return nil
		case 'g':
			m.toggleAgentFocus(runtime)
			return nil
		case 'e':
			m.toggleAgentNvim(runtime)
			return nil
		case 'd':
			m.requestDiscardAgentDraft(runtime.spec.Target)
			return nil
		}
		// Unreserved ctrl chords reach Neovim (window and scroll commands) when
		// the editor owns focus. The provider terminal never receives ctrl
		// chords, unchanged from the existing panel.
		if runtime.focus == agentFocusDraft && m.nvimLive(runtime) {
			if data := agentKeyBytes(msg); len(data) > 0 {
				if _, err := runtime.nvim.Write(data); err != nil {
					runtime.nvimNote = "Neovim did not accept input: " + err.Error()
				}
			}
		}
		return nil
	}
	if msg.Code == tea.KeyTab {
		// While Neovim owns the editor pane, Tab is a real Tab for the editor
		// (completion, indentation); ctrl+g still returns focus to the terminal.
		// The terminal and the plain draft fallback keep Tab as the focus
		// toggle.
		if runtime.focus == agentFocusDraft && m.nvimLive(runtime) {
			if _, err := runtime.nvim.Write([]byte("\t")); err != nil {
				runtime.nvimNote = "Neovim did not accept input: " + err.Error()
			}
			return nil
		}
		m.toggleAgentFocus(runtime)
		return nil
	}
	// Neovim owns the editor pane: forward editing keys to it. Escape returns to
	// nvim normal mode, not to the panel; Crow's ctrl+ chords are handled above.
	if runtime.focus == agentFocusDraft && m.nvimLive(runtime) {
		if data := agentKeyBytes(msg); len(data) > 0 {
			if _, err := runtime.nvim.Write(data); err != nil {
				runtime.nvimNote = "Neovim did not accept input: " + err.Error()
			}
		}
		return nil
	}
	if runtime.host == nil || !runtime.host.State().Live() {
		switch msg.Text {
		case "r":
			m.restartAgent(runtime)
			return m.agentTickCmd()
		case "n":
			m.newAgentSession(runtime)
			return m.agentTickCmd()
		case "s":
			m.saveAgentDraft(runtime)
			return nil
		case "u":
			m.agentUndo(runtime)
			return nil
		case "v":
			m.toggleAgentMode(runtime)
			return nil
		case "a":
			m.applyAgentReview(runtime)
			return nil
		case "x":
			m.rejectAgentReview(runtime)
			return nil
		case "e":
			return m.editAgentDraft(runtime)
		case "p":
			return m.openAgentProviderForRuntime(runtime)
		case "h":
			m.openAgentSessionPicker()
			return nil
		case "d":
			m.requestDiscardAgentDraft(runtime.spec.Target)
			return nil
		}
	}
	if runtime.focus == agentFocusDraft {
		switch {
		case msg.Code == tea.KeyEscape || msg.Text == "q":
			m.detachAgent()
		case msg.Text == "s":
			m.saveAgentDraft(runtime)
		case msg.Text == "u":
			m.agentUndo(runtime)
		case msg.Text == "v":
			m.toggleAgentMode(runtime)
		case msg.Text == "a":
			m.applyAgentReview(runtime)
		case msg.Text == "x":
			m.rejectAgentReview(runtime)
		case msg.Text == "e":
			return m.editAgentDraft(runtime)
		case msg.Text == "r":
			m.restartAgent(runtime)
			return m.agentTickCmd()
		case msg.Text == "n":
			m.newAgentSession(runtime)
			return m.agentTickCmd()
		case msg.Text == "p":
			return m.openAgentProviderForRuntime(runtime)
		case msg.Text == "h":
			m.openAgentSessionPicker()
			return nil
		case msg.Code == tea.KeyDown:
			runtime.scroll++
		case msg.Code == tea.KeyUp:
			runtime.scroll = max(0, runtime.scroll-1)
		case msg.Code == tea.KeyPgDown:
			runtime.scroll += 10
		case msg.Code == tea.KeyPgUp:
			runtime.scroll = max(0, runtime.scroll-10)
		}
		return nil
	}
	if msg.Code == tea.KeyEscape {
		if ok, _ := runtime.host.Write([]byte("\x1b")); ok {
			runtime.userTyped = true
		}
		return nil
	}
	if msg.Code == tea.KeyEnter {
		m.submitAgent(runtime)
		return nil
	}
	if data := agentKeyBytes(msg); len(data) > 0 {
		if ok, err := runtime.host.Write(data); ok {
			runtime.userTyped = true
		} else if err != nil {
			runtime.status = "The provider did not accept input: " + err.Error()
		}
	}
	return nil
}

func (m *Model) toggleAgentFocus(runtime *agentRuntime) {
	if runtime.focus == agentFocusTerminal {
		runtime.focus = agentFocusDraft
	} else {
		runtime.focus = agentFocusTerminal
	}
}

func agentKeyBytes(msg tea.KeyPressMsg) []byte {
	if msg.Mod&tea.ModCtrl != 0 && msg.Code >= 'a' && msg.Code <= 'z' {
		return []byte{byte(msg.Code-'a') + 1}
	}
	switch msg.Code {
	case tea.KeyEnter:
		if msg.Mod&tea.ModAlt != 0 {
			return []byte("\x1b\r")
		}
		return []byte("\r")
	case tea.KeyEscape:
		return []byte("\x1b")
	case tea.KeyTab:
		if msg.Mod&tea.ModShift != 0 {
			return []byte("\x1b[Z")
		}
		return []byte("\t")
	case tea.KeyBackspace:
		if msg.Mod&tea.ModAlt != 0 {
			return []byte("\x1b\x7f")
		}
		return []byte{0x7f}
	case tea.KeyDelete:
		return []byte("\x1b[3~")
	case tea.KeyInsert:
		return []byte("\x1b[2~")
	case tea.KeyUp:
		return []byte("\x1b[A")
	case tea.KeyDown:
		return []byte("\x1b[B")
	case tea.KeyRight:
		return []byte("\x1b[C")
	case tea.KeyLeft:
		return []byte("\x1b[D")
	case tea.KeyHome:
		return []byte("\x1b[H")
	case tea.KeyEnd:
		return []byte("\x1b[F")
	case tea.KeyPgUp:
		return []byte("\x1b[5~")
	case tea.KeyPgDown:
		return []byte("\x1b[6~")
	case tea.KeyF1:
		return []byte("\x1bOP")
	case tea.KeyF2:
		return []byte("\x1bOQ")
	case tea.KeyF3:
		return []byte("\x1bOR")
	case tea.KeyF4:
		return []byte("\x1bOS")
	case tea.KeyF5:
		return []byte("\x1b[15~")
	case tea.KeyF6:
		return []byte("\x1b[17~")
	case tea.KeyF7:
		return []byte("\x1b[18~")
	case tea.KeyF8:
		return []byte("\x1b[19~")
	case tea.KeyF9:
		return []byte("\x1b[20~")
	case tea.KeyF10:
		return []byte("\x1b[21~")
	case tea.KeyF11:
		return []byte("\x1b[23~")
	case tea.KeyF12:
		return []byte("\x1b[24~")
	}
	if msg.Text == "" {
		return nil
	}
	if msg.Mod&tea.ModAlt != 0 {
		return append([]byte("\x1b"), []byte(msg.Text)...)
	}
	return []byte(msg.Text)
}

// --- Joins and prompt catalog ----------------------------------------------

func (m *Model) promptFolder() string {
	if m.agentPromptFolder != "" {
		return m.agentPromptFolder
	}
	return m.ws.AgentPromptFolder
}

func (m *Model) setAgentPromptFolder(raw string) error {
	path, err := canonicalPath(raw)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("choose an existing folder")
	}
	m.agentPromptFolder = path
	m.ws.AgentPromptFolder = path
	if !m.saveWorkspace() {
		return errors.New("the prompt folder could not be saved")
	}
	m.setMessage("Agent prompt folder set to "+display.SanitizeLine(path)+". The built-in prompt remains available.", false)
	return nil
}

func (m *Model) openAgentPromptMenu() {
	m.agentPrompts = agents.NewPromptMenu(agents.Prompts(m.promptFolder()))
	m.agentPromptReturn = ModeNormal
	m.mode = ModeAgentPrompts
}

func (m *Model) handleAgentPromptKey(msg tea.KeyPressMsg) tea.Cmd {
	if m.agentPrompts == nil {
		m.mode = ModeNormal
		return nil
	}
	if msg.Code == tea.KeyEscape {
		m.mode = ModeNormal
		m.agentPrompts = nil
		return nil
	}
	if msg.Code == tea.KeyBackspace {
		if !m.agentPrompts.Back() {
			m.mode = ModeNormal
			m.agentPrompts = nil
		}
		return nil
	}
	if msg.Code != tea.KeyEnter {
		if msg.Text == "" {
			return nil
		}
	}
	result := m.agentPrompts.Select(msg.Text)
	switch result.Kind {
	case agents.PromptPage:
		return nil
	case agents.PromptCancel:
		if msg.Code == tea.KeyEnter {
			return nil
		}
		m.mode = ModeNormal
		m.agentPrompts = nil
		return nil
	case agents.PromptSelected:
		var selected agents.PromptTemplate
		for _, prompt := range m.agentPrompts.Prompts {
			if prompt.ID == result.PromptID {
				selected = prompt
				break
			}
		}
		if selected.ID == "" {
			m.mode = ModeNormal
			m.agentPrompts = nil
			return nil
		}
		target, err := m.agentTarget()
		if err != nil {
			m.setMessage(err.Error(), true)
			m.mode = ModeNormal
			m.agentPrompts = nil
			return nil
		}
		m.ws.AgentState.AddJoinPrompt(target, selected.Name, selected.Text)
		_ = m.saveWorkspace()
		m.mode = ModeNormal
		m.agentPrompts = nil
		m.setMessage("Joined "+display.SanitizeLine(selected.Name)+" to the card.", false)
	}
	return nil
}

func (m *Model) joinAgentFile(raw string) error {
	path, err := canonicalPath(raw)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return errors.New("choose an existing file, not a folder")
	}
	target, err := m.agentTarget()
	if err != nil {
		return err
	}
	m.ws.AgentState.AddJoinFile(target, filepath.Base(path), path)
	if !m.saveWorkspace() {
		return errors.New("the join could not be saved")
	}
	m.setMessage("Joined the read-only file "+display.SanitizeLine(filepath.Base(path))+" to the card.", false)
	return nil
}

func (m *Model) removeLastAgentJoin() {
	target, err := m.agentTarget()
	if err != nil {
		m.setMessage(err.Error(), true)
		return
	}
	items := m.ws.AgentState.Joins(target).Items
	if len(items) == 0 {
		m.setMessage("There are no joined items on this card.", false)
		return
	}
	m.ws.AgentState.RemoveJoin(target, items[len(items)-1].ID)
	if !m.saveWorkspace() {
		return
	}
	m.setMessage("Removed the last joined item. Source files were not changed.", false)
}

func (m *Model) restoreAgentJoins() {
	target, err := m.agentTarget()
	if err != nil {
		m.setMessage(err.Error(), true)
		return
	}
	if !m.ws.AgentState.RestoreJoins(target) {
		m.setMessage("There are no consumed T3 joins to restore.", false)
		return
	}
	if !m.saveWorkspace() {
		return
	}
	m.setMessage("Restored the consumed T3 prompt batch ahead of newer joins.", false)
}

func (m *Model) clearAgentJoins() {
	target, err := m.agentTarget()
	if err != nil {
		m.setMessage(err.Error(), true)
		return
	}
	m.ws.AgentState.ClearJoins(target)
	if !m.saveWorkspace() {
		return
	}
	m.setMessage("Cleared joined items for this card. Source files were not changed.", false)
}

// --- Rendering and card labels ---------------------------------------------

// agentCardKind is the honest board-card agent cue. Working means a turn was
// submitted and its process is still alive — not proof that output is
// streaming, because providers expose no completion signal.
type agentCardKind int

const (
	agentCardNone agentCardKind = iota
	agentCardWorking
	agentCardActive
	agentCardIdle
	agentCardDirty
	agentCardAttention
	agentCardFinished
)

type agentCardState struct {
	kind     agentCardKind
	provider string
	label    string
}

// agentCardState derives the cue for one card's active agent session. A live
// process with a non-running status is "active" (awaiting input), never
// "working", so process liveness alone is not presented as work.
func (m *Model) agentCardState(cardID string, itemID *int) agentCardState {
	target := agents.Target{CardID: cardID, ItemID: itemID}
	record := m.ws.AgentState.ActiveSession(target)
	if record == nil {
		if m.ws.AgentState.Draft(target) != nil {
			return agentCardState{kind: agentCardDirty, label: "unsaved draft"}
		}
		return agentCardState{}
	}
	provider := record.Provider.Title()
	var live *agentRuntime
	for _, runtime := range m.agentRuntimes {
		if runtime != nil && runtime.record.ID == record.ID && runtime.host != nil && runtime.host.State().Live() {
			live = runtime
			break
		}
	}
	if live != nil {
		if agentRuntimeDirty(live) {
			return agentCardState{kind: agentCardDirty, provider: provider, label: "unsaved draft"}
		}
		if record.Status == agents.SessionRunning {
			return agentCardState{kind: agentCardWorking, provider: provider, label: "working"}
		}
		return agentCardState{kind: agentCardActive, provider: provider, label: "active"}
	}
	if m.ws.AgentState.Draft(target) != nil {
		return agentCardState{kind: agentCardDirty, provider: provider, label: "unsaved draft"}
	}
	switch record.Status {
	case agents.SessionFailed, agents.SessionInterrupted:
		return agentCardState{kind: agentCardAttention, provider: provider, label: "needs attention"}
	case agents.SessionRunning:
		return agentCardState{kind: agentCardAttention, provider: provider, label: "run stopped"}
	case agents.SessionFinished:
		return agentCardState{kind: agentCardFinished, provider: provider, label: "finished"}
	case agents.SessionIdle:
		return agentCardState{kind: agentCardIdle, provider: provider, label: "idle"}
	}
	return agentCardState{}
}

// spinnerGlyph returns the current spinner frame for the working cue. It is a
// plain glyph, so it stays visible under NO_COLOR.
func (m *Model) spinnerGlyph() string {
	frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	return frames[m.spinnerFrame%len(frames)]
}

func (m *Model) renderAgentCardState(state agentCardState) string {
	if state.kind == agentCardNone {
		return ""
	}
	glyph := ""
	switch state.kind {
	case agentCardWorking:
		glyph = m.spinnerGlyph()
	case agentCardActive:
		glyph = "●"
	case agentCardIdle:
		glyph = "○"
	case agentCardDirty:
		glyph = "◐"
	case agentCardAttention:
		glyph = "!"
	case agentCardFinished:
		glyph = "✓"
	}
	label := state.label
	if state.provider != "" {
		label = state.provider + " " + label
	}
	return glyph + " Agent · " + label
}

func (m *Model) agentCardIndicator(cardID string, itemID *int) string {
	if itemID == nil {
		if file, ok := m.ws.File(cardID); ok {
			if indicator := m.hostAgentIndicator(file.Path, cardID); indicator != "" {
				return indicator
			}
		} else {
			for _, card := range m.cards {
				if card.Membership.ID == cardID {
					if indicator := m.hostAgentIndicator(card.Path, cardID); indicator != "" {
						return indicator
					}
				}
			}
		}
	}
	return m.renderAgentCardState(m.agentCardState(cardID, itemID))
}

func (m *Model) agentJoinedLine(target agents.Target, width int) string {
	row := agents.PresentJoinedRow(m.ws.AgentState.Joins(target), width)
	if row.Empty() {
		return ""
	}
	parts := make([]string, 0, len(row.Entries))
	for _, entry := range row.Entries {
		glyph := "¶"
		if entry.Kind == agents.JoinFile {
			glyph = "▤"
		}
		parts = append(parts, glyph+" "+entry.Name)
	}
	line := "Joined: " + strings.Join(parts, " · ")
	if row.HasOverflow() {
		line += " " + row.OverflowLabel()
	}
	return line
}

func (m *Model) agentBoardItemIndicator(item markdown.Item) string {
	if path, linked, err := m.boardTaskLinkedNote(item); err == nil && linked {
		target := m.agentTargetForBoardItem(item)
		if indicator := m.hostAgentIndicator(path, target.CardID); indicator != "" {
			return indicator
		}
	}
	target := m.agentTargetForBoardItem(item)
	return m.agentCardIndicator(target.CardID, target.ItemID)
}

func (m *Model) agentBoardItemJoinedLine(item markdown.Item, width int) string {
	return m.agentJoinedLine(m.agentTargetForBoardItem(item), width)
}

func (m *Model) agentJoinedSummary(target agents.Target) string {
	return agents.PresentJoinedRow(m.ws.AgentState.Joins(target), 200).Summary()
}

func (m *Model) agentJoinedLabel(target agents.Target) string {
	summary := m.agentJoinedSummary(target)
	if summary == "Joined: none" {
		return summary
	}
	return "Joined: " + strings.TrimPrefix(summary, "Joined, in order: ")
}

func (m *Model) agentProviderTitle(runtime *agentRuntime) string {
	return runtime.record.Provider.Title()
}

func (m *Model) agentStatusLabel(runtime *agentRuntime) string {
	if runtime.recovered {
		return "Recovered"
	}
	if runtime.host == nil {
		return "Unavailable"
	}
	state := runtime.host.State()
	if runtime.isolation.Reason != "" && !runtime.isolation.Enforced {
		return "Unavailable"
	}
	switch state.Kind {
	case agents.ProcessStarting:
		return "Starting"
	case agents.ProcessReady:
		return "Ready"
	case agents.ProcessRunning:
		return "Running"
	case agents.ProcessExited:
		return "Ended"
	case agents.ProcessFailed:
		return "Failed"
	default:
		return "Idle"
	}
}

func (m *Model) renderAgent() string {
	runtime := m.agent
	if runtime == nil {
		return m.renderWorkspaceScreen()
	}
	width := m.width
	if width <= 0 {
		width = 100
	}
	bodyHeight := m.bodyHeight()
	header := []string{
		"✦ Agent session · " + display.SanitizeLine(runtime.spec.Title) + " · " + display.SanitizeLine(homePath(runtime.spec.Path)),
		"Session: " + display.SanitizeLine(runtime.record.Title) + " · " + runtime.record.Provider.Title() + " · " + string(runtime.mode) + " apply",
		m.agentJoinedLabel(runtime.spec.Target),
		"Status: " + display.SanitizeLine(runtime.status),
	}
	if runtime.isolation.Enforced {
		header = append(header, "Isolation: "+string(runtime.isolation.Kind)+" enforced")
	} else if runtime.isolation.Reason != "" {
		header = append(header, "Isolation: unavailable")
	}
	if runtime.undo != "" {
		header = append(header, "• Unsaved direct edit · ctrl+z undo")
	}
	if runtime.review != nil {
		header = append(header, fmt.Sprintf("• Review pending · %d change(s) · ctrl+y apply · ctrl+x reject", runtime.review.Result.AppliedCount))
	}
	for index, conflict := range runtime.conflicts {
		if index >= 2 {
			header = append(header, fmt.Sprintf("  … %d more conflict(s) kept", len(runtime.conflicts)-index))
			break
		}
		header = append(header, "  conflict: "+display.SanitizeLine(conflict.Reason))
	}
	if runtime.focus == agentFocusTerminal {
		header = append(header, "Focus: TERMINAL · Tab → editor")
	} else if m.nvimLive(runtime) {
		header = append(header, "Focus: NVIM · ctrl+g → terminal")
	} else {
		header = append(header, "Focus: DRAFT · Tab → terminal")
	}
	available := max(4, bodyHeight-len(header)-1)

	body := make([]string, 0, available)
	if width >= 92 {
		editorWidth := max(30, width/2)
		terminalWidth := max(20, width-editorWidth-3)
		rows := max(1, available-1)
		body = append(body, m.agentPaneBand(" TERMINAL", terminalWidth, runtime.focus == agentFocusTerminal)+" "+m.agentPaneBand(" "+m.agentEditorLabel(runtime), editorWidth, runtime.focus != agentFocusTerminal))
		terminalLines := m.agentTerminalLines(runtime, terminalWidth, rows)
		editorLines := m.agentEditorLines(runtime, editorWidth, rows)
		for row := 0; row < rows; row++ {
			left := ""
			if row < len(terminalLines) {
				left = terminalLines[row]
			}
			right := ""
			if row < len(editorLines) {
				right = editorLines[row]
			}
			body = append(body, fitBlock(left, terminalWidth)+" │ "+fitBlock(right, editorWidth))
		}
	} else {
		rows := max(2, available*3/5)
		body = append(body, m.agentPaneBand(" TERMINAL", width, runtime.focus == agentFocusTerminal))
		for _, line := range m.agentTerminalLines(runtime, width, rows) {
			body = append(body, line)
		}
		editorRows := max(1, available-rows-2)
		body = append(body, m.agentPaneBand(" "+m.agentEditorLabel(runtime), width, runtime.focus != agentFocusTerminal))
		for _, line := range m.agentEditorLines(runtime, width, editorRows) {
			body = append(body, line)
		}
	}
	title := "Crow · Agent · " + runtime.record.Provider.Title() + " · " + m.agentStatusLabel(runtime)
	footer := "Terminal: type · Enter send · Esc to provider · Tab editor · ctrl+e Neovim (p provider · h sessions) · ctrl+\\ close"
	if runtime.focus != agentFocusTerminal {
		if m.nvimLive(runtime) {
			footer = "Neovim: edit the draft · :w updates Crow · ctrl+g terminal · ctrl+e close · ctrl+s save note · ctrl+\\ close"
		} else {
			footer = "Draft: e edit · s save · u undo · v direct/review · a apply · x reject · ctrl+e Neovim · Tab terminal · Esc close"
		}
	}
	if runtime.recovered {
		footer = "Recovered draft: s save · ctrl+d discard · e edit · u undo · a apply · p provider · r start provider · ctrl+\\ close"
	} else if runtime.host == nil || !runtime.host.State().Live() {
		footer = "Session ended: r retry · n new session · p provider · h sessions · s save · e edit draft · ctrl+d discard · ctrl+\\ close"
	}
	return m.frame(title, "Target: "+runtime.spec.Title+" · "+runtime.spec.Path, strings.Join(append(header, body...), "\n"), footer)
}

// agentEditorLabel names the editor pane so the user knows whether Neovim or
// the plain draft fallback owns it.
func (m *Model) agentEditorLabel(runtime *agentRuntime) string {
	if m.nvimLive(runtime) {
		return "NVIM"
	}
	return "DRAFT"
}

// agentPaneBand highlights the focused pane with the Midnight Aviary active-lane style.
// A compact leading symbol names the pane kind so focus and identity survive
// monochrome output; the band still pads to the exact requested width.
func (m *Model) agentPaneBand(label string, width int, active bool) string {
	text := label
	if symbol := agentPaneSymbol(label); symbol != "" {
		text = " " + symbol + " " + strings.TrimLeft(label, " ")
	}
	if active {
		return m.band(prismActiveLane, text, width)
	}
	return m.band(prismLane, text, width)
}

// agentPaneSymbol picks the small pane-kind marker used in headers. Session
// surfaces keep their own literal labels, so only the agent's editor and
// terminal panes are marked here.
func agentPaneSymbol(label string) string {
	switch {
	case strings.Contains(label, "TERMINAL"):
		return "▸"
	case strings.Contains(label, "EDITOR"), strings.Contains(label, "DRAFT"):
		return "✎"
	}
	return ""
}

// agentCursorGlyph is the visible cursor overlaid on the focused pane. Under
// NO_COLOR it degrades to the raw block so the cursor stays visible in text.
func (m *Model) agentCursorGlyph() string {
	if m.color {
		return prismCursor.Render("▌")
	}
	return "▌"
}

// agentTerminalLines renders the provider pane at the given size and overlays a
// visible cursor when the pane owns focus.
func (m *Model) agentTerminalLines(runtime *agentRuntime, width, rows int) []string {
	if runtime.host == nil {
		return nil
	}
	_ = runtime.host.Resize(width, rows)
	plain := ansi.Strip(runtime.host.Render())
	lines := strings.Split(strings.TrimRight(plain, "\n"), "\n")
	column, row, hidden, ok := runtime.host.Cursor()
	showCursor := ok && !hidden && runtime.focus == agentFocusTerminal
	result := make([]string, 0, rows)
	for index := 0; index < rows; index++ {
		line := ""
		if index < len(lines) {
			line = lines[index]
		}
		if showCursor && index == row {
			line = overlayCursorCell(line, column, m.agentCursorGlyph())
		}
		result = append(result, line)
	}
	return result
}

// agentEditorLines renders the embedded Neovim (with its own cursor) or, when
// Neovim is not live, the plain draft fallback with a hint on the first line.
func (m *Model) agentEditorLines(runtime *agentRuntime, width, rows int) []string {
	result := make([]string, 0, rows)
	if m.nvimLive(runtime) {
		_ = runtime.nvim.Resize(width, rows)
		plain := ansi.Strip(runtime.nvim.Render())
		lines := strings.Split(strings.TrimRight(plain, "\n"), "\n")
		column, row, hidden, ok := runtime.nvim.Cursor()
		showCursor := ok && !hidden && runtime.focus != agentFocusTerminal
		for index := 0; index < rows; index++ {
			line := ""
			if index < len(lines) {
				line = lines[index]
			}
			if showCursor && index == row {
				line = overlayCursorCell(line, column, m.agentCursorGlyph())
			}
			result = append(result, line)
		}
		return result
	}
	hint := runtime.nvimNote
	if hint == "" && m.agentNvimAvailable() {
		hint = "ctrl+e opens the draft in Neovim"
	}
	offset := runtime.scroll
	if hint != "" {
		result = append(result, truncatePlain(hint, width))
	}
	contentRows := max(0, rows-1)
	if hint == "" {
		contentRows = rows
	}
	draftLines := strings.Split(wrapText(display.Sanitize(runtime.draft), max(10, width-2)), "\n")
	offset = clamp(offset, 0, max(0, len(draftLines)-contentRows))
	runtime.scroll = offset
	for index := 0; index < contentRows; index++ {
		line := ""
		if offset+index < len(draftLines) {
			line = draftLines[offset+index]
		}
		result = append(result, line)
	}
	return result
}

func (m *Model) renderAgentPrompts() string {
	if m.agentPrompts == nil {
		return m.frame("Crow · Join prompt", "No prompt catalog is loaded.", "", "esc cancel")
	}
	var body strings.Builder
	body.WriteString("Join a prompt snapshot to the focused card\n\n")
	for _, prompt := range m.agentPrompts.Visible() {
		body.WriteString(fmt.Sprintf("%s  %s\n", prompt.Key, display.SanitizeLine(prompt.Name)))
	}
	if m.agentPrompts.HasMorePages() {
		body.WriteString("0  More prompts\n")
	}
	if page := m.agentPrompts.Page(); page > 0 {
		body.WriteString(fmt.Sprintf("Page %d · Backspace goes back\n", page+1))
	}
	body.WriteString("\nThe stored snapshot survives source edits, renames and deletes.")
	return m.frame("Crow · Join prompt", "Prompts are snapshots; joining never opens a session.", body.String(), "s/1-9 choose   0 more   ⌫ back   esc cancel")
}

func (m *Model) renderAgentPicker() string {
	picker := m.agentPicker
	if picker == nil {
		return m.frame("Crow · Agent", "No choice is loaded.", "", "esc cancel")
	}
	title := "Crow · Agent provider"
	subtitle := "Choose a provider explicitly. Nothing starts until you choose."
	footer := "j/k select · 1-9 choose · enter confirm · esc cancel"
	if picker.kind == agentPickerSessions {
		title = "Crow · Agent sessions"
		subtitle = "Earlier conversations keep their recorded provider and identity."
		footer = "j/k select · enter resume · esc cancel"
	}
	switch picker.purpose {
	case agentProviderDefault:
		title = "Crow · Default agent provider"
		subtitle = "New sessions use this provider. Existing history keeps its recorded provider."
	case agentProviderNewSession:
		if picker.kind == agentPickerProviders {
			subtitle = "The default provider is unavailable. Choose another provider explicitly; nothing is switched silently."
		}
	}
	var body strings.Builder
	for index, row := range picker.rows {
		marker := " "
		if index == picker.cursor {
			marker = "›"
		}
		state := row.Detail
		if !row.Enabled {
			state = "unavailable · " + row.Detail
		}
		body.WriteString(fmt.Sprintf("%s %d  %-16s %s\n", marker, index+1, display.SanitizeLine(row.Title), display.SanitizeLine(state)))
	}
	if picker.cursor >= 0 && picker.cursor < len(picker.rows) {
		selected := picker.rows[picker.cursor]
		body.WriteString("\nSelected: " + display.SanitizeLine(selected.Title) + "\n")
		for _, line := range strings.Split(wrapText(display.SanitizeLine(selected.Detail), max(20, m.width-8)), "\n") {
			body.WriteString(line + "\n")
		}
		if !selected.Enabled {
			body.WriteString("Unavailable: this provider cannot be selected.\n")
		}
	}
	if picker.kind == agentPickerSessions && len(picker.rows) > 0 {
		body.WriteString("\nResuming a session keeps the current unsaved draft and joined items. It never sends a prompt.")
	}
	if picker.kind == agentPickerProviders {
		body.WriteString("\nUnavailable providers are shown with their specific reason and cannot be selected.")
	}
	return m.frame(title, subtitle, strings.TrimRight(body.String(), "\n"), footer)
}

func (m *Model) agentContextActions() []actionItem {
	var items []actionItem
	if _, err := m.agentSpecForSelection(); err == nil {
		items = append(items, actionItem{ID: "agent-open", Title: "Open agent session", Detail: "Focused card or task · isolated draft", Enabled: true})
	}
	if target, err := m.agentTarget(); err == nil {
		items = append(items,
			actionItem{ID: "join-prompt", Title: "Join prompt…", Detail: "Snapshot into the card's joined items", Enabled: true},
			actionItem{ID: "join-file", Title: "Join file…", Detail: "Read-only reference", Enabled: true},
			actionItem{ID: "join-remove-last", Title: "Remove last joined item", Enabled: true},
			actionItem{ID: "join-clear", Title: "Clear joined items", Enabled: true},
		)
		if m.ws.AgentState.HasRestore(target) {
			items = append(items, actionItem{ID: "restore-joins", Title: "Restore joined prompts", Detail: "From the last accepted T3 handoff", Enabled: true})
		}
		sessionCount := len(m.ws.AgentState.Sessions(target))
		sessionsDetail := "Provider-scoped history"
		if sessionCount > 0 {
			sessionsDetail = fmt.Sprintf("%d recorded conversation(s)", sessionCount)
		}
		items = append(items, actionItem{ID: "agent-sessions", Title: "Agent sessions…", Detail: sessionsDetail, Enabled: sessionCount > 0})
		if m.ws.AgentState.Draft(target) != nil {
			items = append(items,
				actionItem{ID: "agent-recover", Title: "Recover unsaved agent draft", Detail: "No provider is started", Enabled: true},
				actionItem{ID: "agent-discard", Title: "Discard unsaved agent draft…", Detail: "The source Markdown is kept", Enabled: true},
			)
		}
	}
	items = append(items, actionItem{ID: "agent-default-provider", Title: "Set default agent provider…", Detail: m.agentDefaultProvider.Title(), Enabled: true})
	return items
}

func (m *Model) runAgentAction(id string) (bool, tea.Cmd) {
	targetErr := func() error { _, err := m.agentTarget(); return err }()
	switch id {
	case "agent-new":
		m.beginNewAgentSession()
		return true, nil
	case "agent-intake":
		m.beginAgentIntake()
		return true, nil
	case "agent-open":
		if m.sessionsEnabled {
			return true, m.openHostAgentSession()
		}
		return true, m.agentOpen()
	case "join-prompt":
		if targetErr != nil {
			m.setMessage(targetErr.Error(), true)
			return true, nil
		}
		m.openAgentPromptMenu()
		return true, nil
	case "join-file":
		if targetErr != nil {
			m.setMessage(targetErr.Error(), true)
			return true, nil
		}
		m.openPrompt("agent-join-file", "Join a file", "", "Enter an existing file path. It becomes a read-only reference.")
		return true, nil
	case "join-remove-last":
		m.removeLastAgentJoin()
		return true, nil
	case "join-clear":
		m.clearAgentJoins()
		return true, nil
	case "restore-joins":
		m.restoreAgentJoins()
		return true, nil
	case "agent-recover":
		if target, err := m.agentTarget(); err == nil {
			return true, m.openRecoveredAgent(target.Key())
		}
		return true, nil
	case "agent-discard":
		if target, err := m.agentTarget(); err == nil {
			m.requestDiscardAgentDraft(target)
		}
		return true, nil
	case "agent-sessions":
		m.openAgentSessionPicker()
		return true, nil
	case "agent-default-provider":
		spec := agentSpec{}
		if resolved, err := m.agentSpecForSelection(); err == nil {
			spec = resolved
		}
		m.openAgentProviderPicker(agentProviderDefault, spec, nil, ModeNormal)
		return true, nil
	}
	return false, nil
}
