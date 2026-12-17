package automation

import (
	"strings"
	"testing"
	"time"
)

const frontMatterRulesYAML = `
version: 1
rules:
  - id: set-project
    name: Set project
    column: workflow:work
    event: added
    action:
      type: frontmatter
      property: project
      value: Crow
  - id: shell-after
    name: Shell after
    column: workflow:work
    event: added
    order: 2
    action:
      type: script
      script: /scripts/after.sh
    completion: manual
`

type recordingFrontMatter struct {
	requests []FrontMatterRequest
	result   FrontMatterResult
}

func (r *recordingFrontMatter) SetFrontMatter(request FrontMatterRequest) FrontMatterResult {
	r.requests = append(r.requests, request)
	return r.result
}

func TestDecodeFrontMatterActionAndRejectMissingProperty(t *testing.T) {
	rules, err := DecodeRules(frontMatterRulesYAML)
	if err != nil {
		t.Fatal(err)
	}
	action := rules.Rules[0].Action
	if action.Kind != ActionFrontmatter || action.Property != "project" || action.Value != "Crow" {
		t.Fatalf("action = %+v", action)
	}
	if _, err := DecodeRules(`
version: 1
rules:
  - id: bad
    column: workflow:work
    action:
      type: frontmatter
      value: Crow
`); err == nil {
		t.Fatal("front matter action without a property decoded")
	}
	if _, err := DecodeRules(`
version: 1
rules:
  - id: bad
    column: workflow:work
    action:
      type: frontmatter
      property: project
`); err == nil {
		t.Fatal("front matter action without a value decoded")
	}
}

func TestDispatchRunsFrontMatterActionAndCompletesImmediately(t *testing.T) {
	rules, err := DecodeRules(frontMatterRulesYAML)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(500, 0)
	executor := &recordingFrontMatter{result: FrontMatterResult{Succeeded: true, Changed: true, Message: "Updated project in Note.md.", TargetPath: "/vault/Note.md"}}
	event := defaultEvent()
	event.SourcePath = "/vault/Board.md"
	event.CardText = "Task [[Note]]\n  details"
	result := Dispatch(DispatchRequest{Event: event, Rules: rules, FrontMatter: executor, Now: now})
	if len(executor.requests) != 1 {
		t.Fatalf("front matter requests = %d", len(executor.requests))
	}
	req := executor.requests[0]
	if req.SourcePath != "/vault/Board.md" || req.CardText != event.CardText || req.Property != "project" || req.Value != "Crow" {
		t.Fatalf("request = %+v", req)
	}
	if len(result.Runs) != 2 {
		t.Fatalf("runs = %+v", result.Runs)
	}
	run := result.Runs[0]
	if run.State != RunSucceeded || run.FinishedAt == nil || run.BlocksMovement() {
		t.Fatalf("front matter run = %+v", run)
	}
	if run.Message != "Updated project in Note.md." {
		t.Fatalf("message = %q", run.Message)
	}
}

func TestFrontMatterFailureRecordsActionableFailureAndContinues(t *testing.T) {
	rules, err := DecodeRules(frontMatterRulesYAML)
	if err != nil {
		t.Fatal(err)
	}
	executor := &recordingFrontMatter{result: FrontMatterResult{Succeeded: false, Message: "The first link is ambiguous. Nothing was written."}}
	scripts := &recordingScripts{}
	event := defaultEvent()
	event.CardText = "[[Duplicate]]"
	result := Dispatch(DispatchRequest{Event: event, Rules: rules, FrontMatter: executor, ScriptExecutor: scripts})
	if len(result.Runs) != 2 {
		t.Fatalf("runs = %+v", result.Runs)
	}
	first := result.Runs[0]
	if first.State != RunFailed || first.FinishedAt == nil || !strings.Contains(first.Message, "ambiguous") {
		t.Fatalf("failed front matter run = %+v", first)
	}
	if len(scripts.calls) != 1 {
		t.Fatalf("later script did not run after front matter failure: %d", len(scripts.calls))
	}
	if result.Runs[1].State != RunStarted {
		t.Fatalf("following script state = %s", result.Runs[1].State)
	}
}

func TestEventMatchesColumnCarriesLocalMoveSelectorOnlyWhenIdentityAgrees(t *testing.T) {
	event := Event{
		Kind: EventAdded, CardKey: "board:/b.md#4", ColumnID: "board:/b.md#4",
		ColumnName: "Backlog", PreviousColumnID: "board:/b.md#5",
		ColumnOccurrence: 1, ColumnOccurrences: 1,
	}
	plain := Rule{ID: "plain", ColumnID: "board:/b.md#5", Event: EventAdded}
	if !EventMatchesColumn(event, plain) {
		t.Fatal("a committed local move did not carry its reviewed unique selector")
	}
	wrongName := Rule{ID: "wrong", ColumnID: "board:/b.md#5", ColumnName: "Done", Event: EventAdded}
	if EventMatchesColumn(event, wrongName) {
		t.Fatal("a renamed column selector was accepted")
	}
	duplicate := event
	duplicate.ColumnOccurrences = 2
	if EventMatchesColumn(duplicate, plain) {
		t.Fatal("an un-fingerprinted duplicate heading binding was accepted")
	}
	fingerprinted := Rule{ID: "fp", ColumnID: "board:/b.md#5", ColumnName: "Backlog", ColumnOccurrence: 2, ColumnOccurrences: 2, Event: EventAdded}
	duplicate.ColumnOccurrence = 2
	if !EventMatchesColumn(duplicate, fingerprinted) {
		t.Fatal("a matching duplicate-heading fingerprint was rejected")
	}
	if EventMatchesColumn(duplicate, Rule{ID: "other", ColumnID: "board:/b.md#5", ColumnName: "Backlog", ColumnOccurrence: 1, ColumnOccurrences: 2}) {
		t.Fatal("a mismatched duplicate-heading fingerprint was accepted")
	}
	if EventMatchesColumn(Event{Kind: EventAdded, ColumnID: "board:/b.md#4"}, plain) {
		t.Fatal("an ordinary moved line was accepted as the previous selector")
	}
}
