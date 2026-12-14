package linkage

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestResolveOpenURLUsesPreservedUUIDAndReportsAvailability(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "report.pdf")
	if err := os.WriteFile(file, []byte("pdf"), 0o600); err != nil {
		t.Fatal(err)
	}
	history := []Entry{
		{
			ID:           "53BAE4F1-3F1A-446A-85B3-865CB83DA928",
			Reference:    Reference{PluginID: "finder", Payload: map[string]string{"path": file}},
			LastCopiedAt: Time{},
			LinkedIDs:    []string{"B3B2C1D0-0000-0000-0000-000000000001"},
		},
	}
	got, err := ResolveURL("linkage://open?id=53BAE4F1-3F1A-446A-85B3-865CB83DA928", history)
	if err != nil {
		t.Fatal(err)
	}
	if got.EntryID != history[0].ID || !got.Available || got.Title != "report.pdf" {
		t.Errorf("resolved = %#v, want preserved id, available and filename title", got)
	}

	missing, err := ResolveURL("linkage://open?id=AAAAAAAA-0000-0000-0000-000000000000", history)
	if err != nil {
		t.Fatalf("a valid but unknown id must be a valid unavailable reference: %v", err)
	}
	if missing.Available || !strings.Contains(missing.Problem, "not in the imported history") {
		t.Errorf("missing = %#v, want unavailable with history problem", missing)
	}

	for _, raw := range []string{
		"linkage://open?id=not-a-uuid",
		"linkage://open?id=53BAE4F1-3F1A-446A-85B3-865CB83DA928&path=/tmp/x",
		"linkage://open",
		"linkage://elsewhere?id=53BAE4F1-3F1A-446A-85B3-865CB83DA928",
	} {
		if _, err := ResolveURL(raw, history); err == nil {
			t.Errorf("%s: expected a malformed-reference error", raw)
		}
	}
}

func TestResolvePathAndURLFormsMatchLinkageContract(t *testing.T) {
	dir := t.TempDir()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	_ = home
	file := filepath.Join(dir, "note.md")
	if err := os.WriteFile(file, []byte("# note"), 0o600); err != nil {
		t.Fatal(err)
	}
	byPath, err := ResolveURL("linkage://open?path="+file, nil)
	if err != nil || !byPath.Available || byPath.Reference.PluginID != "finder" {
		t.Fatalf("path reference = %#v, %v", byPath, err)
	}
	byURL, err := ResolveURL("linkage://open?url="+urlEscape("https://example.test/a"), nil)
	if err != nil || !byURL.Available || byURL.Reference.PluginID != "url" {
		t.Fatalf("url reference = %#v, %v", byURL, err)
	}
	if byURL.Title != "example.test" {
		t.Errorf("url title = %q, want host", byURL.Title)
	}
}

func TestImportPlistPreservesUUIDsLoopsAndHotkeysWithoutModifyingSource(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "com.linkage.Linkage.plist")
	history := []Entry{
		{ID: "53BAE4F1-3F1A-446A-85B3-865CB83DA928", Reference: Reference{PluginID: "finder", Payload: map[string]string{"path": "/tmp/a"}}, LastCopiedAt: Time{timeAt(1)}},
		{ID: "53BAE4F1-3F1A-446A-85B3-865CB83DA928", Reference: Reference{PluginID: "finder", Payload: map[string]string{"path": "/tmp/newer"}}, LastCopiedAt: Time{timeAt(3)}},
		{ID: "B3B2C1D0-0000-0000-0000-000000000002", Reference: Reference{PluginID: "url", Payload: map[string]string{"url": "https://example.test"}}, LastCopiedAt: Time{timeAt(5)}, LinkedIDs: []string{"53BAE4F1-3F1A-446A-85B3-865CB83DA928"}},
	}
	data, err := json.Marshal(history)
	if err != nil {
		t.Fatal(err)
	}
	hotkey, _ := json.Marshal(map[string]any{"keyCode": 8, "modifierFlagsRaw": 1 << 20})
	plist := xmlPlist(map[string]string{
		"linkHistory.entries.v3": base64.StdEncoding.EncodeToString(data),
		"hotkey":                 base64.StdEncoding.EncodeToString(hotkey),
	})
	if err := os.WriteFile(path, []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)

	snapshot, err := ImportPlist(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Entries) != 2 {
		t.Fatalf("entries = %#v, want two deduplicated entries", snapshot.Entries)
	}
	if snapshot.Entries[0].ID != "B3B2C1D0-0000-0000-0000-000000000002" {
		t.Errorf("first entry = %#v, want newest by lastCopiedAt", snapshot.Entries[0])
	}
	if snapshot.HistoryVersion != "v3" {
		t.Errorf("history version = %q", snapshot.HistoryVersion)
	}
	if snapshot.ActionHotkey == nil || snapshot.ActionHotkey.DisplayString() != "⌘C" {
		t.Errorf("action hotkey = %#v", snapshot.ActionHotkey)
	}
	after, _ := os.ReadFile(path)
	if string(after) != string(before) {
		t.Error("the Linkage preferences plist was modified")
	}
}

func TestV2HistoryFallbackAndLaunchPreference(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "prefs.plist")
	legacy, _ := json.Marshal([]map[string]any{
		{"id": "53BAE4F1-3F1A-446A-85B3-865CB83DA928", "path": "/tmp/a", "lastCopiedAt": 0},
	})
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>linkHistory.entries.v2</key><data>` + base64.StdEncoding.EncodeToString(legacy) + `</data>
<key>launchAtLogin</key><true/>
</dict></plist>`
	if err := os.WriteFile(path, []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	snapshot, err := ImportPlist(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Entries) != 1 || snapshot.Entries[0].Reference.PluginID != "finder" {
		t.Errorf("entries = %#v, want one v2 Finder entry", snapshot.Entries)
	}
	if snapshot.LaunchAtLogin == nil || !*snapshot.LaunchAtLogin {
		t.Errorf("launchAtLogin = %#v", snapshot.LaunchAtLogin)
	}
}

func TestMergeKeepsNewerEntryAndUnionsLoops(t *testing.T) {
	older := Entry{ID: "A", LastCopiedAt: Time{timeAt(0)}, LinkedIDs: []string{"X"}}
	newer := Entry{ID: "A", LastCopiedAt: Time{timeAt(10)}, LinkedIDs: []string{"Y"}}
	merged := Merge([]Entry{newer}, []Entry{older})
	if len(merged) != 1 {
		t.Fatalf("merged = %#v", merged)
	}
	if merged[0].LastCopiedAt.Unix() != timeAt(10).Unix() {
		t.Errorf("lastCopiedAt = %v, want the newer entry", merged[0].LastCopiedAt)
	}
	if strings.Join(sorted(merged[0].LinkedIDs), ",") != "X,Y" {
		t.Errorf("loops = %v, want the union", merged[0].LinkedIDs)
	}
}

func TestOpenDispatchesThroughDeviceAdapterOnlyWhenAvailable(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "note.md")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	opener := &recordingOpener{}
	cases := []struct {
		name string
		ref  Reference
		want string
	}{
		{"finder", Reference{PluginID: "finder", Payload: map[string]string{"path": file}}, "path:" + file},
		{"url", Reference{PluginID: "url", Payload: map[string]string{"url": "https://example.test"}}, "url:https://example.test"},
		{"outlook", Reference{PluginID: "outlook", Payload: map[string]string{"url": "https://outlook.office.com/a"}}, "url:https://outlook.office.com/a"},
		{"obsidian", Reference{PluginID: "obsidian", Payload: map[string]string{"url": "obsidian://open?vault=V&file=N"}}, "url:obsidian://open?vault=V&file=N"},
	}
	for _, test := range cases {
		opener.calls = nil
		ref := Describe(test.ref)
		if !ref.Available {
			t.Fatalf("%s: describe marked available reference unavailable: %#v", test.name, ref)
		}
		if err := Open(ref, opener); err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		if len(opener.calls) != 1 || opener.calls[0] != test.want {
			t.Errorf("%s calls = %v, want %s", test.name, opener.calls, test.want)
		}
	}

	opener.calls = nil
	missing := Describe(Reference{PluginID: "finder", Payload: map[string]string{"path": filepath.Join(dir, "gone.md")}})
	if missing.Available || missing.Problem == "" {
		t.Fatalf("missing = %#v, want unavailable with a problem", missing)
	}
	if err := Open(missing, opener); err == nil {
		t.Fatal("opening an unavailable reference succeeded")
	}
	if len(opener.calls) != 0 {
		t.Errorf("unavailable open dispatched %v", opener.calls)
	}
}

type recordingOpener struct{ calls []string }

func (r *recordingOpener) OpenPath(path string) error {
	r.calls = append(r.calls, "path:"+path)
	return nil
}
func (r *recordingOpener) OpenURL(url string) error {
	r.calls = append(r.calls, "url:"+url)
	return nil
}

func xmlPlist(values map[string]string) string {
	var builder strings.Builder
	builder.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>`)
	for key, value := range values {
		builder.WriteString("<key>" + key + "</key><data>" + value + "</data>")
	}
	builder.WriteString("</dict></plist>")
	return builder.String()
}

func timeAt(seconds int64) (t time.Time) { return time.Unix(seconds, 0) }

func sorted(values []string) []string {
	out := append([]string(nil), values...)
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func urlEscape(value string) string {
	return strings.NewReplacer("%", "%25", ":", "%3A", "/", "%2F", "?", "%3F", "&", "%26", "=", "%3D").Replace(value)
}

func TestImportBinaryPlistDoesNotRequirePlatformTools(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	// Apple binary plist containing a single v3 Linkage history record.
	const fixture = "YnBsaXN0MDDRAQJfEBZsaW5rSGlzdG9yeS5lbnRyaWVzLnYzTxCXW3siaWQiOiI1M0JBRTRGMS0zRjFBLTQ0NkEtODVCMy04NjVDQjgzREE5MjgiLCJyZWZlcmVuY2UiOnsicGx1Z2luSUQiOiJmaW5kZXIiLCJwYXlsb2FkIjp7InBhdGgiOiIvZml4dHVyZS9ub3RlLm1kIn19LCJsYXN0Q29waWVkQXQiOjEsImxpbmtlZElEcyI6W119XQgLJAAAAAAAAAEBAAAAAAAAAAMAAAAAAAAAAAAAAAAAAAC+"
	data, err := base64.StdEncoding.DecodeString(fixture)
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "Linkage.plist")
	if err := os.WriteFile(source, data, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ImportPlist(source)
	if err != nil || len(got.Entries) != 1 || got.Entries[0].ID != "53BAE4F1-3F1A-446A-85B3-865CB83DA928" {
		t.Fatalf("binary plist import: %+v, %v", got, err)
	}
}
