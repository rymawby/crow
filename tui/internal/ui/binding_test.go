package ui

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/automation"
	"crow/tui/internal/markdown"
	"crow/tui/internal/workspace"
)

const uiBindingBoardBefore = "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n## Done\n- [ ] Beta\n"

func uiBindingBoardAfter(doneTitle string) string {
	return "---\nkanban-plugin: board\n---\n## New\n- [ ] Gamma\n## To do\n- [ ] Alpha\n## " + doneTitle + "\n- [ ] Beta\n"
}

func uiBindingColumnID(t *testing.T, path, title string) int {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, column := range markdown.ParseBoard(string(content)).Columns {
		if column.Title == title {
			return column.ID
		}
	}
	t.Fatalf("fixture board has no column %q", title)
	return 0
}

func uiBindingModel(t *testing.T, boardText string) (*Model, string, string) {
	t.Helper()
	dir := t.TempDir()
	board := filepath.Join(dir, "Board.md")
	if err := os.WriteFile(board, []byte(boardText), 0o600); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, "automation")
	doneID := uiBindingColumnID(t, board, "Done")
	writeUIRules(t, folder, "version: 1\nrules:\n"+
		"  - id: build\n    name: Build handoff\n    column: 'board:"+board+"#"+strconv.Itoa(doneID)+"'\n"+
		"    columnName: Done\n    event: added\n    action:\n      type: script\n      script: /scripts/build.sh\n    completion: manual\n")
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	workspacePath := filepath.Join(dir, "workspace.json")
	ws := workspace.New()
	ws.RecordOpenBoard(board, "Board")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	model, err := New(Options{WorkspacePath: workspacePath, NoColor: true})
	if err != nil {
		t.Fatal(err)
	}
	model = enterLegacyTestWorkspace(t, model)
	if err := model.acknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(board, []byte(boardText), 0o600); err != nil {
		t.Fatal(err)
	}
	return model, board, folder
}

func bindingRulesFile(t *testing.T, folder string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(folder, "rules.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestUIBindingReviewCancelsAndThenRebindsOnlyAfterConfirmation(t *testing.T) {
	model, board, folder := uiBindingModel(t, uiBindingBoardBefore)
	rulesBefore := bindingRulesFile(t, folder)
	// Shift the headings after the acknowledgment.
	if err := os.WriteFile(board, []byte(uiBindingBoardAfter("Done")), 0o600); err != nil {
		t.Fatal(err)
	}

	if !model.runAutomationAction("automation-bindings") {
		t.Fatal("the binding review action was not routed")
	}
	if model.mode != ModeBindings || model.bindings == nil {
		t.Fatalf("mode = %v, bindings = %#v", model.mode, model.bindings)
	}
	if len(model.bindings.report.Items) != 1 {
		t.Fatalf("review items = %#v", model.bindings.report.Items)
	}
	item := model.bindings.report.Items[0]
	if item.State != automation.BindingShifted {
		t.Fatalf("review state = %q, want a shifted selector", item.State)
	}
	doneID := uiBindingColumnID(t, board, "Done")
	if item.SuggestedID != doneID {
		t.Fatalf("suggested column = %d, want %d", item.SuggestedID, doneID)
	}

	// Enter opens the explicit column chooser; the only heading match is
	// preselected but nothing is written yet.
	press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !model.bindings.choosing {
		t.Fatal("Enter did not open the column chooser")
	}
	var selected int
	for index, column := range model.bindings.item.Columns {
		if column.ID == doneID {
			selected = index
		}
	}
	if model.bindings.choiceCursor != selected {
		t.Fatalf("chooser cursor = %d, want the only heading match %d", model.bindings.choiceCursor, selected)
	}
	press(model, tea.KeyPressMsg{Code: tea.KeyEscape})
	if model.bindings.choosing {
		t.Fatal("Escape did not return to the review list")
	}
	if got := bindingRulesFile(t, folder); got != rulesBefore {
		t.Fatalf("cancelling the chooser rewrote the rules:\n%s", got)
	}

	// Confirmation is a second explicit step; cancelling it keeps the rules.
	press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.mode != ModeConfirm || model.confirm == nil || model.confirm.action != "automation-rebind" {
		t.Fatalf("mode = %v confirm = %#v", model.mode, model.confirm)
	}
	if !strings.Contains(model.confirm.body, "No automation runs") {
		t.Fatalf("confirmation body = %q", model.confirm.body)
	}
	press(model, tea.KeyPressMsg{Code: tea.KeyEscape})
	if model.mode != ModeBindings {
		t.Fatalf("cancelling the confirmation left mode %v", model.mode)
	}
	if got := bindingRulesFile(t, folder); got != rulesBefore {
		t.Fatalf("cancelling the confirmation rewrote the rules:\n%s", got)
	}

	// Confirm the same reviewed choice.
	press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.mode != ModeConfirm {
		t.Fatalf("mode = %v, want the confirmation again", model.mode)
	}
	press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.mode != ModeNormal || model.bindings != nil {
		t.Fatalf("mode = %v bindings = %#v after a confirmed rebind", model.mode, model.bindings)
	}
	updated := bindingRulesFile(t, folder)
	if !strings.Contains(updated, "board:"+board+"#"+strconv.Itoa(doneID)) || !strings.Contains(updated, "columnName: Done") {
		t.Fatalf("rules were not rebound:\n%s", updated)
	}
	if !strings.Contains(model.message, "No automation ran") {
		t.Fatalf("message = %q", model.message)
	}
	if len(model.ws.Automation.Runs) != 0 {
		t.Fatalf("the rebind recorded runs: %#v", model.ws.Automation.Runs)
	}
	if !model.ws.Automation.Acknowledgment.Enabled {
		t.Fatal("an enabled workspace was disabled by rebinding")
	}
	if model.ws.Automation.Acknowledgment.RulesRevision != automation.Revision(updated) {
		t.Fatal("the acknowledgment was not carried to the exact reviewed revision")
	}
}

func TestUIBindingReviewRequiresAnExplicitDuplicateHeadingChoice(t *testing.T) {
	before := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n## Done\n- [ ] Beta\n## Done\n- [ ] Gamma\n"
	model, board, folder := uiBindingModel(t, before)
	// A new column appears above, so the selector now lands on "Middle" and
	// two headings are named "Done".
	after := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n## Middle\n- [ ] Mid\n## Done\n- [ ] Beta\n## Done\n- [ ] Gamma\n"
	if err := os.WriteFile(board, []byte(after), 0o600); err != nil {
		t.Fatal(err)
	}
	if !model.runAutomationAction("automation-bindings") {
		t.Fatal("the binding review action was not routed")
	}
	item := model.bindings.report.Items[0]
	if item.State != automation.BindingAmbiguous {
		t.Fatalf("state = %q, want ambiguous", item.State)
	}
	if item.SuggestedID != -1 {
		t.Fatalf("ambiguous binding suggested %d instead of asking", item.SuggestedID)
	}
	if len(item.Candidates) != 2 || item.Candidates[0].Occurrence != 1 || item.Candidates[1].Occurrence != 2 {
		t.Fatalf("candidates = %#v", item.Candidates)
	}

	press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !model.bindings.choosing || model.bindings.choiceCursor != 0 {
		t.Fatalf("ambiguous chooser opened at %d", model.bindings.choiceCursor)
	}
	rendered := model.render()
	if !strings.Contains(rendered, "1 of 2") || !strings.Contains(rendered, "2 of 2") {
		t.Fatalf("chooser does not label duplicate headings:\n%s", rendered)
	}
	if !strings.Contains(rendered, "does not guess") {
		t.Fatalf("chooser does not explain that Crow will not guess:\n%s", rendered)
	}

	// Pick the second "Done" occurrence explicitly.
	press(model, tea.KeyPressMsg{Code: tea.KeyDown})
	press(model, tea.KeyPressMsg{Code: tea.KeyDown})
	press(model, tea.KeyPressMsg{Code: tea.KeyDown})
	if model.bindings.choiceCursor != 3 {
		t.Fatalf("chooser cursor = %d, want the second Done", model.bindings.choiceCursor)
	}
	press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.mode != ModeConfirm {
		t.Fatalf("mode = %v", model.mode)
	}
	press(model, tea.KeyPressMsg{Code: tea.KeyEnter})

	updated := bindingRulesFile(t, folder)
	decoded, err := automation.DecodeRules(updated)
	if err != nil {
		t.Fatal(err)
	}
	rule, ok := decoded.Rule("build")
	if !ok {
		t.Fatalf("rules after rebind = %#v", decoded)
	}
	columns := markdown.ParseBoard(after).Columns
	if len(columns) != 4 {
		t.Fatalf("fixture columns = %#v", columns)
	}
	secondDone := columns[3]
	if secondDone.Title != "Done" {
		t.Fatalf("fixture column 4 = %#v", secondDone)
	}
	if rule.ColumnID != "board:"+board+"#"+strconv.Itoa(secondDone.ID) {
		t.Fatalf("rule bound to %q, want the second Done heading %d", rule.ColumnID, secondDone.ID)
	}
	if rule.ColumnOccurrence != 2 || rule.ColumnOccurrences != 2 {
		t.Fatalf("rule occurrence = %d of %d, want the explicitly chosen 2 of 2",
			rule.ColumnOccurrence, rule.ColumnOccurrences)
	}
}

func TestUIBindingReviewBlocksWhileRuleChangesNeedAcknowledgment(t *testing.T) {
	model, board, folder := uiBindingModel(t, uiBindingBoardBefore)
	if err := os.WriteFile(board, []byte(uiBindingBoardAfter("Done")), 0o600); err != nil {
		t.Fatal(err)
	}
	rulesPath := filepath.Join(folder, "rules.yaml")
	edited := bindingRulesFile(t, folder) + "# an external edit\n"
	if err := os.WriteFile(rulesPath, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	if !model.runAutomationAction("automation-bindings") {
		t.Fatal("the binding review action was not routed")
	}
	if model.mode != ModeBindings || model.bindings == nil {
		t.Fatalf("mode = %v", model.mode)
	}
	if model.bindings.report.Blocked == "" {
		t.Fatal("the review did not report the pending rule acknowledgment")
	}
	press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.bindings.choosing {
		t.Fatal("a blocked review opened the column chooser")
	}
	if model.bindings.err == "" {
		t.Fatal("the blocked review did not explain itself")
	}
	if got := bindingRulesFile(t, folder); got != edited {
		t.Fatalf("a blocked review rewrote the rules:\n%s", got)
	}
}

func TestUIAutomationBindingRowCountsOnlyStaleSelectors(t *testing.T) {
	model, board, _ := uiBindingModel(t, uiBindingBoardBefore)
	rows := model.automationContextActions()
	var bindingRow *actionItem
	for index := range rows {
		if rows[index].ID == "automation-bindings" {
			bindingRow = &rows[index]
		}
	}
	if bindingRow == nil || !bindingRow.Enabled {
		t.Fatalf("binding row = %#v", bindingRow)
	}
	if !strings.Contains(bindingRow.Detail, "Review board selectors") {
		t.Fatalf("binding detail = %q, want a neutral prompt", bindingRow.Detail)
	}
	if err := os.WriteFile(board, []byte(uiBindingBoardAfter("Done")), 0o600); err != nil {
		t.Fatal(err)
	}
	rows = model.automationContextActions()
	for _, row := range rows {
		if row.ID == "automation-bindings" && !strings.Contains(row.Detail, "need review") {
			t.Fatalf("stale binding detail = %q", row.Detail)
		}
	}
	// The stale binding must not be counted as an acknowledgment row.
	for _, row := range rows {
		if row.ID == "automation-acknowledge" && row.Enabled {
			t.Fatalf("a stale binding enabled the acknowledgment row: %#v", row)
		}
	}
}

func TestUIBindingReviewExplainsWhenNothingNeedsReview(t *testing.T) {
	model, _, _ := uiBindingModel(t, uiBindingBoardBefore)
	if !model.runAutomationAction("automation-bindings") {
		t.Fatal("the binding review action was not routed")
	}
	if model.mode != ModeNormal || model.bindings != nil {
		t.Fatalf("mode = %v bindings = %#v", model.mode, model.bindings)
	}
	if !strings.Contains(model.message, "Nothing was changed") {
		t.Fatalf("message = %q", model.message)
	}
}

func TestUIBindingReviewDoesNotOfferARebindForANonBoardRule(t *testing.T) {
	dir := t.TempDir()
	note := filepath.Join(dir, "Card.md")
	if err := os.WriteFile(note, []byte("# Card\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, "automation")
	writeUIRules(t, folder, uiRules)
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	workspacePath := filepath.Join(dir, "workspace.json")
	ws := workspace.New()
	ws.AddFile("card-1", note, "")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	model, err := New(Options{WorkspacePath: workspacePath, NoColor: true})
	if err != nil {
		t.Fatal(err)
	}
	model = enterLegacyTestWorkspace(t, model)
	if !model.runAutomationAction("automation-bindings") {
		t.Fatal("the binding review action was not routed")
	}
	if model.mode != ModeNormal || model.bindings != nil {
		t.Fatalf("a non-board rule opened the review: mode = %v", model.mode)
	}
	if !strings.Contains(model.message, "No board-column") {
		t.Fatalf("message = %q", model.message)
	}
}
