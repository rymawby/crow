package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crow/tui/internal/markdown"
)

func TestAutomationCLIDispatchFollowsNamedColumnAfterShift(t *testing.T) {
	dir := t.TempDir()
	board := filepath.Join(dir, "Board.md")
	before := "---\nkanban-plugin: board\n---\n## Done\n- [ ] Alpha\n"
	if err := os.WriteFile(board, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(board)
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, "automation")
	rules := "version: 1\nrules:\n  - id: done-rule\n    name: Done rule\n    column: 'board:" + canonical + "#2'\n    columnName: Done\n    event: added\n    action:\n      type: script\n      script: /scripts/done.sh\n    completion: manual\n"
	writeCLIRules(t, folder, rules)
	scripts := &cliScripts{}
	env := automationEnv(t, dir, map[string]string{"CROW_AUTOMATION_FOLDER": folder})
	env.ScriptExecutor = scripts
	if code, _, errOut := run(t, env, "automation", "acknowledge"); code != 0 {
		t.Fatalf("acknowledge = %d %s", code, errOut)
	}
	// Inserting a column above shifts Done down; the event uses the new line id.
	shifted := "---\nkanban-plugin: board\n---\n## Later\n- [ ] Something\n## Done\n- [ ] Alpha\n- [ ] Beta\n"
	if err := os.WriteFile(board, []byte(shifted), 0o600); err != nil {
		t.Fatal(err)
	}
	doneLine := markdown.ParseBoard(shifted).Columns[1].ID
	column := "board:" + canonical + "#" + itoa(doneLine)
	code, out, errOut := run(t, env, "automation", "dispatch",
		"--column", column,
		"--card", "board:"+canonical+"#6",
		"--title", "Beta",
		"--revision", "cli-shift-1",
	)
	if code != 0 || scripts.count() != 1 {
		t.Fatalf("dispatch = %d calls = %d out=%s err=%s", code, scripts.count(), out, errOut)
	}
	if !strings.Contains(out, "started") {
		t.Fatalf("dispatch output = %q", out)
	}

	// Mark the first manual task complete before rerunning the same card/rule.
	code, statusOut, errOut := run(t, env, "automation", "status", "--json")
	if code != 0 {
		t.Fatalf("status = %d %s", code, errOut)
	}
	var status struct {
		Runs []struct {
			ID    string
			State string
		}
	}
	if err := json.Unmarshal([]byte(statusOut), &status); err != nil {
		t.Fatal(err)
	}
	completed := false
	for _, item := range status.Runs {
		if item.State == "started" {
			if code, _, errOut := run(t, env, "automation", "complete", "--run", item.ID); code != 0 {
				t.Fatalf("complete = %d %s", code, errOut)
			}
			completed = true
		}
	}
	if !completed {
		t.Fatalf("no active manual run to complete in %s", statusOut)
	}
	// Rerun uses the same named rule with the current line id.
	code, out, errOut = run(t, env, "automation", "dispatch",
		"--column", column,
		"--card", "board:"+canonical+"#6",
		"--title", "Beta",
		"--rule", "done-rule",
		"--revision", "cli-shift-1",
	)
	if code != 0 || scripts.count() != 2 {
		t.Fatalf("rerun = %d calls = %d out=%s err=%s", code, scripts.count(), out, errOut)
	}
}
