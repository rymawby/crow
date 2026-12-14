package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crow/tui/internal/linkage"
	"crow/tui/internal/workspace"
)

type linkFakeClipboard struct {
	text   string
	writes []string
}

func (f *linkFakeClipboard) ReadText() (string, error) { return f.text, nil }
func (f *linkFakeClipboard) WriteText(text string) error {
	f.writes = append(f.writes, text)
	f.text = text
	return nil
}

type linkFakeCapturer struct {
	reference linkage.Reference
	err       error
}

func (f linkFakeCapturer) CaptureFrontmost() (linkage.Reference, error) {
	return f.reference, f.err
}

type linkFakeResolver struct {
	path string
	err  error
}

func (f linkFakeResolver) ResolveBookmark(string) (string, error) { return f.path, f.err }

func TestLinkCaptureRecordsUUIDAndAppliesActions(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "report.pdf")
	if err := os.WriteFile(file, []byte("pdf"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := testEnv(dir)
	clipboard := &linkFakeClipboard{}
	env.Clipboard = clipboard
	env.Capturer = linkFakeCapturer{reference: linkage.Reference{PluginID: "finder", Payload: map[string]string{"path": file}}}
	code, out, errOut := run(t, env, "link", "capture", "--action", "copyMarkdown", "--json")
	if code != 0 {
		t.Fatalf("capture code/out/err = %d/%q/%q", code, out, errOut)
	}
	if len(clipboard.writes) != 1 || !strings.Contains(clipboard.writes[0], "linkage://open?id=") || !strings.Contains(clipboard.writes[0], "report.pdf") {
		t.Errorf("clipboard = %v", clipboard.writes)
	}
	var payload struct {
		Entry linkage.Entry `json:"entry"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(payload.Entry.ID, "-") || payload.Entry.Reference.PluginID != "finder" {
		t.Errorf("entry = %#v", payload.Entry)
	}
	if len(payload.Entry.LinkedIDs) != 0 {
		t.Errorf("loops = %v", payload.Entry.LinkedIDs)
	}
	if _, err := os.Stat(filepath.Join(dir, "workspace.json")); err != nil {
		t.Errorf("workspace was not written: %v", err)
	}
}

func TestLinkCaptureReportsMissingAdapterAndPlugin(t *testing.T) {
	dir := t.TempDir()
	env := testEnv(dir)
	code, _, errOut := run(t, env, "link", "capture")
	if code == 0 || !strings.Contains(errOut, "CROW_LINKAGE_CAPTURE_CMD") {
		t.Errorf("no adapter code/err = %d/%q", code, errOut)
	}
	env.Capturer = linkFakeCapturer{err: linkage.ErrNoPlugin}
	code, _, errOut = run(t, env, "link", "capture")
	if code == 0 || !strings.Contains(errOut, "plugin") {
		t.Errorf("no plugin code/err = %d/%q", code, errOut)
	}
}

func TestLinkStoreDefaultCopiesLinkageAndPathReferences(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "note.md")
	if err := os.WriteFile(file, []byte("# note"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := testEnv(dir)
	clipboard := &linkFakeClipboard{}
	env.Clipboard = clipboard
	code, out, errOut := run(t, env, "link", "store", "--url", "https://example.test/a?b=c", "--title", "An Article")
	if code != 0 {
		t.Fatalf("store code/out/err = %d/%q/%q", code, out, errOut)
	}
	if len(clipboard.writes) != 1 || !strings.HasPrefix(clipboard.writes[0], "linkage://open?id=") {
		t.Errorf("clipboard = %v", clipboard.writes)
	}
	code, out, _ = run(t, env, "link", "list", "--json")
	if code != 0 || !strings.Contains(out, "https://example.test/a?b=c") {
		t.Errorf("list = %q", out)
	}
	code, _, errOut = run(t, env, "link", "store", "--path", file, "--action", "copyFile")
	if code != 0 {
		t.Fatalf("path store code/err = %d/%q", code, errOut)
	}
	if last := clipboard.writes[len(clipboard.writes)-1]; !strings.HasPrefix(last, "file://") || !strings.HasSuffix(last, "note.md") {
		t.Errorf("file clipboard = %q", last)
	}
	code, _, _ = run(t, env, "link", "store", "--url", "https://example.test", "--action", "copyFolder")
	if code == 0 {
		t.Error("store accepted a Finder-only action for a URL")
	}
}

func TestLinkLoopRelinkPrefsAndURLStore(t *testing.T) {
	dir := t.TempDir()
	env := testEnv(dir)
	clipboard := &linkFakeClipboard{}
	env.Clipboard = clipboard
	if code, _, errOut := run(t, env, "link", "store", "--url", "https://a.test"); code != 0 {
		t.Fatalf("first store: %s", errOut)
	}
	clipboard.text = clipboard.writes[len(clipboard.writes)-1]
	if code, _, errOut := run(t, env, "link", "store", "--url", "https://b.test"); code != 0 {
		t.Fatalf("second store: %s", errOut)
	}
	ws, err := loadWorkspaceForTest(env)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws.LinkageEntries) != 2 {
		t.Fatalf("entries = %#v", ws.LinkageEntries)
	}
	var firstID string
	for _, entry := range ws.LinkageEntries {
		if entry.Reference.Payload["url"] == "https://a.test" {
			firstID = entry.ID
		}
	}
	if code, out, errOut := run(t, env, "link", "loop", firstID); code != 0 {
		t.Fatalf("loop code/out/err = %d/%q/%q", code, out, errOut)
	}
	ws, _ = loadWorkspaceForTest(env)
	if !strings.Contains(ws.LinkageEntries[0].ID+ws.LinkageEntries[1].ID, firstID) {
		t.Errorf("entries = %#v", ws.LinkageEntries)
	}
	looped := 0
	for _, entry := range ws.LinkageEntries {
		looped += len(entry.LinkedIDs)
	}
	if looped != 2 {
		t.Errorf("loops = %#v, want both directions", ws.LinkageEntries)
	}

	oldFile := filepath.Join(dir, "old.md")
	if err := os.WriteFile(oldFile, []byte("# old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := run(t, env, "link", "store", "--path", oldFile, "--action", "copyLinkage"); code != 0 {
		t.Fatalf("find store: %s", errOut)
	}
	ws, _ = loadWorkspaceForTest(env)
	var finderID string
	for _, entry := range ws.LinkageEntries {
		if entry.Reference.PluginID == "finder" {
			finderID = entry.ID
		}
	}
	missingID := "B3B2C1D0-0000-0000-0000-000000000009"
	if code, _, _ := run(t, env, "link", "relink", missingID, "--path", filepath.Join(dir, "x.md")); code == 0 {
		t.Error("relink accepted an unknown entry")
	}
	newFile := filepath.Join(dir, "current.md")
	if err := os.WriteFile(newFile, []byte("# current"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := run(t, env, "link", "relink", finderID, "--path", newFile); code != 0 {
		t.Fatalf("relink: %s", errOut)
	}

	ws, _ = loadWorkspaceForTest(env)
	ws.LinkageActionHotkey = &linkage.Hotkey{KeyCode: 8, ModifierFlagsRaw: 1<<17 | 1<<20}
	ws.LinkageHistoryHotkey = &linkage.Hotkey{KeyCode: 0x25, ModifierFlagsRaw: 1<<17 | 1<<20}
	if err := ws.Save(env.Getenv("CROW_WORKSPACE_PATH")); err != nil {
		t.Fatal(err)
	}
	code, out, _ := run(t, env, "link", "prefs", "--agent")
	if code != 0 || !strings.Contains(out, "--capture-keycode 8") || !strings.Contains(out, "--history-keycode 37") {
		t.Errorf("agent prefs = %q", out)
	}
	code, out, _ = run(t, env, "link", "prefs", "--json")
	if code != 0 || !strings.Contains(out, "actionHotkey") {
		t.Errorf("json prefs = %q", out)
	}
	code, out, _ = run(t, env, "link", "prefs", "--agent-json")
	if code != 0 || !strings.Contains(out, "\"captureKeyCode\": 8") || !strings.Contains(out, "\"historyKeyCode\": 37") {
		t.Errorf("agent-json prefs = %q", out)
	}

	code, out, errOut := run(t, env, "handle-url", "linkage://store?url=https%3A%2F%2Fc.test&title=C")
	if code != 0 {
		t.Fatalf("store URL code/out/err = %d/%q/%q", code, out, errOut)
	}
	if last := clipboard.writes[len(clipboard.writes)-1]; !strings.HasPrefix(last, "linkage://open?id=") {
		t.Errorf("store URL clipboard = %q", last)
	}
}

func TestHandleURLCaptureAndBookmarkOpen(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "moved.pdf")
	if err := os.WriteFile(file, []byte("pdf"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := testEnv(dir)
	clipboard := &linkFakeClipboard{}
	env.Clipboard = clipboard
	env.Capturer = linkFakeCapturer{reference: linkage.Reference{PluginID: "url", Payload: map[string]string{"url": "https://capture.test", "title": "Capture"}}}
	code, out, errOut := run(t, env, "handle-url", "linkage://capture?action=copyLinkage")
	if code != 0 {
		t.Fatalf("capture code/out/err = %d/%q/%q", code, out, errOut)
	}
	if len(clipboard.writes) != 1 || !strings.HasPrefix(clipboard.writes[0], "linkage://open?id=") {
		t.Errorf("clipboard = %v", clipboard.writes)
	}

	ws, err := loadWorkspaceForTest(env)
	if err != nil {
		t.Fatal(err)
	}
	entry := linkage.Entry{
		ID:           "53BAE4F1-3F1A-446A-85B3-865CB83DA928",
		Reference:    linkage.Reference{PluginID: "finder", Payload: map[string]string{"path": filepath.Join(dir, "old.pdf"), "bookmark": "Ym9va21hcms="}},
		LastCopiedAt: linkage.Time{},
	}
	ws.LinkageEntries = append(ws.LinkageEntries, entry)
	if err := ws.Save(env.Getenv("CROW_WORKSPACE_PATH")); err != nil {
		t.Fatal(err)
	}
	opener := &fakeOpener{}
	env.Opener = opener
	env.Bookmarks = linkFakeResolver{path: file}
	code, _, errOut = run(t, env, "handle-url", "linkage://open?id="+entry.ID)
	if code != 0 || len(opener.calls) != 1 || opener.calls[0] != "path:"+file {
		t.Errorf("open code/calls/err = %d/%v/%q", code, opener.calls, errOut)
	}
}

func loadWorkspaceForTest(env Env) (*workspace.Workspace, error) {
	path, err := workspacePath(env)
	if err != nil {
		return nil, err
	}
	return workspace.Load(path)
}
