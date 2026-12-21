package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/automation"
	"crow/tui/internal/display"
	"crow/tui/internal/host"
)

// bindingState is the explicit review and rebind surface for board-column rule
// selectors. Opening it and cancelling either step changes nothing.
type bindingState struct {
	report       host.BindingReport
	cursor       int
	choosing     bool
	item         automation.BindingReview
	choiceCursor int
	target       *bindingTarget
	err          string
}

// bindingTarget is the exact reviewed choice held while the confirmation is
// open. It is discarded when the user cancels.
type bindingTarget struct {
	ruleID        string
	ruleName      string
	ruleRevision  string
	boardPath     string
	boardRevision string
	column        automation.ColumnChoice
}

// openBindingReview shows rules whose board-column selectors no longer resolve
// to the heading they record. It never enables or dispatches automation.
func (m *Model) openBindingReview() {
	h, err := m.automationHost()
	if err != nil {
		m.setMessage("Automation bindings could not be reviewed: "+err.Error(), true)
		return
	}
	report, err := h.ReviewRuleBindings()
	if err != nil {
		m.setMessage("Automation bindings could not be reviewed: "+err.Error(), true)
		return
	}
	if report.RulesError != "" {
		m.setMessage("Automation bindings cannot be reviewed: "+display.SanitizeLine(report.RulesError), true)
		return
	}
	if report.BoardRuleCount == 0 {
		m.setMessage("No board-column automation rules are configured. Nothing was changed.", false)
		return
	}
	if len(report.Items) == 0 {
		m.setMessage(fmt.Sprintf("All %d board-column rule binding(s) resolve to their recorded headings. Nothing was changed.", report.Current), false)
		return
	}
	m.bindings = &bindingState{report: report}
	m.mode = ModeBindings
	m.setMessage(fmt.Sprintf("%d board-column binding(s) need review; no rule was changed or run.", len(report.Items)), false)
}

func (m *Model) handleBindingKey(msg tea.KeyPressMsg) tea.Cmd {
	state := m.bindings
	if state == nil {
		m.mode = ModeNormal
		return nil
	}
	if state.choosing {
		return m.handleBindingChoiceKey(state, msg)
	}
	items := state.report.Items
	if len(items) == 0 {
		m.bindings = nil
		m.mode = ModeNormal
		return nil
	}
	switch {
	case msg.Code == tea.KeyEscape || msg.Text == "q":
		m.bindings = nil
		m.mode = ModeNormal
		m.setMessage("Closed the binding review; the automation rules were not changed.", false)
	case msg.Code == tea.KeyUp || msg.Text == "k":
		state.cursor = (state.cursor - 1 + len(items)) % len(items)
	case msg.Code == tea.KeyDown || msg.Text == "j":
		state.cursor = (state.cursor + 1) % len(items)
	case msg.Code == tea.KeyEnter:
		if state.report.Blocked != "" {
			state.err = state.report.Blocked
			m.setMessage("Acknowledge the current automation changes before rebinding a column.", true)
			return nil
		}
		item := items[clamp(state.cursor, 0, len(items)-1)]
		if item.State == automation.BindingUnavailable {
			state.err = item.Reason
			m.setMessage("That board cannot be read now; no column was chosen.", true)
			return nil
		}
		if len(item.Columns) == 0 {
			state.err = "This board has no columns to bind."
			m.setMessage(state.err, true)
			return nil
		}
		state.item = item
		state.choosing = true
		state.err = ""
		state.choiceCursor = 0
		for index, column := range item.Columns {
			if item.SuggestedID >= 0 && column.ID == item.SuggestedID {
				state.choiceCursor = index
				break
			}
		}
	}
	return nil
}

func (m *Model) handleBindingChoiceKey(state *bindingState, msg tea.KeyPressMsg) tea.Cmd {
	choices := state.item.Columns
	if len(choices) == 0 {
		state.choosing = false
		state.err = "This board has no columns to bind."
		return nil
	}
	switch {
	case msg.Code == tea.KeyEscape || msg.Text == "q":
		state.choosing = false
		state.err = ""
		m.setMessage("Cancelled the column choice; the automation rules were not changed.", false)
	case msg.Code == tea.KeyUp || msg.Text == "k":
		state.choiceCursor = (state.choiceCursor - 1 + len(choices)) % len(choices)
	case msg.Code == tea.KeyDown || msg.Text == "j":
		state.choiceCursor = (state.choiceCursor + 1) % len(choices)
	case msg.Text >= "1" && msg.Text <= "9":
		index := int(msg.Text[0] - '1')
		if index < len(choices) {
			state.choiceCursor = index
		}
	case msg.Code == tea.KeyEnter:
		choice := choices[clamp(state.choiceCursor, 0, len(choices)-1)]
		m.openBindingConfirm(state, choice)
	}
	return nil
}

// openBindingConfirm asks for the exact selector change. The confirmation body
// states that nothing runs and whether automation stays enabled.
func (m *Model) openBindingConfirm(state *bindingState, choice automation.ColumnChoice) {
	item := state.item
	enablement := "Automation stays disabled until the rules are acknowledged."
	if state.report.Enabled && !bindingAcknowledgmentPending(state.report.Pending) {
		enablement = "Automation stays enabled for this exact reviewed rules revision."
	}
	body := fmt.Sprintf("Rebind %q from %s to %s?\n\nOnly that rule's column selector and recorded heading change. No automation runs and no event is dispatched. %s",
		item.RuleName, item.Selector, choice.Label(), enablement)
	if item.SuggestedID < 0 {
		body += "\nCrow did not choose for you: the recorded heading is ambiguous or missing."
	}
	state.target = &bindingTarget{
		ruleID: item.RuleID, ruleName: item.RuleName,
		ruleRevision: state.report.RulesRevision,
		boardPath:    item.BoardPath, boardRevision: item.BoardRevision,
		column: choice,
	}
	m.confirm = &confirmState{title: "Rebind automation column", body: body, action: "automation-rebind"}
	m.mode = ModeConfirm
}

func (m *Model) applyBindingRebind() tea.Cmd {
	state := m.bindings
	if state == nil || state.target == nil {
		m.mode = ModeNormal
		return nil
	}
	target := state.target
	state.target = nil
	label := target.column.Label()
	h, err := m.automationHost()
	if err != nil {
		m.failBindingRebind(state, err)
		return nil
	}
	outcome, err := h.RebindRuleColumn(target.ruleID, target.ruleRevision, target.boardPath, target.boardRevision, target.column.ID)
	if err != nil {
		m.failBindingRebind(state, err)
		return nil
	}
	m.bindings = nil
	m.mode = ModeNormal
	m.reloadWorkspaceFromDisk()
	note := "Automation stays enabled for this exact revision."
	if !outcome.AcknowledgmentCarried {
		if outcome.Status.Enabled {
			note = "Automation stays enabled for its acknowledged revision."
		} else {
			note = "Automation stays disabled until the rules are acknowledged."
		}
	}
	remaining := 0
	for _, change := range outcome.Status.Pending {
		if change.Kind == automation.ChangeBinding {
			remaining++
		}
	}
	suffix := ""
	if remaining > 0 {
		suffix = fmt.Sprintf(" %d other binding(s) still need review.", remaining)
	}
	m.setMessage(fmt.Sprintf("Rebound %q to %s. No automation ran. %s%s", target.ruleName, label, note, suffix), false)
	return nil
}

// failBindingRebind keeps the reviewed choice visible and refreshes the report
// so a changed revision must be reviewed again rather than retried blindly.
func (m *Model) failBindingRebind(state *bindingState, err error) {
	state.err = err.Error()
	m.mode = ModeBindings
	m.setMessage("The automation column change did not complete: "+err.Error(), true)
	h, hostErr := m.automationHost()
	if hostErr != nil {
		return
	}
	report, reportErr := h.ReviewRuleBindings()
	if reportErr != nil {
		return
	}
	state.report = report
	state.choosing = false
	if len(report.Items) == 0 {
		m.bindings = nil
		m.mode = ModeNormal
		m.setMessage("The binding review is now up to date.", false)
		return
	}
	state.cursor = clamp(state.cursor, 0, len(report.Items)-1)
}

func bindingAcknowledgmentPending(changes []automation.PendingChange) bool {
	for _, change := range changes {
		switch change.Kind {
		case automation.ChangeRules, automation.ChangeScript:
			return true
		}
	}
	return false
}

// bindingReviewDetail summarizes stale board-column selectors for the menu
// without reading the boards again.
func bindingReviewDetail(status host.Status) string {
	count := 0
	for _, change := range status.Pending {
		if change.Kind == automation.ChangeBinding {
			count++
		}
	}
	if count == 0 {
		return "Review board selectors"
	}
	return fmt.Sprintf("%d need review", count)
}

func bindingStateLabel(state automation.BindingState) string {
	switch state {
	case automation.BindingShifted:
		return "heading moved"
	case automation.BindingAmbiguous:
		return "duplicate headings"
	case automation.BindingUnresolved:
		return "not resolved"
	case automation.BindingUnavailable:
		return "board unavailable"
	default:
		return string(state)
	}
}

// compactBindingSelector shortens the board path inside a reviewed selector
// while keeping its kind and column identity intact.
func compactBindingSelector(selector string) string {
	rest, ok := strings.CutPrefix(selector, "board:")
	if !ok {
		return selector
	}
	if path, id, found := strings.Cut(rest, "#"); found {
		return "board:" + homePath(path) + "#" + id
	}
	return "board:" + homePath(rest)
}

func (m *Model) renderBindings() string {
	state := m.bindings
	if state == nil {
		return m.frame("Crow · Rule bindings", "No binding review is open.", "", "esc close")
	}
	if state.choosing {
		return m.renderBindingChooser(state)
	}
	var body strings.Builder
	body.WriteString("✦ Bindings needing review\n\n")
	body.WriteString(fmt.Sprintf("%d need review · %d resolve to their recorded heading\n\n", len(state.report.Items), state.report.Current))
	cursor := clamp(state.cursor, 0, max(0, len(state.report.Items)-1))
	for index, item := range state.report.Items {
		marker := "  "
		if index == cursor {
			marker = "▶ "
		}
		line := fmt.Sprintf("%s! %s · %s", marker, display.SanitizeLine(item.RuleName), bindingStateLabel(item.State))
		body.WriteString(line + "\n")
		body.WriteString("    selector: " + display.SanitizeLine(compactBindingSelector(item.Selector)) + "\n")
		if item.ResolvedTitle != "" {
			resolved := fmt.Sprintf("%q", display.SanitizeLine(item.ResolvedTitle))
			if item.ResolvedOccurrences > 1 {
				resolved += fmt.Sprintf(" (%d of %d)", item.ResolvedOccurrence, item.ResolvedOccurrences)
			}
			body.WriteString("    now resolves to " + resolved + "\n")
		}
		body.WriteString("    ! " + display.SanitizeLine(item.Reason) + "\n")
		body.WriteString("    path: " + display.SanitizeLine(homePath(item.BoardPath)) + "\n")
	}
	if state.err != "" {
		body.WriteString("\n! " + display.SanitizeLine(state.err) + "\n")
	}
	if state.report.Blocked != "" {
		body.WriteString("\n! Rebinding is blocked: " + display.SanitizeLine(state.report.Blocked) + "\n")
	}
	body.WriteString("\nNothing changes until a column and the confirmation are chosen explicitly.")
	return m.frame("Crow · Rule bindings", "Stale selectors pause their rule; they never dispatch a guessed column.", body.String(), "↑↓ move   enter choose column   esc close")
}

func (m *Model) renderBindingChooser(state *bindingState) string {
	var body strings.Builder
	item := state.item
	body.WriteString("✦ Choose the column for rule " + display.SanitizeLine(item.RuleName) + "\n\n")
	body.WriteString("! " + display.SanitizeLine(item.Reason) + "\n\n")
	choices := item.Columns
	cursor := clamp(state.choiceCursor, 0, max(0, len(choices)-1))
	visible := max(1, m.bodyHeight()-6)
	start := 0
	if cursor >= visible {
		start = cursor - visible + 2
	}
	for index := start; index < min(start+visible, len(choices)); index++ {
		column := choices[index]
		marker := "  "
		if index == cursor {
			marker = "▶ "
		}
		line := marker + column.Label()
		if column.ID == item.ColumnID {
			line += "  (current selector)"
		}
		if item.SuggestedID >= 0 && column.ID == item.SuggestedID {
			line += "  (only heading match)"
		}
		line += fmt.Sprintf("  · %d card(s)", column.Cards)
		body.WriteString(line + "\n")
	}
	if state.err != "" {
		body.WriteString("\n" + display.SanitizeLine(state.err) + "\n")
	}
	body.WriteString("\nDuplicate headings keep their occurrence. Crow does not guess: choose the column and confirm.")
	return m.frame("Crow · Rebind column", fmt.Sprintf("Board revision %s · rules revision %s · nothing is written yet", shortRevision(item.BoardRevision), shortRevision(state.report.RulesRevision)), body.String(), "↑↓ move   1-9 jump   enter choose   esc back")
}
