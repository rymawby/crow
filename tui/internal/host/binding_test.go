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
// lines, so the rule's numeric selector now points at "To do".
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

func bindingRuleText(t *testing.T, folder string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(folder, "rules.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestReviewRuleBindingsFindsAShiftedSelectorAndPausesDispatch(t *testing.T) {
	h, folder, board, _ := setupBindingHost(t, true)
	report, err := h.ReviewRuleBindings()
	if err != nil {
		t.Fatal(err)
	}
	if report.Blocked != "" {
		t.Fatalf("review blocked = %q", report.Blocked)
	}
	if len(report.Items) != 1 {
		t.Fatalf("review items = %#v, want the shifted rule", report.Items)
	}
	item := report.Items[0]
	if item.RuleID != "build" || item.State != automation.BindingShifted {
		t.Fatalf("review item = %#v", item)
	}
	doneID := bindingColumnID(t, board, "Done")
	if item.SuggestedID != doneID {
		t.Fatalf("suggested column = %d, want %d", item.SuggestedID, doneID)
	}
	if item.BoardRevision == "" || report.RulesRevision == "" {
		t.Fatalf("review revisions = board %q rules %q", item.BoardRevision, report.RulesRevision)
	}

	// The stale selector must not run the rule against the column that
	// shifted into its line.
	oldID := item.ColumnID
	scripts := h.scriptExecutor().(*fakeScripts)
	outcome, err := h.DispatchCommitted(automation.Event{
		Kind: automation.EventAdded, CardKey: "board:" + board + "#6", ColumnID: observation.BoardColumnID(board, oldID),
		ColumnName: "To do", Title: "Gamma",
	}, "shifted-event-revision")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 0 {
		t.Fatalf("a stale selector ran its script %d time(s)", scripts.count())
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunSkipped {
		t.Fatalf("runs = %#v, want one skipped run for the stale binding", outcome.Runs)
	}
	if !strings.Contains(outcome.Runs[0].Message, "Rebind the column") {
		t.Fatalf("skipped message = %q", outcome.Runs[0].Message)
	}

	rulesBefore := bindingRuleText(t, folder)
	rebound, err := h.RebindRuleColumn("build", report.RulesRevision, board, item.BoardRevision, doneID)
	if err != nil {
		t.Fatal(err)
	}
	if !rebound.AcknowledgmentCarried || !rebound.Status.Enabled {
		t.Fatalf("rebind acknowledgment outcome = %#v", rebound)
	}
	rulesAfter := bindingRuleText(t, folder)
	if rulesAfter == rulesBefore {
		t.Fatal("the rebind did not rewrite the rule selector")
	}
	decoded, err := automation.DecodeRules(rulesAfter)
	if err != nil {
		t.Fatal(err)
	}
	rule, ok := decoded.Rule("build")
	if !ok || rule.ColumnID != observation.BoardColumnID(board, doneID) || rule.ColumnName != "Done" || !rule.Enabled {
		t.Fatalf("rebound rule = %#v", rule)
	}
	if len(rebound.Status.Pending) != 0 {
		t.Fatalf("rebind left pending changes: %#v", rebound.Status.Pending)
	}

	// A matching event at the rebound selector now runs once, and the rebind
	// itself dispatched nothing.
	if scripts.count() != 0 {
		t.Fatalf("rebind dispatched a script: %d run(s)", scripts.count())
	}
	outcome, err = h.DispatchCommitted(automation.Event{
		Kind: automation.EventAdded, CardKey: "board:" + board + "#8", ColumnID: observation.BoardColumnID(board, doneID),
		ColumnName: "Done", Title: "Beta",
	}, "rebound-event-revision")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 1 {
		t.Fatalf("script runs after rebind = %d, want one", scripts.count())
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].RuleID != "build" {
		t.Fatalf("runs after rebind = %#v", outcome.Runs)
	}
}

func TestRebindDoesNotEnableUnacknowledgedAutomation(t *testing.T) {
	h, folder, board, _ := setupBindingHost(t, false)
	report, err := h.ReviewRuleBindings()
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Items) != 1 {
		t.Fatalf("review items = %#v", report.Items)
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
	if !strings.Contains(rules, observation.BoardColumnID(board, doneID)) {
		t.Fatalf("rules were not rebound:\n%s", rules)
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
		Kind: automation.EventAdded, CardKey: "board:" + board + "#8", ColumnID: observation.BoardColumnID(board, doneID),
		ColumnName: "Done", Title: "Beta",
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
	h, folder, board, _ := setupBindingHost(t, true)
	report, err := h.ReviewRuleBindings()
	if err != nil {
		t.Fatal(err)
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

	// A fresh review can see the external edit, and the binding edit must be
	// settled first instead of being folded into the rebind.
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
	// The board moved again after the review was taken.
	if err := os.WriteFile(board, []byte(bindingBoardAfter+"## Later\n- [ ] Delta\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.RebindRuleColumn("build", report.RulesRevision, board, report.Items[0].BoardRevision, doneID); err == nil {
		t.Fatal("rebind accepted a board revision that changed after review")
	}
}

func TestRebindRefusesAReviewedRulesRevisionThatWasSuperseded(t *testing.T) {
	h, folder, board, _ := setupBindingHost(t, true)
	report, err := h.ReviewRuleBindings()
	if err != nil {
		t.Fatal(err)
	}
	item := report.Items[0]
	doneID := bindingColumnID(t, board, "Done")

	// Another process edits the rules and acknowledges its own exact
	// revision, so nothing is pending. The review's revision is still stale
	// and must not be applied to content the user did not see.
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
	// An unverifiable selector must not dispatch a guess.
	scripts := h.scriptExecutor().(*fakeScripts)
	outcome, err := h.DispatchCommitted(automation.Event{
		Kind: automation.EventAdded, CardKey: "board:" + board + "#5", ColumnID: observation.BoardColumnID(board, doneID),
		ColumnName: "Done", Title: "Beta",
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

const duplicateBindingBoardBefore = "---\nkanban-plugin: board\n---\n## Done\n- [ ] Alpha\n## Done\n- [ ] Beta\n"

func duplicateBindingRulesFor(t *testing.T, boardPath string, columnID int, fingerprint string) string {
	t.Helper()
	return "version: 1\nrules:\n" +
		"  - id: build\n    name: Build handoff\n    column: '" + observation.BoardColumnID(boardPath, columnID) + "'\n" +
		"    columnName: Done\n" + fingerprint +
		"    event: added\n    action:\n      type: script\n      script: /scripts/build.sh\n    completion: manual\n"
}

func setupDuplicateBindingHost(t *testing.T, fingerprint string) (*Host, string, string) {
	t.Helper()
	dir := t.TempDir()
	board := writeTestNote(t, dir, "Board.md", duplicateBindingBoardBefore)
	folder := filepath.Join(dir, "automation")
	content, err := os.ReadFile(board)
	if err != nil {
		t.Fatal(err)
	}
	var doneIDs []int
	for _, column := range markdown.ParseBoard(string(content)).Columns {
		if column.Title == "Done" {
			doneIDs = append(doneIDs, column.ID)
		}
	}
	if len(doneIDs) != 2 {
		t.Fatalf("fixture Done columns = %#v", doneIDs)
	}
	writeRules(t, folder, duplicateBindingRulesFor(t, board, doneIDs[1], fingerprint))
	workspacePath := testObservationWorkspace(t, dir, func(ws *workspace.Workspace, dir string) {
		ws.RecordOpenBoard(board, "Board")
	})
	h := testHost(t, dir, Options{WorkspacePath: workspacePath, AutomationFolder: folder, ScriptExecutor: &fakeScripts{}})
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	// A third identical heading appears above both, so the stored line now
	// reaches a different "Done" column.
	shifted := "---\nkanban-plugin: board\n---\n## Done\n- [ ] Gamma\n## Done\n- [ ] Alpha\n## Done\n- [ ] Beta\n"
	if err := os.WriteFile(board, []byte(shifted), 0o600); err != nil {
		t.Fatal(err)
	}
	return h, folder, board
}

func TestReviewRuleBindingsPausesASameTitleDuplicateShiftAndRebindsExplicitly(t *testing.T) {
	h, folder, board := setupDuplicateBindingHost(t, "    columnOccurrence: 2\n    columnOccurrences: 2\n")
	report, err := h.ReviewRuleBindings()
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Items) != 1 {
		t.Fatalf("review items = %#v, want the duplicate-heading rule", report.Items)
	}
	item := report.Items[0]
	if item.State != automation.BindingAmbiguous || item.SuggestedID != -1 {
		t.Fatalf("same-title shift = %#v, want an explicit choice", item)
	}
	if len(item.Candidates) != 3 {
		t.Fatalf("candidates = %#v, want all three identical headings", item.Candidates)
	}
	scripts := h.scriptExecutor().(*fakeScripts)
	boardBefore, err := os.ReadFile(board)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := h.DispatchCommitted(automation.Event{
		Kind: automation.EventAdded, CardKey: "board:" + board + "#6",
		ColumnID: observation.BoardColumnID(board, item.ColumnID), ColumnName: "Done", Title: "Alpha",
	}, "same-title-shift-revision")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 0 {
		t.Fatalf("a same-title shifted selector ran its script %d time(s)", scripts.count())
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunSkipped {
		t.Fatalf("runs = %#v, want one skipped run", outcome.Runs)
	}

	// The user explicitly chooses the column that carried the original
	// heading, now the third "Done" occurrence.
	content, err := os.ReadFile(board)
	if err != nil {
		t.Fatal(err)
	}
	columns := markdown.ParseBoard(string(content)).Columns
	if len(columns) != 3 {
		t.Fatalf("shifted columns = %#v", columns)
	}
	bound := columns[2]
	if bound.Title != "Done" {
		t.Fatalf("fixture third column = %#v", bound)
	}
	rebound, err := h.RebindRuleColumn("build", report.RulesRevision, board, item.BoardRevision, bound.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !rebound.AcknowledgmentCarried || !rebound.Status.Enabled {
		t.Fatalf("rebind acknowledgment outcome = %#v", rebound)
	}
	decoded, err := automation.DecodeRules(bindingRuleText(t, folder))
	if err != nil {
		t.Fatal(err)
	}
	rule, ok := decoded.Rule("build")
	if !ok || rule.ColumnID != observation.BoardColumnID(board, bound.ID) ||
		rule.ColumnOccurrence != 3 || rule.ColumnOccurrences != 3 {
		t.Fatalf("rebound duplicate rule = %#v", rule)
	}
	if scripts.count() != 0 {
		t.Fatal("rebinding dispatched a script")
	}
	boardAfter, err := os.ReadFile(board)
	if err != nil {
		t.Fatal(err)
	}
	if string(boardAfter) != string(boardBefore) {
		t.Fatal("the rebind rewrote the board")
	}

	outcome, err = h.DispatchCommitted(automation.Event{
		Kind: automation.EventAdded, CardKey: "board:" + board + "#8",
		ColumnID: observation.BoardColumnID(board, bound.ID), ColumnName: "Done", Title: "Beta",
	}, "rebound-same-title-revision")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 1 {
		t.Fatalf("script runs after the explicit rebind = %d, want one", scripts.count())
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].RuleID != "build" {
		t.Fatalf("runs after rebind = %#v", outcome.Runs)
	}
}

func TestReviewRuleBindingsPausesALegacyDuplicateHeadingBinding(t *testing.T) {
	h, folder, board := setupDuplicateBindingHost(t, "")
	report, err := h.ReviewRuleBindings()
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Items) != 1 || report.Items[0].State != automation.BindingAmbiguous {
		t.Fatalf("review items = %#v, want the unproven duplicate binding", report.Items)
	}
	if !strings.Contains(report.Items[0].Reason, "occurrence") {
		t.Fatalf("legacy review reason = %q", report.Items[0].Reason)
	}
	scripts := h.scriptExecutor().(*fakeScripts)
	outcome, err := h.DispatchCommitted(automation.Event{
		Kind: automation.EventAdded, CardKey: "board:" + board + "#6",
		ColumnID: observation.BoardColumnID(board, report.Items[0].ColumnID), ColumnName: "Done", Title: "Alpha",
	}, "legacy-duplicate-revision")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 0 {
		t.Fatalf("an unproven duplicate binding ran %d script(s)", scripts.count())
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunSkipped {
		t.Fatalf("runs = %#v, want a skipped unproven binding", outcome.Runs)
	}

	// The review is the only way forward: an explicit choice records the
	// occurrence, keeps the existing binding and acknowledgment, and then
	// the same column can dispatch again.
	item := report.Items[0]
	var same automation.ColumnChoice
	for _, choice := range item.Columns {
		if choice.ID == item.ColumnID {
			same = choice
		}
	}
	if same.ID != item.ColumnID {
		t.Fatalf("selector column %d is missing from the chooser %#v", item.ColumnID, item.Columns)
	}
	rebound, err := h.RebindRuleColumn("build", report.RulesRevision, board, item.BoardRevision, same.ID)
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
	if !ok || rule.ColumnID != observation.BoardColumnID(board, same.ID) ||
		rule.ColumnOccurrence != same.Occurrence || rule.ColumnOccurrences != same.Occurrences {
		t.Fatalf("legacy rebound rule = %#v, want the explicitly chosen %#v", rule, same)
	}
	if scripts.count() != 0 {
		t.Fatal("rebinding dispatched a script")
	}
	outcome, err = h.DispatchCommitted(automation.Event{
		Kind: automation.EventAdded, CardKey: "board:" + board + "#6",
		ColumnID: observation.BoardColumnID(board, same.ID), ColumnName: "Done", Title: "Alpha",
	}, "legacy-duplicate-rebound-revision")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 1 {
		t.Fatalf("script runs after the legacy rebind = %d, want one", scripts.count())
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].RuleID != "build" {
		t.Fatalf("runs after the legacy rebind = %#v", outcome.Runs)
	}
}

func TestReviewRuleBindingsDoesNotWriteAnything(t *testing.T) {
	h, folder, board, workspacePath := setupBindingHost(t, true)
	rulesBefore := bindingRuleText(t, folder)
	boardBefore, err := os.ReadFile(board)
	if err != nil {
		t.Fatal(err)
	}
	workspaceBefore, err := os.ReadFile(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.ReviewRuleBindings(); err != nil {
		t.Fatal(err)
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
