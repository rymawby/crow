package linkage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testUUID = "53BAE4F1-3F1A-446A-85B3-865CB83DA928"

func TestParseActionAcceptsLinkageVocabulary(t *testing.T) {
	cases := map[string]Action{
		"copyLinkage":      ActionCopyLinkage,
		"linkage":          ActionCopyLinkage,
		"copy":             ActionCopyLinkage,
		"link":             ActionCopyLinkage,
		"1":                ActionCopyLinkage,
		"copyMarkdown":     ActionCopyMarkdown,
		"markdown":         ActionCopyMarkdown,
		"md":               ActionCopyMarkdown,
		"2":                ActionCopyMarkdown,
		"copyFolder":       ActionCopyFolder,
		"folder":           ActionCopyFolder,
		"containingfolder": ActionCopyFolder,
		"3":                ActionCopyFolder,
		"copyFile":         ActionCopyFile,
		"file":             ActionCopyFile,
		"4":                ActionCopyFile,
		"loop":             ActionLoop,
		"looptocopied":     ActionLoop,
		"looptocopiedlink": ActionLoop,
		"5":                ActionLoop,
		"sendToInbox":      ActionSendToInbox,
		"inbox":            ActionSendToInbox,
	}
	for raw, want := range cases {
		got, ok := ParseAction(raw)
		if !ok || got != want {
			t.Errorf("ParseAction(%q) = %q, %v; want %q, true", raw, got, ok, want)
		}
	}
	for _, raw := range []string{"", "nope", "0", "6"} {
		if _, ok := ParseAction(raw); ok {
			t.Errorf("ParseAction(%q) accepted an unknown action", raw)
		}
	}
	if !ActionCopyFolder.RequiresFinder() || ActionCopyLinkage.RequiresFinder() {
		t.Error("RequiresFinder does not match Linkage's Finder-only actions")
	}
}

func TestCopyProducesExactClipboardPayloadsAndFolderEntry(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "Report [final].pdf")
	if err := os.WriteFile(file, []byte("pdf"), 0o600); err != nil {
		t.Fatal(err)
	}
	entry := Entry{
		ID:           testUUID,
		Reference:    Reference{PluginID: "finder", Payload: map[string]string{"path": file}},
		LastCopiedAt: Time{time.Unix(10, 0)},
		LinkedIDs:    []string{"B3B2C1D0-0000-0000-0000-000000000001"},
	}
	now := time.Unix(20, 0)

	link, err := Copy(ActionCopyLinkage, entry, now)
	if err != nil {
		t.Fatal(err)
	}
	if link.Clipboard != "linkage://open?id="+testUUID || link.New {
		t.Errorf("copy linkage = %#v", link)
	}
	if link.Entry.ID != testUUID || !link.Entry.LastCopiedAt.After(entry.LastCopiedAt.Time) {
		t.Errorf("copy linkage entry = %#v, want the same UUID with a newer copy time", link.Entry)
	}

	markdown, err := Copy(ActionCopyMarkdown, entry, now)
	if err != nil {
		t.Fatal(err)
	}
	if markdown.Clipboard != "[Report \\[final\\].pdf](linkage://open?id="+testUUID+")" {
		t.Errorf("markdown clipboard = %q", markdown.Clipboard)
	}

	folder, err := Copy(ActionCopyFolder, entry, now)
	if err != nil {
		t.Fatal(err)
	}
	if !folder.New || folder.Entry.Reference.PluginID != "finder" ||
		folder.Entry.Reference.Payload["path"] != filepath.Dir(file) ||
		!validUUID(folder.Entry.ID) ||
		folder.Clipboard != MakeOpenURL(folder.Entry.ID) {
		t.Errorf("copy folder = %#v", folder)
	}

	fileCopy, err := Copy(ActionCopyFile, entry, now)
	if err != nil {
		t.Fatal(err)
	}
	if !fileCopy.IsFileURL || !strings.HasPrefix(fileCopy.Clipboard, "file://") || !strings.HasSuffix(fileCopy.Clipboard, "Report%20%5Bfinal%5D.pdf") {
		t.Errorf("copy file = %#v", fileCopy)
	}

	urlEntry := Entry{ID: testUUID, Reference: Reference{PluginID: "url", Payload: map[string]string{"url": "https://example.test"}}}
	for _, action := range []Action{ActionCopyFolder, ActionCopyFile} {
		if _, err := Copy(action, urlEntry, now); err == nil {
			t.Errorf("%s accepted a non-Finder entry", action)
		}
	}
}

func TestRecordDeduplicatesByReferenceAndPreservesUUIDAndLoops(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.md")
	if err := os.WriteFile(file, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	reference := Reference{PluginID: "finder", Payload: map[string]string{"path": file}}
	history, first, created := Record(nil, reference, time.Unix(1, 0))
	if !created || !validUUID(first.ID) || len(history) != 1 {
		t.Fatalf("first record = %#v, %#v, %v", history, first, created)
	}
	history[0].LinkedIDs = []string{testUUID}
	history, second, created := Record(history, Reference{PluginID: "finder", Payload: map[string]string{"path": file}}, time.Unix(5, 0))
	if created || len(history) != 1 {
		t.Fatalf("duplicate record created a second entry: %#v", history)
	}
	if second.ID != first.ID || !second.LastCopiedAt.Equal(time.Unix(5, 0)) {
		t.Errorf("duplicate = %#v, want preserved id and newer time", second)
	}
	if len(second.LinkedIDs) != 1 || second.LinkedIDs[0] != testUUID {
		t.Errorf("loops = %v, want preserved", second.LinkedIDs)
	}

	_, other, _ := Record(nil, Reference{PluginID: "url", Payload: map[string]string{"url": "https://example.test"}}, time.Unix(1, 0))
	if other.ID == first.ID {
		t.Error("different references reused an entry UUID")
	}
}

func TestLoopUsesIDURLFromRawOrMarkdownClipboard(t *testing.T) {
	first := Entry{ID: testUUID, Reference: Reference{PluginID: "url", Payload: map[string]string{"url": "https://a.test"}}}
	second := Entry{ID: "B3B2C1D0-0000-0000-0000-000000000001", Reference: Reference{PluginID: "url", Payload: map[string]string{"url": "https://b.test"}}}
	history := []Entry{first, second}
	for _, clipboard := range []string{
		MakeOpenURL(second.ID),
		"see [the other](" + MakeOpenURL(second.ID) + ")",
	} {
		updated, target, err := Loop(history, first.ID, clipboard, time.Unix(5, 0))
		if err != nil {
			t.Fatalf("%q: %v", clipboard, err)
		}
		if target != second.ID {
			t.Errorf("%q target = %q", clipboard, target)
		}
		if !hasID(updated[0].LinkedIDs, second.ID) || !hasID(updated[1].LinkedIDs, first.ID) {
			t.Errorf("%q loops = %#v", clipboard, updated)
		}
	}
	for _, clipboard := range []string{"", "no url here", MakeOpenURL("AAAAAAAA-0000-0000-0000-000000000000")} {
		if _, _, err := Loop(history, first.ID, clipboard, time.Unix(5, 0)); err == nil {
			t.Errorf("%q produced a loop", clipboard)
		}
	}
	if _, _, err := Loop(history, first.ID, MakeOpenURL(first.ID), time.Unix(5, 0)); err == nil {
		t.Error("an entry looped to itself")
	}
}

func TestFindLinkageIDAndInboxRequestID(t *testing.T) {
	if id, ok := FindLinkageID("prefix [x](linkage://open?id=" + testUUID + ") suffix"); !ok || id != testUUID {
		t.Errorf("FindLinkageID = %q, %v", id, ok)
	}
	if _, ok := FindLinkageID("linkage://open?path=/tmp/a"); ok {
		t.Error("a path-form URL was accepted as a loop source")
	}
	if got := InboxRequestID(testUUID); got != "linkage-"+testUUID {
		t.Errorf("InboxRequestID = %q", got)
	}
}

func hasID(values []string, want string) bool {
	for _, value := range values {
		if strings.EqualFold(value, want) {
			return true
		}
	}
	return false
}
