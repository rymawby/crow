package host

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crow/tui/internal/automation"
	"crow/tui/internal/safeio"
	"crow/tui/internal/workspace"
)

const ruleControlRules = `# managed by the fixture
version: 1
rules:
  - id: inbox-script
    name: Inbox script
    column: inbox
    event: added
    enabled: false
    note: keep me
    action:
      type: script
      script: inbox.sh
    completion: manual
  - id: work-script
    name: Work script
    column: workflow:work
    columnName: Work
    event: added
    order: 4
    action:
      type: script
      script: inbox.sh
    completion: manual
`

func ruleControlFixture(t *testing.T) (dir, folder, workspacePath, script string, scripts *fakeScripts, h *Host) {
	t.Helper()
	dir = t.TempDir()
	workspacePath = filepath.Join(dir, "workspace.json")
	writeWorkspace(t, workspacePath)
	folder = filepath.Join(dir, "automation")
	writeRules(t, folder, ruleControlRules)
	script = filepath.Join(folder, "inbox.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	scripts = &fakeScripts{}
	h = testHost(t, dir, Options{WorkspacePath: workspacePath, AutomationFolder: folder, ScriptExecutor: scripts})
	return dir, folder, workspacePath, script, scripts, h
}

func TestSetRuleEnabledRequiresExactRevisionAndNeverApproves(t *testing.T) {
	_, folder, _, _, scripts, h := ruleControlFixture(t)
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	catalog, err := h.RuleCatalog()
	if err != nil {
		t.Fatal(err)
	}
	rulesPath := filepath.Join(folder, "rules.yaml")
	before := string(mustRead(t, rulesPath))

	if _, err := h.SetRuleEnabled("inbox-script", "stale", false); !errors.Is(err, safeio.ErrChanged) {
		t.Fatalf("stale rules revision error = %v", err)
	}
	if got := string(mustRead(t, rulesPath)); got != before {
		t.Fatal("a stale enablement change rewrote the rules")
	}
	status, err := h.SetRuleEnabled("inbox-script", catalog.RulesRevision, true)
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 0 {
		t.Fatal("changing enablement ran a script")
	}
	updated := string(mustRead(t, rulesPath))
	if !strings.Contains(updated, "note: keep me") || !strings.Contains(updated, "# managed by the fixture") {
		t.Fatalf("the unrelated document content was lost:\n%s", updated)
	}
	decoded, err := automation.DecodeRules(updated)
	if err != nil {
		t.Fatal(err)
	}
	if rule, ok := decoded.Rule("inbox-script"); !ok || !rule.Enabled {
		t.Fatalf("saved rule = %#v", rule)
	}
	var paused bool
	for _, change := range status.Pending {
		if change.Kind == automation.ChangeRules && change.Valid {
			paused = true
		}
	}
	if !paused {
		t.Fatalf("the edit was silently approved: %#v", status.Pending)
	}
	outcome, err := h.DispatchCommitted(inboxEvent(), "after-rule-toggle")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 0 {
		t.Fatal("the edited rule ran before acknowledgment")
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].RuleID != "inbox-script" {
		t.Fatalf("runs = %#v, want the matching inbox rule", outcome.Runs)
	}
	for _, run := range outcome.Runs {
		if run.State != automation.RunSkipped {
			t.Fatalf("run %s = %s, want skipped until acknowledgment", run.RuleID, run.State)
		}
	}
}

func TestMoveRuleRewritesOrderWithoutApproval(t *testing.T) {
	_, folder, _, _, scripts, h := ruleControlFixture(t)
	catalog, err := h.RuleCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.MoveRule("inbox-script", catalog.RulesRevision, 1); err != nil {
		t.Fatal(err)
	}
	decoded, err := automation.DecodeRules(string(mustRead(t, filepath.Join(folder, "rules.yaml"))))
	if err != nil {
		t.Fatal(err)
	}
	var ordered []string
	for _, rule := range decoded.OrderedRules() {
		ordered = append(ordered, rule.ID)
	}
	if got := strings.Join(ordered, ","); got != "work-script,inbox-script" {
		t.Fatalf("ordered rules = %s", got)
	}
	if scripts.count() != 0 {
		t.Fatal("reordering ran a script")
	}
	status, err := h.PreviewAutomationStatus()
	if err != nil {
		t.Fatal(err)
	}
	if status.Enabled {
		t.Fatal("reordering enabled automation")
	}
}

func TestRuleColumnChoicesIncludeStableWorkspaceAndBoardIdentities(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	writeWorkspace(t, workspacePath)
	boardPath := filepath.Join(dir, "Board.md")
	boardText := "---\n\nkanban-plugin: board\n\n---\n\n## Work\n\n## Done\n\n## Done\n"
	if err := os.WriteFile(boardPath, []byte(boardText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := workspace.Mutate(workspacePath, func(ws *workspace.Workspace) error {
		ws.OpenBoards = []workspace.OpenBoard{{Path: boardPath, Title: "Board"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, "automation")
	writeRules(t, folder, ruleControlRules)
	h := testHost(t, dir, Options{WorkspacePath: workspacePath, AutomationFolder: folder, ScriptExecutor: &fakeScripts{}})

	choices, err := h.RuleColumnChoices()
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]RuleColumnChoice{}
	for _, choice := range choices {
		byID[choice.ID] = choice
	}
	if choice, ok := byID["inbox"]; !ok || choice.Name != "Inbox" || choice.Scope != automation.ScopeInbox {
		t.Fatalf("inbox choice = %#v", byID["inbox"])
	}
	if choice, ok := byID["workflow:work"]; !ok || choice.Name != "Work" || choice.Scope != automation.ScopeWorkspace {
		t.Fatalf("work choice = %#v", byID["workflow:work"])
	}
	var boardChoices []RuleColumnChoice
	for _, choice := range choices {
		if strings.HasPrefix(choice.ID, "board:"+boardPath+"#") {
			boardChoices = append(boardChoices, choice)
		}
	}
	if len(boardChoices) != 3 {
		t.Fatalf("board choices = %#v, want three headings", boardChoices)
	}
	if boardChoices[0].Name != "Work" || boardChoices[1].Name != "Done" || boardChoices[2].Name != "Done" {
		t.Fatalf("board choice names = %#v", boardChoices)
	}
	if boardChoices[1].BoardRevision == "" || boardChoices[1].BoardRevision != boardChoices[2].BoardRevision {
		t.Fatalf("board choice revisions = %#v", boardChoices)
	}
	for _, choice := range boardChoices {
		if choice.Scope != automation.ScopeBoard || choice.BoardPath != boardPath {
			t.Fatalf("board choice = %#v", choice)
		}
	}
}

func TestAssignRuleColumnRecordsTheDuplicateHeadingOccurrence(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	writeWorkspace(t, workspacePath)
	boardPath := filepath.Join(dir, "Board.md")
	boardText := "---\nkanban-plugin: board\n---\n## Done\n- [ ] Alpha\n## Done\n- [ ] Beta\n"
	if err := os.WriteFile(boardPath, []byte(boardText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := workspace.Mutate(workspacePath, func(ws *workspace.Workspace) error {
		ws.OpenBoards = []workspace.OpenBoard{{Path: boardPath, Title: "Board"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, "automation")
	writeRules(t, folder, ruleControlRules)
	scripts := &fakeScripts{}
	h := testHost(t, dir, Options{WorkspacePath: workspacePath, AutomationFolder: folder, ScriptExecutor: scripts})
	catalog, err := h.RuleCatalog()
	if err != nil {
		t.Fatal(err)
	}
	choices, err := h.RuleColumnChoices()
	if err != nil {
		t.Fatal(err)
	}
	var second RuleColumnChoice
	for _, choice := range choices {
		if choice.Name == "Done" && choice.ColumnOccurrences == 2 && choice.ColumnOccurrence == 2 {
			second = choice
		}
	}
	if second.ID == "" {
		t.Fatalf("no second Done choice in %#v", choices)
	}
	if _, err := h.AssignRuleColumn("inbox-script", catalog.RulesRevision, second); err != nil {
		t.Fatal(err)
	}
	decoded, err := automation.DecodeRules(string(mustRead(t, filepath.Join(folder, "rules.yaml"))))
	if err != nil {
		t.Fatal(err)
	}
	rule, ok := decoded.Rule("inbox-script")
	if !ok || rule.ColumnID != automation.BoardNameSelector(boardPath) || rule.ColumnName != "Done" ||
		rule.ColumnOccurrence != 0 || rule.ColumnOccurrences != 0 {
		t.Fatalf("assigned duplicate rule = %#v", rule)
	}
	text := string(mustRead(t, filepath.Join(folder, "rules.yaml")))
	if !strings.Contains(text, "column: 'board:"+boardPath+"'") || strings.Contains(text, "columnOccurrence") {
		t.Fatalf("assignment did not write a canonical name binding:\n%s", text)
	}
	// Duplicate headings remain ambiguous automation targets after assignment.
	report, err := h.ReviewRuleBindings()
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Items) != 1 || report.Items[0].State != automation.BindingAmbiguous {
		t.Fatalf("review after duplicate assignment = %#v", report)
	}
	if scripts.count() != 0 {
		t.Fatal("assignment ran a script")
	}
}

func TestAssignRuleColumnChecksRulesAndBoardRevisions(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	writeWorkspace(t, workspacePath)
	boardPath := filepath.Join(dir, "Board.md")
	boardText := "---\n\nkanban-plugin: board\n\n---\n\n## Work\n\n## Done\n"
	if err := os.WriteFile(boardPath, []byte(boardText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := workspace.Mutate(workspacePath, func(ws *workspace.Workspace) error {
		ws.OpenBoards = []workspace.OpenBoard{{Path: boardPath, Title: "Board"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, "automation")
	writeRules(t, folder, ruleControlRules)
	scripts := &fakeScripts{}
	h := testHost(t, dir, Options{WorkspacePath: workspacePath, AutomationFolder: folder, ScriptExecutor: scripts})
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	catalog, err := h.RuleCatalog()
	if err != nil {
		t.Fatal(err)
	}
	choices, err := h.RuleColumnChoices()
	if err != nil {
		t.Fatal(err)
	}
	var boardChoice RuleColumnChoice
	for _, choice := range choices {
		if strings.HasPrefix(choice.ID, "board:"+boardPath+"#") && choice.Name == "Done" {
			boardChoice = choice
		}
	}
	if boardChoice.ID == "" {
		t.Fatalf("no board choice in %#v", choices)
	}
	if _, err := h.AssignRuleColumn("inbox-script", "stale", boardChoice); !errors.Is(err, safeio.ErrChanged) {
		t.Fatalf("stale rules revision error = %v", err)
	}
	if _, err := h.AssignRuleColumn("inbox-script", catalog.RulesRevision, boardChoice); err != nil {
		t.Fatal(err)
	}
	status, err := h.PreviewAutomationStatus()
	if err != nil {
		t.Fatal(err)
	}
	var paused bool
	for _, change := range status.Pending {
		if change.Kind == automation.ChangeRules && change.Valid {
			paused = true
		}
	}
	if !paused {
		t.Fatalf("the assignment was silently approved: %#v", status.Pending)
	}
	decoded, err := automation.DecodeRules(string(mustRead(t, filepath.Join(folder, "rules.yaml"))))
	if err != nil {
		t.Fatal(err)
	}
	rule, ok := decoded.Rule("inbox-script")
	if !ok || rule.ColumnID != automation.BoardNameSelector(boardPath) || rule.ColumnName != "Done" || rule.Scope != automation.ScopeBoard {
		t.Fatalf("assigned rule = %#v", rule)
	}
	if scripts.count() != 0 {
		t.Fatal("assignment ran a script")
	}

	catalog, err = h.RuleCatalog()
	if err != nil {
		t.Fatal(err)
	}
	choices, err = h.RuleColumnChoices()
	if err != nil {
		t.Fatal(err)
	}
	boardChoice = RuleColumnChoice{}
	for _, choice := range choices {
		if strings.HasPrefix(choice.ID, "board:"+boardPath+"#") && choice.Name == "Work" {
			boardChoice = choice
		}
	}
	if err := os.WriteFile(boardPath, []byte(strings.Replace(boardText, "## Work", "## Working", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.AssignRuleColumn("inbox-script", catalog.RulesRevision, boardChoice); err == nil {
		t.Fatal("a board changed after review was accepted")
	}
}

func TestCreateAutomationScriptRequiresAReferencedMissingPathInsideTheFolder(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	writeWorkspace(t, workspacePath)
	folder := filepath.Join(dir, "automation")
	writeRules(t, folder, `
version: 1
rules:
  - id: missing-script
    name: Missing script
    column: inbox
    event: added
    action:
      type: script
      script: new.sh
    completion: manual
`)
	scripts := &fakeScripts{}
	h := testHost(t, dir, Options{WorkspacePath: workspacePath, AutomationFolder: folder, ScriptExecutor: scripts})
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	catalog, err := h.RuleCatalog()
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(folder, "new.sh")
	text := "#!/bin/sh\necho created\n"
	status, err := h.CreateAutomationScript(target, catalog.RulesRevision, text)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("created script mode = %v, want 0700", info.Mode().Perm())
	}
	if got := string(mustRead(t, target)); got != text {
		t.Fatalf("created script = %q", got)
	}
	if scripts.count() != 0 {
		t.Fatal("creating a script executed it")
	}
	var paused bool
	for _, change := range status.Pending {
		if change.Kind == automation.ChangeScript && change.Valid {
			paused = true
		}
	}
	if !paused {
		t.Fatalf("the created script was silently approved: %#v", status.Pending)
	}
	outcome, err := h.DispatchCommitted(inboxEvent(), "after-script-create")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 0 {
		t.Fatal("the created script ran before acknowledgment")
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunSkipped {
		t.Fatalf("runs = %#v, want one skipped run", outcome.Runs)
	}

	if _, err := h.CreateAutomationScript(target, catalog.RulesRevision, "#!/bin/sh\necho replaced\n"); !errors.Is(err, safeio.ErrChanged) {
		t.Fatalf("an existing script was replaced: %v", err)
	}
	if got := string(mustRead(t, target)); got != text {
		t.Fatalf("existing script changed = %q", got)
	}
	if _, err := h.CreateAutomationScript(filepath.Join(folder, "other.sh"), catalog.RulesRevision, text); err == nil {
		t.Fatal("an unreferenced script path was created")
	}
	if _, err := h.CreateAutomationScript(filepath.Join(dir, "outside.sh"), catalog.RulesRevision, text); err == nil {
		t.Fatal("a script outside the automation folder was created")
	}
	if _, err := h.CreateAutomationScript(target, "stale", text); !errors.Is(err, safeio.ErrChanged) {
		t.Fatalf("stale rules revision error = %v", err)
	}
}
