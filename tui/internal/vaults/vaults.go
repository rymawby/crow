package vaults

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type Status int

const (
	Found Status = iota
	Missing
	Ambiguous
)

func (s Status) String() string {
	switch s {
	case Found:
		return "found"
	case Ambiguous:
		return "ambiguous"
	default:
		return "missing"
	}
}

type Resolution struct {
	Status Status
	Path   string
	Index  int
}

type Reference struct {
	Target   string
	Fragment string
	Label    string
	Embedded bool
}

var referencePattern = regexp.MustCompile(`(!)?\[\[([^\]\n]+)\]\]`)

// ParseReferences recognizes Obsidian wiki links and embeds, including
// aliases and heading/block fragments.
func ParseReferences(text string) []Reference {
	matches := referencePattern.FindAllStringSubmatch(text, -1)
	if matches == nil {
		return nil
	}
	refs := make([]Reference, 0, len(matches))
	for _, match := range matches {
		body := match[2]
		pieces := strings.SplitN(body, "|", 2)
		address := strings.SplitN(pieces[0], "#", 2)
		target := address[0]
		fragment := ""
		if len(address) > 1 {
			fragment = address[1]
		}
		label := target
		if len(pieces) > 1 {
			label = pieces[1]
		} else if target == "" && fragment != "" {
			label = fragment
		}
		refs = append(refs, Reference{
			Target:   target,
			Fragment: fragment,
			Label:    label,
			Embedded: match[1] == "!",
		})
	}
	return refs
}

// IndexFiles lists Markdown paths under root, skipping hidden directories and
// symbolic links. It never reads note contents.
func IndexFiles(root string) ([]string, error) {
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
		absolute = resolved
	}
	var result []string
	if err := walk(absolute, func(path string) { result = append(result, path) }); err != nil {
		return nil, err
	}
	sort.Slice(result, func(i, j int) bool {
		return strings.ToLower(filepath.ToSlash(result[i])) < strings.ToLower(filepath.ToSlash(result[j]))
	})
	return result, nil
}

type Index struct {
	candidates []string
	canons     []string
	roots      []string
	names      map[string][]int
	suffixes   map[string][]int
}

func NewIndex(candidates, roots []string) *Index {
	index := &Index{
		candidates: append([]string(nil), candidates...),
		names:      map[string][]int{},
		suffixes:   map[string][]int{},
	}
	for _, candidate := range candidates {
		index.canons = append(index.canons, canonicalPath(candidate))
	}
	for _, root := range roots {
		index.roots = append(index.roots, canonicalPath(root))
	}
	for i, canonical := range index.canons {
		path := stripExtension(filepath.ToSlash(canonical))
		index.names[strings.ToLower(filepath.Base(path))] = append(index.names[strings.ToLower(filepath.Base(path))], i)
		parts := strings.Split(path, "/")
		for start := range parts {
			suffix := strings.ToLower(strings.Join(parts[start:], "/"))
			index.suffixes[suffix] = append(index.suffixes[suffix], i)
		}
	}
	return index
}

func (i *Index) Resolve(reference Reference, current string) Resolution {
	currentCanonical := canonicalPath(current)
	if reference.Target == "" {
		for index, candidate := range i.canons {
			if candidate == currentCanonical {
				return Resolution{Status: Found, Path: i.candidates[index], Index: index}
			}
		}
		return Resolution{Status: Missing, Index: -1}
	}
	matches := i.matches(reference)
	root := i.originRoot(currentCanonical)
	if root != "" {
		local := i.withinRoot(matches, root)
		if len(local) == 1 {
			return Resolution{Status: Found, Path: i.candidates[local[0]], Index: local[0]}
		}
		if len(local) > 1 {
			return Resolution{Status: Ambiguous, Index: -1}
		}
	}
	switch len(matches) {
	case 1:
		return Resolution{Status: Found, Path: i.candidates[matches[0]], Index: matches[0]}
	case 0:
		return Resolution{Status: Missing, Index: -1}
	default:
		return Resolution{Status: Ambiguous, Index: -1}
	}
}

// Candidates lists the authorized notes that remain after origin-vault
// precedence when a reference cannot be resolved to one file. The order is
// stable: full path, case-insensitively, with the original path as a tiebreak.
// It returns nil unless the reference is ambiguous.
func (i *Index) Candidates(reference Reference, current string) []string {
	if reference.Target == "" {
		return nil
	}
	matches := i.matches(reference)
	if root := i.originRoot(canonicalPath(current)); root != "" {
		local := i.withinRoot(matches, root)
		if len(local) == 1 {
			return nil
		}
		if len(local) > 1 {
			matches = local
		}
	}
	if len(matches) < 2 {
		return nil
	}
	paths := make([]string, 0, len(matches))
	for _, index := range matches {
		paths = append(paths, i.candidates[index])
	}
	sort.Slice(paths, func(left, right int) bool {
		first := strings.ToLower(filepath.ToSlash(paths[left]))
		second := strings.ToLower(filepath.ToSlash(paths[right]))
		if first == second {
			return paths[left] < paths[right]
		}
		return first < second
	})
	return paths
}

func (i *Index) matches(reference Reference) []int {
	target := reference.Target
	if decoded, err := url.PathUnescape(target); err == nil {
		target = decoded
	}
	normalized := strings.Trim(strings.ToLower(stripExtension(target)), "/")
	if strings.Contains(normalized, "/") {
		return i.suffixes[normalized]
	}
	return i.names[normalized]
}

func (i *Index) originRoot(currentCanonical string) string {
	root := ""
	for _, candidate := range i.roots {
		if strings.HasPrefix(currentCanonical, candidate+"/") && len(candidate) > len(root) {
			root = candidate
		}
	}
	return root
}

func (i *Index) withinRoot(matches []int, root string) []int {
	var local []int
	for _, index := range matches {
		if strings.HasPrefix(i.canons[index], root+"/") {
			local = append(local, index)
		}
	}
	return local
}

// FragmentLine locates a heading or ^block anchor in authorized Markdown. It
// returns a zero-based source line so navigation can reveal the exact target.
func FragmentLine(fragment, markdown string) (int, bool) {
	normalized := strings.ReplaceAll(markdown, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	lines := strings.Split(normalized, "\n")
	if fragment == "" {
		return 0, true
	}
	if strings.HasPrefix(fragment, "^") {
		marker := " " + fragment
		for index, line := range lines {
			if strings.HasSuffix(strings.TrimSpace(line), marker) {
				return index, true
			}
		}
		return 0, false
	}
	for index, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "#") {
			continue
		}
		title := strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
		if strings.EqualFold(title, fragment) {
			return index, true
		}
	}
	return 0, false
}

// Excerpt extracts a heading section or ^block from an authorized snapshot.
func Excerpt(fragment, markdown string) (string, bool) {
	normalized := strings.ReplaceAll(markdown, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	lines := strings.Split(normalized, "\n")
	if fragment == "" {
		return markdown, true
	}
	if strings.HasPrefix(fragment, "^") {
		marker := " " + fragment
		for _, line := range lines {
			if strings.HasSuffix(strings.TrimSpace(line), marker) {
				return strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(line), marker)), true
			}
		}
		return "", false
	}
	start := -1
	for index, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "#") {
			continue
		}
		title := strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
		if strings.EqualFold(title, fragment) {
			start = index
			break
		}
	}
	if start < 0 {
		return "", false
	}
	level := len(lines[start]) - len(strings.TrimLeft(lines[start], "#"))
	end := start + 1
	for end < len(lines) {
		trimmed := strings.TrimSpace(lines[end])
		count := len(trimmed) - len(strings.TrimLeft(trimmed, "#"))
		if count > 0 && count <= level && strings.HasPrefix(strings.TrimLeft(trimmed, "#"), " ") {
			break
		}
		end++
	}
	return strings.Join(lines[start:end], "\n"), true
}

func canonicalPath(value string) string {
	absolute, err := filepath.Abs(value)
	if err != nil {
		absolute = value
	}
	if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
		absolute = resolved
	}
	return filepath.Clean(absolute)
}

func stripExtension(value string) string {
	extension := filepath.Ext(value)
	return strings.TrimSuffix(value, extension)
}

func walk(root string, visit func(path string)) error {
	return filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root {
			return nil
		}
		name := entry.Name()
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if entry.IsDir() {
			if strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") {
			return nil
		}
		if strings.EqualFold(filepath.Ext(name), ".md") {
			visit(path)
		}
		return nil
	})
}
