package orchestration

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	durableStateVersion     = 1
	defaultDurableStartWait = 10 * time.Second
	defaultCancelGrace      = 2 * time.Second
	killConfirmTimeout      = 5 * time.Second
	defaultOutputReadBytes  = 256 << 10
	maxOutputReadBytes      = 4 << 20
	cancelWaitSlack         = 8 * time.Second
)

type harnessThreadState struct {
	Version    int         `json:"version"`
	ThreadID   string      `json:"threadId"`
	Harness    string      `json:"harness"`
	Identity   Identity    `json:"identity"`
	Generation string      `json:"generation,omitempty"`
	State      ThreadState `json:"state"`
	Detail     string      `json:"detail,omitempty"`
	Launched   bool        `json:"launched,omitempty"`
	// PID and WorkerPID are informational snapshots only. Cancellation and
	// liveness never trust them; they use a generation-scoped marker, the
	// worker lifetime lock, and only the worker's own unreaped child process.
	PID        int        `json:"pid,omitempty"`
	WorkerPID  int        `json:"workerPid,omitempty"`
	OutputPath string     `json:"outputPath,omitempty"`
	ExitCode   *int       `json:"exitCode,omitempty"`
	StartedAt  time.Time  `json:"startedAt,omitempty"`
	UpdatedAt  time.Time  `json:"updatedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

type harnessJob struct {
	Version       int        `json:"version"`
	ThreadID      string     `json:"threadId"`
	Harness       string     `json:"harness"`
	Generation    string     `json:"generation"`
	Spec          LaunchSpec `json:"spec"`
	OutputPath    string     `json:"outputPath"`
	CancelGraceMS int64      `json:"cancelGraceMs,omitempty"`
}

type DurableOptions struct {
	StateDir         string
	WorkerCommand    func(threadStatePath, jobPath string) (executable string, args []string)
	ExecutableExists func(string) bool
	GenerateID       func() string
	StartTimeout     time.Duration
	CancelGrace      time.Duration
	Now              func() time.Time
}

type durableBackend struct {
	stateDir      string
	workerCommand func(threadStatePath, jobPath string) (string, []string)
	generateID    func() string
	startTimeout  time.Duration
	cancelGrace   time.Duration
	now           func() time.Time
}

type durableAdapter struct {
	harness  string
	commands *CLIAdapter
	backend  *durableBackend
}

// NewDurableAdapters builds CLI adapters backed by private durable thread
// state, captured output files and a detached worker process. Cancellation is
// requested through a generation-scoped marker and confirmed by the worker's
// own child-process lifecycle; persisted process ids are never signalled.
func NewDurableAdapters(opts DurableOptions) (map[string]Adapter, error) {
	stateDir := strings.TrimSpace(opts.StateDir)
	if stateDir == "" {
		return nil, errors.New("durable adapter state directory is required")
	}
	absolute, err := filepath.Abs(stateDir)
	if err != nil {
		return nil, err
	}
	generateID := opts.GenerateID
	if generateID == nil {
		generateID = defaultGenerateID
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	timeout := opts.StartTimeout
	if timeout <= 0 {
		timeout = defaultDurableStartWait
	}
	grace := opts.CancelGrace
	if grace <= 0 {
		grace = defaultCancelGrace
	}
	executableExists := opts.ExecutableExists
	if executableExists == nil {
		executableExists = func(name string) bool {
			_, err := exec.LookPath(name)
			return err == nil
		}
	}
	backend := &durableBackend{
		stateDir: filepath.Clean(absolute), workerCommand: opts.WorkerCommand,
		generateID: generateID, startTimeout: timeout, cancelGrace: grace, now: now,
	}
	adapterFor := func(harness string) *durableAdapter {
		commands := &CLIAdapter{
			harness: harness, executableExists: executableExists, generateID: generateID,
		}
		if harness == "claude" {
			commands.unavailableReason = "Claude orchestration delegation is not verified on this machine; choose a verified harness explicitly instead of relying on an untested adapter."
		}
		return &durableAdapter{harness: harness, commands: commands, backend: backend}
	}
	return map[string]Adapter{
		"codex":    adapterFor("codex"),
		"opencode": adapterFor("opencode"),
		"pi":       adapterFor("pi"),
		"claude":   adapterFor("claude"),
	}, nil
}

func (a *durableAdapter) Harness() string        { return a.harness }
func (a *durableAdapter) Capability() Capability { return a.commands.Capability() }
func (a *durableAdapter) BuildStart(req ThreadRequest) (LaunchSpec, error) {
	return a.commands.BuildStart(req)
}
func (a *durableAdapter) BuildResume(req ThreadRequest) (LaunchSpec, error) {
	return a.commands.BuildResume(req)
}

func (a *durableAdapter) Start(req ThreadRequest) (ThreadStartResult, error) {
	capability := a.Capability()
	if !capability.Available {
		return ThreadStartResult{}, errors.New(capability.UnavailableReason)
	}
	if !capability.SupportsStart {
		return ThreadStartResult{}, errors.New("this harness adapter does not support start")
	}
	if strings.TrimSpace(req.ThreadID) == "" {
		req.ThreadID = a.commands.newThreadID()
	}
	spec, err := a.commands.BuildStart(req)
	if err != nil {
		return ThreadStartResult{}, err
	}
	return a.backend.start(req.ThreadID, req.Identity, spec)
}

func (a *durableAdapter) Resume(req ThreadRequest) (ThreadStartResult, error) {
	capability := a.Capability()
	if !capability.Available {
		return ThreadStartResult{}, errors.New(capability.UnavailableReason)
	}
	if !capability.SupportsResume {
		return ThreadStartResult{}, errors.New("this harness adapter does not support resume")
	}
	spec, err := a.commands.BuildResume(req)
	if err != nil {
		return ThreadStartResult{}, err
	}
	return a.backend.resume(req.ThreadID, req.Identity, spec)
}

func (a *durableAdapter) Status(threadID string) (ThreadStatus, error) {
	return a.backend.status(threadID)
}

func (a *durableAdapter) Cancel(threadID string) error {
	capability := a.Capability()
	if !capability.Available {
		return errors.New(capability.UnavailableReason)
	}
	if !capability.SupportsCancel {
		return errors.New("this harness adapter does not support cancellation")
	}
	return a.backend.cancel(threadID)
}

func (a *durableAdapter) Output(threadID string, maxBytes int64) (ThreadOutput, error) {
	return a.backend.output(threadID, maxBytes)
}

func sanitizeFileComponent(value string) string {
	var builder strings.Builder
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			builder.WriteRune(r)
		default:
			builder.WriteByte('_')
		}
	}
	result := strings.Trim(builder.String(), ".")
	if result == "" {
		return "id"
	}
	return result
}

func (b *durableBackend) ensureDirs() error {
	for _, dir := range []string{
		b.stateDir,
		filepath.Join(b.stateDir, "threads"),
		filepath.Join(b.stateDir, "jobs"),
		filepath.Join(b.stateDir, "outputs"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	return nil
}

func (b *durableBackend) threadStatePath(threadID string) (string, error) {
	if !runIDPattern.MatchString(threadID) {
		return "", fmt.Errorf("invalid harness thread id %q", threadID)
	}
	return filepath.Join(b.stateDir, "threads", threadID+".json"), nil
}

func writeJSONAtomic(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	temp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := temp.Name()
	remove := true
	defer func() {
		if remove {
			_ = os.Remove(name)
		}
	}()
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	remove = false
	return nil
}

func readThreadState(path string) (harnessThreadState, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return harnessThreadState{}, err
	}
	var state harnessThreadState
	if err := json.Unmarshal(data, &state); err != nil {
		return harnessThreadState{}, fmt.Errorf("harness state is not valid JSON: %w", err)
	}
	if state.Version == 0 {
		state.Version = durableStateVersion
	}
	return state, nil
}

func withThreadStateLock(statePath string, fn func() error) error {
	if err := os.MkdirAll(filepath.Dir(statePath), 0o700); err != nil {
		return err
	}
	lockPath := statePath + ".lock"
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	return fn()
}

// workerLockHeld answers whether a detached harness worker currently owns the
// thread lifetime lock. The kernel releases this advisory lock on any worker
// exit (including crashes), so liveness never depends on reusable pids.
func workerLockHeld(statePath string) (bool, error) {
	lockPath := statePath + ".worker.lock"
	file, err := os.OpenFile(lockPath, os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer file.Close()
	for {
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		break
	}
	if err == nil {
		_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		return false, nil
	}
	if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
		return true, nil
	}
	return false, err
}

func acquireWorkerLifetimeLock(statePath string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(statePath), 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(statePath+".worker.lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, errors.New("another harness worker already owns this thread")
		}
		return nil, err
	}
	return file, nil
}

func waitWorkerGone(statePath string, timeout time.Duration) (bool, error) {
	deadline := time.Now().Add(timeout)
	for {
		held, err := workerLockHeld(statePath)
		if err != nil {
			return false, err
		}
		if !held {
			return true, nil
		}
		if time.Now().After(deadline) {
			return false, nil
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func cancelMarkerPath(statePath, generation string) string {
	return statePath + ".cancel-" + sanitizeFileComponent(generation)
}

func cancelMarkerExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func writeCancelMarker(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := file.WriteString("cancel\n"); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

func (b *durableBackend) updateStateLocked(statePath string, update func(*harnessThreadState) error) error {
	return withThreadStateLock(statePath, func() error {
		state, err := readThreadState(statePath)
		if err != nil {
			return err
		}
		if err := update(&state); err != nil {
			return err
		}
		state.UpdatedAt = b.now().UTC()
		return writeJSONAtomic(statePath, state)
	})
}

func (b *durableBackend) prepareJob(threadID, harness string, identity Identity, spec LaunchSpec, statePath string, replacing bool) (harnessThreadState, string, error) {
	nonce := sanitizeFileComponent(b.generateID())
	jobPath := filepath.Join(b.stateDir, "jobs", threadID+"-"+nonce+".json")
	outputPath := filepath.Join(b.stateDir, "outputs", threadID+"-"+nonce+".log")
	now := b.now().UTC()
	var initial harnessThreadState
	if err := withThreadStateLock(statePath, func() error {
		existing, err := readThreadState(statePath)
		if replacing {
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					return fmt.Errorf("harness thread %s is not tracked", threadID)
				}
				return err
			}
			switch existing.State {
			case ThreadRunning, ThreadStarting, ThreadStarted:
				return fmt.Errorf("harness thread %s is already active (state %s); refusing a duplicate", threadID, existing.State)
			case ThreadUncertain:
				return fmt.Errorf("harness thread %s is uncertain; reconcile actual state before resuming to avoid duplicate work", threadID)
			}
			held, err := workerLockHeld(statePath)
			if err != nil {
				return fmt.Errorf("previous harness worker state could not be verified: %w", err)
			}
			if held {
				gone, err := waitWorkerGone(statePath, time.Second)
				if err != nil {
					return err
				}
				if !gone {
					return fmt.Errorf("the previous harness worker for %s is still shutting down; retry after it exits", threadID)
				}
			}
			initial = existing
		} else {
			if err == nil {
				return fmt.Errorf("harness thread %s already exists; refusing a duplicate start", threadID)
			}
			if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			initial = harnessThreadState{
				Version: durableStateVersion, ThreadID: threadID, Harness: harness,
				Identity: identity, StartedAt: now,
			}
		}
		initial.Generation = nonce
		initial.Harness = harness
		initial.Identity = identity
		initial.Launched = false
		initial.PID = 0
		initial.WorkerPID = 0
		initial.ExitCode = nil
		initial.FinishedAt = nil
		initial.State = ThreadStarting
		initial.Detail = "launch intent recorded before starting the harness"
		initial.OutputPath = outputPath
		initial.UpdatedAt = now
		_ = os.Remove(cancelMarkerPath(statePath, nonce))
		graceMS := b.cancelGrace.Milliseconds()
		job := harnessJob{
			Version: durableStateVersion, ThreadID: threadID, Harness: harness,
			Generation: nonce, Spec: spec, OutputPath: outputPath, CancelGraceMS: graceMS,
		}
		if err := writeJSONAtomic(jobPath, job); err != nil {
			return err
		}
		if err := writeJSONAtomic(statePath, initial); err != nil {
			_ = os.Remove(jobPath)
			return err
		}
		return nil
	}); err != nil {
		return harnessThreadState{}, "", err
	}
	return initial, jobPath, nil
}

func (b *durableBackend) start(threadID string, identity Identity, spec LaunchSpec) (ThreadStartResult, error) {
	if err := b.ensureDirs(); err != nil {
		return ThreadStartResult{}, err
	}
	statePath, err := b.threadStatePath(threadID)
	if err != nil {
		return ThreadStartResult{}, err
	}
	_, jobPath, err := b.prepareJob(threadID, spec.Harness, identity, spec, statePath, false)
	if err != nil {
		return ThreadStartResult{}, err
	}
	return b.launchWorkerAndWait(threadID, statePath, jobPath, spec.Harness)
}

func (b *durableBackend) resume(threadID string, identity Identity, spec LaunchSpec) (ThreadStartResult, error) {
	if err := b.ensureDirs(); err != nil {
		return ThreadStartResult{}, err
	}
	statePath, err := b.threadStatePath(threadID)
	if err != nil {
		return ThreadStartResult{}, err
	}
	_, jobPath, err := b.prepareJob(threadID, spec.Harness, identity, spec, statePath, true)
	if err != nil {
		return ThreadStartResult{}, err
	}
	return b.launchWorkerAndWait(threadID, statePath, jobPath, spec.Harness)
}

func (b *durableBackend) launchWorkerAndWait(threadID, statePath, jobPath, harness string) (ThreadStartResult, error) {
	if err := b.spawnWorker(statePath, jobPath); err != nil {
		_ = os.Remove(jobPath)
		_ = b.updateStateLocked(statePath, func(state *harnessThreadState) error {
			state.State = ThreadFailed
			state.Detail = "the harness worker could not start: " + err.Error()
			return nil
		})
		return ThreadStartResult{ThreadID: threadID}, fmt.Errorf("the harness worker could not start: %w", err)
	}
	return b.waitForStart(threadID, statePath, harness)
}

func (b *durableBackend) spawnWorker(statePath, jobPath string) error {
	executable := ""
	var args []string
	if b.workerCommand != nil {
		executable, args = b.workerCommand(statePath, jobPath)
	} else {
		path, err := os.Executable()
		if err != nil {
			return err
		}
		executable = path
		args = []string{"orchestration", "worker", "--thread-state", statePath, "--job", jobPath}
	}
	if strings.TrimSpace(executable) == "" {
		return errors.New("worker executable is empty")
	}
	logFile, err := os.OpenFile(filepath.Join(b.stateDir, "workers.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	command := exec.Command(executable, args...)
	command.Env = os.Environ()
	command.Stdin = nil
	command.Stdout = logFile
	command.Stderr = logFile
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := command.Start(); err != nil {
		_ = logFile.Close()
		return err
	}
	_ = logFile.Close()
	go func() {
		_ = command.Wait()
	}()
	return nil
}

func (b *durableBackend) waitForStart(threadID, statePath, harness string) (ThreadStartResult, error) {
	deadline := time.Now().Add(b.startTimeout)
	for {
		state, err := readThreadState(statePath)
		if err == nil {
			switch state.State {
			case ThreadRunning:
				if state.Launched {
					return ThreadStartResult{
						ThreadID: state.ThreadID, Started: true, OutputPath: state.OutputPath,
						Message: "started " + harness + " thread " + threadID,
					}, nil
				}
			case ThreadCompleted, ThreadFailed, ThreadCancelled, ThreadUncertain:
				if state.Launched {
					return ThreadStartResult{
						ThreadID: state.ThreadID, Started: true, OutputPath: state.OutputPath,
						Message: state.Detail,
					}, nil
				}
				if state.State == ThreadUncertain {
					return ThreadStartResult{
						ThreadID: state.ThreadID, Uncertain: true, OutputPath: state.OutputPath,
						Message: state.Detail,
					}, &UncertainStartError{Message: state.Detail}
				}
				if state.State == ThreadFailed && strings.TrimSpace(state.Detail) != "" {
					return ThreadStartResult{ThreadID: state.ThreadID}, errors.New(state.Detail)
				}
			}
		}
		if time.Now().After(deadline) {
			result := ThreadStartResult{ThreadID: threadID, Uncertain: true}
			_ = b.updateStateLocked(statePath, func(current *harnessThreadState) error {
				if current.State == ThreadStarting {
					current.State = ThreadUncertain
					current.Detail = "the harness start is uncertain: the worker did not confirm launch in time; inspect the harness and reconcile before retrying"
					result.OutputPath = current.OutputPath
					result.Message = current.Detail
				}
				return nil
			})
			return result, &UncertainStartError{Message: "the harness start is uncertain: the worker did not confirm launch in time; reconcile before retrying"}
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func processGroupAlive(pgid int) bool {
	if pgid <= 0 {
		return false
	}
	err := syscall.Kill(-pgid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func ensureProcessGroupGone(pgid int, grace, killTimeout time.Duration) bool {
	if !processGroupAlive(pgid) {
		return true
	}
	_ = syscall.Kill(-pgid, syscall.SIGTERM)
	deadline := time.Now().Add(grace)
	for processGroupAlive(pgid) {
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !processGroupAlive(pgid) {
		return true
	}
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
	deadline = time.Now().Add(killTimeout)
	for processGroupAlive(pgid) {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(15 * time.Millisecond)
	}
	return true
}

func (b *durableBackend) status(threadID string) (ThreadStatus, error) {
	statePath, err := b.threadStatePath(threadID)
	if err != nil {
		return ThreadStatus{}, err
	}
	if _, err := os.Stat(statePath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ThreadStatus{ThreadID: threadID, State: ThreadUnknown}, fmt.Errorf("harness thread %s is not tracked", threadID)
		}
		return ThreadStatus{}, err
	}
	var status ThreadStatus
	err = withThreadStateLock(statePath, func() error {
		state, err := readThreadState(statePath)
		if err != nil {
			return err
		}
		if state.State == ThreadRunning && state.Launched {
			held, checkErr := workerLockHeld(statePath)
			if checkErr != nil || !held {
				state.State = ThreadUncertain
				state.Detail = "the harness worker is no longer running; ignore persisted process ids and reconcile actual harness state before retrying"
				if checkErr != nil {
					state.Detail += ": " + checkErr.Error()
				}
				state.UpdatedAt = b.now().UTC()
				if err := writeJSONAtomic(statePath, state); err != nil {
					return err
				}
			}
		}
		var exitCode *int
		if state.ExitCode != nil {
			code := *state.ExitCode
			exitCode = &code
		}
		status = ThreadStatus{
			ThreadID: state.ThreadID, State: state.State, Detail: state.Detail,
			OutputPath: state.OutputPath, ExitCode: exitCode,
		}
		return nil
	})
	return status, err
}

func (b *durableBackend) markCancelUncertain(statePath, detail string) {
	_ = b.updateStateLocked(statePath, func(state *harnessThreadState) error {
		switch state.State {
		case ThreadCancelled, ThreadCompleted, ThreadFailed:
			return errNoRunStateChange
		}
		state.State = ThreadUncertain
		state.Detail = detail
		if state.FinishedAt == nil {
			now := b.now().UTC()
			state.FinishedAt = &now
		}
		return nil
	})
}

func (b *durableBackend) cancel(threadID string) error {
	statePath, err := b.threadStatePath(threadID)
	if err != nil {
		return err
	}
	if _, err := os.Stat(statePath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("harness thread %s is not tracked", threadID)
		}
		return err
	}
	var markerPath string
	err = withThreadStateLock(statePath, func() error {
		state, err := readThreadState(statePath)
		if err != nil {
			return err
		}
		if state.State != ThreadRunning && state.State != ThreadStarting {
			return fmt.Errorf("harness thread %s is not running (state %s)", threadID, state.State)
		}
		if strings.TrimSpace(state.Generation) == "" {
			state.State = ThreadUncertain
			state.Detail = "cancellation cannot be verified because the thread has no generation; reconcile actual state"
			state.UpdatedAt = b.now().UTC()
			if writeErr := writeJSONAtomic(statePath, state); writeErr != nil {
				return writeErr
			}
			return fmt.Errorf("thread %s has no generation; marked uncertain without signalling any process", threadID)
		}
		markerPath = cancelMarkerPath(statePath, state.Generation)
		if cancelMarkerExists(markerPath) {
			return fmt.Errorf("cancellation for harness thread %s is already in progress; wait for confirmation or reconcile", threadID)
		}
		if err := writeCancelMarker(markerPath); err != nil {
			return err
		}
		state.Detail = "cancellation requested; awaiting confirmed process-group termination"
		state.UpdatedAt = b.now().UTC()
		if err := writeJSONAtomic(statePath, state); err != nil {
			_ = os.Remove(markerPath)
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	deadline := time.Now().Add(b.cancelGrace + killConfirmTimeout + cancelWaitSlack)
	for {
		state, err := readThreadState(statePath)
		if err != nil {
			return fmt.Errorf("cancellation outcome could not be read: %w", err)
		}
		switch state.State {
		case ThreadCancelled:
			gone, waitErr := waitWorkerGone(statePath, 2*time.Second)
			if waitErr != nil || !gone {
				b.markCancelUncertain(statePath, "cancellation was recorded but the worker lifecycle lock did not release; reconcile")
				if waitErr != nil {
					return fmt.Errorf("cancellation confirmation failed: %w", waitErr)
				}
				return errors.New("cancellation was recorded but the worker is still attached; reconcile before resuming")
			}
			_ = os.Remove(markerPath)
			return nil
		case ThreadUncertain:
			return fmt.Errorf("harness thread %s cancellation is uncertain: %s", threadID, state.Detail)
		case ThreadCompleted, ThreadFailed:
			return fmt.Errorf("harness thread %s finished (state %s) before cancellation could be confirmed; inspect the recorded result", threadID, state.State)
		}
		held, lockErr := workerLockHeld(statePath)
		if lockErr != nil {
			b.markCancelUncertain(statePath, "worker lifecycle could not be checked during cancellation: "+lockErr.Error()+"; reconcile actual state")
			return fmt.Errorf("cancellation could not be confirmed: %w", lockErr)
		}
		if !held {
			// Re-read once to avoid racing a worker that has just recorded a
			// terminal state before releasing its lifetime lock.
			latest, readErr := readThreadState(statePath)
			if readErr == nil {
				switch latest.State {
				case ThreadCancelled:
					_ = os.Remove(markerPath)
					return nil
				case ThreadUncertain:
					return fmt.Errorf("harness thread %s cancellation is uncertain: %s", threadID, latest.Detail)
				case ThreadCompleted, ThreadFailed:
					return fmt.Errorf("harness thread %s finished (state %s) before cancellation could be confirmed", threadID, latest.State)
				}
			}
			b.markCancelUncertain(statePath, "the harness worker is not running; cancellation could not be confirmed and no persisted process id was signalled; reconcile actual state")
			return fmt.Errorf("cancellation could not be confirmed: the harness worker is not running; thread marked uncertain and no process was signalled")
		}
		if time.Now().After(deadline) {
			b.markCancelUncertain(statePath, "cancellation did not confirm process-group termination in time; reconcile actual state before retrying or resuming")
			return fmt.Errorf("cancellation could not confirm process-group termination; thread marked uncertain")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (b *durableBackend) output(threadID string, maxBytes int64) (ThreadOutput, error) {
	if maxBytes <= 0 {
		maxBytes = defaultOutputReadBytes
	}
	if maxBytes > maxOutputReadBytes {
		maxBytes = maxOutputReadBytes
	}
	status, err := b.status(threadID)
	if err != nil {
		return ThreadOutput{}, err
	}
	if status.OutputPath == "" {
		return ThreadOutput{ThreadID: threadID, State: status.State, ExitCode: status.ExitCode}, nil
	}
	file, err := os.Open(status.OutputPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ThreadOutput{ThreadID: threadID, State: status.State, ExitCode: status.ExitCode, OutputPath: status.OutputPath}, nil
		}
		return ThreadOutput{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return ThreadOutput{}, err
	}
	truncated := false
	if int64(len(data)) > maxBytes {
		data = data[:maxBytes]
		truncated = true
	}
	return ThreadOutput{
		ThreadID: threadID, State: status.State, ExitCode: status.ExitCode,
		OutputPath: status.OutputPath, Output: string(data), Truncated: truncated,
	}, nil
}

func recordWorkerUncertain(threadStatePath, detail string, exitCode *int, finished time.Time) {
	_ = withThreadStateLock(threadStatePath, func() error {
		state, err := readThreadState(threadStatePath)
		if err != nil {
			return err
		}
		if exitCode != nil {
			code := *exitCode
			state.ExitCode = &code
		}
		state.FinishedAt = &finished
		state.UpdatedAt = finished
		if state.State != ThreadUncertain && state.State != ThreadCancelled && state.State != ThreadCompleted && state.State != ThreadFailed {
			state.State = ThreadUncertain
			state.Detail = detail
		}
		return writeJSONAtomic(threadStatePath, state)
	})
}

// RunWorker is the detached worker entry point. It owns the child process from
// creation through confirmed termination, acquires the worker lifetime lock so
// liveness never depends on reusable pids, and honours cancellation only
// through a generation-scoped marker written by the backend.
func RunWorker(threadStatePath, jobPath string) error {
	threadStatePath = filepath.Clean(strings.TrimSpace(threadStatePath))
	jobPath = filepath.Clean(strings.TrimSpace(jobPath))
	if threadStatePath == "." || jobPath == "." || !filepath.IsAbs(threadStatePath) || !filepath.IsAbs(jobPath) {
		return errors.New("worker requires absolute thread-state and job paths")
	}
	lifetimeLock, err := acquireWorkerLifetimeLock(threadStatePath)
	if err != nil {
		return err
	}
	defer lifetimeLock.Close()
	data, err := os.ReadFile(jobPath)
	if err != nil {
		return fmt.Errorf("read harness job: %w", err)
	}
	_ = os.Remove(jobPath)
	var job harnessJob
	if err := json.Unmarshal(data, &job); err != nil {
		return fmt.Errorf("decode harness job: %w", err)
	}
	now := time.Now().UTC
	failBeforeLaunch := func(detail string) error {
		lockErr := withThreadStateLock(threadStatePath, func() error {
			state, err := readThreadState(threadStatePath)
			if err != nil {
				return err
			}
			state.State = ThreadFailed
			state.Launched = false
			state.Detail = detail
			state.UpdatedAt = now()
			return writeJSONAtomic(threadStatePath, state)
		})
		if lockErr != nil {
			return fmt.Errorf("%s (and state could not be saved: %v)", detail, lockErr)
		}
		return errors.New(detail)
	}
	if strings.TrimSpace(job.Spec.Executable) == "" {
		return failBeforeLaunch("harness executable is empty")
	}
	output, err := os.OpenFile(job.OutputPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return failBeforeLaunch("harness output file could not be opened: " + err.Error())
	}
	command := exec.Command(job.Spec.Executable, job.Spec.Args...)
	if job.Spec.Dir != "" {
		command.Dir = job.Spec.Dir
	}
	if len(job.Spec.Env) > 0 {
		command.Env = append([]string(nil), job.Spec.Env...)
	}
	command.Stdin = nil
	command.Stdout = output
	command.Stderr = output
	// Put the harness command in its own process group led by the unreaped
	// child so the worker can terminate and verify the whole group without
	// ever signalling a persisted/reusable pid from another process.
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := command.Start(); err != nil {
		_ = output.Close()
		return failBeforeLaunch("harness process could not start: " + err.Error())
	}
	childPID := command.Process.Pid
	abortedBeforeRunning := false
	stateErr := withThreadStateLock(threadStatePath, func() error {
		state, err := readThreadState(threadStatePath)
		if err != nil {
			return err
		}
		if state.State != ThreadStarting {
			abortedBeforeRunning = true
			return nil
		}
		state.State = ThreadRunning
		state.Launched = true
		state.PID = childPID
		state.WorkerPID = os.Getpid()
		state.Generation = job.Generation
		state.OutputPath = job.OutputPath
		state.Detail = "running"
		state.UpdatedAt = now()
		return writeJSONAtomic(threadStatePath, state)
	})
	if stateErr != nil {
		_ = syscall.Kill(-childPID, syscall.SIGKILL)
		_ = command.Wait()
		_ = output.Close()
		return fmt.Errorf("record running harness state: %w", stateErr)
	}
	if abortedBeforeRunning {
		_ = syscall.Kill(-childPID, syscall.SIGKILL)
		_ = command.Wait()
		_ = output.Close()
		return nil
	}
	waitCh := make(chan error, 1)
	go func() { waitCh <- command.Wait() }()
	grace := time.Duration(job.CancelGraceMS) * time.Millisecond
	if grace <= 0 {
		grace = defaultCancelGrace
	}
	markerPath := cancelMarkerPath(threadStatePath, job.Generation)
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	var waitErr error
	waitReceived := false
	cancelStarted := false
	for !waitReceived {
		select {
		case waitErr = <-waitCh:
			waitReceived = true
		case <-ticker.C:
			if cancelStarted || !cancelMarkerExists(markerPath) {
				continue
			}
			cancelStarted = true
			_ = withThreadStateLock(threadStatePath, func() error {
				state, err := readThreadState(threadStatePath)
				if err != nil {
					return err
				}
				if state.State == ThreadRunning {
					state.Detail = "cancellation requested; terminating harness process group"
					state.UpdatedAt = now()
					return writeJSONAtomic(threadStatePath, state)
				}
				return nil
			})
			_ = syscall.Kill(-childPID, syscall.SIGTERM)
			select {
			case waitErr = <-waitCh:
				waitReceived = true
			case <-time.After(grace):
				_ = syscall.Kill(-childPID, syscall.SIGKILL)
				select {
				case waitErr = <-waitCh:
					waitReceived = true
				case <-time.After(killConfirmTimeout):
					finished := now()
					recordWorkerUncertain(threadStatePath, "cancellation could not confirm harness process termination after SIGKILL; reconcile before retrying", nil, finished)
					_ = os.Remove(markerPath)
					_ = output.Close()
					return errors.New("cancellation could not confirm harness process termination after SIGKILL")
				}
			}
		}
	}
	cancelRequested := cancelStarted || cancelMarkerExists(markerPath)
	if !ensureProcessGroupGone(childPID, grace, killConfirmTimeout) {
		finished := now()
		recordWorkerUncertain(threadStatePath, "harness process exited but its process group could not be confirmed terminated; reconcile before retrying or resuming", nil, finished)
		_ = os.Remove(markerPath)
		_ = output.Close()
		return errors.New("harness process group termination could not be confirmed")
	}
	_ = output.Close()
	exitCode := 0
	if command.ProcessState != nil {
		exitCode = command.ProcessState.ExitCode()
	} else if waitErr != nil {
		exitCode = -1
	}
	var outputSize int64
	if info, statErr := os.Stat(job.OutputPath); statErr == nil {
		outputSize = info.Size()
	}
	finished := now()
	finalErr := withThreadStateLock(threadStatePath, func() error {
		state, err := readThreadState(threadStatePath)
		if err != nil {
			return err
		}
		code := exitCode
		state.ExitCode = &code
		state.FinishedAt = &finished
		state.UpdatedAt = finished
		if state.State == ThreadUncertain {
			state.Detail = state.Detail + "; harness process group terminated (exit " + fmt.Sprintf("%d", exitCode) + ")"
			return writeJSONAtomic(threadStatePath, state)
		}
		if cancelRequested || state.State == ThreadCancelled {
			state.State = ThreadCancelled
			state.Detail = fmt.Sprintf("cancelled after confirmed process-group termination (exit %d)", exitCode)
			return writeJSONAtomic(threadStatePath, state)
		}
		if waitErr != nil || exitCode != 0 {
			state.State = ThreadFailed
			detail := fmt.Sprintf("exit %d (%d output bytes)", exitCode, outputSize)
			if waitErr != nil && exitCode == 0 {
				detail += ": " + waitErr.Error()
			}
			state.Detail = detail
		} else {
			state.State = ThreadCompleted
			state.Detail = fmt.Sprintf("exit 0 (%d output bytes)", outputSize)
		}
		return writeJSONAtomic(threadStatePath, state)
	})
	_ = os.Remove(markerPath)
	if finalErr != nil {
		return fmt.Errorf("record harness result: %w", finalErr)
	}
	return nil
}
