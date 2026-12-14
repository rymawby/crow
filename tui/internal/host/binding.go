package host

import (
	"errors"
	"fmt"
	"strings"

	"crow/tui/internal/automation"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
	"crow/tui/internal/workspace"
)

// BindingReport is the read-only review surface for board-column rule
// selectors. It never enables, dispatches or rewrites automation.
type BindingReport struct {
	RulesPath      string
	RulesRevision  string
	ReviewRevision string
	Enabled        bool
	RulesError     string
	BoardRuleCount int
	Current        int
	Items          []automation.BindingReview
	Pending        []automation.PendingChange
	// Blocked explains why a rebind must wait, for example an external rule or
	// script edit that still needs its exact acknowledgment.
	Blocked string
}

// RebindOutcome reports the exact reviewed selector that was written.
type RebindOutcome struct {
	Status                Status
	Rule                  automation.Rule
	AcknowledgmentCarried bool
}

// ReviewRuleBindings resolves board-column rules against the current board
// files. Only readable local boards are read, and nothing is written.
func (h *Host) ReviewRuleBindings() (BindingReport, error) {
	ws, err := workspace.Load(h.workspacePath)
	if err != nil {
		return BindingReport{}, err
	}
	disk := h.readAutomation()
	status := h.previewAutomationStatus(ws, disk)
	report := BindingReport{
		RulesPath: h.rulesPath(), RulesRevision: status.RulesRevision,
		ReviewRevision: status.ReviewRevision(), Enabled: status.Enabled,
		RulesError: status.RulesError, Pending: status.Pending,
	}
	for _, change := range status.Pending {
		if change.Kind == automation.ChangeRules || change.Kind == automation.ChangeScript {
			report.Blocked = change.Message
			break
		}
	}
	if disk.rulesErr != nil {
		return report, nil
	}
	reviews := automation.ReviewBindings(disk.rules, h.bindingOutlines(disk.rules))
	report.BoardRuleCount = len(reviews)
	for _, review := range reviews {
		if review.State == automation.BindingCurrent {
			report.Current++
			continue
		}
		report.Items = append(report.Items, review)
	}
	return report, nil
}

// RebindRuleColumn rewrites one reviewed board-column selector. It requires the
// exact rules and board revisions the review displayed, refuses while an
// external rule or script edit awaits acknowledgment, and dispatches nothing.
// An already-enabled acknowledgment is carried forward only for the exact
// resulting revision; an unacknowledged workspace stays disabled.
func (h *Host) RebindRuleColumn(ruleID, expectedRulesRevision, boardPath, boardRevision string, targetColumnID int) (RebindOutcome, error) {
	if strings.TrimSpace(ruleID) == "" {
		return RebindOutcome{}, errors.New("a rebind needs a rule id")
	}
	if strings.TrimSpace(expectedRulesRevision) == "" {
		return RebindOutcome{}, errors.New("review the automation binding before rebinding it")
	}
	if _, err := h.EnsureBaseline(); err != nil {
		return RebindOutcome{}, err
	}
	disk := h.readAutomation()
	if disk.rulesErr != nil {
		return RebindOutcome{}, fmt.Errorf("the automation rules are not valid: %w", disk.rulesErr)
	}
	previousRevision := automation.Revision(disk.rulesText)
	if previousRevision != expectedRulesRevision {
		return RebindOutcome{}, errors.New("automation rules changed after review; inspect the binding again")
	}
	ws, err := workspace.Load(h.workspacePath)
	if err != nil {
		return RebindOutcome{}, err
	}
	for _, change := range h.pendingChanges(ws, disk) {
		if change.Kind == automation.ChangeRules || change.Kind == automation.ChangeScript {
			return RebindOutcome{}, errors.New("acknowledge the current automation rule and script changes before rebinding")
		}
	}
	rule, ok := disk.rules.Rule(ruleID)
	if !ok {
		return RebindOutcome{}, fmt.Errorf("no configured automation rule %q", ruleID)
	}
	selectorPath, _, ok := automation.ParseBoardSelector(rule.ColumnID)
	if !ok {
		return RebindOutcome{}, fmt.Errorf("rule %q does not bind a board column", ruleID)
	}
	if automation.CanonicalPath(selectorPath) != automation.CanonicalPath(boardPath) {
		return RebindOutcome{}, errors.New("the rule and the reviewed board no longer match")
	}
	snapshot, err := safeio.Read(boardPath)
	if err != nil {
		return RebindOutcome{}, fmt.Errorf("the reviewed board could not be read: %w", err)
	}
	if boardRevision == "" || snapshot.Revision.String() != boardRevision {
		return RebindOutcome{}, errors.New("the board changed after review; inspect the binding again")
	}
	if !markdown.IsKanbanBoard(snapshot.Text) {
		return RebindOutcome{}, errors.New("the reviewed file is not a marked Obsidian Kanban board")
	}
	columns := markdown.ParseBoard(snapshot.Text).Columns
	totals := map[string]int{}
	for _, column := range columns {
		totals[strings.TrimSpace(column.Title)]++
	}
	seen := map[string]int{}
	var target automation.ColumnChoice
	found := false
	for index, column := range columns {
		title := strings.TrimSpace(column.Title)
		seen[title]++
		if column.ID != targetColumnID {
			continue
		}
		target = automation.ColumnChoice{
			ID: column.ID, Title: column.Title, Position: index + 1,
			Occurrence: seen[title], Occurrences: totals[title], Cards: len(column.Cards),
		}
		found = true
		break
	}
	if !found {
		return RebindOutcome{}, errors.New("the chosen column is no longer in the board; inspect the binding again")
	}
	updatedText, updatedRule, err := automation.RebindColumn(disk.rulesText, ruleID, rule.ColumnID, target)
	if err != nil {
		return RebindOutcome{}, err
	}
	if _, err := safeio.Save(h.rulesPath(), updatedText, disk.rulesSnapshot.Revision); err != nil {
		if errors.Is(err, safeio.ErrChanged) {
			return RebindOutcome{}, errors.New("automation rules changed while rebinding; inspect the binding again")
		}
		return RebindOutcome{}, err
	}
	carried := false
	if err := workspace.Mutate(h.workspacePath, func(ws *workspace.Workspace) error {
		ack := ws.Automation.Acknowledgment
		if !ack.Enabled || ack.RulesRevision != previousRevision {
			return nil
		}
		if !sameRevisions(ack.ScriptRevisions, disk.scripts) {
			return nil
		}
		ws.Automation.Acknowledgment = automation.Acknowledge(updatedText, disk.scripts)
		carried = true
		return nil
	}); err != nil {
		return RebindOutcome{}, err
	}
	status, err := h.PreviewAutomationStatus()
	if err != nil {
		return RebindOutcome{}, err
	}
	return RebindOutcome{Status: status, Rule: updatedRule, AcknowledgmentCarried: carried}, nil
}

// bindingOutlines reads each distinct board a rule references. A board that
// cannot be read becomes an explicit unavailable review item instead of a
// guessed selector or a mass change.
func (h *Host) bindingOutlines(rules automation.RuleSet) map[string]automation.BoardOutline {
	outlines := map[string]automation.BoardOutline{}
	for _, rule := range rules.Rules {
		path, _, ok := automation.ParseBoardSelector(rule.ColumnID)
		if !ok {
			continue
		}
		key := automation.CanonicalPath(path)
		if _, seen := outlines[key]; seen {
			continue
		}
		outline := automation.BoardOutline{Path: key}
		snapshot, err := safeio.Read(path)
		switch {
		case err != nil:
			outline.Problem = err.Error()
		case !markdown.IsKanbanBoard(snapshot.Text):
			outline.Problem = "the file is not a marked Obsidian Kanban board"
		default:
			outline.Available = true
			outline.Revision = snapshot.Revision.String()
			for _, column := range markdown.ParseBoard(snapshot.Text).Columns {
				outline.Columns = append(outline.Columns, automation.ColumnOutline{
					ID: column.ID, Title: column.Title, Cards: len(column.Cards),
				})
			}
		}
		outlines[key] = outline
	}
	return outlines
}

// bindingChanges pauses stale board-column bindings so a shifted selector
// records a skipped run instead of matching a different column.
func (h *Host) bindingChanges(disk automationDisk) []automation.PendingChange {
	if disk.rulesErr != nil || len(disk.rules.Rules) == 0 {
		return nil
	}
	return automation.BindingChanges(automation.ReviewBindings(disk.rules, h.bindingOutlines(disk.rules)))
}

func sameRevisions(first, second map[string]string) bool {
	if len(first) != len(second) {
		return false
	}
	for path, revision := range first {
		if second[path] != revision {
			return false
		}
	}
	return true
}
