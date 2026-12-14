package workspace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImportNativePreservesDataAndReportsUnresolvedRecords(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "existing.md")
	missing := filepath.Join(dir, "missing.md")
	if err := os.WriteFile(existing, []byte("# Existing\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	native := map[string]any{
		"files": []map[string]any{
			{"id": "7B8C9E42-2C75-4C2A-9340-9C4E4D0C0A11", "path": existing, "bookmark": "AQID", "override": "work"},
			{"id": "7B8C9E42-2C75-4C2A-9340-9C4E4D0C0A12", "path": missing, "bookmark": "BAUG"},
			{"id": "7B8C9E42-2C75-4C2A-9340-9C4E4D0C0A13", "path": "", "bookmark": "no-path"},
		},
		"vaults": []map[string]any{
			{"id": "7B8C9E42-2C75-4C2A-9340-9C4E4D0C0A14", "path": dir, "bookmark": "AQID"},
		},
		"openBoards":        []map[string]any{{"path": filepath.Join(dir, "Board.md"), "title": "Board"}},
		"currentBoardPath":  filepath.Join(dir, "Board.md"),
		"activeView":        "Work",
		"captureFolderPath": filepath.Join(dir, "inbox"),
		"filters":           []map[string]any{{"name": "Custom", "text": "x"}},
		"inboxItems": []map[string]any{{
			"id":                 "11111111-1111-4111-8111-111111111111",
			"title":              "Reading",
			"origin":             "Alfred",
			"rawLink":            "linkage://open?id=53BAE4F1-3F1A-446A-85B3-865CB83DA928",
			"reference":          map[string]any{"pluginID": "finder", "payload": map[string]string{"path": existing}},
			"referenceAvailable": true,
			"body":               "Selected",
			"sourceURL":          "https://example.test/a",
			"attachments":        []map[string]any{{"id": "att", "name": "a.png", "path": filepath.Join(dir, "lost.png"), "byteCount": 3, "isImage": true}},
			"capturedAt":         123456789,
			"requestID":          "alfred-1",
			"filedAt":            nil,
		}},
		"inboxRequests": map[string]any{
			"alfred-1": map[string]any{"payload": "Reading\x1fAlfred", "itemID": "11111111-1111-4111-8111-111111111111", "state": "active"},
		},
		"stagedCaptureTokens": map[string]string{"8a1b2c3d-4e5f-6071-8293-a4b5c6d7e8f9": "11111111-1111-4111-8111-111111111111"},
		"linkageEntries": []map[string]any{{
			"id":           "53BAE4F1-3F1A-446A-85B3-865CB83DA928",
			"reference":    map[string]any{"pluginID": "finder", "payload": map[string]string{"path": existing, "bookmark": "AQID"}},
			"lastCopiedAt": 123456789,
			"linkedIDs":    []string{"B3B2C1D0-0000-0000-0000-000000000001"},
		}},
		"linkageActionHotkey":  map[string]any{"keyCode": 8, "modifierFlagsRaw": 1048576},
		"linkageHistoryHotkey": map[string]any{"keyCode": 37, "modifierFlagsRaw": 1048576},
		"linkageLaunchAtLogin": true,
	}
	data, err := json.Marshal(native)
	if err != nil {
		t.Fatal(err)
	}
	before := append([]byte(nil), data...)

	imported, report, err := ImportNative(data)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(data) {
		t.Error("ImportNative modified its input")
	}
	if len(imported.Files) != 2 {
		t.Fatalf("files = %#v, want existing and missing paths, bookmark-only unresolved", imported.Files)
	}
	if imported.Files[0].ID != "7B8C9E42-2C75-4C2A-9340-9C4E4D0C0A11" || imported.Files[0].Bookmark != "AQID" {
		t.Errorf("first file = %#v, want preserved native id and bookmark", imported.Files[0])
	}
	if imported.Files[1].Path != missing {
		t.Errorf("missing-path membership was dropped: %#v", imported.Files)
	}
	if imported.CaptureFolder != filepath.Join(dir, "inbox") {
		t.Errorf("capture folder = %q", imported.CaptureFolder)
	}
	if len(imported.InboxItems) != 1 || len(imported.InboxItems[0].Attachments) != 1 {
		t.Fatalf("inbox = %#v", imported.InboxItems)
	}
	if imported.InboxItems[0].RequestID != "alfred-1" || imported.InboxItems[0].CapturedAt.IsZero() {
		t.Errorf("inbox item = %#v", imported.InboxItems[0])
	}
	if len(imported.LinkageEntries) != 1 || imported.LinkageEntries[0].ID != "53BAE4F1-3F1A-446A-85B3-865CB83DA928" || len(imported.LinkageEntries[0].LinkedIDs) != 1 {
		t.Errorf("linkage = %#v, want preserved UUID and loops", imported.LinkageEntries)
	}
	if imported.LinkageActionHotkey == nil || imported.LinkageActionHotkey.DisplayString() != "⌘C" {
		t.Errorf("hotkey = %#v", imported.LinkageActionHotkey)
	}
	if imported.LinkageLaunchAtLogin == nil || !*imported.LinkageLaunchAtLogin {
		t.Errorf("launch = %#v", imported.LinkageLaunchAtLogin)
	}
	if len(imported.InboxRequests) != 1 || len(imported.StagedCaptures) != 1 {
		t.Errorf("receipts = %#v / %#v", imported.InboxRequests, imported.StagedCaptures)
	}
	if report.Files != 2 || report.Vaults != 1 || report.Boards != 1 || report.Inbox != 1 || report.Linkage != 1 {
		t.Errorf("report = %#v", report)
	}
	joined := strings.Join(report.Unresolved, "\n")
	for _, want := range []string{"bookmark-only", "not found", "lost.png"} {
		if !strings.Contains(joined, want) {
			t.Errorf("unresolved report missing %q:\n%s", want, joined)
		}
	}
	if err := imported.Save(filepath.Join(dir, "terminal.json")); err != nil {
		t.Fatalf("imported workspace is not valid: %v", err)
	}
	reloaded, err := Load(filepath.Join(dir, "terminal.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.InboxItems) != 1 || len(reloaded.LinkageEntries) != 1 {
		t.Errorf("round trip lost inbox or linkage data: %#v / %#v", reloaded.InboxItems, reloaded.LinkageEntries)
	}
}

func TestImportNativeRejectsNonWorkspaceJSON(t *testing.T) {
	if _, _, err := ImportNative([]byte(`[]`)); err == nil {
		t.Fatal("an array was accepted as a native workspace")
	}
	if _, _, err := ImportNative([]byte(`{bad json`)); err == nil {
		t.Fatal("invalid JSON was accepted")
	}
}

func TestImportNativeDoesNotWriteTheSourceFile(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "native.json")
	data := []byte(`{"files":[],"activeView":"All work"}`)
	if err := os.WriteFile(source, data, 0o600); err != nil {
		t.Fatal(err)
	}
	read, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ImportNative(read); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(data) {
		t.Error("the native source was modified")
	}
}

func TestImportNativeRestoresSavedViewsAndRecentBoardOrder(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "First.md")
	second := filepath.Join(dir, "Second.md")
	for _, path := range []string{first, second} {
		if err := os.WriteFile(path, []byte("---\nkanban-plugin: board\n---\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	firstID, secondID := "C293C02E-9D8C-452B-8594-D05DFCFDEE01", "C293C02E-9D8C-452B-8594-D05DFCFDEE02"
	viewID := "C293C02E-9D8C-452B-8594-D05DFCFDEE03"
	data, err := json.Marshal(map[string]any{
		"files": []any{}, "activeView": secondID,
		"filters": []map[string]any{
			{"id": firstID, "name": "Review", "text": "ready", "parentView": "Work"},
			{"id": secondID, "name": "Review", "tags": []string{"screen", "launch"}, "requireAllTags": true},
		},
		"standaloneViews": []map[string]any{
			{"id": viewID, "name": "Open", "text": "pending", "board": map[string]any{"path": first}},
		},
		"recentBoards": []map[string]any{
			{"reference": map[string]any{"path": second, "name": "Newest"}, "lastOpened": 10},
			{"reference": map[string]any{"path": first, "name": "Older"}, "lastOpened": 5},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ws, _, err := ImportNative(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws.Filters) != 2 || ws.LastView != secondID || !ws.Filters[1].RequireAllTags || ws.Filters[0].ParentView != "Work" {
		t.Fatalf("named filters or the last view were lost: %+v, %q", ws.Filters, ws.LastView)
	}
	view, ok := ws.StandaloneView(viewID)
	if !ok || view.BoardPath != first || view.Text != "pending" {
		t.Fatalf("standalone view was lost: %+v", view)
	}
	if len(ws.RecentBoards) != 2 || ws.RecentBoards[0].Path != second || ws.RecentBoards[1].Path != first {
		t.Fatalf("recents were not kept in order: %+v", ws.RecentBoards)
	}
}

func TestImportNativeRejectsTerminalWorkspaceAsSource(t *testing.T) {
	if _, _, err := ImportNative([]byte(`{"schema":"crow.terminal.workspace.v1","files":[]}`)); err == nil {
		t.Fatal("terminal workspace was accepted as a native migration source")
	}
}
