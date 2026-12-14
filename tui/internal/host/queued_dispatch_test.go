package host

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crow/tui/internal/automation"
)

const queuedRules = `
version: 1
rules:
  - id: first
    name: First
    column: inbox
    event: added
    order: 0
    action:
      type: script
      script: first.sh
      interpreter: /bin/sh
    completion: manual
  - id: second
    name: Second
    column: inbox
    event: added
    order: 1
    action:
      type: script
      script: second.sh
      interpreter: /bin/sh
    completion: manual
`

// TestQueuedRuleIsSkippedWhenItsScriptChangesDuringEarlierAction exercises the
// whole host boundary with isolated fixture scripts. The first action rewrites
// the second rule's script while it is running; the revision recheck before the
// queued action must record Skipped instead of launching the changed bytes.
func TestQueuedRuleIsSkippedWhenItsScriptChangesDuringEarlierAction(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	writeWorkspace(t, workspacePath)
	folder := filepath.Join(dir, "automation")
	writeRules(t, folder, queuedRules)

	first := filepath.Join(folder, "first.sh")
	second := filepath.Join(folder, "second.sh")
	firstText := "#!/bin/sh\n" +
		"printf first > ../first-ran.txt\n" +
		"cat > second.sh <<'EOF'\n" +
		"#!/bin/sh\n" +
		"# changed outside Crow while the first action was running\n" +
		"printf second > ../second-ran.txt\n" +
		"EOF\n"
	if err := os.WriteFile(first, []byte(firstText), 0o700); err != nil {
		t.Fatal(err)
	}
	reviewedSecond := "#!/bin/sh\nprintf second > ../second-ran.txt\n"
	if err := os.WriteFile(second, []byte(reviewedSecond), 0o600); err != nil {
		t.Fatal(err)
	}

	// No ScriptExecutor is injected: this runs the disposable fixture scripts
	// through the real process boundary.
	h := testHost(t, dir, Options{WorkspacePath: workspacePath, AutomationFolder: folder})
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}

	outcome, err := h.DispatchCommitted(inboxEvent(), "queued-edit")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "first-ran.txt")); err != nil {
		t.Fatalf("the in-flight first action did not run: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "second-ran.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the queued action launched bytes changed after acknowledgment")
	}
	if got := runIDs(outcome.Runs); len(got) != 2 || got[0] != "first" || got[1] != "second" {
		t.Fatalf("runs = %v, want the configured order", got)
	}
	if outcome.Runs[0].State != automation.RunStarted {
		t.Fatalf("first run = %+v, want it preserved as started", outcome.Runs[0])
	}
	if outcome.Runs[1].State != automation.RunSkipped {
		t.Fatalf("second run = %+v, want skipped", outcome.Runs[1])
	}
	if !strings.Contains(outcome.Runs[1].Message, "changed outside Crow") {
		t.Fatalf("skipped reason = %q", outcome.Runs[1].Message)
	}
	if !hasScriptPending(outcome.Pending, second) {
		t.Fatalf("pending changes = %+v, want the changed second script", outcome.Pending)
	}

	// The skipped event is recorded, never replayed automatically.
	if _, err := os.Stat(filepath.Join(dir, "second-ran.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a skipped queued action was replayed")
	}
	status, err := h.AutomationStatus()
	if err != nil {
		t.Fatal(err)
	}
	if !hasScriptPending(status.Pending, second) {
		t.Fatalf("status pending = %+v, want the changed second script", status.Pending)
	}
	again, err := h.DispatchCommitted(inboxEvent(), "queued-edit")
	if err != nil {
		t.Fatal(err)
	}
	if !again.Duplicate || len(again.Runs) != 0 {
		t.Fatalf("repeated observation = %+v, want the claimed event suppressed", again)
	}
}

// sequenceScripts lets a fixture acknowledge a changed later script while the
// first action is running, then delegate the queued launch to the real OS
// executor so the reviewed-byte check is exercised.
type sequenceScripts struct {
	run func(automation.ScriptRequest) automation.ScriptResult
}

func (s sequenceScripts) Run(request automation.ScriptRequest) automation.ScriptResult {
	return s.run(request)
}

func TestAcknowledgedEditDuringEarlierActionResumesQueuedRuleWithReviewedBytes(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	writeWorkspace(t, workspacePath)
	folder := filepath.Join(dir, "automation")
	writeRules(t, folder, queuedRules)

	first := filepath.Join(folder, "first.sh")
	second := filepath.Join(folder, "second.sh")
	if err := os.WriteFile(first, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	reviewedSecond := "#!/bin/sh\nprintf second > ../second-ran.txt\n"
	if err := os.WriteFile(second, []byte(reviewedSecond), 0o600); err != nil {
		t.Fatal(err)
	}
	changedSecond := reviewedSecond + "# acknowledged during the first action\n"

	var h *Host
	var revisions []string
	executor := sequenceScripts{run: func(request automation.ScriptRequest) automation.ScriptResult {
		if len(revisions) == 0 {
			revisions = append(revisions, request.ReviewedRevision)
			if err := os.WriteFile(second, []byte(changedSecond), 0o600); err != nil {
				return automation.ScriptResult{Status: -1, Error: err.Error()}
			}
			if _, err := h.AcknowledgeAutomation(); err != nil {
				return automation.ScriptResult{Status: -1, Error: err.Error()}
			}
			return automation.ScriptResult{}
		}
		revisions = append(revisions, request.ReviewedRevision)
		return (automation.OSScriptExecutor{}).Run(request)
	}}
	h = testHost(t, dir, Options{WorkspacePath: workspacePath, AutomationFolder: folder, ScriptExecutor: executor})
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}

	outcome, err := h.DispatchCommitted(inboxEvent(), "mid-run-ack")
	if err != nil {
		t.Fatal(err)
	}
	if len(outcome.Runs) != 2 || outcome.Runs[1].State != automation.RunStarted {
		t.Fatalf("runs = %+v, want the acknowledged second action started", outcome.Runs)
	}
	if len(revisions) != 2 {
		t.Fatalf("reviewed revisions = %v, want one per script action", revisions)
	}
	if revisions[1] != automation.Revision(changedSecond) || revisions[1] == automation.Revision(reviewedSecond) {
		t.Fatalf("second reviewed revision = %q, want the acknowledged changed bytes", revisions[1])
	}
	if data, err := os.ReadFile(filepath.Join(dir, "second-ran.txt")); err != nil || string(data) != "second" {
		t.Fatalf("second marker = %q error = %v", data, err)
	}
	for _, change := range outcome.Pending {
		if change.Kind == automation.ChangeScript {
			t.Fatalf("pending changes = %+v, want none after the acknowledgment", outcome.Pending)
		}
	}
}

func runIDs(runs []automation.Run) []string {
	ids := make([]string, len(runs))
	for index, run := range runs {
		ids[index] = run.RuleID
	}
	return ids
}

func hasScriptPending(changes []automation.PendingChange, path string) bool {
	target := automation.CanonicalPath(path)
	for _, change := range changes {
		if change.Kind == automation.ChangeScript && automation.CanonicalPath(change.Path) == target {
			return true
		}
	}
	return false
}

func TestAcknowledgedRuleRemovalDoesNotLaunchOldQueuedRule(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	writeWorkspace(t, workspacePath)
	folder := filepath.Join(dir, "automation")
	writeRules(t, folder, queuedRules)
	for _, name := range []string{"first.sh", "second.sh"} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte("#!/bin/sh\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	var h *Host
	launches := 0
	executor := sequenceScripts{run: func(automation.ScriptRequest) automation.ScriptResult {
		launches++
		if launches == 1 {
			firstRule, _, _ := strings.Cut(queuedRules, "  - id: second")
			writeRules(t, folder, firstRule)
			if _, err := h.AcknowledgeAutomation(); err != nil {
				t.Fatal(err)
			}
		}
		return automation.ScriptResult{}
	}}
	h = testHost(t, dir, Options{WorkspacePath: workspacePath, AutomationFolder: folder, ScriptExecutor: executor})
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	outcome, err := h.DispatchCommitted(inboxEvent(), "removed-queued-rule")
	if err != nil {
		t.Fatal(err)
	}
	if launches != 1 || len(outcome.Runs) != 2 || outcome.Runs[1].State != automation.RunSkipped {
		t.Fatalf("launches=%d runs=%+v, want the removed rule skipped", launches, outcome.Runs)
	}
}
