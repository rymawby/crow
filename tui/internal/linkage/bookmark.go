package linkage

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// BookmarkResolver is an optional device-local adapter for macOS security-scoped
// bookmark data. A nil resolver keeps stored paths and reports unresolved
// bookmarks instead of guessing.
type BookmarkResolver interface {
	ResolveBookmark(data string) (string, error)
}

// DescribeWith projects a reference, resolving a Finder bookmark when the
// stored path no longer works and an adapter is configured.
func DescribeWith(reference Reference, resolver BookmarkResolver) OpenReference {
	if reference.PluginID != "finder" {
		return Describe(reference)
	}
	resolved := Reference{PluginID: reference.PluginID, Payload: map[string]string{}}
	for key, value := range reference.Payload {
		resolved.Payload[key] = value
	}
	result := OpenReference{Reference: resolved, Available: true}
	result.Bookmark = resolved.Payload["bookmark"]
	path := ResolvedFilePath(resolved)
	bookmark := strings.TrimSpace(resolved.Payload["bookmark"])
	if path == "" {
		if bookmark == "" {
			result.Available = false
			result.Problem = "This Linkage entry has no stored file path; relink it with `crow link relink <id> --path <file>`."
			return result
		}
		if resolver == nil {
			result.Available = false
			result.Problem = "This Linkage entry has only a macOS bookmark. The portable runtime cannot resolve it; relink it with `crow link relink <id> --path <file>`."
			return result
		}
		resolvedPath, err := resolver.ResolveBookmark(bookmark)
		if err != nil {
			result.Available = false
			result.Problem = "The macOS bookmark could not be resolved (" + err.Error() + "); relink it with `crow link relink <id> --path <file>`."
			return result
		}
		path = resolvedPath
		resolved.Payload["path"] = path
	}
	if _, err := os.Stat(path); err != nil {
		if bookmark != "" && resolver != nil && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission)) {
			if resolvedPath, resolveErr := resolver.ResolveBookmark(bookmark); resolveErr == nil && resolvedPath != "" && resolvedPath != path {
				if _, retryErr := os.Stat(resolvedPath); retryErr == nil {
					path = resolvedPath
					resolved.Payload["path"] = path
					result.Reference = resolved
					result.Title = filepath.Base(path)
					return result
				}
			}
		}
		result.Available = false
		result.Title = filepath.Base(path)
		switch {
		case errors.Is(err, fs.ErrNotExist) && bookmark != "":
			result.Problem = "The linked file could not be found. A macOS bookmark is stored but could not open it here; relink the entry with `crow link relink <id> --path <file>`."
		case errors.Is(err, fs.ErrNotExist):
			result.Problem = "The linked file could not be found; relink the entry with `crow link relink <id> --path <file>`."
		case errors.Is(err, fs.ErrPermission):
			result.Problem = "Permission to open the linked file was denied. Grant access in System Settings → Privacy & Security, then retry; you can also relink the entry with `crow link relink <id> --path <file>`."
		default:
			result.Problem = "The linked file is unavailable: " + err.Error() + ". Relink the entry with `crow link relink <id> --path <file>`."
		}
		return result
	}
	result.Reference = resolved
	result.Title = filepath.Base(path)
	return result
}

// ResolveURLWith resolves a linkage://open URL with optional bookmark support.
func ResolveURLWith(raw string, history []Entry, resolver BookmarkResolver) (OpenReference, error) {
	lookup, err := ParseOpenURL(raw)
	if err != nil {
		return OpenReference{}, err
	}
	switch lookup.Kind {
	case "id":
		if entry := findEntry(history, lookup.ID); entry != nil {
			reference := DescribeWith(entry.Reference, resolver)
			reference.Lookup = lookup
			reference.EntryID = entry.ID
			reference.RawURL = raw
			return reference, nil
		}
		reference := DescribeWith(Reference{PluginID: "unknown", Payload: map[string]string{"id": lookup.ID}}, resolver)
		reference.Lookup = lookup
		reference.EntryID = lookup.ID
		reference.RawURL = raw
		reference.Available = false
		reference.Problem = "This Linkage entry is not in the imported history."
		return reference, nil
	case "path":
		reference := DescribeWith(Reference{PluginID: "finder", Payload: map[string]string{"path": lookup.Path}}, resolver)
		reference.Lookup = lookup
		reference.RawURL = raw
		return reference, nil
	default:
		reference := DescribeWith(ReferenceForURL(lookup.URL, ""), resolver)
		reference.Lookup = lookup
		reference.RawURL = raw
		return reference, nil
	}
}

// ResolvedFilePathWith returns the stored path, or a bookmark-resolved path.
func ResolvedFilePathWith(reference Reference, resolver BookmarkResolver) string {
	path := ResolvedFilePath(reference)
	if path != "" {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	bookmark := strings.TrimSpace(reference.Payload["bookmark"])
	if bookmark != "" && resolver != nil {
		if resolved, err := resolver.ResolveBookmark(bookmark); err == nil && resolved != "" {
			return resolved
		}
	}
	return path
}

// OpenWith dispatches through the adapter only when the reference is available.
func OpenWith(reference OpenReference, opener Opener, resolver BookmarkResolver) error {
	if reference.Reference.PluginID == "finder" {
		path := reference.Reference.Payload["path"]
		if path == "" || !fileExists(path) {
			reference.Reference = copyEntry(Entry{Reference: reference.Reference}).Reference
			reference.Reference.Payload["path"] = ResolvedFilePathWith(reference.Reference, resolver)
		}
	}
	return Open(reference, opener)
}

// Relink replaces an entry's stored Finder path without changing its UUID or
// loops. A macOS-only bookmark is cleared because the new path is authoritative.
func Relink(history []Entry, id, path string) ([]Entry, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return history, errors.New("a relink needs a file path")
	}
	info, err := os.Stat(path)
	if err != nil {
		return history, actionableFileError("the relink target", path, err)
	}
	if info.IsDir() {
		return history, errors.New("the relink target is a folder, not a file")
	}
	index := entryIndexFor(history, id)
	if index < 0 {
		return history, fmt.Errorf("the Linkage entry %s is not in the imported history", id)
	}
	if history[index].Reference.PluginID != "finder" {
		return history, errors.New("only Finder entries can be relinked to a path")
	}
	updated := make([]Entry, len(history))
	copy(updated, history)
	updated[index] = copyEntry(updated[index])
	updated[index].Reference.Payload["path"] = filepath.Clean(path)
	delete(updated[index].Reference.Payload, "bookmark")
	return updated, nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
