package orchestration

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeAdapter struct {
	mu             sync.Mutex
	harness        string
	capability     Capability
	capabilityHook func()
	starts         []ThreadRequest
	resumes        []ThreadRequest
	cancels        []string
	statuses       map[string]ThreadStatus
	startFn        func(ThreadRequest) (ThreadStartResult, error)
	resumeFn       func(ThreadRequest) (ThreadStartResult, error)
	cancelFn       func(string) error
	statusFn       func(string) (ThreadStatus, error)
	startErr       error
	startBlocking  chan struct{}
}

func newFakeAdapter(harness string) *fakeAdapter {
	return &fakeAdapter{
		harness: harness,
		capability: Capability{
			Harness: harness, Available: true, Installed: true,
			SupportsStart: true, SupportsStatus: true, SupportsCancel: true,
			SupportsResume: true, SupportsThreadIdentity: true,
		},
		statuses: map[string]ThreadStatus{},
	}
}

func (a *fakeAdapter) Harness() string { return a.harness }
func (a *fakeAdapter) Capability() Capability {
	a.mu.Lock()
	capability := a.capability
	hook := a.capabilityHook
	a.mu.Unlock()
	if hook != nil {
		hook()
	}
	return capability
}
func (a *fakeAdapter) BuildStart(req ThreadRequest) (LaunchSpec, error) {
	return LaunchSpec{Executable: a.harness, Args: []string{"start", req.Identity.Model}}, nil
}
func (a *fakeAdapter) BuildResume(req ThreadRequest) (LaunchSpec, error) {
	return LaunchSpec{Executable: a.harness, Args: []string{"resume", req.ThreadID}}, nil
}
func (a *fakeAdapter) Start(req ThreadRequest) (ThreadStartResult, error) {
	a.mu.Lock()
	a.starts = append(a.starts, req)
	count := len(a.starts)
	fn := a.startFn
	err := a.startErr
	a.mu.Unlock()
	if fn != nil {
		return fn(req)
	}
	if err != nil {
		return ThreadStartResult{}, err
	}
	id := fmt.Sprintf("%s-thread-%d", a.harness, count)
	a.mu.Lock()
	a.statuses[id] = ThreadStatus{ThreadID: id, State: ThreadRunning, Detail: "running"}
	a.mu.Unlock()
	return ThreadStartResult{ThreadID: id, Started: true, Message: "started " + req.Identity.Model}, nil
}
func (a *fakeAdapter) Resume(req ThreadRequest) (ThreadStartResult, error) {
	a.mu.Lock()
	a.resumes = append(a.resumes, req)
	fn := a.resumeFn
	a.mu.Unlock()
	if fn != nil {
		return fn(req)
	}
	a.mu.Lock()
	a.statuses[req.ThreadID] = ThreadStatus{ThreadID: req.ThreadID, State: ThreadRunning, Detail: "resumed"}
	a.mu.Unlock()
	return ThreadStartResult{ThreadID: req.ThreadID, Started: true, Message: "resumed"}, nil
}
func (a *fakeAdapter) Status(id string) (ThreadStatus, error) {
	a.mu.Lock()
	fn := a.statusFn
	status := a.statuses[id]
	a.mu.Unlock()
	if fn != nil {
		return fn(id)
	}
	if status.ThreadID == "" {
		return ThreadStatus{}, errors.New("unknown thread " + id)
	}
	return status, nil
}
func (a *fakeAdapter) Cancel(id string) error {
	a.mu.Lock()
	a.cancels = append(a.cancels, id)
	fn := a.cancelFn
	a.mu.Unlock()
	if fn != nil {
		return fn(id)
	}
	a.mu.Lock()
	status := a.statuses[id]
	status.State = ThreadCancelled
	a.statuses[id] = status
	a.mu.Unlock()
	return nil
}
func (a *fakeAdapter) startCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.starts)
}
func (a *fakeAdapter) lastStart() ThreadRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.starts[len(a.starts)-1]
}

func newCoordinatorFixture(t *testing.T) (*Coordinator, *Store, *Run, *fakeAdapter) {
	t.Helper()
	dir := t.TempDir()
	store := NewStore(dir)
	run := sampleRun(t, "run-coord")
	if err := store.Save(run); err != nil {
		t.Fatal(err)
	}
	adapter := newFakeAdapter("opencode")
	coordinator := NewCoordinator(store, map[string]Adapter{"opencode": adapter})
	coordinator.Now = func() time.Time { return time.Date(2026, 12, 22, 11, 0, 0, 0, time.UTC) }
	return coordinator, store, run, adapter
}

func TestCoordinatorStartsConfiguredRoleOnceAndPersistsSnapshotIdentity(t *testing.T) {
	coordinator, store, run, adapter := newCoordinatorFixture(t)
	started, err := coordinator.StartRole(run.ID, RoleImplementer, ThreadRequest{WorkingDir: t.TempDir(), Prompt: "Implement the change"})
	if err != nil {
		t.Fatal(err)
	}
	if !started.Started || started.Existing || started.ThreadID == "" {
		t.Fatalf("start = %+v", started)
	}
	request := adapter.lastStart()
	if request.RunID != run.ID || request.Role != RoleImplementer ||
		request.Identity.Model != "deepseek-v4.1-flash" || request.Identity.Provider != "opencode-go" ||
		request.WorkingDir == "" || request.Prompt != "Implement the change" {
		t.Fatalf("adapter request = %+v", request)
	}
	loaded, err := store.Load(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	thread := loaded.Threads[RoleImplementer]
	if thread.State != ThreadStarted || thread.ThreadID != started.ThreadID || thread.UpdatedAt.IsZero() {
		t.Fatalf("thread record = %+v", thread)
	}

	again, err := coordinator.StartRole(run.ID, RoleImplementer, ThreadRequest{Prompt: "Implement again"})
	if err != nil {
		t.Fatal(err)
	}
	if !again.Existing || again.ThreadID != started.ThreadID || adapter.startCount() != 1 {
		t.Fatalf("second start = %+v startCount=%d", again, adapter.startCount())
	}
}

func TestCoordinatorPersistsStartingIntentBeforeLaunchAndRefusesUncertainDuplicate(t *testing.T) {
	coordinator, store, run, adapter := newCoordinatorFixture(t)
	observedStarting := false
	adapter.startFn = func(req ThreadRequest) (ThreadStartResult, error) {
		raw, err := os.ReadFile(filepath.Join(store.Dir, run.ID+".json"))
		if err != nil {
			return ThreadStartResult{}, err
		}
		var snapshot Run
		if err := json.Unmarshal(raw, &snapshot); err != nil {
			return ThreadStartResult{}, err
		}
		thread := snapshot.Threads[RoleImplementer]
		if thread.State != ThreadStarting || thread.UpdatedAt.IsZero() {
			t.Errorf("thread during start = %+v, want persisted starting intent", thread)
		}
		observedStarting = thread.State == ThreadStarting
		return ThreadStartResult{ThreadID: "uncertain-thread", Started: false, Uncertain: true, Message: "spawn happened but confirmation timed out"}, &UncertainStartError{Message: "confirmation timed out"}
	}
	_, err := coordinator.StartRole(run.ID, RoleImplementer, ThreadRequest{WorkingDir: t.TempDir(), Prompt: "Implement"})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "uncertain") {
		t.Fatalf("uncertain start error = %v", err)
	}
	if !observedStarting {
		t.Fatal("starting intent was not persisted before adapter.Start")
	}
	loaded, err := store.Load(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	thread := loaded.Threads[RoleImplementer]
	if thread.State != ThreadUncertain || !strings.Contains(thread.Detail, "timed out") {
		t.Fatalf("recorded thread = %+v", thread)
	}

	if _, err := coordinator.StartRole(run.ID, RoleImplementer, ThreadRequest{Prompt: "Retry"}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "reconcile") {
		t.Fatalf("duplicate start error = %v", err)
	}
	if adapter.startCount() != 1 {
		t.Fatalf("uncertain start was duplicated: count=%d", adapter.startCount())
	}
	if err := coordinator.ReconcileThread(run.ID, RoleImplementer, ThreadStarted, "uncertain-thread", "confirmed conversation in harness"); err != nil {
		t.Fatal(err)
	}
	reconciled, err := store.Load(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reconciled.Threads[RoleImplementer].State != ThreadStarted || reconciled.Threads[RoleImplementer].ThreadID != "uncertain-thread" {
		t.Fatalf("reconciled thread = %+v", reconciled.Threads[RoleImplementer])
	}
	if _, err := coordinator.StartRole(run.ID, RoleImplementer, ThreadRequest{}); err != nil {
		t.Fatal(err)
	}
	if adapter.startCount() != 1 {
		t.Fatalf("reconciled start duplicated: count=%d", adapter.startCount())
	}
}

func TestCoordinatorFailsClosedOnMissingCapabilitiesAndAllowsConfirmedRetry(t *testing.T) {
	coordinator, store, run, adapter := newCoordinatorFixture(t)
	adapter.capability.Available = false
	adapter.capability.UnavailableReason = "credentials are not configured"
	if _, err := coordinator.StartRole(run.ID, RoleImplementer, ThreadRequest{WorkingDir: t.TempDir(), Prompt: "Implement"}); err == nil || !strings.Contains(err.Error(), "credentials") {
		t.Fatalf("unavailable error = %v", err)
	}
	if adapter.startCount() != 0 {
		t.Fatal("unavailable adapter was started")
	}
	loaded, _ := store.Load(run.ID)
	if loaded.Threads[RoleImplementer].State != ThreadFailed {
		t.Fatalf("unavailable capability thread state = %+v", loaded.Threads[RoleImplementer])
	}

	adapter.capability.Available = true
	adapter.capability.SupportsStart = false
	adapter.capability.UnavailableReason = "start is not supported"
	if _, err := coordinator.StartRole(run.ID, RoleImplementer, ThreadRequest{WorkingDir: t.TempDir(), Prompt: "Implement"}); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("capability error = %v", err)
	}
	if adapter.startCount() != 0 {
		t.Fatal("adapter without start capability was started")
	}

	adapter.capability.SupportsStart = true
	attempts := 0
	adapter.startFn = func(req ThreadRequest) (ThreadStartResult, error) {
		attempts++
		if attempts == 1 {
			return ThreadStartResult{Started: false}, errors.New("model is unavailable")
		}
		return ThreadStartResult{ThreadID: "retry-thread", Started: true}, nil
	}
	if _, err := coordinator.StartRole(run.ID, RoleImplementer, ThreadRequest{WorkingDir: t.TempDir(), Prompt: "Implement"}); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("confirmed failure error = %v", err)
	}
	loaded, _ = store.Load(run.ID)
	if loaded.Threads[RoleImplementer].State != ThreadFailed {
		t.Fatalf("failed thread state = %+v", loaded.Threads[RoleImplementer])
	}
	retry, err := coordinator.StartRole(run.ID, RoleImplementer, ThreadRequest{WorkingDir: t.TempDir(), Prompt: "Implement"})
	if err != nil {
		t.Fatal(err)
	}
	if !retry.Started || retry.ThreadID != "retry-thread" || attempts != 2 {
		t.Fatalf("retry = %+v attempts=%d", retry, attempts)
	}
}

func TestCoordinatorStatusCancelResumeAndSnapshotIdentityMismatch(t *testing.T) {
	coordinator, store, run, adapter := newCoordinatorFixture(t)
	started, err := coordinator.StartRole(run.ID, RoleImplementer, ThreadRequest{WorkingDir: t.TempDir(), Prompt: "Implement"})
	if err != nil {
		t.Fatal(err)
	}
	status, err := coordinator.ThreadStatus(run.ID, RoleImplementer)
	if err != nil || status.State != ThreadRunning {
		t.Fatalf("status = %+v err=%v", status, err)
	}
	if err := coordinator.CancelRole(run.ID, RoleImplementer); err != nil {
		t.Fatal(err)
	}
	if len(adapter.cancels) != 1 || adapter.cancels[0] != started.ThreadID {
		t.Fatalf("cancels = %+v", adapter.cancels)
	}
	loaded, _ := store.Load(run.ID)
	if loaded.Threads[RoleImplementer].State != ThreadCancelled {
		t.Fatalf("cancelled record = %+v", loaded.Threads[RoleImplementer])
	}

	resumed, err := coordinator.ResumeRole(run.ID, RoleImplementer, "Continue implementation")
	if err != nil {
		t.Fatal(err)
	}
	if !resumed.Started || resumed.ThreadID != started.ThreadID || len(adapter.resumes) != 1 {
		t.Fatalf("resume = %+v resumes=%+v", resumed, adapter.resumes)
	}
	if adapter.resumes[0].Identity.Model != "deepseek-v4.1-flash" || adapter.resumes[0].Prompt != "Continue implementation" {
		t.Fatalf("resume request = %+v", adapter.resumes[0])
	}
	loaded, _ = store.Load(run.ID)
	if loaded.Threads[RoleImplementer].State != ThreadStarted {
		t.Fatalf("resumed record = %+v", loaded.Threads[RoleImplementer])
	}

	if _, err := coordinator.StartRole(run.ID, RoleVerifier, ThreadRequest{
		Identity:   Identity{Harness: "codex", Provider: "openai-codex", Model: "wrong-model"},
		WorkingDir: t.TempDir(), Prompt: "Review",
	}); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("identity mismatch error = %v", err)
	}
}

func TestStoreUpdateSerializesConcurrentWritersWithoutLostUpdates(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	run := sampleRun(t, "run-concurrent-store")
	if err := store.Save(run); err != nil {
		t.Fatal(err)
	}
	firstEntered := make(chan struct{})
	releaseFirst := make(chan struct{})
	firstDone := make(chan error, 1)
	go func() {
		_, err := store.Update(run.ID, func(r *Run) error {
			close(firstEntered)
			<-releaseFirst
			r.Phase = PhaseVerify
			return nil
		})
		firstDone <- err
	}()
	<-firstEntered
	secondStarted := make(chan struct{})
	secondDone := make(chan error, 1)
	go func() {
		close(secondStarted)
		_, err := store.Update(run.ID, func(r *Run) error {
			r.Evidence = append(r.Evidence, Evidence{Kind: "tests", Summary: "second writer", Accepted: true})
			return nil
		})
		secondDone <- err
	}()
	<-secondStarted
	select {
	case err := <-secondDone:
		close(releaseFirst)
		<-firstDone
		t.Fatalf("second Store.Update completed concurrently with the first: %v", err)
	case <-time.After(250 * time.Millisecond):
	}
	close(releaseFirst)
	if err := <-firstDone; err != nil {
		t.Fatal(err)
	}
	if err := <-secondDone; err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Load(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Phase != PhaseVerify {
		t.Fatalf("phase = %q, want first writer change retained", loaded.Phase)
	}
	if len(loaded.Evidence) != 1 || loaded.Evidence[0].Summary != "second writer" {
		t.Fatalf("evidence = %+v, want second writer change retained", loaded.Evidence)
	}
}

func TestCoordinatorConcurrentStartRoleLaunchesExactlyOneThread(t *testing.T) {
	coordinator, store, run, adapter := newCoordinatorFixture(t)
	var hookMu sync.Mutex
	arrived := 0
	release := make(chan struct{})
	adapter.capabilityHook = func() {
		hookMu.Lock()
		arrived++
		if arrived == 2 {
			close(release)
		}
		hookMu.Unlock()
		<-release
	}
	adapter.startFn = func(req ThreadRequest) (ThreadStartResult, error) {
		time.Sleep(100 * time.Millisecond)
		return ThreadStartResult{ThreadID: "single-thread", Started: true}, nil
	}
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := coordinator.StartRole(run.ID, RoleImplementer, ThreadRequest{
				WorkingDir: t.TempDir(), Prompt: "Implement once",
			})
			results <- err
		}()
	}
	var success, failed int
	for range 2 {
		err := <-results
		if err == nil {
			success++
		} else {
			failed++
			if !strings.Contains(strings.ToLower(err.Error()), "reconcile") && !strings.Contains(strings.ToLower(err.Error()), "progress") && !strings.Contains(strings.ToLower(err.Error()), "duplicate") {
				t.Errorf("unexpected concurrent start error: %v", err)
			}
		}
	}
	if success != 1 || failed != 1 {
		t.Fatalf("concurrent start results: success=%d failed=%d, want one each", success, failed)
	}
	if adapter.startCount() != 1 {
		t.Fatalf("concurrent StartRole launched %d harness threads, want exactly 1", adapter.startCount())
	}
	loaded, err := store.Load(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Threads[RoleImplementer].State != ThreadStarted || loaded.Threads[RoleImplementer].ThreadID != "single-thread" {
		t.Fatalf("thread record = %+v", loaded.Threads[RoleImplementer])
	}
}

func TestCoordinatorConcurrentResumeLaunchesExactlyOneThread(t *testing.T) {
	coordinator, store, run, adapter := newCoordinatorFixture(t)
	started, err := coordinator.StartRole(run.ID, RoleImplementer, ThreadRequest{WorkingDir: t.TempDir(), Prompt: "Implement"})
	if err != nil {
		t.Fatal(err)
	}
	if err := coordinator.CancelRole(run.ID, RoleImplementer); err != nil {
		t.Fatal(err)
	}
	var hookMu sync.Mutex
	arrived := 0
	release := make(chan struct{})
	adapter.capabilityHook = func() {
		hookMu.Lock()
		arrived++
		if arrived == 2 {
			close(release)
		}
		hookMu.Unlock()
		<-release
	}
	resumeEntered := make(chan struct{})
	releaseResume := make(chan struct{})
	var resumeEnteredOnce sync.Once
	adapter.resumeFn = func(req ThreadRequest) (ThreadStartResult, error) {
		resumeEnteredOnce.Do(func() { close(resumeEntered) })
		<-releaseResume
		return ThreadStartResult{ThreadID: req.ThreadID, Started: true}, nil
	}
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := coordinator.ResumeRole(run.ID, RoleImplementer, "Continue")
			results <- err
		}()
	}
	deadline := time.After(3 * time.Second)
	entered := false
	conflicts := 0
	resumeCh := resumeEntered
	for !entered || conflicts == 0 {
		select {
		case <-resumeCh:
			resumeCh = nil
			entered = true
		case err := <-results:
			if err == nil {
				close(releaseResume)
				t.Fatal("resume completed before the winning adapter call was released")
			}
			if !strings.Contains(strings.ToLower(err.Error()), "uncertain") && !strings.Contains(strings.ToLower(err.Error()), "changing") && !strings.Contains(strings.ToLower(err.Error()), "reconcile") {
				close(releaseResume)
				t.Fatalf("unexpected concurrent resume error: %v", err)
			}
			conflicts++
		case <-deadline:
			close(releaseResume)
			t.Fatalf("concurrent resume did not enter adapter and reject duplicate promptly: entered=%v conflicts=%d", entered, conflicts)
		}
	}
	close(releaseResume)
	if err := <-results; err != nil {
		t.Fatalf("winning resume failed: %v", err)
	}
	adapter.mu.Lock()
	resumeCount := len(adapter.resumes)
	adapter.mu.Unlock()
	if resumeCount != 1 {
		t.Fatalf("concurrent ResumeRole launched %d resumes, want 1", resumeCount)
	}
	loaded, err := store.Load(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Threads[RoleImplementer].State != ThreadStarted || loaded.Threads[RoleImplementer].ThreadID != started.ThreadID {
		t.Fatalf("resumed thread record = %+v", loaded.Threads[RoleImplementer])
	}
}

func TestCoordinatorAcceptsEvidenceAndRecordsPhaseAndNoMergeException(t *testing.T) {
	coordinator, store, run, _ := newCoordinatorFixture(t)
	evidence, err := coordinator.AcceptEvidence(run.ID, Evidence{Kind: "verification", Role: RoleVerifier, Summary: "Independent review found no material issues", Commit: "abc123"})
	if err != nil {
		t.Fatal(err)
	}
	if !evidence.Accepted || evidence.RecordedAt.IsZero() {
		t.Fatalf("evidence = %+v", evidence)
	}
	if err := coordinator.SetPhase(run.ID, PhaseVerify); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.SetPhase(run.ID, Phase("invented")); err == nil {
		t.Fatal("invalid phase accepted")
	}
	if err := coordinator.RecordNoMerge(run.ID, "user asked not to merge"); err != nil {
		t.Fatal(err)
	}
	loaded, _ := store.Load(run.ID)
	if !loaded.NoMerge || loaded.NoMergeReason != "user asked not to merge" || loaded.Merge.Status != MergeNoMerge || loaded.Phase != PhaseVerify {
		t.Fatalf("loaded = %+v", loaded)
	}
	if _, err := coordinator.AcceptEvidence(run.ID, Evidence{Kind: "", Summary: "empty kind"}); err == nil {
		t.Fatal("evidence without kind accepted")
	}
}
