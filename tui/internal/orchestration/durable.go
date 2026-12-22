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
	defaultOutputReadBytes  = 256 << 10
	maxOutputReadBytes      = 4 << 20
)

type harnessThreadState struct {
	Version    int         `json:"version"`
	ThreadID   string      `json:"threadId"`
	Harness    string      `json:"harness"`
	Identity   Identity    `json:"identity"`
	State      ThreadState `json:"state"`
	Detail     string      `json:"detail,omitempty"`
	Launched   bool        `json:"launched,omitempty"`
	PID        int         `json:"pid,omitempty"`
	WorkerPID  int         `json:"workerPid,omitempty"`
	OutputPath string      `json:"outputPath,omitempty"`
	ExitCode   *int        `json:"exitCode,omitempty"`
	StartedAt  time.Time   `json:"startedAt,omitempty"`
	UpdatedAt  time.Time   `json:"updatedAt,omitempty"`
	FinishedAt *time.Time  `json:"finishedAt,omitempty"`
}

type harnessJob struct {
	Version    int        `json:"version"`
	ThreadID   string     `json:"threadId"`
	Harness    string     `json:"harness"`
	Spec       LaunchSpec `json:"spec"`
	OutputPath string     `json:"outputPath"`
}

type DurableOptions struct {
	StateDir         string
	WorkerCommand    func(threadStatePath, jobPath string) (executable string, args []string)
	ExecutableExists func(string) bool
	GenerateID       func() string
	StartTimeout     time.Duration
	Now              func() time.Time
}

type durableBackend struct {
	stateDir      string
	workerCommand func(threadStatePath, jobPath string) (string, []string)
	generateID    func() string
	startTimeout  time.Duration
	now           func() time.Time
}

type durableAdapter struct {
	harness  string
	commands *CLIAdapter
	backend  *durableBackend
}

// NewDurableAdapters builds CLI adapters backed by private durable thread
// state, captured output files and a detached worker process. Each CLI
// invocation can reconstruct the same adapters from StateDir, so status,
// cancellation, resumption and output retrieval work across OS processes.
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
	executableExists := opts.ExecutableExists
	if executableExists == nil {
		executableExists = func(name string) bool {
			_, err := exec.LookPath(name)
			return err == nil
		}
	}
	backend := &durableBackend{
		stateDir: filepath.Clean(absolute), workerCommand: opts.WorkerCommand,
		generateID: generateID, startTimeout: timeout, now: now,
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
				return fmt.Errorf("harness thread %s is not tracked: %w", threadID, err)
			}
			if existing.State == ThreadRunning || existing.State == ThreadStarting || existing.State == ThreadStarted {
				return fmt.Errorf("harness thread %s is already active (state %s); refusing a duplicate", threadID, existing.State)
			}
			initial = existing
			initial.WorkerPID = 0
			initial.PID = 0
			initial.Launched = false
			initial.ExitCode = nil
			initial.FinishedAt = nil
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
		initial.State = ThreadStarting
		initial.Detail = "launch intent recorded before starting the harness"
		initial.OutputPath = outputPath
		initial.UpdatedAt = now
		job := harnessJob{Version: durableStateVersion, ThreadID: threadID, Harness: harness, Spec: spec, OutputPath: outputPath}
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

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	if err == nil || errors.Is(err, syscall.EPERM) {
		return true
	}
	return false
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
		if state.State == ThreadRunning && state.Launched && !processAlive(state.WorkerPID) {
			state.State = ThreadUncertain
			state.Detail = "the harness worker process exited without recording a result; reconcile actual state before retrying"
			state.UpdatedAt = b.now().UTC()
			if err := writeJSONAtomic(statePath, state); err != nil {
				return err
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

func (b *durableBackend) cancel(threadID string) error {
	statePath, err := b.threadStatePath(threadID)
	if err != nil {
		return err
	}
	var workerPID, harnessPID int
	err = withThreadStateLock(statePath, func() error {
		state, err := readThreadState(statePath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("harness thread %s is not tracked", threadID)
			}
			return err
		}
		if state.State != ThreadRunning && state.State != ThreadStarting {
			return fmt.Errorf("harness thread %s is not running (state %s)", threadID, state.State)
		}
		workerPID, harnessPID = state.WorkerPID, state.PID
		now := b.now().UTC()
		state.State = ThreadCancelled
		state.Detail = "cancellation requested"
		state.UpdatedAt = now
		state.FinishedAt = &now
		return writeJSONAtomic(statePath, state)
	})
	if err != nil {
		return err
	}
	signalErr := error(nil)
	if workerPID > 0 && processAlive(workerPID) {
		signalErr = syscall.Kill(-workerPID, syscall.SIGTERM)
		if signalErr != nil && !errors.Is(signalErr, syscall.ESRCH) {
			signalErr = syscall.Kill(workerPID, syscall.SIGTERM)
		}
	}
	if harnessPID > 0 && processAlive(harnessPID) {
		if err := syscall.Kill(harnessPID, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
			if signalErr == nil {
				signalErr = err
			}
		}
	}
	if signalErr != nil && !errors.Is(signalErr, syscall.ESRCH) {
		_ = withThreadStateLock(statePath, func() error {
			state, err := readThreadState(statePath)
			if err != nil {
				return err
			}
			state.State = ThreadUncertain
			state.Detail = "cancellation signal failed: " + signalErr.Error() + "; reconcile actual state"
			state.UpdatedAt = b.now().UTC()
			return writeJSONAtomic(statePath, state)
		})
		return fmt.Errorf("could not signal harness process: %w", signalErr)
	}
	return nil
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

// RunWorker is the detached worker entry point. It reads one private job
// request, starts the harness command as an argument vector, records process
// identity and finally records the exit result. It never uses a shell.
func RunWorker(threadStatePath, jobPath string) error {
	threadStatePath = filepath.Clean(strings.TrimSpace(threadStatePath))
	jobPath = filepath.Clean(strings.TrimSpace(jobPath))
	if threadStatePath == "." || jobPath == "." || !filepath.IsAbs(threadStatePath) || !filepath.IsAbs(jobPath) {
		return errors.New("worker requires absolute thread-state and job paths")
	}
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
	if err := command.Start(); err != nil {
		_ = output.Close()
		return failBeforeLaunch("harness process could not start: " + err.Error())
	}
	workerPID := os.Getpid()
	harnessPID := command.Process.Pid
	cancelledBeforeRunning := false
	stateErr := withThreadStateLock(threadStatePath, func() error {
		state, err := readThreadState(threadStatePath)
		if err != nil {
			return err
		}
		if state.State == ThreadCancelled {
			cancelledBeforeRunning = true
			return nil
		}
		state.State = ThreadRunning
		state.Launched = true
		state.PID = harnessPID
		state.WorkerPID = workerPID
		state.OutputPath = job.OutputPath
		state.Detail = "running"
		state.UpdatedAt = now()
		return writeJSONAtomic(threadStatePath, state)
	})
	if stateErr != nil {
		_ = command.Process.Kill()
		_, _ = command.Process.Wait()
		_ = output.Close()
		return fmt.Errorf("record running harness state: %w", stateErr)
	}
	if cancelledBeforeRunning {
		_ = command.Process.Kill()
		_, _ = command.Process.Wait()
		_ = output.Close()
		return nil
	}
	waitErr := command.Wait()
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
		if state.State == ThreadCancelled {
			state.Detail = "cancelled"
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
	if finalErr != nil {
		return fmt.Errorf("record harness result: %w", finalErr)
	}
	return nil
}
