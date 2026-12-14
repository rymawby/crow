package workspace

import (
	"strings"
	"sync"
	"testing"
	"time"

	"crow/tui/internal/capture"
	"crow/tui/internal/linkage"
)

func TestInboxCaptureIsIdempotentAcrossReloadAndRejectsMismatch(t *testing.T) {
	path := t.TempDir() + "/workspace.json"
	w := New()
	request := capture.Request{Title: "Reading", Origin: "Alfred", Body: "Selected", RequestID: "alfred-001", StagedToken: "8a1b2c3d-4e5f-6071-8293-a4b5c6d7e8f9"}
	started := w.BeginCapture(request, time.Unix(10, 0))
	if !started.Created || started.State != capture.StateReserved {
		t.Fatalf("begin = %#v", started)
	}
	item := w.CommitCapture(request, "Reading", "/tmp/note.md", nil, nil, time.Unix(10, 0))
	if item.Title != "Reading" || item.Body != "Selected" || item.RequestID != "alfred-001" {
		t.Fatalf("item = %#v", item)
	}
	if err := w.Save(path); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	existing, ok := reloaded.ExistingCapture(request)
	if !ok || existing.Created || existing.State != capture.StateActive || existing.Item.ID != item.ID {
		t.Fatalf("existing = %#v, %v", existing, ok)
	}
	mismatch := request
	mismatch.Body = "different"
	if outcome, ok := reloaded.ExistingCapture(mismatch); !ok || !strings.Contains(outcome.Message, "different capture") {
		t.Errorf("mismatch outcome = %#v, %v", outcome, ok)
	}
	if staged, ok := reloaded.ExistingStaged(request.StagedToken); !ok || staged.Item.ID != item.ID {
		t.Errorf("staged receipt = %#v, %v", staged, ok)
	}

	reloaded.MarkInboxFiled(item.ID, "Work", false, "/tmp/note.md", "", nil, "/tmp/note.md", "", time.Unix(20, 0))
	filed, _ := reloaded.ExistingCapture(request)
	if filed.State != capture.StateFiled || !strings.Contains(filed.Message, "already filed") {
		t.Errorf("filed outcome = %#v", filed)
	}
	reloaded.RemoveInboxItem(item.ID)
	removed, _ := reloaded.ExistingCapture(request)
	if removed.State != capture.StateRemoved {
		t.Errorf("removed outcome = %#v", removed)
	}
	if active := reloaded.ActiveInbox(); len(active) != 0 {
		t.Errorf("active inbox = %#v", active)
	}
}

func TestInboxKeepsActiveAndFiledOrdering(t *testing.T) {
	w := New()
	first := w.CommitCapture(capture.Request{Title: "First"}, "First", "", nil, nil, time.Unix(1, 0))
	second := w.CommitCapture(capture.Request{Title: "Second"}, "Second", "", nil, nil, time.Unix(2, 0))
	if got := w.ActiveInbox(); len(got) != 2 || got[0].ID != second.ID || got[1].ID != first.ID {
		t.Errorf("active = %#v, want newest first", got)
	}
	w.MarkInboxFiled(second.ID, "Done", true, "/tmp/Board.md", "card", intPtr(7), "", "", time.Unix(3, 0))
	if got := w.ActiveInbox(); len(got) != 1 || got[0].ID != first.ID {
		t.Errorf("active after filing = %#v", got)
	}
	if got := w.FiledInbox(); len(got) != 1 || got[0].ID != second.ID || got[0].DestinationItemID == nil || *got[0].DestinationItemID != 7 {
		t.Errorf("filed = %#v", got)
	}
}

func TestPendingCapturesRoundTripAndRemainRecoverable(t *testing.T) {
	path := t.TempDir() + "/workspace.json"
	w := New()
	pending := PendingCapture{
		ID:        "pending-1",
		Request:   capture.Request{Origin: "Alfred", Body: "text", RawLink: "linkage://open?id=53BAE4F1-3F1A-446A-85B3-865CB83DA928"},
		CreatedAt: linkage.Time{Time: time.Unix(5, 0)},
		Message:   "Enter a title.",
	}
	w.AddPending(pending)
	if err := w.Save(path); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := reloaded.PendingCapture("pending-1")
	if !ok || got.Request.Body != "text" || got.Request.RawLink != pending.Request.RawLink {
		t.Errorf("pending = %#v, %v", got, ok)
	}
	reloaded.RemovePending("pending-1")
	if len(reloaded.PendingCaptureList()) != 0 {
		t.Error("pending capture was not removed")
	}
}

func TestMutateSerializesConcurrentIdenticalCaptures(t *testing.T) {
	path := t.TempDir() + "/workspace.json"
	request := capture.Request{Title: "One", Origin: "Alfred", RequestID: "same-request"}
	var created int
	var lock sync.Mutex
	var wg sync.WaitGroup
	for index := 0; index < 16; index++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := Mutate(path, func(w *Workspace) error {
				outcome := w.BeginCapture(request, time.Unix(1, 0))
				if outcome.Created {
					w.CommitCapture(request, "One", "", nil, nil, time.Unix(1, 0))
					lock.Lock()
					created++
					lock.Unlock()
				}
				return nil
			})
			if err != nil {
				t.Errorf("mutate: %v", err)
			}
		}()
	}
	wg.Wait()
	if created != 1 {
		t.Fatalf("created = %d, want exactly one", created)
	}
	reloaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.InboxItems) != 1 {
		t.Errorf("inbox items = %d, want one", len(reloaded.InboxItems))
	}
}

func intPtr(value int) *int { return &value }
