package ui

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"

	"crow/tui/internal/automation"
	"crow/tui/internal/display"
	"crow/tui/internal/filing"
	"crow/tui/internal/handoff"
	"crow/tui/internal/host"
	"crow/tui/internal/ingress"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
	"crow/tui/internal/workspace"
)

// automationHostWith builds the host boundary for tests and host integration.
// Injected executors keep UI tests free of live scripts and T3 processes.
func (m *Model) automationHostWith(scripts automation.ScriptExecutor, launcher automation.T3Launcher) (*host.Host, error) {
	if scripts == nil {
		scripts = m.automationScripts
	}
	if launcher == nil {
		launcher = m.automationLauncher
	}
	return host.Open(host.Options{
		WorkspacePath:  m.workspacePath,
		SessionRoot:    m.sessionRoot,
		Getenv:         os.Getenv,
		GOOS:           runtime.GOOS,
		Now:            m.now,
		ScriptExecutor: scripts,
		T3Launcher:     launcher,
	})
}

func (m *Model) automationHost() (*host.Host, error) {
	return m.automationHostWith(nil, nil)
}

// automationStatus is the settings/status surface for the terminal UI. It
// never enables automation; acknowledgment is a separate explicit action.
func (m *Model) automationStatus() (host.Status, error) {
	h, err := m.automationHost()
	if err != nil {
		return host.Status{}, err
	}
	return h.PreviewAutomationStatus()
}

func (m *Model) automationStatusLines() []string {
	status, err := m.automationStatus()
	if err != nil {
		return []string{"Automation unavailable: " + err.Error()}
	}
	state := "disabled until acknowledged"
	if status.RuleCount == 0 {
		state = "no rules configured"
	} else if status.Enabled {
		state = "enabled"
	}
	lines := []string{
		fmt.Sprintf("Automation %s · %d rule(s)", state, status.RuleCount),
		"Rules: " + display.SanitizeLine(status.RulesPath),
	}
	for _, change := range status.Pending {
		label := "Needs acknowledgment: "
		if change.Kind == automation.ChangeBinding {
			label = "Binding needs review: "
		}
		message := strings.TrimSpace(change.Message)
		if message == "" {
			message = "Automation changes need acknowledgment."
		}
		lines = append(lines, label+display.SanitizeLine(message))
	}
	for _, run := range status.ActiveRuns {
		line := fmt.Sprintf("In progress · %s · %s", run.RuleName, run.CardKey)
		if run.Message != "" {
			line += " · " + run.Message
		}
		lines = append(lines, display.SanitizeLine(line))
	}
	if status.RulesError != "" {
		lines = append(lines, "Rules error: "+display.SanitizeLine(status.RulesError))
	}
	return lines
}

// acknowledgeAutomation records permission for the exact valid revision the
// user reviewed and reloads the workspace.
func (m *Model) acknowledgeAutomation() error {
	h, err := m.automationHost()
	if err != nil {
		return err
	}
	status, err := h.AcknowledgeAutomation()
	if err != nil {
		return err
	}
	m.reloadWorkspaceFromDisk()
	m.setMessage("Acknowledged automation revision "+shortRevision(status.AcknowledgedRevision)+". New matching events may run.", false)
	return nil
}

// automationCaptureCommitted is the hook a capture caller installs on
// ingress.Service.Committed. It dispatches only after the durable Inbox commit.
func (m *Model) automationCaptureCommitted(committed ingress.Committed) error {
	h, err := m.automationHost()
	if err != nil {
		return err
	}
	outcome, err := h.DispatchCommitted(host.CaptureEvent(committed.Item), committed.Item.ID)
	if err != nil {
		return err
	}
	m.reloadWorkspaceFromDisk()
	if outcome.Duplicate {
		return nil
	}
	if len(outcome.Runs) > 0 {
		m.setMessage("Automation dispatched for the captured card.", false)
	}
	return nil
}

// automationFilingCommitted is the hook a filing caller installs on
// filing.ToWorkflowWithHook / ToBoardAtRevisionWithHook / CopyToBoard... A
// Copy emits only Destination Added; a move emits Inbox Removed and Destination
// Added after the destination write has durably committed.
func (m *Model) automationFilingCommitted(committed filing.Committed) error {
	h, err := m.automationHost()
	if err != nil {
		return err
	}
	events := []automation.Event{}
	if committed.Kind != "copy" {
		events = append(events, host.InboxRemovedEvent(committed.Result.Item))
	}
	events = append(events, host.FilingEvent(committed.Result, committed.Workflow))
	revision := committed.EventRevision()
	var firstErr error
	dispatched := false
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
		if !outcome.Duplicate && len(outcome.Runs) > 0 {
			dispatched = true
		}
	}
	m.reloadWorkspaceFromDisk()
	if firstErr != nil {
		return firstErr
	}
	if dispatched {
		if committed.Kind == "copy" {
			m.setMessage("Automation dispatched for the copied card.", false)
		} else {
			m.setMessage("Automation dispatched for the filed card.", false)
		}
	}
	return nil
}

// automationEventForSelection builds the committed event for the focused card
// or board task. Card and note text remain data bindings.
func (m *Model) automationEventForSelection() (automation.Event, bool) {
	if m.screen == ScreenBoard && m.board != nil {
		item := m.selectedBoardItem()
		if item == nil || m.board.selection.Col < 0 || m.board.selection.Col >= len(m.board.board.Columns) {
			return automation.Event{}, false
		}
		return boardAutomationEvent(m.board.path, m.board.board.Columns, m.board.board.Columns[m.board.selection.Col], *item), true
	}
	card := m.focusedCard()
	if card == nil {
		return automation.Event{}, false
	}
	return workspaceAutomationEvent(*card, card.Status), true
}

func workspaceAutomationEvent(card Card, status markdown.Workflow) automation.Event {
	return automation.Event{
		Kind: automation.EventAdded, CardKey: "workspace:" + card.Membership.ID,
		ColumnID: "workflow:" + string(status), ColumnName: status.Label(),
		Title: card.Projection.Title, Tags: append([]string(nil), card.Projection.Tags...),
		FrontMatter: automation.FrontMatter(card.Snapshot.Text),
	}
}

func boardAutomationEvent(path string, columns []markdown.Column, column markdown.Column, item markdown.Item) automation.Event {
	occurrence, occurrences := boardColumnPosition(columns, column.ID, column.Title)
	return automation.Event{
		Kind: automation.EventAdded, CardKey: handoff.BoardKey(path, item.ID),
		ColumnID:   "board:" + path + "#" + strconv.Itoa(column.ID),
		ColumnName: column.Title, Title: item.Text,
		ColumnOccurrence: occurrence, ColumnOccurrences: occurrences,
		SourcePath: path, CardText: boardItemAutomationText(item),
	}
}

func boardColumnPosition(columns []markdown.Column, columnID int, title string) (int, int) {
	title = strings.TrimSpace(title)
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
	return occurrence, total
}

func boardColumnPositionAtPath(path string, columnID int, title string) (int, int) {
	snapshot, err := safeio.Read(path)
	if err != nil || !markdown.IsKanbanBoard(snapshot.Text) {
		return 0, 0
	}
	return boardColumnPosition(markdown.ParseBoard(snapshot.Text).Columns, columnID, title)
}

func boardItemAutomationText(item markdown.Item) string {
	lines := make([]string, 0, 1+len(item.Details))
	lines = append(lines, item.Text)
	lines = append(lines, item.Details...)
	return strings.Join(lines, "\n")
}

func boardItemTextAtPath(path string, itemID int) (string, bool) {
	snapshot, err := safeio.Read(path)
	if err != nil {
		return "", false
	}
	for _, column := range markdown.ParseBoard(snapshot.Text).Columns {
		for _, item := range column.Cards {
			if item.ID == itemID {
				return boardItemAutomationText(item), true
			}
		}
	}
	return "", false
}

// dispatchAddedCardEvent runs committed destination rules for a newly created
// card. It is called only after the durable save succeeded.
func (m *Model) dispatchAddedCardEvent(event automation.Event) {
	if !m.ws.Automation.Acknowledgment.Enabled {
		return
	}
	h, err := m.automationHost()
	if err != nil {
		m.setMessage("Saved; automation could not start: "+err.Error(), true)
		return
	}
	outcome, err := h.DispatchCommitted(event, newID())
	if err != nil {
		m.setMessage("Saved; automation reported: "+err.Error(), true)
		return
	}
	m.reloadWorkspaceFromDisk()
	if outcome.Warning != "" {
		m.setMessage("Saved; automation reported: "+outcome.Warning, true)
	}
}

func (m *Model) dispatchBoardCardAdded(path string, columnID, itemID int) {
	if m.board == nil || !samePathish(m.board.path, path) {
		return
	}
	for _, column := range m.board.board.Columns {
		if column.ID != columnID {
			continue
		}
		for _, item := range column.Cards {
			if item.ID == itemID {
				m.dispatchAddedCardEvent(boardAutomationEvent(path, m.board.board.Columns, column, item))
				return
			}
		}
	}
}

func (m *Model) dispatchMoveEvents(source, destination automation.Event) {
	if !m.ws.Automation.Acknowledgment.Enabled {
		return
	}
	h, err := m.automationHost()
	if err != nil {
		m.setMessage("Move saved; automation could not start: "+err.Error(), true)
		return
	}
	// Both events refer to the card in its new position so any active
	// run still guards the card after it has left the previous column.
	source.CardKey = destination.CardKey
	source.Kind = automation.EventRemoved
	revision := newID()
	var warnings []string
	for _, event := range []automation.Event{source, destination} {
		outcome, err := h.DispatchCommitted(event, revision)
		if err != nil {
			warnings = append(warnings, err.Error())
		} else if outcome.Warning != "" {
			warnings = append(warnings, outcome.Warning)
		}
	}
	m.reloadWorkspaceFromDisk()
	if len(warnings) != 0 {
		m.setMessage("Move saved; automation reported: "+strings.Join(warnings, " · "), true)
	}
}

func (m *Model) dispatchBoardMove(source automation.Event, destination int, previousDestinationColumnID int) {
	columns := m.board.board.Columns
	if destination < 0 || destination >= len(columns) || len(columns[destination].Cards) == 0 {
		return
	}
	column := columns[destination]
	event := boardAutomationEvent(m.board.path, columns, column, column.Cards[0])
	if previousDestinationColumnID != column.ID {
		event.PreviousColumnID = "board:" + m.board.path + "#" + strconv.Itoa(previousDestinationColumnID)
	}
	m.dispatchMoveEvents(source, event)
}

// automationContextActions returns Space menu rows for the selected card. The
// caller appends these to contextActions and routes the IDs to
// runAutomationAction.
func (m *Model) automationContextActions() []actionItem {
	status, err := m.automationStatus()
	if err != nil {
		return []actionItem{{ID: "automation-status", Title: "Automation unavailable", Detail: err.Error(), Enabled: true}}
	}
	pending := bindingAcknowledgmentPending(status.Pending)
	detail := fmt.Sprintf("%d rule(s) · enabled", status.RuleCount)
	if !status.Enabled {
		detail = fmt.Sprintf("%d rule(s) · needs acknowledgment", status.RuleCount)
	}
	items := []actionItem{
		{ID: "automation-status", Title: "Automation status", Detail: detail, Enabled: true},
		{ID: "automation-rules", Title: "Rules and scripts…", Detail: "Inspect rules and edit plaintext sources", Enabled: true},
		{ID: "automation-acknowledge", Title: "Acknowledge automation changes…", Detail: status.RulesPath, Enabled: pending || !status.Enabled},
		{ID: "automation-bindings", Title: "Review column bindings…", Detail: bindingReviewDetail(status), Enabled: status.RulesError == ""},
	}
	event, ok := m.automationEventForSelection()
	if ok {
		for _, run := range status.ActiveRuns {
			if run.CardKey != event.CardKey || run.IsManual() {
				continue
			}
			items = append(items, actionItem{
				ID: "automation-complete:" + run.ID, Title: "Mark automation complete: " + run.RuleName,
				Detail: "Stops the movement guard; an external thread keeps running", Enabled: true,
			})
		}
	}
	if !ok || status.RulesError != "" {
		return items
	}
	h, err := m.automationHost()
	if err != nil {
		return items
	}
	rules, err := h.MatchingRules(event)
	if err != nil {
		return items
	}
	for _, rule := range rules {
		items = append(items, actionItem{
			ID: "automation-rerun:" + rule.ID, Title: "Run automation: " + rule.Name,
			Detail: "Runs the current configured rule for this card", Enabled: status.Enabled,
		})
	}
	return items
}

// runAutomationAction handles automation action IDs. It returns true when the
// ID belonged to this surface.
func (m *Model) runAutomationAction(id string) bool {
	switch {
	case id == "automation-status":
		m.setMessage(strings.Join(m.automationStatusLines(), " · "), false)
		return true
	case id == "automation-rules":
		m.openRuleReview()
		return true
	case id == "automation-bindings":
		m.openBindingReview()
		return true
	case id == "automation-acknowledge":
		status, err := m.automationStatus()
		if err != nil || status.RulesError != "" {
			if err != nil {
				m.setMessage(err.Error(), true)
			} else {
				m.setMessage(status.RulesError, true)
			}
			return true
		}
		body := fmt.Sprintf("Enable %d configured rule(s) from %s? Matching committed card events can run those scripts or start configured T3 actions. Rules revision %s; %d script revision(s).",
			status.RuleCount, display.SanitizeLine(status.RulesPath), shortRevision(status.RulesRevision), len(status.ScriptRevisions))
		m.confirm = &confirmState{title: "Acknowledge automation changes", body: body, action: "automation-allow:" + status.ReviewRevision()}
		m.mode = ModeConfirm
		return true
	case strings.HasPrefix(id, "automation-allow:"):
		h, err := m.automationHost()
		if err == nil {
			_, err = h.AcknowledgeReviewedAutomation(strings.TrimPrefix(id, "automation-allow:"))
		}
		if err != nil {
			m.setMessage("Automation could not be acknowledged: "+err.Error(), true)
			return true
		}
		m.reloadWorkspaceFromDisk()
		if m.rules != nil {
			_ = m.reloadRuleCatalog()
			m.mode = ModeRules
		}
		m.setMessage("Automation changes acknowledged. New matching events may run.", false)
		return true
	case strings.HasPrefix(id, "automation-complete:"):
		runID := strings.TrimPrefix(id, "automation-complete:")
		h, err := m.automationHost()
		if err != nil {
			m.setMessage(err.Error(), true)
			return true
		}
		changed, err := h.CompleteRun(runID)
		if err != nil {
			m.setMessage("The automation task could not be completed: "+err.Error(), true)
			return true
		}
		m.reloadWorkspaceFromDisk()
		if !changed {
			m.setMessage("That automation task was no longer active.", false)
			return true
		}
		m.setMessage("Marked the automation task complete. Any external thread keeps running.", false)
		return true
	case strings.HasPrefix(id, "automation-rerun:"):
		ruleID := strings.TrimPrefix(id, "automation-rerun:")
		event, ok := m.automationEventForSelection()
		if !ok {
			m.setMessage("Select a card before running an automation.", true)
			return true
		}
		h, err := m.automationHost()
		if err != nil {
			m.setMessage(err.Error(), true)
			return true
		}
		outcome, err := h.Rerun(event, ruleID)
		if err != nil {
			m.setMessage("Automation could not run: "+err.Error(), true)
			return true
		}
		m.reloadWorkspaceFromDisk()
		if len(outcome.Runs) == 0 {
			m.setMessage("An active or paused run already covers this card.", true)
			return true
		}
		for _, run := range outcome.Runs {
			if run.Message != "" {
				m.setMessage(display.SanitizeLine(run.RuleName+": "+run.Message), run.State == automation.RunFailed || run.State == automation.RunSkipped)
				return true
			}
		}
		m.setMessage("Automation ran for the selected card.", false)
		return true
	}
	return false
}

// automationBlocksMovement applies the existing movement guard to a card key.
func (m *Model) automationBlocksMovement(cardKey string) bool {
	h, err := m.automationHost()
	if err != nil {
		return false
	}
	return h.BlocksMovement(cardKey)
}

func shortRevision(revision string) string {
	if len(revision) > 12 {
		return revision[:12]
	}
	return revision
}

// blockMoveForActiveRun uses durable state because another Crow process may
// have launched a run since this board view was loaded. Detached board runs
// do not block movement of a different task at the same line number.
func (m *Model) blockMoveForActiveRun() bool {
	target, ok := m.t3SelectionTarget()
	if !ok {
		return false
	}
	ws, err := workspace.Load(m.workspacePath)
	if err != nil {
		m.setMessage("Could not check active runs: "+err.Error(), true)
		return true
	}
	if len(ws.Automation.AttachedRuns(target.CardKey, target.CardTitle, target.CardRevision)) == 0 {
		return false
	}
	m.setMessage("An automation or T3 Code run is in progress; movement is blocked.", true)
	return true
}
