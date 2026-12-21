package sessions

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"crow/tui/internal/agents"
)

const (
	opOpenProvisional = "open-provisional-agent"
	opAssociateNote   = "associate-note"
	opLookupSession   = "lookup-session"
	opReconcileIntake = "reconcile-intake"

	resolutionConfirmDelivered = "confirm-delivered"
	resolutionRetryPrompt      = "retry-prompt"
)

func (s *Server) resolveSessionByKeyLocked(key string) (*session, string) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, ""
	}
	if sess := s.sessions[key]; sess != nil {
		return sess, ""
	}
	keys := make([]string, 0, len(s.sessions))
	for candidateKey := range s.sessions {
		keys = append(keys, candidateKey)
	}
	sort.Strings(keys)
	var matches []*session
	for _, candidateKey := range keys {
		candidate := s.sessions[candidateKey]
		if candidate == nil {
			continue
		}
		candidate.mu.Lock()
		match := candidate.Kind == SessionKindProvisional && candidate.Intake != nil &&
			candidate.Intake.ProvisionalKey == key
		candidate.mu.Unlock()
		if match {
			matches = append(matches, candidate)
		}
	}
	switch len(matches) {
	case 0:
		return nil, ""
	case 1:
		return matches[0], ""
	default:
		return nil, fmt.Sprintf("multiple sessions claim provisional key %q", key)
	}
}

func (s *Server) resolveAliasKeyLocked(key string) (string, bool) {
	sess, errText := s.resolveSessionByKeyLocked(key)
	if errText != "" || sess == nil {
		return "", false
	}
	sess.mu.Lock()
	resolved := sess.Key
	sess.mu.Unlock()
	return resolved, true
}

func (s *Server) rejectProvisionalNoteOpenLocked(req Request) (Response, bool) {
	key := strings.TrimSpace(req.Key)
	if key == "" && strings.TrimSpace(req.NotePath) != "" {
		key = NoteKey(req.NotePath)
	}
	if key == "" {
		return Response{}, false
	}
	sess, errText := s.resolveSessionByKeyLocked(key)
	if errText != "" {
		return Response{Error: errText}, true
	}
	if sess == nil {
		return Response{}, false
	}
	sess.mu.Lock()
	blocked := sess.Kind == SessionKindProvisional && strings.TrimSpace(sess.NotePath) == ""
	sess.mu.Unlock()
	if blocked {
		return Response{Error: "this is a provisional agent-only session; associate an existing note before opening the editor or split"}, true
	}
	return Response{}, false
}

func validateProvisionalWorkingFolder(path string) (string, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return "", nil
	}
	absolute, err := filepath.Abs(trimmed)
	if err != nil {
		return "", fmt.Errorf("the working folder could not be resolved: %w", err)
	}
	absolute = filepath.Clean(absolute)
	info, err := os.Stat(absolute)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("the agent working folder is missing or unavailable: %s", trimmed)
	}
	return absolute, nil
}

func canonicalExistingNotePath(path string) (string, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return "", errors.New("a note path is required")
	}
	absolute, err := filepath.Abs(trimmed)
	if err != nil {
		return "", fmt.Errorf("the note path could not be resolved: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("the note does not exist: %s", trimmed)
		}
		return "", fmt.Errorf("the note could not be resolved: %w", err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("the note is not accessible: %s", trimmed)
	}
	if info.IsDir() {
		return "", fmt.Errorf("the note path is a directory: %s", trimmed)
	}
	return filepath.Clean(resolved), nil
}

func (s *Server) openProvisionalAgentLocked(req Request) Response {
	// A blank request is rejected before any session or provider side effect.
	if strings.TrimSpace(req.InitialPrompt) == "" {
		return Response{Error: "a provisional agent session requires a non-empty initial prompt"}
	}
	if strings.TrimSpace(req.NotePath) != "" {
		return Response{Error: "a provisional agent session cannot start with a note path; create and associate the note explicitly"}
	}
	key := strings.TrimSpace(req.Key)
	if key == "" {
		key = "provisional:" + randomID()
	}
	if strings.HasPrefix(key, "note:") {
		return Response{Error: "a provisional session key cannot use the note: namespace"}
	}
	if existing, errText := s.resolveSessionByKeyLocked(key); errText != "" {
		return Response{Error: errText}
	} else if existing != nil {
		existing.mu.Lock()
		kind := existing.Kind
		samePrompt := existing.Intake != nil && existing.Intake.InitialPrompt == req.InitialPrompt
		promptState := PromptState("")
		if existing.Intake != nil {
			promptState = existing.Intake.PromptState
		}
		existingKey := existing.Key
		provider := existing.Provider
		existingBoard := existing.BoardPath
		existingProject := existing.Project
		existingFolder := existing.WorkingFolder
		agent := existing.agent
		existing.mu.Unlock()
		if kind != SessionKindProvisional {
			return Response{Error: fmt.Sprintf("session key %q already belongs to a note-backed session", key)}
		}
		if !samePrompt {
			return Response{Error: "the provisional session already exists with a different initial prompt"}
		}
		if (req.BoardPath != "" && filepath.Clean(req.BoardPath) != filepath.Clean(existingBoard)) ||
			(strings.TrimSpace(req.Project) != "" && strings.TrimSpace(req.Project) != strings.TrimSpace(existingProject)) ||
			(req.WorkingFolder != "" && filepath.Clean(req.WorkingFolder) != filepath.Clean(existingFolder)) {
			return Response{Error: "the provisional session already exists with a different board, project or working folder; reconcile the existing session before retrying"}
		}
		live := agent != nil && agent.State().Live()
		terminalPrompt := promptState == PromptDelivered || promptState == PromptUncertain
		if live || terminalPrompt {
			return Response{Message: "Provisional agent session already exists for " + existingKey + "."}
		}
		if promptState == PromptDelivering {
			return Response{Error: "the provisional session initial prompt is already being delivered; reconcile it before retrying"}
		}
		// A pending prompt with no live provider is a failed or interrupted
		// start. This repeated request is the explicit retry/start path; it
		// starts one provider without replaying any delivered/uncertain prompt.
		if provider == "" {
			provider = agents.ProviderPi
		}
		if !s.executable(provider.ExecutableName()) {
			detail := provider.Title() + " CLI is not installed."
			existing.mu.Lock()
			existing.activity = ActivityError
			existing.activityDetail = detail
			existing.statusMessage = detail
			existing.activityAt = s.now()
			existing.UpdatedAt = existing.activityAt
			existing.mu.Unlock()
			return Response{Error: detail}
		}
		existing.mu.Lock()
		oldInterrupted, oldState := existing.Interrupted, existing.State
		existing.Interrupted = false
		existing.State = "running"
		existing.UpdatedAt = s.now()
		existing.mu.Unlock()
		if err := s.startAgent(existing, false); err != nil {
			existing.mu.Lock()
			existing.Interrupted = oldInterrupted
			existing.State = oldState
			existing.activity = ActivityError
			existing.activityDetail = err.Error()
			existing.statusMessage = err.Error()
			existing.activityAt = s.now()
			existing.UpdatedAt = existing.activityAt
			existing.mu.Unlock()
			return Response{Error: err.Error()}
		}
		return Response{Message: "Provisional agent session started."}
	}

	working := strings.TrimSpace(req.WorkingFolder)
	if working == "" && strings.TrimSpace(req.BoardPath) != "" {
		working = filepath.Dir(req.BoardPath)
	}
	if working == "" && strings.TrimSpace(s.opts.WorkspacePath) != "" {
		working = filepath.Dir(s.opts.WorkspacePath)
	}
	if working == "" {
		return Response{Error: "a working folder is required to start a provisional agent session"}
	}
	resolvedWorking, err := validateProvisionalWorkingFolder(working)
	if err != nil {
		return Response{Error: err.Error()}
	}
	provider := req.Provider
	if provider == "" {
		provider = agents.ProviderPi
	}
	// Validate the provider before creating or persisting any provisional
	// identity so a missing CLI has no durable session side effect.
	if !s.executable(provider.ExecutableName()) {
		return Response{Error: provider.Title() + " CLI is not installed."}
	}
	now := s.now()
	sess := &session{
		Key: key, Kind: SessionKindProvisional, CardKey: req.CardKey, Title: req.Title, NotePath: "",
		Intake: &Intake{
			ProvisionalKey: key, InitialPrompt: req.InitialPrompt, PromptState: PromptPending,
		},
		BoardPath: req.BoardPath, ColumnKey: req.ColumnKey, BoardColumn: req.BoardColumn,
		WorkingFolder: resolvedWorking, Project: req.Project, Provider: provider,
		Mode: ModeAgent, Focus: PaneAgent, State: "running",
		activity: ActivityNeutral, UpdatedAt: now,
		editorCols: 80, editorRows: 24, agentCols: 40, agentRows: 24,
	}
	s.sessions[key] = sess
	// The provisional identity and pending prompt are durable before a provider
	// can start or receive anything.
	if err := s.persistLockedChecked(); err != nil {
		delete(s.sessions, key)
		return Response{Error: "the provisional session could not be durably recorded: " + err.Error()}
	}
	if err := s.startAgent(sess, false); err != nil {
		// The provider never started and received nothing. Roll back the
		// provisional record so retries cannot enter a dead session and
		// cancellation accurately reports that nothing durable was created.
		delete(s.sessions, key)
		if rollbackErr := s.persistLockedChecked(); rollbackErr != nil {
			// Keep memory aligned with the durable record that could not be
			// removed; the pending prompt remains recoverable by explicit retry.
			s.sessions[key] = sess
			sess.mu.Lock()
			sess.activity = ActivityError
			sess.activityDetail = err.Error()
			sess.statusMessage = err.Error()
			sess.activityAt = s.now()
			sess.UpdatedAt = sess.activityAt
			sess.mu.Unlock()
			return Response{Error: err.Error() + "; the failed provisional session could not be rolled back: " + rollbackErr.Error()}
		}
		return Response{Error: err.Error()}
	}
	return Response{Message: "Provisional agent session started."}
}

func (s *Server) associateNoteLocked(req Request) Response {
	key := strings.TrimSpace(req.Key)
	if key == "" {
		return Response{Error: "a provisional session key is required to associate a note"}
	}
	sess, errText := s.resolveSessionByKeyLocked(key)
	if errText != "" {
		return Response{Error: errText}
	}
	if sess == nil {
		return Response{Error: "session not found: " + key}
	}
	canonicalNote, err := canonicalExistingNotePath(req.NotePath)
	if err != nil {
		return Response{Error: err.Error()}
	}
	targetKey := NoteKey(canonicalNote)
	if targetKey != "note:"+canonicalNote {
		return Response{Error: "the note identity could not be canonicalized: " + req.NotePath}
	}
	var updatedWorking string
	if strings.TrimSpace(req.WorkingFolder) != "" {
		updatedWorking, err = validateProvisionalWorkingFolder(req.WorkingFolder)
		if err != nil {
			return Response{Error: err.Error()}
		}
	}

	sess.mu.Lock()
	if sess.Kind != SessionKindProvisional || sess.Intake == nil {
		sess.mu.Unlock()
		return Response{Error: "only a provisional session can be associated with a note"}
	}
	currentNote := sess.NotePath
	associated := sess.Intake.Associated || strings.TrimSpace(currentNote) != ""
	oldKey := sess.Key
	sess.mu.Unlock()
	if associated {
		if strings.TrimSpace(currentNote) == "" || NoteKey(currentNote) != targetKey {
			return Response{Error: "the session is already associated with another note: " + currentNote}
		}
		return s.refreshAssociatedNoteLocked(sess, req, updatedWorking, targetKey)
	}

	// One durable owner per canonical note identity, regardless of session key or
	// duplicate path spellings.
	for candidateKey, candidate := range s.sessions {
		if candidate == nil || candidate == sess {
			continue
		}
		candidate.mu.Lock()
		candidateNote := candidate.NotePath
		candidateAssociated := candidate.Intake != nil && candidate.Intake.Associated
		candidate.mu.Unlock()
		conflict := candidateKey == targetKey ||
			(strings.TrimSpace(candidateNote) != "" && NoteKey(candidateNote) == targetKey) ||
			(candidateAssociated && strings.TrimSpace(candidateNote) != "" && NoteKey(candidateNote) == targetKey)
		if conflict {
			return Response{Error: fmt.Sprintf("the note is already owned by another session: %s", candidateNote)}
		}
	}

	now := s.now()
	sess.mu.Lock()
	oldCardKey, oldTitle := sess.CardKey, sess.Title
	oldBoardPath, oldColumnKey, oldBoardColumn := sess.BoardPath, sess.ColumnKey, sess.BoardColumn
	oldWorkingFolder, oldProject := sess.WorkingFolder, sess.Project
	oldUpdated := sess.UpdatedAt
	oldIntake := cloneIntake(sess.Intake)
	delete(s.sessions, oldKey)
	sess.Key = targetKey
	sess.NotePath = canonicalNote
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
	if req.Project != "" {
		sess.Project = req.Project
	}
	if updatedWorking != "" {
		sess.WorkingFolder = updatedWorking
	}
	intake := cloneIntake(sess.Intake)
	if intake.ProvisionalKey == "" {
		intake.ProvisionalKey = oldKey
	}
	intake.Associated = true
	if intake.AssociatedAt.IsZero() {
		intake.AssociatedAt = now
	}
	sess.Intake = intake
	sess.UpdatedAt = now
	s.sessions[targetKey] = sess
	sess.mu.Unlock()
	if err := s.persistLockedChecked(); err != nil {
		// Roll back the in-memory rekey; durable state remains on the provisional
		// identity so the caller can safely retry association.
		sess.mu.Lock()
		delete(s.sessions, targetKey)
		sess.Key = oldKey
		sess.CardKey = oldCardKey
		sess.Title = oldTitle
		sess.NotePath = ""
		sess.BoardPath = oldBoardPath
		sess.ColumnKey = oldColumnKey
		sess.BoardColumn = oldBoardColumn
		sess.WorkingFolder = oldWorkingFolder
		sess.Project = oldProject
		sess.Intake = oldIntake
		sess.UpdatedAt = oldUpdated
		s.sessions[oldKey] = sess
		sess.mu.Unlock()
		return Response{Error: "the session association could not be durably recorded: " + err.Error()}
	}
	return Response{Message: "Provisional session associated with " + canonicalNote + "."}
}

func (s *Server) refreshAssociatedNoteLocked(sess *session, req Request, updatedWorking, targetKey string) Response {
	sess.mu.Lock()
	if sess.Kind != SessionKindProvisional || sess.Intake == nil {
		sess.mu.Unlock()
		return Response{Error: "only a provisional session can be associated with a note"}
	}
	oldCardKey, oldTitle := sess.CardKey, sess.Title
	oldBoardPath, oldColumnKey, oldBoardColumn := sess.BoardPath, sess.ColumnKey, sess.BoardColumn
	oldWorkingFolder, oldProject := sess.WorkingFolder, sess.Project
	oldUpdated := sess.UpdatedAt
	oldIntake := cloneIntake(sess.Intake)
	oldKey := sess.Key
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
	if req.Project != "" {
		sess.Project = req.Project
	}
	if updatedWorking != "" {
		sess.WorkingFolder = updatedWorking
	}
	intake := cloneIntake(sess.Intake)
	intake.Associated = true
	if intake.AssociatedAt.IsZero() {
		intake.AssociatedAt = s.now()
	}
	sess.Intake = intake
	sess.UpdatedAt = s.now()
	sess.mu.Unlock()
	if err := s.persistLockedChecked(); err != nil {
		sess.mu.Lock()
		sess.CardKey = oldCardKey
		sess.Title = oldTitle
		sess.BoardPath = oldBoardPath
		sess.ColumnKey = oldColumnKey
		sess.BoardColumn = oldBoardColumn
		sess.WorkingFolder = oldWorkingFolder
		sess.Project = oldProject
		sess.Intake = oldIntake
		sess.UpdatedAt = oldUpdated
		s.sessions[oldKey] = sess
		sess.mu.Unlock()
		return Response{Error: "the session association metadata could not be durably recorded: " + err.Error()}
	}
	return Response{Message: "Session is already associated with " + targetKey + "."}
}

func (s *Server) lookupSessionLocked(req Request) Response {
	sess, errText := s.findSessionLocked(req)
	if errText != "" {
		return Response{Error: errText}
	}
	if sess == nil {
		return Response{}
	}
	view := s.viewLocked(sess, s.now())
	return Response{Session: &view}
}

func (s *Server) findSessionLocked(req Request) (*session, string) {
	key := strings.TrimSpace(req.Key)
	notePath := strings.TrimSpace(req.NotePath)
	if key != "" {
		sess, errText := s.resolveSessionByKeyLocked(key)
		if errText != "" {
			return nil, errText
		}
		if sess != nil {
			if notePath != "" {
				sess.mu.Lock()
				currentNote := sess.NotePath
				sess.mu.Unlock()
				if strings.TrimSpace(currentNote) == "" || NoteKey(currentNote) != NoteKey(notePath) {
					return nil, fmt.Sprintf("session %q is not associated with note %s", key, notePath)
				}
			}
			return sess, ""
		}
		if notePath == "" {
			return nil, ""
		}
	}
	if notePath == "" {
		return nil, ""
	}
	targetKey := NoteKey(notePath)
	var matches []*session
	if direct := s.sessions[targetKey]; direct != nil {
		matches = append(matches, direct)
	}
	keys := make([]string, 0, len(s.sessions))
	for candidateKey := range s.sessions {
		keys = append(keys, candidateKey)
	}
	sort.Strings(keys)
	for _, candidateKey := range keys {
		candidate := s.sessions[candidateKey]
		if candidate == nil || candidate == s.sessions[targetKey] {
			continue
		}
		candidate.mu.Lock()
		candidateNote := candidate.NotePath
		candidate.mu.Unlock()
		if strings.TrimSpace(candidateNote) != "" && NoteKey(candidateNote) == targetKey {
			matches = append(matches, candidate)
		}
	}
	switch len(matches) {
	case 0:
		return nil, ""
	case 1:
		return matches[0], ""
	default:
		return nil, fmt.Sprintf("multiple sessions are associated with note %s", notePath)
	}
}

func (s *Server) reconcileIntakeLocked(req Request) Response {
	key := strings.TrimSpace(req.Key)
	if key == "" {
		return Response{Error: "a session key is required to reconcile intake"}
	}
	sess, errText := s.resolveSessionByKeyLocked(key)
	if errText != "" {
		return Response{Error: errText}
	}
	if sess == nil {
		return Response{Error: "session not found: " + key}
	}
	resolution := strings.TrimSpace(req.Resolution)
	sess.mu.Lock()
	if sess.Kind != SessionKindProvisional || sess.Intake == nil {
		sess.mu.Unlock()
		return Response{Error: "only a provisional session can be reconciled"}
	}
	state := sess.Intake.PromptState
	oldIntake := cloneIntake(sess.Intake)
	oldUpdated := sess.UpdatedAt
	now := s.now()
	switch resolution {
	case resolutionConfirmDelivered:
		if state == PromptDelivered {
			sess.mu.Unlock()
			return Response{Message: "Initial prompt delivery was already confirmed."}
		}
		if state != PromptUncertain {
			sess.mu.Unlock()
			return Response{Error: "initial prompt delivery can only be confirmed while its state is uncertain"}
		}
		sess.Intake.PromptState = PromptDelivered
		sess.Intake.PromptError = ""
		if sess.Intake.PromptDeliveredAt.IsZero() {
			sess.Intake.PromptDeliveredAt = now
		}
		sess.UpdatedAt = now
		sess.mu.Unlock()
		if err := s.persistLockedChecked(); err != nil {
			sess.mu.Lock()
			sess.Intake = oldIntake
			sess.UpdatedAt = oldUpdated
			sess.mu.Unlock()
			return Response{Error: "the intake reconciliation could not be durably recorded: " + err.Error()}
		}
		return Response{Message: "Initial prompt delivery confirmed."}
	case resolutionRetryPrompt:
		if state == PromptDelivered {
			sess.mu.Unlock()
			return Response{Error: "the initial prompt was already delivered; it will not be sent again"}
		}
		if state != PromptUncertain {
			sess.mu.Unlock()
			return Response{Error: "the initial prompt is not in an uncertain delivery state"}
		}
		if sess.agent == nil || !sess.agent.State().Live() {
			sess.mu.Unlock()
			return Response{Error: "the agent is not running; start a fresh session before retrying the initial prompt"}
		}
		generation := sess.agentGeneration
		sessionKey := sess.Key
		sess.Intake.PromptState = PromptPending
		sess.Intake.PromptError = ""
		sess.UpdatedAt = now
		sess.mu.Unlock()
		if err := s.persistLockedChecked(); err != nil {
			sess.mu.Lock()
			sess.Intake = oldIntake
			sess.UpdatedAt = oldUpdated
			sess.mu.Unlock()
			return Response{Error: "the intake reconciliation could not be durably recorded: " + err.Error()}
		}
		s.scheduleIntakeDelivery(sessionKey, generation)
		return Response{Message: "Initial prompt queued for explicit delivery."}
	default:
		sess.mu.Unlock()
		return Response{Error: fmt.Sprintf("unknown intake resolution %q", resolution)}
	}
}

func (s *Server) scheduleIntakeDelivery(key string, generation int) {
	go func() {
		for {
			s.mu.Lock()
			if s.shutdown {
				s.mu.Unlock()
				return
			}
			sess, errText := s.resolveSessionByKeyLocked(key)
			if errText != "" || sess == nil {
				s.mu.Unlock()
				return
			}
			sess.mu.Lock()
			readyToCheck := sess.Kind == SessionKindProvisional && sess.Intake != nil &&
				sess.Intake.PromptState == PromptPending &&
				sess.agentGeneration == generation && sess.agent != nil && !sess.Interrupted
			agent := sess.agent
			if !readyToCheck {
				sess.mu.Unlock()
				s.mu.Unlock()
				return
			}
			sess.mu.Unlock()
			state := agent.Check(s.now())
			if state.Kind == agents.ProcessReady {
				s.deliverIntakePromptLocked(sess, agent, generation)
				s.mu.Unlock()
				return
			}
			if !state.Live() {
				// The provider failed or exited before receiving the pending
				// prompt. It is retained for explicit fresh-start recovery.
				s.mu.Unlock()
				return
			}
			s.mu.Unlock()
			time.Sleep(10 * time.Millisecond)
		}
	}()
}

// deliverIntakePromptLocked runs with s.mu held so the deliver-once transition
// is serialized with association, restart and reconciliation requests.
func (s *Server) deliverIntakePromptLocked(sess *session, agent *agents.Terminal, generation int) {
	sess.mu.Lock()
	if sess.Kind != SessionKindProvisional || sess.Intake == nil ||
		sess.Intake.PromptState != PromptPending || sess.agentGeneration != generation ||
		sess.agent != agent || sess.Interrupted {
		sess.mu.Unlock()
		return
	}
	prompt := sess.Intake.InitialPrompt
	oldIntake := cloneIntake(sess.Intake)
	oldUpdated := sess.UpdatedAt
	if strings.TrimSpace(prompt) == "" {
		sess.Intake.PromptState = PromptUncertain
		sess.Intake.PromptError = "the provisional session has no initial prompt to deliver"
		sess.UpdatedAt = s.now()
		sess.mu.Unlock()
		_ = s.persistLockedChecked()
		return
	}
	sess.Intake.PromptState = PromptDelivering
	sess.Intake.PromptAttempts++
	sess.Intake.PromptError = ""
	sess.UpdatedAt = s.now()
	sess.mu.Unlock()
	if err := s.persistLockedChecked(); err != nil {
		// No bytes were written yet; keep the prompt pending so a later explicit
		// start can retry safely once durable state is writable again.
		sess.mu.Lock()
		sess.Intake = oldIntake
		sess.UpdatedAt = oldUpdated
		sess.mu.Unlock()
		return
	}
	_, deliveryErr := agent.Paste(prompt)
	if deliveryErr == nil {
		_, deliveryErr = agent.Submit()
	}
	now := s.now()
	if deliveryErr != nil {
		// A partial paste or submit cannot be proven absent; require explicit
		// reconciliation rather than replaying automatically.
		sess.mu.Lock()
		if sess.Intake != nil {
			sess.Intake.PromptState = PromptUncertain
			sess.Intake.PromptError = "initial prompt delivery is uncertain: " + deliveryErr.Error()
		}
		sess.UpdatedAt = now
		sess.mu.Unlock()
		_ = s.persistLockedChecked()
		return
	}
	sess.mu.Lock()
	if sess.Intake != nil {
		sess.Intake.PromptState = PromptDelivered
		sess.Intake.PromptError = ""
		sess.Intake.PromptDeliveredAt = now
	}
	sess.UpdatedAt = now
	sess.mu.Unlock()
	if err := s.persistLockedChecked(); err != nil {
		// The bytes may have reached the provider, but delivery could not be
		// durably claimed. Preserve uncertainty rather than replaying later.
		sess.mu.Lock()
		if sess.Intake != nil {
			sess.Intake.PromptState = PromptUncertain
			sess.Intake.PromptError = "the initial prompt was sent but delivery could not be durably recorded: " + err.Error()
		}
		sess.UpdatedAt = s.now()
		sess.mu.Unlock()
		_ = s.persistLockedChecked()
	}
}
