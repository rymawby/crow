package capture

import (
	"strings"
	"testing"
)

func TestTaskSourceRoundTripsCompleteTaskBlockAndReadableFields(t *testing.T) {
	block := "- [x] Task [[Linked]]  \r\n  first detail [[Linked]]\r\n\t- [ ] nested\r\n\r\n  after blank\r\n"
	source, err := ParseTaskBlock(block)
	if err != nil {
		t.Fatal(err)
	}
	if source.Prefix != "- [x] " || !source.Checked || source.Title != "Task [[Linked]]  " {
		t.Fatalf("source = %#v", source)
	}
	if source.FirstLineEnding != "\r\n" || len(source.Details) != 4 {
		t.Fatalf("source line structure = %#v", source)
	}
	if source.Details[0].Text != "  first detail [[Linked]]" || source.Details[0].Ending != "\r\n" ||
		source.Details[1].Text != "\t- [ ] nested" || source.Details[2].Text != "" ||
		source.Details[3].Text != "  after blank" || source.Details[3].Ending != "\r\n" {
		t.Fatalf("details = %#v", source.Details)
	}
	roundTrip, err := source.Markdown()
	if err != nil {
		t.Fatal(err)
	}
	if roundTrip != block {
		t.Fatalf("round trip = %q, want %q", roundTrip, block)
	}
	if got := source.DisplayTitle(); got != "Task [[Linked]]" {
		t.Fatalf("display title = %q", got)
	}
	body := source.DisplayBody()
	if !strings.Contains(body, "first detail [[Linked]]") || !strings.Contains(body, "- [ ] nested") || !strings.Contains(body, "after blank") {
		t.Fatalf("display body lost content: %q", body)
	}
	if strings.Contains(body, "[x] Task") {
		t.Fatalf("display body carried the top-level checkbox syntax: %q", body)
	}
}

func TestTaskSourcePreservesUncheckedBulletAndTabAfterCheckbox(t *testing.T) {
	block := "* [ ]\tWait here\n  detail"
	source, err := ParseTaskBlock(block)
	if err != nil {
		t.Fatal(err)
	}
	if source.Prefix != "* [ ]\t" || source.Checked || source.Title != "Wait here" || source.FirstLineEnding != "\n" {
		t.Fatalf("source = %#v", source)
	}
	if source.Details[0].Text != "  detail" || source.Details[0].Ending != "" {
		t.Fatalf("details = %#v", source.Details)
	}
	roundTrip, err := source.Markdown()
	if err != nil || roundTrip != block {
		t.Fatalf("round trip = %q err=%v", roundTrip, err)
	}
	if _, err := ParseTaskBlock("plain text"); err == nil {
		t.Fatal("non-task block was accepted")
	}
	if _, err := ParseTaskBlock("- [y] bad"); err == nil {
		t.Fatal("invalid checkbox was accepted")
	}
}
