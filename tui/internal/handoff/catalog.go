// Package handoff owns the portable manual T3 Code handoff contract: the
// project catalog, explicit Start versus draft choices, the supported CLI
// boundary, manual run tracking, safe attachment after board edits and the
// non-submitting draft link. It launches nothing by itself except through an
// injected runner or launcher.
package handoff

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Project is one user-configured T3 Code project. A path or a real T3 project
// id enables `t3 thread start`; an owner/name repository enables draft links.
type Project struct {
	ID         string
	Title      string
	Repository string
	Path       string
	Provider   string
	Model      string
	// CLITarget is true only when the catalog supplied a real T3 project id or
	// path. A synthesized local identity alone cannot target the CLI.
	CLITarget bool
}

func (p Project) CanStartWithCLI() bool {
	if strings.TrimSpace(p.Path) != "" {
		return true
	}
	return p.CLITarget && strings.TrimSpace(p.ID) != ""
}

func (p Project) CanPrepareDraft() bool {
	return ValidRepository(p.Repository)
}

type catalogEntry struct {
	ID         *string `json:"id"`
	Title      string  `json:"title"`
	Repository *string `json:"repository"`
	Path       *string `json:"path"`
	Provider   *string `json:"provider"`
	Model      *string `json:"model"`
}

func DecodeCatalog(data []byte) ([]Project, error) {
	var entries []catalogEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, err
	}
	projects := make([]Project, 0, len(entries))
	for index, entry := range entries {
		project := Project{Title: entry.Title}
		explicitID := entry.ID != nil && strings.TrimSpace(*entry.ID) != ""
		if explicitID {
			project.ID = strings.TrimSpace(*entry.ID)
		} else {
			project.ID = fmt.Sprintf("project-%d", index)
		}
		if entry.Repository != nil {
			project.Repository = strings.TrimSpace(*entry.Repository)
		}
		if entry.Path != nil {
			project.Path = strings.TrimSpace(*entry.Path)
		}
		if entry.Provider != nil {
			project.Provider = strings.TrimSpace(*entry.Provider)
		}
		if entry.Model != nil {
			project.Model = strings.TrimSpace(*entry.Model)
		}
		project.CLITarget = project.Path != "" || explicitID
		projects = append(projects, project)
	}
	return projects, nil
}

// LoadCatalog treats missing or malformed files as an empty catalog so the UI
// can show actionable configuration guidance instead of hiding the entry.
func LoadCatalog(path, inlineJSON string) []Project {
	if strings.TrimSpace(inlineJSON) != "" {
		if projects, err := DecodeCatalog([]byte(inlineJSON)); err == nil {
			return projects
		}
	}
	if strings.TrimSpace(path) == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	projects, err := DecodeCatalog(data)
	if err != nil {
		return nil
	}
	return projects
}

func DefaultCatalogPath(getenv func(string) string, goos, home string) string {
	if getenv != nil {
		if value := strings.TrimSpace(getenv("CROW_T3_PROJECTS_PATH")); value != "" {
			return value
		}
	}
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if goos == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "Crow", "t3-projects.json")
	}
	if goos == "linux" && getenv != nil {
		if config := strings.TrimSpace(getenv("XDG_CONFIG_HOME")); config != "" {
			return filepath.Join(config, "crow", "t3-projects.json")
		}
	}
	return filepath.Join(home, ".config", "crow", "t3-projects.json")
}

func ConfigurationGuidance(path string) string {
	if strings.TrimSpace(path) == "" {
		path = "the Crow T3 projects file"
	}
	return "Configure T3 Code projects in " + path + ". The file is a JSON array; each entry needs a title plus a path or T3 project id to start and track, and an owner/name repository to prepare a draft. Set CROW_T3_PROJECTS_PATH to use a different file."
}

const InstallationGuidance = "The T3 Code CLI was not found. Install or open T3 Code, or set CROW_T3_CLI_PATH to the t3 executable (default ~/.t3/bin/t3)."
