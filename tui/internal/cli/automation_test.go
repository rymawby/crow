package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"crow/tui/internal/automation"
	"crow/tui/internal/handoff"
)

const cliRules = `
version: 1
rules:
  - id: inbox-script
    name: Inbox script
    column: inbox
    event: added
    action:
      type: script
      script: /scripts/inbox.sh
    completion: manual
`

type cliScripts struct {
	mu    sync.Mutex
	calls []automation.ScriptRequest
}

func (s *cliScripts) Run(request automation.ScriptRequest) automation.ScriptResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, request)
	return automation.ScriptResult{Status: 0}
}

func (s *cliScripts) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

type cliLauncher struct {
	mu     sync.Mutex
	calls  []automation.Handoff
	result automation.LaunchResult
}

func (l *cliLauncher) Launch(hand automation.Handoff) automation.LaunchResult {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, hand)
	return l.result
}

func (l *cliLauncher) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.calls)
}

type cliRunner struct {
	mu    sync.Mutex
	shows map[string]handoff.ProcessResult
}

func (r *cliRunner) Run(executable string, arguments []string, stdin []byte, timeout time.Duration) handoff.ProcessResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, result := range r.shows {
		for _, argument := range arguments {
			if argument == id {
				return result
			}
		}
	}
	return handoff.ProcessResult{Status: 0, Output: []byte(`{"threadId":"thread-started"}`)}
}

func automationEnv(t *testing.T, dir string, values map[string]string) Env {
	t.Helper()
	if values == nil {
		values = map[string]string{}
	}
	if _, ok := values["CROW_WORKSPACE_PATH"]; !ok {
		values["CROW_WORKSPACE_PATH"] = filepath.Join(dir, "workspace.json")
	}
	if _, ok := values["CROW_CAPTURE_STAGING"]; !ok {
		values["CROW_CAPTURE_STAGING"] = filepath.Join(dir, "staging")
	}
	if _, ok := values["CROW_CAPTURE_ATTACHMENTS"]; !ok {
		values["CROW_CAPTURE_ATTACHMENTS"] = filepath.Join(dir, "attachments")
	}
	return Env{
		Stdout: &bytes.Buffer{},
		Stderr: &bytes.Buffer{},
		Stdin:  strings.NewReader(""),
		Getenv: func(key string) string { return values[key] },
		GOOS:   "linux",
		Now:    func() time.Time { return time.Unix(100, 0) },
	}
}

func writeCLIRules(t *testing.T, folder, text string) {
	t.Helper()
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "rules.yaml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAutomationCLIStatusAcknowledgeDispatchAndDedupe(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	writeCLIRules(t, folder, cliRules)
	scripts := &cliScripts{}
	env := automationEnv(t, dir, map[string]string{"CROW_AUTOMATION_FOLDER": folder})
	env.ScriptExecutor = scripts

	code, out, errOut := run(t, env, "automation", "status", "--json")
	if code != 0 {
		t.Fatalf("status = %d %s", code, errOut)
	}
	var status map[string]any
	if err := json.Unmarshal([]byte(out), &status); err != nil {
		t.Fatal(err)
	}
	if status["Enabled"] != false {
		t.Fatalf("a baseline enabled automation: %s", out)
	}
	code, _, errOut = run(t, env, "automation", "dispatch", "--column", "inbox", "--card", "inbox:1", "--title", "Test", "--revision", "rev-0")
	if code != 0 {
		t.Fatalf("dispatch before acknowledge = %d %s", code, errOut)
	}
	if scripts.count() != 0 {
		t.Fatal("a script ran before acknowledgment")
	}
	code, _, errOut = run(t, env, "automation", "acknowledge")
	if code != 0 {
		t.Fatalf("acknowledge = %d %s", code, errOut)
	}
	code, out, errOut = run(t, env, "automation", "dispatch", "--column", "inbox", "--card", "inbox:1", "--title", "Test", "--revision", "rev-1")
	if code != 0 || scripts.count() != 1 {
		t.Fatalf("dispatch = %d calls = %d out = %s err = %s", code, scripts.count(), out, errOut)
	}
	code, out, _ = run(t, env, "automation", "dispatch", "--column", "inbox", "--card", "inbox:1", "--title", "Test", "--revision", "rev-1")
	if code != 0 || !strings.Contains(out, "already dispatched") || scripts.count() != 1 {
		t.Fatalf("repeat = %d calls = %d out = %s", code, scripts.count(), out)
	}

	writeCLIRules(t, folder, strings.Replace(cliRules, "Inbox script", "Inbox script edited", 1))
	code, out, _ = run(t, env, "automation", "status", "--json")
	if code != 0 || !strings.Contains(out, "Needs") && !strings.Contains(out, "Pending") {
		// A pending change must be visible either as a list field or message.
		if !strings.Contains(out, "changed outside Crow") && !strings.Contains(out, "Acknowledge") {
			t.Fatalf("external change not reported: %s", out)
		}
	}
	code, _, _ = run(t, env, "automation", "dispatch", "--column", "inbox", "--card", "inbox:2", "--title", "Test", "--revision", "rev-2")
	if code != 0 || scripts.count() != 1 {
		t.Fatalf("externally edited rule ran: code = %d calls = %d", code, scripts.count())
	}
	code, _, errOut = run(t, env, "automation", "acknowledge")
	if code != 0 {
		t.Fatalf("re-acknowledge = %d %s", code, errOut)
	}
	code, _, errOut = run(t, env, "automation", "dispatch", "--column", "inbox", "--card", "inbox:3", "--title", "Test", "--revision", "rev-3")
	if code != 0 || scripts.count() != 2 {
		t.Fatalf("resumed dispatch = %d calls = %d %s", code, scripts.count(), errOut)
	}
}

func TestSettingsCLIShowsAndPersistsLocations(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	catalog := filepath.Join(dir, "t3-projects.json")
	env := automationEnv(t, dir, nil)
	code, out, errOut := run(t, env, "settings", "set", "--automation-folder", folder, "--t3-projects", catalog, "--t3-cli", "/opt/t3", "--json")
	if code != 0 {
		t.Fatalf("set = %d %s", code, errOut)
	}
	var saved map[string]any
	if err := json.Unmarshal([]byte(out), &saved); err != nil {
		t.Fatal(err)
	}
	if saved["AutomationFolder"] != folder || saved["T3CLIPath"] != "/opt/t3" {
		t.Fatalf("saved = %s", out)
	}
	code, out, errOut = run(t, env, "settings", "show", "--json")
	if code != 0 {
		t.Fatalf("show = %d %s", code, errOut)
	}
	var shown map[string]any
	if err := json.Unmarshal([]byte(out), &shown); err != nil {
		t.Fatal(err)
	}
	if shown["AutomationFolder"] != folder || shown["T3ProjectsPath"] != catalog {
		t.Fatalf("shown = %s", out)
	}
	if _, err := os.Stat(folder); err != nil {
		t.Fatalf("automation folder was not created: %v", err)
	}
}

func TestCaptureAndFilingCLIWiresCommittedAutomationHooks(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	writeCLIRules(t, folder, cliRules)
	scripts := &cliScripts{}
	env := automationEnv(t, dir, map[string]string{"CROW_AUTOMATION_FOLDER": folder})
	env.ScriptExecutor = scripts
	if code, _, errOut := run(t, env, "automation", "acknowledge"); code != 0 {
		t.Fatalf("acknowledge = %d %s", code, errOut)
	}
	code, out, errOut := run(t, env, "capture", "--title", "Hooked", "--json")
	if code != 0 || scripts.count() != 1 {
		t.Fatalf("capture = %d calls = %d out = %s err = %s", code, scripts.count(), out, errOut)
	}
	var captured map[string]any
	if err := json.Unmarshal([]byte(out), &captured); err != nil {
		t.Fatal(err)
	}
	id, _ := captured["id"].(string)
	code, _, errOut = run(t, env, "inbox", "file", id, "--workflow", "work", "--folder", filepath.Join(dir, "notes"))
	if code != 0 {
		t.Fatalf("file = %d %s", code, errOut)
	}
	// Filing into workflow is not the inbox column, so no second script.
	if scripts.count() != 1 {
		t.Fatalf("filing dispatched an inbox rule: %d", scripts.count())
	}
}

func TestT3CLIDraftNeverStartsAndStartTracksThenSettles(t *testing.T) {
	dir := t.TempDir()
	catalog := filepath.Join(dir, "t3-projects.json")
	if err := os.WriteFile(catalog, []byte(`[{"id":"p1","title":"Crow","path":"`+dir+`","repository":"owner/crow"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	launcher := &cliLauncher{result: automation.StartedRunLaunch(automation.ThreadRef{ThreadID: "thread-cli", ProjectID: "p1", RunID: "run-1"})}
	runner := &cliRunner{shows: map[string]handoff.ProcessResult{
		"thread-cli": {Status: 0, Output: []byte(`{"thread":{"threadId":"thread-cli","status":"completed","link":"https://t3/threads/p1/thread-cli"}}`)},
	}}
	env := automationEnv(t, dir, map[string]string{"CROW_T3_PROJECTS_PATH": catalog})
	env.T3Launcher = launcher
	env.T3CLI = &handoff.CLI{Executable: "/fake/t3", Runner: runner, Timeout: time.Second}

	code, out, errOut := run(t, env, "t3", "draft", "--project", "p1", "--title", "Build", "--payload", "Build the card", "--json")
	if code != 0 {
		t.Fatalf("draft = %d %s", code, errOut)
	}
	var draft map[string]any
	if err := json.Unmarshal([]byte(out), &draft); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(draft["url"].(string), "t3code://new?") || launcher.count() != 0 {
		t.Fatalf("draft = %s launcher calls = %d", out, launcher.count())
	}
	code, out, errOut = run(t, env, "t3", "start", "--project", "p1", "--card", "workspace:card-1", "--column", "workflow:work", "--title", "Build", "--payload", "Build the card", "--json")
	if code != 0 {
		t.Fatalf("start = %d %s", code, errOut)
	}
	var started map[string]any
	if err := json.Unmarshal([]byte(out), &started); err != nil {
		t.Fatal(err)
	}
	if launcher.count() != 1 || started["Persisted"] != true {
		t.Fatalf("started = %s launcher calls = %d", out, launcher.count())
	}
	code, _, errOut = run(t, env, "t3", "start", "--project", "p1", "--card", "workspace:card-1", "--column", "workflow:work", "--title", "Again")
	if code == 0 {
		t.Fatal("a duplicate manual start succeeded")
	}
	code, out, errOut = run(t, env, "t3", "status", "--json")
	if code != 0 || !strings.Contains(out, "thread-cli") {
		t.Fatalf("status = %d %s %s", code, out, errOut)
	}
	code, out, errOut = run(t, env, "t3", "poll", "--json")
	if code != 0 || !strings.Contains(out, "thread-cli") {
		t.Fatalf("poll = %d %s %s", code, out, errOut)
	}
	code, out, _ = run(t, env, "t3", "status", "--json")
	if code != 0 || strings.Contains(out, "thread-cli") {
		t.Fatalf("settled run still active: %s", out)
	}
}

func TestT3CLICompleteClearsTrackingWithoutStoppingAThread(t *testing.T) {
	dir := t.TempDir()
	catalog := filepath.Join(dir, "t3-projects.json")
	if err := os.WriteFile(catalog, []byte(`[{"id":"p1","title":"Crow","path":"`+dir+`"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	launcher := &cliLauncher{result: automation.StartedRunLaunch(automation.ThreadRef{ThreadID: "thread-complete"})}
	env := automationEnv(t, dir, map[string]string{"CROW_T3_PROJECTS_PATH": catalog})
	env.T3Launcher = launcher
	if code, _, errOut := run(t, env, "t3", "start", "--project", "p1", "--card", "board:/tmp/b.md#4", "--column", "board:/tmp/b.md#2", "--title", "Build"); code != 0 {
		t.Fatalf("start = %d %s", code, errOut)
	}
	code, out, errOut := run(t, env, "t3", "complete", "--card", "board:/tmp/b.md#4")
	if code != 0 || !strings.Contains(out, "not stopped") {
		t.Fatalf("complete = %d %s %s", code, out, errOut)
	}
	code, out, _ = run(t, env, "t3", "status", "--json")
	if code != 0 || strings.Contains(out, "thread-complete") {
		t.Fatalf("completed run still tracked: %s", out)
	}
}

// TestAutomationDispatchHelperProcess is the subprocess half of the
// cross-process claim test. It runs the real CLI with the real OS script
// executor and an isolated fixture script.
func TestAutomationDispatchHelperProcess(t *testing.T) {
	if os.Getenv("CROW_HELPER_DISPATCH") != "1" {
		return
	}
	args := strings.Split(os.Getenv("CROW_HELPER_ARGS"), "\x1f")
	code := Run(args, Env{Stdout: os.Stdout, Stderr: os.Stderr, Stdin: strings.NewReader("")})
	os.Exit(code)
}

func TestAutomationDispatchIsClaimedOnceAcrossRealProcesses(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	marker := filepath.Join(dir, "events.log")
	script := filepath.Join(folder, "record.sh")
	writeCLIRules(t, folder, `
version: 1
rules:
  - id: inbox-script
    name: Inbox script
    column: inbox
    event: added
    action:
      type: script
      script: `+script+`
    completion: manual
`)
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncat >> \"$CROW_TEST_MARKER\"\nprintf '\\n' >> \"$CROW_TEST_MARKER\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	env := automationEnv(t, dir, map[string]string{"CROW_AUTOMATION_FOLDER": folder})
	if code, _, errOut := run(t, env, "automation", "acknowledge"); code != 0 {
		t.Fatalf("acknowledge = %d %s", code, errOut)
	}
	injected := filepath.Join(dir, "injected-by-card-title")
	args := []string{"automation", "dispatch", "--column", "inbox", "--card", "inbox:c1", "--title", "$(touch " + injected + ")", "--revision", "rev-process"}
	start := func() *exec.Cmd {
		command := exec.Command(os.Args[0], "-test.run=^TestAutomationDispatchHelperProcess$")
		command.Env = append(os.Environ(),
			"CROW_HELPER_DISPATCH=1",
			"CROW_HELPER_ARGS="+strings.Join(args, "\x1f"),
			"CROW_TEST_MARKER="+marker,
			"CROW_WORKSPACE_PATH="+filepath.Join(dir, "workspace.json"),
			"CROW_CAPTURE_STAGING="+filepath.Join(dir, "staging"),
			"CROW_CAPTURE_ATTACHMENTS="+filepath.Join(dir, "attachments"),
			"CROW_AUTOMATION_FOLDER="+folder,
		)
		return command
	}
	first, second := start(), start()
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	if err := second.Start(); err != nil {
		t.Fatal(err)
	}
	if err := first.Wait(); err != nil {
		t.Fatalf("first process = %v", err)
	}
	if err := second.Wait(); err != nil {
		t.Fatalf("second process = %v", err)
	}
	data, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	events := 0
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) != "" {
			events++
		}
	}
	if events != 1 {
		t.Fatalf("script ran %d times across processes: %s", events, data)
	}
	if !strings.Contains(string(data), "$(touch "+injected+")") {
		t.Fatalf("card title was not passed as event data: %s", data)
	}
	if _, err := os.Stat(injected); err == nil {
		t.Fatal("card content was evaluated as shell syntax")
	}
	code, out, _ := run(t, env, "automation", "status", "--json")
	if code != 0 {
		t.Fatalf("status = %d", code)
	}
	var status map[string]any
	if err := json.Unmarshal([]byte(out), &status); err != nil {
		t.Fatal(err)
	}
	runs, _ := status["Runs"].([]any)
	if len(runs) != 1 {
		t.Fatalf("persisted runs = %s", out)
	}
}

func TestAutomationCLICompleteClearsOnlyTheChosenRun(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	writeCLIRules(t, folder, cliRules)
	scripts := &cliScripts{}
	env := automationEnv(t, dir, map[string]string{"CROW_AUTOMATION_FOLDER": folder})
	env.ScriptExecutor = scripts
	if code, _, errOut := run(t, env, "automation", "acknowledge"); code != 0 {
		t.Fatalf("acknowledge = %d %s", code, errOut)
	}
	if code, _, errOut := run(t, env, "automation", "dispatch", "--column", "inbox", "--card", "inbox:complete", "--title", "Complete", "--revision", "rev-complete"); code != 0 {
		t.Fatalf("dispatch = %d %s", code, errOut)
	}
	code, out, _ := run(t, env, "automation", "status", "--json")
	if code != 0 {
		t.Fatalf("status = %d", code)
	}
	var status struct {
		ActiveRuns []automation.Run `json:"ActiveRuns"`
	}
	if err := json.Unmarshal([]byte(out), &status); err != nil {
		t.Fatal(err)
	}
	if len(status.ActiveRuns) != 1 {
		t.Fatalf("active runs = %+v", status.ActiveRuns)
	}
	code, out, errOut := run(t, env, "automation", "complete", "--run", status.ActiveRuns[0].ID)
	if code != 0 || !strings.Contains(out, "not stopped") && !strings.Contains(out, "external thread") {
		t.Fatalf("complete = %d %s %s", code, out, errOut)
	}
	code, out, _ = run(t, env, "automation", "status", "--json")
	if code != 0 {
		t.Fatalf("status = %d", code)
	}
	if err := json.Unmarshal([]byte(out), &status); err != nil {
		t.Fatal(err)
	}
	if len(status.ActiveRuns) != 0 {
		t.Fatalf("completed run still active: %s", out)
	}
}
