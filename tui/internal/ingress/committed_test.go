package ingress

import (
	"errors"
	"path/filepath"
	"testing"

	"crow/tui/internal/capture"
)

func TestCommittedHookRunsOnlyAfterOneDurableCapture(t *testing.T) {
	dir := t.TempDir()
	service := Service{
		WorkspacePath:   filepath.Join(dir, "workspace.json"),
		StagingRoot:     filepath.Join(dir, "staging"),
		AttachmentsRoot: filepath.Join(dir, "attachments"),
	}
	var committed []Committed
	service.Committed = func(value Committed) error {
		committed = append(committed, value)
		return nil
	}
	request := capture.Request{Title: "Committed once", Origin: "test", RequestID: "hook-1"}
	result, err := service.CaptureRequest(request)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Outcome.Created || len(committed) != 1 {
		t.Fatalf("created = %v committed = %d", result.Outcome.Created, len(committed))
	}
	if committed[0].Item.ID != result.Outcome.Item.ID || committed[0].Item.Title != "Committed once" {
		t.Fatalf("committed item = %+v", committed[0].Item)
	}
	if _, err := service.CaptureRequest(request); err != nil {
		t.Fatal(err)
	}
	if len(committed) != 1 {
		t.Fatalf("a repeat request dispatched again: %d", len(committed))
	}
	if _, err := service.CaptureRequest(capture.Request{Body: "missing title"}); err != nil {
		t.Fatal(err)
	}
	if len(committed) != 1 {
		t.Fatalf("an incomplete capture dispatched %d hooks", len(committed))
	}
}

func TestCommittedHookFailureKeepsTheCaptureAndReportsAWarning(t *testing.T) {
	dir := t.TempDir()
	service := Service{
		WorkspacePath:   filepath.Join(dir, "workspace.json"),
		StagingRoot:     filepath.Join(dir, "staging"),
		AttachmentsRoot: filepath.Join(dir, "attachments"),
	}
	service.Committed = func(Committed) error { return errors.New("script failed") }
	result, err := service.CaptureRequest(capture.Request{Title: "Still captured"})
	if err != nil {
		t.Fatalf("hook failure undid the capture: %v", err)
	}
	if !result.Outcome.Created {
		t.Fatalf("capture was not committed: %+v", result)
	}
	if result.Warning == "" {
		t.Fatal("hook failure was not reported")
	}
}
