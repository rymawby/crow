package handoff

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"crow/tui/internal/agents"
	"crow/tui/internal/automation"
	"crow/tui/internal/markdown"
)

// Target is the stable identity a manual run attaches to. Board targets also
// carry the captured task title and whole-board revision, because line ids are
// valid only for one board revision.
type Target struct {
	CardKey      string
	ColumnID     string
	CardTitle    string
	CardRevision string
}

type StartRequest struct {
	Target  Target
	Project Project
	Payload string
	Title   string
	Joins   agents.JoinStack
	// Validate runs immediately before launch. The host uses it to re-read the
	// payload and tracking targets and reject a stale revision without side
	// effects.
	Validate func() error
}

type StartResult struct {
	Run             automation.Run
	Persisted       bool
	IncludedJoinIDs []string
	IncludedJoins   []agents.JoinItem
	Warning         string
}

type StartErrorKind string

const (
	StartDuplicate      StartErrorKind = "duplicate"
	StartStale          StartErrorKind = "stale"
	StartInvalidProject StartErrorKind = "invalid-project"
	StartLaunch         StartErrorKind = "launch"
)

type StartError struct {
	Kind   StartErrorKind
	Reason string
}

func (e *StartError) Error() string {
	if strings.TrimSpace(e.Reason) != "" {
		return e.Reason
	}
	switch e.Kind {
	case StartDuplicate:
		return "A T3 Code run is already active for this card. Wait for it to settle or mark it complete before starting another."
	case StartStale:
		return "The card changed or is unavailable. Reopen the command menu."
	default:
		return "T3 Code could not start the run."
	}
}

// Manager owns explicit manual starts and tracking. A run is persisted before
// the UI may describe tracking as durable; a failed save keeps session-only
// tracking and says so.
type Manager struct {
	// Projects is the catalog used to explain availability. A supplied Launcher
	// must be built from the same list so project identity resolves consistently.
	Projects    []Project
	CatalogPath string
	Ledger      *automation.Ledger
	Launcher    automation.T3Launcher
	Save        func() error
	Now         func() time.Time
	// Consume, when supplied, removes the included joins and records the T3
	// restore album in the host's agent state before the single workspace save.
	Consume func([]agents.JoinItem) error
}

func (m *Manager) ledger() *automation.Ledger {
	if m.Ledger == nil {
		m.Ledger = automation.NewLedger()
	}
	return m.Ledger
}

func (m *Manager) now() time.Time {
	if m.Now == nil {
		return time.Now()
	}
	return m.Now()
}

func (m *Manager) save() error {
	if m.Save == nil {
		return nil
	}
	return m.Save()
}

func (m *Manager) Start(request StartRequest) (StartResult, error) {
	project := request.Project
	if len(m.Projects) > 0 {
		found := false
		for _, candidate := range m.Projects {
			if candidate.ID == project.ID {
				project = candidate
				found = true
				break
			}
		}
		if !found {
			return StartResult{}, &StartError{Kind: StartInvalidProject, Reason: fmt.Sprintf("%s is not in the configured T3 Code project catalog. %s", firstNonEmpty(project.Title, project.ID, "This project"), ConfigurationGuidance(m.CatalogPath))}
		}
	}
	if !project.CanStartWithCLI() {
		reason := fmt.Sprintf("%s cannot be started from the command line. %s", firstNonEmpty(project.Title, project.ID, "This project"), ConfigurationGuidance(m.CatalogPath))
		return StartResult{}, &StartError{Kind: StartInvalidProject, Reason: reason}
	}
	for _, run := range m.ledger().AttachedRuns(request.Target.CardKey, request.Target.CardTitle, request.Target.CardRevision) {
		if run.IsManual() {
			return StartResult{}, &StartError{Kind: StartDuplicate}
		}
	}
	if request.Validate != nil {
		if err := request.Validate(); err != nil {
			return StartResult{}, &StartError{Kind: StartStale, Reason: "The card changed or is unavailable. Reopen the command menu. " + err.Error()}
		}
	}
	if m.Launcher == nil {
		return StartResult{}, &StartError{Kind: StartLaunch, Reason: "T3 submission is not configured in this build."}
	}
	joinedIDs := make([]string, len(request.Joins.Items))
	for index, item := range request.Joins.Items {
		joinedIDs[index] = item.ID
	}
	joinedItems := append([]agents.JoinItem(nil), request.Joins.Items...)
	prompt := agents.HandoffText(request.Joins, request.Payload, request.Title)
	launch := m.Launcher.Launch(automation.Handoff{
		Prompt: prompt, Project: project.ID, Repository: project.Repository,
		RuleID: automation.ManualRuleID, CardKey: request.Target.CardKey,
	})
	var thread automation.ThreadRef
	switch launch.Kind {
	case automation.LaunchStarted, automation.LaunchStartedRun:
		thread = launch.Thread
	case automation.LaunchDraftOpened:
		reason := launch.Message
		if reason == "" {
			reason = "T3 prepared a draft instead of starting a run."
		}
		return StartResult{}, &StartError{Kind: StartLaunch, Reason: "T3 Code prepared a draft instead of starting a run: " + reason}
	case automation.LaunchUncertain:
		return StartResult{}, &StartError{Kind: StartLaunch, Reason: "T3 Code could not confirm the run: " + launch.Message}
	default:
		return StartResult{}, &StartError{Kind: StartLaunch, Reason: "T3 Code could not start the run: " + launch.Message}
	}
	run := automation.NewManualRun(thread, automation.ManualRunInput{
		CardKey: request.Target.CardKey, ColumnID: request.Target.ColumnID,
		CardTitle: request.Target.CardTitle, CardRevision: request.Target.CardRevision,
		ProjectID: project.ID, Provider: project.Provider, Model: project.Model,
		Now: m.now(),
	})
	m.ledger().AppendRuns(run)
	result := StartResult{Run: run, Persisted: true, IncludedJoinIDs: joinedIDs, IncludedJoins: joinedItems}
	if m.Consume != nil && len(joinedItems) > 0 {
		if err := m.Consume(joinedItems); err != nil {
			result.Warning = "T3 Code started, but the joined prompts could not be consumed: " + err.Error()
		}
	}
	if m.Save == nil {
		result.Persisted = false
		result.Warning = fmt.Sprintf(
			"T3 Code started in %s, but no workspace persistence is configured. Tracking is kept for this session only and will be lost if Crow quits.",
			firstNonEmpty(project.Title, project.ID),
		)
		return result, nil
	}
	if err := m.save(); err != nil {
		result.Persisted = false
		result.Warning = fmt.Sprintf(
			"T3 Code started in %s, but Crow could not save the tracking record. Tracking is kept for this session only and will be lost if Crow quits. %v",
			firstNonEmpty(project.Title, project.ID), err,
		)
	}
	return result, nil
}

func (m *Manager) AttachedRuns(target Target) []automation.Run {
	return m.ledger().AttachedRuns(target.CardKey, target.CardTitle, target.CardRevision)
}

func (m *Manager) HasActiveManual(cardKey string) bool {
	return m.ledger().HasActiveManual(cardKey)
}

// CompleteManual stops tracking one exact card or task key. It does not stop
// the T3 thread.
func (m *Manager) CompleteManual(cardKey string) (int, error) {
	count := m.ledger().CompleteManual(cardKey)
	if count == 0 {
		return 0, nil
	}
	return count, m.save()
}

// CompleteManualForCard clears every manual run for a card, including detached
// board runs that no longer match a current task.
func (m *Manager) CompleteManualForCard(cardID, boardPath string) (int, error) {
	workspaceKey := "workspace:" + cardID
	count := m.ledger().CompleteManualRuns(func(run automation.Run) bool {
		if run.CardKey == workspaceKey {
			return true
		}
		path, _, ok := BoardLocation(run.CardKey)
		return ok && path == boardPath
	})
	if count == 0 {
		return 0, nil
	}
	return count, m.save()
}

func (m *Manager) Settle(threadID, status, link string) bool {
	changed := m.ledger().SettleThread(threadID, status, link)
	if changed {
		_ = m.save()
	}
	return changed
}

// TrackedThreadIDs returns the active T3 thread identities that need polling.
func (m *Manager) TrackedThreadIDs() []string {
	seen := map[string]bool{}
	var ids []string
	for _, run := range m.ledger().Runs {
		if !run.Active() || run.ThreadID == "" || seen[run.ThreadID] {
			continue
		}
		seen[run.ThreadID] = true
		ids = append(ids, run.ThreadID)
	}
	return ids
}

// RefreshThreads polls the supported CLI for every tracked thread. Missing CLI
// or an unreachable thread stays tracked as unknown rather than silently
// clearing the indicator.
func (m *Manager) RefreshThreads(cli *CLI) (bool, error) {
	ids := m.TrackedThreadIDs()
	if len(ids) == 0 {
		return false, nil
	}
	snapshots := make([]ThreadSnapshot, 0, len(ids))
	var unknown []string
	for _, id := range ids {
		snapshot, err := cli.Show(id)
		if err != nil {
			unknown = append(unknown, id)
			continue
		}
		snapshots = append(snapshots, snapshot)
	}
	return m.ApplySnapshots(snapshots, unknown)
}

// ApplySnapshots records poll results. Terminal snapshots settle; running ones
// update the visible status; unreachable threads stay tracked as unknown.
func (m *Manager) ApplySnapshots(snapshots []ThreadSnapshot, unknownThreadIDs []string) (bool, error) {
	changed := false
	for _, snapshot := range snapshots {
		if snapshot.IsTerminal() {
			if m.ledger().SettleThread(snapshot.ThreadID, snapshot.Status, snapshot.Link) {
				changed = true
			}
		} else if m.ledger().UpdateThread(snapshot.ThreadID, snapshot.Status, snapshot.Link) {
			changed = true
		}
	}
	for _, threadID := range unknownThreadIDs {
		if m.ledger().MarkThreadUnknown(threadID) {
			changed = true
		}
	}
	if !changed {
		return false, nil
	}
	return true, m.save()
}

func UnknownThreadIDs(requested []string, snapshots []ThreadSnapshot) []string {
	reached := map[string]bool{}
	for _, snapshot := range snapshots {
		reached[snapshot.ThreadID] = true
	}
	var unknown []string
	for _, threadID := range requested {
		if !reached[threadID] {
			unknown = append(unknown, threadID)
		}
	}
	return unknown
}

// TrackedManualRuns lists every active manual run for a card, whether or not it
// is still attached to a current task.
func (m *Manager) TrackedManualRuns(cardID, boardPath string) []automation.Run {
	workspaceKey := "workspace:" + cardID
	var runs []automation.Run
	for _, run := range m.ledger().Runs {
		if !run.IsManual() || !run.Active() {
			continue
		}
		if run.CardKey == workspaceKey {
			runs = append(runs, run)
			continue
		}
		if path, _, ok := BoardLocation(run.CardKey); ok && path == boardPath {
			runs = append(runs, run)
		}
	}
	return runs
}

// DetachedRuns returns tracked manual board runs whose captured task identity
// no longer matches the current board text or revision. They stay tracked so
// settlement still applies and manual completion can always clear them.
func (m *Manager) DetachedRuns(cardID, boardPath, boardText, revision string) []automation.Run {
	workspaceKey := "workspace:" + cardID
	board := markdown.ParseBoard(boardText)
	items := map[int]markdown.Item{}
	for _, column := range board.Columns {
		for _, item := range column.Cards {
			items[item.ID] = item
		}
	}
	var detached []automation.Run
	for _, run := range m.TrackedManualRuns(cardID, boardPath) {
		if run.CardKey == workspaceKey {
			continue
		}
		_, itemID, ok := BoardLocation(run.CardKey)
		if !ok {
			detached = append(detached, run)
			continue
		}
		item, exists := items[itemID]
		if !exists || run.CardTitle != item.Text || run.CardRevision != revision {
			detached = append(detached, run)
		}
	}
	return detached
}

// BoardKey builds the stable key for one task. Callers should pass the same
// canonical absolute board path the workspace uses for the card.
func BoardKey(path string, itemID int) string {
	return "board:" + path + "#" + strconv.Itoa(itemID)
}

// BoardLocation splits at the final '#', so a file name may contain '#' without
// shadowing another board.
func BoardLocation(key string) (string, int, bool) {
	if !strings.HasPrefix(key, "board:") {
		return "", 0, false
	}
	hash := strings.LastIndex(key, "#")
	if hash < 0 {
		return "", 0, false
	}
	path := key[len("board:"):hash]
	itemID, err := strconv.Atoi(key[hash+1:])
	if err != nil || path == "" || itemID < 0 {
		return "", 0, false
	}
	return path, itemID, true
}
