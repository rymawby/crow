package sessions

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"crow/tui/internal/agentboard"
	"crow/tui/internal/agents"
	"crow/tui/internal/display"
	"crow/tui/internal/safeio"
)

// Options configures a session host. Production uses the zero-valued
// boundaries; tests inject a deterministic starter, launcher and remote query.
type Options struct {
	Root               string
	WorkspacePath      string
	Starter            agents.Starter
	Launcher           func(provider agents.ProviderID, conversationID string, resume bool, notePath, workingFolder string, debug bool) agents.Launch
	ExecutableExists   func(string) bool
	Now                func() time.Time
	NvimExecutable     string
	NvimRemote         func(socket, expression string) (string, error)
	ConversationFinder func(cwd string, since time.Time) string
	InProcess          bool
}

type persistedSession struct {
	Key            string         `json:"key"`
	Kind           SessionKind    `json:"kind,omitempty"`
	CardKey        string         `json:"cardKey,omitempty"`
	Title          string         `json:"title,omitempty"`
	NotePath       string         `json:"notePath"`
	Intake         *Intake        `json:"intake,omitempty"`
	BoardPath      string         `json:"boardPath,omitempty"`
	ColumnKey      string         `json:"columnKey,omitempty"`
	BoardColumn    int            `json:"boardColumn,omitempty"`
	WorkingFolder  string         `json:"workingFolder,omitempty"`
	Project        string         `json:"project,omitempty"`
	Provider       string         `json:"provider,omitempty"`
	ConversationID string         `json:"conversationID,omitempty"`
	History        []Conversation `json:"history,omitempty"`
	Mode           string         `json:"mode"`
	Focus          string         `json:"focus"`
	State          string         `json:"state"` // running, interrupted, stopped
	Activity       Activity       `json:"activity"`
	ActivityAt     time.Time      `json:"activityAt,omitempty"`
	ActivityDetail string         `json:"activityDetail,omitempty"`
	StatusMessage  string         `json:"statusMessage,omitempty"`
	UpdatedAt      time.Time      `json:"updatedAt"`
	Conflict       *Conflict      `json:"conflict,omitempty"`
	EditorExitCode *int32         `json:"editorExitCode,omitempty"`
	AgentExitCode  *int32         `json:"agentExitCode,omitempty"`
	Transcript     string         `json:"transcript,omitempty"`
	AgentStartedAt time.Time      `json:"agentStartedAt,omitempty"`
}

type persistedState struct {
	Version  int                          `json:"version"`
	Sessions map[string]*persistedSession `json:"sessions"`
}

type session struct {
	mu sync.Mutex

	Key            string
	Kind           SessionKind
	CardKey        string
	Title          string
	NotePath       string
	Intake         *Intake
	BoardPath      string
	ColumnKey      string
	BoardColumn    int
	WorkingFolder  string
	Project        string
	Provider       agents.ProviderID
	ConversationID string
	History        []Conversation
	Mode           string
	Focus          string
	Interrupted    bool
	State          string

	editor     *agents.Terminal
	agent      *agents.Terminal
	editorSock string
	editorNote string
	nvimPath   string
	editorExit *int32
	agentExit  *int32

	activity       Activity
	activityAt     time.Time
	activityDetail string
	sawWorking     bool
	agentTail      []byte
	statusMessage  string

	editorCols int
	editorRows int
	agentCols  int
	agentRows  int

	// Disk revision baseline for concurrent-edit detection.
	diskRevision string
	conflict     *Conflict

	// Agent transcript log and generation for history.
	transcript       string
	agentStartedAt   time.Time
	agentGeneration  int
	agentExitSeen    bool
	editorExitSeen   bool
	editorGeneration int

	UpdatedAt time.Time
}

type Server struct {
	mu                 sync.Mutex
	opts               Options
	root               string
	sessions           map[string]*session
	shutdown           bool
	now                func() time.Time
	starter            agents.Starter
	launcher           func(provider agents.ProviderID, conversationID string, resume bool, notePath, workingFolder string, debug bool) agents.Launch
	executable         func(string) bool
	nvimRemote         func(socket, expression string) (string, error)
	conversationFinder func(cwd string, since time.Time) string
	listener           interface{ Close() error }
}

func NewServer(opts Options) *Server {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Starter == nil {
		opts.Starter = agents.PTYStarter{}
	}
	if opts.NvimExecutable == "" {
		opts.NvimExecutable = agents.NvimExecutableName
	}
	if opts.ExecutableExists == nil {
		opts.ExecutableExists = func(name string) bool {
			_, err := exec.LookPath(name)
			return err == nil
		}
	}
	if opts.ConversationFinder == nil {
		home, _ := os.UserHomeDir()
		root := strings.TrimSpace(os.Getenv("CODEX_HOME"))
		if root == "" {
			root = filepath.Join(home, ".codex")
		}
		root = filepath.Join(root, "sessions")
		opts.ConversationFinder = func(cwd string, since time.Time) string {
			found, _ := agents.NewestCodexConversation(root, since, cwd)
			return found
		}
	}
	if opts.Launcher == nil {
		opts.Launcher = defaultAgentLauncher
	}
	if opts.NvimRemote == nil {
		nvim := opts.NvimExecutable
		opts.NvimRemote = func(socket, expression string) (string, error) {
			command := exec.Command(nvim, "--server", socket, "--remote-expr", expression)
			var stdout, stderr bytes.Buffer
			command.Stdout = &stdout
			command.Stderr = &stderr
			done := make(chan error, 1)
			if err := command.Start(); err != nil {
				return "", err
			}
			go func() { done <- command.Wait() }()
			select {
			case err := <-done:
				if err != nil {
					return "", fmt.Errorf("%v: %s", err, strings.TrimSpace(stderr.String()))
				}
				return strings.TrimSpace(stdout.String()), nil
			case <-time.After(2 * time.Second):
				_ = command.Process.Kill()
				return "", errors.New("timed out querying Neovim")
			}
		}
	}
	s := &Server{
		opts: opts, root: opts.Root, sessions: map[string]*session{},
		now: opts.Now, starter: opts.Starter, launcher: opts.Launcher,
		executable: opts.ExecutableExists, nvimRemote: opts.NvimRemote,
		conversationFinder: opts.ConversationFinder,
	}
	s.loadState()
	return s
}

func (s *Server) statePath() string {
	return filepath.Join(s.root, "state.json")
}

func (s *Server) loadState() {
	data, err := os.ReadFile(s.statePath())
	if err != nil {
		return
	}
	var state persistedState
	if err := json.Unmarshal(data, &state); err != nil {
		return
	}
	for key, stored := range state.Sessions {
		if stored == nil {
			continue
		}
		sess := &session{
			Key: stored.Key, Kind: stored.Kind, CardKey: stored.CardKey, Title: stored.Title,
			NotePath: stored.NotePath, Intake: cloneIntake(stored.Intake), BoardPath: stored.BoardPath, ColumnKey: stored.ColumnKey,
			BoardColumn: stored.BoardColumn, WorkingFolder: stored.WorkingFolder,
			Project: stored.Project, Provider: agents.ProviderID(stored.Provider),
			ConversationID: stored.ConversationID, History: append([]Conversation(nil), stored.History...),
			Mode: normalizeMode(stored.Mode), Focus: normalizePane(stored.Focus),
			State: stored.State, activity: stored.Activity, activityAt: stored.ActivityAt, activityDetail: stored.ActivityDetail,
			statusMessage: stored.StatusMessage, UpdatedAt: stored.UpdatedAt,
			conflict: stored.Conflict, editorExit: stored.EditorExitCode, agentExit: stored.AgentExitCode,
			transcript: stored.Transcript, agentStartedAt: stored.AgentStartedAt,
		}
		if sess.Key == "" {
			sess.Key = key
		}
		if sess.Kind == SessionKindProvisional {
			if sess.Intake == nil {
				sess.Intake = &Intake{ProvisionalKey: sess.Key}
			}
			if sess.Intake.ProvisionalKey == "" {
				sess.Intake.ProvisionalKey = sess.Key
			}
			if sess.Intake.InitialPrompt != "" && sess.Intake.PromptState == "" {
				sess.Intake.PromptState = PromptPending
			}
			if sess.Intake.PromptState == PromptDelivering {
				// Delivery was in progress when the previous host stopped. A write
				// may have reached the provider, so never automatically replay it.
				sess.Intake.PromptState = PromptUncertain
				sess.Intake.PromptError = "the previous session host stopped while the initial prompt was being delivered; confirm delivery or explicitly retry"
			}
		}
		if sess.State == "running" {
			// The previous host did not survive; never claim live processes or
			// unsaved state, but keep saved files, history and pane state.
			sess.Interrupted = true
			sess.State = "interrupted"
			sess.activity = ActivityNeutral
			sess.activityDetail = "interrupted: the session host did not survive; saved files and history remain"
			sess.statusMessage = "The previous session host was interrupted. Start a fresh session."
		}
		s.sessions[sess.Key] = sess
	}
}

func (s *Server) persistLocked() {
	_ = s.persistLockedChecked()
}

func (s *Server) persistLockedChecked() error {
	state := persistedState{Version: 2, Sessions: map[string]*persistedSession{}}
	for key, sess := range s.sessions {
		sess.mu.Lock()
		entry := &persistedSession{
			Key: sess.Key, Kind: sess.Kind, CardKey: sess.CardKey, Title: sess.Title, NotePath: sess.NotePath,
			Intake:    cloneIntake(sess.Intake),
			BoardPath: sess.BoardPath, ColumnKey: sess.ColumnKey, BoardColumn: sess.BoardColumn,
			WorkingFolder: sess.WorkingFolder, Project: sess.Project, Provider: string(sess.Provider),
			ConversationID: sess.ConversationID, History: append([]Conversation(nil), sess.History...),
			Mode: sess.Mode, Focus: sess.Focus, State: sess.State,
			Activity: sess.activity, ActivityAt: sess.activityAt, ActivityDetail: sess.activityDetail,
			StatusMessage: sess.statusMessage, UpdatedAt: sess.UpdatedAt,
			Conflict: sess.conflict, EditorExitCode: sess.editorExit, AgentExitCode: sess.agentExit,
			Transcript: sess.transcript, AgentStartedAt: sess.agentStartedAt,
		}
		sess.mu.Unlock()
		state.Sessions[key] = entry
	}
	if err := os.MkdirAll(s.root, 0o700); err != nil {
		return fmt.Errorf("create session state directory: %w", err)
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("encode session state: %w", err)
	}
	temp, err := os.CreateTemp(s.root, ".state-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary session state: %w", err)
	}
	name := temp.Name()
	removeTemp := true
	defer func() {
		if removeTemp {
			_ = os.Remove(name)
		}
	}()
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return fmt.Errorf("protect temporary session state: %w", err)
	}
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return fmt.Errorf("write temporary session state: %w", err)
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return fmt.Errorf("sync temporary session state: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close temporary session state: %w", err)
	}
	if err := os.Rename(name, s.statePath()); err != nil {
		return fmt.Errorf("replace session state: %w", err)
	}
	removeTemp = false
	return nil
}

func (s *Server) Shutdown() {
	s.mu.Lock()
	if s.shutdown {
		s.mu.Unlock()
		return
	}
	s.shutdown = true
	listener := s.listener
	s.listener = nil
	sessions := make([]*session, 0, len(s.sessions))
	for _, sess := range s.sessions {
		sessions = append(sessions, sess)
	}
	s.mu.Unlock()
	if listener != nil {
		_ = listener.Close()
	}
	for _, sess := range sessions {
		sess.mu.Lock()
		if sess.editor != nil {
			sess.editor.Stop()
			sess.editor = nil
		}
		if sess.agent != nil {
			sess.agent.Stop()
			sess.agent = nil
		}
		removeQuiet(sess.editorSock)
		sess.State = "stopped"
		sess.Interrupted = false
		sess.mu.Unlock()
	}
	s.mu.Lock()
	s.persistLocked()
	s.mu.Unlock()
}

func (s *Server) Handle(req Request) Response {
	s.mu.Lock()
	if s.shutdown {
		s.mu.Unlock()
		return Response{Error: "the session host is shut down"}
	}
	switch req.Op {
	case "snapshot":
		resp := Response{Snapshot: s.snapshotLocked()}
		s.persistLockedIfDirty()
		s.mu.Unlock()
		return resp
	case "editor-state":
		s.mu.Unlock()
		state, err := s.queryEditorState(req.NotePath)
		if err != nil {
			return Response{Error: err.Error()}
		}
		return Response{Editor: &state}
	case "shutdown":
		s.mu.Unlock()
		s.Shutdown()
		return Response{}
	}
	resp := s.handleLocked(req)
	if resp.Snapshot.Sessions == nil {
		resp.Snapshot = s.snapshotLocked()
	}
	s.persistLocked()
	s.mu.Unlock()
	return resp
}

func (s *Server) persistLockedIfDirty() {
	// Persist lightweight session transitions observed during snapshot (exit
	// codes/activity). Always cheap enough for a small session count.
	s.persistLocked()
}

func (s *Server) ensureSessionLocked(req Request) (*session, string) {
	key := strings.TrimSpace(req.Key)
	if key == "" && strings.TrimSpace(req.NotePath) != "" {
		key = NoteKey(req.NotePath)
	}
	if key == "" {
		return nil, "a card note identity is required"
	}
	if s.sessions[key] == nil {
		if resolved, ok := s.resolveAliasKeyLocked(key); ok {
			key = resolved
		}
	}
	if sess, ok := s.sessions[key]; ok && sess != nil {
		sess.mu.Lock()
		if req.CardKey != "" {
			sess.CardKey = req.CardKey
		}
		if req.Title != "" {
			sess.Title = req.Title
		}
		if req.BoardPath != "" {
			sess.BoardPath = req.BoardPath
		}
		if req.ColumnKey != "" {
			sess.ColumnKey = req.ColumnKey
		}
		if req.BoardColumn > 0 {
			sess.BoardColumn = req.BoardColumn
		}
		sess.mu.Unlock()
		return sess, ""
	}
	notePath := strings.TrimSpace(req.NotePath)
	if notePath == "" {
		notePath = strings.TrimPrefix(key, "note:")
	}
	sess := &session{
		Key: key, CardKey: req.CardKey, Title: req.Title, NotePath: notePath,
		BoardPath: req.BoardPath, ColumnKey: req.ColumnKey, BoardColumn: req.BoardColumn,
		WorkingFolder: req.WorkingFolder, Project: req.Project,
		Provider: req.Provider, Mode: ModeEditorFull, Focus: PaneEditor,
		State: "running", activity: ActivityNeutral, UpdatedAt: s.now(),
		editorCols: 80, editorRows: 24, agentCols: 40, agentRows: 24,
	}
	s.sessions[key] = sess
	return sess, ""
}

func (s *Server) handleLocked(req Request) Response {
	switch req.Op {
	case "open-provisional-agent":
		return s.openProvisionalAgentLocked(req)
	case "associate-note":
		return s.associateNoteLocked(req)
	case "lookup-session":
		return s.lookupSessionLocked(req)
	case "reconcile-intake":
		return s.reconcileIntakeLocked(req)
	case "attach-agent":
		return s.attachAgentLocked(req)
	case "open-editor", "open-agent", "set-mode", "focus", "input", "mouse", "paste", "resize", "reset-editor",
		"reset-agent", "restart-agent-provider", "reset-both", "fresh-start", "resume-history", "resolve-conflict":
	default:
		return Response{Error: "unknown session request " + req.Op}
	}
	if req.Op == "open-editor" || req.Op == "open-agent" {
		if resp, blocked := s.rejectProvisionalNoteOpenLocked(req); blocked {
			return resp
		}
	}
	sess, errText := s.ensureSessionLocked(req)
	if errText != "" {
		return Response{Error: errText}
	}
	sess.mu.Lock()
	if sess.Interrupted && req.Op != "restart-agent-provider" {
		message := "Session interrupted: the previous host did not survive. Press r to start a fresh session; saved files and history were preserved."
		if req.Op == "fresh-start" {
			sess.Interrupted = false
			sess.State = "running"
			sess.conflict = nil
			sess.mu.Unlock()
			return s.freshStart(sess, req)
		}
		if req.Op == "open-editor" {
			sess.Mode = ModeEditorFull
			sess.Focus = PaneEditor
		} else if req.Op == "open-agent" {
			sess.Mode = ModeSplit
		}
		sess.mu.Unlock()
		return Response{Message: message}
	}
	sess.mu.Unlock()
	switch req.Op {
	case "open-editor":
		return s.openEditor(sess, req)
	case "open-agent":
		return s.openAgent(sess, req)
	case "fresh-start":
		return s.freshStart(sess, req)
	case "set-mode":
		sess.mu.Lock()
		sess.Mode = normalizeMode(req.Mode)
		if sess.Mode == ModeEditorFull {
			sess.Focus = PaneEditor
		}
		sess.UpdatedAt = s.now()
		sess.mu.Unlock()
		return Response{}
	case "focus":
		sess.mu.Lock()
		sess.Focus = normalizePane(req.Pane)
		sess.UpdatedAt = s.now()
		sess.mu.Unlock()
		return Response{}
	case "input":
		return s.input(sess, req)
	case "mouse":
		return s.mouse(sess, req)
	case "paste":
		return s.paste(sess, req)
	case "resize":
		s.resize(sess, req)
		return Response{}
	case "reset-editor":
		if err := s.startEditor(sess, true); err != nil {
			return Response{Error: err.Error()}
		}
		sess.mu.Lock()
		sess.editorExit = nil
		sess.mu.Unlock()
		return Response{Message: "Editor reset."}
	case "reset-agent":
		if err := s.resetAgent(sess); err != nil {
			return Response{Error: err.Error()}
		}
		return Response{Message: "Agent reset; the previous conversation is in history."}
	case "restart-agent-provider":
		switch req.Provider {
		case agents.ProviderPi, agents.ProviderCodex, agents.ProviderClaude, agents.ProviderOpenCode:
		default:
			return Response{Error: "Choose a supported default agent provider."}
		}
		if !s.executable(req.Provider.ExecutableName()) {
			return Response{Error: req.Provider.Title() + " CLI is not installed. The current agent is unchanged."}
		}
		if err := s.resetAgentWithProvider(sess, req.Provider); err != nil {
			return Response{Error: err.Error()}
		}
		sess.mu.Lock()
		sess.Interrupted = false
		sess.State = "running"
		sess.mu.Unlock()
		return Response{Message: "Started a new conversation with " + req.Provider.Title() + ". The previous conversation is in history."}
	case "reset-both":
		if err := s.startEditor(sess, true); err != nil {
			return Response{Error: err.Error()}
		}
		if err := s.resetAgent(sess); err != nil {
			return Response{Error: err.Error()}
		}
		sess.mu.Lock()
		sess.editorExit = nil
		sess.mu.Unlock()
		return Response{Message: "Editor and agent reset."}
	case "resume-history":
		if err := s.resumeHistory(sess, req.HistoryID); err != nil {
			return Response{Error: err.Error()}
		}
		return Response{Message: "Resumed history conversation."}
	case "resolve-conflict":
		if err := s.resolveConflict(sess, req.Resolution); err != nil {
			return Response{Error: err.Error()}
		}
		return Response{Message: "Conflict resolved."}
	}
	return Response{Error: "unsupported request"}
}

// attachAgentLocked re-attaches to an already-existing live agent session
// without creating a session or starting/restarting any editor or provider.
// It is the safe navigation boundary for active session tabs.
func (s *Server) attachAgentLocked(req Request) Response {
	key := strings.TrimSpace(req.Key)
	if key == "" {
		return Response{Error: "attach-agent requires the session key"}
	}
	// handleLocked is called while Server.Handle holds s.mu.
	sess := s.sessions[key]
	if sess == nil {
		return Response{Error: "the live agent session no longer exists; no replacement was started"}
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if sess.Interrupted {
		return Response{Error: "the agent session is interrupted; not attaching automatically"}
	}
	agentLive := false
	if sess.agent != nil {
		agentLive = sess.agent.Check(s.now()).Live()
	}
	if !agentLive {
		return Response{Error: "the agent session is no longer live; not attaching or starting a replacement"}
	}
	editorLive := false
	if sess.editor != nil {
		editorLive = sess.editor.Check(s.now()).Live()
	}
	if editorLive {
		sess.Mode = ModeSplit
	} else {
		sess.Mode = ModeAgent
		sess.Focus = PaneAgent
	}
	if sess.Focus != PaneEditor && sess.Focus != PaneAgent {
		sess.Focus = PaneAgent
	}
	sess.UpdatedAt = s.now()
	return Response{}
}

func (s *Server) freshStart(sess *session, req Request) Response {
	sess.mu.Lock()
	mode := sess.Mode
	focus := sess.Focus
	provisionalOnly := sess.Kind == SessionKindProvisional && strings.TrimSpace(sess.NotePath) == ""
	hasAgent := sess.Provider != "" || sess.agent != nil || sess.ConversationID != ""
	sess.mu.Unlock()
	if provisionalOnly {
		sess.mu.Lock()
		sess.Interrupted = false
		sess.State = "running"
		sess.Mode = ModeAgent
		sess.Focus = PaneAgent
		sess.UpdatedAt = s.now()
		sess.mu.Unlock()
		if hasAgent {
			if err := s.resetAgent(sess); err != nil {
				return Response{Error: err.Error()}
			}
		} else if err := s.startAgent(sess, false); err != nil {
			return Response{Error: err.Error()}
		}
		return Response{Message: "Started a fresh session."}
	}
	if err := s.startEditor(sess, true); err != nil {
		return Response{Error: err.Error()}
	}
	if hasAgent {
		// A fresh start after an interrupted host records the previous provider
		// conversation in history before starting a new one.
		if err := s.resetAgent(sess); err != nil {
			return Response{Error: err.Error()}
		}
	}
	sess.mu.Lock()
	sess.Mode = normalizeMode(mode)
	sess.Focus = normalizePane(focus)
	sess.State = "running"
	sess.UpdatedAt = s.now()
	sess.mu.Unlock()
	return Response{Message: "Started a fresh session."}
}

func (s *Server) openEditor(sess *session, req Request) Response {
	sess.mu.Lock()
	if req.Title != "" {
		sess.Title = req.Title
	}
	if req.NotePath != "" {
		sess.NotePath = req.NotePath
	}
	sess.Mode = ModeEditorFull
	sess.Focus = PaneEditor
	sess.UpdatedAt = s.now()
	live := sess.editor != nil && sess.editor.State().Live()
	sess.mu.Unlock()
	if !live {
		if err := s.startEditor(sess, false); err != nil {
			return Response{Error: err.Error()}
		}
	}
	return Response{}
}

func (s *Server) openAgent(sess *session, req Request) Response {
	working := strings.TrimSpace(req.WorkingFolder)
	if working == "" {
		working = filepath.Dir(req.NotePath)
	}
	info, err := os.Stat(working)
	if err != nil || !info.IsDir() {
		return Response{Error: "the agent working folder is missing or unavailable: " + working}
	}
	sess.mu.Lock()
	provider := sess.Provider
	if provider == "" {
		provider = req.Provider
	}
	if provider == "" {
		provider = agents.ProviderPi
	}
	agentLive := sess.agent != nil && sess.agent.State().Live()
	if !agentLive && !s.executable(provider.ExecutableName()) {
		sess.mu.Unlock()
		return Response{Error: provider.Title() + " CLI is not installed."}
	}
	if req.Title != "" {
		sess.Title = req.Title
	}
	if req.NotePath != "" {
		sess.NotePath = req.NotePath
	}
	sess.WorkingFolder = working
	sess.Project = req.Project
	sess.Provider = provider
	editorLive := sess.editor != nil && sess.editor.State().Live()
	if !(editorLive && agentLive) {
		// A new split starts on the agent pane; reattaching an existing split
		// restores the pane the user last focused.
		sess.Focus = PaneAgent
	}
	sess.Mode = ModeSplit
	sess.UpdatedAt = s.now()
	sess.mu.Unlock()
	if !editorLive {
		if err := s.startEditor(sess, false); err != nil {
			return Response{Error: err.Error()}
		}
	}
	if !agentLive {
		if err := s.startAgent(sess, false); err != nil {
			return Response{Error: err.Error()}
		}
	}
	return Response{}
}

func (s *Server) input(sess *session, req Request) Response {
	focus, terminal := s.paneTerminal(sess, req.Pane)
	if terminal == nil || !terminal.State().Live() {
		return Response{Error: focus + " is not running"}
	}
	if _, err := terminal.Write(req.Data); err != nil {
		return Response{Error: err.Error()}
	}
	return Response{}
}

func (s *Server) paneTerminal(sess *session, requestedPane string) (string, *agents.Terminal) {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	focus := sess.Focus
	if requestedPane != "" {
		focus = normalizePane(requestedPane)
	}
	if focus == PaneEditor {
		return PaneEditor, sess.editor
	}
	return PaneAgent, sess.agent
}

func (s *Server) paste(sess *session, req Request) Response {
	focus, terminal := s.paneTerminal(sess, req.Pane)
	if terminal == nil || !terminal.State().Live() {
		return Response{Error: focus + " is not running"}
	}
	if err := terminal.SendPaste(string(req.Data)); err != nil {
		return Response{Error: err.Error()}
	}
	return Response{}
}

func (s *Server) mouse(sess *session, req Request) Response {
	if req.Mouse == nil {
		return Response{Error: "mouse input is required"}
	}
	if req.Mouse.X < 0 || req.Mouse.Y < 0 {
		return Response{Error: "mouse coordinates must be non-negative"}
	}
	event, err := mouseEvent(*req.Mouse)
	if err != nil {
		return Response{Error: err.Error()}
	}
	focus, terminal := s.paneTerminal(sess, req.Pane)
	if terminal == nil || !terminal.State().Live() {
		return Response{Error: focus + " is not running"}
	}
	if err := terminal.SendMouse(event); err != nil {
		return Response{Error: err.Error()}
	}
	return Response{}
}

func mouseEvent(input MouseInput) (uv.MouseEvent, error) {
	button, err := parseMouseButton(input.Button)
	if err != nil {
		return nil, err
	}
	var mod uv.KeyMod
	for _, name := range input.Mods {
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "shift":
			mod |= uv.ModShift
		case "alt", "meta":
			mod |= uv.ModAlt
		case "ctrl", "control":
			mod |= uv.ModCtrl
		default:
			return nil, fmt.Errorf("unknown mouse modifier %q", name)
		}
	}
	mouse := uv.Mouse{X: input.X, Y: input.Y, Button: button, Mod: mod}
	switch strings.ToLower(strings.TrimSpace(input.Action)) {
	case "press":
		return uv.MouseClickEvent(mouse), nil
	case "release":
		return uv.MouseReleaseEvent(mouse), nil
	case "motion":
		return uv.MouseMotionEvent(mouse), nil
	case "wheel":
		return uv.MouseWheelEvent(mouse), nil
	default:
		return nil, fmt.Errorf("unknown mouse action %q", input.Action)
	}
}

func parseMouseButton(name string) (uv.MouseButton, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "none":
		return uv.MouseNone, nil
	case "left":
		return uv.MouseLeft, nil
	case "middle":
		return uv.MouseMiddle, nil
	case "right":
		return uv.MouseRight, nil
	case "wheel-up":
		return uv.MouseWheelUp, nil
	case "wheel-down":
		return uv.MouseWheelDown, nil
	case "wheel-left":
		return uv.MouseWheelLeft, nil
	case "wheel-right":
		return uv.MouseWheelRight, nil
	case "backward":
		return uv.MouseBackward, nil
	case "forward":
		return uv.MouseForward, nil
	case "button10":
		return uv.MouseButton10, nil
	case "button11":
		return uv.MouseButton11, nil
	default:
		return uv.MouseNone, fmt.Errorf("unknown mouse button %q", name)
	}
}

func (s *Server) resize(sess *session, req Request) {
	sess.mu.Lock()
	if req.EditorCols > 0 {
		sess.editorCols = req.EditorCols
	}
	if req.EditorRows > 0 {
		sess.editorRows = req.EditorRows
	}
	if req.AgentCols > 0 {
		sess.agentCols = req.AgentCols
	}
	if req.AgentRows > 0 {
		sess.agentRows = req.AgentRows
	}
	editor, agent := sess.editor, sess.agent
	ec, er, ac, ar := sess.editorCols, sess.editorRows, sess.agentCols, sess.agentRows
	sess.mu.Unlock()
	if editor != nil {
		_ = editor.Resize(ec, er)
	}
	if agent != nil {
		_ = agent.Resize(ac, ar)
	}
}

func (s *Server) startEditor(sess *session, reset bool) error {
	sess.mu.Lock()
	notePath := sess.NotePath
	if sess.editor != nil {
		sess.editor.Stop()
		sess.editor = nil
	}
	if sess.editorSock != "" {
		removeQuiet(sess.editorSock)
	}
	sess.editorGeneration++
	generation := sess.editorGeneration
	edCols, edRows := sess.editorCols, sess.editorRows
	sess.mu.Unlock()
	if !s.executable(s.opts.NvimExecutable) {
		return errors.New("Neovim is not installed. Install nvim to edit cards in Neovim.")
	}
	info, err := os.Stat(notePath)
	if err != nil || info.IsDir() {
		return fmt.Errorf("the card note is missing or inaccessible: %s", notePath)
	}
	sock := s.nvimSocketPath(sess.Key, generation)
	removeQuiet(sock)
	launch := agents.Launch{
		Executable: s.opts.NvimExecutable,
		Args:       []string{"--listen", sock, notePath},
		Dir:        filepath.Dir(notePath),
		Env:        append([]string{}, os.Environ()...),
		Columns:    edCols, Rows: edRows,
	}
	terminal := agents.NewTerminal(agents.TerminalOptions{
		Starter: s.starter, Width: edCols, Height: edRows, Now: s.now, ReadyImmediately: true,
	})
	if err := terminal.Start(launch); err != nil {
		return fmt.Errorf("Neovim could not start: %w", err)
	}
	revision := ""
	if snapshot, readErr := safeio.Read(notePath); readErr == nil {
		revision = snapshot.Revision.String()
	}
	sess.mu.Lock()
	sess.editor = terminal
	sess.editorSock = sock
	sess.editorExit = nil
	sess.editorExitSeen = false
	sess.editorNote = "Neovim edits " + filepath.Base(notePath) + " directly. ctrl+b returns to the board without quitting it."
	sess.statusMessage = sess.editorNote
	if revision != "" && (sess.conflict == nil) {
		sess.diskRevision = revision
	}
	sess.UpdatedAt = s.now()
	sess.mu.Unlock()
	return nil
}

func (s *Server) startAgent(sess *session, resume bool) error {
	sess.mu.Lock()
	provider := sess.Provider
	if provider == "" {
		provider = agents.ProviderPi
	}
	notePath := sess.NotePath
	kind := sess.Kind
	boardPath := sess.BoardPath
	cardKey := sess.CardKey
	columnKey := sess.ColumnKey
	boardColumn := sess.BoardColumn
	working := sess.WorkingFolder
	if working == "" && notePath != "" {
		working = filepath.Dir(notePath)
	}
	conversationID := sess.ConversationID
	if !resume || conversationID == "" {
		if provider == agents.ProviderPi {
			conversationID = "crow-" + randomID()
		} else if provider == agents.ProviderOpenCode {
			conversationID = "ses_" + randomID()
		} else {
			conversationID = ""
		}
		sess.ConversationID = conversationID
	}
	if sess.agent != nil {
		sess.agent.Stop()
		sess.agent = nil
	}
	sess.agentGeneration++
	generation := sess.agentGeneration
	agCols, agRows := sess.agentCols, sess.agentRows
	transcript := filepath.Join(s.root, "transcripts", shortHash(sess.Key)+fmt.Sprintf("-agent-%d-%d.log", generation, s.now().UnixNano()))
	sess.transcript = transcript
	sess.agentStartedAt = s.now()
	sess.activityAt = sess.agentStartedAt
	sess.agentExitSeen = false
	sess.sawWorking = false
	sess.activity = ActivityNeutral
	sess.activityDetail = "session active · activity unknown"
	sess.agentExit = nil
	sess.Provider = provider
	sess.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(transcript), 0o700); err != nil {
		return err
	}
	logFile, err := os.OpenFile(transcript, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("the agent transcript could not be opened: %w", err)
	}
	sess.mu.Lock()
	if sess.agentGeneration != generation {
		sess.mu.Unlock()
		_ = logFile.Close()
		return nil
	}
	sess.mu.Unlock()
	launch := s.launcher(provider, conversationID, resume, notePath, working, false)
	launch.Columns, launch.Rows = agCols, agRows
	launch.Dir = working
	if len(launch.Env) == 0 {
		launch.Env = append([]string{}, os.Environ()...)
	}
	launch.Env = append(launch.Env,
		"CROW_CARD_NOTE="+notePath,
		"CROW_CARD_KEY="+cardKey,
		"CROW_SESSION_KEY="+sess.Key,
		"CROW_SESSION_ROOT="+s.root,
		"CROW_WORKSPACE_PATH="+s.opts.WorkspacePath,
		"CROW_AGENT_SKILL=crow-board",
	)
	if boardPath != "" {
		launch.Env = append(launch.Env, "CROW_BOARD_PATH="+boardPath)
	}
	if columnKey != "" {
		launch.Env = append(launch.Env, "CROW_COLUMN_KEY="+columnKey)
	}
	if boardColumn > 0 {
		launch.Env = append(launch.Env, fmt.Sprintf("CROW_BOARD_COLUMN=%d", boardColumn))
	}
	provisionalUnassociated := kind == SessionKindProvisional && strings.TrimSpace(notePath) == ""
	if provisionalUnassociated {
		launch.Env = append(launch.Env, "CROW_SESSION_PROVISIONAL=1")
	}
	if executable, executableErr := os.Executable(); executableErr == nil {
		launch.Env = append(launch.Env, "CROW_CLI_PATH="+executable)
	}
	context := agentboard.LaunchContext{
		NotePath: notePath, BoardPath: boardPath, CardKey: cardKey, ColumnKey: columnKey,
		BoardColumn: boardColumn, SessionKey: sess.Key, WorkspacePath: s.opts.WorkspacePath,
	}
	contextPrompt := agentboard.LaunchPrompt(context)
	if provisionalUnassociated {
		contextPrompt = agentboard.ProvisionalLaunchPrompt(context)
	}
	if provider == agents.ProviderOpenCode {
		launch.Args = append(launch.Args, "--prompt", contextPrompt)
	} else {
		launch.Args = append(launch.Args, contextPrompt)
	}
	onChunk := func(chunk []byte) {
		sess.mu.Lock()
		if sess.agentGeneration != generation {
			sess.mu.Unlock()
			return
		}
		_, _ = logFile.Write(chunk)
		s.observeAgentChunkLocked(sess, chunk)
		sess.mu.Unlock()
	}
	terminal := agents.NewTerminal(agents.TerminalOptions{
		Starter: &capturingStarter{inner: s.starter, onChunk: onChunk},
		Width:   agCols, Height: agRows, Now: s.now,
	})
	if err := terminal.Start(launch); err != nil {
		_ = logFile.Close()
		sess.mu.Lock()
		sess.activity = ActivityError
		sess.activityDetail = "agent could not start: " + err.Error()
		sess.statusMessage = sess.activityDetail
		sess.UpdatedAt = s.now()
		sess.activityAt = sess.UpdatedAt
		sess.mu.Unlock()
		return fmt.Errorf("the agent could not start: %w", err)
	}
	sess.mu.Lock()
	sess.agent = terminal
	sess.statusMessage = "Agent running in " + working + ". ctrl+g switches panes."
	sess.UpdatedAt = s.now()
	shouldDeliver := sess.Kind == SessionKindProvisional && sess.Intake != nil && sess.Intake.PromptState == PromptPending
	deliveryKey := sess.Key
	sess.mu.Unlock()
	if shouldDeliver {
		s.scheduleIntakeDelivery(deliveryKey, generation)
	}
	return nil
}

var oscStatePattern = regexp.MustCompile(`\x1b\]7501;state=(working|idle|blocked|clear|waiting|error)(?:[:;][^\x07\x1b\r\n]*)?(?:\x07|\x1b\\)`)

func (s *Server) observeAgentChunkLocked(sess *session, chunk []byte) {
	// Replay the tail to capture reports split across reads, and process
	// multiple reports in order so a coalesced working/idle pair still settles.
	priorLength := len(sess.agentTail)
	sess.agentTail = append(sess.agentTail, chunk...)
	combined := sess.agentTail
	indexes := oscStatePattern.FindAllSubmatchIndex(combined, -1)
	for _, index := range indexes {
		if index[1] > priorLength {
			s.applyAgentActivityLocked(sess, string(combined[index[2]:index[3]]))
		}
	}
	if len(sess.agentTail) > 4096 {
		sess.agentTail = append([]byte(nil), sess.agentTail[len(sess.agentTail)-4096:]...)
	}
}

func (s *Server) applyAgentActivityLocked(sess *session, state string) {
	switch state {
	case "working":
		sess.sawWorking = true
		sess.activity = ActivityWorking
		sess.activityDetail = "working"
	case "idle":
		if sess.sawWorking {
			sess.activity = ActivityCompleted
			sess.activityDetail = "completed"
			sess.sawWorking = false
		} else if sess.activity != ActivityCompleted {
			sess.activity = ActivityWaiting
			sess.activityDetail = "waiting for input"
		} else {
			return // A repeated idle report does not represent a new completion.
		}
	case "blocked", "waiting", "clear":
		sess.activity = ActivityWaiting
		sess.activityDetail = "waiting for input"
		sess.sawWorking = false
	case "error":
		sess.activity = ActivityError
		sess.activityDetail = "error"
		sess.sawWorking = false
	}
	sess.UpdatedAt = s.now()
	sess.activityAt = sess.UpdatedAt
}

func (s *Server) resetAgent(sess *session) error {
	return s.resetAgentWithProvider(sess, "")
}

func (s *Server) resetAgentWithProvider(sess *session, nextProvider agents.ProviderID) error {
	sess.mu.Lock()
	if sess.agent != nil {
		// Capture a discoverable Codex conversation id before stopping.
		if sess.Provider == agents.ProviderCodex && sess.ConversationID == "" {
			if found := s.conversationFinder(sess.WorkingFolder, sess.agentStartedAt); found != "" {
				sess.ConversationID = found
			}
		}
		sess.agent.Stop()
		sess.agent = nil
	}
	provider := sess.Provider
	if provider == "" {
		provider = agents.ProviderPi
	}
	conversationID := sess.ConversationID
	restorable := conversationID != ""
	note := "transcript only; no resumable conversation id was captured"
	if restorable {
		note = "resumes conversation " + conversationID
	}
	if provider == agents.ProviderPi {
		restorable = false
		note = "transcript only; Pi session persistence was not verified; use Pi session selection"
	}
	if provider == agents.ProviderOpenCode && conversationID == "" {
		restorable = false
		note = "transcript only; no OpenCode session id was captured"
	}
	entry := Conversation{
		ID: randomID(), Provider: string(provider), ConversationID: conversationID,
		StartedAt: sess.agentStartedAt, EndedAt: s.now(), TranscriptPath: sess.transcript,
		Restorable: restorable, Note: note,
	}
	sess.History = append(sess.History, entry)
	sess.ConversationID = ""
	if nextProvider != "" {
		sess.Provider = nextProvider
	}
	sess.mu.Unlock()
	return s.startAgent(sess, false)
}

func (s *Server) resumeHistory(sess *session, historyID string) error {
	sess.mu.Lock()
	var selected *Conversation
	for index := range sess.History {
		if sess.History[index].ID == historyID {
			copy := sess.History[index]
			selected = &copy
			break
		}
	}
	if selected == nil {
		sess.mu.Unlock()
		return errors.New("that conversation is not in this card's history")
	}
	if !selected.Restorable || selected.ConversationID == "" {
		sess.mu.Unlock()
		return errors.New("this conversation has a transcript only; it cannot be resumed because its provider conversation id was not captured")
	}
	if !s.executable(agents.ProviderID(selected.Provider).ExecutableName()) {
		provider := agents.ProviderID(selected.Provider)
		sess.mu.Unlock()
		return errors.New(provider.Title() + " CLI is not installed.")
	}
	if sess.agent != nil {
		sess.agent.Stop()
		sess.agent = nil
	}
	sess.Provider = agents.ProviderID(selected.Provider)
	sess.ConversationID = selected.ConversationID
	sess.mu.Unlock()
	return s.startAgent(sess, true)
}

func (s *Server) resolveConflict(sess *session, resolution string) error {
	sess.mu.Lock()
	conflict := sess.conflict
	if conflict == nil {
		sess.mu.Unlock()
		return errors.New("there is no conflict to resolve")
	}
	notePath := sess.NotePath
	sess.mu.Unlock()
	switch resolution {
	case "keep-disk":
		s.reloadEditor(sess, notePath)
	case "keep-editor":
		snapshot, err := safeio.Read(notePath)
		if err != nil {
			return err
		}
		if snapshot.Revision.String() != conflict.DiskRevision {
			return errors.New("the disk file changed again; both versions were kept")
		}
		if _, err := safeio.Save(notePath, conflict.LocalText, snapshot.Revision); err != nil {
			return err
		}
		if revision, err := fileRevision(notePath); err == nil {
			sess.mu.Lock()
			sess.diskRevision = revision
			sess.mu.Unlock()
		}
		s.reloadEditor(sess, notePath)
	case "keep-both":
		localCopy := filepath.Join(filepath.Dir(notePath), conflictCopyName(notePath, "conflict"))
		if err := os.WriteFile(localCopy, []byte(conflict.LocalText), 0o600); err != nil {
			return fmt.Errorf("the local conflict copy could not be saved: %w", err)
		}
		s.reloadEditor(sess, notePath)
	default:
		return errors.New("unknown conflict resolution")
	}
	sess.mu.Lock()
	sess.conflict = nil
	sess.UpdatedAt = s.now()
	sess.mu.Unlock()
	return nil
}

func conflictCopyName(notePath, suffix string) string {
	ext := filepath.Ext(notePath)
	base := strings.TrimSuffix(filepath.Base(notePath), ext)
	return base + " (" + suffix + " " + time.Now().Format("20060102-150405") + ")" + ext
}

func (s *Server) reloadEditor(sess *session, notePath string) {
	sess.mu.Lock()
	editor := sess.editor
	sess.mu.Unlock()
	if editor != nil && editor.State().Live() {
		_, _ = editor.Write([]byte("\x1b:edit!\r"))
	}
	if revision, err := fileRevision(notePath); err == nil {
		sess.mu.Lock()
		sess.diskRevision = revision
		sess.mu.Unlock()
	}
}

func (s *Server) snapshotLocked() Snapshot {
	snap := Snapshot{}
	keys := make([]string, 0, len(s.sessions))
	for key := range s.sessions {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	now := s.now()
	for _, key := range keys {
		sess := s.sessions[key]
		if sess == nil {
			continue
		}
		view := s.viewLocked(sess, now)
		snap.Sessions = append(snap.Sessions, view)
	}
	return snap
}

func (s *Server) viewLocked(sess *session, now time.Time) SessionView {
	// Examine disk changes for conflicts before holding the session lock.
	sess.mu.Lock()
	hasConflict := sess.conflict != nil
	sess.mu.Unlock()
	if !hasConflict && sess.NotePath != "" {
		s.detectConflict(sess, now)
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	view := SessionView{
		Key: sess.Key, Kind: sess.Kind, CardKey: sess.CardKey, Title: sess.Title, NotePath: sess.NotePath,
		BoardPath: sess.BoardPath, ColumnKey: sess.ColumnKey, BoardColumn: sess.BoardColumn,
		WorkingFolder: sess.WorkingFolder, Project: sess.Project, Intake: cloneIntake(sess.Intake),
		Provider: string(sess.Provider), ConversationID: sess.ConversationID,
		History: append([]Conversation(nil), sess.History...),
		Mode:    normalizeMode(sess.Mode), Focus: normalizePane(sess.Focus),
		Interrupted: sess.Interrupted, Activity: sess.activity,
		ActivityDetail: sess.activityDetail, StatusMessage: sess.statusMessage,
		Conflict: cloneConflict(sess.conflict), UpdatedAt: sess.UpdatedAt,
	}
	if sess.interruptedSession() {
		view.ActivityDetail = "interrupted"
	}
	if sess.editor != nil {
		state := sess.editor.Check(now)
		view.EditorLive = state.Live()
		if state.Kind == agents.ProcessExited || state.Kind == agents.ProcessFailed {
			if state.ExitCode != nil && sess.editorExit == nil {
				code := *state.ExitCode
				sess.editorExit = &code
			}
			view.EditorLive = false
		}
		if sess.editorExit != nil {
			code := *sess.editorExit
			view.EditorExitCode = &code
		}
		if view.EditorLive {
			_ = sess.editor.Resize(sess.editorCols, sess.editorRows)
			plain := strings.TrimRight(sess.editor.Render(), "\n")
			view.EditorLines = strings.Split(plain, "\n")
			cursor := sess.editor.CursorState()
			view.EditorCursor = Cursor{
				Col: cursor.Col, Row: cursor.Row, Hidden: cursor.Hidden, OK: cursor.OK,
				Shape: cursor.Shape, Blink: cursor.Blink,
			}
			view.EditorMouse = sess.editor.MouseEnabled()
		}
	}
	if sess.agent != nil {
		state := sess.agent.Check(now)
		view.AgentLive = state.Live()
		if state.Kind == agents.ProcessExited || state.Kind == agents.ProcessFailed {
			if state.ExitCode != nil && sess.agentExit == nil {
				code := *state.ExitCode
				sess.agentExit = &code
				if code != 0 {
					sess.activity = ActivityError
					sess.activityDetail = fmt.Sprintf("provider exited with code %d", code)
					sess.activityAt = sess.agent.ExitedAt()
				} else if sess.activity != ActivityCompleted && sess.activity != ActivityError {
					sess.activity = ActivityCompleted
					sess.activityDetail = "provider exited cleanly"
					sess.activityAt = sess.agent.ExitedAt()
				}
			} else if state.Kind == agents.ProcessFailed && sess.activity != ActivityError {
				sess.agentExit = nil
				sess.activity = ActivityError
				sess.activityDetail = state.Reason
				sess.activityAt = now
			}
			view.AgentLive = false
		}
		if sess.agentExit != nil {
			code := *sess.agentExit
			view.AgentExitCode = &code
		}
		if view.AgentLive {
			_ = sess.agent.Resize(sess.agentCols, sess.agentRows)
			plain := strings.TrimRight(sess.agent.Render(), "\n")
			view.AgentLines = strings.Split(plain, "\n")
			cursor := sess.agent.CursorState()
			view.AgentCursor = Cursor{
				Col: cursor.Col, Row: cursor.Row, Hidden: cursor.Hidden, OK: cursor.OK,
				Shape: cursor.Shape, Blink: cursor.Blink,
			}
			view.AgentMouse = sess.agent.MouseEnabled()
		}
	}
	view.Conflict = cloneConflict(sess.conflict)
	view.Activity = sess.activity
	view.ActivityAt = sess.activityAt
	view.ActivityDetail = sess.activityDetail
	view.StatusMessage = sess.statusMessage
	return view
}

func cloneConflict(conflict *Conflict) *Conflict {
	if conflict == nil {
		return nil
	}
	copy := *conflict
	return &copy
}

func (s *Server) queryEditorState(notePath string) (NoteEditorState, error) {
	target := strings.TrimSpace(notePath)
	if target == "" {
		return NoteEditorState{}, errors.New("a note path is required to inspect its Neovim buffer")
	}
	targetKey := NoteKey(target)
	s.mu.Lock()
	sess := s.sessions[targetKey]
	if sess == nil {
		for _, candidate := range s.sessions {
			if candidate != nil && candidate.NotePath != "" && NoteKey(candidate.NotePath) == targetKey {
				sess = candidate
				break
			}
		}
	}
	s.mu.Unlock()
	if sess == nil {
		return NoteEditorState{}, nil
	}
	sess.mu.Lock()
	editor := sess.editor
	sock := sess.editorSock
	conflict := sess.conflict
	interrupted := sess.Interrupted
	sess.mu.Unlock()
	state := NoteEditorState{Found: true}
	if conflict != nil {
		state.Conflict = true
		state.Modified = true
	}
	if interrupted || editor == nil || !editor.State().Live() {
		return state, nil
	}
	state.Live = true
	if sock == "" {
		return state, errors.New("the Neovim buffer state could not be verified: the editor has no listen socket")
	}
	raw, err := s.retryRemoteQuery(editor, sock, nvimModifiedExpression(target))
	if err != nil {
		return state, fmt.Errorf("the Neovim buffer state could not be verified: %w", err)
	}
	switch strings.TrimSpace(raw) {
	case "1", "true":
		state.Modified = true
	case "0", "false":
	default:
		return state, fmt.Errorf("the Neovim buffer state was invalid: %q", strings.TrimSpace(raw))
	}
	return state, nil
}

func nvimModifiedExpression(notePath string) string {
	pathLiteral := "'" + strings.ReplaceAll(notePath, "'", "''") + "'"
	filter := "v:val.changed && !empty(v:val.name) && resolve(v:val.name) ==# resolve(" + pathLiteral + ")"
	filterLiteral := "'" + strings.ReplaceAll(filter, "'", "''") + "'"
	return "empty(filter(getbufinfo(), " + filterLiteral + ")) ? '0' : '1'"
}

func (s *Server) detectConflict(sess *session, now time.Time) {
	sess.mu.Lock()
	notePath := sess.NotePath
	baseline := sess.diskRevision
	editor := sess.editor
	editorSock := sess.editorSock
	sess.mu.Unlock()
	if notePath == "" {
		return
	}
	snapshot, err := safeio.Read(notePath)
	if err != nil {
		return
	}
	revision := snapshot.Revision.String()
	if revision == baseline {
		return
	}
	if editor == nil || !editor.State().Live() || editorSock == "" {
		sess.mu.Lock()
		sess.diskRevision = revision
		sess.mu.Unlock()
		return
	}
	modifiedRaw, queryErr := s.retryRemoteQuery(editor, editorSock, "&modified")
	if queryErr != nil {
		if !editor.State().Live() {
			// Neovim saved and exited; the disk revision is the new baseline.
			sess.mu.Lock()
			sess.diskRevision = revision
			sess.mu.Unlock()
			return
		}
		// Cannot verify the editor buffer; treat as conflict rather than
		// overwriting either version without proof.
		local := snapshot.Text
		s.createConflict(sess, notePath, snapshot, local, revision, now, queryErr.Error())
		return
	}
	localText, bufferErr := s.retryBufferQuery(editor, editorSock)
	if bufferErr != nil {
		if !editor.State().Live() {
			sess.mu.Lock()
			sess.diskRevision = revision
			sess.mu.Unlock()
			return
		}
		s.createConflict(sess, notePath, snapshot, localText, revision, now, "")
		return
	}
	// A matching buffer means this change is Neovim's own save.
	if strings.TrimRight(normalizeEndings(localText), "\n") == strings.TrimRight(normalizeEndings(snapshot.Text), "\n") {
		sess.mu.Lock()
		sess.diskRevision = revision
		sess.mu.Unlock()
		return
	}
	modified := strings.TrimSpace(modifiedRaw) == "1" || strings.TrimSpace(modifiedRaw) == "true"
	if !modified {
		// External edit while the editor buffer is clean: advance baseline and
		// tell Neovim to check/reload the file.
		if editor != nil && editor.State().Live() {
			_, _ = editor.Write([]byte("\x1b:checktime\r"))
		}
		sess.mu.Lock()
		sess.diskRevision = revision
		sess.mu.Unlock()
		return
	}
	s.createConflict(sess, notePath, snapshot, localText, revision, now, "")
}

func (s *Server) retryRemoteQuery(editor *agents.Terminal, socket, expression string) (string, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		value, err := s.nvimRemote(socket, expression)
		if err == nil {
			return value, nil
		}
		lastErr = err
		if editor != nil && !editor.State().Live() {
			break
		}
		time.Sleep(35 * time.Millisecond)
	}
	return "", lastErr
}

func (s *Server) retryBufferQuery(editor *agents.Terminal, socket string) (string, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		value, err := s.queryBuffer(socket)
		if err == nil {
			return value, nil
		}
		lastErr = err
		if editor != nil && !editor.State().Live() {
			break
		}
		time.Sleep(35 * time.Millisecond)
	}
	return "", lastErr
}

func (s *Server) queryBuffer(socket string) (string, error) {
	expr := `join(getline(1, '$'), "\n")`
	value, err := s.nvimRemote(socket, expr)
	if err != nil {
		return "", err
	}
	value = strings.TrimSuffix(value, "\r")
	if !strings.HasSuffix(value, "\n") {
		value += "\n"
	}
	return value, nil
}

func (s *Server) createConflict(sess *session, notePath string, snapshot safeio.Snapshot, localText, revision string, now time.Time, queryError string) {
	dir := filepath.Join(s.root, "conflicts")
	_ = os.MkdirAll(dir, 0o700)
	base := shortHash(sess.Key) + "-" + now.Format("20060102-150405")
	diskPath := filepath.Join(dir, base+"-disk.md")
	localPath := filepath.Join(dir, base+"-local.md")
	_ = os.WriteFile(diskPath, []byte(snapshot.Text), 0o600)
	if localText == "" {
		localText = snapshot.Text
	}
	_ = os.WriteFile(localPath, []byte(localText), 0o600)
	sess.mu.Lock()
	sess.conflict = &Conflict{
		Path: notePath, DiskRevision: revision, DiskText: snapshot.Text, LocalText: localText,
		DiskSnapshotPath: diskPath, LocalSnapshotPath: localPath, DetectedAt: now, QueryError: queryError,
	}
	sess.statusMessage = "Conflict: the note changed on disk while Neovim has unsaved edits. Both versions were preserved; choose keep editor (1), keep disk (2), or keep both (3)."
	sess.activityDetail = "conflict waiting for resolution"
	sess.UpdatedAt = now
	sess.mu.Unlock()
}

func (s *Server) nvimSocketPath(key string, generation int) string {
	dir := os.TempDir()
	return filepath.Join(dir, "crow-nvim-"+shortHash(fmt.Sprintf("%s\x00%s\x00%d", s.root, key, generation))+".sock")
}

func (sess *session) interruptedSession() bool {
	return sess.Interrupted
}

func fileRevision(path string) (string, error) {
	snapshot, err := safeio.Read(path)
	if err != nil {
		return "", err
	}
	return snapshot.Revision.String(), nil
}

func normalizeEndings(value string) string {
	value = strings.ReplaceAll(value, "\r\n", "\n")
	return strings.ReplaceAll(value, "\r", "\n")
}

func removeQuiet(path string) {
	if path != "" {
		_ = os.Remove(path)
	}
}

func randomID() string {
	data := make([]byte, 16)
	if file, err := os.Open("/dev/urandom"); err == nil {
		_, _ = file.Read(data)
		_ = file.Close()
	}
	sum := sha256.Sum256(append(data, []byte(fmt.Sprintf("%d", time.Now().UnixNano()))...))
	return hex.EncodeToString(sum[:12])
}

// capturingStarter wraps a starter's process so host read loops can observe raw
// output for activity signals and transcript history without changing the
// terminal emulator contract.
type capturingStarter struct {
	inner   agents.Starter
	onChunk func([]byte)
}

func (c *capturingStarter) Start(launch agents.Launch) (agents.Process, error) {
	process, err := c.inner.Start(launch)
	if err != nil {
		return nil, err
	}
	return &observingProcess{Process: process, onChunk: c.onChunk}, nil
}

type observingProcess struct {
	agents.Process
	onChunk func([]byte)
}

func (p *observingProcess) Read(buffer []byte) (int, error) {
	count, err := p.Process.Read(buffer)
	if count > 0 && p.onChunk != nil {
		chunk := make([]byte, count)
		copy(chunk, buffer[:count])
		p.onChunk(chunk)
	}
	return count, err
}

// display-safe trim helper used by clients of Host.
func SanitizeLines(lines []string) []string {
	result := make([]string, len(lines))
	for index, line := range lines {
		result[index] = display.SanitizeLine(line)
	}
	return result
}
