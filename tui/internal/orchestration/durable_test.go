package orchestration

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDurableAdapterStartTimeoutIsUncertainAndRefusesDuplicateThread(t *testing.T) {
	truePath, err := exec.LookPath("true")
	if err != nil {
		t.Skip("true executable is unavailable")
	}
	dir := t.TempDir()
	adapters, err := NewDurableAdapters(DurableOptions{
		StateDir:         filepath.Join(dir, "adapters"),
		ExecutableExists: func(string) bool { return true },
		GenerateID:       func() string { return "fixed-nonce" },
		WorkerCommand: func(_, _ string) (string, []string) {
			// This process exits without updating thread state, simulating a
			// worker that never confirms the harness launch.
			return truePath, nil
		},
		StartTimeout: 120 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	adapter := adapters["opencode"]
	req := ThreadRequest{
		ThreadID: "ses_timeout", Identity: Identity{Harness: "opencode", Provider: "opencode-go", Model: "m"},
		WorkingDir: dir, Prompt: "Run",
	}
	_, err = adapter.Start(req)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "uncertain") {
		t.Fatalf("timeout start error = %v", err)
	}
	var uncertain *UncertainStartError
	if !errors.As(err, &uncertain) {
		t.Fatalf("timeout error type = %T, want *UncertainStartError", err)
	}
	status, err := adapter.Status(req.ThreadID)
	if err != nil || status.State != ThreadUncertain {
		t.Fatalf("timeout status = %+v err=%v, want uncertain", status, err)
	}
	if _, err := adapter.Start(req); err == nil || !strings.Contains(strings.ToLower(err.Error()), "already exists") {
		t.Fatalf("duplicate timeout start error = %v, want existing-thread refusal", err)
	}
}

func TestDurableAdapterWorkerSpawnFailureIsRecordedAsFailed(t *testing.T) {
	dir := t.TempDir()
	adapters, err := NewDurableAdapters(DurableOptions{
		StateDir:         filepath.Join(dir, "adapters"),
		ExecutableExists: func(string) bool { return true },
		GenerateID:       func() string { return "spawn-fail" },
		WorkerCommand: func(_, _ string) (string, []string) {
			return filepath.Join(dir, "missing-worker"), nil
		},
		StartTimeout: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	adapter := adapters["pi"]
	req := ThreadRequest{
		ThreadID: "pi-spawn-fail", Identity: Identity{Harness: "pi", Provider: "openai-codex", Model: "m"},
		WorkingDir: dir, Prompt: "Run",
	}
	if _, err := adapter.Start(req); err == nil || !strings.Contains(strings.ToLower(err.Error()), "worker could not start") {
		t.Fatalf("spawn failure error = %v", err)
	}
	status, err := adapter.Status(req.ThreadID)
	if err != nil || status.State != ThreadFailed {
		t.Fatalf("spawn failure status = %+v err=%v, want failed", status, err)
	}
}
