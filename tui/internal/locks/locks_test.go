package locks

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFixtureProviderReadsExplicitLocksOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "locks.json")
	if err := writeFile(path, `[{"path":"/tmp/note.md","owner":"Fixture agent","updated":"now"}]`); err != nil {
		t.Fatal(err)
	}
	got, err := Fixture{Path: path}.Locks()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Owner != "Fixture agent" {
		t.Errorf("locks = %#v", got)
	}
	empty, err := (Unlocked{}).Locks()
	if err != nil || len(empty) != 0 {
		t.Errorf("unlocked = %#v, %v", empty, err)
	}
}

func TestMatchUsesCanonicalAbsolutePaths(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "note.md")
	locks := []Lock{{Path: target, Owner: "Agent", Updated: "today"}}
	if got := Match(locks, filepath.Join(root, ".", "note.md")); got == nil || got.Owner != "Agent" {
		t.Errorf("match = %#v, want fixture lock", got)
	}
	if got := Match(locks, filepath.Join(root, "other.md")); got != nil {
		t.Errorf("match = %#v, want nil", got)
	}
}

func writeFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o600)
}
