package linkage

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Action is one of Linkage's chooser actions, plus Crow's Send to Inbox.
// Names and aliases follow the standalone app's URL vocabulary.
type Action string

const (
	ActionCopyLinkage  Action = "copyLinkage"
	ActionCopyMarkdown Action = "copyMarkdown"
	ActionCopyFolder   Action = "copyFolder"
	ActionCopyFile     Action = "copyFile"
	ActionLoop         Action = "loop"
	ActionSendToInbox  Action = "sendToInbox"

	DefaultAction = ActionCopyLinkage
)

// CopyResult is a clipboard payload plus the history entry it refers to.
// CopyFolder records a new Finder entry for the containing folder, so New is
// true and Entry carries its generated UUID.
type CopyResult struct {
	Entry     Entry
	New       bool
	Clipboard string
	IsFileURL bool
}

// ParseAction accepts the names, shortened aliases and numbers used by
// standalone Linkage. An empty value is not an action.
func ParseAction(raw string) (Action, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "copylinkage", "linkage", "copy", "link", "1":
		return ActionCopyLinkage, true
	case "copymarkdown", "markdown", "md", "2":
		return ActionCopyMarkdown, true
	case "copyfolder", "folder", "containingfolder", "copycontainingfolder", "3":
		return ActionCopyFolder, true
	case "copyfile", "file", "4":
		return ActionCopyFile, true
	case "loop", "looptocopied", "looptocopiedlink", "5":
		return ActionLoop, true
	case "sendtoinbox", "inbox", "crowinbox":
		return ActionSendToInbox, true
	default:
		return "", false
	}
}

func (a Action) Label() string {
	switch a {
	case ActionCopyLinkage:
		return "Copy linkage link"
	case ActionCopyMarkdown:
		return "Copy Markdown link"
	case ActionCopyFolder:
		return "Copy containing folder link"
	case ActionCopyFile:
		return "Copy file"
	case ActionLoop:
		return "Loop to copied link"
	case ActionSendToInbox:
		return "Send to Inbox"
	default:
		return string(a)
	}
}

// RequiresFinder reports whether the action only applies to Finder entries.
func (a Action) RequiresFinder() bool {
	return a == ActionCopyFolder || a == ActionCopyFile
}

// Supported reports whether the action applies to one reference.
func (a Action) Supported(reference Reference) bool {
	if a.RequiresFinder() {
		return reference.PluginID == "finder"
	}
	switch a {
	case ActionCopyLinkage, ActionCopyMarkdown, ActionLoop, ActionSendToInbox:
		return true
	default:
		return false
	}
}

// Copy prepares the clipboard text for one action. It never writes the
// clipboard itself and never reads or opens the target.
func Copy(action Action, entry Entry, now time.Time) (CopyResult, error) {
	if !action.Supported(entry.Reference) {
		if action.RequiresFinder() {
			return CopyResult{}, fmt.Errorf("%s is only available for Finder files", action.Label())
		}
		return CopyResult{}, fmt.Errorf("%s is not supported for this reference", action.Label())
	}
	result := CopyResult{Entry: copyEntry(entry), New: false}
	result.Entry.LastCopiedAt = Time{now}
	if result.Entry.LinkedIDs == nil {
		result.Entry.LinkedIDs = []string{}
	}
	switch action {
	case ActionCopyLinkage:
		result.Clipboard = MakeOpenURL(entry.ID)
	case ActionCopyMarkdown:
		title := describeTitle(entry.Reference)
		result.Clipboard = "[" + escapeMarkdownText(title) + "](" + MakeOpenURL(entry.ID) + ")"
	case ActionCopyFolder:
		path := ResolvedFilePath(entry.Reference)
		if path == "" {
			return CopyResult{}, errors.New("the Finder entry has no stored path")
		}
		folder := filepath.Dir(path)
		info, err := os.Stat(folder)
		if err != nil {
			return CopyResult{}, actionableFileError("the containing folder", folder, err)
		}
		if !info.IsDir() {
			return CopyResult{}, fmt.Errorf("%s is not a folder", folder)
		}
		folderEntry := Entry{
			ID:           NewID(),
			Reference:    Reference{PluginID: "finder", Payload: map[string]string{"path": folder}},
			LastCopiedAt: Time{now},
			LinkedIDs:    []string{},
		}
		result.Entry = folderEntry
		result.New = true
		result.Clipboard = MakeOpenURL(folderEntry.ID)
	case ActionCopyFile:
		path := ResolvedFilePath(entry.Reference)
		if path == "" {
			return CopyResult{}, errors.New("the Finder entry has no stored path")
		}
		if _, err := os.Stat(path); err != nil {
			return CopyResult{}, actionableFileError("the linked file", path, err)
		}
		parsed := url.URL{Scheme: "file", Path: path}
		result.Clipboard = parsed.String()
		result.IsFileURL = true
	default:
		return CopyResult{}, fmt.Errorf("%s does not produce clipboard text", action.Label())
	}
	return result, nil
}

// Record adds a capture to history or bumps the matching entry. UUIDs and loops
// survive, so an existing linkage:// URL keeps resolving.
func Record(history []Entry, reference Reference, now time.Time) ([]Entry, Entry, bool) {
	key := referenceKey(reference)
	if key != "" {
		for index, entry := range history {
			if referenceKey(entry.Reference) != key {
				continue
			}
			updated := copyEntry(entry)
			updated.Reference = mergeReference(entry.Reference, reference)
			updated.LastCopiedAt = Time{now}
			if updated.LinkedIDs == nil {
				updated.LinkedIDs = []string{}
			}
			result := make([]Entry, 0, len(history))
			result = append(result, updated)
			result = append(result, history[:index]...)
			result = append(result, history[index+1:]...)
			return result, updated, false
		}
	}
	entry := Entry{
		ID:           NewID(),
		Reference:    reference,
		LastCopiedAt: Time{now},
		LinkedIDs:    []string{},
	}
	return append([]Entry{entry}, history...), entry, true
}

// Loop joins two stored entries using an id-based linkage:// URL on the
// clipboard. It returns the updated history and the counterpart's ID.
func Loop(history []Entry, entryID, clipboard string, now time.Time) ([]Entry, string, error) {
	targetID, ok := FindLinkageID(clipboard)
	if !ok {
		return history, "", ErrNoLinkageLink
	}
	if strings.EqualFold(targetID, entryID) {
		return history, "", errors.New("an entry cannot be looped to itself")
	}
	entryIndex := entryIndexFor(history, entryID)
	if entryIndex < 0 {
		return history, "", errors.New("the Linkage entry is not in the imported history")
	}
	targetIndex := entryIndexFor(history, targetID)
	if targetIndex < 0 {
		return history, "", errors.New("the clipboard link is not in the imported Linkage history")
	}
	updated := make([]Entry, len(history))
	copy(updated, history)
	updated[entryIndex] = copyEntry(updated[entryIndex])
	updated[targetIndex] = copyEntry(updated[targetIndex])
	updated[entryIndex].LinkedIDs = unionIDs(updated[entryIndex].LinkedIDs, []string{updated[targetIndex].ID})
	updated[targetIndex].LinkedIDs = unionIDs(updated[targetIndex].LinkedIDs, []string{updated[entryIndex].ID})
	return updated, updated[targetIndex].ID, nil
}

var linkageIDPattern = regexp.MustCompile(`(?i)linkage://open\?id=([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})`)

// FindLinkageID extracts the first id-based linkage URL from raw or markdown
// clipboard text.
func FindLinkageID(text string) (string, bool) {
	match := linkageIDPattern.FindStringSubmatch(text)
	if len(match) != 2 || !validUUID(match[1]) {
		return "", false
	}
	return match[1], true
}

// InboxRequestID is a stable capture request id for Send to Inbox.
func InboxRequestID(entryID string) string {
	return "linkage-" + strings.TrimSpace(entryID)
}

// NewID returns a UUID-shaped identifier. Linkage uses uppercase UUIDs, so the
// portable runtime keeps the same shape for entries it generates.
func NewID() string {
	data := make([]byte, 16)
	if _, err := rand.Read(data); err != nil {
		return fmt.Sprintf("00000000-0000-4000-8000-%012X", time.Now().UnixNano()&0xFFFFFFFFFFFF)
	}
	data[6] = (data[6] & 0x0F) | 0x40
	data[8] = (data[8] & 0x3F) | 0x80
	return strings.ToUpper(fmt.Sprintf("%x-%x-%x-%x-%x", data[0:4], data[4:6], data[6:8], data[8:10], data[10:16]))
}

func copyEntry(entry Entry) Entry {
	copy := entry
	copy.Reference = Reference{PluginID: entry.Reference.PluginID, Payload: map[string]string{}}
	for key, value := range entry.Reference.Payload {
		copy.Reference.Payload[key] = value
	}
	copy.LinkedIDs = append([]string(nil), entry.LinkedIDs...)
	return copy
}

func mergeReference(current, incoming Reference) Reference {
	merged := Reference{PluginID: current.PluginID, Payload: map[string]string{}}
	for key, value := range current.Payload {
		merged.Payload[key] = value
	}
	if incoming.PluginID != "" {
		merged.PluginID = incoming.PluginID
	}
	for key, value := range incoming.Payload {
		if strings.TrimSpace(value) != "" {
			merged.Payload[key] = value
		}
	}
	return merged
}

func referenceKey(reference Reference) string {
	payload := reference.Payload
	switch reference.PluginID {
	case "finder":
		if path := strings.TrimSpace(payload["path"]); path != "" {
			return "finder\x1f" + filepath.Clean(expandTilde(path))
		}
		if bookmark := strings.TrimSpace(payload["bookmark"]); bookmark != "" {
			return "finder-bookmark\x1f" + bookmark
		}
	case "url", "outlook":
		if value := strings.TrimSpace(payload["url"]); value != "" {
			return reference.PluginID + "\x1f" + value
		}
	case "obsidian":
		if value := strings.TrimSpace(payload["url"]); value != "" {
			return "obsidian\x1f" + value
		}
		if value := strings.TrimSpace(payload["file"]); value != "" {
			return "obsidian\x1f" + payload["vault"] + "\x1f" + value
		}
	}
	if reference.PluginID == "" {
		return ""
	}
	keys := make([]string, 0, len(payload))
	for key := range payload {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var builder strings.Builder
	builder.WriteString(reference.PluginID)
	for _, key := range keys {
		builder.WriteString("\x1f")
		builder.WriteString(key)
		builder.WriteString("=")
		builder.WriteString(payload[key])
	}
	return builder.String()
}

func entryIndexFor(history []Entry, id string) int {
	for index, entry := range history {
		if strings.EqualFold(entry.ID, id) {
			return index
		}
	}
	return -1
}

func escapeMarkdownText(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, "[", `\[`)
	value = strings.ReplaceAll(value, "]", `\]`)
	value = strings.ReplaceAll(value, "\n", " ")
	return value
}

func actionableFileError(label, path string, err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%s could not be found at %s; relink the Linkage entry", label, path)
	}
	if errors.Is(err, os.ErrPermission) {
		return fmt.Errorf("permission to open %s at %s was denied; grant access in System Settings → Privacy & Security or relink the Linkage entry", label, path)
	}
	return fmt.Errorf("%s at %s is unavailable: %w", label, path, err)
}
