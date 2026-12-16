package agents

import (
	"encoding/json"
	"sort"
	"strconv"
	"time"
)

// Target identifies the focused card a session belongs to. A whole workspace
// note uses a nil ItemID; an opened Kanban task adds its line identity.
type Target struct {
	CardID string
	ItemID *int
}

func (t Target) Key() string {
	if t.ItemID != nil {
		return t.CardID + "#" + strconv.Itoa(*t.ItemID)
	}
	return t.CardID
}

type EditMode string

const (
	EditDirect EditMode = "direct"
	EditReview EditMode = "review"
)

type SessionStatus string

const (
	// SessionIdle means the session is not currently running a turn: either it
	// has not started yet or its provider is awaiting input. It is never
	// presented as a clean finish on its own; see SessionFinished.
	SessionIdle        SessionStatus = "idle"
	SessionRunning     SessionStatus = "running"
	SessionInterrupted SessionStatus = "interrupted"
	SessionFailed      SessionStatus = "failed"
	// SessionFinished marks a session whose provider process exited cleanly.
	// Only this state is presented as "finished"; an idle record that never ran
	// is not mistaken for a completed turn.
	SessionFinished SessionStatus = "finished"
)

// SessionRecord is one reopenable provider conversation for a target. History
// is newest first and the active record is tracked separately.
type SessionRecord struct {
	ID             string        `json:"id"`
	CardID         string        `json:"cardID"`
	BoardItemID    *int          `json:"boardItemID,omitempty"`
	Provider       ProviderID    `json:"provider"`
	ConversationID string        `json:"conversationID,omitempty"`
	CreatedAt      time.Time     `json:"createdAt"`
	UpdatedAt      time.Time     `json:"updatedAt"`
	Title          string        `json:"title"`
	Status         SessionStatus `json:"status"`
	EditMode       EditMode      `json:"editMode"`
}

// RestoreEntry is one card's consumed T3 prompt album. The next accepted
// handoff on the same target supersedes it.
type RestoreEntry struct {
	Items      []JoinItem `json:"items"`
	ConsumedAt time.Time  `json:"consumedAt"`
}

// TargetState is the durable agent state for one card or Kanban task.
type TargetState struct {
	Joins           JoinStack       `json:"joins"`
	Sessions        []SessionRecord `json:"sessions,omitempty"`
	ActiveSessionID string          `json:"activeSessionID,omitempty"`
	T3Restore       *RestoreEntry   `json:"t3Restore,omitempty"`
	// Draft is the Crow-owned unsaved draft sidecar. It is independent of the
	// editor draft records and never points at the original Markdown.
	Draft *DraftRecord `json:"draft,omitempty"`
}

// State owns joins, session history, active conversations and T3 restore
// albums keyed by stable card identity. It is a pure JSON state document so a
// host can embed it in the terminal workspace schema.
type State struct {
	Targets map[string]*TargetState `json:"targets"`
	Now     func() time.Time        `json:"-"`
}

func NewState() *State {
	return &State{Targets: map[string]*TargetState{}, Now: time.Now}
}

func (s *State) ensure() {
	if s.Targets == nil {
		s.Targets = map[string]*TargetState{}
	}
	if s.Now == nil {
		s.Now = time.Now
	}
}

func (s *State) target(target Target) *TargetState {
	s.ensure()
	key := target.Key()
	if state, ok := s.Targets[key]; ok && state != nil {
		return state
	}
	state := &TargetState{}
	s.Targets[key] = state
	return state
}

// Joins returns a copy so callers cannot mutate durable state accidentally.
func (s *State) Joins(target Target) JoinStack {
	if s == nil || s.Targets == nil {
		return JoinStack{}
	}
	state, ok := s.Targets[target.Key()]
	if !ok {
		return JoinStack{}
	}
	return JoinStack{Items: append([]JoinItem(nil), state.Joins.Items...)}
}

func (s *State) AddJoinPrompt(target Target, name, text string) string {
	return s.target(target).Joins.AddPrompt(name, text)
}

func (s *State) AddJoinFile(target Target, name, path string) string {
	return s.target(target).Joins.AddFile(name, path)
}

func (s *State) RemoveJoin(target Target, id string) {
	if s == nil || s.Targets == nil {
		return
	}
	if state, ok := s.Targets[target.Key()]; ok {
		state.Joins.Remove(id)
	}
}

func (s *State) ClearJoins(target Target) {
	if s == nil || s.Targets == nil {
		return
	}
	if state, ok := s.Targets[target.Key()]; ok {
		state.Joins.Clear()
	}
}

func (s *State) ConsumeJoins(target Target, ids []string) []JoinItem {
	if s == nil || s.Targets == nil {
		return nil
	}
	state, ok := s.Targets[target.Key()]
	if !ok {
		return nil
	}
	return state.Joins.Consume(ids)
}

func (s *State) RecordRestore(target Target, items []JoinItem) {
	state := s.target(target)
	state.T3Restore = &RestoreEntry{Items: append([]JoinItem(nil), items...), ConsumedAt: s.now()}
}

func (s *State) HasRestore(target Target) bool {
	if s == nil || s.Targets == nil {
		return false
	}
	state, ok := s.Targets[target.Key()]
	return ok && state.T3Restore != nil
}

func (s *State) RestoreItems(target Target) []JoinItem {
	if s == nil || s.Targets == nil {
		return nil
	}
	state, ok := s.Targets[target.Key()]
	if !ok || state.T3Restore == nil {
		return nil
	}
	return append([]JoinItem(nil), state.T3Restore.Items...)
}

// RestoreJoins prepends the consumed album to newer joins, preserving the order
// within each group, then consumes the one restore entry.
func (s *State) RestoreJoins(target Target) bool {
	if s == nil || s.Targets == nil {
		return false
	}
	state, ok := s.Targets[target.Key()]
	if !ok || state.T3Restore == nil {
		return false
	}
	restored := append([]JoinItem(nil), state.T3Restore.Items...)
	state.Joins.Items = append(restored, state.Joins.Items...)
	state.T3Restore = nil
	return true
}

func (s *State) NewSession(target Target, provider ProviderID, conversationID, title string) SessionRecord {
	now := s.now()
	if title == "" {
		title = "Agent session"
	}
	record := SessionRecord{
		ID: NewID(), CardID: target.CardID, BoardItemID: cloneInt(target.ItemID),
		Provider: provider, ConversationID: conversationID,
		CreatedAt: now, UpdatedAt: now, Title: title,
		Status: SessionIdle, EditMode: EditDirect,
	}
	state := s.target(target)
	state.Sessions = append([]SessionRecord{record}, state.Sessions...)
	state.ActiveSessionID = record.ID
	return record
}

// Sessions returns history newest first.
func (s *State) Sessions(target Target) []SessionRecord {
	if s == nil || s.Targets == nil {
		return nil
	}
	state, ok := s.Targets[target.Key()]
	if !ok {
		return nil
	}
	return append([]SessionRecord(nil), state.Sessions...)
}

func (s *State) ActiveSession(target Target) *SessionRecord {
	if s == nil || s.Targets == nil {
		return nil
	}
	state, ok := s.Targets[target.Key()]
	if !ok {
		return nil
	}
	for index := range state.Sessions {
		if state.Sessions[index].ID == state.ActiveSessionID {
			record := state.Sessions[index]
			return &record
		}
	}
	if len(state.Sessions) > 0 {
		record := state.Sessions[0]
		return &record
	}
	return nil
}

func (s *State) Session(id string) *SessionRecord {
	if s == nil || s.Targets == nil {
		return nil
	}
	for _, state := range s.Targets {
		for index := range state.Sessions {
			if state.Sessions[index].ID == id {
				record := state.Sessions[index]
				return &record
			}
		}
	}
	return nil
}

// SetActiveSession switches which recorded conversation a target reopens. It
// refuses an unknown record or one that belongs to another target, so history
// cannot leak across cards.
func (s *State) SetActiveSession(target Target, sessionID string) bool {
	if s == nil || s.Targets == nil {
		return false
	}
	state, ok := s.Targets[target.Key()]
	if !ok || state == nil {
		return false
	}
	for index := range state.Sessions {
		if state.Sessions[index].ID != sessionID {
			continue
		}
		record := &state.Sessions[index]
		if record.CardID != target.CardID || !sameItem(record.BoardItemID, target.ItemID) {
			return false
		}
		state.ActiveSessionID = sessionID
		return true
	}
	return false
}

func sameItem(left, right *int) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

func (s *State) SetEditMode(sessionID string, mode EditMode) bool {
	if s == nil || s.Targets == nil {
		return false
	}
	for _, state := range s.Targets {
		for index := range state.Sessions {
			if state.Sessions[index].ID == sessionID {
				state.Sessions[index].EditMode = mode
				state.Sessions[index].UpdatedAt = s.now()
				return true
			}
		}
	}
	return false
}

// SetSessionStatus updates one record's status without disturbing history.
func (s *State) SetSessionStatus(sessionID string, status SessionStatus) bool {
	return s.updateSession(sessionID, func(record *SessionRecord) {
		record.Status = status
	})
}

// SetConversation records a discovered provider conversation identity.
func (s *State) SetConversation(sessionID string, provider ProviderID, conversationID string) bool {
	return s.updateSession(sessionID, func(record *SessionRecord) {
		record.Provider = provider
		record.ConversationID = conversationID
	})
}

func (s *State) updateSession(sessionID string, mutate func(*SessionRecord)) bool {
	if s == nil || s.Targets == nil {
		return false
	}
	for _, state := range s.Targets {
		for index := range state.Sessions {
			if state.Sessions[index].ID == sessionID {
				mutate(&state.Sessions[index])
				state.Sessions[index].UpdatedAt = s.now()
				return true
			}
		}
	}
	return false
}

// RemoveTarget drops a removed card's joins, history and restore album. The
// caller decides whether archiving should retain it instead.
func (s *State) RemoveTarget(target Target) {
	if s == nil || s.Targets == nil {
		return
	}
	delete(s.Targets, target.Key())
}

func (s *State) Marshal() ([]byte, error) {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// UnmarshalJSON normalizes missing fields so older or hand-written workspace
// documents load without an extra host step.
func (s *State) UnmarshalJSON(data []byte) error {
	type plain State
	var decoded plain
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*s = State(decoded)
	s.ensure()
	for key, target := range s.Targets {
		if target == nil {
			target = &TargetState{}
			s.Targets[key] = target
		}
		if target.Sessions == nil {
			target.Sessions = []SessionRecord{}
		}
		for index := range target.Sessions {
			if target.Sessions[index].Provider == "" {
				target.Sessions[index].Provider = ProviderCodex
			}
			if target.Sessions[index].EditMode == "" {
				target.Sessions[index].EditMode = EditDirect
			}
			if target.Sessions[index].Status == "" {
				target.Sessions[index].Status = SessionIdle
			}
		}
	}
	return nil
}

func DecodeState(data []byte) (*State, error) {
	var state State
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, err
	}
	state.ensure()
	if state.Targets == nil {
		state.Targets = map[string]*TargetState{}
	}
	for key, target := range state.Targets {
		if target == nil {
			target = &TargetState{}
			state.Targets[key] = target
		}
		if target.Sessions == nil {
			target.Sessions = []SessionRecord{}
		}
		for index := range target.Sessions {
			if target.Sessions[index].Provider == "" {
				target.Sessions[index].Provider = ProviderCodex
			}
			if target.Sessions[index].EditMode == "" {
				target.Sessions[index].EditMode = EditDirect
			}
			if target.Sessions[index].Status == "" {
				target.Sessions[index].Status = SessionIdle
			}
		}
	}
	return &state, nil
}

func (s *State) now() time.Time {
	s.ensure()
	return s.Now()
}

// RunRegistry enforces at most one active run per card or task while allowing
// unrelated cards to run concurrently.
type RunRegistry struct {
	active map[string]bool
}

func (r *RunRegistry) Begin(target Target) bool {
	if r.active == nil {
		r.active = map[string]bool{}
	}
	key := target.Key()
	if r.active[key] {
		return false
	}
	r.active[key] = true
	return true
}

func (r *RunRegistry) Finish(target Target) {
	delete(r.active, target.Key())
}

func (r *RunRegistry) Active(target Target) bool { return r.active[target.Key()] }

func (r *RunRegistry) ActiveKeys() []string {
	keys := make([]string, 0, len(r.active))
	for key := range r.active {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func (r *RunRegistry) StopAll() { r.active = map[string]bool{} }

func cloneInt(value *int) *int {
	if value == nil {
		return nil
	}
	copyValue := *value
	return &copyValue
}
