package projects

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestResolveUsesExistingMappingWithoutPromptAndFallsBackToNoteFolder(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "project-folders.json")
	folder := filepath.Join(dir, "PopScreen")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Set(config, "PopScreen", folder); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(dir, "note.md")
	got, project, err := Resolve("---\nproject: PopScreen\n---\n# Card\n", note, config)
	if err != nil || got != folder || project != "PopScreen" {
		t.Fatalf("Resolve = %q, %q, %v", got, project, err)
	}
	noProject, project, err := Resolve("# Card\n", note, config)
	if err != nil || noProject != dir || project != "" {
		t.Fatalf("no project Resolve = %q, %q, %v", noProject, project, err)
	}
}

func TestResolveDistinguishesMissingAndInvalidMappings(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "project-folders.json")
	note := filepath.Join(dir, "note.md")
	_, project, err := Resolve("---\nproject: Missing\n---\n# Card\n", note, config)
	var missing *MissingError
	if !errors.As(err, &missing) || missing.Project != "Missing" || project != "Missing" {
		t.Fatalf("missing error = %v, project=%q", err, project)
	}
	if err := Set(config, "Broken", filepath.Join(dir, "gone")); err != nil {
		t.Fatal(err)
	}
	_, _, err = Resolve("---\nproject: Broken\n---\n# Card\n", note, config)
	var invalid *InvalidError
	if !errors.As(err, &invalid) || invalid.Project != "Broken" {
		t.Fatalf("invalid error = %v", err)
	}
}

func TestConfigIsHumanEditableJSONAndPreservesOtherEntries(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "project-folders.json")
	if err := os.WriteFile(config, []byte(`{"Other":"/tmp/other"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Set(config, "New", "/tmp/new"); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(config)
	if err != nil {
		t.Fatal(err)
	}
	if loaded["Other"] != "/tmp/other" || loaded["New"] != "/tmp/new" {
		t.Fatalf("loaded = %#v", loaded)
	}
	data, _ := os.ReadFile(config)
	if !contains(string(data), `"projects"`) {
		t.Fatalf("saved config is not documented schema: %s", data)
	}
}

func contains(haystack, needle string) bool {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}
