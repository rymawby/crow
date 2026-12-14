package automation

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOSScriptExecutorResolvesFolderRelativeScriptWithoutInterpreter(t *testing.T) {
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "fixture.sh"), []byte("#!/bin/sh\ncat\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	payload := []byte("{\"title\":\"folder relative\"}\n")
	result := (OSScriptExecutor{}).Run(ScriptRequest{
		ScriptPath: "fixture.sh", EventJSON: payload, WorkingDirectory: folder,
	})
	if !result.Succeeded() || result.Output != string(payload) {
		t.Fatalf("folder-relative fixture result = %+v", result)
	}
}

func TestOSScriptExecutorPassesOnlyStructuredStdinToFixture(t *testing.T) {
	folder := t.TempDir()
	script := filepath.Join(folder, "fixture script")
	if err := os.WriteFile(script, []byte("test \"$#\" -eq 0 || exit 12\ncat\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	payload := []byte("{\"title\":\"fixture $(not a command)\"}\n")
	result := (OSScriptExecutor{}).Run(ScriptRequest{
		ScriptPath: script, Interpreter: "/bin/sh", EventJSON: payload, WorkingDirectory: folder,
	})
	if !result.Succeeded() || result.Output != string(payload) {
		t.Fatalf("fixture script result = %+v", result)
	}
}

func TestOSScriptExecutorRefusesBytesChangedAfterReview(t *testing.T) {
	folder := t.TempDir()
	marker := filepath.Join(folder, "ran.txt")
	script := filepath.Join(folder, "fixture.sh")
	reviewed := "#!/bin/sh\nprintf reviewed > \"" + marker + "\"\n"
	if err := os.WriteFile(script, []byte(reviewed), 0o700); err != nil {
		t.Fatal(err)
	}
	reviewedRevision := Revision(reviewed)

	changed := "#!/bin/sh\nprintf changed > \"" + marker + "\"\n"
	if err := os.WriteFile(script, []byte(changed), 0o700); err != nil {
		t.Fatal(err)
	}
	result := (OSScriptExecutor{}).Run(ScriptRequest{
		ScriptPath: script, EventJSON: []byte("{}\n"), WorkingDirectory: folder,
		ReviewedRevision: reviewedRevision,
	})
	if !result.Skipped || result.Succeeded() {
		t.Fatalf("changed script result = %+v, want a skipped launch", result)
	}
	if !strings.Contains(result.Message, "changed after acknowledgment") {
		t.Fatalf("skipped message = %q", result.Message)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the changed script bytes were launched")
	}
}

func TestOSScriptExecutorRunsBytesThatMatchTheReviewedRevision(t *testing.T) {
	folder := t.TempDir()
	marker := filepath.Join(folder, "ran.txt")
	script := filepath.Join(folder, "fixture.sh")
	reviewed := "#!/bin/sh\nprintf reviewed > \"" + marker + "\"\n"
	if err := os.WriteFile(script, []byte(reviewed), 0o700); err != nil {
		t.Fatal(err)
	}
	result := (OSScriptExecutor{}).Run(ScriptRequest{
		ScriptPath: script, EventJSON: []byte("{}\n"), WorkingDirectory: folder,
		ReviewedRevision: Revision(reviewed),
	})
	if result.Skipped || !result.Succeeded() {
		t.Fatalf("reviewed script result = %+v", result)
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "reviewed" {
		t.Fatalf("marker = %q error = %v", data, err)
	}
}
