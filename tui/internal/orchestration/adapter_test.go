package orchestration

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeProcess struct {
	mu        sync.Mutex
	done      chan struct{}
	outcome   ProcessOutcome
	finished  bool
	cancelled bool
	cancelErr error
}

func newFakeProcess() *fakeProcess {
	return &fakeProcess{done: make(chan struct{})}
}

func (p *fakeProcess) Wait() ProcessOutcome {
	<-p.done
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.outcome
}

func (p *fakeProcess) Cancel() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cancelErr != nil {
		return p.cancelErr
	}
	p.cancelled = true
	return nil
}

func (p *fakeProcess) finish(outcome ProcessOutcome) {
	p.mu.Lock()
	if !p.finished {
		p.outcome = outcome
		p.finished = true
		close(p.done)
	}
	p.mu.Unlock()
}

func (p *fakeProcess) wasCancelled() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cancelled
}

type fakeProcessLauncher struct {
	mu         sync.Mutex
	specs      []LaunchSpec
	processes  []*fakeProcess
	startError error
}

func (l *fakeProcessLauncher) Launch(spec LaunchSpec) (ProcessHandle, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.specs = append(l.specs, spec)
	if l.startError != nil {
		return nil, l.startError
	}
	p := newFakeProcess()
	l.processes = append(l.processes, p)
	return p, nil
}

func (l *fakeProcessLauncher) lastProcess() *fakeProcess {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.processes) == 0 {
		return nil
	}
	return l.processes[len(l.processes)-1]
}

func (l *fakeProcessLauncher) specsCopy() []LaunchSpec {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]LaunchSpec(nil), l.specs...)
}

func waitForThreadState(t *testing.T, adapter Adapter, id string, want ThreadState) ThreadStatus {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		status, err := adapter.Status(id)
		if err == nil && status.State == want {
			return status
		}
		time.Sleep(5 * time.Millisecond)
	}
	status, err := adapter.Status(id)
	t.Fatalf("thread %s status = %+v err=%v, want %s", id, status, err, want)
	return ThreadStatus{}
}

func TestDefaultAdaptersBuildVerifiedArgumentVectorsAndFailClosed(t *testing.T) {
	exists := map[string]bool{"codex": true, "opencode": true, "pi": true, "claude": true}
	adapters := DefaultAdapters(&fakeProcessLauncher{}, func(name string) bool { return exists[name] }, func() string { return "generated" })
	dir := t.TempDir()

	t.Run("opencode start and resume", func(t *testing.T) {
		adapter := adapters["opencode"]
		if !adapter.Capability().Available || !adapter.Capability().SupportsStart || !adapter.Capability().SupportsResume || !adapter.Capability().SupportsThreadIdentity {
			t.Fatalf("opencode capability = %+v", adapter.Capability())
		}
		req := ThreadRequest{
			RunID: "run-1", Role: RoleImplementer,
			Identity:   Identity{Harness: "opencode", Provider: "opencode-go", Model: "deepseek-v4.1-flash"},
			ThreadID:   "ses_existing",
			WorkingDir: dir,
			Prompt:     "Fix the bug; do not run $(rm -rf /) or `echo bad`",
		}
		spec, err := adapter.BuildStart(req)
		if err != nil {
			t.Fatal(err)
		}
		if spec.Executable != "opencode" || spec.Dir != dir {
			t.Fatalf("spec = %+v", spec)
		}
		wantArgs := []string{"run", "--standalone", "--format", "json", "--model", "opencode-go/deepseek-v4.1-flash", "--session", "ses_existing", "--", req.Prompt}
		if strings.Join(spec.Args, "\x00") != strings.Join(wantArgs, "\x00") {
			t.Fatalf("args = %#v, want %#v", spec.Args, wantArgs)
		}
		for _, arg := range spec.Args {
			if arg == "-c" || arg == "/bin/sh" || arg == "sh" {
				t.Fatalf("unexpected shell argument in %#v", spec.Args)
			}
		}
		resume, err := adapter.BuildResume(ThreadRequest{
			Identity: req.Identity, ThreadID: "ses_existing", WorkingDir: dir, Prompt: "Continue",
		})
		if err != nil {
			t.Fatal(err)
		}
		if !containsPair(resume.Args, "--session", "ses_existing") || resume.Args[len(resume.Args)-1] != "Continue" {
			t.Fatalf("resume args = %#v", resume.Args)
		}
	})

	t.Run("pi start and resume", func(t *testing.T) {
		adapter := adapters["pi"]
		capability := adapter.Capability()
		if !capability.Available || !capability.SupportsStart || !capability.SupportsResume {
			t.Fatalf("pi capability = %+v", capability)
		}
		identity := Identity{Harness: "pi", Provider: "openai-codex", Model: "gpt-6.1-terra"}
		spec, err := adapter.BuildStart(ThreadRequest{
			Identity: identity, ThreadID: "pi-thread", WorkingDir: dir, Prompt: "Implement step one",
		})
		if err != nil {
			t.Fatal(err)
		}
		if spec.Executable != "pi" || !containsPair(spec.Args, "--provider", "openai-codex") ||
			!containsPair(spec.Args, "--model", "gpt-6.1-terra") ||
			!containsPair(spec.Args, "--session-id", "pi-thread") {
			t.Fatalf("pi args = %#v", spec.Args)
		}
		resume, err := adapter.BuildResume(ThreadRequest{Identity: identity, ThreadID: "pi-thread", WorkingDir: dir, Prompt: "Continue"})
		if err != nil {
			t.Fatal(err)
		}
		if !containsPair(resume.Args, "--session", "pi-thread") {
			t.Fatalf("pi resume args = %#v", resume.Args)
		}
	})

	t.Run("codex explicit model and provider fail closed", func(t *testing.T) {
		adapter := adapters["codex"]
		capability := adapter.Capability()
		if !capability.Available || !capability.SupportsStart || capability.SupportsResume {
			t.Fatalf("codex capability = %+v", capability)
		}
		identity := Identity{Harness: "codex", Provider: "openai-codex", Model: "gpt-6.1-terra"}
		spec, err := adapter.BuildStart(ThreadRequest{Identity: identity, WorkingDir: dir, Prompt: "Review this diff"})
		if err != nil {
			t.Fatal(err)
		}
		wantArgs := []string{"exec", "--cd", dir, "--model", "gpt-6.1-terra", "--json", "Review this diff"}
		if spec.Executable != "codex" || strings.Join(spec.Args, "\x00") != strings.Join(wantArgs, "\x00") {
			t.Fatalf("codex spec = %+v", spec)
		}
		if _, err := adapter.BuildStart(ThreadRequest{
			Identity:   Identity{Harness: "codex", Provider: "other-provider", Model: "gpt-6.1-terra"},
			WorkingDir: dir, Prompt: "Review",
		}); err == nil || !strings.Contains(err.Error(), "openai-codex") {
			t.Fatalf("unsupported codex provider error = %v", err)
		}
	})

	t.Run("missing executable and unverified claude fail closed", func(t *testing.T) {
		missing := DefaultAdapters(&fakeProcessLauncher{}, func(string) bool { return false }, nil)
		for _, harness := range []string{"codex", "opencode", "pi"} {
			capability := missing[harness].Capability()
			if capability.Available || !strings.Contains(capability.UnavailableReason, "not installed") {
				t.Errorf("%s missing capability = %+v", harness, capability)
			}
		}
		claude := adapters["claude"].Capability()
		if claude.Available || claude.SupportsStart || !strings.Contains(strings.ToLower(claude.UnavailableReason), "verified") {
			t.Fatalf("claude capability = %+v", claude)
		}
		unknown := Identity{Harness: "unknown", Provider: "p", Model: "m"}
		if _, err := adapters["opencode"].BuildStart(ThreadRequest{Identity: unknown, WorkingDir: dir, Prompt: "x"}); err == nil {
			t.Fatal("mismatched harness built a launch")
		}
	})
}

func containsPair(args []string, key, value string) bool {
	for index := 0; index+1 < len(args); index++ {
		if args[index] == key && args[index+1] == value {
			return true
		}
	}
	return false
}

func TestCLIAdapterProcessStatusResultCancellationAndResume(t *testing.T) {
	launcher := &fakeProcessLauncher{}
	counter := 0
	adapters := DefaultAdapters(launcher, func(string) bool { return true }, func() string {
		counter++
		return fmt.Sprintf("gen-%d", counter)
	})
	adapter := adapters["opencode"]
	dir := t.TempDir()
	identity := Identity{Harness: "opencode", Provider: "opencode-go", Model: "deepseek-v4.1-flash"}

	result, err := adapter.Start(ThreadRequest{RunID: "run", Role: RoleImplementer, Identity: identity, WorkingDir: dir, Prompt: "Implement"})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Started || result.ThreadID == "" || result.Uncertain {
		t.Fatalf("start = %+v", result)
	}
	specs := launcher.specsCopy()
	if len(specs) != 1 || !containsPair(specs[0].Args, "--session", result.ThreadID) {
		t.Fatalf("launch specs = %+v thread=%s", specs, result.ThreadID)
	}
	status, err := adapter.Status(result.ThreadID)
	if err != nil || status.State != ThreadRunning {
		t.Fatalf("running status = %+v err=%v", status, err)
	}

	process := launcher.lastProcess()
	process.finish(ProcessOutcome{ExitCode: 0, Output: []byte("done result")})
	completed := waitForThreadState(t, adapter, result.ThreadID, ThreadCompleted)
	if !strings.Contains(completed.Detail, "exit 0") {
		t.Fatalf("completed status = %+v", completed)
	}

	// A failed process is reported as failed, never completed.
	second, err := adapter.Start(ThreadRequest{RunID: "run", Role: RoleImplementer, Identity: identity, WorkingDir: dir, Prompt: "Implement again"})
	if err != nil {
		t.Fatal(err)
	}
	launcher.lastProcess().finish(ProcessOutcome{ExitCode: 2, Output: []byte("boom")})
	waitForThreadState(t, adapter, second.ThreadID, ThreadFailed)

	// Cancel signals the process and records cancellation.
	cancelled, err := adapter.Start(ThreadRequest{RunID: "run", Role: RoleImplementer, Identity: identity, WorkingDir: dir, Prompt: "Long work"})
	if err != nil {
		t.Fatal(err)
	}
	process = launcher.lastProcess()
	if err := adapter.Cancel(cancelled.ThreadID); err != nil {
		t.Fatal(err)
	}
	if !process.wasCancelled() {
		t.Fatal("cancel did not reach the launched process")
	}
	process.finish(ProcessOutcome{ExitCode: -1, Err: errors.New("killed")})
	waitForThreadState(t, adapter, cancelled.ThreadID, ThreadCancelled)

	// Resume launches with the same explicit session/thread id.
	resumed, err := adapter.Resume(ThreadRequest{RunID: "run", Role: RoleImplementer, Identity: identity, ThreadID: cancelled.ThreadID, WorkingDir: dir, Prompt: "Continue"})
	if err != nil {
		t.Fatal(err)
	}
	if !resumed.Started || resumed.ThreadID != cancelled.ThreadID {
		t.Fatalf("resume = %+v", resumed)
	}
	if _, err := adapter.Status("unknown-thread"); err == nil {
		t.Fatal("status for unknown thread succeeded")
	}
	if err := adapter.Cancel("unknown-thread"); err == nil {
		t.Fatal("cancel for unknown thread succeeded")
	}
}

func TestCLIAdapterStartErrorIsReturnedWithoutInventingSuccess(t *testing.T) {
	launcher := &fakeProcessLauncher{startError: errors.New("spawn failed")}
	adapters := DefaultAdapters(launcher, func(string) bool { return true }, nil)
	_, err := adapters["pi"].Start(ThreadRequest{
		Identity:   Identity{Harness: "pi", Provider: "openai-codex", Model: "gpt-6.1-terra"},
		WorkingDir: t.TempDir(), Prompt: "x",
	})
	if err == nil || !strings.Contains(err.Error(), "spawn failed") {
		t.Fatalf("start error = %v", err)
	}
	if result, err := adapters["codex"].Resume(ThreadRequest{Identity: Identity{Harness: "codex", Provider: "openai-codex", Model: "m"}, ThreadID: "x"}); err == nil || result.Started {
		t.Fatalf("unsupported codex resume = %+v err=%v", result, err)
	}
}
