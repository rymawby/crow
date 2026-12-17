package capture

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crow/tui/internal/linkage"

	"gopkg.in/yaml.v3"
)

func TestParseURLDecodesOnceAndPreservesPlusAndNestedLinkageURL(t *testing.T) {
	link := "linkage://open?id=53BAE4F1-3F1A-446A-85B3-865CB83DA928"
	raw := "crow://add-card?title=%20Follow+up%20&origin=Alfred&requestId=alfred-001&link=" + pct(link) + "&body=Selected%20text"
	parsed, err := ParseURL(raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Request == nil {
		t.Fatal("expected a decoded request")
	}
	if parsed.Request.Title != "Follow+up" {
		t.Errorf("title = %q, want a literal plus and one decode", parsed.Request.Title)
	}
	if parsed.Request.Origin != "Alfred" || parsed.Request.RequestID != "alfred-001" {
		t.Errorf("origin/request = %q/%q", parsed.Request.Origin, parsed.Request.RequestID)
	}
	if parsed.Request.RawLink != link || parsed.Request.Link == nil {
		t.Errorf("link = %#v, raw %q", parsed.Request.Link, parsed.Request.RawLink)
	}
	if parsed.Request.Link.Available {
		t.Error("an unresolvable Linkage reference was marked available")
	}
	if parsed.Request.Body != "Selected text" {
		t.Errorf("body = %q", parsed.Request.Body)
	}
}

func TestParseURLRejectsMalformedUnknownAndBlockedRequests(t *testing.T) {
	cases := map[string]string{
		"unknown parameter":  "crow://add-card?bogus=1",
		"repeated parameter": "crow://add-card?title=a&title=b",
		"fragment":           "crow://add-card?title=a#frag",
		"board routing":      "crow://add-card?board=Work",
		"column routing":     "crow://add-card?column=Done",
		"empty body":         "crow://add-card?title=a&body=%20",
		"newMarkdown value":  "crow://add-card?title=a&newMarkdown=yes",
		"url and link":       "crow://add-card?url=https%3A%2F%2Fx.test&link=" + pct("linkage://open?id=53BAE4F1-3F1A-446A-85B3-865CB83DA928"),
		"non-http url":       "crow://add-card?url=file%3A%2F%2F%2Ftmp%2Fx",
		"staged combined":    "crow://add-card?staged=8a1b2c3d-4e5f-6071-8293-a4b5c6d7e8f9&title=a",
		"bad staged token":   "crow://add-card?staged=nope",
		"missing value":      "crow://add-card?title",
		"wrong host":         "crow://add-board?title=a",
		"wrong scheme":       "https://add-card?title=a",
		"malformed escape":   "crow://add-card?title=%zz",
	}
	for name, raw := range cases {
		if _, err := ParseURL(raw, nil); err == nil {
			t.Errorf("%s: expected a parse error", name)
		}
	}
}

func TestParseURLTrimsAndDefaults(t *testing.T) {
	parsed, err := ParseURL("crow://add-card?title=%20%20&origin=%20Alfred%20&url=https%3A%2F%2Fexample.test%2Fa&requestId=case-Sensitive", nil)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Request.Title != "" || parsed.Request.Origin != "Alfred" {
		t.Errorf("request = %#v, want whitespace-only title missing and trimmed origin", parsed.Request)
	}
	if parsed.Request.SourceURL != "https://example.test/a" {
		t.Errorf("source url = %q", parsed.Request.SourceURL)
	}
	if parsed.Request.RequestID != "case-Sensitive" {
		t.Errorf("request id = %q, want case preserved", parsed.Request.RequestID)
	}
	if parsed.Request.NewMarkdown {
		t.Error("newMarkdown defaulted true")
	}
}

func TestCanonicalPayloadKeepsLegacyShapeAndIncludesNewFields(t *testing.T) {
	legacy := Request{Title: " T ", Origin: " Alfred ", RawLink: "linkage://open?id=A", RequestID: "x"}
	wantLegacy := "T\x1fAlfred\x1flinkage://open?id=A\x1ffalse"
	if got := legacy.CanonicalPayload(); got != wantLegacy {
		t.Errorf("legacy payload = %q, want %q", got, wantLegacy)
	}
	extended := Request{Title: "T", Body: "Body", SourceURL: "https://e.test", Attachments: []AttachmentDescriptor{{Name: "a.png", ByteCount: 12, Digest: "abc"}}}
	wantExtended := "T\x1f\x1f\x1ffalse\x1fBody\x1fhttps://e.test\x1fa.png\x1e12\x1eabc"
	if got := extended.CanonicalPayload(); got != wantExtended {
		t.Errorf("extended payload = %q, want %q", got, wantExtended)
	}
	if !(Request{}).MissingTitle() || (Request{Title: "x"}).MissingTitle() {
		t.Error("missing title detection is wrong")
	}
	if got := (Request{Link: &linkage.OpenReference{Title: "Linked"}}).EffectiveTitle(); got != "Linked" {
		t.Errorf("effective title = %q, want Linkage metadata", got)
	}
}

func TestLoadStagedValidatesManifestFilesAndLimits(t *testing.T) {
	root := t.TempDir()
	token := "8a1b2c3d-4e5f-6071-8293-a4b5c6d7e8f9"
	files := writeStaged(t, root, token, Manifest{
		Version: 1, Title: "Reading", Origin: "", Body: "Text", URL: "https://example.test/a",
		Files: []StagedFile{{Name: "image.png", File: "1-image.png"}},
	}, map[string]string{"1-image.png": "image-bytes"})
	resolved, err := LoadStaged(token, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Request.Title != "Reading" || resolved.Request.Origin != "Alfred" {
		t.Errorf("request = %#v, want Alfred default", resolved.Request)
	}
	if len(resolved.Files) != 1 || resolved.Files[0].Name != "image.png" || !resolved.Files[0].IsImage {
		t.Errorf("files = %#v", resolved.Files)
	}
	sum := sha256.Sum256([]byte(files["1-image.png"]))
	if resolved.Files[0].Digest != hex.EncodeToString(sum[:]) {
		t.Errorf("digest = %q", resolved.Files[0].Digest)
	}
	if resolved.Request.Attachments[0].Name != "image.png" || resolved.Request.Attachments[0].ByteCount != int64(len("image-bytes")) {
		t.Errorf("descriptors = %#v", resolved.Request.Attachments)
	}
}

func TestLoadStagedRejectsTraversalSymlinkMissingDuplicateAndOversize(t *testing.T) {
	root := t.TempDir()
	token := "8a1b2c3d-4e5f-6071-8293-a4b5c6d7e8f9"
	cases := []struct {
		name     string
		manifest Manifest
		extra    func(dir string)
	}{
		{"traversal", Manifest{Version: 1, Title: "x", Files: []StagedFile{{Name: "x", File: "../escape"}}}, nil},
		{"duplicate", Manifest{Version: 1, Title: "x", Files: []StagedFile{{Name: "a", File: "a"}, {Name: "b", File: "a"}}}, func(dir string) { _ = os.WriteFile(filepath.Join(dir, "a"), []byte("x"), 0o600) }},
		{"missing", Manifest{Version: 1, Title: "x", Files: []StagedFile{{Name: "gone", File: "gone"}}}, nil},
		{"symlink", Manifest{Version: 1, Title: "x", Files: []StagedFile{{Name: "link", File: "link"}}}, func(dir string) { _ = os.Symlink(filepath.Join(dir, "real"), filepath.Join(dir, "link")) }},
		{"wrong version", Manifest{Version: 2, Title: "x"}, nil},
		{"too many files", Manifest{Version: 1, Title: "x", Files: manyFiles(MaxFiles + 1)}, nil},
		{"body and both", Manifest{Version: 1, Title: "x", URL: "https://e.test", Link: "linkage://open?id=53BAE4F1-3F1A-446A-85B3-865CB83DA928"}, nil},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			captureRoot := t.TempDir()
			writeStaged(t, captureRoot, token, test.manifest, map[string]string{})
			if test.extra != nil {
				test.extra(filepath.Join(captureRoot, token))
			}
			if _, err := LoadStaged(token, captureRoot, nil); err == nil {
				t.Fatal("expected staged validation to fail")
			}
		})
	}
	if _, err := LoadStaged("not-a-uuid", root, nil); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("invalid token error = %v", err)
	}
	if _, err := LoadStaged(token, root, nil); err == nil {
		t.Error("missing staging root succeeded")
	}
}

func TestImporterCopiesAllOrNothingPreservesOriginalsAndNamesDistinctPaths(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "a.png")
	second := filepath.Join(dir, "sub", "a.png")
	if err := os.MkdirAll(filepath.Dir(second), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(first, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, []byte("two"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(dir, "store")
	importer := Importer{Root: store}
	files := []StagedAttachment{
		{Name: "a.png", Path: first, ByteCount: 3, Digest: digest("one"), IsImage: true},
		{Name: "a.png", Path: second, ByteCount: 3, Digest: digest("two"), IsImage: true},
	}
	attachments, err := importer.Import(files, "batch")
	if err != nil {
		t.Fatal(err)
	}
	if len(attachments) != 2 || attachments[0].Path == attachments[1].Path {
		t.Fatalf("attachments = %#v, want distinct durable paths", attachments)
	}
	if data, _ := os.ReadFile(attachments[0].Path); string(data) != "one" {
		t.Errorf("first copy = %q", data)
	}
	if data, _ := os.ReadFile(first); string(data) != "one" {
		t.Error("original was modified")
	}

	bad := append([]StagedAttachment{}, files...)
	bad[1].Digest = "wrong"
	if _, err := importer.Import(bad, "bad-batch"); err == nil {
		t.Fatal("a bad digest succeeded")
	}
	if _, err := os.Stat(filepath.Join(store, "bad-batch")); !errors.Is(err, os.ErrNotExist) {
		t.Error("a partial attachment batch was left behind")
	}
}

func TestDefaultRootsHonorOverridesAndPlatformDefaults(t *testing.T) {
	env := func(values map[string]string) func(string) string {
		return func(key string) string { return values[key] }
	}
	staging, err := DefaultStagingRoot(env(map[string]string{"CROW_CAPTURE_STAGING": "/tmp/stage"}), "darwin")
	if err != nil || staging != "/tmp/stage" {
		t.Errorf("staging = %q, %v", staging, err)
	}
	attachments, err := DefaultAttachmentsRoot(env(map[string]string{"CROW_CAPTURE_ATTACHMENTS": "/tmp/att"}), "darwin")
	if err != nil || attachments != "/tmp/att" {
		t.Errorf("attachments = %q, %v", attachments, err)
	}
	linux, err := DefaultStagingRoot(env(map[string]string{"XDG_STATE_HOME": "/tmp/state"}), "linux")
	if err != nil || linux != "/tmp/state/crow/capture-staging" {
		t.Errorf("linux staging = %q, %v", linux, err)
	}
	linuxAttachments, err := DefaultAttachmentsRoot(env(map[string]string{"XDG_STATE_HOME": "/tmp/state"}), "linux")
	if err != nil || linuxAttachments != "/tmp/state/crow/capture-attachments" {
		t.Errorf("linux attachments = %q, %v", linuxAttachments, err)
	}
}

func TestBackingAndBoardTextPreserveBodyLinkAttachmentsAndOrigin(t *testing.T) {
	item := Item{
		Title: "Reading", Body: "Selected\ntext", SourceURL: "https://example.test/a",
		Attachments: []Attachment{{Name: "a].png", Path: "/tmp/with space.png", IsImage: true}},
		Origin:      "Alfred",
	}
	text := BackingText(item)
	for _, want := range []string{"# Reading", "Selected\ntext", "[example.test](https://example.test/a)", "![a\\].png](<file:///tmp/with%20space.png>)", "Origin: Alfred"} {
		if !strings.Contains(text, want) {
			t.Errorf("backing text missing %q:\n%s", want, text)
		}
	}
	board := BoardTaskText(item)
	for _, want := range []string{"Reading", "Selected", "https://example.test/a", "Origin: Alfred"} {
		if !strings.Contains(board, want) {
			t.Errorf("board text missing %q:\n%s", want, board)
		}
	}
}

func writeStaged(t *testing.T, root, token string, manifest Manifest, files map[string]string) map[string]string {
	t.Helper()
	dir := filepath.Join(root, token)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ManifestName), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return files
}

func manyFiles(count int) []StagedFile {
	result := make([]StagedFile, count)
	for index := range result {
		result[index] = StagedFile{Name: "f", File: "f"}
	}
	return result
}

func digest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func pct(value string) string {
	return strings.NewReplacer("%", "%25", ":", "%3A", "/", "%2F", "?", "%3F", "&", "%26", "=", "%3D").Replace(value)
}

func TestNoteContentWritesAllAvailableMetadataAsValidFrontMatter(t *testing.T) {
	item := Item{
		Title: "Plan: launch / follow-up", Origin: "Alfred", Body: "Selected text #launch #screens",
		SourceURL: "https://example.test/a", RawLink: "linkage://open?id=53BAE4F1-3F1A-446A-85B3-865CB83DA928",
		RequestID: "req-1", CapturedAt: linkage.Time{Time: time.Date(2026, 12, 17, 9, 30, 0, 0, time.UTC)},
		Attachments: []Attachment{{ID: "a", Name: "a.png", Path: "/tmp/a.png", ByteCount: 3, IsImage: true}},
	}
	content, err := NoteContent(item)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(content, "---\n") || !strings.Contains(content, "\n---\n") {
		t.Fatalf("missing frontmatter:\n%s", content)
	}
	var parsed map[string]any
	end := strings.Index(content[4:], "\n---")
	if err := yaml.Unmarshal([]byte(content[4:4+end]), &parsed); err != nil {
		t.Fatalf("frontmatter is not valid YAML: %v\n%s", err, content)
	}
	if parsed["title"] != item.Title || parsed["origin"] != "Alfred" || parsed["source_url"] != item.SourceURL || parsed["link"] != item.RawLink || parsed["request_id"] != "req-1" {
		t.Fatalf("frontmatter = %#v", parsed)
	}
	if parsed["captured"] != "2026-12-17T09:30:00Z" {
		t.Fatalf("captured = %#v", parsed["captured"])
	}
	tags, ok := parsed["tags"].([]any)
	if !ok || len(tags) != 2 || tags[0] != "launch" || tags[1] != "screens" {
		t.Fatalf("tags = %#v", parsed["tags"])
	}
	attachments, ok := parsed["attachments"].([]any)
	if !ok || len(attachments) != 1 {
		t.Fatalf("attachments = %#v", parsed["attachments"])
	}
	if !strings.Contains(content, "# Plan: launch / follow-up") || !strings.Contains(content, "Selected text") {
		t.Fatalf("body lost title or description:\n%s", content)
	}
}
