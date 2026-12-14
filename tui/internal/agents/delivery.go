package agents

import "fmt"

type PrefillKind int

const (
	PrefillNone PrefillKind = iota
	PrefillReady
	PrefillOfferInsert
)

// PrefillPlan is an editable, unsent composer delivery. It deliberately has no
// submit option: only the user submits a prompt.
type PrefillPlan struct {
	Kind    PrefillKind
	Text    string
	JoinIDs []string
}

// Submits is always false and exists so integration code states the boundary
// explicitly rather than inferring it.
func (p PrefillPlan) Submits() bool { return false }

// PlanPrefill plans the joined text for a new or resumed session. Empty input
// receives a prefill; non-empty input is offered an explicit insertion instead
// so existing typing is preserved.
func PlanPrefill(stack JoinStack, isNewSession, inputIsEmpty bool, title string) PrefillPlan {
	_ = isNewSession
	if stack.Empty() {
		return PrefillPlan{Kind: PrefillNone}
	}
	text := stack.Compose(title, nil)
	if text == "" {
		return PrefillPlan{Kind: PrefillNone}
	}
	ids := make([]string, len(stack.Items))
	for index, item := range stack.Items {
		ids[index] = item.ID
	}
	if inputIsEmpty {
		return PrefillPlan{Kind: PrefillReady, Text: text, JoinIDs: ids}
	}
	return PrefillPlan{Kind: PrefillOfferInsert, Text: text, JoinIDs: ids}
}

type ProcessKind string

const (
	ProcessIdle     ProcessKind = "idle"
	ProcessStarting ProcessKind = "starting"
	ProcessReady    ProcessKind = "ready"
	ProcessRunning  ProcessKind = "running"
	ProcessExited   ProcessKind = "exited"
	ProcessFailed   ProcessKind = "failed"
)

// ProcessState is process-local readiness for one provider terminal. Exited
// and failed states need recovery before joined text can be delivered.
type ProcessState struct {
	Kind     ProcessKind
	ExitCode *int32
	Reason   string
}

func (s ProcessState) Live() bool {
	switch s.Kind {
	case ProcessStarting, ProcessReady, ProcessRunning:
		return true
	default:
		return false
	}
}

func (s ProcessState) NeedsRecovery() bool {
	return s.Kind == ProcessExited || s.Kind == ProcessFailed
}

func (s ProcessState) UnavailableReason() string {
	switch s.Kind {
	case ProcessIdle:
		return "The provider session is not running."
	case ProcessStarting:
		return "The provider is still starting. Try again when it is ready."
	case ProcessReady:
		return ""
	case ProcessRunning:
		return "The provider is working on a response. Wait for it to finish."
	case ProcessExited:
		if s.ExitCode != nil && *s.ExitCode != 0 {
			return fmt.Sprintf("The provider exited with code %d. Reopen it before inserting joined prompts.", *s.ExitCode)
		}
		return "The provider session has exited. Reopen it before inserting joined prompts."
	case ProcessFailed:
		return "The provider could not start: " + s.Reason
	default:
		return "The provider session is not running."
	}
}

// Lifecycle is generation-checked so a terminated process cannot mark a newer
// replacement ready, running, exited or failed.
type Lifecycle struct {
	state      ProcessState
	generation int
}

func (l *Lifecycle) State() ProcessState {
	if l.state.Kind == "" {
		return ProcessState{Kind: ProcessIdle}
	}
	return l.state
}
func (l *Lifecycle) Generation() int { return l.generation }

func (l *Lifecycle) BeginStart() {
	l.generation++
	l.state = ProcessState{Kind: ProcessStarting}
}

func (l *Lifecycle) MarkReady(generation int) bool {
	if generation != l.generation || l.state.Kind != ProcessStarting {
		return false
	}
	l.state = ProcessState{Kind: ProcessReady}
	return true
}

func (l *Lifecycle) BeginRun() {
	if l.state.Kind == ProcessReady {
		l.state = ProcessState{Kind: ProcessRunning}
	}
}

func (l *Lifecycle) FinishRun() {
	if l.state.Kind == ProcessRunning {
		l.state = ProcessState{Kind: ProcessReady}
	}
}

func (l *Lifecycle) End(generation int, code *int32) bool {
	if generation != l.generation || !l.state.Live() {
		return false
	}
	if code == nil {
		l.state = ProcessState{Kind: ProcessFailed, Reason: "The provider process ended without an exit status."}
		return true
	}
	l.state = ProcessState{Kind: ProcessExited, ExitCode: code}
	return true
}

func (l *Lifecycle) Fail(generation int, reason string) bool {
	if generation != l.generation || !l.state.Live() {
		return false
	}
	l.state = ProcessState{Kind: ProcessFailed, Reason: reason}
	return true
}

func (l *Lifecycle) Stop() {
	l.generation++
	l.state = ProcessState{Kind: ProcessIdle}
}

// InsertionPlan is an editable composer insertion, never a submission.
type InsertionPlan struct {
	Available bool
	Text      string
	IDs       []string
	Reason    string
}

// PlanInsertion plans an unsent insertion of pending joins. Delivered IDs are
// skipped in this process; deliberately repeated joins have distinct IDs and
// remain distinct.
func PlanInsertion(stack JoinStack, title string, insertedIDs map[string]bool, state ProcessState) InsertionPlan {
	if reason := state.UnavailableReason(); reason != "" {
		return InsertionPlan{Reason: reason}
	}
	var pending []JoinItem
	for _, item := range stack.Items {
		if !insertedIDs[item.ID] {
			pending = append(pending, item)
		}
	}
	if len(pending) == 0 {
		return InsertionPlan{Reason: "There are no pending joined prompts to insert."}
	}
	ids := make([]string, len(pending))
	for index, item := range pending {
		ids[index] = item.ID
	}
	text := JoinStack{Items: pending}.Compose(title, nil)
	if text == "" {
		return InsertionPlan{Reason: "There are no pending joined prompts to insert."}
	}
	return InsertionPlan{Available: true, Text: text, IDs: ids}
}

type ReopenKind int

const (
	ReopenReuse ReopenKind = iota
	ReopenResume
	ReopenStartFresh
)

type ReopenDecision struct {
	Kind           ReopenKind
	Provider       ProviderID
	ConversationID string
}

// DecideReopen treats a live process as authoritative, so closing and
// reopening the panel never starts a duplicate. An exited or failed process is
// replaced by one fresh spawn that resumes the recorded conversation.
func DecideReopen(state ProcessState, provider ProviderID, conversationID string) ReopenDecision {
	if state.Live() {
		return ReopenDecision{Kind: ReopenReuse, Provider: provider, ConversationID: conversationID}
	}
	if conversationID != "" {
		return ReopenDecision{Kind: ReopenResume, Provider: provider, ConversationID: conversationID}
	}
	return ReopenDecision{Kind: ReopenStartFresh, Provider: provider}
}
