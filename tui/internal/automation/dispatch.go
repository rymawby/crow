package automation

import (
	"fmt"
	"strings"
	"time"
)

// ScriptRequest carries the acknowledged script path, its interpreter, the
// versioned event JSON on standard input and an optional working directory.
// Card content never appears in the executable or argument list.
type ScriptRequest struct {
	ScriptPath       string
	Interpreter      string
	EventJSON        []byte
	WorkingDirectory string
	// ReviewedRevision is the exact acknowledged script revision. When set,
	// the executor verifies the bytes at its launch boundary and never starts
	// a different version.
	ReviewedRevision string
}

// FrontMatterRequest asks a coordinated file boundary to set one scalar front
// matter property on the first Markdown or wiki note linked from a board card.
type FrontMatterRequest struct {
	SourcePath string
	CardText   string
	Property   string
	Value      string
}

type FrontMatterResult struct {
	Succeeded  bool
	Changed    bool
	Message    string
	TargetPath string
}

// FrontMatterSetter is the only boundary for the safe front matter action. A
// nil setter fails the action rather than writing a file directly.
type FrontMatterSetter interface {
	SetFrontMatter(FrontMatterRequest) FrontMatterResult
}

type ScriptResult struct {
	Status int
	Output string
	Error  string
	// Skipped reports that the executor refused to launch because the script
	// no longer matched the reviewed revision. It is not a process failure.
	Skipped bool
	Message string
}

func (r ScriptResult) Succeeded() bool { return r.Status == 0 && !r.Skipped }

// ScriptExecutor is the only boundary for shell actions. A nil executor fails
// the action rather than falling back to a process.
type ScriptExecutor interface {
	Run(ScriptRequest) ScriptResult
}

type LaunchKind string

const (
	LaunchStarted     LaunchKind = "started"
	LaunchStartedRun  LaunchKind = "started-run"
	LaunchDraftOpened LaunchKind = "draft-opened"
	LaunchFailed      LaunchKind = "failed"
	LaunchUncertain   LaunchKind = "uncertain"
)

// ThreadRef is the confirmed T3 identity. A run is recorded only after T3
// returns it.
type ThreadRef struct {
	ThreadID  string
	ProjectID string
	RunID     string
}

type LaunchResult struct {
	Kind    LaunchKind
	Thread  ThreadRef
	URL     string
	Message string
}

func StartedLaunch(thread ThreadRef) LaunchResult {
	return LaunchResult{Kind: LaunchStarted, Thread: thread}
}

func StartedRunLaunch(thread ThreadRef) LaunchResult {
	return LaunchResult{Kind: LaunchStartedRun, Thread: thread}
}

func DraftOpenedLaunch(url, reason string) LaunchResult {
	return LaunchResult{Kind: LaunchDraftOpened, URL: url, Message: reason}
}

func FailedLaunch(reason string) LaunchResult {
	return LaunchResult{Kind: LaunchFailed, Message: reason}
}

// UncertainLaunch reports a launch whose outcome cannot be proven. It records
// no active run and is never retried automatically.
func UncertainLaunch(reason string) LaunchResult {
	return LaunchResult{Kind: LaunchUncertain, Message: reason}
}

type Handoff struct {
	Prompt     string
	Project    string
	Repository string
	Model      string
	Provider   string
	RuleID     string
	CardKey    string
}

type T3Launcher interface {
	Launch(Handoff) LaunchResult
}

type RunState string

const (
	RunStarted   RunState = "started"
	RunSucceeded RunState = "succeeded"
	RunFailed    RunState = "failed"
	RunSkipped   RunState = "skipped"
	RunComplete  RunState = "complete"
)

const (
	ManualRuleID   = "manual.t3"
	ManualRuleName = "T3 Code"
)

// Run is one automation or manual execution. Manual runs reuse the lifecycle
// and movement guard but stay distinguishable from configured rules.
type Run struct {
	ID           string     `json:"id"`
	RuleID       string     `json:"ruleID"`
	RuleName     string     `json:"ruleName"`
	CardKey      string     `json:"cardKey"`
	ColumnID     string     `json:"columnID"`
	Event        EventKind  `json:"event"`
	State        RunState   `json:"state"`
	Message      string     `json:"message,omitempty"`
	ThreadID     string     `json:"threadID,omitempty"`
	Completion   Completion `json:"completion"`
	StartedAt    time.Time  `json:"startedAt"`
	FinishedAt   *time.Time `json:"finishedAt,omitempty"`
	Model        string     `json:"model,omitempty"`
	Project      string     `json:"project,omitempty"`
	Provider     string     `json:"provider,omitempty"`
	RunID        string     `json:"runID,omitempty"`
	ThreadStatus string     `json:"threadStatus,omitempty"`
	ThreadLink   string     `json:"threadLink,omitempty"`
	ManualRun    *bool      `json:"manual,omitempty"`
	CardTitle    string     `json:"cardTitle,omitempty"`
	CardRevision string     `json:"cardRevision,omitempty"`
}

func (r Run) Active() bool { return r.State == RunStarted }

func (r Run) BlocksMovement() bool { return r.Active() }

func (r Run) Manual() bool { return r.ManualRun != nil && *r.ManualRun }

func (r Run) IsManual() bool { return r.Manual() }

// StatusText is the accessible in-progress label for a manual run. Unknown or
// not-yet-polled threads stay visible rather than disappearing.
func (r Run) StatusText() string {
	if !r.IsManual() || !r.Active() {
		return ""
	}
	status := strings.TrimSpace(r.ThreadStatus)
	if status == "" || strings.EqualFold(status, "unknown") {
		return "T3 in progress · status unknown"
	}
	return "T3 in progress · " + status
}

func (r Run) AccessibilityLabel() string {
	if !r.IsManual() || !r.Active() {
		return "T3 Code run"
	}
	status := strings.TrimSpace(r.ThreadStatus)
	if status == "" || strings.EqualFold(status, "unknown") {
		return "T3 Code run in progress, status unknown"
	}
	return "T3 Code run in progress, status " + status
}

// ManualRunInput supplies the card/task identity and project settings for a
// confirmed manual launch.
type ManualRunInput struct {
	CardKey      string
	ColumnID     string
	CardTitle    string
	CardRevision string
	ProjectID    string
	Provider     string
	Model        string
	Now          time.Time
}

func NewManualRun(thread ThreadRef, input ManualRunInput) Run {
	now := input.Now
	if now.IsZero() {
		now = time.Now()
	}
	project := thread.ProjectID
	if project == "" {
		project = input.ProjectID
	}
	manual := true
	return Run{
		ID: newID(), RuleID: ManualRuleID, RuleName: ManualRuleName,
		CardKey: input.CardKey, ColumnID: input.ColumnID, Event: EventAdded,
		State: RunStarted, ThreadID: thread.ThreadID, Completion: CompletionT3Tracked,
		StartedAt: now, Model: input.Model, Project: project, Provider: input.Provider,
		RunID: thread.RunID, ManualRun: &manual, CardTitle: input.CardTitle,
		CardRevision: input.CardRevision,
	}
}

type DispatchRequest struct {
	Event            Event
	Rules            RuleSet
	PendingChanges   []PendingChange
	ActiveRuns       []Run
	ScriptExecutor   ScriptExecutor
	T3Launcher       T3Launcher
	FrontMatter      FrontMatterSetter
	WorkingDirectory string
	RuleIDs          []string
	Now              time.Time
	// Recheck returns the pending-change snapshot at the moment a matched rule
	// is about to start. It lets a host detect an external edit made while an
	// earlier blocking action was running. The returned snapshot replaces the
	// previous one; a nil/recheck-less request keeps PendingChanges fixed.
	Recheck func() []PendingChange
	// ScriptRevision returns the exact acknowledged revision for a configured
	// script path. It lets the executor refuse bytes changed after review even
	// within the dispatch of one event.
	ScriptRevision func(scriptPath string) (string, bool)
}

type Result struct {
	Runs []Run
	// PendingChanges is the most recent recheck snapshot, or the original
	// PendingChanges when no recheck ran.
	PendingChanges []PendingChange
}

// Dispatch evaluates matching rules in configured order. Scripts block their
// own step and are awaited; a confirmed T3 launch lets the next rule start. An
// action failure is recorded and the next matching rule continues.
func Dispatch(request DispatchRequest) Result {
	now := request.Now
	if now.IsZero() {
		now = time.Now()
	}
	allowed := map[string]bool(nil)
	if request.RuleIDs != nil {
		allowed = map[string]bool{}
		for _, id := range request.RuleIDs {
			allowed[id] = true
		}
	}
	paused := pausedRules(request.PendingChanges, request.Rules)
	changes := request.PendingChanges
	var runs []Run
	for _, rule := range request.Rules.OrderedRules() {
		if allowed != nil && !allowed[rule.ID] {
			continue
		}
		if !rule.Enabled || rule.Event != request.Event.Kind {
			continue
		}
		change, isPaused := paused[rule.ID]
		matchesColumn := EventMatchesColumn(request.Event, rule)
		if !matchesColumn && !(isPaused && bindingPauseAddressesEvent(request.Event, rule, change)) {
			continue
		}
		if !request.Event.Matches(rule) {
			continue
		}
		// Recheck immediately before each action that has not started yet. An
		// external edit made while an earlier blocking action was running
		// therefore pauses the queued rule instead of launching its old
		// configuration. The action already running is untouched.
		if request.Recheck != nil {
			changes = request.Recheck()
			paused = pausedRules(changes, request.Rules)
			change, isPaused = paused[rule.ID]
			matchesColumn = EventMatchesColumn(request.Event, rule)
		}
		if isPaused {
			runs = append(runs, newRun(rule, request.Event, RunSkipped, now, func(run *Run) {
				run.Message = "Skipped: " + change.Message
				run.FinishedAt = timePointer(now)
			}))
			continue
		}
		if !matchesColumn {
			continue
		}
		if activeDuplicate(request.ActiveRuns, rule, request.Event) {
			continue
		}
		missing := request.Event.MissingRequiredInputs(rule)
		if len(missing) > 0 {
			runs = append(runs, newRun(rule, request.Event, RunFailed, now, func(run *Run) {
				run.Message = fmt.Sprintf("The automation needs “%s” before it can run.", strings.Join(missing, ", "))
				run.FinishedAt = timePointer(now)
			}))
			continue
		}
		switch rule.Action.Kind {
		case ActionScript:
			runs = append(runs, dispatchScript(rule, request, now))
		case ActionT3:
			runs = append(runs, dispatchT3(rule, request, now))
		case ActionFrontmatter:
			runs = append(runs, dispatchFrontMatter(rule, request, now))
		}
	}
	return Result{Runs: runs, PendingChanges: changes}
}

// bindingPauseAddressesEvent lets a paused binding record a skipped run when
// its board/name target is the event's column even though duplicate or missing
// headings made EventMatchesColumn return false. A nameless legacy rule only
// addresses the exact selector line it still carries.
func bindingPauseAddressesEvent(event Event, rule Rule, change PendingChange) bool {
	if change.Kind != ChangeBinding {
		return false
	}
	if rule.ColumnID == event.ColumnID {
		return true
	}
	rpath, _, rok := ParseBoardSelector(rule.ColumnID)
	epath, _, eok := ParseBoardSelector(event.ColumnID)
	if !rok || !eok || CanonicalPath(rpath) != CanonicalPath(epath) {
		return false
	}
	configured := strings.TrimSpace(rule.ColumnName)
	eventName := strings.TrimSpace(event.ColumnName)
	if configured == "" {
		// A nameless legacy rule on this board has no safe target; pause it
		// for events on the same board instead of guessing another column.
		return true
	}
	if eventName == "" {
		// The board could not supply a heading name (for example it became
		// unreadable); a same-board event still surfaces the paused binding.
		return true
	}
	return configured == eventName
}

// pausedRules maps rule ids to the pending change that pauses them. A changed
// rules document pauses every rule in the dispatch snapshot: a rule may have
// been removed or renamed by the edit, and pending configuration must not
// supply an executable launch to a queued action.
func pausedRules(changes []PendingChange, rules RuleSet) map[string]PendingChange {
	paused := map[string]PendingChange{}
	for _, change := range changes {
		if change.Kind == ChangeRules {
			for _, rule := range rules.Rules {
				paused[rule.ID] = change
			}
		}
		for _, id := range change.AffectedRuleIDs {
			paused[id] = change
		}
	}
	return paused
}

func dispatchScript(rule Rule, request DispatchRequest, now time.Time) Run {
	if request.ScriptExecutor == nil {
		return newRun(rule, request.Event, RunFailed, now, func(run *Run) {
			run.Message = "Script execution is not configured in this build."
			run.FinishedAt = timePointer(now)
		})
	}
	reviewed := ""
	if request.ScriptRevision != nil {
		if revision, ok := request.ScriptRevision(rule.Action.Script); ok {
			reviewed = revision
		}
	}
	result := request.ScriptExecutor.Run(ScriptRequest{
		ScriptPath: rule.Action.Script, Interpreter: rule.Action.Interpreter,
		EventJSON: request.Event.JSON(), WorkingDirectory: request.WorkingDirectory,
		ReviewedRevision: reviewed,
	})
	return newRun(rule, request.Event, scriptState(result, rule.Completion), now, func(run *Run) {
		if result.Skipped {
			run.Message = result.Message
			if strings.TrimSpace(run.Message) == "" {
				run.Message = "Skipped: the configured script changed after acknowledgment."
			}
			run.FinishedAt = timePointer(now)
			return
		}
		if result.Succeeded() {
			if rule.Completion != CompletionManual {
				run.FinishedAt = timePointer(now)
			}
			return
		}
		if strings.TrimSpace(result.Error) != "" {
			run.Message = result.Error
		} else {
			run.Message = fmt.Sprintf("Script exited with status %d.", result.Status)
		}
		run.FinishedAt = timePointer(now)
	})
}

func dispatchT3(rule Rule, request DispatchRequest, now time.Time) Run {
	model := bindingValue(request.Event, rule.Action.ModelInput, rule.Action.Model)
	provider := bindingValue(request.Event, rule.Action.ProviderInput, rule.Action.Provider)
	project := bindingValue(request.Event, rule.Action.ProjectInput, rule.Action.ProjectFallback)
	prompt := bindingValue(request.Event, rule.Action.PromptInput, "")
	if strings.TrimSpace(prompt) == "" {
		prompt = rule.Action.PromptTemplate
	}
	if strings.TrimSpace(prompt) == "" {
		prompt = request.Event.Title
	}
	if request.T3Launcher == nil {
		return newRun(rule, request.Event, RunFailed, now, func(run *Run) {
			run.Message = "T3 submission is not configured in this build."
			run.Completion = CompletionT3Tracked
			run.FinishedAt = timePointer(now)
		})
	}
	launch := request.T3Launcher.Launch(Handoff{
		Prompt: prompt, Project: project, Model: model, Provider: provider,
		RuleID: rule.ID, CardKey: request.Event.CardKey,
	})
	run := newRun(rule, request.Event, RunStarted, now, func(run *Run) {
		run.Completion = CompletionT3Tracked
		run.Model = model
		run.Project = project
		run.Provider = provider
	})
	switch launch.Kind {
	case LaunchStarted, LaunchStartedRun:
		run.State = RunStarted
		run.ThreadID = launch.Thread.ThreadID
		run.RunID = launch.Thread.RunID
		if launch.Thread.ProjectID != "" {
			run.Project = launch.Thread.ProjectID
		}
	case LaunchDraftOpened:
		run.State = RunFailed
		run.Message = launch.Message
		if run.Message == "" {
			run.Message = "T3 opened a draft; the run was not started."
		}
		run.FinishedAt = timePointer(now)
	case LaunchUncertain:
		run.State = RunFailed
		run.Message = "Uncertain launch: " + launch.Message
		run.FinishedAt = timePointer(now)
	default:
		run.State = RunFailed
		run.Message = launch.Message
		if run.Message == "" {
			run.Message = "T3 could not start the run."
		}
		run.FinishedAt = timePointer(now)
	}
	return run
}

func dispatchFrontMatter(rule Rule, request DispatchRequest, now time.Time) Run {
	if request.FrontMatter == nil {
		return newRun(rule, request.Event, RunFailed, now, func(run *Run) {
			run.Message = "Front matter updates are not configured in this build."
			run.FinishedAt = timePointer(now)
		})
	}
	result := request.FrontMatter.SetFrontMatter(FrontMatterRequest{
		SourcePath: request.Event.SourcePath,
		CardText:   request.Event.CardText,
		Property:   rule.Action.Property,
		Value:      rule.Action.Value,
	})
	state := RunFailed
	if result.Succeeded {
		state = RunSucceeded
	}
	return newRun(rule, request.Event, state, now, func(run *Run) {
		run.Message = result.Message
		run.FinishedAt = timePointer(now)
	})
}

func scriptState(result ScriptResult, completion Completion) RunState {
	if result.Skipped {
		return RunSkipped
	}
	if !result.Succeeded() {
		return RunFailed
	}
	if completion == CompletionManual {
		return RunStarted
	}
	return RunSucceeded
}

func activeDuplicate(active []Run, rule Rule, event Event) bool {
	for _, run := range active {
		if run.RuleID == rule.ID && run.CardKey == event.CardKey && run.Active() {
			return true
		}
	}
	return false
}

func newRun(rule Rule, event Event, state RunState, now time.Time, apply func(*Run)) Run {
	run := Run{
		ID: newID(), RuleID: rule.ID, RuleName: rule.Name, CardKey: event.CardKey,
		ColumnID: event.ColumnID, Event: event.Kind, State: state,
		Completion: rule.Completion, StartedAt: now,
	}
	if apply != nil {
		apply(&run)
	}
	return run
}

func bindingValue(event Event, field, fallback string) string {
	if strings.TrimSpace(field) == "" {
		return fallback
	}
	if value, ok := event.Value(field); ok && strings.TrimSpace(value) != "" {
		return value
	}
	return fallback
}

func timePointer(value time.Time) *time.Time { return &value }
