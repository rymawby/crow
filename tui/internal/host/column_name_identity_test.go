package host

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"crow/tui/internal/automation"
	"crow/tui/internal/markdown"
	"crow/tui/internal/observation"
	"crow/tui/internal/workspace"
)

const namedBoardFixture = "---\nkanban-plugin: board\n---\n## Todo\n- [ ] Existing\n## Done\n- [ ] Alpha\n"

func canonicalBoardPath(t *testing.T, path string) string {
	t.Helper()
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return canonical
}

func namedBoardRule(boardPath, selector, columnName, script string) string {
	name := "    columnName: " + columnName + "\n"
	if columnName == "" {
		name = ""
	}
	return "version: 1\nrules:\n  - id: done-rule\n    name: Done rule\n    column: '" + selector + "'\n" +
		name + "    event: added\n    action:\n      type: script\n      script: " + script + "\n    completion: manual\n"
}

func namedBoardFixtureHost(t *testing.T, boardText string, rulesFor func(board string, canonical string) string) (*Host, string, string, string, *fakeScripts) {
	t.Helper()
	dir := t.TempDir()
	board := writeTestNote(t, dir, "Board.md", boardText)
	canonical := canonicalBoardPath(t, board)
	folder := filepath.Join(dir, "automation")
	writeRules(t, folder, rulesFor(board, canonical))
	workspacePath := testObservationWorkspace(t, dir, func(ws *workspace.Workspace, dir string) {
		ws.RecordOpenBoard(board, "Board")
	})
	scripts := &fakeScripts{}
	h := testHost(t, dir, Options{
		WorkspacePath: workspacePath, AutomationFolder: folder, ScriptExecutor: scripts,
		Now: func() time.Time { return time.Unix(100, 0) },
	})
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	return h, dir, board, canonical, scripts
}

func TestObservedBoardEventFollowsNamedColumnShiftAndReruns(t *testing.T) {
	h, _, board, _, scripts := namedBoardFixtureHost(t, namedBoardFixture,
		func(_ string, canonical string) string {
			return namedBoardRule(canonical, "board:"+canonical, "Done", "/scripts/done.sh")
		})
	coordinator := observation.NewCoordinator()
	coordinator.Debounce = time.Nanosecond
	baseline, err := h.ScanObservation()
	if err != nil {
		t.Fatal(err)
	}
	coordinator.Observe(baseline, time.Unix(1, 0))

	shifted := "---\nkanban-plugin: board\n---\n## Later\n- [ ] New column\n## Todo\n- [ ] Existing\n## Done\n- [ ] Alpha\n- [ ] Beta\n"
	if err := os.WriteFile(board, []byte(shifted), 0o600); err != nil {
		t.Fatal(err)
	}
	next, err := h.ScanObservation()
	if err != nil {
		t.Fatal(err)
	}
	_ = coordinator.Observe(next, time.Unix(2, 0))
	out := coordinator.Observe(next, time.Unix(3, 0))
	if len(out.Changes) != 2 {
		t.Fatalf("observed changes = %#v, want new heading card and Done card", out.Changes)
	}
	var doneChange observation.Change
	for _, change := range out.Changes {
		if change.ColumnName == "Done" {
			doneChange = change
		}
	}
	if doneChange.ColumnOccurrence != 1 || doneChange.ColumnOccurrences != 1 {
		t.Fatalf("done change lacks current uniqueness: %#v", doneChange)
	}
	wantLine := markdown.ParseBoard(shifted).Columns[2].ID
	if !strings.HasSuffix(doneChange.ColumnID, "#"+itoaInt(wantLine)) {
		t.Fatalf("done change line id = %q, want the shifted revision line id #%d", doneChange.ColumnID, wantLine)
	}
	outcome, err := h.DispatchObserved([]observation.Change{doneChange})
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 1 || len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunStarted {
		t.Fatalf("observed dispatch runs = %#v scripts = %d", outcome.Runs, scripts.count())
	}
	if outcome.Runs[0].ColumnID != doneChange.ColumnID {
		t.Fatalf("run column = %q, want revision line id %q", outcome.Runs[0].ColumnID, doneChange.ColumnID)
	}

	for _, run := range outcome.Runs {
		if run.Active() {
			if _, err := h.CompleteRun(run.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	event := automation.Event{
		Kind: automation.EventAdded, CardKey: doneChange.CardKey,
		ColumnID: doneChange.ColumnID, ColumnName: "Done",
		Title: "Gamma", SourcePath: board, CardText: "Gamma",
	}
	rerun, err := h.Rerun(event, "done-rule")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 2 || len(rerun.Runs) != 1 || rerun.Runs[0].State != automation.RunStarted {
		t.Fatalf("rerun = %#v scripts = %d", rerun.Runs, scripts.count())
	}
	if rerun.Runs[0].ColumnID != doneChange.ColumnID {
		t.Fatalf("rerun column = %q, want current revision line id %q", rerun.Runs[0].ColumnID, doneChange.ColumnID)
	}
}

func TestDuplicateMissingLegacyAndUnavailableBoardBindingsPauseWithoutStoppingUnrelated(t *testing.T) {
	dir := t.TempDir()
	boardA := writeTestNote(t, dir, "A.md", "---\nkanban-plugin: board\n---\n## Done\n- [ ] One\n## Done\n- [ ] Two\n")
	boardB := writeTestNote(t, dir, "B.md", "---\nkanban-plugin: board\n---\n## Done\n- [ ] Other\n")
	canonicalA := canonicalBoardPath(t, boardA)
	canonicalB := canonicalBoardPath(t, boardB)
	folder := filepath.Join(dir, "automation")
	rules := "version: 1\nrules:\n" +
		"  - id: duplicate-old\n    name: Duplicate old\n    column: 'board:" + canonicalA + "#1'\n    columnName: Done\n    columnOccurrence: 2\n    columnOccurrences: 2\n    event: added\n    action:\n      type: script\n      script: /scripts/duplicate.sh\n    completion: manual\n" +
		"  - id: duplicate-new\n    name: Duplicate new\n    column: 'board:" + canonicalA + "'\n    columnName: Done\n    event: added\n    action:\n      type: script\n      script: /scripts/duplicate-new.sh\n    completion: manual\n" +
		"  - id: legacy\n    name: Legacy\n    column: 'board:" + canonicalA + "#2'\n    event: added\n    action:\n      type: script\n      script: /scripts/legacy.sh\n    completion: manual\n" +
		"  - id: other-board\n    name: Other board\n    column: 'board:" + canonicalB + "'\n    columnName: Done\n    event: added\n    action:\n      type: script\n      script: /scripts/other.sh\n    completion: manual\n"
	writeRules(t, folder, rules)
	workspacePath := testObservationWorkspace(t, dir, func(ws *workspace.Workspace, dir string) {
		ws.RecordOpenBoard(boardA, "A")
		ws.RecordOpenBoard(boardB, "B")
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
	states := map[string]automation.BindingState{}
	for _, item := range report.Items {
		states[item.RuleID] = item.State
	}
	if states["duplicate-old"] != automation.BindingAmbiguous || states["duplicate-new"] != automation.BindingAmbiguous {
		t.Fatalf("duplicate headings review states = %#v, want both ambiguous regardless of fingerprint", states)
	}
	if states["legacy"] == "" || states["other-board"] != "" {
		t.Fatalf("legacy/unrelated review states = %#v", states)
	}

	duplicate := automation.Event{
		Kind: automation.EventAdded, CardKey: "board:" + boardA + "#6",
		ColumnID:   observation.BoardColumnID(canonicalA, markdown.ParseBoard(mustReadText(t, boardA)).Columns[0].ID),
		ColumnName: "Done", Title: "Three",
	}
	outcome, err := h.DispatchCommitted(duplicate, "duplicate-revision")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 0 {
		t.Fatalf("duplicate headings ran %d script(s)", scripts.count())
	}
	var duplicateSkipped int
	for _, run := range outcome.Runs {
		if (run.RuleID == "duplicate-old" || run.RuleID == "duplicate-new") && run.State == automation.RunSkipped {
			duplicateSkipped++
			if !strings.Contains(run.Message, "Rebind") && !strings.Contains(strings.ToLower(run.Message), "duplicate") {
				t.Fatalf("duplicate skipped message = %q", run.Message)
			}
		}
	}
	if duplicateSkipped != 2 {
		t.Fatalf("duplicate skipped runs = %#v", outcome.Runs)
	}

	legacy := automation.Event{
		Kind: automation.EventAdded, CardKey: "board:" + boardA + "#6",
		ColumnID:   observation.BoardColumnID(canonicalA, markdown.ParseBoard(mustReadText(t, boardA)).Columns[0].ID),
		ColumnName: "Done", Title: "Three",
	}
	outcome, err = h.DispatchCommitted(legacy, "legacy-revision")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 0 {
		t.Fatalf("nameless legacy rule ran %d script(s)", scripts.count())
	}
	legacySkipped := false
	for _, run := range outcome.Runs {
		if run.RuleID == "legacy" && run.State == automation.RunSkipped {
			legacySkipped = true
		}
	}
	if !legacySkipped {
		t.Fatalf("legacy nameless binding did not record a skipped run: %#v", outcome.Runs)
	}

	// A unique named target on another board remains eligible.
	other := automation.Event{
		Kind: automation.EventAdded, CardKey: "board:" + boardB + "#3",
		ColumnID:   observation.BoardColumnID(canonicalB, markdown.ParseBoard(mustReadText(t, boardB)).Columns[0].ID),
		ColumnName: "Done", Title: "Unrelated",
	}
	outcome, err = h.DispatchCommitted(other, "other-board-revision")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 1 || len(outcome.Runs) != 1 || outcome.Runs[0].RuleID != "other-board" {
		t.Fatalf("unrelated rule did not run: runs=%#v scripts=%d", outcome.Runs, scripts.count())
	}

	// Missing/renamed heading pauses and offers an explicit rebind.
	renamed := strings.Replace(mustReadText(t, boardB), "## Done", "## Finished", 1)
	if err := os.WriteFile(boardB, []byte(renamed), 0o600); err != nil {
		t.Fatal(err)
	}
	report, err = h.ReviewRuleBindings()
	if err != nil {
		t.Fatal(err)
	}
	foundMissing := false
	for _, item := range report.Items {
		if item.RuleID == "other-board" && item.State == automation.BindingUnresolved {
			foundMissing = true
		}
	}
	if !foundMissing {
		t.Fatalf("renamed heading review = %#v", report.Items)
	}
	outcome, err = h.DispatchCommitted(automation.Event{
		Kind: automation.EventAdded, CardKey: "board:" + boardB + "#3",
		ColumnID:   observation.BoardColumnID(canonicalB, markdown.ParseBoard(renamed).Columns[0].ID),
		ColumnName: "Finished", Title: "After rename",
	}, "renamed-revision")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 1 {
		t.Fatalf("renamed heading ran a script: %d", scripts.count())
	}
	_ = outcome
}

func TestAssignAndRebindWriteCanonicalNameBindingsAndPreserveAcknowledgmentSafeguards(t *testing.T) {
	dir := t.TempDir()
	board := writeTestNote(t, dir, "Board.md", namedBoardFixture)
	canonical := canonicalBoardPath(t, board)
	folder := filepath.Join(dir, "automation")
	writeRules(t, folder, "version: 1\nrules:\n  - id: legacy\n    name: Legacy\n    column: 'board:"+canonical+"#0'\n    event: added\n    action:\n      type: script\n      script: /scripts/done.sh\n    completion: manual\n")
	workspacePath := testObservationWorkspace(t, dir, func(ws *workspace.Workspace, dir string) {
		ws.RecordOpenBoard(board, "Board")
	})
	h := testHost(t, dir, Options{WorkspacePath: workspacePath, AutomationFolder: folder, ScriptExecutor: &fakeScripts{}})
	choices, err := h.RuleColumnChoices()
	if err != nil {
		t.Fatal(err)
	}
	var done RuleColumnChoice
	for _, choice := range choices {
		if choice.BoardPath == board && choice.Name == "Done" {
			done = choice
		}
	}
	if done.ID == "" {
		t.Fatalf("no Done choice in %#v", choices)
	}
	catalog, err := h.RuleCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.AssignRuleColumn("legacy", catalog.RulesRevision, done); err != nil {
		t.Fatal(err)
	}
	text := mustReadText(t, filepath.Join(folder, "rules.yaml"))
	if !strings.Contains(text, "column: 'board:"+board+"'") || strings.Contains(text, "/Board.md#") ||
		strings.Contains(text, "columnOccurrence") {
		t.Fatalf("assigned rules = \n%s", text)
	}
	if !strings.Contains(text, "columnName: Done") {
		t.Fatalf("assigned rules lack columnName (canonical %s):\n%s", canonical, text)
	}
	status, err := h.PreviewAutomationStatus()
	if err != nil {
		t.Fatal(err)
	}
	if status.Enabled {
		t.Fatal("assignment silently enabled automation")
	}

	// Rebinding after an external rule edit is blocked until acknowledgment,
	// and a fresh explicit rebind carries only an already-enabled exact revision.
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(board, []byte(namedBoardFixture+"## Finished\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	report, err := h.ReviewRuleBindings()
	if err != nil {
		t.Fatal(err)
	}
	// The rule is current by unique name after a later heading appears.
	if len(report.Items) != 0 || report.Current != 1 {
		t.Fatalf("later heading made unique binding stale: %#v", report)
	}

	// A legacy nameless rule needs explicit review before it can bind.
	writeRules(t, folder, "version: 1\nrules:\n  - id: legacy\n    name: Legacy\n    column: 'board:"+canonical+"#0'\n    event: added\n    action:\n      type: script\n      script: /scripts/done.sh\n    completion: manual\n")
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	report, err = h.ReviewRuleBindings()
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Items) != 1 || report.Items[0].RuleID != "legacy" {
		t.Fatalf("legacy report = %#v", report)
	}
	item := report.Items[0]
	if _, err := h.RebindRuleColumn("legacy", report.RulesRevision, board, item.BoardRevision, done.ColumnID); err != nil {
		t.Fatal(err)
	}
	reboundText := mustReadText(t, filepath.Join(folder, "rules.yaml"))
	if !strings.Contains(reboundText, "column: 'board:"+canonical+"'") ||
		!strings.Contains(reboundText, "columnName: Done") {
		t.Fatalf("rebound rules = \n%s", reboundText)
	}
	status, err = h.PreviewAutomationStatus()
	if err != nil {
		t.Fatal(err)
	}
	if !status.Enabled {
		t.Fatal("exact reviewed rebind did not carry an enabled acknowledgment")
	}
}

func itoaInt(value int) string { return strconv.Itoa(value) }

func mustReadText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
