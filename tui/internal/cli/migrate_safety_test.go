package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestNativeMigrationForceCannotOverwriteNativeOrUnrecognizedFiles(t *testing.T) {
	dir := t.TempDir()
	env := testEnv(dir)
	source := filepath.Join(dir, "native-copy.json")
	native := []byte(`{"files":[],"filters":[],"activeView":"All work"}`)
	if err := os.WriteFile(source, native, 0o600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "unrelated.md")
	if err := os.WriteFile(other, []byte("# Keep this file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, destination := range []string{source, other} {
		before, err := os.ReadFile(destination)
		if err != nil {
			t.Fatal(err)
		}
		code, _, _ := run(t, env, "migrate-native", source, "--output", destination, "--force")
		after, err := os.ReadFile(destination)
		if err != nil {
			t.Fatal(err)
		}
		if code == 0 || string(after) != string(before) {
			t.Errorf("--force replaced a non-terminal file: %s", destination)
		}
		if destination == source && string(after) != string(native) {
			// Restore only the disposable source so the next case tests an
			// unrelated destination with a valid native source.
			if err := os.WriteFile(source, native, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestInboxCLIRejectsUnmarkedAndLockedBoardTargets(t *testing.T) {
	dir := t.TempDir()
	env := testEnv(dir)
	locked := filepath.Join(dir, "locked.md")
	unmarked := filepath.Join(dir, "unmarked.md")
	lockFixture := filepath.Join(dir, "locks.json")
	lockData, err := json.Marshal([]map[string]string{{"path": locked, "owner": "fixture owner"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lockFixture, lockData, 0o600); err != nil {
		t.Fatal(err)
	}
	previous := env.Getenv
	env.Getenv = func(key string) string {
		if key == "CROW_LOCK_FIXTURE" {
			return lockFixture
		}
		return previous(key)
	}
	code, out, errOut := run(t, env, "capture", "--title", "Keep in Inbox", "--json")
	var item struct{ ID string }
	if code != 0 || json.Unmarshal([]byte(out), &item) != nil || item.ID == "" {
		t.Fatalf("capture failed: %q %q", out, errOut)
	}
	for path, original := range map[string]string{
		locked:   "---\nkanban-plugin: board\n---\n\n## Queue\n",
		unmarked: "## Heading in an ordinary note\n",
	} {
		if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
			t.Fatal(err)
		}
		code, _, _ := run(t, env, "inbox", "file", item.ID, "--board", path, "--column", "1")
		bytes, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if code == 0 || string(bytes) != original {
			t.Fatalf("filing modified an ineligible destination: %s", path)
		}
	}
}
