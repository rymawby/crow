package vaults

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	// ErrUnsafeTarget rejects absolute, escaping, scheme-like or symlink-escaping
	// wiki-link targets.
	ErrUnsafeTarget = errors.New("that link points outside the authorized folder")
	// ErrNoCreationRoot rejects creation when no enclosing vault, authorized root
	// or capture folder is configured.
	ErrNoCreationRoot = errors.New("no authorized folder is available for the new note")
)

var schemePrefix = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*$`)

// EnclosingVault finds the nearest ancestor directory that contains .obsidian.
// This is the same automatic vault detection used by the native app and lets a
// board outside the configured vault list still create its linked notes.
func EnclosingVault(path string) (string, bool) {
	absolute, err := filepath.Abs(strings.TrimSpace(path))
	if err != nil {
		return "", false
	}
	directory := filepath.Dir(absolute)
	if info, err := os.Stat(absolute); err == nil && info.IsDir() {
		directory = absolute
	}
	if resolved, err := filepath.EvalSymlinks(directory); err == nil {
		directory = resolved
	}
	for {
		if isDirectory(filepath.Join(directory, ".obsidian")) {
			return directory, true
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			return "", false
		}
		directory = parent
	}
}

// OwningRoot returns the longest authorized root that strictly contains path.
func OwningRoot(path string, roots []string) (string, bool) {
	file := canonicalMaybe(path)
	best := ""
	for _, root := range roots {
		candidate := canonicalMaybe(root)
		if candidate == "" || !strings.HasPrefix(file, candidate+string(filepath.Separator)) {
			continue
		}
		if len(candidate) > len(best) {
			best = candidate
		}
	}
	return best, best != ""
}

// CreationRoot chooses the owning vault root, an authorized root, or fallback
// capture folder for a new note belonging to sourcePath. Missing capture
// folders are returned so the composer can offer a usable replacement instead
// of silently changing the destination.
func CreationRoot(sourcePath string, roots []string, fallback string) (string, error) {
	if vault, ok := EnclosingVault(sourcePath); ok {
		return vault, nil
	}
	if root, ok := OwningRoot(sourcePath, roots); ok {
		return root, nil
	}
	fallback = strings.TrimSpace(fallback)
	if fallback == "" {
		return "", ErrNoCreationRoot
	}
	if absolute, err := filepath.Abs(fallback); err == nil {
		fallback = absolute
	}
	if resolved, err := filepath.EvalSymlinks(fallback); err == nil {
		fallback = resolved
	}
	return filepath.Clean(fallback), nil
}

// UsableDirectory reports whether path is an existing directory.
func UsableDirectory(path string) bool {
	return isDirectory(path)
}

// TargetPath resolves a missing wiki reference under root without writing. It
// rejects absolute paths, path escapes, scheme-like targets, empty or dot
// components, traversal and existing symlinks that resolve outside root.
func TargetPath(reference Reference, root string) (string, error) {
	canonicalRoot, err := canonicalExistingDir(root)
	if err != nil {
		return "", err
	}
	raw := reference.Target
	if decoded, decodeErr := url.PathUnescape(raw); decodeErr == nil {
		raw = decoded
	}
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "~") ||
		strings.ContainsAny(raw, "\\\x00") || hasScheme(raw) {
		return "", ErrUnsafeTarget
	}
	components := strings.Split(raw, "/")
	for _, component := range components {
		if component == "" || component == "." || component == ".." {
			return "", ErrUnsafeTarget
		}
	}
	last := len(components) - 1
	if !strings.EqualFold(filepath.Ext(components[last]), ".md") {
		components[last] += ".md"
	}
	parts := append([]string{canonicalRoot}, components...)
	target := filepath.Join(parts...)
	if target == canonicalRoot || !strings.HasPrefix(target, canonicalRoot+string(filepath.Separator)) {
		return "", ErrUnsafeTarget
	}
	if err := checkContainment(target, canonicalRoot); err != nil {
		return "", err
	}
	return target, nil
}

// CreateMissingTarget creates an empty, path-qualified missing wiki target when
// it does not exist and reuses an existing target without overwriting it. It
// never modifies the containing note. os.Root keeps every filesystem operation
// inside the authorized root even if a symlink appears after the preflight.
func CreateMissingTarget(reference Reference, root string) (string, bool, error) {
	target, err := TargetPath(reference, root)
	if err != nil {
		return "", false, err
	}
	canonicalRoot, err := canonicalExistingDir(root)
	if err != nil {
		return "", false, err
	}
	relative, err := filepath.Rel(canonicalRoot, target)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", false, ErrUnsafeTarget
	}
	handle, err := os.OpenRoot(canonicalRoot)
	if err != nil {
		return "", false, err
	}
	defer handle.Close()
	if parent := filepath.Dir(relative); parent != "." {
		if err := handle.MkdirAll(parent, 0o700); err != nil {
			return "", false, rootError(err)
		}
	}
	file, err := handle.OpenFile(relative, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		info, statErr := handle.Stat(relative)
		if statErr != nil {
			return "", false, rootError(statErr)
		}
		if !info.Mode().IsRegular() {
			return "", false, fmt.Errorf("%s is not a regular file", target)
		}
		return target, false, nil
	}
	if err != nil {
		return "", false, rootError(err)
	}
	failed := func(err error) (string, bool, error) {
		_ = file.Close()
		_ = handle.Remove(relative)
		return "", false, err
	}
	if err := file.Sync(); err != nil {
		return failed(err)
	}
	if err := file.Close(); err != nil {
		_ = handle.Remove(relative)
		return "", false, err
	}
	return target, true, nil
}

// CreateMissingTargetFor resolves the authorized creation root for sourcePath
// and creates the missing target inside it. Callers should prefer this entry
// point so the root cannot be chosen from an unauthorized path.
func CreateMissingTargetFor(sourcePath string, reference Reference, roots []string, fallback string) (string, bool, error) {
	root, err := CreationRoot(sourcePath, roots, fallback)
	if err != nil {
		return "", false, err
	}
	return CreateMissingTarget(reference, root)
}

func canonicalExistingDir(path string) (string, error) {
	absolute, err := filepath.Abs(strings.TrimSpace(path))
	if err != nil {
		return "", err
	}
	if resolved, resolveErr := filepath.EvalSymlinks(absolute); resolveErr == nil {
		absolute = resolved
	}
	if !isDirectory(absolute) {
		return "", ErrNoCreationRoot
	}
	return filepath.Clean(absolute), nil
}

func canonicalMaybe(path string) string {
	absolute, err := filepath.Abs(strings.TrimSpace(path))
	if err != nil {
		return ""
	}
	if resolved, resolveErr := filepath.EvalSymlinks(absolute); resolveErr == nil {
		absolute = resolved
	}
	return filepath.Clean(absolute)
}

func hasScheme(raw string) bool {
	for index, r := range raw {
		switch r {
		case ':':
			return schemePrefix.MatchString(raw[:index])
		case '/':
			return false
		}
	}
	return false
}

// checkContainment verifies that the nearest existing ancestor and any existing
// target still resolve inside the authorized root.
func checkContainment(target, root string) error {
	ancestor := target
	for {
		if _, err := os.Lstat(ancestor); err == nil {
			break
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			break
		}
		ancestor = parent
	}
	resolved, err := filepath.EvalSymlinks(ancestor)
	if err != nil {
		return err
	}
	if !withinRoot(resolved, root) {
		return ErrUnsafeTarget
	}
	if _, err := os.Lstat(target); err == nil {
		resolvedTarget, err := filepath.EvalSymlinks(target)
		if err != nil {
			return err
		}
		if !withinRoot(resolvedTarget, root) {
			return ErrUnsafeTarget
		}
	}
	return nil
}

func withinRoot(path, root string) bool {
	return path == root || strings.HasPrefix(path, root+string(filepath.Separator))
}

func rootError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrUnsafeTarget) || strings.Contains(err.Error(), "escapes from parent") {
		return ErrUnsafeTarget
	}
	return err
}

func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
