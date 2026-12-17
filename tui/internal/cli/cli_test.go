package cli

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCaptureCommandCommitsRejectsIncompleteAndIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	env := testEnv(dir)
	code, out, errOut := run(t, env, "capture", "--title", "Reading", "--origin", "Alfred", "--body", "Selected", "--request-id", "alfred-001", "--json")
	if code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errOut)
	}
	var result map[string]any
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("json = %s: %v", out, err)
	}
	if result["created"] != true {
		t.Errorf("result = %#v", result)
	}
	code, out, _ = run(t, env, "capture", "--title", "Reading", "--origin", "Alfred", "--body", "Selected", "--request-id", "alfred-001")
	if code != 0 || !strings.Contains(out, "already exists") {
		t.Errorf("repeat code/out = %d/%q", code, out)
	}
	code, _, errOut = run(t, env, "capture", "--body", "No title", "--request-id", "missing-1")
	if code != 2 || !strings.Contains(errOut, "title") {
		t.Errorf("incomplete code/stderr = %d/%q", code, errOut)
	}
	code, out, _ = run(t, env, "inbox", "list", "--json")
	if code != 0 {
		t.Fatalf("list code = %d", code)
	}
	var listed struct {
		Active  []map[string]any `json:"active"`
		Pending []map[string]any `json:"pending"`
	}
	if err := json.Unmarshal([]byte(out), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Active) != 1 || len(listed.Pending) != 1 {
		t.Errorf("listed = %#v", listed)
	}
	pendingID, _ := listed.Pending[0]["id"].(string)
	code, _, errOut = run(t, env, "capture", "--resume", pendingID, "--title", "Finished")
	if code != 0 {
		t.Fatalf("resume code = %d, %s", code, errOut)
	}
}

func TestInboxFileWorkflowAndBoardCommands(t *testing.T) {
	dir := t.TempDir()
	env := testEnv(dir)
	folder := filepath.Join(dir, "inbox")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run(t, env, "capture", "--title", "Reading", "--body", "Selected", "--json")
	if code != 0 {
		t.Fatalf("capture code = %d, %s", code, errOut)
	}
	var captured map[string]any
	_ = json.Unmarshal([]byte(out), &captured)
	id, _ := captured["id"].(string)
	code, out, errOut = run(t, env, "inbox", "file", id, "--workflow", "work", "--folder", folder)
	if code != 0 || !strings.Contains(out, "Work") {
		t.Fatalf("file code/out/err = %d/%q/%q", code, out, errOut)
	}
	if item, _ := captured["item"].(map[string]any); item == nil || item["notePath"] == "" {
		t.Errorf("capture did not create/retain its Markdown note: %#v", captured)
	}

	board := filepath.Join(dir, "Board.md")
	if err := os.WriteFile(board, []byte("---\nkanban-plugin: board\n---\n## To do\n- [ ] Existing\n## Done\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = run(t, env, "capture", "--title", "Board item", "--json")
	if code != 0 {
		t.Fatalf("capture code = %d, %s", code, errOut)
	}
	_ = json.Unmarshal([]byte(out), &captured)
	id, _ = captured["id"].(string)
	code, out, errOut = run(t, env, "inbox", "file", id, "--board", board, "--column", "2", "--folder", folder)
	if code != 0 {
		t.Fatalf("board file code = %d, out %q err %q", code, out, errOut)
	}
	data, _ := os.ReadFile(board)
	if !strings.Contains(string(data), "## Done\n- [ ] [[Board item]]") {
		t.Errorf("board = %q", data)
	}
	if _, err := os.Stat(filepath.Join(dir, "Board item.md")); err != nil {
		t.Errorf("Crow-owned note was not moved beside the board: %v", err)
	}
	code, _, _ = run(t, env, "inbox", "file", id, "--board", board, "--column", "2")
	if code == 0 {
		t.Error("filing an already filed card succeeded")
	}
}

func TestLinkImportListAndOpenUseInjectedAdapter(t *testing.T) {
	dir := t.TempDir()
	env := testEnv(dir)
	file := filepath.Join(dir, "report.pdf")
	if err := os.WriteFile(file, []byte("pdf"), 0o600); err != nil {
		t.Fatal(err)
	}
	history, _ := json.Marshal([]map[string]any{{
		"id":           "53BAE4F1-3F1A-446A-85B3-865CB83DA928",
		"reference":    map[string]any{"pluginID": "finder", "payload": map[string]string{"path": file}},
		"lastCopiedAt": 0,
		"linkedIDs":    []string{},
	}})
	plist := `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>linkHistory.entries.v3</key><data>` +
		base64.StdEncoding.EncodeToString(history) + `</data></dict></plist>`
	plistPath := filepath.Join(dir, "prefs.plist")
	if err := os.WriteFile(plistPath, []byte(plist), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run(t, env, "link", "import", "--plist", plistPath)
	if code != 0 || !strings.Contains(out, "1") {
		t.Fatalf("import code/out/err = %d/%q/%q", code, out, errOut)
	}
	code, out, _ = run(t, env, "link", "list", "--json")
	if code != 0 {
		t.Fatalf("list code = %d", code)
	}
	var listed struct {
		Entries []map[string]any `json:"entries"`
	}
	_ = json.Unmarshal([]byte(out), &listed)
	if len(listed.Entries) != 1 {
		t.Errorf("entries = %#v", listed)
	}
	opener := &fakeOpener{}
	env.Opener = opener
	code, _, errOut = run(t, env, "link", "open", "53BAE4F1-3F1A-446A-85B3-865CB83DA928")
	if code != 0 || len(opener.calls) != 1 || opener.calls[0] != "path:"+file {
		t.Errorf("open code/calls/err = %d/%v/%q", code, opener.calls, errOut)
	}
	code, _, _ = run(t, env, "link", "open", "linkage://open?id=AAAAAAAA-0000-0000-0000-000000000000")
	if code == 0 || len(opener.calls) != 1 {
		t.Errorf("unavailable open code/calls = %d/%v", code, opener.calls)
	}
}

func TestMigrateNativeIsExplicitNonDestructiveAndRefusesOverwrite(t *testing.T) {
	dir := t.TempDir()
	env := testEnv(dir)
	source := filepath.Join(dir, "native.json")
	original := `{"files":[],"activeView":"All work"}`
	if err := os.WriteFile(source, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "terminal.json")
	code, _, errOut := run(t, env, "migrate-native", source, "--output", output, "--dry-run")
	if code != 0 {
		t.Fatalf("dry run code = %d, %s", code, errOut)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Error("dry run wrote the output")
	}
	code, out, errOut := run(t, env, "migrate-native", source, "--output", output, "--json")
	if code != 0 {
		t.Fatalf("migrate code = %d, %s", code, errOut)
	}
	if !strings.Contains(out, "\"files\"") {
		t.Errorf("report = %s", out)
	}
	if after, _ := os.ReadFile(source); string(after) != original {
		t.Error("the native source was modified")
	}
	code, _, _ = run(t, env, "migrate-native", source, "--output", output)
	if code == 0 {
		t.Error("migration overwrote an existing output without --force")
	}
	code, _, errOut = run(t, env, "migrate-native", source, "--output", output, "--force")
	if code != 0 {
		t.Errorf("force migrate code = %d, %s", code, errOut)
	}
	code, _, errOut = run(t, env, "migrate-native", source, "--output", source, "--force")
	if code == 0 {
		t.Error("migration was allowed to overwrite its native source")
	}
	if after, _ := os.ReadFile(source); string(after) != original {
		t.Error("the native source changed after a rejected self-migration")
	}
}

func TestHandleURLRoutesCrowAndLinkage(t *testing.T) {
	dir := t.TempDir()
	env := testEnv(dir)
	code, out, errOut := run(t, env, "handle-url", "crow://add-card?title=Handler")
	if code != 0 || !strings.Contains(out, "Captured to Inbox") {
		t.Fatalf("crow handle code/out/err = %d/%q/%q", code, out, errOut)
	}
	file := filepath.Join(dir, "report.pdf")
	if err := os.WriteFile(file, []byte("pdf"), 0o600); err != nil {
		t.Fatal(err)
	}
	history, _ := json.Marshal([]map[string]any{{
		"id":           "53BAE4F1-3F1A-446A-85B3-865CB83DA928",
		"reference":    map[string]any{"pluginID": "finder", "payload": map[string]string{"path": file}},
		"lastCopiedAt": 0,
	}})
	plist := `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>linkHistory.entries.v3</key><data>` +
		base64.StdEncoding.EncodeToString(history) + `</data></dict></plist>`
	plistPath := filepath.Join(dir, "prefs.plist")
	if err := os.WriteFile(plistPath, []byte(plist), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := run(t, env, "link", "import", "--plist", plistPath); code != 0 {
		t.Fatalf("import: %s", errOut)
	}
	opener := &fakeOpener{}
	env.Opener = opener
	code, _, errOut = run(t, env, "handle-url", "linkage://open?id=53BAE4F1-3F1A-446A-85B3-865CB83DA928")
	if code != 0 || len(opener.calls) != 1 {
		t.Errorf("linkage handle code/calls/err = %d/%v/%q", code, opener.calls, errOut)
	}
	code, _, _ = run(t, env, "handle-url", "file:///tmp/x")
	if code == 0 {
		t.Error("an unsupported scheme was accepted")
	}
	code, _, errOut = run(t, env, "handle-url", "linkage://history")
	if code == 0 || !strings.Contains(errOut, "ctrl+l") {
		t.Errorf("history code/stderr = %d/%q", code, errOut)
	}
}

func TestInvalidCaptureURLFailsWithoutCreatingAnything(t *testing.T) {
	dir := t.TempDir()
	env := testEnv(dir)
	code, _, errOut := run(t, env, "capture-url", "crow://add-card?board=Work")
	if code == 0 || !strings.Contains(errOut, "Inbox") {
		t.Errorf("code/stderr = %d/%q", code, errOut)
	}
}

type fakeOpener struct{ calls []string }

func (f *fakeOpener) OpenPath(path string) error { f.calls = append(f.calls, "path:"+path); return nil }
func (f *fakeOpener) OpenURL(url string) error   { f.calls = append(f.calls, "url:"+url); return nil }

func testEnv(dir string) Env {
	values := map[string]string{
		"CROW_WORKSPACE_PATH":      filepath.Join(dir, "workspace.json"),
		"CROW_CAPTURE_STAGING":     filepath.Join(dir, "staging"),
		"CROW_CAPTURE_ATTACHMENTS": filepath.Join(dir, "attachments"),
	}
	return Env{
		Stdout: &bytes.Buffer{},
		Stderr: &bytes.Buffer{},
		Stdin:  strings.NewReader(""),
		Getenv: func(key string) string { return values[key] },
		GOOS:   "linux",
	}
}

func run(t *testing.T, env Env, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	env.Stdout = &out
	env.Stderr = &errOut
	code := Run(args, env)
	return code, out.String(), errOut.String()
}
