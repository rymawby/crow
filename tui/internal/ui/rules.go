package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/automation"
	"crow/tui/internal/display"
	"crow/tui/internal/host"
	"crow/tui/internal/safeio"
)

// ruleReviewState is the keyboard-accessible configuration surface. It only
// reads the catalog until the user starts an explicitly confirmed edit.
type ruleReviewState struct {
	catalog      host.RuleCatalog
	cursor       int
	choosing     bool
	choices      []host.RuleColumnChoice
	choiceCursor int
	edit         *ruleEditTarget
}

// ruleEditTarget is the exact reviewed change held while its confirmation is
// open. It is discarded when the user cancels.
type ruleEditTarget struct {
	kind     string
	ruleID   string
	ruleName string
	revision string
	enabled  bool
	offset   int
	choice   host.RuleColumnChoice
}

// automationEditState holds the exact reviewed rules document while the
// external editor runs. The live rules file is never the editor target, so an
// unfinished edit cannot become executable configuration. Scripts use the
// in-app split editor instead.
type automationEditState struct {
	kind          string
	targetPath    string
	draftPath     string
	revision      string
	baseline      string
	rulesRevision string
	label         string
}

// openRuleReview shows the configured rules and their resolved scripts. It
// never acknowledges, enables or dispatches anything.
func (m *Model) openRuleReview() {
	if err := m.reloadRuleCatalog(); err != nil {
		m.setMessage("Automation rules could not be read: "+err.Error(), true)
		return
	}
	m.mode = ModeRules
	switch {
	case m.rules.catalog.RulesError != "":
		m.setMessage("Automation rules need attention: "+display.SanitizeLine(m.rules.catalog.RulesError), true)
	case len(m.rules.catalog.Rules) == 0:
		m.setMessage("No automation rules are configured. Press e to edit the plaintext rules document.", false)
	default:
		m.setMessage(fmt.Sprintf("%d rule(s). Inspecting or editing this screen never runs a script.", len(m.rules.catalog.Rules)), false)
	}
}

func (m *Model) reloadRuleCatalog() error {
	h, err := m.automationHost()
	if err != nil {
		return err
	}
	catalog, err := h.RuleCatalog()
	if err != nil {
		return err
	}
	if m.rules == nil {
		m.rules = &ruleReviewState{}
	}
	m.rules.catalog = catalog
	m.rules.cursor = clamp(m.rules.cursor, 0, max(0, len(catalog.Rules)-1))
	return nil
}

func (m *Model) selectedRuleView() (host.RuleView, bool) {
	if m.rules == nil || len(m.rules.catalog.Rules) == 0 {
		return host.RuleView{}, false
	}
	return m.rules.catalog.Rules[clamp(m.rules.cursor, 0, len(m.rules.catalog.Rules)-1)], true
}

// selectRuleByID keeps the keyboard cursor on the rule the user just changed,
// even when the edit reordered the list underneath it.
func (m *Model) selectRuleByID(ruleID string) {
	if m.rules == nil {
		return
	}
	for index, view := range m.rules.catalog.Rules {
		if view.Rule.ID == ruleID {
			m.rules.cursor = index
			return
		}
	}
}

func (m *Model) handleRuleKey(msg tea.KeyPressMsg) tea.Cmd {
	state := m.rules
	if state == nil {
		m.mode = ModeNormal
		return nil
	}
	if state.choosing {
		m.handleRuleChoiceKey(msg)
		return nil
	}
	switch {
	case msg.Code == tea.KeyEscape || msg.Text == "q":
		m.rules = nil
		m.mode = ModeNormal
		m.setMessage("Closed the automation rules review. Nothing was changed or run.", false)
	case msg.Code == tea.KeyUp || msg.Text == "k":
		state.cursor = (state.cursor - 1 + max(1, len(state.catalog.Rules))) % max(1, len(state.catalog.Rules))
	case msg.Code == tea.KeyDown || msg.Text == "j":
		state.cursor = (state.cursor + 1) % max(1, len(state.catalog.Rules))
	case msg.Text == "r":
		if err := m.reloadRuleCatalog(); err != nil {
			m.setMessage("Automation rules could not be reread: "+err.Error(), true)
			return nil
		}
		m.setMessage("Reread the rules and scripts from disk. Nothing ran.", false)
	case msg.Text == "e":
		return m.beginRulesEdit()
	case msg.Code == tea.KeyEnter || msg.Text == "s":
		return m.beginScriptSplit()
	case msg.Text == "t":
		m.openRuleToggleConfirm()
	case msg.Text == "J":
		m.openRuleMoveConfirm(1)
	case msg.Text == "K":
		m.openRuleMoveConfirm(-1)
	case msg.Text == "c":
		m.beginRuleColumnChoice()
	case msg.Text == "d":
		if m.automationEdit == nil {
			m.setMessage("No retained automation draft is open.", false)
			return nil
		}
		m.discardAutomationDraft()
		m.setMessage("Discarded the retained automation draft. The live source was not changed.", false)
		return nil
	case msg.Text == "a":
		m.runAutomationAction("automation-acknowledge")
		return nil
	}
	return nil
}

func (m *Model) ruleEditReady() (host.RuleView, bool) {
	if m.rules == nil || m.rules.catalog.RulesError != "" {
		if m.rules != nil && m.rules.catalog.RulesError != "" {
			m.setMessage("Automation rules need attention before they can be changed: "+display.SanitizeLine(m.rules.catalog.RulesError), true)
		}
		return host.RuleView{}, false
	}
	view, ok := m.selectedRuleView()
	if !ok {
		m.setMessage("Select a configured rule first.", true)
		return host.RuleView{}, false
	}
	return view, true
}

func (m *Model) openRuleToggleConfirm() {
	view, ok := m.ruleEditReady()
	if !ok {
		return
	}
	target := !view.Rule.Enabled
	action := "Enable"
	if !target {
		action = "Disable"
	}
	body := fmt.Sprintf("%s rule %q?\n\nOnly that rule's enabled flag changes in the plaintext rules document. "+
		"The new revision stays unacknowledged, so automation remains paused until you acknowledge it explicitly. "+
		"Nothing runs when this is saved.", action, view.Rule.Name)
	m.rules.edit = &ruleEditTarget{
		kind: "toggle", ruleID: view.Rule.ID, ruleName: view.Rule.Name,
		revision: m.rules.catalog.RulesRevision, enabled: target,
	}
	m.confirm = &confirmState{title: action + " automation rule", body: body, action: "automation-rule-toggle"}
	m.mode = ModeConfirm
}

func (m *Model) openRuleMoveConfirm(offset int) {
	view, ok := m.ruleEditReady()
	if !ok {
		return
	}
	direction := "down"
	if offset < 0 {
		direction = "up"
	}
	body := fmt.Sprintf("Move rule %q one position %s in configured order?\n\n"+
		"Only the rule order changes in the plaintext rules document. The new revision stays unacknowledged "+
		"and nothing runs when this is saved.", view.Rule.Name, direction)
	m.rules.edit = &ruleEditTarget{
		kind: "move", ruleID: view.Rule.ID, ruleName: view.Rule.Name,
		revision: m.rules.catalog.RulesRevision, offset: offset,
	}
	m.confirm = &confirmState{title: "Reorder automation rule", body: body, action: "automation-rule-move"}
	m.mode = ModeConfirm
}

// beginRuleColumnChoice opens the ordered list of stable column identities
// discovered in the workspace and its locally known boards.
func (m *Model) beginRuleColumnChoice() {
	view, ok := m.ruleEditReady()
	if !ok {
		return
	}
	h, err := m.automationHost()
	if err != nil {
		m.setMessage("Automation is unavailable: "+err.Error(), true)
		return
	}
	choices, err := h.RuleColumnChoices()
	if err != nil {
		m.setMessage("Available columns could not be read: "+err.Error(), true)
		return
	}
	if len(choices) == 0 {
		m.setMessage("No columns are available to assign. Nothing was changed.", true)
		return
	}
	m.rules.choosing = true
	m.rules.choices = choices
	m.rules.choiceCursor = 0
	for index, choice := range choices {
		if ruleChoiceIsCurrent(view.Rule, choice) {
			m.rules.choiceCursor = index
			break
		}
	}
	m.setMessage("Choose a column for "+display.SanitizeLine(view.Rule.Name)+". Nothing is written until you confirm.", false)
}

func (m *Model) handleRuleChoiceKey(msg tea.KeyPressMsg) {
	state := m.rules
	if state == nil || len(state.choices) == 0 {
		if state != nil {
			state.choosing = false
		}
		return
	}
	choices := state.choices
	switch {
	case msg.Code == tea.KeyEscape || msg.Text == "q":
		state.choosing = false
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
		m.openRuleAssignConfirm(choice)
	}
}

func (m *Model) openRuleAssignConfirm(choice host.RuleColumnChoice) {
	view, ok := m.ruleEditReady()
	if !ok {
		return
	}
	m.rules.choosing = false
	body := fmt.Sprintf("Assign rule %q to %s?\n\nOnly that rule's column identity, recorded name and scope change. "+
		"Existing events are not replayed and nothing runs. The new revision stays unacknowledged until you acknowledge it explicitly.",
		view.Rule.Name, display.SanitizeLine(choice.Label))
	m.rules.edit = &ruleEditTarget{
		kind: "assign", ruleID: view.Rule.ID, ruleName: view.Rule.Name,
		revision: m.rules.catalog.RulesRevision, choice: choice,
	}
	m.confirm = &confirmState{title: "Assign automation column", body: body, action: "automation-rule-assign"}
	m.mode = ModeConfirm
}

// applyRuleEdit writes the exact confirmed change through the host boundary.
// It never acknowledges the resulting revision or dispatches an event.
func (m *Model) applyRuleEdit() tea.Cmd {
	state := m.rules
	if state == nil || state.edit == nil {
		m.mode = ModeRules
		return nil
	}
	target := state.edit
	state.edit = nil
	state.choosing = false
	h, err := m.automationHost()
	if err == nil {
		switch target.kind {
		case "toggle":
			_, err = h.SetRuleEnabled(target.ruleID, target.revision, target.enabled)
		case "move":
			_, err = h.MoveRule(target.ruleID, target.revision, target.offset)
		case "assign":
			_, err = h.AssignRuleColumn(target.ruleID, target.revision, target.choice)
		default:
			err = fmt.Errorf("unknown automation rule edit")
		}
	}
	m.mode = ModeRules
	if err != nil {
		_ = m.reloadRuleCatalog()
		switch {
		case errors.Is(err, safeio.ErrChanged):
			m.setMessage("The automation rules changed on disk while this screen was open. The external version was not overwritten; review the rules again.", true)
		case errors.Is(err, automation.ErrRuleEditNoChange):
			m.setMessage("That rule already has the requested setting. Nothing was written.", false)
		case errors.Is(err, automation.ErrRuleEditBoundary):
			m.setMessage("That rule is already at the edge of its configured order. Nothing was written.", false)
		default:
			m.setMessage("The automation rule was not changed: "+display.SanitizeLine(err.Error()), true)
		}
		return nil
	}
	_ = m.reloadRuleCatalog()
	m.selectRuleByID(target.ruleID)
	note := "Saved the automation rules change. No automation ran."
	switch target.kind {
	case "toggle":
		stateLabel := "enabled"
		if !target.enabled {
			stateLabel = "disabled"
		}
		note = fmt.Sprintf("Rule %q is %s in the saved document. No automation ran; acknowledge the new revision before affected rules launch.", target.ruleName, stateLabel)
	case "move":
		note = fmt.Sprintf("Moved rule %q in configured order. No automation ran; acknowledge the new revision before affected rules launch.", target.ruleName)
	case "assign":
		note = fmt.Sprintf("Assigned rule %q to %s. No automation ran; acknowledge the new revision before affected rules launch.", target.ruleName, display.SanitizeLine(target.choice.Label))
	}
	m.setMessage(note, false)
	return nil
}

func (m *Model) beginRulesEdit() tea.Cmd {
	if m.automationEdit != nil {
		m.setMessage("A retained automation draft is kept at "+display.SanitizeLine(m.automationEdit.draftPath)+". Press d to discard it before opening another source.", true)
		return nil
	}
	h, err := m.automationHost()
	if err != nil {
		m.setMessage("Automation rules could not be opened: "+err.Error(), true)
		return nil
	}
	settings, err := h.Settings()
	if err != nil {
		m.setMessage("Automation rules could not be opened: "+err.Error(), true)
		return nil
	}
	path := settings.RulesPath
	text := "version: 1\nrules: []\n"
	baseline := ""
	revision := ""
	snapshot, readErr := safeio.Read(path)
	switch {
	case readErr == nil:
		text, baseline, revision = snapshot.Text, snapshot.Text, snapshot.Revision.String()
	case !errors.Is(readErr, os.ErrNotExist):
		m.setMessage("Automation rules could not be opened: "+readErr.Error(), true)
		return nil
	}
	draft, err := m.createAutomationDraft("automation-rules-*.yaml", text)
	if err != nil {
		m.setMessage("The automation rules draft could not be created: "+err.Error(), true)
		return nil
	}
	m.automationEdit = &automationEditState{
		kind: "rules", targetPath: path, draftPath: draft,
		revision: revision, baseline: baseline, label: filepath.Base(path),
	}
	m.setMessage("Editing the automation rules in $VISUAL or $EDITOR. Saving does not enable or run automation.", false)
	return m.editor(draft)
}

func (m *Model) createAutomationDraft(pattern, content string) (string, error) {
	file, err := os.CreateTemp(m.draftsDir, pattern)
	if err != nil {
		return "", err
	}
	name := file.Name()
	cleanup := func() {
		file.Close()
		_ = os.Remove(name)
	}
	if err := file.Chmod(0o600); err != nil {
		cleanup()
		return "", err
	}
	if _, err := file.WriteString(content); err != nil {
		cleanup()
		return "", err
	}
	if err := file.Sync(); err != nil {
		cleanup()
		return "", err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}

// finishAutomationEdit applies the reviewed draft only when the live source
// still matches the exact revision that was opened. A saved revision stays
// pending until an explicit acknowledgment, and nothing is dispatched here.
func (m *Model) finishAutomationEdit(editorErr error) tea.Cmd {
	edit := m.automationEdit
	if edit == nil {
		return nil
	}
	if editorErr != nil {
		m.setMessage("Editor failed: "+editorErr.Error()+". The draft is kept at "+display.SanitizeLine(edit.draftPath)+".", true)
		return nil
	}
	draft, err := safeio.Read(edit.draftPath)
	if err != nil {
		m.setMessage("The automation draft could not be read: "+err.Error()+". It remains at "+display.SanitizeLine(edit.draftPath)+".", true)
		return nil
	}
	text := safeio.PreservingLineEndings(draft.Text, edit.baseline)
	if safeio.EquivalentEditorText(text, edit.baseline) {
		m.discardAutomationDraft()
		_ = m.reloadRuleCatalog()
		m.mode = ModeRules
		m.setMessage("No changes to save. Nothing was run.", false)
		return nil
	}
	h, err := m.automationHost()
	if err != nil {
		m.setMessage("Automation is unavailable: "+err.Error()+". The draft is kept at "+display.SanitizeLine(edit.draftPath)+".", true)
		return nil
	}
	var status host.Status
	switch edit.kind {
	case "rules":
		status, err = h.SaveAutomationRules(text, edit.revision)
	default:
		err = errors.New("unknown automation draft type")
	}
	if err != nil {
		_ = m.reloadRuleCatalog()
		m.mode = ModeRules
		switch {
		case errors.Is(err, safeio.ErrChanged):
			m.setMessage("The automation source changed on disk while editing. The draft was kept at "+display.SanitizeLine(edit.draftPath)+" and the external version was not overwritten.", true)
		default:
			m.setMessage("The automation edit was not saved: "+err.Error()+". The draft is kept at "+display.SanitizeLine(edit.draftPath)+".", true)
		}
		return nil
	}
	m.discardAutomationDraft()
	_ = m.reloadRuleCatalog()
	m.mode = ModeRules
	note := "Saved " + edit.label + ". No automation ran."
	if status.Enabled {
		note += " Acknowledge the new revision before affected rules launch."
	} else {
		note += " Automation stays disabled until the rules and scripts are acknowledged."
	}
	m.setMessage(note, false)
	return nil
}

func (m *Model) discardAutomationDraft() {
	if m.automationEdit == nil {
		return
	}
	_ = os.Remove(m.automationEdit.draftPath)
	m.automationEdit = nil
}

func (m *Model) renderRules() string {
	state := m.rules
	if state == nil {
		return m.frame("Crow · Automation rules", "No rules review is open.", "", "esc close")
	}
	if state.choosing {
		return m.renderRuleChooser(state)
	}
	catalog := state.catalog
	var body strings.Builder
	stateText := "enabled"
	switch {
	case catalog.RulesError != "":
		stateText = "invalid rules"
	case !catalog.Enabled:
		stateText = "disabled until acknowledged"
	case len(catalog.Pending) > 0:
		stateText = "changes need acknowledgment"
	}
	body.WriteString("✦ Configured automations\n")
	if m.bodyHeight() >= 14 {
		body.WriteString("\n")
	}
	body.WriteString("Rules: " + display.SanitizeLine(catalog.RulesPath) + "\n")
	stateMarker := "✓ "
	if stateText != "enabled" {
		stateMarker = "! "
	}
	body.WriteString("Revision " + shortRevision(catalog.RulesRevision) + " · " + stateMarker + stateText + "\n")
	if len(catalog.Pending) > 0 {
		body.WriteString("✦ Pending acknowledgment\n")
	}
	for _, change := range catalog.Pending {
		message := strings.TrimSpace(change.Message)
		if message == "" {
			message = "Automation changes need acknowledgment."
		}
		body.WriteString("! " + display.SanitizeLine(message) + "\n")
	}
	if catalog.RulesError != "" {
		body.WriteString("! Rules error: " + display.SanitizeLine(catalog.RulesError) + "\n")
	}
	if m.bodyHeight() >= 14 {
		body.WriteString("\n")
	}
	if len(catalog.Rules) == 0 {
		body.WriteString("✦ No rules configured\n")
		body.WriteString("Press e to edit the plaintext rules document.\n")
	} else {
		body.WriteString("✦ Rules\n")
	}
	cursor := clamp(state.cursor, 0, max(0, len(catalog.Rules)-1))
	visible := max(1, m.bodyHeight()-10)
	start := 0
	if cursor >= visible {
		start = cursor - visible + 2
	}
	for index := start; index < min(start+visible, len(catalog.Rules)); index++ {
		view := catalog.Rules[index]
		marker := "  "
		if index == cursor {
			marker = "▶ "
		}
		state := "✓"
		if !view.Rule.Enabled || len(view.Pending) > 0 || view.ScriptPending {
			state = "!"
		}
		line := marker + state + " " + display.SanitizeLine(view.Rule.Name)
		line += " · " + display.SanitizeLine(view.Rule.ColumnID)
		line += " · " + string(view.Rule.Event)
		line += " · " + ruleActionLabel(view.Rule)
		line += fmt.Sprintf(" · order %d", view.Rule.Order)
		if !view.Rule.Enabled {
			line += " · disabled"
		}
		if len(view.Pending) > 0 || view.ScriptPending {
			line += " · needs acknowledgment"
		}
		body.WriteString(line + "\n")
	}
	if view, ok := m.selectedRuleView(); ok {
		body.WriteString("\n" + m.ruleDetail(view))
	}
	if m.automationEdit != nil {
		body.WriteString("\nDraft kept: " + display.SanitizeLine(m.automationEdit.draftPath) + "\n")
	}
	status := "Reading this screen runs nothing; a script save waits for explicit acknowledgment."
	if strings.TrimSpace(m.message) != "" {
		status = m.message
	}
	return m.frame(
		"Crow · Automation rules",
		status,
		body.String(),
		"↑↓ move   enter/s script   t enable   J/K reorder   c assign column   e edit rules   a acknowledge   r reload   esc close",
	)
}

func (m *Model) renderRuleChooser(state *ruleReviewState) string {
	var body strings.Builder
	view, _ := m.selectedRuleView()
	body.WriteString("✦ Choose the column for " + display.SanitizeLine(view.Rule.Name) + "\n\n")
	body.WriteString("Stable identities keep duplicate headings and workspace columns distinct. Nothing is written until you confirm.\n\n")
	choices := state.choices
	cursor := clamp(state.choiceCursor, 0, max(0, len(choices)-1))
	visible := max(1, m.bodyHeight()-8)
	start := 0
	if cursor >= visible {
		start = cursor - visible + 2
	}
	for index := start; index < min(start+visible, len(choices)); index++ {
		choice := choices[index]
		marker := "  "
		if index == cursor {
			marker = "▶ "
		}
		line := marker + display.SanitizeLine(choice.Label)
		if ruleChoiceIsCurrent(view.Rule, choice) {
			line += "  (current)"
		}
		body.WriteString(line + "\n")
	}
	body.WriteString("\nThe rules revision stays unacknowledged; affected rules remain paused until you acknowledge it.")
	return m.frame(
		"Crow · Assign automation column",
		fmt.Sprintf("Rules revision %s · pick a column, then confirm", shortRevision(state.catalog.RulesRevision)),
		body.String(),
		"↑↓ move   1-9 jump   enter choose   esc back",
	)
}

func ruleChoiceIsCurrent(rule automation.Rule, choice host.RuleColumnChoice) bool {
	if choice.ID == rule.ColumnID {
		return true
	}
	if choice.Scope != automation.ScopeBoard {
		return false
	}
	path, _, ok := automation.ParseBoardSelector(rule.ColumnID)
	if !ok || automation.CanonicalPath(path) != automation.CanonicalPath(choice.BoardPath) {
		return false
	}
	return strings.TrimSpace(rule.ColumnName) != "" &&
		strings.TrimSpace(rule.ColumnName) == strings.TrimSpace(choice.Name)
}

func ruleActionLabel(rule automation.Rule) string {
	switch rule.Action.Kind {
	case automation.ActionT3:
		return "T3 Code action"
	case automation.ActionFrontmatter:
		return fmt.Sprintf("front matter %s = %s", rule.Action.Property, rule.Action.Value)
	default:
		if strings.TrimSpace(rule.Action.Script) == "" {
			return "script"
		}
		return "script " + filepath.Base(rule.Action.Script)
	}
}

func (m *Model) ruleDetail(view host.RuleView) string {
	rule := view.Rule
	var body strings.Builder
	body.WriteString("✦ Selected rule\n")
	body.WriteString("  id: " + display.SanitizeLine(rule.ID) + "\n")
	column := rule.ColumnID
	if strings.TrimSpace(rule.ColumnName) != "" {
		column += " (" + rule.ColumnName
		if rule.ColumnOccurrence > 0 && rule.ColumnOccurrences > 0 {
			column += fmt.Sprintf(" · %d of %d", rule.ColumnOccurrence, rule.ColumnOccurrences)
		}
		column += ")"
	}
	body.WriteString("  column: " + display.SanitizeLine(column) + "\n")
	body.WriteString(fmt.Sprintf("  event: %s · order %d · %s\n", rule.Event, rule.Order, ruleCompletionLabel(rule.Completion)))
	if len(rule.Matches) == 0 {
		body.WriteString("  match: any event in this column\n")
	}
	for _, match := range rule.Matches {
		value := ""
		if match.Value != "" {
			value = " " + display.SanitizeLine(match.Value)
		}
		body.WriteString("  match: " + display.SanitizeLine(match.Field) + " " + string(match.Op) + value + "\n")
	}
	if len(rule.RequiredInputs) > 0 {
		body.WriteString("  required: " + display.SanitizeLine(strings.Join(rule.RequiredInputs, ", ")) + "\n")
	}
	if rule.Action.Kind == automation.ActionScript {
		body.WriteString("  script: " + display.SanitizeLine(view.ScriptPath) + "\n")
		if rule.Action.Interpreter != "" {
			body.WriteString("  interpreter: " + display.SanitizeLine(rule.Action.Interpreter) + "\n")
		}
		if !view.ScriptExists {
			if view.ScriptProblem != "" {
				body.WriteString("  source error: " + display.SanitizeLine(view.ScriptProblem) + "\n")
			} else if view.ScriptEditable {
				body.WriteString("  source: missing; press enter/s to create it in the split editor\n")
			} else {
				body.WriteString("  source: missing and outside the automation folder; create it outside Crow or edit the rule\n")
			}
		} else {
			body.WriteString("  source revision: " + shortRevision(view.ScriptRevision) + "\n")
		}
		if view.ScriptExists && !view.ScriptEditable {
			body.WriteString("  source: outside the automation folder; edit it outside Crow\n")
		}
		if view.ScriptPending {
			body.WriteString("  source: changed outside this review; acknowledge it before it can run\n")
		}
	} else if rule.Action.Kind == automation.ActionFrontmatter {
		body.WriteString("  property: " + display.SanitizeLine(rule.Action.Property) + " = " + display.SanitizeLine(rule.Action.Value) + "\n")
		body.WriteString("  target: first linked Markdown or wiki note on the card\n")
		body.WriteString("  completion: immediate; a finished or failed update does not block movement\n")
	} else {
		if rule.Action.ProjectInput != "" || rule.Action.ProjectFallback != "" {
			body.WriteString("  project binding: " + display.SanitizeLine(rule.Action.ProjectInput) + " · fallback " + display.SanitizeLine(rule.Action.ProjectFallback) + "\n")
		}
		if rule.Action.ModelInput != "" || rule.Action.Model != "" {
			body.WriteString("  model binding: " + display.SanitizeLine(rule.Action.ModelInput) + " · fallback " + display.SanitizeLine(rule.Action.Model) + "\n")
		}
	}
	for _, change := range view.Pending {
		message := strings.TrimSpace(change.Message)
		if message == "" {
			message = "Needs acknowledgment before it can launch."
		}
		body.WriteString("  ! paused: " + display.SanitizeLine(message) + "\n")
	}
	return body.String()
}

func ruleCompletionLabel(completion automation.Completion) string {
	if completion == automation.CompletionT3Tracked {
		return "completion T3-tracked; settlement or explicit completion clears it"
	}
	return "completion manual; process exit does not complete the task"
}
