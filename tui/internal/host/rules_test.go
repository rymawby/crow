package host

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crow/tui/internal/automation"
	"crow/tui/internal/safeio"
)

func automationConfigFixture(t *testing.T) (dir, folder, workspacePath, script string, scripts *fakeScripts, h *Host) {
	t.Helper()
	dir = t.TempDir()
	workspacePath = filepath.Join(dir, "workspace.json")
	writeWorkspace(t, workspacePath)
	folder = filepath.Join(dir, "automation")
	writeRules(t, folder, `
version: 1
rules:
  - id: inbox-script
    name: Inbox script
    column: inbox
    event: added
    action:
      type: script
      script: inbox.sh
    completion: manual
`)
	script = filepath.Join(folder, "inbox.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	scripts = &fakeScripts{}
	h = testHost(t, dir, Options{WorkspacePath: workspacePath, AutomationFolder: folder, ScriptExecutor: scripts})
	return dir, folder, workspacePath, script, scripts, h
}

func TestRuleCatalogResolvesFolderRelativeScriptsAndExactRevisions(t *testing.T) {
	_, folder, _, script, _, h := automationConfigFixture(t)
	catalog, err := h.RuleCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if catalog.RulesPath != filepath.Join(folder, "rules.yaml") {
		t.Fatalf("rules path = %q", catalog.RulesPath)
	}
	if catalog.Folder != folder {
		t.Fatalf("folder = %q, want %q", catalog.Folder, folder)
	}
	if len(catalog.Rules) != 1 {
		t.Fatalf("rules = %#v", catalog.Rules)
	}
	view := catalog.Rules[0]
	if view.Rule.ID != "inbox-script" || view.Rule.Completion != automation.CompletionManual {
		t.Fatalf("rule = %+v", view.Rule)
	}
	if view.ScriptPath != script {
		t.Fatalf("script path = %q, want %q", view.ScriptPath, script)
	}
	if !view.ScriptExists || view.ScriptRevision != automation.Revision("#!/bin/sh\n") {
		t.Fatalf("script status = %+v", view)
	}
	if catalog.Enabled {
		t.Fatal("reading the catalog enabled automation")
	}
}

func TestSaveAutomationScriptRequiresAConfiguredRuleAndExactSourceRevision(t *testing.T) {
	_, folder, _, script, scripts, h := automationConfigFixture(t)
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	catalog, err := h.RuleCatalog()
	if err != nil {
		t.Fatal(err)
	}
	rulesRevision := catalog.RulesRevision
	scriptRevision := catalog.Rules[0].ScriptRevision

	unreferenced := filepath.Join(folder, "other.sh")
	if err := os.WriteFile(unreferenced, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := h.SaveAutomationScript(unreferenced, automation.Revision("#!/bin/sh\n"), rulesRevision, "#!/bin/sh\necho nope\n"); err == nil {
		t.Fatal("an unreferenced script was editable through the automation surface")
	}
	if _, err := h.SaveAutomationScript(script, "stale", rulesRevision, "#!/bin/sh\necho nope\n"); !errors.Is(err, safeio.ErrChanged) {
		t.Fatalf("stale script revision error = %v", err)
	}
	if _, err := h.SaveAutomationScript(script, scriptRevision, "stale-rules", "#!/bin/sh\necho nope\n"); err == nil {
		t.Fatal("a stale rules revision was accepted for a script save")
	}

	updated := "#!/bin/sh\necho saved\n"
	if _, err := h.SaveAutomationScript(script, scriptRevision, rulesRevision, updated); err != nil {
		t.Fatal(err)
	}
	if got := string(mustRead(t, script)); got != updated {
		t.Fatalf("script = %q, want the saved text", got)
	}
	if scripts.count() != 0 {
		t.Fatal("saving the script executed it")
	}
	status, err := h.PreviewAutomationStatus()
	if err != nil {
		t.Fatal(err)
	}
	var pause bool
	for _, change := range status.Pending {
		if change.Kind == automation.ChangeScript && change.Valid {
			pause = true
		}
	}
	if !pause {
		t.Fatalf("saved script did not await acknowledgment: %#v", status.Pending)
	}
	outcome, err := h.DispatchCommitted(inboxEvent(), "after-save")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 0 {
		t.Fatal("an unacknowledged saved script ran")
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunSkipped {
		t.Fatalf("runs = %#v, want a skipped run", outcome.Runs)
	}
}

func TestSaveAutomationRulesValidatesAndNeverApproves(t *testing.T) {
	_, folder, _, _, scripts, h := automationConfigFixture(t)
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	catalog, err := h.RuleCatalog()
	if err != nil {
		t.Fatal(err)
	}
	rulesPath := filepath.Join(folder, "rules.yaml")
	before := string(mustRead(t, rulesPath))

	if _, err := h.SaveAutomationRules("version: 1\nrules: [bad\n", catalog.RulesRevision); err == nil {
		t.Fatal("invalid rules were accepted")
	}
	if got := string(mustRead(t, rulesPath)); got != before {
		t.Fatal("an invalid edit rewrote the rules")
	}
	if _, err := h.SaveAutomationRules(before, "stale"); !errors.Is(err, safeio.ErrChanged) {
		t.Fatalf("stale rules revision error = %v", err)
	}

	updated := strings.Replace(before, "name: Inbox script", "name: Inbox script edited", 1)
	status, err := h.SaveAutomationRules(updated, catalog.RulesRevision)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(mustRead(t, rulesPath)); got != updated {
		t.Fatal("the valid edit was not saved")
	}
	if scripts.count() != 0 {
		t.Fatal("saving the rules executed a script")
	}
	var pause bool
	for _, change := range status.Pending {
		if change.Kind == automation.ChangeRules && change.Valid {
			pause = true
		}
	}
	if !pause {
		t.Fatalf("saved rules did not await acknowledgment: %#v", status.Pending)
	}
	outcome, err := h.DispatchCommitted(inboxEvent(), "after-rules-save")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 0 {
		t.Fatal("a rule saved through the host ran before acknowledgment")
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunSkipped {
		t.Fatalf("runs = %#v, want a skipped run", outcome.Runs)
	}
}

func TestScriptOutsideAutomationFolderIsListedButNotEditable(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	writeWorkspace(t, workspacePath)
	folder := filepath.Join(dir, "automation")
	outside := filepath.Join(dir, "outside.sh")
	if err := os.WriteFile(outside, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeRules(t, folder, `
version: 1
rules:
  - id: outside-script
    name: Outside script
    column: inbox
    event: added
    action:
      type: script
      script: `+outside+`
    completion: manual
`)
	h := testHost(t, dir, Options{WorkspacePath: workspacePath, AutomationFolder: folder, ScriptExecutor: &fakeScripts{}})
	catalog, err := h.RuleCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Rules) != 1 || !catalog.Rules[0].ScriptExists || catalog.Rules[0].ScriptEditable {
		t.Fatalf("outside script view = %+v", catalog.Rules)
	}
	if _, err := h.SaveAutomationScript(outside, catalog.Rules[0].ScriptRevision, catalog.RulesRevision, "#!/bin/sh\necho nope\n"); err == nil {
		t.Fatal("a script outside the automation folder was editable")
	}
	if got := string(mustRead(t, outside)); got != "#!/bin/sh\n" {
		t.Fatalf("outside script = %q, want it unchanged", got)
	}
}

func TestSharedRelativeScriptEditPausesEveryReferencingRule(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	writeWorkspace(t, workspacePath)
	folder := filepath.Join(dir, "automation")
	writeRules(t, folder, `
version: 1
rules:
  - id: inbox-one
    name: Inbox one
    column: inbox
    event: added
    action:
      type: script
      script: inbox.sh
    completion: manual
  - id: inbox-two
    name: Inbox two
    column: inbox
    event: added
    action:
      type: script
      script: inbox.sh
    completion: manual
`)
	script := filepath.Join(folder, "inbox.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	scripts := &fakeScripts{}
	h := testHost(t, dir, Options{WorkspacePath: workspacePath, AutomationFolder: folder, ScriptExecutor: scripts})
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	catalog, err := h.RuleCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Rules) != 2 || catalog.Rules[0].ScriptPath != script {
		t.Fatalf("catalog = %#v", catalog.Rules)
	}
	if _, err := h.SaveAutomationScript(script, catalog.Rules[0].ScriptRevision, catalog.RulesRevision, "#!/bin/sh\necho edited\n"); err != nil {
		t.Fatal(err)
	}
	outcome, err := h.DispatchCommitted(inboxEvent(), "shared-script-edit")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 0 {
		t.Fatal("an edited shared script ran before acknowledgment")
	}
	if len(outcome.Runs) != 2 {
		t.Fatalf("runs = %#v, want one skipped run per referencing rule", outcome.Runs)
	}
	for _, run := range outcome.Runs {
		if run.State != automation.RunSkipped {
			t.Fatalf("run %s state = %s, want skipped", run.RuleID, run.State)
		}
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
