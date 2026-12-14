package linkage

import (
	"net/url"
	"path/filepath"
	"sort"
	"strings"
)

// Search filters history for the terminal browser. An empty query returns all
// entries. Matching is case-insensitive and fuzzy across the title, plugin,
// target and UUID; results keep the history's newest-first order unless a
// match ranks higher.
func Search(entries []Entry, query string) []Entry {
	query = strings.TrimSpace(strings.ToLower(query))
	if query == "" {
		return append([]Entry(nil), entries...)
	}
	type scored struct {
		entry Entry
		score int
		order int
	}
	matches := make([]scored, 0, len(entries))
	for index, entry := range entries {
		score := MatchScore(entry, query)
		if score < 0 {
			continue
		}
		matches = append(matches, scored{entry: entry, score: score, order: index})
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		return matches[i].order < matches[j].order
	})
	result := make([]Entry, 0, len(matches))
	for _, match := range matches {
		result = append(result, match.entry)
	}
	return result
}

// MatchScore returns a relevance score for one entry. -1 means no match.
func MatchScore(entry Entry, query string) int {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return 0
	}
	title := strings.ToLower(displayTitle(entry.Reference))
	target := strings.ToLower(searchTarget(entry))
	plugin := strings.ToLower(entry.Reference.PluginID)
	id := strings.ToLower(entry.ID)

	if index := strings.Index(title, query); index >= 0 {
		return 1000 - index
	}
	if index := strings.Index(plugin, query); index >= 0 {
		return 700 - index
	}
	if index := strings.Index(target, query); index >= 0 {
		return 500 - minInt(index, 100)
	}
	if index := strings.Index(id, query); index >= 0 {
		return 400 - minInt(index, 100)
	}
	if score, ok := subsequenceScore(title, query); ok {
		return score
	}
	if score, ok := subsequenceScore(target, query); ok {
		return score - 150
	}
	return -1
}

func displayTitle(reference Reference) string {
	payload := reference.Payload
	switch reference.PluginID {
	case "finder":
		path := strings.TrimSpace(payload["path"])
		if path == "" {
			return "Unresolved file"
		}
		return filepath.Base(expandTilde(path))
	case "url":
		if title := strings.TrimSpace(payload["title"]); title != "" {
			return title
		}
		return hostOf(payload["url"])
	case "outlook":
		return firstNonEmpty(payload["subject"], payload["url"])
	case "obsidian":
		return firstNonEmpty(payload["file"], payload["url"])
	default:
		return firstNonEmpty(payload["title"], payload["url"], payload["path"], payload["file"])
	}
}

func searchTarget(entry Entry) string {
	values := []string{entry.ID, entry.Reference.PluginID}
	for key, value := range entry.Reference.Payload {
		values = append(values, key, value)
	}
	return strings.Join(values, " ")
}

// subsequenceScore rewards a compact in-order match. It allows the typo-
// tolerant matching Linkage's history panel uses without inventing matches.
func subsequenceScore(haystack, needle string) (int, bool) {
	if haystack == "" || needle == "" {
		return 0, false
	}
	haystackRunes := []rune(haystack)
	needleRunes := []rune(needle)
	position := 0
	gaps := 0
	first := -1
	last := -1
	for _, want := range needleRunes {
		found := -1
		for index := position; index < len(haystackRunes); index++ {
			if haystackRunes[index] == want {
				found = index
				break
			}
		}
		if found < 0 {
			return 0, false
		}
		if first < 0 {
			first = found
		}
		if last >= 0 {
			gaps += found - last - 1
		}
		last = found
		position = found + 1
	}
	score := 300 - first*2 - gaps
	if score < 1 {
		score = 1
	}
	return score, true
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// describeTitle is the title used by copy actions.
func describeTitle(reference Reference) string {
	if title := displayTitle(reference); title != "" {
		return title
	}
	if reference.PluginID == "" {
		return "Linkage reference"
	}
	if parsed, err := url.Parse(reference.Payload["url"]); err == nil && parsed.Host != "" {
		return parsed.Host
	}
	return reference.PluginID
}
