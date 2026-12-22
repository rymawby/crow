package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunDispatchesHeadlessCaptureWithoutStartingTheUI(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CROW_WORKSPACE_PATH", filepath.Join(dir, "workspace.json"))
	t.Setenv("CROW_CAPTURE_STAGING", filepath.Join(dir, "staging"))
	t.Setenv("CROW_CAPTURE_ATTACHMENTS", filepath.Join(dir, "attachments"))
	var stdout, stderr bytes.Buffer
	code := run([]string{"capture", "--title", "Headless", "--json"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `"created": true`) {
		t.Errorf("stdout = %s", stdout.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "workspace.json")); err != nil {
		t.Fatalf("workspace was not written: %v", err)
	}
}

func TestRunShowsUsageAndVersionWithoutLaunching(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--version"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "crow terminal") {
		t.Errorf("version code/out = %d/%q", code, stdout.String())
	}
	stdout.Reset()
	if code := run([]string{"--help"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "capture-url") {
		t.Errorf("help code/out = %d/%q", code, stdout.String())
	}
	help := stdout.String()
	for _, want := range []string{"card create|status|move|body|complete|roles", "orchestration", "CROW_ROLES_PATH", "live agent session"} {
		if !strings.Contains(help, want) {
			t.Errorf("usage missing %q:\n%s", want, help)
		}
	}
}

func TestRunDispatchesOrchestrationWithoutStartingTheUI(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CROW_WORKSPACE_PATH", filepath.Join(dir, "workspace.json"))
	t.Setenv("CROW_SESSION_ROOT", filepath.Join(dir, "sessions"))
	note := filepath.Join(dir, "Plan.md")
	board := filepath.Join(dir, "Board.md")
	if err := os.WriteFile(note, []byte("# Plan\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(board, []byte("---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Plan]]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{"orchestration", "run", "create", "--id", "main-dispatch", "--note", note, "--board", board, "--json"}, &stdout, &stderr)
	if code != 0 || !strings.Contains(stdout.String(), `"id": "main-dispatch"`) {
		t.Fatalf("orchestration dispatch code/out/err = %d/%q/%q", code, stdout.String(), stderr.String())
	}
}

func TestRunDispatchesHeadlessAutomationAndSettingsWithoutStartingTheUI(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CROW_WORKSPACE_PATH", filepath.Join(dir, "workspace.json"))
	t.Setenv("CROW_AUTOMATION_FOLDER", filepath.Join(dir, "automation"))
	var stdout, stderr bytes.Buffer
	if code := run([]string{"automation", "status"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "Automation") {
		t.Fatalf("status code/out/err = %d/%q/%q", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	if code := run([]string{"settings", "show"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "automationFolder") {
		t.Fatalf("settings code/out/err = %d/%q/%q", code, stdout.String(), stderr.String())
	}
}
