package linkage

import (
	"strings"
	"testing"
	"time"
)

func TestSearchMatchesTitlePluginTargetAndFuzzySubsequence(t *testing.T) {
	entries := []Entry{
		{ID: testUUID, Reference: Reference{PluginID: "url", Payload: map[string]string{"url": "https://example.test/quarterly", "title": "Quarterly report"}}, LastCopiedAt: Time{time.Unix(20, 0)}},
		{ID: "B3B2C1D0-0000-0000-0000-000000000001", Reference: Reference{PluginID: "finder", Payload: map[string]string{"path": "/tmp/notes.md", "title": "notes.md"}}, LastCopiedAt: Time{time.Unix(10, 0)}},
		{ID: "B3B2C1D0-0000-0000-0000-000000000002", Reference: Reference{PluginID: "obsidian", Payload: map[string]string{"url": "obsidian://open?vault=V&file=Daily", "file": "Daily"}}, LastCopiedAt: Time{time.Unix(5, 0)}},
	}
	if got := Search(entries, ""); len(got) != 3 {
		t.Errorf("empty query = %d entries", len(got))
	}
	if got := Search(entries, "qtr"); len(got) != 1 || got[0].ID != testUUID {
		t.Errorf("fuzzy title = %#v", got)
	}
	if got := Search(entries, "FINDER"); len(got) != 1 || got[0].Reference.PluginID != "finder" {
		t.Errorf("plugin match = %#v", got)
	}
	if got := Search(entries, "vault=v"); len(got) != 1 || got[0].Reference.PluginID != "obsidian" {
		t.Errorf("target match = %#v", got)
	}
	if got := Search(entries, "zzz"); len(got) != 0 {
		t.Errorf("non-match = %#v", got)
	}
	if score := MatchScore(entries[0], "quarterly"); score <= 0 {
		t.Errorf("title score = %d, want positive", score)
	}
	if score := MatchScore(entries[0], "zzz"); score != -1 {
		t.Errorf("non-match score = %d, want -1", score)
	}
}

func TestSearchRanksATitleMatchAboveADeepMatch(t *testing.T) {
	deep := Entry{ID: "A", Reference: Reference{PluginID: "url", Payload: map[string]string{"url": "https://deep.test/alpha"}}, LastCopiedAt: Time{time.Unix(30, 0)}}
	title := Entry{ID: "B", Reference: Reference{PluginID: "url", Payload: map[string]string{"url": "https://title.test", "title": "Alpha"}}, LastCopiedAt: Time{time.Unix(10, 0)}}
	got := Search([]Entry{deep, title}, "alpha")
	if len(got) != 2 || got[0].ID != "B" {
		t.Errorf("ranked = %#v, want the title match first", got)
	}
	if !strings.EqualFold(got[1].ID, "A") {
		t.Errorf("second = %#v", got[1])
	}
}
