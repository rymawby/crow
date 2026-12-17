package ingress

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"crow/tui/internal/capture"
	"crow/tui/internal/workspace"
)

func newService(t *testing.T) (Service, string) {
	t.Helper()
	dir := t.TempDir()
	service := Service{
		WorkspacePath:   filepath.Join(dir, "workspace.json"),
		StagingRoot:     filepath.Join(dir, "staging"),
		AttachmentsRoot: filepath.Join(dir, "attachments"),
		Now:             func() time.Time { return time.Unix(100, 0) },
	}
	if err := os.MkdirAll(service.StagingRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	return service, dir
}

func TestCaptureURLCommitsOnceAndRepeatResolvesExisting(t *testing.T) {
	service, _ := newService(t)
	raw := "crow://add-card?title=Reading&origin=Alfred&body=Selected&requestId=alfred-001"
	result, err := service.CaptureURL(raw)
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome.Created == false || result.Outcome.Item.Title != "Reading" || result.Outcome.Item.Body != "Selected" {
		t.Fatalf("result = %#v", result)
	}
	repeat, err := service.CaptureURL(raw)
	if err != nil {
		t.Fatal(err)
	}
	if repeat.Outcome.Created || repeat.Outcome.Item.ID != result.Outcome.Item.ID || !strings.Contains(repeat.Message, "already exists") {
		t.Errorf("repeat = %#v", repeat)
	}
	ws, err := workspace.Load(service.WorkspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws.ActiveInbox()) != 1 {
		t.Errorf("active inbox = %#v, want one", ws.ActiveInbox())
	}
}

func TestStagedCaptureImportsAttachmentsCleansStagingAndSurvivesRemoval(t *testing.T) {
	service, dir := newService(t)
	token := "8a1b2c3d-4e5f-6071-8293-a4b5c6d7e8f9"
	stagedDir := filepath.Join(service.StagingRoot, token)
	if err := os.MkdirAll(stagedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(dir, "original.png")
	if err := os.WriteFile(original, []byte("image"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stagedDir, "1-original.png"), []byte("image"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest := capture.Manifest{
		Version: 1, Title: "Image", Origin: "Alfred",
		Files: []capture.StagedFile{{Name: "original.png", File: "1-original.png"}},
	}
	data, _ := json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(stagedDir, capture.ManifestName), data, 0o600); err != nil {
		t.Fatal(err)
	}
	url := "crow://add-card?staged=" + token
	result, err := service.CaptureURL(url)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Outcome.Item.Attachments) != 1 {
		t.Fatalf("attachments = %#v", result.Outcome.Item.Attachments)
	}
	if _, err := os.Stat(result.Outcome.Item.Attachments[0].Path); err != nil {
		t.Errorf("durable attachment missing: %v", err)
	}
	if content, _ := os.ReadFile(original); string(content) != "image" {
		t.Error("the original file was modified")
	}
	if _, err := os.Stat(stagedDir); !os.IsNotExist(err) {
		t.Error("the staging directory was not cleaned up")
	}
	repeat, err := service.CaptureURL(url)
	if err != nil {
		t.Fatalf("a redelivered staged token failed after cleanup: %v", err)
	}
	if repeat.Outcome.Created || repeat.Outcome.Item.ID != result.Outcome.Item.ID {
		t.Errorf("repeat = %#v", repeat)
	}
}

func TestMissingTitleStoresRecoverablePendingCapture(t *testing.T) {
	service, _ := newService(t)
	result, err := service.CaptureURL("crow://add-card?origin=Alfred&body=Selected&requestId=pending-1")
	if err != nil {
		t.Fatal(err)
	}
	if result.Pending == nil || result.Pending.ID == "" {
		t.Fatalf("result = %#v, want a pending capture", result)
	}
	ws, err := workspace.Load(service.WorkspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws.ActiveInbox()) != 0 || len(ws.PendingCaptureList()) != 1 {
		t.Errorf("active = %#v, pending = %#v", ws.ActiveInbox(), ws.PendingCaptureList())
	}
	if ws.PendingCaptureList()[0].Request.Body != "Selected" {
		t.Error("the supplied body was not retained")
	}
	completed, err := service.CompletePending(result.Pending.ID, "Finished")
	if err != nil {
		t.Fatal(err)
	}
	if completed.Outcome.Item.Title != "Finished" || !completed.Outcome.Created {
		t.Errorf("completed = %#v", completed)
	}
	ws, _ = workspace.Load(service.WorkspacePath)
	if len(ws.ActiveInbox()) != 1 || len(ws.PendingCaptureList()) != 0 {
		t.Errorf("active = %#v, pending = %#v", ws.ActiveInbox(), ws.PendingCaptureList())
	}
}

func TestCancellingPendingLeavesInboxUntouched(t *testing.T) {
	service, _ := newService(t)
	result, err := service.CaptureURL("crow://add-card?body=Selected")
	if err != nil || result.Pending == nil {
		t.Fatalf("result = %#v, %v", result, err)
	}
	if err := service.CancelPending(result.Pending.ID); err != nil {
		t.Fatal(err)
	}
	ws, _ := workspace.Load(service.WorkspacePath)
	if len(ws.ActiveInbox()) != 0 || len(ws.PendingCaptureList()) != 0 {
		t.Errorf("active = %#v, pending = %#v", ws.ActiveInbox(), ws.PendingCaptureList())
	}
}

func TestNewMarkdownWaitsForFolderThenCreatesEmptyNote(t *testing.T) {
	service, dir := newService(t)
	result, err := service.CaptureURL("crow://add-card?title=New&newMarkdown=true&requestId=new-1")
	if err != nil {
		t.Fatal(err)
	}
	if result.Pending == nil || !result.Pending.RequiresFolder {
		t.Fatalf("result = %#v, want a folder requirement", result)
	}
	folder := filepath.Join(dir, "inbox")
	if err := workspace.Mutate(service.WorkspacePath, func(ws *workspace.Workspace) error {
		ws.CaptureFolder = folder
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	completed, err := service.CompletePending(result.Pending.ID, "New")
	if err != nil {
		t.Fatal(err)
	}
	if completed.Outcome.Item.NotePath == "" {
		t.Fatal("no backing note was recorded")
	}
	info, err := os.Stat(completed.Outcome.Item.NotePath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != 0 {
		t.Errorf("newMarkdown note = %d bytes, want empty at capture", info.Size())
	}
}

func TestAttachmentFailureRollsBackTheWholeCapture(t *testing.T) {
	service, dir := newService(t)
	folder := filepath.Join(dir, "inbox")
	if err := workspace.Mutate(service.WorkspacePath, func(ws *workspace.Workspace) error {
		ws.CaptureFolder = folder
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "gone.png")
	resolved := capture.Resolved{
		Request: capture.Request{Title: "Bad", NewMarkdown: true},
		Files:   []capture.StagedAttachment{{Name: "gone.png", Path: missing, ByteCount: 3, Digest: "abc"}},
	}
	if _, err := service.CaptureResolved(resolved); err == nil {
		t.Fatal("an attachment failure succeeded")
	}
	ws, _ := workspace.Load(service.WorkspacePath)
	if len(ws.ActiveInbox()) != 0 {
		t.Errorf("a partial Inbox row was committed: %#v", ws.ActiveInbox())
	}
	entries, _ := os.ReadDir(folder)
	if len(entries) != 0 {
		t.Errorf("a backing note was left after rollback: %v", entries)
	}
}

func TestConcurrentCapturesWithOneRequestCreateOneInboxRow(t *testing.T) {
	service, _ := newService(t)
	raw := "crow://add-card?title=One&origin=Alfred&requestId=same-request"
	var created int
	var mutex sync.Mutex
	var wait sync.WaitGroup
	for index := 0; index < 8; index++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			result, err := service.CaptureURL(raw)
			if err != nil {
				t.Errorf("capture: %v", err)
				return
			}
			if result.Outcome.Created {
				mutex.Lock()
				created++
				mutex.Unlock()
			}
		}()
	}
	wait.Wait()
	if created != 1 {
		t.Fatalf("created = %d, want one", created)
	}
	ws, _ := workspace.Load(service.WorkspacePath)
	if len(ws.ActiveInbox()) != 1 {
		t.Errorf("inbox = %#v, want one row", ws.ActiveInbox())
	}
}

func TestCaptureWithLinkPreservesReferenceAndUnavailableState(t *testing.T) {
	service, _ := newService(t)
	raw := "crow://add-card?title=Unavailable&link=" + pct("linkage://open?id=53BAE4F1-3F1A-446A-85B3-865CB83DA928") + "&requestId=link-1"
	result, err := service.CaptureURL(raw)
	if err != nil {
		t.Fatal(err)
	}
	item := result.Outcome.Item
	if item.RawLink == "" || item.Reference == nil || item.ReferenceAvailable {
		t.Errorf("item = %#v, want preserved unavailable reference", item)
	}
	if item.Title != "Unavailable" {
		t.Errorf("title = %q", item.Title)
	}

	pending, err := service.CaptureURL("crow://add-card?link=" + pct("linkage://open?id=BBBBBBBB-0000-0000-0000-000000000000"))
	if err != nil {
		t.Fatal(err)
	}
	if pending.Pending == nil || pending.Pending.Request.RawLink == "" || pending.Pending.Request.Link == nil {
		t.Errorf("pending = %#v, want the valid link preserved for recovery", pending)
	}
}

func pct(value string) string {
	return strings.NewReplacer("%", "%25", ":", "%3A", "/", "%2F", "?", "%3F", "&", "%26", "=", "%3D").Replace(value)
}

// TestCaptureHelperProcess is only an exec target. Go runs it as a real
// separate process so the receipt test exercises cross-process locking too.
func TestCaptureHelperProcess(t *testing.T) {
	if os.Getenv("CROW_INGRESS_HELPER") != "1" {
		return
	}
	service := Service{
		WorkspacePath:   os.Getenv("CROW_HELPER_WORKSPACE"),
		StagingRoot:     os.Getenv("CROW_HELPER_STAGING"),
		AttachmentsRoot: os.Getenv("CROW_HELPER_ATTACHMENTS"),
	}
	result, err := service.CaptureURL(os.Getenv("CROW_HELPER_URL"))
	if err != nil {
		os.Exit(3)
	}
	if result.Outcome.Created {
		os.Exit(42)
	}
	os.Exit(0)
}

func TestCaptureIsIdempotentAcrossProcesses(t *testing.T) {
	service, _ := newService(t)
	url := "crow://add-card?title=Cross&origin=Alfred&requestId=cross-process"
	var wait sync.WaitGroup
	codes := make(chan int, 8)
	for index := 0; index < 8; index++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			command := exec.Command(os.Args[0], "-test.run=TestCaptureHelperProcess")
			command.Env = append(os.Environ(),
				"CROW_INGRESS_HELPER=1",
				"CROW_HELPER_WORKSPACE="+service.WorkspacePath,
				"CROW_HELPER_STAGING="+service.StagingRoot,
				"CROW_HELPER_ATTACHMENTS="+service.AttachmentsRoot,
				"CROW_HELPER_URL="+url,
			)
			output, err := command.CombinedOutput()
			if err == nil {
				codes <- 0
				return
			}
			if exit, ok := err.(*exec.ExitError); ok {
				codes <- exit.ExitCode()
				return
			}
			t.Errorf("helper failed: %v: %s", err, output)
			codes <- -1
		}()
	}
	wait.Wait()
	close(codes)
	created := 0
	for code := range codes {
		if code == 42 {
			created++
		} else if code != 0 {
			t.Fatalf("helper exit = %d", code)
		}
	}
	if created != 1 {
		t.Fatalf("created = %d, want exactly one across processes", created)
	}
	ws, err := workspace.Load(service.WorkspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws.ActiveInbox()) != 1 {
		t.Errorf("active inbox = %#v, want one", ws.ActiveInbox())
	}
}

func TestCaptureImmediatelyCreatesOwnedNoteWithFrontMatterEvenIfNeverOpened(t *testing.T) {
	service, dir := newService(t)
	folder := filepath.Join(dir, "Inbox")
	result, err := service.CaptureURL("crow://add-card?title=Plan%20the%20launch&origin=Alfred&body=Selected%20text&url=https%3A%2F%2Fexample.test%2Fx&requestId=note-1")
	if err != nil {
		t.Fatal(err)
	}
	item := result.Outcome.Item
	if item.NotePath == "" || item.NoteKind != "crow" || item.NoteError != "" {
		t.Fatalf("item = %#v", item)
	}
	if filepath.Dir(item.NotePath) != folder {
		t.Fatalf("note folder = %q, want %q", filepath.Dir(item.NotePath), folder)
	}
	data, err := os.ReadFile(item.NotePath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{"---\n", "title: Plan the launch", "origin: Alfred", "source_url: https://example.test/x", "captured:", "request_id: note-1", "# Plan the launch", "Selected text"} {
		if !strings.Contains(text, want) {
			t.Errorf("note missing %q:\n%s", want, text)
		}
	}
	// A second item with the same title gets a unique note name.
	second, err := service.CaptureURL("crow://add-card?title=Plan%20the%20launch&requestId=note-2")
	if err != nil {
		t.Fatal(err)
	}
	if second.Outcome.Item.NotePath == item.NotePath || !strings.HasSuffix(second.Outcome.Item.NotePath, "Plan the launch 2.md") {
		t.Fatalf("second note path = %q, first %q", second.Outcome.Item.NotePath, item.NotePath)
	}
}

func TestFailedCaptureNoteCreationRetainsItemAndRetriesWithoutDuplicates(t *testing.T) {
	service, dir := newService(t)
	blocker := filepath.Join(dir, "not-a-folder")
	if err := os.WriteFile(blocker, []byte("file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := workspace.Mutate(service.WorkspacePath, func(ws *workspace.Workspace) error {
		ws.CaptureFolder = blocker
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	result, err := service.CaptureURL("crow://add-card?title=Retry%20me&origin=CLI&body=Keep%20this&requestId=retry-1")
	if err != nil {
		t.Fatal(err)
	}
	item := result.Outcome.Item
	if len(result.Outcome.Item.NoteError) == 0 || item.NotePath != "" {
		t.Fatalf("failed note creation item = %#v", item)
	}
	ws, _ := workspace.Load(service.WorkspacePath)
	if len(ws.ActiveInbox()) != 1 || ws.ActiveInbox()[0].Body != "Keep this" {
		t.Fatalf("capture was not retained: %#v", ws.ActiveInbox())
	}
	// Fix the configured folder and retry through the same item.
	fixed := filepath.Join(dir, "Inbox")
	if err := workspace.Mutate(service.WorkspacePath, func(ws *workspace.Workspace) error {
		ws.CaptureFolder = fixed
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	retried, err := service.RetryNote(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if retried.Outcome.Item.NotePath == "" || retried.Outcome.Item.NoteError != "" || len(retried.Outcome.Item.NotePath) == 0 {
		t.Fatalf("retry item = %#v", retried.Outcome.Item)
	}
	if _, err := os.Stat(retried.Outcome.Item.NotePath); err != nil {
		t.Fatal(err)
	}
	// Repeating the capture request must not create another Inbox item or note.
	repeat, err := service.CaptureURL("crow://add-card?title=Retry%20me&origin=CLI&body=Keep%20this&requestId=retry-1")
	if err != nil {
		t.Fatal(err)
	}
	if repeat.Outcome.Created || repeat.Outcome.Item.ID != item.ID {
		t.Fatalf("repeat = %#v", repeat)
	}
	ws, _ = workspace.Load(service.WorkspacePath)
	if len(ws.ActiveInbox()) != 1 {
		t.Fatalf("active inbox = %#v, want one", ws.ActiveInbox())
	}
	entries, _ := os.ReadDir(fixed)
	if len(entries) != 1 {
		t.Fatalf("notes in fixed folder = %d, want one", len(entries))
	}
}
