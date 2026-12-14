package capture

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"crow/tui/internal/linkage"
)

// LoadStaged validates a token directory and its manifest. Files are copied
// only after the whole manifest validates; a missing or unreadable item fails
// the capture explicitly.
func LoadStaged(token, root string, history []linkage.Entry) (Resolved, error) {
	if !validUUID(token) {
		return Resolved{}, ErrInvalidToken
	}
	normalized := strings.ToLower(token)
	resolvedRoot, err := resolveRoot(root)
	if err != nil {
		return Resolved{}, &StagingError{Message: "The staged capture is no longer available. Try the capture again from Alfred."}
	}
	directory := filepath.Join(resolvedRoot, normalized)
	if !contained(directory, resolvedRoot) {
		return Resolved{}, ErrInvalidToken
	}
	info, err := os.Lstat(directory)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return Resolved{}, &StagingError{Message: "The staged capture is no longer available. Try the capture again from Alfred."}
	}
	manifestPath := filepath.Join(directory, ManifestName)
	manifestInfo, err := os.Lstat(manifestPath)
	if err != nil || !manifestInfo.Mode().IsRegular() || manifestInfo.Mode()&os.ModeSymlink != 0 {
		return Resolved{}, &StagingError{Message: "The staged capture has no readable manifest."}
	}
	if manifestInfo.Size() > MaxManifestBytes {
		return Resolved{}, &StagingError{Message: "The staged capture manifest is too large."}
	}
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return Resolved{}, &StagingError{Message: "The staged capture manifest could not be read."}
	}
	var shape struct {
		Version     *int         `json:"version"`
		RequestID   string       `json:"requestID"`
		Title       string       `json:"title"`
		Origin      string       `json:"origin"`
		Body        string       `json:"body"`
		URL         string       `json:"url"`
		Link        string       `json:"link"`
		NewMarkdown bool         `json:"newMarkdown"`
		Files       []StagedFile `json:"files"`
	}
	if err := json.Unmarshal(data, &shape); err != nil {
		return Resolved{}, &StagingError{Message: "The staged capture manifest could not be read."}
	}
	version := 1
	if shape.Version != nil {
		version = *shape.Version
	}
	if version != 1 {
		return Resolved{}, &StagingError{Message: "This capture was staged by an unsupported workflow version."}
	}
	if len(shape.Files) > MaxFiles {
		return Resolved{}, &StagingError{Message: fmt.Sprintf("Select at most %d files for one capture.", MaxFiles)}
	}
	if strings.TrimSpace(shape.Body) != "" {
		if len(shape.Body) > MaxBodyBytes {
			return Resolved{}, &StagingError{Message: "The staged capture text is too large."}
		}
	} else if shape.Body != "" {
		return Resolved{}, &StagingError{Message: "The staged capture body is empty."}
	}
	if strings.TrimSpace(shape.URL) != "" && strings.TrimSpace(shape.Link) != "" {
		return Resolved{}, &StagingError{Message: "Use either a web url or a Linkage link, not both."}
	}
	request := Request{
		Title:       strings.TrimSpace(shape.Title),
		Origin:      strings.TrimSpace(shape.Origin),
		Body:        shape.Body,
		SourceURL:   strings.TrimSpace(shape.URL),
		StagedToken: normalized,
		NewMarkdown: shape.NewMarkdown,
		RequestID:   strings.TrimSpace(shape.RequestID),
	}
	if request.Origin == "" {
		request.Origin = "Alfred"
	}
	if request.SourceURL != "" && (len(request.SourceURL) > MaxURLBytes || !validHTTPURL(request.SourceURL)) {
		return Resolved{}, &StagingError{Message: "The staged url is not a valid HTTP(S) address."}
	}
	if rawLink := strings.TrimSpace(shape.Link); rawLink != "" {
		reference, err := linkage.ResolveURL(rawLink, history)
		if err != nil {
			return Resolved{}, &StagingError{Message: linkErrorMessage(err)}
		}
		request.RawLink = rawLink
		request.Link = &reference
	}
	var files []StagedAttachment
	var total int64
	var unavailable []string
	seen := map[string]bool{}
	for _, entry := range shape.Files {
		file := strings.TrimSpace(entry.File)
		if file == "" || strings.ContainsAny(file, "/\\\x00") || file == "." || file == ".." {
			return Resolved{}, &StagingError{Message: fmt.Sprintf("The staged file name %q is not allowed.", entry.File)}
		}
		if seen[file] {
			return Resolved{}, &StagingError{Message: fmt.Sprintf("The staged file %q is listed twice.", file)}
		}
		seen[file] = true
		path := filepath.Join(directory, file)
		if !contained(path, directory) {
			return Resolved{}, &StagingError{Message: fmt.Sprintf("The staged file %q is outside the capture directory.", file)}
		}
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			unavailable = append(unavailable, displayName(entry.Name, file))
			continue
		}
		if info.Size() > MaxFileBytes {
			return Resolved{}, &StagingError{Message: fmt.Sprintf("%q is larger than the 50 MB capture limit.", displayName(entry.Name, file))}
		}
		total += info.Size()
		if total > MaxTotalBytes {
			return Resolved{}, &StagingError{Message: "The staged files exceed the 200 MB total capture limit."}
		}
		digest, err := fileDigest(path)
		if err != nil {
			unavailable = append(unavailable, displayName(entry.Name, file))
			continue
		}
		name := safeDisplayName(displayName(entry.Name, file))
		files = append(files, StagedAttachment{Name: name, Path: path, ByteCount: info.Size(), Digest: digest, IsImage: isImage(name)})
	}
	if len(unavailable) > 0 {
		return Resolved{}, &StagingError{Message: "These staged files are missing or unreadable: " + strings.Join(unavailable, ", ") + "."}
	}
	for _, file := range files {
		request.Attachments = append(request.Attachments, AttachmentDescriptor{Name: file.Name, ByteCount: file.ByteCount, Digest: file.Digest})
	}
	return Resolved{Request: request, Files: files, Directory: directory}, nil
}

// StagingError is an actionable staged-capture failure.
type StagingError struct{ Message string }

func (e *StagingError) Error() string { return e.Message }

// RemoveStaged removes only a token directory contained in the staging root.
func RemoveStaged(token, root string) {
	if !validUUID(token) {
		return
	}
	resolvedRoot, err := resolveRoot(root)
	if err != nil {
		return
	}
	directory := filepath.Join(resolvedRoot, strings.ToLower(token))
	if contained(directory, resolvedRoot) {
		_ = os.RemoveAll(directory)
	}
}

// CleanupStaged removes abandoned token directories without touching files
// outside the staging root.
func CleanupStaged(root string, olderThan time.Duration, now time.Time) {
	resolvedRoot, err := resolveRoot(root)
	if err != nil {
		return
	}
	entries, err := os.ReadDir(resolvedRoot)
	if err != nil {
		return
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !entry.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if now.Sub(info.ModTime()) <= olderThan {
			continue
		}
		path := filepath.Join(resolvedRoot, entry.Name())
		if contained(path, resolvedRoot) {
			_ = os.RemoveAll(path)
		}
	}
}

func resolveRoot(root string) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", errors.New("no staging root")
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
		return filepath.Clean(resolved), nil
	}
	return filepath.Clean(absolute), nil
}

func contained(path, root string) bool {
	clean := filepath.Clean(path)
	return clean == root || strings.HasPrefix(clean, root+string(filepath.Separator))
}

func displayName(name, file string) string {
	if strings.TrimSpace(name) == "" {
		return file
	}
	return name
}

func safeDisplayName(name string) string {
	base := filepath.Base(name)
	value := strings.NewReplacer("/", "-", "\\", "-").Replace(base)
	value = strings.Trim(value, ". ")
	if value == "" {
		value = "Attachment"
	}
	if len([]rune(value)) > 120 {
		value = string([]rune(value)[:120])
	}
	return value
}

func isImage(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".heic", ".heif", ".tiff", ".tif", ".webp", ".bmp", ".svg":
		return true
	}
	return false
}

func fileDigest(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}
