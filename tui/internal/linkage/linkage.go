// Package linkage ports standalone Linkage's reference contract: persisted
// history entries, linkage:// open URLs, the finder/url/outlook/obsidian
// reference shapes, and repeat-safe history import. Loading and resolving a
// reference never opens its target; opening is a separate explicit action.
package linkage

import (
	"errors"
	"time"
)

const Scheme = "linkage"

// Time accepts both RFC 3339 strings (the terminal workspace shape) and the
// numeric seconds-since-2001 values Foundation's JSONEncoder emits by default.
type Time struct{ time.Time }

// Reference is one plugin-owned reference. The payload is opaque to the store.
type Reference struct {
	PluginID string            `json:"pluginID"`
	Payload  map[string]string `json:"payload"`
}

// Entry is a history record. IDs are preserved verbatim so linkage:// URLs
// already copied into documents keep resolving.
type Entry struct {
	ID           string    `json:"id"`
	Reference    Reference `json:"reference"`
	LastCopiedAt Time      `json:"lastCopiedAt"`
	LinkedIDs    []string  `json:"linkedIDs,omitempty"`
}

// Lookup is the parsed parameter of a linkage://open URL.
type Lookup struct {
	Kind string `json:"kind"`
	ID   string `json:"id,omitempty"`
	Path string `json:"path,omitempty"`
	URL  string `json:"url,omitempty"`
}

// OpenReference is a resolved but not opened reference.
type OpenReference struct {
	Lookup    Lookup    `json:"lookup"`
	EntryID   string    `json:"entryID,omitempty"`
	Reference Reference `json:"reference"`
	Title     string    `json:"title,omitempty"`
	Available bool      `json:"available"`
	Problem   string    `json:"problem,omitempty"`
	RawURL    string    `json:"rawURL,omitempty"`
	Bookmark  string    `json:"bookmark,omitempty"`
}

// Hotkey mirrors Linkage's persisted keyCode/modifierFlagsRaw pair.
type Hotkey struct {
	KeyCode          uint16 `json:"keyCode"`
	ModifierFlagsRaw uint64 `json:"modifierFlagsRaw"`
}

// Snapshot is the readable part of a Linkage preferences plist.
type Snapshot struct {
	Entries        []Entry
	ActionHotkey   *Hotkey
	HistoryHotkey  *Hotkey
	LaunchAtLogin  *bool
	Problem        string
	SourcePath     string
	HistoryVersion string
}

// Opener is the device-local adapter. Tests inject a recorder so no live
// external action is dispatched.
type Opener interface {
	OpenPath(path string) error
	OpenURL(rawURL string) error
}

var (
	ErrUnsupportedURL = errors.New("that is not a supported Linkage reference")
	ErrUnavailable    = errors.New("the Linkage reference is unavailable")
)
