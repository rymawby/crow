package vaults

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadExclusionsHonorsObsidianFiltersAndArchiveFolders(t *testing.T) {
	root := filepath.Join(t.TempDir(), "vault")
	if err := os.MkdirAll(filepath.Join(root, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	config := `{"userIgnoreFilters":["Templates/","/^Daily \\d{4}/","/secret/i","/[/"]}`
	if err := os.WriteFile(filepath.Join(root, ".obsidian", "app.json"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	exclusions := LoadExclusions([]string{root})

	for _, path := range []string{
		filepath.Join(root, "Templates", "Board.md"),
		filepath.Join(root, "Projects", "Templates", "Deep.md"),
		filepath.Join(root, "Daily 2026.md"),
		filepath.Join(root, "SECRET.md"),
		filepath.Join(root, "Archived", "Old Board.md"),
		filepath.Join(root, "Projects", "archive", "Deep Board.md"),
		filepath.Join(root, "ARCHIVES", "Older.md"),
	} {
		if !exclusions.Excludes(path) {
			t.Errorf("path %s was not excluded", path)
		}
	}
	for _, path := range []string{
		filepath.Join(root, "Active Board.md"),
		filepath.Join(root, "Archive.md"),
		filepath.Join(root, "Projects", "Daily notes.md"),
	} {
		if exclusions.Excludes(path) {
			t.Errorf("path %s was excluded", path)
		}
	}

	// A missing recent-board path inside an archived folder still matches.
	missing := filepath.Join(root, "Archived", "Missing.md")
	if !exclusions.Excludes(missing) {
		t.Error("missing archived path was not excluded")
	}
	// Paths outside a vault still follow the conventional archive folder.
	outside := filepath.Join(t.TempDir(), "Archived", "Loose.md")
	if !exclusions.Excludes(outside) {
		t.Error("archived path outside a configured vault was not excluded")
	}
}

func TestLoadExclusionsToleratesMissingOrMalformedConfig(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".obsidian", "app.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	exclusions := LoadExclusions([]string{root, "", root})
	if exclusions.Excludes(filepath.Join(root, "Active.md")) {
		t.Error("malformed app.json excluded an active note")
	}
	if !exclusions.Excludes(filepath.Join(root, "Archive", "Old.md")) {
		t.Error("archive folder rule stopped working after malformed app.json")
	}
}
