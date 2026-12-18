package host

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crow/tui/internal/automation"
	"crow/tui/internal/markdown"
	"crow/tui/internal/observation"
	"crow/tui/internal/workspace"
)

const bindingBoardBefore = "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n## Done\n- [ ] Beta\n"

// Shifted by one column: every heading below the insertion moves down four
// lines, so the rule's legacy numeric selector now points at "To do".
const bindingBoardAfter = "---\nkanban-plugin: board\n---\n## New\n- [ ] Gamma\n## To do\n- [ ] Alpha\n## Done\n- [ ] Beta\n"

func bindingColumnID(t *testing.T, path, title string) int {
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
	t.Fatalf("board %q has no column %q", path, title)
	return 0
}

func bindingRulesFor(t *testing.T, boardPath string, columnID int) string {
	t.Helper()
	return "version: 1\nrules:\n" +
		"  - id: build\n    name: Build handoff\n    column: '" + observation.BoardColumnID(boardPath, columnID) + "'\n" +
		"    columnName: Done\n    event: added\n    action:\n      type: script\n      script: /scripts/build.sh\n    completion: manual\n"
}

func legacyBindingRulesFor(boardPath string, columnID int) string {
	return "version: 1\nrules:\n" +
		"  - id: build\n    name: Build handoff\n    column: '" + observation.BoardColumnID(boardPath, columnID) + "'\n" +
		"    event: added\n    action:\n      type: script\n      script: /scripts/build.sh\n    completion: manual\n"
}

func setupBindingHost(t *testing.T, acknowledged bool) (*Host, string, string, string) {
	t.Helper()
	dir := t.TempDir()
	board := writeTestNote(t, dir, "Board.md", bindingBoardBefore)
	folder := filepath.Join(dir, "automation")
	doneID := bindingColumnID(t, board, "Done")
	writeRules(t, folder, bindingRulesFor(t, board, doneID))
	workspacePath := testObservationWorkspace(t, dir, func(ws *workspace.Workspace, dir string) {
		ws.RecordOpenBoard(board, "Board")
	})
	h := testHost(t, dir, Options{WorkspacePath: workspacePath, AutomationFolder: folder, ScriptExecutor: &fakeScripts{}})
	if acknowledged {
		if _, err := h.AcknowledgeAutomation(); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(board, []byte(bindingBoardAfter), 0o600); err != nil {
		t.Fatal(err)
	}
	return h, folder, board, workspacePath
}

func setupLegacyBindingHost(t *testing.T, acknowledged bool) (*Host, string, string, string) {
	t.Helper()
	dir := t.TempDir()
	board := writeTestNote(t, dir, "Board.md", bindingBoardBefore)
	folder := filepath.Join(dir, "automation")
	doneID := bindingColumnID(t, board, "Done")
	writeRules(t, folder, legacyBindingRulesFor(board, doneID))
	workspacePath := testObservationWorkspace(t, dir, func(ws *workspace.Workspace, dir string) {
		ws.RecordOpenBoard(board, "Board")
	})
	h := testHost(t, dir, Options{WorkspacePath: workspacePath, AutomationFolder: folder, ScriptExecutor: &fakeScripts{}})
	if acknowledged {
		if _, err := h.AcknowledgeAutomation(); err != nil {
			t.Fatal(err)
		}
	}
	return h, folder, board, workspacePath
}

func bindingRuleText(t *testing.T, folder string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(folder, "rules.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestReviewRuleBindingsFollowsUniqueNameShiftAndPausesOnDuplicates(t *testing.T) {
	h, folder, board, _ := setupBindingHost(t, true)
	report, err := h.ReviewRuleBindings()
	if err != nil {
		t.Fatal(err)
	}
	if report.Blocked != "" {
		t.Fatalf("review blocked = %q", report.Blocked)
	}
	if len(report.Items) != 0 || report.Current != 1 {
		t.Fatalf("a unique named rule should follow its shifted heading without review: %#v", report)
	}
	doneID := bindingColumnID(t, board, "Done")
	scripts := h.scriptExecutor().(*fakeScripts)
	outcome, err := h.DispatchCommitted(automation.Event{
		Kind: automation.EventAdded, CardKey: "board:" + board + "#8",
		ColumnID: observation.BoardColumnID(board, doneID), ColumnName: "Done", Title: "Beta",
	}, "shifted-event-revision")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 1 || len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunStarted {
		t.Fatalf("shifted dispatch runs = %#v scripts = %d", outcome.Runs, scripts.count())
	}

	// Adding a second identical heading makes the target ambiguous. The rule
	// pauses even though it carries an old clean history, and never targets the
	// first line selector's new heading.
	duplicated := bindingBoardAfter + "## Done\n- [ ] Duplicate\n"
	if err := os.WriteFile(board, []byte(duplicated), 0o600); err != nil {
		t.Fatal(err)
	}
	report, err = h.ReviewRuleBindings()
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Items) != 1 {
		t.Fatalf("review items = %#v, want the duplicate heading rule", report.Items)
	}
	item := report.Items[0]
	if item.RuleID != "build" || item.State != automation.BindingAmbiguous || item.SuggestedID != -1 {
		t.Fatalf("review item = %#v, want ambiguous with no suggestion", item)
	}
	if item.BoardRevision == "" || report.RulesRevision == "" {
		t.Fatalf("review revisions = board %q rules %q", item.BoardRevision, report.RulesRevision)
	}
	outcome, err = h.DispatchCommitted(automation.Event{
		Kind: automation.EventAdded, CardKey: "board:" + board + "#4",
		ColumnID:   observation.BoardColumnID(board, markdown.ParseBoard(duplicated).Columns[0].ID),
		ColumnName: "Done", Title: "Gamma",
	}, "duplicate-event-revision")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 1 {
		t.Fatalf("a duplicate heading ran its script %d time(s)", scripts.count())
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunSkipped || !strings.Contains(outcome.Runs[0].Message, "Rebind the column") {
		t.Fatalf("runs = %#v, want one actionable skipped run", outcome.Runs)
	}

	// An explicit reversible confirmation rebinds to the unique "To do"
	// heading, writes the canonical name binding, and carries the exact
	// already-enabled acknowledgment. The rebind itself dispatches nothing.
	if scripts.count() != 1 {
		t.Fatalf("rebind dispatched a script: %d", scripts.count())
	}
	toDoID := bindingColumnID(t, board, "To do")
	rulesBefore := bindingRuleText(t, folder)
	rebound, err := h.RebindRuleColumn("build", report.RulesRevision, board, item.BoardRevision, toDoID)
	if err != nil {
		t.Fatal(err)
	}
	if !rebound.AcknowledgmentCarried || !rebound.Status.Enabled {
		t.Fatalf("rebind acknowledgment outcome = %#v", rebound)
	}
	rulesAfter := bindingRuleText(t, folder)
	if rulesAfter == rulesBefore {
		t.Fatal("the rebind did not rewrite the rule")
	}
	decoded, err := automation.DecodeRules(rulesAfter)
	if err != nil {
		t.Fatal(err)
	}
	rule, ok := decoded.Rule("build")
	if !ok || rule.ColumnID != automation.BoardNameSelector(board) || rule.ColumnName != "To do" ||
		rule.ColumnOccurrence != 0 || rule.ColumnOccurrences != 0 || !rule.Enabled {
		t.Fatalf("rebound rule = %#v", rule)
	}
	if !strings.Contains(rulesAfter, "column: 'board:"+board+"'") || strings.Contains(rulesAfter, "columnOccurrence") {
		t.Fatalf("rules after rebind = \n%s", rulesAfter)
	}
	if len(rebound.Status.Pending) != 0 {
		t.Fatalf("rebind left pending changes: %#v", rebound.Status.Pending)
	}
	outcome, err = h.DispatchCommitted(automation.Event{
		Kind: automation.EventAdded, CardKey: "board:" + board + "#5",
		ColumnID: observation.BoardColumnID(board, toDoID), ColumnName: "To do", Title: "Alpha",
	}, "rebound-event-revision")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 2 || len(outcome.Runs) != 1 || outcome.Runs[0].RuleID != "build" {
		t.Fatalf("script runs/runs after rebind = %d/%#v", scripts.count(), outcome.Runs)
	}
}

func TestRebindDoesNotEnableUnacknowledgedAutomation(t *testing.T) {
	h, folder, board, _ := setupLegacyBindingHost(t, false)
	report, err := h.ReviewRuleBindings()
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Items) != 1 {
		t.Fatalf("review items = %#v, want the nameless legacy rule", report.Items)
	}
	item := report.Items[0]
	doneID := bindingColumnID(t, board, "Done")
	rebound, err := h.RebindRuleColumn("build", report.RulesRevision, board, item.BoardRevision, doneID)
	if err != nil {
		t.Fatal(err)
	}
	if rebound.Status.Enabled || rebound.AcknowledgmentCarried {
		t.Fatalf("an unacknowledged workspace was enabled by rebinding: %#v", rebound)
	}
	rules := bindingRuleText(t, folder)
	if !strings.Contains(rules, "column: 'board:"+board+"'") || !strings.Contains(rules, "columnName: Done") {
		t.Fatalf("rules were not rebound canonically:\n%s", rules)
	}
	pending := false
	for _, change := range rebound.Status.Pending {
		if change.Kind == automation.ChangeRules || change.Kind == automation.ChangePermission {
			pending = true
		}
	}
	if !pending {
		t.Fatalf("the changed rules did not stay pending acknowledgment: %#v", rebound.Status.Pending)
	}
	scripts := h.scriptExecutor().(*fakeScripts)
	outcome, err := h.DispatchCommitted(automation.Event{
		Kind: automation.EventAdded, CardKey: "board:" + board + "#8",
		ColumnID: observation.BoardColumnID(board, doneID), ColumnName: "Done", Title: "Beta",
	}, "unacknowledged-after-rebind")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 0 {
		t.Fatalf("rebinding silently enabled dispatch: %d script run(s)", scripts.count())
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunSkipped {
		t.Fatalf("runs = %#v, want a skipped unacknowledged rule", outcome.Runs)
	}
}

func TestRebindRefusesAReviewThatChangedSinceItOpened(t *testing.T) {
	h, folder, board, _ := setupLegacyBindingHost(t, true)
	report, err := h.ReviewRuleBindings()
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Items) != 1 {
		t.Fatalf("review items = %#v", report.Items)
	}
	item := report.Items[0]
	doneID := bindingColumnID(t, board, "Done")

	changed := bindingRuleText(t, folder) + "# an external comment\n"
	if err := os.WriteFile(filepath.Join(folder, "rules.yaml"), []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.RebindRuleColumn("build", report.RulesRevision, board, item.BoardRevision, doneID); err == nil {
		t.Fatal("rebind accepted rules that changed after review")
	}
	if got := bindingRuleText(t, folder); got != changed {
		t.Fatalf("a refused rebind rewrote the rules:\n%s", got)
	}

	// A fresh review blocks while the external edit awaits acknowledgment.
	report, err = h.ReviewRuleBindings()
	if err != nil {
		t.Fatal(err)
	}
	if report.Blocked == "" {
		t.Fatal("the review did not block while the rules needed acknowledgment")
	}
	if _, err := h.RebindRuleColumn("build", report.RulesRevision, board, report.Items[0].BoardRevision, doneID); err == nil {
		t.Fatal("rebind accepted rules that still need acknowledgment")
	}

	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	report, err = h.ReviewRuleBindings()
	if err != nil {
		t.Fatal(err)
	}
	if report.Blocked != "" {
		t.Fatalf("review stayed blocked after acknowledgment: %q", report.Blocked)
	}
	// The board moved after the review was taken.
	if err := os.WriteFile(board, []byte(bindingBoardBefore+"## Later\n- [ ] Delta\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.RebindRuleColumn("build", report.RulesRevision, board, report.Items[0].BoardRevision, doneID); err == nil {
		t.Fatal("rebind accepted a board revision that changed after review")
	}
}

func TestRebindRefusesAReviewedRulesRevisionThatWasSuperseded(t *testing.T) {
	h, folder, board, _ := setupLegacyBindingHost(t, true)
	report, err := h.ReviewRuleBindings()
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Items) != 1 {
		t.Fatalf("review items = %#v", report.Items)
	}
	item := report.Items[0]
	doneID := bindingColumnID(t, board, "Done")

	superseded := bindingRuleText(t, folder) + "# superseded between review and rebind\n"
	if err := os.WriteFile(filepath.Join(folder, "rules.yaml"), []byte(superseded), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	if _, err := h.RebindRuleColumn("build", report.RulesRevision, board, item.BoardRevision, doneID); err == nil {
		t.Fatal("rebind applied a rules revision that was superseded after review")
	}
	if got := bindingRuleText(t, folder); got != superseded {
		t.Fatalf("the refused rebind rewrote the rules:\n%s", got)
	}
}

func TestReviewRuleBindingsReportsBoardsThatCannotBeRead(t *testing.T) {
	dir := t.TempDir()
	board := writeTestNote(t, dir, "Board.md", bindingBoardBefore)
	folder := filepath.Join(dir, "automation")
	doneID := bindingColumnID(t, board, "Done")
	writeRules(t, folder, bindingRulesFor(t, board, doneID))
	workspacePath := testObservationWorkspace(t, dir, func(ws *workspace.Workspace, dir string) {})
	h := testHost(t, dir, Options{WorkspacePath: workspacePath, AutomationFolder: folder, ScriptExecutor: &fakeScripts{}})
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(board); err != nil {
		t.Fatal(err)
	}
	report, err := h.ReviewRuleBindings()
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Items) != 1 || report.Items[0].State != automation.BindingUnavailable {
		t.Fatalf("review items = %#v", report.Items)
	}
	if report.Items[0].SuggestedID != -1 {
		t.Fatalf("an unavailable board produced a suggestion: %#v", report.Items[0])
	}
	scripts := h.scriptExecutor().(*fakeScripts)
	outcome, err := h.DispatchCommitted(automation.Event{
		Kind: automation.EventAdded, CardKey: "board:" + board + "#5",
		ColumnID: observation.BoardColumnID(board, doneID), ColumnName: "Done", Title: "Beta",
	}, "unavailable-board-revision")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 0 {
		t.Fatalf("an unreadable board dispatched %d script(s)", scripts.count())
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunSkipped {
		t.Fatalf("runs = %#v, want the unverifiable binding skipped", outcome.Runs)
	}
}

func TestLegacyDuplicateBindingRebindsCanonicallyButStaysPausedUntilHeadingIsUnique(t *testing.T) {
	dir := t.TempDir()
	board := writeTestNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Done\n- [ ] Alpha\n## Done\n- [ ] Beta\n")
	folder := filepath.Join(dir, "automation")
	columns := markdown.ParseBoard(mustReadText(t, board)).Columns
	writeRules(t, folder, legacyBindingRulesFor(board, columns[1].ID))
	workspacePath := testObservationWorkspace(t, dir, func(ws *workspace.Workspace, dir string) {
		ws.RecordOpenBoard(board, "Board")
	})
	scripts := &fakeScripts{}
	h := testHost(t, dir, Options{WorkspacePath: workspacePath, AutomationFolder: folder, ScriptExecutor: scripts})
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	report, err := h.ReviewRuleBindings()
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Items) != 1 {
		t.Fatalf("review items = %#v, want the nameless legacy binding", report.Items)
	}
	item := report.Items[0]
	if item.State != automation.BindingAmbiguous && item.State != automation.BindingUnresolved {
		t.Fatalf("legacy duplicate review = %#v", item)
	}
	outcome, err := h.DispatchCommitted(automation.Event{
		Kind: automation.EventAdded, CardKey: "board:" + board + "#6",
		ColumnID: observation.BoardColumnID(board, columns[1].ID), ColumnName: "Done", Title: "Alpha",
	}, "legacy-duplicate-revision")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 0 || len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunSkipped {
		t.Fatalf("nameless legacy duplicate runs = %#v scripts = %d", outcome.Runs, scripts.count())
	}
	rebound, err := h.RebindRuleColumn("build", report.RulesRevision, board, item.BoardRevision, columns[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	if !rebound.AcknowledgmentCarried || !rebound.Status.Enabled {
		t.Fatalf("legacy rebind acknowledgment outcome = %#v", rebound)
	}
	decoded, err := automation.DecodeRules(bindingRuleText(t, folder))
	if err != nil {
		t.Fatal(err)
	}
	rule, ok := decoded.Rule("build")
	if !ok || rule.ColumnID != automation.BoardNameSelector(board) || rule.ColumnName != "Done" ||
		rule.ColumnOccurrence != 0 || rule.ColumnOccurrences != 0 {
		t.Fatalf("legacy rebound rule = %#v", rule)
	}
	// Duplicate headings remain ambiguous even after an explicit rebind.
	report, err = h.ReviewRuleBindings()
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Items) != 1 || report.Items[0].State != automation.BindingAmbiguous {
		t.Fatalf("duplicate after rebind report = %#v", report)
	}
	outcome, err = h.DispatchCommitted(automation.Event{
		Kind: automation.EventAdded, CardKey: "board:" + board + "#6",
		ColumnID: observation.BoardColumnID(board, columns[1].ID), ColumnName: "Done", Title: "Alpha",
	}, "legacy-duplicate-after-rebind")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 0 || len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunSkipped {
		t.Fatalf("duplicate binding ran after rebind: runs=%#v scripts=%d", outcome.Runs, scripts.count())
	}
	// Resolving the duplicate heading makes the exact name unique again.
	unique := "---\nkanban-plugin: board\n---\n## Done\n- [ ] Alpha\n- [ ] Beta\n"
	if err := os.WriteFile(board, []byte(unique), 0o600); err != nil {
		t.Fatal(err)
	}
	outcome, err = h.DispatchCommitted(automation.Event{
		Kind: automation.EventAdded, CardKey: "board:" + board + "#4",
		ColumnID:   observation.BoardColumnID(board, markdown.ParseBoard(unique).Columns[0].ID),
		ColumnName: "Done", Title: "Beta",
	}, "unique-after-rebind")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 1 || len(outcome.Runs) != 1 || outcome.Runs[0].RuleID != "build" {
		t.Fatalf("unique heading after rebind runs = %#v scripts = %d", outcome.Runs, scripts.count())
	}
}

func TestReviewRuleBindingsDoesNotWriteAnything(t *testing.T) {
	h, folder, board, workspacePath := setupLegacyBindingHost(t, true)
	rulesBefore := bindingRuleText(t, folder)
	boardBefore, err := os.ReadFile(board)
	if err != nil {
		t.Fatal(err)
	}
	workspaceBefore, err := os.ReadFile(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	report, err := h.ReviewRuleBindings()
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Items) == 0 {
		t.Fatal("expected the nameless legacy rule to need review")
	}
	if got := bindingRuleText(t, folder); got != rulesBefore {
		t.Fatalf("the review rewrote the rules:\n%s", got)
	}
	boardAfter, err := os.ReadFile(board)
	if err != nil {
		t.Fatal(err)
	}
	if string(boardAfter) != string(boardBefore) {
		t.Fatal("the review rewrote the board")
	}
	workspaceAfter, err := os.ReadFile(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(workspaceAfter) != string(workspaceBefore) {
		t.Fatal("the review rewrote the workspace")
	}
}
