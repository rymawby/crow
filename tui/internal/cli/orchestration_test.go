package cli

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"crow/tui/internal/orchestration"
)

type cliFakeAdapter struct {
	mu         sync.Mutex
	harness    string
	capability orchestration.Capability
	starts     []orchestration.ThreadRequest
	resumes    []orchestration.ThreadRequest
	cancels    []string
	status     orchestration.ThreadStatus
	startFn    func(orchestration.ThreadRequest) (orchestration.ThreadStartResult, error)
	resumeFn   func(orchestration.ThreadRequest) (orchestration.ThreadStartResult, error)
}

func newCLIFakeAdapter(harness string) *cliFakeAdapter {
	return &cliFakeAdapter{
		harness: harness,
		capability: orchestration.Capability{
			Harness: harness, Available: true, Installed: true,
			SupportsStart: true, SupportsStatus: true, SupportsCancel: true,
			SupportsResume: true, SupportsThreadIdentity: true,
		},
		status: orchestration.ThreadStatus{ThreadID: "thread-1", State: orchestration.ThreadRunning, Detail: "running"},
	}
}

func (a *cliFakeAdapter) Harness() string { return a.harness }
func (a *cliFakeAdapter) Capability() orchestration.Capability {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.capability
}
func (a *cliFakeAdapter) BuildStart(req orchestration.ThreadRequest) (orchestration.LaunchSpec, error) {
	return orchestration.LaunchSpec{Executable: a.harness, Args: []string{"start", req.Identity.Model}}, nil
}
func (a *cliFakeAdapter) BuildResume(req orchestration.ThreadRequest) (orchestration.LaunchSpec, error) {
	return orchestration.LaunchSpec{Executable: a.harness, Args: []string{"resume", req.ThreadID}}, nil
}
func (a *cliFakeAdapter) Start(req orchestration.ThreadRequest) (orchestration.ThreadStartResult, error) {
	a.mu.Lock()
	a.starts = append(a.starts, req)
	fn := a.startFn
	a.mu.Unlock()
	if fn != nil {
		return fn(req)
	}
	return orchestration.ThreadStartResult{ThreadID: "thread-1", Started: true, Message: "started"}, nil
}
func (a *cliFakeAdapter) Resume(req orchestration.ThreadRequest) (orchestration.ThreadStartResult, error) {
	a.mu.Lock()
	a.resumes = append(a.resumes, req)
	fn := a.resumeFn
	a.mu.Unlock()
	if fn != nil {
		return fn(req)
	}
	a.mu.Lock()
	a.status = orchestration.ThreadStatus{ThreadID: req.ThreadID, State: orchestration.ThreadRunning, Detail: "resumed"}
	a.mu.Unlock()
	return orchestration.ThreadStartResult{ThreadID: req.ThreadID, Started: true, Message: "resumed"}, nil
}
func (a *cliFakeAdapter) Status(threadID string) (orchestration.ThreadStatus, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	status := a.status
	status.ThreadID = threadID
	return status, nil
}
func (a *cliFakeAdapter) Cancel(threadID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cancels = append(a.cancels, threadID)
	a.status = orchestration.ThreadStatus{ThreadID: threadID, State: orchestration.ThreadCancelled, Detail: "cancelled"}
	return nil
}

type runCLIJSON struct {
	ID       string              `json:"id"`
	Phase    orchestration.Phase `json:"phase"`
	NotePath string              `json:"notePath"`
	Roles    map[orchestration.Role]struct {
		Harness  string `json:"harness"`
		Provider string `json:"provider"`
		Model    string `json:"model"`
		Source   string `json:"source"`
	} `json:"roles"`
	Threads  map[orchestration.Role]orchestration.ThreadRecord `json:"threads"`
	Evidence []orchestration.Evidence                          `json:"evidence"`
	Merge    orchestration.MergeState                          `json:"merge"`
	NoMerge  bool                                              `json:"noMerge"`
	Reason   string                                            `json:"noMergeReason"`
}

func TestOrchestrationCLIRunLifecycleWithFakeAdapter(t *testing.T) {
	dir := t.TempDir()
	note := filepath.Join(dir, "Plan.md")
	board := filepath.Join(dir, "Board.md")
	if err := os.WriteFile(note, []byte("---\ntitle: Plan\nimplementer:\n  harness: opencode\n  provider: opencode-go\n  model: card-model\n---\n# Plan\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(board, []byte("---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Plan]]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	adapter := newCLIFakeAdapter("opencode")
	env := automationEnv(t, dir, nil)
	env.OrchestrationAdapters = map[string]orchestration.Adapter{"opencode": adapter}

	code, out, errOut := run(t, env, "orchestration", "run", "create", "--id", "run-cli",
		"--note", note, "--board", board, "--repository", filepath.Join(dir, "repo"),
		"--worktree", filepath.Join(dir, "worktree"), "--branch", "feature/cli", "--json")
	if code != 0 {
		t.Fatalf("create = %d out=%s err=%s", code, out, errOut)
	}
	var created runCLIJSON
	if err := json.Unmarshal([]byte(out), &created); err != nil {
		t.Fatalf("create JSON %q: %v", out, err)
	}
	if created.ID != "run-cli" || created.Phase != orchestration.PhasePending || created.Roles["implementer"].Model != "card-model" || created.Roles["implementer"].Source != "card" {
		t.Fatalf("created = %+v", created)
	}
	if created.Roles["orchestrator"].Model != "gpt-6.1-terra" || created.Roles["orchestrator"].Source != "default" {
		t.Fatalf("orchestrator role = %+v", created.Roles["orchestrator"])
	}

	code, out, errOut = run(t, env, "orchestration", "run", "phase", "run-cli", "do", "--json")
	if code != 0 {
		t.Fatalf("phase = %d out=%s err=%s", code, out, errOut)
	}
	code, out, errOut = run(t, env, "orchestration", "run", "evidence", "run-cli",
		"--kind", "verification", "--role", "verifier", "--summary", "Independent review passed", "--commit", "abc123", "--json")
	if code != 0 {
		t.Fatalf("evidence = %d out=%s err=%s", code, out, errOut)
	}
	var evidenced runCLIJSON
	if err := json.Unmarshal([]byte(out), &evidenced); err != nil {
		t.Fatal(err)
	}
	if evidenced.Phase != orchestration.PhaseDo || len(evidenced.Evidence) != 1 || !evidenced.Evidence[0].Accepted || evidenced.Evidence[0].Kind != "verification" {
		t.Fatalf("evidence run = %+v", evidenced)
	}

	code, out, errOut = run(t, env, "orchestration", "run", "start", "run-cli", "implementer",
		"--prompt", "Implement the card", "--workdir", filepath.Join(dir, "worktree"), "--json")
	if code != 0 {
		t.Fatalf("start = %d out=%s err=%s", code, out, errOut)
	}
	var started struct {
		ThreadID string `json:"threadId"`
		Started  bool   `json:"started"`
		Existing bool   `json:"existing"`
	}
	if err := json.Unmarshal([]byte(out), &started); err != nil {
		t.Fatalf("start JSON %q: %v", out, err)
	}
	if !started.Started || started.Existing || started.ThreadID != "thread-1" {
		t.Fatalf("started = %+v", started)
	}
	if len(adapter.starts) != 1 || adapter.starts[0].Identity.Model != "card-model" || adapter.starts[0].Prompt != "Implement the card" || adapter.starts[0].WorkingDir == "" {
		t.Fatalf("adapter starts = %+v", adapter.starts)
	}
	// Idempotent repeat does not launch a duplicate.
	code, out, errOut = run(t, env, "orchestration", "run", "start", "run-cli", "implementer", "--prompt", "Again", "--workdir", dir, "--json")
	if code != 0 || len(adapter.starts) != 1 {
		t.Fatalf("repeat start = %d starts=%d out=%s err=%s", code, len(adapter.starts), out, errOut)
	}
	var repeated struct {
		Existing bool `json:"existing"`
	}
	_ = json.Unmarshal([]byte(out), &repeated)
	if !repeated.Existing {
		t.Fatalf("repeat start output = %s", out)
	}

	code, out, errOut = run(t, env, "orchestration", "run", "status", "run-cli", "implementer", "--json")
	if code != 0 {
		t.Fatalf("status = %d out=%s err=%s", code, out, errOut)
	}
	var status struct {
		State string `json:"state"`
	}
	if err := json.Unmarshal([]byte(out), &status); err != nil || status.State != "running" {
		t.Fatalf("status = %s err=%v", out, err)
	}

	code, out, errOut = run(t, env, "orchestration", "run", "cancel", "run-cli", "implementer", "--json")
	if code != 0 || len(adapter.cancels) != 1 || adapter.cancels[0] != "thread-1" {
		t.Fatalf("cancel = %d cancels=%v out=%s err=%s", code, adapter.cancels, out, errOut)
	}
	code, out, errOut = run(t, env, "orchestration", "run", "resume", "run-cli", "implementer",
		"--prompt", "Continue", "--workdir", filepath.Join(dir, "worktree"), "--json")
	if code != 0 || len(adapter.resumes) != 1 || adapter.resumes[0].Prompt != "Continue" || adapter.resumes[0].ThreadID != "thread-1" {
		t.Fatalf("resume = %d resumes=%+v out=%s err=%s", code, adapter.resumes, out, errOut)
	}

	code, out, errOut = run(t, env, "orchestration", "run", "no-merge", "run-cli", "--reason", "user asked not to merge", "--json")
	if code != 0 {
		t.Fatalf("no-merge = %d out=%s err=%s", code, out, errOut)
	}
	var noMerge runCLIJSON
	if err := json.Unmarshal([]byte(out), &noMerge); err != nil || !noMerge.NoMerge || noMerge.Merge.Status != orchestration.MergeNoMerge {
		t.Fatalf("no-merge run = %s err=%v", out, err)
	}
	code, _, errOut = run(t, env, "orchestration", "run", "merge", "run-cli", "--commit", "abcdef1", "--expected-main", "abcdef2")
	if code == 0 || !strings.Contains(strings.ToLower(errOut), "no-merge") {
		t.Fatalf("merge after no-merge = %d err=%q", code, errOut)
	}

	code, out, errOut = run(t, env, "orchestration", "run", "show", "run-cli", "--json")
	if code != 0 {
		t.Fatalf("show = %d out=%s err=%s", code, out, errOut)
	}
	var shown runCLIJSON
	if err := json.Unmarshal([]byte(out), &shown); err != nil || shown.ID != "run-cli" || shown.Threads["implementer"].State != "started" {
		t.Fatalf("shown = %s err=%v", out, err)
	}
	code, out, errOut = run(t, env, "orchestration", "run", "list", "--json")
	if code != 0 || !strings.Contains(out, "run-cli") {
		t.Fatalf("list = %d out=%s err=%s", code, out, errOut)
	}
}

func TestOrchestrationCLIUncertainStartRequiresReconcileAndCapabilitiesAreVisible(t *testing.T) {
	dir := t.TempDir()
	note := filepath.Join(dir, "Plan.md")
	board := filepath.Join(dir, "Board.md")
	if err := os.WriteFile(note, []byte("# Plan\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(board, []byte("---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Plan]]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	adapter := newCLIFakeAdapter("opencode")
	adapter.startFn = func(orchestration.ThreadRequest) (orchestration.ThreadStartResult, error) {
		return orchestration.ThreadStartResult{Uncertain: true, Message: "spawn timed out"}, &orchestration.UncertainStartError{Message: "spawn timed out"}
	}
	missing := newCLIFakeAdapter("codex")
	missing.capability.Available = false
	missing.capability.UnavailableReason = "Codex CLI is not installed."
	env := automationEnv(t, dir, nil)
	env.OrchestrationAdapters = map[string]orchestration.Adapter{"opencode": adapter, "codex": missing}

	code, _, errOut := run(t, env, "orchestration", "run", "create", "--id", "run-uncertain", "--note", note, "--board", board)
	if code != 0 {
		t.Fatalf("create = %d err=%s", code, errOut)
	}
	code, _, errOut = run(t, env, "orchestration", "run", "start", "run-uncertain", "implementer", "--prompt", "Implement", "--workdir", dir)
	if code == 0 || !strings.Contains(strings.ToLower(errOut), "uncertain") {
		t.Fatalf("uncertain start = %d err=%q", code, errOut)
	}
	code, _, errOut = run(t, env, "orchestration", "run", "start", "run-uncertain", "implementer", "--prompt", "Retry", "--workdir", dir)
	if code == 0 || !strings.Contains(strings.ToLower(errOut), "reconcile") {
		t.Fatalf("duplicate uncertain start = %d err=%q", code, errOut)
	}
	if len(adapter.starts) != 1 {
		t.Fatalf("uncertain start duplicated: %d", len(adapter.starts))
	}
	// Unavailable role capability fails closed with the actionable reason.
	code, _, errOut = run(t, env, "orchestration", "run", "start", "run-uncertain", "orchestrator", "--prompt", "Spec", "--workdir", dir)
	if code == 0 || !strings.Contains(errOut, "not installed") {
		t.Fatalf("unavailable role = %d err=%q", code, errOut)
	}
	code, out, errOut := run(t, env, "orchestration", "run", "reconcile", "run-uncertain", "implementer",
		"--state", "started", "--thread", "confirmed-thread", "--detail", "confirmed in harness", "--json")
	if code != 0 {
		t.Fatalf("reconcile = %d out=%s err=%s", code, out, errOut)
	}
	var reconciled runCLIJSON
	if err := json.Unmarshal([]byte(out), &reconciled); err != nil || reconciled.Threads["implementer"].State != "started" || reconciled.Threads["implementer"].ThreadID != "confirmed-thread" {
		t.Fatalf("reconciled = %s err=%v", out, err)
	}

	code, out, errOut = run(t, env, "orchestration", "adapters", "--json")
	if code != 0 || !strings.Contains(out, "Codex CLI is not installed.") || !strings.Contains(out, "supportsStart") {
		t.Fatalf("adapters = %d out=%s err=%s", code, out, errOut)
	}
}

func TestOrchestrationCLIMergeRunInDisposableRepository(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) string {
		command := exec.Command("git", append([]string{"-C", repo}, args...)...)
		command.Env = append(os.Environ(),
			"GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_SYSTEM="+os.DevNull,
			"GIT_AUTHOR_NAME=Crow Test", "GIT_AUTHOR_EMAIL=crow@example.invalid",
			"GIT_COMMITTER_NAME=Crow Test", "GIT_COMMITTER_EMAIL=crow@example.invalid",
		)
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	runGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit("add", "base.txt")
	runGit("commit", "-m", "base")
	mainHead := runGit("rev-parse", "HEAD")
	runGit("checkout", "-b", "feature/cli-merge")
	if err := os.WriteFile(filepath.Join(repo, "feature.txt"), []byte("feature\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit("add", "feature.txt")
	runGit("commit", "-m", "feature")
	featureCommit := runGit("rev-parse", "HEAD")
	runGit("checkout", "main")

	note := filepath.Join(dir, "Plan.md")
	board := filepath.Join(dir, "Board.md")
	if err := os.WriteFile(note, []byte("# Plan\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(board, []byte("---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Plan]]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := automationEnv(t, dir, nil)
	code, _, errOut := run(t, env, "orchestration", "run", "create", "--id", "run-merge", "--note", note, "--board", board)
	if code != 0 {
		t.Fatalf("create = %d err=%s", code, errOut)
	}
	code, _, errOut = run(t, env, "orchestration", "run", "bind", "run-merge",
		"--repository", repo, "--branch", "feature/cli-merge", "--commit", featureCommit)
	if code != 0 {
		t.Fatalf("bind = %d err=%s", code, errOut)
	}
	// Merge must fail closed before evidence exists.
	code, _, errOut = run(t, env, "orchestration", "run", "merge", "run-merge",
		"--commit", featureCommit, "--expected-main", mainHead, "--json")
	if code == 0 || !strings.Contains(strings.ToLower(errOut), "verification evidence") {
		t.Fatalf("merge without evidence = %d err=%q", code, errOut)
	}
	// Caller cannot override the bound commit.
	code, _, errOut = run(t, env, "orchestration", "run", "merge", "run-merge",
		"--commit", mainHead, "--expected-main", mainHead, "--json")
	if code == 0 || !strings.Contains(strings.ToLower(errOut), "immutable") {
		t.Fatalf("retargeted merge = %d err=%q", code, errOut)
	}
	code, out, errOut := run(t, env, "orchestration", "run", "evidence", "run-merge",
		"--kind", "verification", "--role", "verifier", "--summary", "independent review passed", "--commit", featureCommit, "--json")
	if code != 0 {
		t.Fatalf("evidence = %d out=%s err=%s", code, out, errOut)
	}
	code, out, errOut = run(t, env, "orchestration", "run", "merge", "run-merge",
		"--commit", featureCommit, "--expected-main", mainHead, "--json")
	if code != 0 {
		t.Fatalf("merge = %d out=%s err=%s", code, out, errOut)
	}
	var merged struct {
		Merged      bool   `json:"merged"`
		MergeCommit string `json:"mergeCommit"`
	}
	if err := json.Unmarshal([]byte(out), &merged); err != nil || !merged.Merged || merged.MergeCommit == "" {
		t.Fatalf("merge output = %s err=%v", out, err)
	}
	code, out, errOut = run(t, env, "orchestration", "run", "show", "run-merge", "--json")
	if code != 0 {
		t.Fatalf("show = %d err=%s", code, errOut)
	}
	var shown runCLIJSON
	if err := json.Unmarshal([]byte(out), &shown); err != nil || shown.Merge.Status != orchestration.MergeMerged || shown.Merge.MergeCommit != merged.MergeCommit {
		t.Fatalf("show merge = %s err=%v", out, err)
	}
	// A second merge call is idempotent and reports already contained.
	code, out, errOut = run(t, env, "orchestration", "run", "merge", "run-merge", "--expected-main", mainHead, "--json")
	if code != 0 || !strings.Contains(out, "alreadyContained") {
		t.Fatalf("second merge = %d out=%s err=%s", code, out, errOut)
	}
}

func TestOrchestrationCLIRejectsMissingInputs(t *testing.T) {
	dir := t.TempDir()
	env := automationEnv(t, dir, nil)
	env.OrchestrationAdapters = map[string]orchestration.Adapter{}
	code, _, errOut := run(t, env, "orchestration", "run", "create", "--id", "x", "--note", "missing.md", "--board", "missing-board.md")
	if code == 0 || !strings.Contains(strings.ToLower(errOut), "front") && !strings.Contains(strings.ToLower(errOut), "note") {
		t.Fatalf("missing note create = %d err=%q", code, errOut)
	}
	// Missing show errors are visible as a non-zero failure.
	code, _, errOut = run(t, env, "orchestration", "run", "show", "missing")
	if code == 0 {
		t.Fatalf("missing show succeeded: %q", errOut)
	}
	code, _, errOut = run(t, env, "orchestration", "bad")
	if code == 0 || !strings.Contains(strings.ToLower(errOut), "unknown") {
		t.Fatalf("bad command = %d err=%q", code, errOut)
	}
}
