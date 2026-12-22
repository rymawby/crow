package orchestration

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// LaunchSpec is an explicit executable and argument vector. It is never
// interpreted by a shell.
type LaunchSpec struct {
	Harness    string
	Executable string
	Args       []string
	Dir        string
	Env        []string
}

type ProcessOutcome struct {
	ExitCode int
	Output   []byte
	Err      error
}

// ProcessHandle is one running harness process. Wait blocks until exit;
// Cancel requests process termination.
type ProcessHandle interface {
	Wait() ProcessOutcome
	Cancel() error
}

type ProcessLauncher interface {
	Launch(LaunchSpec) (ProcessHandle, error)
}

type Capability struct {
	Harness                string `json:"harness"`
	Available              bool   `json:"available"`
	Installed              bool   `json:"installed"`
	SupportsStart          bool   `json:"supportsStart"`
	SupportsStatus         bool   `json:"supportsStatus"`
	SupportsCancel         bool   `json:"supportsCancel"`
	SupportsResume         bool   `json:"supportsResume"`
	SupportsThreadIdentity bool   `json:"supportsThreadIdentity"`
	UnavailableReason      string `json:"unavailableReason,omitempty"`
	Note                   string `json:"note,omitempty"`
}

type ThreadRequest struct {
	RunID      string
	Role       Role
	Identity   Identity
	ThreadID   string
	WorkingDir string
	Prompt     string
	Env        []string
}

type ThreadStartResult struct {
	ThreadID   string `json:"threadId,omitempty"`
	Started    bool   `json:"started,omitempty"`
	Existing   bool   `json:"existing,omitempty"`
	Uncertain  bool   `json:"uncertain,omitempty"`
	Message    string `json:"message,omitempty"`
	OutputPath string `json:"outputPath,omitempty"`
}

type ThreadStatus struct {
	ThreadID   string      `json:"threadId,omitempty"`
	State      ThreadState `json:"state,omitempty"`
	Detail     string      `json:"detail,omitempty"`
	OutputPath string      `json:"outputPath,omitempty"`
	ExitCode   *int        `json:"exitCode,omitempty"`
}

// ThreadOutput is captured stdout/stderr from one harness thread, truncated to
// the caller's byte budget. It never requires storing transcripts in run
// records; the output file is private under the adapter state directory.
type ThreadOutput struct {
	ThreadID   string      `json:"threadId"`
	State      ThreadState `json:"state"`
	ExitCode   *int        `json:"exitCode,omitempty"`
	OutputPath string      `json:"outputPath,omitempty"`
	Output     string      `json:"output"`
	Truncated  bool        `json:"truncated,omitempty"`
}

// OutputProvider is an optional adapter boundary for reading captured harness
// process output across invocations.
type OutputProvider interface {
	Output(threadID string, maxBytes int64) (ThreadOutput, error)
}

// UncertainStartError reports that a launch may have happened but could not be
// confirmed. Callers must reconcile before retrying.
type UncertainStartError struct {
	Message string
	Err     error
}

func (e *UncertainStartError) Error() string {
	if e.Err != nil && e.Message != "" {
		return e.Message + ": " + e.Err.Error()
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	if e.Message != "" {
		return e.Message
	}
	return "the harness start outcome is uncertain"
}

func (e *UncertainStartError) Unwrap() error { return e.Err }

// Adapter is the harness delegation boundary. Capabilities are declared and
// checked before every operation; unsupported operations fail instead of
// falling back to a different model or harness.
type Adapter interface {
	Harness() string
	Capability() Capability
	BuildStart(ThreadRequest) (LaunchSpec, error)
	BuildResume(ThreadRequest) (LaunchSpec, error)
	Start(ThreadRequest) (ThreadStartResult, error)
	Status(threadID string) (ThreadStatus, error)
	Cancel(threadID string) error
	Resume(ThreadRequest) (ThreadStartResult, error)
}

type cliThread struct {
	state    ThreadState
	detail   string
	process  ProcessHandle
	output   []byte
	exitCode *int
}

type CLIAdapter struct {
	harness           string
	launcher          ProcessLauncher
	executableExists  func(string) bool
	generateID        func() string
	unavailableReason string

	mu      sync.Mutex
	threads map[string]*cliThread
}

func harnessExecutable(harness string) string {
	switch harness {
	case "opencode":
		return "opencode"
	case "pi":
		return "pi"
	case "claude":
		return "claude"
	default:
		return "codex"
	}
}

var fallbackIDCounter atomic.Uint64

func defaultGenerateID() string {
	var buffer [6]byte
	if _, err := rand.Read(buffer[:]); err == nil {
		return hex.EncodeToString(buffer[:])
	}
	return fmt.Sprintf("%d-%d", time.Now().UnixNano(), fallbackIDCounter.Add(1))
}

// DefaultAdapters builds in-process command-vector test adapters. Production
// crow CLI invocations use NewDurableAdapters so harness lifecycle state,
// process ownership and captured output survive each CLI process exit.
func DefaultAdapters(launcher ProcessLauncher, executableExists func(string) bool, generateID func() string) map[string]Adapter {
	if launcher == nil {
		launcher = &OSProcessLauncher{}
	}
	if executableExists == nil {
		executableExists = func(name string) bool {
			_, err := exec.LookPath(name)
			return err == nil
		}
	}
	if generateID == nil {
		generateID = defaultGenerateID
	}
	adapterFor := func(harness string) *CLIAdapter {
		adapter := &CLIAdapter{
			harness: harness, launcher: launcher,
			executableExists: executableExists, generateID: generateID,
			threads: map[string]*cliThread{},
		}
		if harness == "claude" {
			adapter.unavailableReason = "Claude orchestration delegation is not verified on this machine; choose a verified harness explicitly instead of relying on an untested adapter."
		}
		return adapter
	}
	return map[string]Adapter{
		"codex":    adapterFor("codex"),
		"opencode": adapterFor("opencode"),
		"pi":       adapterFor("pi"),
		"claude":   adapterFor("claude"),
	}
}

func (a *CLIAdapter) Harness() string { return a.harness }

func (a *CLIAdapter) Capability() Capability {
	capability := Capability{Harness: a.harness}
	if a.executableExists != nil {
		capability.Installed = a.executableExists(harnessExecutable(a.harness))
	}
	if a.harness == "claude" {
		capability.UnavailableReason = a.unavailableReason
		return capability
	}
	if !capability.Installed {
		capability.UnavailableReason = a.harnessTitle() + " CLI is not installed."
		return capability
	}
	capability.Available = true
	capability.SupportsStart = true
	capability.SupportsStatus = true
	capability.SupportsCancel = true
	switch a.harness {
	case "opencode", "pi":
		capability.SupportsResume = true
		capability.SupportsThreadIdentity = true
		capability.Note = "Explicit role/model arguments and session identifiers are passed directly as an argument vector."
	case "codex":
		// A codex exec process is tracked by this adapter, but the documented
		// exec flags do not provide a pre-assigned thread id for safe resume.
		capability.Note = "Starts use codex exec with an explicit model and a local process handle; resuming a codex thread is not declared without a verified harness thread identifier."
	}
	return capability
}

func (a *CLIAdapter) harnessTitle() string {
	switch a.harness {
	case "opencode":
		return "OpenCode"
	case "pi":
		return "Pi"
	case "claude":
		return "Claude Code"
	default:
		return "Codex"
	}
}

func (a *CLIAdapter) checkIdentity(identity Identity) error {
	if err := identity.Validate(); err != nil {
		return err
	}
	if identity.Harness != a.harness {
		return fmt.Errorf("identity harness %q does not match adapter harness %q", identity.Harness, a.harness)
	}
	return nil
}

func (a *CLIAdapter) BuildStart(req ThreadRequest) (LaunchSpec, error) {
	if a.unavailableReason != "" {
		return LaunchSpec{}, errors.New(a.unavailableReason)
	}
	if err := a.checkIdentity(req.Identity); err != nil {
		return LaunchSpec{}, err
	}
	if strings.TrimSpace(req.WorkingDir) == "" {
		return LaunchSpec{}, errors.New("a working directory is required")
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return LaunchSpec{}, errors.New("a non-empty prompt is required")
	}
	switch a.harness {
	case "opencode":
		if strings.TrimSpace(req.ThreadID) == "" {
			return LaunchSpec{}, errors.New("an explicit OpenCode session id is required to start")
		}
		args := []string{
			"run", "--standalone", "--format", "json",
			"--model", req.Identity.Provider + "/" + req.Identity.Model,
			"--session", req.ThreadID, "--", req.Prompt,
		}
		return LaunchSpec{Harness: a.harness, Executable: "opencode", Args: args, Dir: req.WorkingDir, Env: append([]string(nil), req.Env...)}, nil
	case "pi":
		if strings.TrimSpace(req.ThreadID) == "" {
			return LaunchSpec{}, errors.New("an explicit Pi session id is required to start")
		}
		args := []string{
			"-p", "--mode", "json",
			"--provider", req.Identity.Provider,
			"--model", req.Identity.Model,
			"--session-id", req.ThreadID, "--", req.Prompt,
		}
		return LaunchSpec{Harness: a.harness, Executable: "pi", Args: args, Dir: req.WorkingDir, Env: append([]string(nil), req.Env...)}, nil
	case "codex":
		if req.Identity.Provider != "openai-codex" {
			return LaunchSpec{}, fmt.Errorf("codex exec has no documented provider flag for provider %q; only the default openai-codex route is supported", req.Identity.Provider)
		}
		args := []string{
			"exec", "--cd", req.WorkingDir, "--model", req.Identity.Model, "--json", req.Prompt,
		}
		return LaunchSpec{Harness: a.harness, Executable: "codex", Args: args, Dir: req.WorkingDir, Env: append([]string(nil), req.Env...)}, nil
	default:
		return LaunchSpec{}, fmt.Errorf("harness %q has no verified start adapter", a.harness)
	}
}

func (a *CLIAdapter) BuildResume(req ThreadRequest) (LaunchSpec, error) {
	if a.unavailableReason != "" {
		return LaunchSpec{}, errors.New(a.unavailableReason)
	}
	if err := a.checkIdentity(req.Identity); err != nil {
		return LaunchSpec{}, err
	}
	if strings.TrimSpace(req.ThreadID) == "" {
		return LaunchSpec{}, errors.New("a harness thread id is required to resume")
	}
	if strings.TrimSpace(req.WorkingDir) == "" {
		return LaunchSpec{}, errors.New("a working directory is required")
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return LaunchSpec{}, errors.New("a non-empty prompt is required")
	}
	switch a.harness {
	case "opencode":
		args := []string{
			"run", "--standalone", "--format", "json",
			"--model", req.Identity.Provider + "/" + req.Identity.Model,
			"--session", req.ThreadID, "--", req.Prompt,
		}
		return LaunchSpec{Harness: a.harness, Executable: "opencode", Args: args, Dir: req.WorkingDir, Env: append([]string(nil), req.Env...)}, nil
	case "pi":
		args := []string{
			"-p", "--mode", "json",
			"--provider", req.Identity.Provider,
			"--model", req.Identity.Model,
			"--session", req.ThreadID, "--", req.Prompt,
		}
		return LaunchSpec{Harness: a.harness, Executable: "pi", Args: args, Dir: req.WorkingDir, Env: append([]string(nil), req.Env...)}, nil
	default:
		return LaunchSpec{}, fmt.Errorf("resuming %s threads is not supported by the verified adapter", a.harness)
	}
}

func (a *CLIAdapter) newThreadID() string {
	base := a.generateID()
	switch a.harness {
	case "opencode":
		return "ses_" + base
	case "codex":
		return "codex-" + base
	default:
		return base
	}
}

func (a *CLIAdapter) startTracking(threadID string, spec LaunchSpec) (ThreadStartResult, error) {
	a.mu.Lock()
	if _, exists := a.threads[threadID]; exists {
		a.mu.Unlock()
		return ThreadStartResult{ThreadID: threadID}, fmt.Errorf("thread %q already exists in this adapter; refusing a duplicate start", threadID)
	}
	a.mu.Unlock()
	process, err := a.launcher.Launch(spec)
	if err != nil {
		return ThreadStartResult{ThreadID: threadID}, &UncertainStartError{Message: "the harness launch could not be confirmed", Err: err}
	}
	a.mu.Lock()
	if _, exists := a.threads[threadID]; exists {
		a.mu.Unlock()
		_ = process.Cancel()
		return ThreadStartResult{ThreadID: threadID}, fmt.Errorf("thread %q already exists in this adapter; refusing a duplicate start", threadID)
	}
	a.threads[threadID] = &cliThread{state: ThreadRunning, detail: "running", process: process}
	a.mu.Unlock()
	go a.watch(threadID, process)
	return ThreadStartResult{ThreadID: threadID, Started: true, Message: "started " + a.harness + " model " + spec.Model()}, nil
}

// Model extracts the explicit model value from an already-built launch spec
// for status messages only.
func (s LaunchSpec) Model() string {
	for index := 0; index+1 < len(s.Args); index++ {
		if s.Args[index] == "--model" {
			return s.Args[index+1]
		}
	}
	return ""
}

func (a *CLIAdapter) watch(threadID string, process ProcessHandle) {
	outcome := process.Wait()
	a.mu.Lock()
	defer a.mu.Unlock()
	thread := a.threads[threadID]
	if thread == nil || thread.state == ThreadCancelled {
		return
	}
	thread.process = nil
	code := outcome.ExitCode
	thread.exitCode = &code
	thread.output = append([]byte(nil), outcome.Output...)
	if outcome.Err != nil || outcome.ExitCode != 0 {
		thread.state = ThreadFailed
		detail := fmt.Sprintf("exit %d", outcome.ExitCode)
		if outcome.Err != nil {
			detail += ": " + outcome.Err.Error()
		}
		thread.detail = detail
		return
	}
	thread.state = ThreadCompleted
	thread.detail = fmt.Sprintf("exit 0 (%d output bytes)", len(outcome.Output))
}

func (a *CLIAdapter) Start(req ThreadRequest) (ThreadStartResult, error) {
	capability := a.Capability()
	if !capability.Available {
		return ThreadStartResult{}, errors.New(capability.UnavailableReason)
	}
	if !capability.SupportsStart {
		return ThreadStartResult{}, errors.New("this harness adapter does not support start")
	}
	if strings.TrimSpace(req.ThreadID) == "" {
		req.ThreadID = a.newThreadID()
	}
	spec, err := a.BuildStart(req)
	if err != nil {
		return ThreadStartResult{}, err
	}
	return a.startTracking(req.ThreadID, spec)
}

func (a *CLIAdapter) Resume(req ThreadRequest) (ThreadStartResult, error) {
	capability := a.Capability()
	if !capability.Available {
		return ThreadStartResult{}, errors.New(capability.UnavailableReason)
	}
	if !capability.SupportsResume {
		return ThreadStartResult{}, errors.New("this harness adapter does not support resume")
	}
	a.mu.Lock()
	existing := a.threads[req.ThreadID]
	running := existing != nil && (existing.state == ThreadRunning || existing.state == ThreadStarted)
	a.mu.Unlock()
	if running {
		return ThreadStartResult{ThreadID: req.ThreadID}, fmt.Errorf("thread %q is already running; refusing to start a duplicate", req.ThreadID)
	}
	spec, err := a.BuildResume(req)
	if err != nil {
		return ThreadStartResult{}, err
	}
	process, err := a.launcher.Launch(spec)
	if err != nil {
		return ThreadStartResult{ThreadID: req.ThreadID}, &UncertainStartError{Message: "the harness resume could not be confirmed", Err: err}
	}
	a.mu.Lock()
	a.threads[req.ThreadID] = &cliThread{state: ThreadRunning, detail: "running", process: process}
	a.mu.Unlock()
	go a.watch(req.ThreadID, process)
	return ThreadStartResult{ThreadID: req.ThreadID, Started: true, Message: "resumed " + a.harness + " thread " + req.ThreadID}, nil
}

func (a *CLIAdapter) Status(threadID string) (ThreadStatus, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	thread := a.threads[threadID]
	if thread == nil {
		return ThreadStatus{ThreadID: threadID, State: ThreadUnknown}, fmt.Errorf("thread %q is not tracked by this adapter process", threadID)
	}
	var exitCode *int
	if thread.exitCode != nil {
		code := *thread.exitCode
		exitCode = &code
	}
	return ThreadStatus{ThreadID: threadID, State: thread.state, Detail: thread.detail, ExitCode: exitCode}, nil
}

func (a *CLIAdapter) Output(threadID string, maxBytes int64) (ThreadOutput, error) {
	status, err := a.Status(threadID)
	if err != nil {
		return ThreadOutput{}, err
	}
	a.mu.Lock()
	thread := a.threads[threadID]
	output := append([]byte(nil), thread.output...)
	a.mu.Unlock()
	truncated := false
	if maxBytes > 0 && int64(len(output)) > maxBytes {
		output = output[:maxBytes]
		truncated = true
	}
	return ThreadOutput{
		ThreadID: threadID, State: status.State, ExitCode: status.ExitCode,
		Output: string(output), Truncated: truncated,
	}, nil
}

func (a *CLIAdapter) Cancel(threadID string) error {
	capability := a.Capability()
	if !capability.Available {
		return errors.New(capability.UnavailableReason)
	}
	if !capability.SupportsCancel {
		return errors.New("this harness adapter does not support cancellation")
	}
	a.mu.Lock()
	thread := a.threads[threadID]
	if thread == nil {
		a.mu.Unlock()
		return fmt.Errorf("thread %q is not tracked by this adapter process", threadID)
	}
	process := thread.process
	if process == nil || (thread.state != ThreadRunning && thread.state != ThreadStarted) {
		a.mu.Unlock()
		return fmt.Errorf("thread %q is not running", threadID)
	}
	thread.state = ThreadCancelled
	thread.detail = "cancellation requested"
	a.mu.Unlock()
	if err := process.Cancel(); err != nil {
		a.mu.Lock()
		thread.state = ThreadFailed
		thread.detail = "cancel failed: " + err.Error()
		a.mu.Unlock()
		return err
	}
	return nil
}

// OSProcessLauncher executes an explicit argument vector with os/exec and
// never invokes a shell.
type OSProcessLauncher struct{}

func (l *OSProcessLauncher) Launch(spec LaunchSpec) (ProcessHandle, error) {
	if strings.TrimSpace(spec.Executable) == "" {
		return nil, errors.New("launch executable is required")
	}
	command := exec.Command(spec.Executable, spec.Args...)
	if spec.Dir != "" {
		info, err := os.Stat(spec.Dir)
		if err != nil || !info.IsDir() {
			return nil, fmt.Errorf("launch working directory is unavailable: %s", spec.Dir)
		}
		command.Dir = spec.Dir
	}
	if len(spec.Env) > 0 {
		command.Env = append([]string(nil), spec.Env...)
	}
	var output bytes.Buffer
	command.Stdout = &output
	command.Stderr = &output
	if err := command.Start(); err != nil {
		return nil, err
	}
	return &osProcess{command: command, output: &output}, nil
}

type osProcess struct {
	command *exec.Cmd
	output  *bytes.Buffer
	once    sync.Once
	outcome ProcessOutcome
}

func (p *osProcess) Wait() ProcessOutcome {
	p.once.Do(func() {
		err := p.command.Wait()
		p.outcome = ProcessOutcome{Output: append([]byte(nil), p.output.Bytes()...), Err: err}
		if p.command.ProcessState != nil {
			p.outcome.ExitCode = p.command.ProcessState.ExitCode()
		} else if err != nil {
			p.outcome.ExitCode = -1
		}
	})
	return p.outcome
}

func (p *osProcess) Cancel() error {
	if p.command.Process == nil {
		return errors.New("process has not started")
	}
	err := p.command.Process.Kill()
	if errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return err
}
