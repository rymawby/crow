package ui

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/capture"
	"crow/tui/internal/linkage"
	"crow/tui/internal/locks"
	"crow/tui/internal/workspace"
)

func TestInboxShowsActiveAndFiledAndMovesToBoard(t *testing.T) {
	dir := t.TempDir()
	boardPath := filepath.Join(dir, "Board.md")
	if err := os.WriteFile(boardPath, []byte("---\nkanban-plugin: board\n---\n## To do\n## Work\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newLegacyTestModel(t, Options{})
	m.ws.RecordOpenBoard(boardPath, "Board")
	m.ws.CurrentBoardPath = boardPath
	m.ws.RecordRecentBoard(boardPath, "Board")
	item := m.ws.CommitCapture(capture.Request{Title: "Reading", Origin: "Alfred", Body: "Selected"}, "Reading", "", nil, nil, time.Unix(1, 0))
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	press(m, tea.KeyPressMsg{Code: 'i', Text: "i"})
	if m.screen != ScreenInbox {
		t.Fatalf("screen = %v, want Inbox", m.screen)
	}
	if view := m.View().Content; !strings.Contains(view, "Reading") || !strings.Contains(view, "Alfred") {
		t.Errorf("inbox view = %q", view)
	}
	m.openInboxActions()
	if selectActionById(t, m, "inbox-file:work") || selectActionById(t, m, "inbox-board:0") {
		t.Fatal("a terminal workflow-status destination is still offered in Inbox")
	}
	if !selectActionById(t, m, "inbox-move-board") {
		t.Fatal("the Move to board action was not offered")
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	typeText(m, "1")
	typeText(m, "2")
	if len(m.ws.ActiveInbox()) != 0 {
		t.Errorf("active = %#v", m.ws.ActiveInbox())
	}
	filed := m.ws.FiledInbox()
	if len(filed) != 1 || filed[0].DestinationLabel != "Board · Work" {
		t.Fatalf("filed = %#v", filed)
	}
	if got := readFile(t, boardPath); !strings.Contains(got, "## Work\n- [ ] Reading\n  Selected\n") {
		t.Errorf("board = %q", got)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyTab})
	if m.inboxTab != 1 {
		t.Errorf("inbox tab = %d", m.inboxTab)
	}
	if view := m.View().Content; !strings.Contains(view, "Work") {
		t.Errorf("filed view = %q", view)
	}
	_ = item
}

func TestInboxPendingCaptureIsRecoverableFromTheRow(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "inbox")
	m := newLegacyTestModel(t, Options{})
	m.ws.CaptureFolder = folder
	m.ws.AddPending(workspace.PendingCapture{
		ID:        "pending-1",
		Request:   capture.Request{Origin: "Alfred", Body: "Selected"},
		CreatedAt: linkage.Time{Time: time.Unix(1, 0)},
		Message:   "Enter a title for this Inbox capture.",
	})
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	press(m, tea.KeyPressMsg{Code: 'i', Text: "i"})
	rows := m.inboxRows()
	if len(rows) != 1 || rows[0].pending == nil {
		t.Fatalf("rows = %#v, want one pending row", rows)
	}
	if view := m.View().Content; !strings.Contains(view, "incomplete") {
		t.Errorf("inbox view does not show the incomplete capture: %q", view)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModePrompt || m.prompt == nil {
		t.Fatalf("mode/prompt = %v/%#v, want title prompt", m.mode, m.prompt)
	}
	if m.prompt.value != "" {
		t.Fatalf("title prompt prefilled with body text: %q", m.prompt.value)
	}
	m.prompt.value = "Recovered"
	typeText(m, "")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode == ModePrompt {
		t.Fatalf("prompt did not submit: %#v", m.prompt)
	}
	ws, err := workspace.Load(m.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws.ActiveInbox()) != 1 || ws.ActiveInbox()[0].Title != "Recovered" {
		t.Errorf("active = %#v", ws.ActiveInbox())
	}
	if len(ws.PendingCaptureList()) != 0 {
		t.Errorf("pending = %#v", ws.PendingCaptureList())
	}
}

func TestInboxCancellingPendingRequiresExplicitConfirmation(t *testing.T) {
	m := newLegacyTestModel(t, Options{})
	m.ws.AddPending(workspace.PendingCapture{ID: "pending-1", Request: capture.Request{Body: "Selected"}, CreatedAt: linkage.Time{Time: time.Unix(1, 0)}})
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	press(m, tea.KeyPressMsg{Code: 'i', Text: "i"})
	press(m, tea.KeyPressMsg{Code: 'x', Text: "x"})
	if m.confirm == nil {
		t.Fatal("cancel did not ask for confirmation")
	}
	press(m, tea.KeyPressMsg{Code: 'n', Text: "n"})
	if len(m.ws.PendingCaptureList()) != 1 {
		t.Error("cancelling with n removed the pending capture")
	}
	press(m, tea.KeyPressMsg{Code: 'x', Text: "x"})
	press(m, tea.KeyPressMsg{Code: 'y', Text: "y"})
	if len(m.ws.PendingCaptureList()) != 0 {
		t.Error("confirmed cancellation did not remove the pending capture")
	}
}

func TestInboxPendingNewMarkdownAsksForFolderThenCompletes(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "inbox")
	m := newLegacyTestModel(t, Options{})
	m.ws.AddPending(workspace.PendingCapture{
		ID:             "pending-note",
		Request:        capture.Request{NewMarkdown: true},
		CreatedAt:      linkage.Time{Time: time.Unix(1, 0)},
		RequiresFolder: true,
		Message:        "Choose a capture folder.",
	})
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	press(m, tea.KeyPressMsg{Code: 'i', Text: "i"})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.prompt == nil {
		t.Fatal("no title prompt")
	}
	m.prompt.value = "New note"
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.prompt == nil || m.prompt.kind != "capture-folder" {
		t.Fatalf("prompt = %#v, want a folder prompt", m.prompt)
	}
	m.prompt.value = folder
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	ws, err := workspace.Load(m.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws.ActiveInbox()) != 1 || ws.ActiveInbox()[0].NotePath == "" {
		t.Fatalf("active = %#v, want a note-backed capture", ws.ActiveInbox())
	}
	info, err := os.Stat(ws.ActiveInbox()[0].NotePath)
	if err != nil || info.Size() != 0 {
		t.Errorf("newMarkdown note = %v, %v; want empty", info, err)
	}
}

func TestInboxShowsInterruptedRequestReceiptsAndCanReleaseThem(t *testing.T) {
	m := newLegacyTestModel(t, Options{})
	m.ws.InboxRequests["interrupted"] = capture.RequestRecord{Payload: "x", State: capture.StateReserved}
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	press(m, tea.KeyPressMsg{Code: 'i', Text: "i"})
	rows := m.inboxRows()
	if len(rows) != 1 || rows[0].pending == nil || !rows[0].pending.Reserved {
		t.Fatalf("rows = %#v, want an interrupted row", rows)
	}
	if view := m.View().Content; !strings.Contains(view, "interrupted") {
		t.Errorf("view does not show the interrupted receipt: %q", view)
	}
	press(m, tea.KeyPressMsg{Code: 'x', Text: "x"})
	press(m, tea.KeyPressMsg{Code: 'y', Text: "y"})
	ws, err := workspace.Load(m.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws.InboxRequests) != 0 {
		t.Errorf("receipts = %#v, want released", ws.InboxRequests)
	}
}

func TestInboxBoardFilingRejectsAChangedRevision(t *testing.T) {
	dir := t.TempDir()
	boardPath := filepath.Join(dir, "Board.md")
	original := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Existing\n"
	if err := os.WriteFile(boardPath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newLegacyTestModel(t, Options{})
	if err := m.openBoard(boardPath, false); err != nil {
		t.Fatal(err)
	}
	item := m.ws.CommitCapture(capture.Request{Title: "Reading"}, "Reading", "", nil, nil, time.Unix(1, 0))
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	external := original + "- [ ] External\n"
	if err := os.WriteFile(boardPath, []byte(external), 0o600); err != nil {
		t.Fatal(err)
	}
	m.screen = ScreenInbox
	m.requestInboxFile(pendingFileTarget{itemID: item.ID, useBoard: true, boardPath: boardPath, columnIndex: 0})
	if got := readFile(t, boardPath); got != external {
		t.Errorf("a stale board revision was overwritten: %q", got)
	}
	if len(m.ws.ActiveInbox()) != 1 {
		t.Error("the active card was removed after a stale board filing")
	}
	if !strings.Contains(m.message, "changed on disk") {
		t.Errorf("message = %q, want a changed-on-disk explanation", m.message)
	}
}

func TestInboxBoardFilingIsBlockedByAnAdvisoryLock(t *testing.T) {
	dir := t.TempDir()
	boardPath := filepath.Join(dir, "Board.md")
	original := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Existing\n"
	if err := os.WriteFile(boardPath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newLegacyTestModel(t, Options{})
	if err := m.openBoard(boardPath, false); err != nil {
		t.Fatal(err)
	}
	item := m.ws.CommitCapture(capture.Request{Title: "Reading"}, "Reading", "", nil, nil, time.Unix(1, 0))
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	m.locks = []locks.Lock{{Path: boardPath, Owner: "fixture"}}
	m.screen = ScreenInbox
	m.requestInboxFile(pendingFileTarget{itemID: item.ID, useBoard: true, boardPath: boardPath, columnIndex: 0})
	if got := readFile(t, boardPath); got != original {
		t.Errorf("locked board was written: %q", got)
	}
	if len(m.ws.ActiveInbox()) != 1 {
		t.Error("the active card was removed after a blocked filing")
	}
	if !strings.Contains(m.message, "locked") {
		t.Errorf("message = %q, want a lock explanation", m.message)
	}
}

func TestLinkageHistoryImportsAndOpensThroughInjectedAdapter(t *testing.T) {
	dir := t.TempDir()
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
	t.Setenv("CROW_LINKAGE_PLIST", plistPath)
	opener := &uiFakeOpener{}
	m := newLegacyTestModel(t, Options{Opener: opener})
	press(m, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	if m.screen != ScreenLinkage {
		t.Fatalf("screen = %v, want Linkage", m.screen)
	}
	press(m, tea.KeyPressMsg{Code: 'i', Text: "i"})
	if len(m.ws.LinkageEntries) != 1 {
		t.Fatalf("entries = %#v", m.ws.LinkageEntries)
	}
	if view := m.View().Content; !strings.Contains(view, "report.pdf") {
		t.Errorf("linkage view = %q", view)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(opener.calls) != 1 || opener.calls[0] != "path:"+file {
		t.Errorf("calls = %v", opener.calls)
	}
}

func TestInboxAttachmentOpenIsOnlyAnExplicitAction(t *testing.T) {
	dir := t.TempDir()
	attachment := filepath.Join(dir, "a.png")
	if err := os.WriteFile(attachment, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	opener := &uiFakeOpener{}
	m := newLegacyTestModel(t, Options{Opener: opener})
	item := m.ws.CommitCapture(capture.Request{Title: "With file"}, "With file", "", nil, []capture.Attachment{{ID: "a", Name: "a.png", Path: attachment, ByteCount: 3, IsImage: true}}, time.Unix(1, 0))
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	press(m, tea.KeyPressMsg{Code: 'i', Text: "i"})
	if len(opener.calls) != 0 {
		t.Fatalf("opening Inbox dispatched %v", opener.calls)
	}
	m.openInboxActions()
	if !selectActionById(t, m, "inbox-attachment:0") {
		t.Fatal("the attachment action was not offered")
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(opener.calls) != 1 || opener.calls[0] != "path:"+attachment {
		t.Errorf("calls = %v", opener.calls)
	}
	_ = item
}

type uiFakeOpener struct{ calls []string }

func (f *uiFakeOpener) OpenPath(path string) error {
	f.calls = append(f.calls, "path:"+path)
	return nil
}
func (f *uiFakeOpener) OpenURL(url string) error { f.calls = append(f.calls, "url:"+url); return nil }
