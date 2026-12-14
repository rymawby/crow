package handoff

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type ThreadStart struct {
	ThreadID  string
	ProjectID string
	RunID     string
}

type ThreadSnapshot struct {
	ThreadID                   string
	ProjectID                  string
	Title                      string
	Status                     string
	Link                       string
	Provider                   string
	Model                      string
	ActiveRunID                string
	PendingRequestCount        int
	PendingBackgroundTaskCount int
	Settled                    bool
}

func (s ThreadSnapshot) IsTerminal() bool {
	if s.ActiveRunID != "" || s.PendingRequestCount > 0 || s.PendingBackgroundTaskCount > 0 {
		return false
	}
	switch s.Status {
	case "idle", "completed", "interrupted", "failed", "cancelled", "rolled_back":
		return true
	default:
		return false
	}
}

func (s ThreadSnapshot) Succeeded() bool { return s.Status == "completed" }

func (s ThreadSnapshot) IsWaiting() bool {
	return s.Status == "waiting" || s.PendingRequestCount > 0
}

type ProcessResult struct {
	Status   int
	Output   []byte
	Error    []byte
	TimedOut bool
}

func (r ProcessResult) ErrorText() string { return strings.TrimSpace(string(r.Error)) }

// Runner is the only process boundary for the T3 CLI. Tests inject a fake
// runner; production uses OSRunner.
type Runner interface {
	Run(executable string, arguments []string, stdin []byte, timeout time.Duration) ProcessResult
}

type OSRunner struct{}

func (OSRunner) Run(executable string, arguments []string, stdin []byte, timeout time.Duration) ProcessResult {
	ctx := context.Background()
	cancel := func() {}
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
	}
	defer cancel()
	command := exec.CommandContext(ctx, executable, arguments...)
	if stdin != nil {
		command.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()
	result := ProcessResult{Status: 0, Output: stdout.Bytes(), Error: stderr.Bytes()}
	if ctx.Err() == context.DeadlineExceeded {
		result.Status = -1
		result.TimedOut = true
		return result
	}
	if err == nil {
		return result
	}
	result.Status = -1
	if exitError, ok := err.(*exec.ExitError); ok {
		result.Status = exitError.ExitCode()
	}
	if result.ErrorText() == "" {
		result.Error = []byte(err.Error())
	}
	return result
}

type CLIErrorKind string

const (
	CLIErrExecutableNotFound CLIErrorKind = "executable-not-found"
	CLIErrLaunchFailed       CLIErrorKind = "launch-failed"
	CLIErrRejected           CLIErrorKind = "rejected"
	CLIErrMalformed          CLIErrorKind = "malformed"
	CLIErrTimedOut           CLIErrorKind = "timed-out"
)

type CLIError struct {
	Kind   CLIErrorKind
	Reason string
}

func (e *CLIError) Error() string {
	switch e.Kind {
	case CLIErrExecutableNotFound:
		return InstallationGuidance
	case CLIErrLaunchFailed:
		return "T3 CLI could not start: " + e.Reason
	case CLIErrRejected:
		return "T3 rejected the handoff: " + e.Reason
	case CLIErrMalformed:
		return "T3 CLI returned unreadable output: " + e.Reason
	case CLIErrTimedOut:
		return "T3 CLI did not respond in time."
	default:
		return e.Reason
	}
}

type CLI struct {
	Executable string
	Runner     Runner
	Timeout    time.Duration
}

func (c *CLI) timeout() time.Duration {
	if c == nil || c.Timeout <= 0 {
		return 30 * time.Second
	}
	return c.Timeout
}

func (c *CLI) runner() Runner {
	if c == nil || c.Runner == nil {
		return OSRunner{}
	}
	return c.Runner
}

func DiscoverExecutable(getenv func(string) string, isExecutable func(string) bool) string {
	home := ""
	if getenv != nil {
		home = getenv("HOME")
	}
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	var candidates []string
	if getenv != nil {
		if explicit := strings.TrimSpace(getenv("CROW_T3_CLI_PATH")); explicit != "" {
			candidates = append(candidates, explicit)
		}
	}
	candidates = append(candidates,
		filepath.Join(home, ".t3", "bin", "t3"),
		"/opt/homebrew/bin/t3",
		"/usr/local/bin/t3",
	)
	for _, candidate := range candidates {
		if candidate != "" && isExecutable != nil && isExecutable(candidate) {
			return candidate
		}
	}
	return ""
}

func StartArguments(project, message, title, provider, model string) []string {
	args := []string{"thread", "start", "--json", "--title", title}
	if provider != "" && model != "" {
		args = append(args, "--provider", provider, "--model", model)
	}
	args = append(args, project, "-")
	return args
}

func ShowArguments(threadID string) []string {
	return []string{"thread", "show", "--json", "--messages", "0", threadID}
}

func ParseStart(data []byte) (ThreadStart, error) {
	var object map[string]any
	if err := json.Unmarshal(data, &object); err != nil {
		return ThreadStart{}, &CLIError{Kind: CLIErrMalformed, Reason: err.Error()}
	}
	threadID, _ := object["threadId"].(string)
	if strings.TrimSpace(threadID) == "" {
		return ThreadStart{}, &CLIError{Kind: CLIErrMalformed, Reason: "missing threadId"}
	}
	projectID, _ := object["projectId"].(string)
	runID, _ := object["runId"].(string)
	return ThreadStart{ThreadID: threadID, ProjectID: projectID, RunID: runID}, nil
}

func ParseShow(data []byte) (ThreadSnapshot, error) {
	var object map[string]any
	if err := json.Unmarshal(data, &object); err != nil {
		return ThreadSnapshot{}, &CLIError{Kind: CLIErrMalformed, Reason: err.Error()}
	}
	thread, ok := object["thread"].(map[string]any)
	if !ok {
		return ThreadSnapshot{}, &CLIError{Kind: CLIErrMalformed, Reason: "missing thread state"}
	}
	threadID, _ := thread["threadId"].(string)
	status, _ := thread["status"].(string)
	if threadID == "" || status == "" {
		return ThreadSnapshot{}, &CLIError{Kind: CLIErrMalformed, Reason: "missing thread state"}
	}
	snapshot := ThreadSnapshot{
		ThreadID:                   threadID,
		ProjectID:                  stringValue(thread["projectId"]),
		Title:                      stringValue(thread["title"]),
		Status:                     status,
		Link:                       stringValue(thread["link"]),
		Provider:                   stringValue(thread["providerInstanceId"]),
		Model:                      stringValue(thread["model"]),
		ActiveRunID:                stringValue(thread["activeRunId"]),
		PendingRequestCount:        intValue(thread["pendingRequestCount"]),
		PendingBackgroundTaskCount: lenValue(thread["pendingBackgroundTasks"]),
		Settled:                    boolValue(thread["settled"]),
	}
	return snapshot, nil
}

func (c *CLI) Start(project, message, title, provider, model string) (ThreadStart, error) {
	if c == nil || strings.TrimSpace(c.Executable) == "" {
		return ThreadStart{}, &CLIError{Kind: CLIErrExecutableNotFound}
	}
	result := c.runner().Run(c.Executable, StartArguments(project, message, title, provider, model), []byte(message), c.timeout())
	if result.TimedOut {
		return ThreadStart{}, &CLIError{Kind: CLIErrTimedOut}
	}
	if result.Status != 0 {
		reason := result.ErrorText()
		if reason == "" {
			reason = fmt.Sprintf("exit status %d", result.Status)
		}
		return ThreadStart{}, &CLIError{Kind: CLIErrRejected, Reason: reason}
	}
	return ParseStart(result.Output)
}

func (c *CLI) Show(threadID string) (ThreadSnapshot, error) {
	if c == nil || strings.TrimSpace(c.Executable) == "" {
		return ThreadSnapshot{}, &CLIError{Kind: CLIErrExecutableNotFound}
	}
	result := c.runner().Run(c.Executable, ShowArguments(threadID), nil, c.timeout())
	if result.TimedOut {
		return ThreadSnapshot{}, &CLIError{Kind: CLIErrTimedOut}
	}
	if result.Status != 0 {
		reason := result.ErrorText()
		if reason == "" {
			reason = fmt.Sprintf("exit status %d", result.Status)
		}
		return ThreadSnapshot{}, &CLIError{Kind: CLIErrRejected, Reason: reason}
	}
	return ParseShow(result.Output)
}

func stringValue(value any) string {
	text, _ := value.(string)
	return text
}

func boolValue(value any) bool {
	flag, _ := value.(bool)
	return flag
}

func intValue(value any) int {
	switch typed := value.(type) {
	case float64:
		return int(typed)
	case int:
		return typed
	default:
		return 0
	}
}

func lenValue(value any) int {
	if values, ok := value.([]any); ok {
		return len(values)
	}
	return 0
}
