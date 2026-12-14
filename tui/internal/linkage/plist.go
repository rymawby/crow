package linkage

import (
	"encoding/json"
	"os"
	"sort"
	"strings"

	"howett.net/plist"
)

// ImportPlist reads a standalone Linkage preferences plist without modifying
// it. A missing or unreadable store is reported in Snapshot.Problem.
func ImportPlist(path string) (Snapshot, error) {
	snapshot := Snapshot{SourcePath: path}
	data, err := os.ReadFile(path)
	if err != nil {
		snapshot.Problem = "Linkage preferences were not found at " + path + "."
		return snapshot, nil
	}
	var values map[string]any
	_, err = plist.Unmarshal(data, &values)
	if err != nil {
		snapshot.Problem = "The Linkage preferences could not be read: " + err.Error()
		return snapshot, nil
	}
	if raw, ok := values["linkHistory.entries.v3"].([]byte); ok && len(raw) > 0 {
		snapshot.Entries = decodeHistory(raw)
		snapshot.HistoryVersion = "v3"
	} else if raw, ok := values["linkHistory.entries.v2"].([]byte); ok && len(raw) > 0 {
		snapshot.Entries = decodeHistory(raw)
		snapshot.HistoryVersion = "v2"
	}
	if raw, ok := values["hotkey"].([]byte); ok {
		snapshot.ActionHotkey = decodeHotkey(raw)
	}
	if raw, ok := values["historyHotkey"].([]byte); ok {
		snapshot.HistoryHotkey = decodeHotkey(raw)
	}
	if launch, ok := values["launchAtLogin"].(bool); ok {
		snapshot.LaunchAtLogin = &launch
	}
	return snapshot, nil
}

func decodeHistory(data []byte) []Entry {
	var decoded []Entry
	if err := json.Unmarshal(data, &decoded); err != nil {
		return nil
	}
	seen := map[string]bool{}
	result := make([]Entry, 0, len(decoded))
	sort.SliceStable(decoded, func(i, j int) bool {
		return decoded[i].LastCopiedAt.After(decoded[j].LastCopiedAt.Time)
	})
	for _, entry := range decoded {
		key := strings.ToLower(entry.ID)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, entry)
	}
	return result
}

func decodeHotkey(data []byte) *Hotkey {
	var hotkey Hotkey
	if err := json.Unmarshal(data, &hotkey); err != nil {
		return nil
	}
	return &hotkey
}

// Merge imports entries repeat-safely: a newer lastCopiedAt wins, loops are
// unioned, and UUIDs are retained verbatim.
func Merge(imported, existing []Entry) []Entry {
	byID := map[string]Entry{}
	order := []string{}
	add := func(entry Entry) {
		key := strings.ToLower(entry.ID)
		if key == "" {
			return
		}
		current, ok := byID[key]
		if !ok {
			byID[key] = entry
			order = append(order, key)
			return
		}
		merged := current
		if entry.LastCopiedAt.After(current.LastCopiedAt.Time) {
			merged = entry
		}
		if merged.Reference.PluginID == "" {
			merged.Reference = current.Reference
		}
		merged.LinkedIDs = unionIDs(current.LinkedIDs, entry.LinkedIDs)
		byID[key] = merged
	}
	for _, entry := range existing {
		add(entry)
	}
	for _, entry := range imported {
		add(entry)
	}
	result := make([]Entry, 0, len(order))
	for _, key := range order {
		entry := byID[key]
		if entry.LinkedIDs == nil {
			entry.LinkedIDs = []string{}
		}
		result = append(result, entry)
	}
	sort.SliceStable(result, func(i, j int) bool {
		if result[i].LastCopiedAt.Equal(result[j].LastCopiedAt.Time) {
			return result[i].ID < result[j].ID
		}
		return result[i].LastCopiedAt.After(result[j].LastCopiedAt.Time)
	})
	return result
}

func unionIDs(first, second []string) []string {
	seen := map[string]bool{}
	var result []string
	for _, value := range append(append([]string{}, first...), second...) {
		key := strings.ToLower(value)
		if value == "" || seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, value)
	}
	return result
}
