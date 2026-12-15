package vaults

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Exclusions applies Obsidian's exclusion rules to paths inside vaults. It
// reads each vault's .obsidian/app.json userIgnoreFilters list (plain path
// fragments and "/regex/" patterns) and also treats conventional archive
// folders as archived. It is read-only and never changes vault files.
type Exclusions struct {
	roots []exclusionRoot
}

type exclusionRoot struct {
	root  string
	rules exclusionRules
}

type exclusionRules struct {
	plain []string
	regex []*regexp.Regexp
}

// LoadExclusions reads exclusion settings for each distinct vault root.
// Missing, unreadable or malformed app.json files simply contribute no
// configured patterns; the conventional archive-folder rule still applies.
func LoadExclusions(vaultRoots []string) Exclusions {
	var exclusions Exclusions
	seen := map[string]bool{}
	for _, root := range vaultRoots {
		root = strings.TrimSpace(root)
		if root == "" {
			continue
		}
		canonical := normalizedPath(root)
		if seen[canonical] {
			continue
		}
		seen[canonical] = true
		exclusions.roots = append(exclusions.roots, exclusionRoot{
			root:  canonical,
			rules: loadExclusionRules(canonical),
		})
	}
	return exclusions
}

func loadExclusionRules(root string) exclusionRules {
	data, err := os.ReadFile(filepath.Join(root, ".obsidian", "app.json"))
	if err != nil {
		return exclusionRules{}
	}
	var config struct {
		UserIgnoreFilters []string `json:"userIgnoreFilters"`
	}
	if err := json.Unmarshal(data, &config); err != nil {
		return exclusionRules{}
	}
	return compileIgnoreFilters(config.UserIgnoreFilters)
}

func compileIgnoreFilters(filters []string) exclusionRules {
	var rules exclusionRules
	for _, raw := range filters {
		pattern := strings.TrimSpace(raw)
		if pattern == "" {
			continue
		}
		if strings.HasPrefix(pattern, "/") {
			if compiled, ok := compileObsidianRegex(pattern); ok {
				rules.regex = append(rules.regex, compiled)
			}
			continue
		}
		plain := strings.ToLower(strings.ReplaceAll(pattern, "\\", "/"))
		plain = strings.TrimPrefix(plain, "./")
		plain = strings.TrimPrefix(plain, "/")
		if plain == "" {
			continue
		}
		rules.plain = append(rules.plain, plain)
	}
	return rules
}

func compileObsidianRegex(pattern string) (*regexp.Regexp, bool) {
	if len(pattern) < 3 || !strings.HasPrefix(pattern, "/") {
		return nil, false
	}
	// Accept the common /pattern/ form plus optional i/m/s flags.
	offset := strings.LastIndex(pattern[1:], "/")
	if offset < 0 {
		return nil, false
	}
	end := offset + 1
	expression := pattern[1:end]
	if expression == "" {
		return nil, false
	}
	flags := pattern[end+1:]
	var inline strings.Builder
	for _, flag := range flags {
		switch flag {
		case 'i', 'm', 's':
			inline.WriteRune(flag)
		default:
			return nil, false
		}
	}
	if inline.Len() > 0 {
		expression = "(?" + inline.String() + ")" + expression
	}
	compiled, err := regexp.Compile(expression)
	if err != nil {
		return nil, false
	}
	return compiled, true
}

func (rules exclusionRules) excludes(relative string) bool {
	slash := filepath.ToSlash(relative)
	if hasArchiveFolder(slash) {
		return true
	}
	lower := strings.ToLower(slash)
	for _, plain := range rules.plain {
		if strings.Contains(lower, plain) {
			return true
		}
	}
	for _, expression := range rules.regex {
		if expression.MatchString(slash) {
			return true
		}
	}
	return false
}

// hasArchiveFolder checks directory components only: a note named
// Archive.md stays a normal note, while anything inside Archive/, Archived/ or
// Archives/ is treated as archived.
func hasArchiveFolder(path string) bool {
	parts := strings.Split(filepath.ToSlash(path), "/")
	for index := 0; index+1 < len(parts); index++ {
		switch strings.ToLower(strings.TrimSpace(parts[index])) {
		case "archive", "archived", "archives":
			return true
		}
	}
	return false
}

// Excludes reports whether path is archived or matches the Obsidian exclusion
// rules of the vault that contains it. Paths outside configured vaults still
// honor the conventional archive-folder rule.
func (exclusions Exclusions) Excludes(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	candidate := normalizedPath(path)
	matchedRoot := false
	for _, entry := range exclusions.roots {
		if candidate != entry.root && !strings.HasPrefix(candidate, entry.root+string(filepath.Separator)) {
			continue
		}
		relative, err := filepath.Rel(entry.root, candidate)
		if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			continue
		}
		matchedRoot = true
		if entry.rules.excludes(relative) {
			return true
		}
	}
	if matchedRoot {
		return false
	}
	return archiveFolderInAbsolutePath(candidate)
}

func archiveFolderInAbsolutePath(path string) bool {
	return hasArchiveFolder(filepath.ToSlash(path))
}

// normalizedPath resolves existing symlinks, including the nearest existing
// parent of a missing recent-board path, so entries under an archived folder
// still match their vault root.
func normalizedPath(value string) string {
	absolute, err := filepath.Abs(value)
	if err != nil {
		absolute = value
	}
	current := filepath.Clean(absolute)
	var suffix []string
	for {
		if resolved, err := filepath.EvalSymlinks(current); err == nil {
			for index := len(suffix) - 1; index >= 0; index-- {
				resolved = filepath.Join(resolved, suffix[index])
			}
			return filepath.Clean(resolved)
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		suffix = append(suffix, filepath.Base(current))
		current = parent
	}
	return filepath.Clean(absolute)
}
