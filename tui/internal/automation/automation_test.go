package automation

import (
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

const rulesYAML = `
version: 1
rules:
  - id: shell-one
    name: Shell one
    column: workflow:work
    event: added
    order: 0
    match:
      - field: project
        op: present
    action:
      type: script
      script: /scripts/one.sh
    completion: manual
  - id: shell-two
    name: Shell two
    column: workflow:work
    event: added
    order: 1
    action:
      type: script
      script: /scripts/two.sh
    completion: manual
  - id: build
    name: Build
    column: workflow:work
    event: added
    order: 2
    required:
      - project
    action:
      type: t3
      projectInput: project
      modelInput: model
    completion: t3Tracked
`

type scriptCall struct {
	request ScriptRequest
}

type recordingScripts struct {
	calls  []scriptCall
	status map[string]ScriptResult
}

func (r *recordingScripts) Run(request ScriptRequest) ScriptResult {
	r.calls = append(r.calls, scriptCall{request: request})
	if result, ok := r.status[request.ScriptPath]; ok {
		return result
	}
	return ScriptResult{Status: 0}
}

type recordingT3 struct {
	handoffs []Handoff
	result   LaunchResult
}

func (r *recordingT3) Launch(handoff Handoff) LaunchResult {
	r.handoffs = append(r.handoffs, handoff)
	return r.result
}

func testEvent(kind EventKind, column string, frontMatter map[string]string) Event {
	return Event{
		Kind: kind, CardKey: "card-1", ColumnID: column, ColumnName: "Work",
		Title: "Build it", Origin: "Alfred", Tags: []string{"spec"}, FrontMatter: frontMatter,
	}
}

func defaultEvent() Event {
	return testEvent(EventAdded, "workflow:work", map[string]string{"project": "Crow", "model": "fast"})
}

func TestDecodeVersionedYAMLAndOrdersRules(t *testing.T) {
	rules, err := DecodeRules(rulesYAML)
	if err != nil {
		t.Fatal(err)
	}
	if rules.Version != 1 {
		t.Fatalf("version = %d", rules.Version)
	}
	if got := ruleIDs(rules.OrderedRules()); !reflect.DeepEqual(got, []string{"shell-one", "shell-two", "build"}) {
		t.Fatalf("ordered rules = %v", got)
	}
	if rules.Rules[2].Completion != CompletionT3Tracked {
		t.Fatalf("build completion = %q", rules.Rules[2].Completion)
	}
	_, err = DecodeRules("version: 2\nrules: []")
	var configErr *ConfigError
	if !errors.As(err, &configErr) || configErr.Kind != ConfigUnsupportedVersion {
		t.Fatalf("unsupported version error = %v", err)
	}
}

func TestComplexYAMLMappingKeysAreRejectedInsteadOfCrashing(t *testing.T) {
	_, err := DecodeRules("version: 1\n? [a, b]\n: value\nrules: []\n")
	var configErr *ConfigError
	if !errors.As(err, &configErr) || configErr.Kind != ConfigInvalid {
		t.Fatalf("complex key error = %v", err)
	}
}

func TestMatchingUsesPresenceEqualityContainmentAndAND(t *testing.T) {
	rule := Rule{
		ID: "r", Name: "R", ColumnID: "workflow:work", Event: EventAdded,
		Matches: []Match{
			{Field: "project", Op: MatchEquals, Value: "crow"},
			{Field: "tags", Op: MatchContains, Value: "spec"},
			{Field: "origin", Op: MatchPresent},
		},
		Action: Action{Kind: ActionScript, Script: "/x"},
	}
	if !defaultEvent().Matches(rule) {
		t.Fatalf("expected the event to match")
	}
	if testEvent(EventAdded, "workflow:work", map[string]string{"project": "Other", "model": "fast"}).Matches(rule) {
		t.Fatalf("wrong project matched")
	}
	if (Event{Kind: EventAdded, CardKey: "c", ColumnID: "workflow:work", ColumnName: "Work", Title: "t"}).Matches(rule) {
		t.Fatalf("missing origin matched")
	}
}

func TestDispatchWaitsForScriptsAndContinuesToT3(t *testing.T) {
	rules, err := DecodeRules(rulesYAML)
	if err != nil {
		t.Fatal(err)
	}
	scripts := &recordingScripts{status: map[string]ScriptResult{"/scripts/one.sh": {Status: 2, Error: "failed 2"}}}
	t3 := &recordingT3{result: StartedLaunch(ThreadRef{ThreadID: "thread-1"})}
	result := Dispatch(DispatchRequest{Event: defaultEvent(), Rules: rules, ScriptExecutor: scripts, T3Launcher: t3})
	if got := callPaths(scripts.calls); !reflect.DeepEqual(got, []string{"/scripts/one.sh", "/scripts/two.sh"}) {
		t.Fatalf("script calls = %v", got)
	}
	if len(t3.handoffs) != 1 {
		t.Fatalf("T3 launches = %d", len(t3.handoffs))
	}
	if got := runRuleIDs(result.Runs); !reflect.DeepEqual(got, []string{"shell-one", "shell-two", "build"}) {
		t.Fatalf("run rules = %v", got)
	}
	if result.Runs[0].State != RunFailed || result.Runs[1].State != RunStarted || result.Runs[2].State != RunStarted {
		t.Fatalf("run states = %q %q %q", result.Runs[0].State, result.Runs[1].State, result.Runs[2].State)
	}
	if result.Runs[2].ThreadID != "thread-1" {
		t.Fatalf("thread id = %q", result.Runs[2].ThreadID)
	}
	if t3.handoffs[0].Project != "Crow" || t3.handoffs[0].Model != "fast" {
		t.Fatalf("handoff = %+v", t3.handoffs[0])
	}
}

func TestScriptReceivesEventJSONOnStdinAndNoCardTextInArguments(t *testing.T) {
	rules, err := DecodeRules(rulesYAML)
	if err != nil {
		t.Fatal(err)
	}
	scripts := &recordingScripts{}
	event := defaultEvent()
	event.Title = `$(rm -rf /)`
	Dispatch(DispatchRequest{Event: event, Rules: rules, ScriptExecutor: scripts})
	if len(scripts.calls) == 0 {
		t.Fatal("no script ran")
	}
	request := scripts.calls[0].request
	var payload map[string]any
	if err := json.Unmarshal(request.EventJSON, &payload); err != nil {
		t.Fatalf("event JSON: %v", err)
	}
	if payload["title"] != `$(rm -rf /)` {
		t.Fatalf("title in event JSON = %v", payload["title"])
	}
	if request.ScriptPath != "/scripts/one.sh" {
		t.Fatalf("script path = %q", request.ScriptPath)
	}
	if strings.Contains(request.ScriptPath, "rm -rf") {
		t.Fatalf("card content leaked into invocation syntax: %q", request.ScriptPath)
	}
}

func TestDraftOnlyLaunchIsReportedAsNotStartedAndNextRuleRuns(t *testing.T) {
	rules, err := DecodeRules(rulesYAML)
	if err != nil {
		t.Fatal(err)
	}
	scripts := &recordingScripts{}
	t3 := &recordingT3{result: DraftOpenedLaunch("t3code://new?prompt=x", "T3 opened a draft; the run was not started.")}
	result := Dispatch(DispatchRequest{Event: defaultEvent(), Rules: rules, ScriptExecutor: scripts, T3Launcher: t3})
	if len(result.Runs) != 3 {
		t.Fatalf("runs = %+v", result.Runs)
	}
	last := result.Runs[2]
	if last.State != RunFailed || last.ThreadID != "" || !strings.Contains(last.Message, "not started") {
		t.Fatalf("draft run = %+v", last)
	}
	if len(scripts.calls) != 2 {
		t.Fatalf("script calls = %d", len(scripts.calls))
	}
}

func TestMissingRequiredInputFailsActionWithoutDispatch(t *testing.T) {
	rules, err := DecodeRules(rulesYAML)
	if err != nil {
		t.Fatal(err)
	}
	scripts := &recordingScripts{}
	t3 := &recordingT3{result: StartedLaunch(ThreadRef{ThreadID: "thread-1"})}
	result := Dispatch(DispatchRequest{Event: testEvent(EventAdded, "workflow:work", map[string]string{}), Rules: rules, ScriptExecutor: scripts, T3Launcher: t3})
	var build *Run
	for i := range result.Runs {
		if result.Runs[i].RuleID == "build" {
			build = &result.Runs[i]
		}
	}
	if build == nil || build.State != RunFailed || !strings.Contains(build.Message, "project") {
		t.Fatalf("build run = %+v", build)
	}
	if len(t3.handoffs) != 0 {
		t.Fatalf("T3 launched despite a missing required input")
	}
}

func TestExternalRuleAndScriptChangesPauseUntilAcknowledgedAndSkippedEventsDoNotReplay(t *testing.T) {
	rules, err := DecodeRules(rulesYAML)
	if err != nil {
		t.Fatal(err)
	}
	changedRules := strings.Replace(rulesYAML, "Shell one", "Shell one edited", 1)
	ack := Acknowledgment{
		RulesText: rulesYAML, RulesRevision: Revision(rulesYAML),
		ScriptRevisions: map[string]string{"/scripts/one.sh": "old"},
	}
	changes := DetectExternalChanges(ack, changedRules, map[string]string{"/scripts/one.sh": "new"}, &rules)
	if len(changes) != 2 {
		t.Fatalf("changes = %+v", changes)
	}
	var ruleChange, scriptChange *PendingChange
	for i := range changes {
		switch changes[i].Kind {
		case ChangeRules:
			ruleChange = &changes[i]
		case ChangeScript:
			scriptChange = &changes[i]
		}
	}
	if ruleChange == nil || !ruleChange.Valid || !strings.Contains(ruleChange.Message, "Acknowledge") {
		t.Fatalf("rule change = %+v", ruleChange)
	}
	if scriptChange == nil || !reflect.DeepEqual(scriptChange.AffectedRuleIDs, []string{"shell-one"}) {
		t.Fatalf("script change = %+v", scriptChange)
	}

	scripts := &recordingScripts{}
	t3 := &recordingT3{result: StartedLaunch(ThreadRef{ThreadID: "thread-1"})}
	skipped := Dispatch(DispatchRequest{Event: defaultEvent(), Rules: rules, PendingChanges: changes, ScriptExecutor: scripts, T3Launcher: t3})
	if len(skipped.Runs) == 0 || skipped.Runs[0].State != RunSkipped || !strings.Contains(skipped.Runs[0].Message, "Skipped") {
		t.Fatalf("skipped runs = %+v", skipped.Runs)
	}
	if len(scripts.calls) != 0 {
		t.Fatalf("a paused rule executed a script")
	}

	resumed := Dispatch(DispatchRequest{Event: defaultEvent(), Rules: rules, ScriptExecutor: scripts, T3Launcher: t3})
	if len(scripts.calls) != 2 || len(resumed.Runs) != 3 {
		t.Fatalf("resumed calls = %d runs = %+v", len(scripts.calls), resumed.Runs)
	}
}

func TestInvalidExternalRulesAreNotExecutable(t *testing.T) {
	rules, err := DecodeRules(rulesYAML)
	if err != nil {
		t.Fatal(err)
	}
	changes := DetectExternalChanges(Acknowledgment{RulesText: rulesYAML, RulesRevision: Revision(rulesYAML)}, "version: 1\nrules: [", nil, &rules)
	if len(changes) != 1 || changes[0].Valid || !strings.Contains(changes[0].Message, "invalid") {
		t.Fatalf("changes = %+v", changes)
	}
	if !reflect.DeepEqual(changes[0].AffectedRuleIDs, []string{"shell-one", "shell-two", "build"}) {
		t.Fatalf("affected = %v", changes[0].AffectedRuleIDs)
	}
}

func TestActiveRuleSuppressesDuplicateAndCompletedTaskAllowsImmediateRerun(t *testing.T) {
	rules, err := DecodeRules(rulesYAML)
	if err != nil {
		t.Fatal(err)
	}
	t3 := &recordingT3{result: StartedLaunch(ThreadRef{ThreadID: "thread-1"})}
	first := Dispatch(DispatchRequest{Event: defaultEvent(), Rules: rules, ScriptExecutor: &recordingScripts{}, T3Launcher: t3})
	var ledger Ledger
	ledger.AppendRuns(first.Runs...)
	if !ledger.HasActiveAutomation("card-1") {
		t.Fatalf("first run did not block movement")
	}
	duplicate := Dispatch(DispatchRequest{Event: defaultEvent(), Rules: rules, ActiveRuns: ledger.Runs, ScriptExecutor: &recordingScripts{}, T3Launcher: t3, RuleIDs: []string{"build"}})
	if len(duplicate.Runs) != 0 || len(t3.handoffs) != 1 {
		t.Fatalf("duplicate runs = %+v launches = %d", duplicate.Runs, len(t3.handoffs))
	}
	for _, run := range ledger.Runs {
		if run.Active() {
			ledger.CompleteRun(run.ID)
		}
	}
	if ledger.HasActiveAutomation("card-1") {
		t.Fatalf("completed runs still block movement")
	}
	rerun := Dispatch(DispatchRequest{Event: defaultEvent(), Rules: rules, ActiveRuns: ledger.Runs, ScriptExecutor: &recordingScripts{}, T3Launcher: t3, RuleIDs: []string{"build"}})
	if len(rerun.Runs) != 1 || rerun.Runs[0].State != RunStarted || len(t3.handoffs) != 2 {
		t.Fatalf("rerun = %+v launches = %d", rerun.Runs, len(t3.handoffs))
	}
}

func TestTrackedThreadSettlementClearsMovementRestriction(t *testing.T) {
	var ledger Ledger
	ledger.AppendRuns(Run{
		ID: "run-1", RuleID: "build", RuleName: "Build", CardKey: "card-1", ColumnID: "workflow:work",
		Event: EventAdded, State: RunStarted, ThreadID: "t1", Completion: CompletionT3Tracked,
	})
	ledger.SettleThread("t1", "completed", "https://t3/threads/p/t1")
	if ledger.HasActiveAutomation("card-1") {
		t.Fatalf("settled run still blocks movement")
	}
	run := ledger.Runs[0]
	if run.ThreadStatus != "completed" || run.ThreadLink != "https://t3/threads/p/t1" {
		t.Fatalf("settled run = %+v", run)
	}
}

func TestNonMatchingAndDisabledRulesDispatchNothing(t *testing.T) {
	rules, err := DecodeRules(rulesYAML)
	if err != nil {
		t.Fatal(err)
	}
	scripts := &recordingScripts{}
	if result := Dispatch(DispatchRequest{Event: testEvent(EventEdited, "workflow:work", map[string]string{"project": "Crow"}), Rules: rules, ScriptExecutor: scripts}); len(result.Runs) != 0 {
		t.Fatalf("edited event dispatched %+v", result.Runs)
	}
	if result := Dispatch(DispatchRequest{Event: testEvent(EventAdded, "workflow:backlog", map[string]string{"project": "Crow"}), Rules: rules, ScriptExecutor: scripts}); len(result.Runs) != 0 {
		t.Fatalf("other column dispatched %+v", result.Runs)
	}
	if len(scripts.calls) != 0 {
		t.Fatalf("scripts ran for non-matching events")
	}
}

func TestLedgerClaimEventIsIdempotentAcrossRoundTrip(t *testing.T) {
	var ledger Ledger
	now := time.Unix(500, 0)
	if !ledger.ClaimEvent("event-1", now) {
		t.Fatalf("first claim was rejected")
	}
	if ledger.ClaimEvent("event-1", now.Add(time.Second)) {
		t.Fatalf("repeated notification was not suppressed")
	}
	data, err := json.Marshal(ledger)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeLedger(data)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.ClaimEvent("event-1", now) {
		t.Fatalf("claim was not persisted")
	}
	if !decoded.ClaimEvent("event-2", now) {
		t.Fatalf("new event was rejected")
	}
}

func TestUncertainLaunchIsNotActiveAndIsNotRetried(t *testing.T) {
	rules, err := DecodeRules(rulesYAML)
	if err != nil {
		t.Fatal(err)
	}
	t3 := &recordingT3{result: UncertainLaunch("The CLI timed out after starting.")}
	result := Dispatch(DispatchRequest{Event: defaultEvent(), Rules: rules, ScriptExecutor: &recordingScripts{}, T3Launcher: t3, RuleIDs: []string{"build"}})
	if len(result.Runs) != 1 {
		t.Fatalf("runs = %+v", result.Runs)
	}
	run := result.Runs[0]
	if run.State != RunFailed || run.Active() || !strings.Contains(strings.ToLower(run.Message), "uncertain") {
		t.Fatalf("uncertain run = %+v", run)
	}
	if len(t3.handoffs) != 1 {
		t.Fatalf("uncertain launch was retried: %d launches", len(t3.handoffs))
	}
	var ledger Ledger
	ledger.AppendRuns(result.Runs...)
	if ledger.HasActiveAutomation("card-1") {
		t.Fatalf("an uncertain launch created an active indicator")
	}
}

func TestProjectFallbackAppliesAndMissingProjectFailsWithoutLaunch(t *testing.T) {
	yaml := `
version: 1
rules:
  - id: build
    column: workflow:work
    event: added
    required: [project]
    action:
      type: t3
      projectInput: project
      projectFallback: fallback-project
      model: default-model
`
	rules, err := DecodeRules(yaml)
	if err != nil {
		t.Fatal(err)
	}
	t3 := &recordingT3{result: StartedLaunch(ThreadRef{ThreadID: "thread-1"})}
	result := Dispatch(DispatchRequest{Event: testEvent(EventAdded, "workflow:work", map[string]string{}), Rules: rules, ScriptExecutor: &recordingScripts{}, T3Launcher: t3})
	if len(result.Runs) != 1 || result.Runs[0].State != RunFailed || len(t3.handoffs) != 0 {
		t.Fatalf("missing project = %+v launches = %d", result.Runs, len(t3.handoffs))
	}
	// Remove the required input so the fallback path is exercised.
	rules.Rules[0].RequiredInputs = nil
	result = Dispatch(DispatchRequest{Event: testEvent(EventAdded, "workflow:work", map[string]string{}), Rules: rules, ScriptExecutor: &recordingScripts{}, T3Launcher: t3})
	if len(t3.handoffs) != 1 || t3.handoffs[0].Project != "fallback-project" || t3.handoffs[0].Model != "default-model" {
		t.Fatalf("handoff = %+v", t3.handoffs)
	}
}

func TestManualRunFieldsAndLegacyDecoding(t *testing.T) {
	now := time.Unix(600, 0)
	run := NewManualRun(ThreadRef{ThreadID: "thread-1", ProjectID: "project-1", RunID: "run-1"}, ManualRunInput{
		CardKey: "board:/tmp/board.md#5", ColumnID: "board:/tmp/board.md#2",
		CardTitle: "Task A", CardRevision: "cmV2", ProjectID: "project-1",
		Provider: "codex", Model: "gpt", Now: now,
	})
	if !run.Manual() || run.RuleID != ManualRuleID || run.ThreadStatus != "" || run.StatusText() != "T3 in progress · status unknown" {
		t.Fatalf("manual run = %+v", run)
	}
	run.ThreadStatus = "running"
	if run.StatusText() != "T3 in progress · running" {
		t.Fatalf("status text = %q", run.StatusText())
	}
	var ledger Ledger
	ledger.AppendRuns(run)
	data, err := json.Marshal(ledger)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	runs := raw["automationRuns"].([]any)
	first := runs[0].(map[string]any)
	delete(first, "manual")
	delete(first, "cardTitle")
	delete(first, "cardRevision")
	legacyData, _ := json.Marshal(raw)
	legacy, err := DecodeLedger(legacyData)
	if err != nil {
		t.Fatal(err)
	}
	if legacy.Runs[0].Manual() || legacy.Runs[0].CardTitle != "" || legacy.Runs[0].ThreadID != "thread-1" {
		t.Fatalf("legacy run = %+v", legacy.Runs[0])
	}
}

func TestObservedEventIDIsStableForOneChangeAndDistinctAcrossRevisions(t *testing.T) {
	event := defaultEvent()
	first := ObservedEventID(event, "rev-1")
	if first == "" || first != ObservedEventID(event, "rev-1") {
		t.Fatalf("event id is not stable: %q", first)
	}
	if first == ObservedEventID(event, "rev-2") {
		t.Fatalf("event id did not change with the source revision")
	}
	var ledger Ledger
	if !ledger.ClaimEvent(first, time.Unix(1, 0)) || ledger.ClaimEvent(ObservedEventID(event, "rev-1"), time.Unix(2, 0)) {
		t.Fatalf("derived event id did not deduplicate")
	}
}

func TestLedgerBoundsRememberedEventIDs(t *testing.T) {
	var ledger Ledger
	start := time.Unix(700, 0)
	for index := 0; index < 550; index++ {
		if !ledger.ClaimEvent("event-"+strconv.Itoa(index), start.Add(time.Duration(index)*time.Millisecond)) {
			t.Fatalf("claim %d was rejected", index)
		}
	}
	if len(ledger.DispatchedEvents) > 500 {
		t.Fatalf("remembered events grew to %d", len(ledger.DispatchedEvents))
	}
	if !ledger.EventClaimed("event-549") {
		t.Fatalf("the newest event was pruned")
	}
}

func TestFrontMatterParsesScalarFields(t *testing.T) {
	text := "---\nproject: Crow\nmodel: fast\nnested:\n  key: value\ntags: [a, b]\ncount: 3\n---\n# Body\n"
	fields := FrontMatter(text)
	if fields["project"] != "Crow" || fields["model"] != "fast" || fields["count"] != "3" {
		t.Fatalf("front matter = %+v", fields)
	}
	if _, ok := fields["nested"]; ok {
		t.Fatalf("complex front matter was converted: %+v", fields)
	}
	if _, ok := fields["tags"]; ok {
		t.Fatalf("sequence front matter was converted: %+v", fields)
	}
}

func ruleIDs(rules []Rule) []string {
	out := make([]string, len(rules))
	for i, rule := range rules {
		out[i] = rule.ID
	}
	return out
}

func runRuleIDs(runs []Run) []string {
	out := make([]string, len(runs))
	for i, run := range runs {
		out[i] = run.RuleID
	}
	return out
}

func callPaths(calls []scriptCall) []string {
	out := make([]string, len(calls))
	for i, call := range calls {
		out[i] = call.request.ScriptPath
	}
	return out
}

func TestLedgerTrimmingPreservesOlderActiveRuns(t *testing.T) {
	ledger := NewLedger()
	ledger.AppendRuns(Run{ID: "older-active", CardKey: "card-with-active-run", State: RunStarted})
	history := make([]Run, maxStoredRuns+1)
	for i := range history {
		history[i] = Run{State: RunComplete}
	}
	ledger.AppendRuns(history...)
	if !ledger.HasActiveAutomation("card-with-active-run") {
		t.Fatal("trimming completed history dropped an active run and removed its movement guard")
	}
	if len(ledger.Runs) != maxStoredRuns {
		t.Fatalf("expected %d stored runs, got %d", maxStoredRuns, len(ledger.Runs))
	}
}
