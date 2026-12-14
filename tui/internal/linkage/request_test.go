package linkage

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseURLCoversOpenCaptureStoreAndHistory(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "note.md")
	if err := os.WriteFile(file, []byte("# n"), 0o600); err != nil {
		t.Fatal(err)
	}

	open, err := ParseURL("linkage://open?id=" + testUUID)
	if err != nil || open.Kind != KindOpen || open.Lookup.ID != testUUID {
		t.Fatalf("open = %#v, %v", open, err)
	}

	plain, err := ParseURL("linkage://capture")
	if err != nil || plain.Kind != KindCapture || plain.HasAction {
		t.Fatalf("capture = %#v, %v", plain, err)
	}
	action, err := ParseURL("linkage://capture?action=copyMarkdown")
	if err != nil || !action.HasAction || action.Action != ActionCopyMarkdown {
		t.Fatalf("capture action = %#v, %v", action, err)
	}

	storeURL, err := ParseURL("linkage://store?url=" + url.PathEscape("https://example.test/a?b=c") + "&title=An%20Article&action=copyLinkage")
	if err != nil || storeURL.Kind != KindStore || storeURL.Title != "An Article" || storeURL.Reference == nil || storeURL.Reference.PluginID != "url" {
		t.Fatalf("store url = %#v, %v", storeURL, err)
	}
	if got := storeURL.Reference.Payload["url"]; got != "https://example.test/a?b=c" {
		t.Errorf("stored url = %q", got)
	}
	storePath, err := ParseURL("linkage://store?path=" + url.PathEscape(file))
	if err != nil || storePath.Reference == nil || storePath.Reference.PluginID != "finder" || storePath.Reference.Payload["path"] != file {
		t.Fatalf("store path = %#v, %v", storePath, err)
	}
	outlook, err := ParseURL("linkage://store?url=" + url.PathEscape("outlook://message/1") + "&title=Re%3A%20Project")
	if err != nil || outlook.Reference.PluginID != "outlook" || outlook.Reference.Payload["subject"] != "Re: Project" {
		t.Fatalf("outlook store = %#v, %v", outlook, err)
	}

	history, err := ParseURL("linkage://history")
	if err != nil || history.Kind != KindHistory {
		t.Fatalf("history = %#v, %v", history, err)
	}
}

func TestParseURLRejectsUnknownShapesAndActions(t *testing.T) {
	cases := []string{
		"linkage://capture?action=nope",
		"linkage://capture?path=/tmp/a",
		"linkage://store",
		"linkage://store?url=https%3A%2F%2Fa.test&path=/tmp/a",
		"linkage://store?url=https%3A%2F%2Fa.test&action=copyFolder&title=T",
		"linkage://history?action=copyLinkage",
		"linkage://history#fragment",
		"linkage://elsewhere",
		"linkage://open?id=" + testUUID + "&url=https%3A%2F%2Fa.test",
	}
	for _, raw := range cases {
		if _, err := ParseURL(raw); err == nil {
			t.Errorf("%s parsed without an error", raw)
		}
	}
}

func TestURLBuildersRoundTrip(t *testing.T) {
	if got := MakeCaptureURL(ActionCopyMarkdown, true); got != "linkage://capture?action=copyMarkdown" {
		t.Errorf("capture URL = %q", got)
	}
	if got := MakeCaptureURL("", false); got != "linkage://capture" {
		t.Errorf("plain capture URL = %q", got)
	}
	if got := MakeHistoryURL(); got != "linkage://history" {
		t.Errorf("history URL = %q", got)
	}
	raw := MakeStoreURL(Reference{PluginID: "url", Payload: map[string]string{"url": "https://example.test/a?b=c"}}, "A Title", ActionCopyLinkage, true)
	parsed, err := ParseURL(raw)
	if err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	if parsed.Reference.Payload["url"] != "https://example.test/a?b=c" || parsed.Title != "A Title" || parsed.Action != ActionCopyLinkage {
		t.Errorf("round trip = %#v", parsed)
	}
	if !strings.Contains(raw, "https%3A%2F%2Fexample.test") {
		t.Errorf("store URL was not escaped: %s", raw)
	}
}
