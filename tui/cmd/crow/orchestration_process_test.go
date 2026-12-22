package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

type orchestrationStatusJSON struct {
	ThreadID   string `json:"threadId"`
	State      string `json:"state"`
	Detail     string `json:"detail"`
	OutputPath string `json:"outputPath"`
	ExitCode   *int   `json:"exitCode"`
}

type orchestrationOutputJSON struct {
	ThreadID   string `json:"threadId"`
	State      string `json:"state"`
	OutputPath string `json:"outputPath"`
	Output     string `json:"output"`
	ExitCode   *int   `json:"exitCode"`
}

type orchestrationProcessFixture struct {
	dir     string
	note    string
	board   string
	log     string
	pidFile string
	env     []string
}

func newOrchestrationProcessFixture(t *testing.T, scriptBody string) orchestrationProcessFixture {
	t.Helper()
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n" + scriptBody
	if err := os.WriteFile(filepath.Join(binDir, "opencode"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(dir, "Plan.md")
	board := filepath.Join(dir, "Board.md")
	if err := os.WriteFile(note, []byte("---\ntitle: Plan\nimplementer:\n  harness: opencode\n  provider: opencode-go\n  model: smoke-model\n---\n# Plan\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(board, []byte("---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Plan]]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "orch.log")
	pidFile := filepath.Join(dir, "orch.pid")
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	env := []string{
		"PATH=" + binDir + ":/usr/bin:/bin",
		"HOME=" + home,
		"CROW_WORKSPACE_PATH=" + filepath.Join(dir, "workspace.json"),
		"CROW_SESSION_ROOT=" + filepath.Join(dir, "sessions"),
		"CROW_TEST_ORCH_LOG=" + logPath,
		"CROW_TEST_ORCH_PID=" + pidFile,
	}
	fixture := orchestrationProcessFixture{dir: dir, note: note, board: board, log: logPath, pidFile: pidFile, env: env}
	t.Cleanup(func() {
		if data, err := os.ReadFile(pidFile); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && pid > 0 {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	return fixture
}

func (f orchestrationProcessFixture) run(t *testing.T, binary string, args ...string) (string, string, error) {
	t.Helper()
	command := exec.Command(binary, args...)
	command.Env = f.env
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()
	return stdout.String(), stderr.String(), err
}

func (f orchestrationProcessFixture) createRun(t *testing.T, binary, id string) {
	t.Helper()
	stdout, stderr, err := f.run(t, binary, "orchestration", "run", "create",
		"--id", id, "--note", f.note, "--board", f.board,
		"--repository", f.dir, "--branch", "feature/process", "--commit", "abcdef1", "--json")
	if err != nil {
		t.Fatalf("create run %s: %v\nstdout=%s\nstderr=%s", id, err, stdout, stderr)
	}
}

func waitOrchestrationStatus(t *testing.T, fixture orchestrationProcessFixture, binary, runID string, want func(orchestrationStatusJSON) bool) orchestrationStatusJSON {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	var last orchestrationStatusJSON
	var lastErr string
	for time.Now().Before(deadline) {
		stdout, stderr, err := fixture.run(t, binary, "orchestration", "run", "status", runID, "implementer", "--json")
		if err == nil {
			if jsonErr := json.Unmarshal([]byte(stdout), &last); jsonErr == nil && want(last) {
				return last
			}
		} else {
			lastErr = err.Error() + " " + stderr
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("orchestration status for %s never matched; last=%+v err=%s", runID, last, lastErr)
	return orchestrationStatusJSON{}
}

func TestOrchestrationCLISeparateProcessResultAndOutput(t *testing.T) {
	fixture := newOrchestrationProcessFixture(t, `echo "FAKE_ORCH_START pid=$$" >> "$CROW_TEST_ORCH_LOG"
echo $$ > "$CROW_TEST_ORCH_PID"
printf 'FAKE_ORCH_OUTPUT_BEGIN\n'
/bin/sleep 0.2
printf 'FAKE_ORCH_DONE\n'
exit 0
`)
	binary := buildCrowBinary(t)
	fixture.createRun(t, binary, "process-complete")
	stdout, stderr, err := fixture.run(t, binary, "orchestration", "run", "start", "process-complete", "implementer",
		"--prompt", "Run separate process test", "--workdir", fixture.dir, "--json")
	if err != nil || !strings.Contains(stdout, `"started": true`) {
		t.Fatalf("start separate process: err=%v stdout=%s stderr=%s", err, stdout, stderr)
	}
	completed := waitOrchestrationStatus(t, fixture, binary, "process-complete", func(status orchestrationStatusJSON) bool {
		return status.State == "completed"
	})
	if completed.ExitCode == nil || *completed.ExitCode != 0 {
		t.Fatalf("completed status = %+v, want exit code 0", completed)
	}
	if completed.OutputPath == "" {
		t.Fatalf("completed status has no output path: %+v", completed)
	}
	if data, err := os.ReadFile(completed.OutputPath); err != nil || !strings.Contains(string(data), "FAKE_ORCH_OUTPUT_BEGIN") || !strings.Contains(string(data), "FAKE_ORCH_DONE") {
		t.Fatalf("captured output file = %q err=%v", data, err)
	}
	stdout, stderr, err = fixture.run(t, binary, "orchestration", "run", "output", "process-complete", "implementer", "--json")
	if err != nil {
		t.Fatalf("output command: err=%v stdout=%s stderr=%s", err, stdout, stderr)
	}
	var output orchestrationOutputJSON
	if err := json.Unmarshal([]byte(stdout), &output); err != nil {
		t.Fatalf("output JSON = %q: %v", stdout, err)
	}
	if output.State != "completed" || !strings.Contains(output.Output, "FAKE_ORCH_OUTPUT_BEGIN") || !strings.Contains(output.Output, "FAKE_ORCH_DONE") {
		t.Fatalf("output payload = %+v", output)
	}
	logData, _ := os.ReadFile(fixture.log)
	if strings.Count(string(logData), "FAKE_ORCH_START") != 1 {
		t.Fatalf("fake harness start count = %q, want 1", logData)
	}
}

func TestOrchestrationCLISeparateProcessRunningCancelIdempotentStart(t *testing.T) {
	fixture := newOrchestrationProcessFixture(t, `echo "FAKE_ORCH_START pid=$$ args=$*" >> "$CROW_TEST_ORCH_LOG"
echo $$ > "$CROW_TEST_ORCH_PID"
printf 'LONG_ORCH_STARTED\n'
/bin/sleep 30
printf 'LONG_ORCH_DONE\n'
`)
	binary := buildCrowBinary(t)
	fixture.createRun(t, binary, "process-long")
	stdout, stderr, err := fixture.run(t, binary, "orchestration", "run", "start", "process-long", "implementer",
		"--prompt", "Run long process", "--workdir", fixture.dir, "--json")
	if err != nil {
		t.Fatalf("start long: err=%v stdout=%s stderr=%s", err, stdout, stderr)
	}
	running := waitOrchestrationStatus(t, fixture, binary, "process-long", func(status orchestrationStatusJSON) bool {
		return status.State == "running"
	})
	if running.ThreadID == "" {
		t.Fatalf("running status missing thread id: %+v", running)
	}
	// Repeated start in a fresh CLI process is idempotent and launches nothing.
	stdout, stderr, err = fixture.run(t, binary, "orchestration", "run", "start", "process-long", "implementer",
		"--prompt", "Duplicate attempt", "--workdir", fixture.dir, "--json")
	if err != nil || !strings.Contains(stdout, `"existing": true`) {
		t.Fatalf("repeat start: err=%v stdout=%s stderr=%s", err, stdout, stderr)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		stdout, _, err = fixture.run(t, binary, "orchestration", "run", "output", "process-long", "implementer", "--json")
		if err == nil && strings.Contains(stdout, "LONG_ORCH_STARTED") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(stdout, "LONG_ORCH_STARTED") {
		t.Fatalf("long process output was not accessible while running: %q", stdout)
	}
	logData, _ := os.ReadFile(fixture.log)
	if strings.Count(string(logData), "FAKE_ORCH_START") != 1 {
		t.Fatalf("repeat start launched duplicate process: %q", logData)
	}

	// Cancel in another CLI process kills the detached harness process.
	stdout, stderr, err = fixture.run(t, binary, "orchestration", "run", "cancel", "process-long", "implementer", "--json")
	if err != nil {
		t.Fatalf("cancel: err=%v stdout=%s stderr=%s", err, stdout, stderr)
	}
	cancelled := waitOrchestrationStatus(t, fixture, binary, "process-long", func(status orchestrationStatusJSON) bool {
		return status.State == "cancelled"
	})
	if cancelled.ThreadID != running.ThreadID {
		t.Fatalf("cancelled thread = %+v, want thread %s", cancelled, running.ThreadID)
	}
	pidData, _ := os.ReadFile(fixture.pidFile)
	pid, _ := strconv.Atoi(strings.TrimSpace(string(pidData)))
	if pid <= 0 {
		t.Fatalf("harness did not record pid: %q", pidData)
	}
	deadline = time.Now().Add(5 * time.Second)
	processGone := false
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err != nil {
			processGone = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !processGone {
		t.Fatalf("cancel left harness process %d alive", pid)
	}
	stdout, _, err = fixture.run(t, binary, "orchestration", "run", "output", "process-long", "implementer", "--json")
	if err != nil || !strings.Contains(stdout, "LONG_ORCH_STARTED") {
		t.Fatalf("partial output after cancel: err=%v stdout=%q", err, stdout)
	}
}

func TestOrchestrationCLISeparateProcessFailedResultAndResume(t *testing.T) {
	fixture := newOrchestrationProcessFixture(t, `echo "FAKE_ORCH_START pid=$$ args=$*" >> "$CROW_TEST_ORCH_LOG"
echo $$ > "$CROW_TEST_ORCH_PID"
COUNT_FILE="${CROW_TEST_ORCH_LOG}.count"
if [ ! -f "$COUNT_FILE" ]; then
  echo first > "$COUNT_FILE"
  printf 'FAIL_OUTPUT\n'
  exit 3
fi
printf 'RESUMED_OUTPUT\n'
exit 0
`)
	binary := buildCrowBinary(t)
	fixture.createRun(t, binary, "process-resume")
	stdout, stderr, err := fixture.run(t, binary, "orchestration", "run", "start", "process-resume", "implementer",
		"--prompt", "Fail first", "--workdir", fixture.dir, "--json")
	if err != nil {
		t.Fatalf("start: err=%v stdout=%s stderr=%s", err, stdout, stderr)
	}
	failed := waitOrchestrationStatus(t, fixture, binary, "process-resume", func(status orchestrationStatusJSON) bool {
		return status.State == "failed"
	})
	if failed.ExitCode == nil || *failed.ExitCode != 3 {
		t.Fatalf("failed status = %+v, want exit code 3", failed)
	}
	stdout, stderr, err = fixture.run(t, binary, "orchestration", "run", "output", "process-resume", "implementer", "--json")
	if err != nil || !strings.Contains(stdout, "FAIL_OUTPUT") {
		t.Fatalf("failed output: err=%v stdout=%q stderr=%q", err, stdout, stderr)
	}
	stdout, stderr, err = fixture.run(t, binary, "orchestration", "run", "resume", "process-resume", "implementer",
		"--prompt", "Resume now", "--workdir", fixture.dir, "--json")
	if err != nil {
		t.Fatalf("resume separate process: err=%v stdout=%s stderr=%s", err, stdout, stderr)
	}
	completed := waitOrchestrationStatus(t, fixture, binary, "process-resume", func(status orchestrationStatusJSON) bool {
		return status.State == "completed"
	})
	if completed.ExitCode == nil || *completed.ExitCode != 0 || completed.ThreadID != failed.ThreadID {
		t.Fatalf("resumed status = %+v failed=%+v", completed, failed)
	}
	stdout, stderr, err = fixture.run(t, binary, "orchestration", "run", "output", "process-resume", "implementer", "--json")
	if err != nil || !strings.Contains(stdout, "RESUMED_OUTPUT") {
		t.Fatalf("resumed output: err=%v stdout=%q stderr=%q", err, stdout, stderr)
	}
	logData, _ := os.ReadFile(fixture.log)
	if strings.Count(string(logData), "FAKE_ORCH_START") != 2 {
		t.Fatalf("resume start count = %q, want 2", logData)
	}
}

func TestOrchestrationCLISeparateConcurrentProcessStartsDoNotDuplicate(t *testing.T) {
	fixture := newOrchestrationProcessFixture(t, `echo "FAKE_ORCH_START pid=$$" >> "$CROW_TEST_ORCH_LOG"
echo $$ > "$CROW_TEST_ORCH_PID"
printf 'RACE_ORCH_STARTED\n'
/bin/sleep 20
`)
	binary := buildCrowBinary(t)
	fixture.createRun(t, binary, "process-race")
	type result struct {
		stdout string
		stderr string
		err    error
	}
	results := make(chan result, 2)
	for range 2 {
		go func() {
			stdout, stderr, err := fixture.run(t, binary, "orchestration", "run", "start", "process-race", "implementer",
				"--prompt", "Concurrent start", "--workdir", fixture.dir, "--json")
			results <- result{stdout: stdout, stderr: stderr, err: err}
		}()
	}
	successes := 0
	for range 2 {
		got := <-results
		if got.err == nil {
			successes++
		}
	}
	if successes == 0 {
		t.Fatalf("both concurrent starts failed")
	}
	waitOrchestrationStatus(t, fixture, binary, "process-race", func(status orchestrationStatusJSON) bool {
		return status.State == "running" || status.State == "completed"
	})
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if logData, _ := os.ReadFile(fixture.log); strings.Contains(string(logData), "FAKE_ORCH_START") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(500 * time.Millisecond)
	logData, _ := os.ReadFile(fixture.log)
	if starts := strings.Count(string(logData), "FAKE_ORCH_START"); starts != 1 {
		t.Fatalf("concurrent separate CLI starts launched %d harness processes, want 1:\n%s", starts, logData)
	}
	_, _, _ = fixture.run(t, binary, "orchestration", "run", "cancel", "process-race", "implementer", "--json")
}
