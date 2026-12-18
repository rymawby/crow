package host

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"crow/tui/internal/automation"
	"crow/tui/internal/capture"
	"crow/tui/internal/filing"
	"crow/tui/internal/ingress"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
	"crow/tui/internal/workspace"
)

type Status struct {
	Enabled              bool
	Baselined            bool
	RulesPath            string
	RulesRevision        string
	AcknowledgedRevision string
	ScriptRevisions      map[string]string
	Pending              []automation.PendingChange
	PendingMessages      []string
	Runs                 []automation.Run
	ActiveRuns           []automation.Run
	TrackedThreads       []string
	RulesError           string
	RuleCount            int
}

// ReviewRevision includes both the rule file and the script revisions shown
// for an explicit acknowledgment. JSON sorts the script map's keys.
func (s Status) ReviewRevision() string {
	scripts, _ := json.Marshal(s.ScriptRevisions)
	return automation.Revision(s.RulesPath + "\x00" + s.RulesRevision + "\x00" + string(scripts))
}

type DispatchOutcome struct {
	Dispatched bool
	Duplicate  bool
	EventID    string
	Runs       []automation.Run
	Pending    []automation.PendingChange
	Warning    string
}

type automationDisk struct {
	rulesText     string
	rulesSnapshot safeio.Snapshot
	scripts       map[string]string
	rules         automation.RuleSet
	rulesErr      error
}

func (h *Host) readAutomation() automationDisk {
	folder := h.automationFolder()
	disk := automationDisk{scripts: automation.ScriptRevisionsFromFolder(folder)}
	snapshot, err := safeio.Read(filepath.Join(folder, "rules.yaml"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return disk
		}
		disk.rulesErr = err
		return disk
	}
	disk.rulesText = snapshot.Text
	disk.rulesSnapshot = snapshot
	rules, err := automation.DecodeRules(disk.rulesText)
	if err != nil {
		disk.rulesErr = err
		return disk
	}
	disk.rules = rules
	return disk
}

// EnsureBaseline records the first on-disk rule and script revisions without
// granting execution permission. It returns true only when it wrote a baseline.
func (h *Host) EnsureBaseline() (bool, error) {
	disk := h.readAutomation()
	changed := false
	err := workspace.Mutate(h.workspacePath, func(ws *workspace.Workspace) error {
		ack := ws.Automation.Acknowledgment
		if ack.Baselined {
			return nil
		}
		baseline := automation.Baseline(disk.rulesText, disk.scripts)
		// A workspace that already carries a prior versioned acknowledgment
		// keeps its exact revision but still needs an explicit permission step
		// after this portable permission model is introduced.
		if ack.RulesRevision != "" {
			baseline.RulesText = ack.RulesText
			baseline.RulesRevision = ack.RulesRevision
			baseline.ScriptRevisions = ack.ScriptRevisions
		}
		ws.Automation.Acknowledgment = baseline
		changed = true
		return nil
	})
	return changed, err
}

func (h *Host) pendingChanges(ws *workspace.Workspace, disk automationDisk) []automation.PendingChange {
	var pending []automation.PendingChange
	if disk.rulesErr != nil {
		pending = append(pending, automation.PendingChange{
			Kind: automation.ChangeRules, Valid: false,
			Message: "Automation rules are invalid: " + disk.rulesErr.Error(),
		})
	} else {
		pending = append(pending, h.scriptPauseRules(automation.DetectExternalChanges(
			ws.Automation.Acknowledgment, disk.rulesText, disk.scripts, &disk.rules,
		), disk.rules)...)
	}
	pending = append(pending, automation.EnablementChanges(ws.Automation.Acknowledgment, disk.rules)...)
	pending = append(pending, h.bindingChanges(disk)...)
	return pending
}

func pendingMessages(changes []automation.PendingChange) []string {
	messages := make([]string, 0, len(changes))
	for _, change := range changes {
		message := strings.TrimSpace(change.Message)
		if message == "" {
			message = "Automation changes need acknowledgment."
		}
		messages = append(messages, message)
	}
	return messages
}

// dispatchRecheck reloads the workspace and automation files immediately before
// each queued action starts. A read failure pauses every unstarted action
// instead of falling back to the stale dispatch snapshot.
func (h *Host) dispatchRecheck(initialRules string) func() []automation.PendingChange {
	return func() []automation.PendingChange {
		ws, err := workspace.Load(h.workspacePath)
		if err != nil {
			return []automation.PendingChange{{
				Kind: automation.ChangeRules, Valid: false,
				Message: "Automation configuration could not be rechecked before the next action: " + err.Error(),
			}}
		}
		disk := h.readAutomation()
		changes := h.pendingChanges(ws, disk)
		if disk.rulesText != initialRules {
			changes = append(changes, automation.PendingChange{
				Kind: automation.ChangeRules, Valid: disk.rulesErr == nil,
				Message: "The rules document changed after this dispatch began; the new configuration applies to future events.",
			})
		}
		return changes
	}
}

// reviewScript returns the exact acknowledged revision for a configured script.
// The latest acknowledgment wins when it already covers the resolved path, so an
// acknowledgment made while an earlier action was running resumes the queued
// action with the newly reviewed bytes. The dispatch-time acknowledgment is the
// fallback, keeping the in-flight rule path covered when a later rules edit no
// longer references it. A relative configured name is resolved the same way the
// executor resolves it.
func (h *Host) reviewScript(dispatchAck automation.Acknowledgment) func(string) (string, bool) {
	return func(script string) (string, bool) {
		acks := []automation.Acknowledgment{dispatchAck}
		if ws, err := workspace.Load(h.workspacePath); err == nil {
			acks = append([]automation.Acknowledgment{ws.Automation.Acknowledgment}, acks...)
		}
		resolved := h.resolveScriptPath(script)
		keys := []string{
			automation.CanonicalPath(resolved), resolved,
			automation.CanonicalPath(script), script,
		}
		for _, ack := range acks {
			if !ack.Enabled {
				continue
			}
			for _, key := range keys {
				if revision, ok := ack.ScriptRevisions[key]; ok && revision != "" {
					return revision, true
				}
			}
		}
		return "", false
	}
}

func (h *Host) AutomationStatus() (Status, error) {
	if _, err := h.EnsureBaseline(); err != nil {
		return Status{}, err
	}
	return h.PreviewAutomationStatus()
}

// PreviewAutomationStatus reports configuration without saving a baseline.
// Opening a menu must not invalidate an in-flight workspace revision.
func (h *Host) PreviewAutomationStatus() (Status, error) {
	ws, err := workspace.Load(h.workspacePath)
	if err != nil {
		return Status{}, err
	}
	return h.previewAutomationStatus(ws, h.readAutomation()), nil
}

func (h *Host) previewAutomationStatus(ws *workspace.Workspace, disk automationDisk) Status {
	changes := h.pendingChanges(ws, disk)
	status := Status{
		Enabled:              ws.Automation.Acknowledgment.Enabled,
		Baselined:            ws.Automation.Acknowledgment.Baselined,
		RulesPath:            h.rulesPath(),
		RulesRevision:        automation.Revision(disk.rulesText),
		AcknowledgedRevision: ws.Automation.Acknowledgment.RulesRevision,
		ScriptRevisions:      disk.scripts,
		Pending:              changes,
		PendingMessages:      pendingMessages(changes),
		Runs:                 append([]automation.Run(nil), ws.Automation.Runs...),
		RuleCount:            len(disk.rules.Rules),
	}
	if disk.rulesErr != nil {
		status.RulesError = disk.rulesErr.Error()
	}
	seen := map[string]bool{}
	for _, run := range ws.Automation.Runs {
		if run.Active() {
			status.ActiveRuns = append(status.ActiveRuns, run)
			if run.ThreadID != "" && !seen[run.ThreadID] {
				seen[run.ThreadID] = true
				status.TrackedThreads = append(status.TrackedThreads, run.ThreadID)
			}
		}
	}
	return status
}

// AcknowledgeAutomation grants permission for the exact valid on-disk rules and
// scripts. Invalid rules are refused instead of becoming executable.
func (h *Host) AcknowledgeAutomation() (Status, error) {
	return h.acknowledgeAutomation("")
}

func (h *Host) AcknowledgeReviewedAutomation(revision string) (Status, error) {
	if revision == "" {
		return Status{}, errors.New("review the automation changes before acknowledging them")
	}
	return h.acknowledgeAutomation(revision)
}

func (h *Host) acknowledgeAutomation(reviewed string) (Status, error) {
	if _, err := h.EnsureBaseline(); err != nil {
		return Status{}, err
	}
	disk := h.readAutomation()
	if disk.rulesErr != nil {
		return Status{}, fmt.Errorf("the changed automation rules are not valid yet: %w", disk.rulesErr)
	}
	current := Status{RulesPath: h.rulesPath(), RulesRevision: automation.Revision(disk.rulesText), ScriptRevisions: disk.scripts}
	if reviewed != "" && current.ReviewRevision() != reviewed {
		return Status{}, errors.New("automation files changed after review; inspect and acknowledge them again")
	}
	if err := workspace.Mutate(h.workspacePath, func(ws *workspace.Workspace) error {
		ws.Automation.Acknowledgment = automation.Acknowledge(disk.rulesText, disk.scripts)
		return nil
	}); err != nil {
		return Status{}, err
	}
	return h.AutomationStatus()
}

// DispatchCommitted claims one stable observed change under the workspace lock
// before any external action. Cooperating hosts therefore launch at most once.
func (h *Host) DispatchCommitted(event automation.Event, sourceRevision string) (DispatchOutcome, error) {
	if strings.TrimSpace(sourceRevision) == "" {
		return DispatchOutcome{}, errors.New("a committed event needs a stable source revision")
	}
	if _, err := h.EnsureBaseline(); err != nil {
		return DispatchOutcome{}, err
	}
	event = h.enrichBoardEvent(event)
	eventID := automation.ObservedEventID(event, sourceRevision)
	claimed := false
	if err := workspace.Mutate(h.workspacePath, func(ws *workspace.Workspace) error {
		claimed = ws.Automation.ClaimEvent(eventID, h.nowTime())
		return nil
	}); err != nil {
		return DispatchOutcome{}, err
	}
	if !claimed {
		return DispatchOutcome{Duplicate: true, EventID: eventID}, nil
	}
	ws, err := workspace.Load(h.workspacePath)
	if err != nil {
		return DispatchOutcome{EventID: eventID}, err
	}
	disk := h.readAutomation()
	changes := h.pendingChanges(ws, disk)
	result := automation.Dispatch(automation.DispatchRequest{
		Event:            event,
		Rules:            disk.rules,
		PendingChanges:   changes,
		ActiveRuns:       ws.Automation.Runs,
		ScriptExecutor:   h.scriptExecutor(),
		T3Launcher:       h.t3Launcher(),
		FrontMatter:      h.frontMatterSetter(),
		WorkingDirectory: h.automationFolder(),
		Now:              h.nowTime(),
		Recheck:          h.dispatchRecheck(disk.rulesText),
		ScriptRevision:   h.reviewScript(ws.Automation.Acknowledgment),
	})
	outcome := DispatchOutcome{Dispatched: true, EventID: eventID, Runs: result.Runs, Pending: result.PendingChanges}
	if len(result.Runs) > 0 {
		if err := h.appendRuns(result.Runs...); err != nil {
			outcome.Warning = "The automation ran but its record could not be saved: " + err.Error()
			return outcome, err
		}
	}
	return outcome, nil
}

// Rerun dispatches one explicitly chosen rule again without claiming a new
// observed event. Active runs for the same rule and card still suppress it.
func (h *Host) Rerun(event automation.Event, ruleID string) (DispatchOutcome, error) {
	if strings.TrimSpace(ruleID) == "" {
		return DispatchOutcome{}, errors.New("a re-run needs a rule id")
	}
	if _, err := h.EnsureBaseline(); err != nil {
		return DispatchOutcome{}, err
	}
	disk := h.readAutomation()
	if disk.rulesErr != nil {
		return DispatchOutcome{}, fmt.Errorf("the automation rules are not valid: %w", disk.rulesErr)
	}
	if _, ok := disk.rules.Rule(ruleID); !ok {
		return DispatchOutcome{}, fmt.Errorf("no configured automation rule %q", ruleID)
	}
	ws, err := workspace.Load(h.workspacePath)
	if err != nil {
		return DispatchOutcome{}, err
	}
	event = h.enrichBoardEvent(event)
	changes := h.pendingChanges(ws, disk)
	result := automation.Dispatch(automation.DispatchRequest{
		Event:            event,
		Rules:            disk.rules,
		PendingChanges:   changes,
		ActiveRuns:       ws.Automation.Runs,
		ScriptExecutor:   h.scriptExecutor(),
		T3Launcher:       h.t3Launcher(),
		FrontMatter:      h.frontMatterSetter(),
		WorkingDirectory: h.automationFolder(),
		RuleIDs:          []string{ruleID},
		Now:              h.nowTime(),
		Recheck:          h.dispatchRecheck(disk.rulesText),
		ScriptRevision:   h.reviewScript(ws.Automation.Acknowledgment),
	})
	outcome := DispatchOutcome{Dispatched: len(result.Runs) > 0, Runs: result.Runs, Pending: result.PendingChanges}
	if len(result.Runs) > 0 {
		if err := h.appendRuns(result.Runs...); err != nil {
			outcome.Warning = "The automation ran but its record could not be saved: " + err.Error()
			return outcome, err
		}
	}
	return outcome, nil
}

func (h *Host) appendRuns(runs ...automation.Run) error {
	return workspace.Mutate(h.workspacePath, func(ws *workspace.Workspace) error {
		ws.Automation.AppendRuns(runs...)
		return nil
	})
}

// CompleteRun marks one active run complete without stopping any external
// thread. It is the explicit user completion path for manual script and T3
// tracked tasks.
func (h *Host) CompleteRun(runID string) (bool, error) {
	changed := false
	if err := workspace.Mutate(h.workspacePath, func(ws *workspace.Workspace) error {
		changed = ws.Automation.CompleteRun(runID)
		return nil
	}); err != nil {
		return false, err
	}
	return changed, nil
}

// MatchingRules lists enabled rules that would receive this event, so the host
// can offer an explicit re-run row for the selected card.
func (h *Host) MatchingRules(event automation.Event) ([]automation.Rule, error) {
	disk := h.readAutomation()
	if disk.rulesErr != nil {
		return nil, disk.rulesErr
	}
	event = h.enrichBoardEvent(event)
	var matches []automation.Rule
	for _, rule := range disk.rules.OrderedRules() {
		if !rule.Enabled || rule.Event != event.Kind || !automation.EventMatchesColumn(event, rule) {
			continue
		}
		if !event.Matches(rule) {
			continue
		}
		matches = append(matches, rule)
	}
	return matches, nil
}

// enrichBoardEvent fills the current heading name and uniqueness count from the
// board file for board-card events. The event's revision line id stays intact.
// A named rule therefore follows a unique heading after shifts while duplicate
// headings, missing headings or an unreadable board fail conservative matching.
func (h *Host) enrichBoardEvent(event automation.Event) automation.Event {
	path, columnID, ok := automation.ParseBoardSelector(event.ColumnID)
	if !ok {
		return event
	}
	snapshot, err := safeio.Read(path)
	if err != nil || !markdown.IsKanbanBoard(snapshot.Text) {
		event.ColumnOccurrences = 0
		event.ColumnOccurrence = 0
		return event
	}
	columns := markdown.ParseBoard(snapshot.Text).Columns
	var line *markdown.Column
	if columnID >= 0 {
		for index := range columns {
			if columns[index].ID == columnID {
				line = &columns[index]
				break
			}
		}
	}
	name := strings.TrimSpace(event.ColumnName)
	if name == "" && line != nil {
		name = strings.TrimSpace(line.Title)
		event.ColumnName = line.Title
	}
	if name == "" {
		event.ColumnOccurrences = 0
		event.ColumnOccurrence = 0
		return event
	}
	total, occurrence := 0, 0
	for _, column := range columns {
		if strings.TrimSpace(column.Title) != name {
			continue
		}
		total++
		if line != nil && column.ID == line.ID {
			occurrence = total
		}
	}
	if occurrence == 0 && total == 1 {
		occurrence = 1
	}
	event.ColumnOccurrences = total
	event.ColumnOccurrence = occurrence
	return event
}

func boardColumnPositionAtPath(path string, columnID int, title string) (int, int) {
	snapshot, err := safeio.Read(path)
	if err != nil || !markdown.IsKanbanBoard(snapshot.Text) {
		return 0, 0
	}
	columns := markdown.ParseBoard(snapshot.Text).Columns
	title = strings.TrimSpace(title)
	lineTitle := ""
	for _, column := range columns {
		if column.ID == columnID {
			lineTitle = strings.TrimSpace(column.Title)
			break
		}
	}
	if title == "" {
		title = lineTitle
	}
	if title == "" {
		return 0, 0
	}
	total, occurrence := 0, 0
	for _, column := range columns {
		if strings.TrimSpace(column.Title) != title {
			continue
		}
		total++
		if column.ID == columnID {
			occurrence = total
		}
	}
	if occurrence == 0 && total == 1 {
		occurrence = 1
	}
	if lineTitle != "" && lineTitle != title && total > 1 {
		occurrence = 0
	}
	return occurrence, total
}

// CaptureEvent builds the committed Inbox event. Card and linked-note content
// are data bindings only; they never select an executable.
func CaptureEvent(item capture.Item) automation.Event {
	event := automation.Event{
		Kind: automation.EventAdded, CardKey: "inbox:" + item.ID, ColumnID: "inbox",
		ColumnName: "Inbox", Title: item.Title, Origin: item.Origin,
		FrontMatter: frontMatterFor(item.NotePath),
	}
	if item.Reference != nil {
		event.LinkPlugin = item.Reference.PluginID
		event.LinkType = item.Reference.Payload["type"]
	}
	return event
}

// InboxRemovedEvent builds the committed removal event for an Inbox capture
// that left Active through a move. Copy never emits this event.
func InboxRemovedEvent(item capture.Item) automation.Event {
	event := CaptureEvent(item)
	event.Kind = automation.EventRemoved
	return event
}

// FilingEvent builds the committed destination event for a workflow or board
// filing. The board column identity includes the canonical path and numeric id.
func FilingEvent(result filing.Result, workflow markdown.Workflow) automation.Event {
	event := automation.Event{
		Kind: automation.EventAdded, Title: result.Item.Title, Origin: result.Item.Origin,
		FrontMatter: frontMatterFor(result.NotePath),
		LinkPlugin:  linkPlugin(result.Item),
	}
	if strings.TrimSpace(result.BoardPath) != "" {
		itemID := 0
		if result.BoardItemID != nil {
			itemID = *result.BoardItemID
		}
		path := filepath.Clean(result.BoardPath)
		event.CardKey = "board:" + path + "#" + strconv.Itoa(itemID)
		event.ColumnID = "board:" + path + "#" + strconv.Itoa(result.ColumnID)
		event.ColumnName = result.ColumnTitle
		event.ColumnOccurrence, event.ColumnOccurrences = boardColumnPositionAtPath(path, result.ColumnID, result.ColumnTitle)
		event.SourcePath = path
		if text, ok := boardItemTextAtPath(path, itemID); ok {
			event.CardText = text
		}
		return event
	}
	name := string(workflow)
	if strings.TrimSpace(result.Workflow) != "" {
		name = result.Workflow
	}
	event.CardKey = "workspace:" + result.MembershipID
	event.ColumnID = "workflow:" + name
	if parsed, ok := markdown.ParseWorkflow(name); ok {
		event.ColumnName = parsed.Label()
	} else {
		event.ColumnName = name
	}
	return event
}

func (h *Host) CaptureCommitted(committed ingress.Committed) error {
	outcome, err := h.DispatchCommitted(CaptureEvent(committed.Item), committed.Item.ID)
	if err != nil {
		return err
	}
	if outcome.Warning != "" {
		return errors.New(outcome.Warning)
	}
	return nil
}

func (h *Host) FilingCommitted(committed filing.Committed) error {
	events := []automation.Event{}
	if committed.Kind != "copy" {
		events = append(events, InboxRemovedEvent(committed.Result.Item))
	}
	events = append(events, FilingEvent(committed.Result, committed.Workflow))
	revision := committed.EventRevision()
	var firstErr error
	for _, event := range events {
		outcome, err := h.DispatchCommitted(event, revision)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if outcome.Warning != "" && firstErr == nil {
			firstErr = errors.New(outcome.Warning)
		}
	}
	return firstErr
}

func boardItemTextAtPath(path string, itemID int) (string, bool) {
	snapshot, err := safeio.Read(path)
	if err != nil {
		return "", false
	}
	board := markdown.ParseBoard(snapshot.Text)
	for _, column := range board.Columns {
		for _, item := range column.Cards {
			if item.ID == itemID {
				lines := append([]string{item.Text}, item.Details...)
				return strings.Join(lines, "\n"), true
			}
		}
	}
	return "", false
}

func frontMatterFor(path string) map[string]string {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return automation.FrontMatter(string(data))
}

func linkPlugin(item capture.Item) string {
	if item.Reference == nil {
		return ""
	}
	return item.Reference.PluginID
}
