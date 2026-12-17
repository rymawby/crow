// Package projects resolves a note's front matter project name through the
// machine-local, human-editable project-folder JSON mapping. A missing mapping
// is distinguishable from an invalid folder so Crow prompts only for a missing
// mapping and never silently falls back to another project.
package projects

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"crow/tui/internal/markdown"
)

type MissingError struct{ Project string }

func (e *MissingError) Error() string {
	return fmt.Sprintf("no folder is configured for project %q; enter that project's folder to save the mapping", e.Project)
}

type InvalidError struct {
	Project string
	Folder  string
	Reason  string
}

func (e *InvalidError) Error() string {
	if e.Reason == "" {
		e.Reason = "not an available folder"
	}
	return fmt.Sprintf("the configured folder for project %q (%s) is %s; fix the mapping in project-folders.json", e.Project, e.Folder, e.Reason)
}

// DefaultPath returns the human-editable mapping file beside the terminal
// workspace, overridable with CROW_PROJECT_FOLDERS_PATH.
func DefaultPath(workspacePath string, getenv func(string) string) string {
	if getenv != nil {
		if value := strings.TrimSpace(getenv("CROW_PROJECT_FOLDERS_PATH")); value != "" {
			return expand(value)
		}
	}
	return filepath.Join(filepath.Dir(workspacePath), "project-folders.json")
}

func expand(value string) string {
	if value == "~" || strings.HasPrefix(value, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			value = filepath.Join(home, strings.TrimPrefix(value, "~"))
		}
	}
	if absolute, err := filepath.Abs(value); err == nil {
		return absolute
	}
	return filepath.Clean(value)
}

type document struct {
	Projects map[string]string `json:"projects"`
}

// Load reads either the documented {"projects":{...}} schema or a flat
// string-to-string mapping. Missing files yield an empty map.
func Load(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(string(data)) == "" {
		return map[string]string{}, nil
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(data, &probe); err != nil {
		return nil, fmt.Errorf("project-folders.json is not valid JSON: %w", err)
	}
	if _, ok := probe["projects"]; ok {
		var doc document
		if err := json.Unmarshal(data, &doc); err != nil {
			return nil, fmt.Errorf("project-folders.json projects must map project names to folders: %w", err)
		}
		if doc.Projects == nil {
			doc.Projects = map[string]string{}
		}
		return doc.Projects, nil
	}
	flat := map[string]string{}
	if err := json.Unmarshal(data, &flat); err != nil {
		return nil, fmt.Errorf("project-folders.json must map project names to folders: %w", err)
	}
	return flat, nil
}

// Save writes the documented schema atomically with owner-only permissions.
func Save(path string, mappings map[string]string) error {
	if mappings == nil {
		mappings = map[string]string{}
	}
	// Keep keys deterministic for human editing and diffs.
	keys := make([]string, 0, len(mappings))
	for key := range mappings {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var builder strings.Builder
	builder.WriteString("{\n  \"projects\": {\n")
	for index, key := range keys {
		keyJSON, _ := json.Marshal(key)
		valueJSON, _ := json.Marshal(mappings[key])
		builder.WriteString("    " + string(keyJSON) + ": " + string(valueJSON))
		if index < len(keys)-1 {
			builder.WriteString(",")
		}
		builder.WriteString("\n")
	}
	builder.WriteString("  }\n}\n")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".crow-projects-*.tmp")
	if err != nil {
		return err
	}
	name := temp.Name()
	defer os.Remove(name)
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.WriteString(builder.String()); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// Set adds or updates one project mapping while preserving other entries.
func Set(path, name, folder string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("project name is empty")
	}
	mappings, err := Load(path)
	if err != nil {
		return err
	}
	mappings[name] = expand(folder)
	return Save(path, mappings)
}

// Resolve returns the working folder and project name for noteText. An empty
// project uses the note's own folder. Missing and invalid mappings return
// their distinct errors without choosing another folder.
func Resolve(noteText, notePath, configPath string) (folder, project string, err error) {
	projection := markdown.Parse(noteText, filepath.Base(notePath))
	project = strings.TrimSpace(projection.Project)
	if project == "" {
		absolute, absErr := filepath.Abs(notePath)
		if absErr != nil {
			absolute = filepath.Clean(notePath)
		}
		return filepath.Dir(absolute), "", nil
	}
	mappings, err := Load(configPath)
	if err != nil {
		return "", project, err
	}
	mapped, ok := mappings[project]
	if !ok || strings.TrimSpace(mapped) == "" {
		return "", project, &MissingError{Project: project}
	}
	expanded := expand(mapped)
	info, statErr := os.Stat(expanded)
	if statErr != nil {
		reason := "missing or unavailable"
		if !errors.Is(statErr, os.ErrNotExist) {
			reason = statErr.Error()
		}
		return "", project, &InvalidError{Project: project, Folder: expanded, Reason: reason}
	}
	if !info.IsDir() {
		return "", project, &InvalidError{Project: project, Folder: expanded, Reason: "not a directory"}
	}
	// Confirm the directory is readable; an unreadable configured folder must
	// not look like a usable working folder.
	if _, readErr := os.ReadDir(expanded); readErr != nil {
		return "", project, &InvalidError{Project: project, Folder: expanded, Reason: "not readable: " + readErr.Error()}
	}
	return expanded, project, nil
}
