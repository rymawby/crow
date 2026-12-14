package agents

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestJoinStackAppendsInOrderAndKeepsRepeatedSelectionsDistinct(t *testing.T) {
	var stack JoinStack
	first := stack.AddPrompt("Write a spec", "Spec one")
	second := stack.AddPrompt("Write a spec", "Spec two")
	if first == second {
		t.Fatalf("repeated prompt joins must have distinct identities, both were %q", first)
	}
	if got := stack.Compose("", nil); got != "Spec one\n\nSpec two" {
		t.Fatalf("Compose = %q, want ordered prompt text", got)
	}
	if names := []string{stack.Items[0].DisplayName(), stack.Items[1].DisplayName()}; !reflect.DeepEqual(names, []string{"Write a spec", "Write a spec"}) {
		t.Fatalf("display names = %v", names)
	}
}

func TestJoinStackRemovesOneEntryOrClearsWithoutChangingSnapshots(t *testing.T) {
	var stack JoinStack
	a := stack.AddPrompt("A", "Alpha")
	stack.AddPrompt("B", "Beta")
	stack.Remove(a)
	if got := stack.Compose("", nil); got != "Beta" {
		t.Fatalf("after Remove Compose = %q, want Beta", got)
	}
	stack.Clear()
	if !stack.Empty() {
		t.Fatalf("Clear left %d items", len(stack.Items))
	}
}

func TestJoinedFilesComposeAsReadOnlyLinksInJoinOrder(t *testing.T) {
	var stack JoinStack
	stack.AddFile("Reference", "/tmp/Crow Fixture/reference.md")
	stack.AddPrompt("Write a spec", "Draft a spec")
	want := "[Reference](file:///tmp/Crow%20Fixture/reference.md)\n\nDraft a spec"
	if got := stack.Compose("", nil); got != want {
		t.Fatalf("Compose = %q, want %q", got, want)
	}
	if !stack.Items[0].IsReadOnlyReference() || stack.Items[1].IsReadOnlyReference() {
		t.Fatalf("file joins must be read-only references; prompt joins must not")
	}
}

func TestConsumeRemovesOnlyThePreparedBatchAndKeepsLaterJoins(t *testing.T) {
	var stack JoinStack
	a := stack.AddPrompt("A", "Alpha")
	b := stack.AddPrompt("B", "Beta")
	stack.Consume([]string{a, b})
	c := stack.AddPrompt("C", "Gamma")
	if got := stack.Compose("", nil); got != "Gamma" {
		t.Fatalf("Compose = %q, want only the later join", got)
	}
	if len(stack.Items) != 1 || stack.Items[0].ID != c {
		t.Fatalf("items = %+v, want the later join only", stack.Items)
	}
}

func TestTitleTokenExpandsEveryOccurrenceInOnePassAndPreservesTemplateText(t *testing.T) {
	template := "You are an expert spec writer. I want to create a spec for a new feature: {title}. Keep the prose on this line exactly.\n\n## Problem\n\nDescribe {title} and its {title} behaviour."
	expanded := ExpandTitle(template, "Credit Card Categorisation")
	if !strings.HasPrefix(expanded, "You are an expert spec writer. I want to create a spec for a new feature: Credit Card Categorisation. Keep the prose on this line exactly.") {
		t.Fatalf("expanded prefix = %q", expanded)
	}
	if !strings.HasSuffix(expanded, "Describe Credit Card Categorisation and its Credit Card Categorisation behaviour.") {
		t.Fatalf("expanded suffix = %q", expanded)
	}
	if strings.Contains(expanded, "{title}") {
		t.Fatalf("expanded text still contains the token: %q", expanded)
	}
	if strings.Count(expanded, "\n\n") != strings.Count(template, "\n\n") {
		t.Fatalf("paragraph structure changed: %q", expanded)
	}
}

func TestTitleExpansionLeavesUnrelatedBracesLiteralAndNeverReexpandsTheTitle(t *testing.T) {
	got := ExpandTitle("Feature: {title}. Literal {Title}, {other}, {{title}} and {title}.", "Uses {title} literally")
	want := "Feature: Uses {title} literally. Literal {Title}, {other}, {{title}} and Uses {title} literally."
	if got != want {
		t.Fatalf("ExpandTitle = %q, want %q", got, want)
	}
	if got := ExpandTitle("Plan {title}\n{title}.", "Café — 分類"); got != "Plan Café — 分類\nCafé — 分類." {
		t.Fatalf("Unicode expansion = %q", got)
	}
	if got := ExpandTitle("Literal {titles} and {{title}}.", "Card"); got != "Literal {titles} and {{title}}." {
		t.Fatalf("unrelated braces changed = %q", got)
	}
}

func TestComposeExpandsTitleWithoutChangingTheStoredSnapshot(t *testing.T) {
	var stack JoinStack
	stack.AddPrompt("Spec", "I want to create a spec for a new feature: {title}.\nThen write the rest.")
	if got := stack.Compose("Credit Card Categorisation", nil); got != "I want to create a spec for a new feature: Credit Card Categorisation.\nThen write the rest." {
		t.Fatalf("Compose = %q", got)
	}
	if stack.Items[0].Text != "I want to create a spec for a new feature: {title}.\nThen write the rest." {
		t.Fatalf("stored snapshot was rewritten: %q", stack.Items[0].Text)
	}
}

func TestHandoffTextPrefixesJoinedItemsBeforeTheSelectedPayload(t *testing.T) {
	var stack JoinStack
	stack.AddPrompt("A", "Alpha {title}")
	stack.AddFile("Ref", "/tmp/ref.md")
	got := HandoffText(stack, "Card body", "Card")
	want := "Alpha Card\n\n[Ref](file:///tmp/ref.md)\n\nCard body"
	if got != want {
		t.Fatalf("HandoffText = %q, want %q", got, want)
	}
}

func TestPromptCatalogListsBuiltInPromptAndReadableMarkdownByFilename(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "b-plan.md"), []byte("# Plan\nPlan body"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a-alpha.md"), []byte("Alpha"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("Ignored"), 0o600); err != nil {
		t.Fatal(err)
	}
	prompts := Prompts(root)
	if got := names(prompts); !reflect.DeepEqual(got, []string{"Write a spec", "a-alpha", "b-plan"}) {
		t.Fatalf("prompts = %v", got)
	}
	if prompts[0].Key != "s" || prompts[1].Key != "1" || prompts[2].Key != "2" {
		t.Fatalf("keys = %q %q %q", prompts[0].Key, prompts[1].Key, prompts[2].Key)
	}
	if got := names(Prompts("")); !reflect.DeepEqual(got, []string{"Write a spec"}) {
		t.Fatalf("built-in-only prompts = %v", got)
	}
}

func TestPromptMenuPagesWithNumericKeysAndReservesSForTheBuiltInPrompt(t *testing.T) {
	prompts := []PromptTemplate{{ID: "spec", Name: SpecName, Text: "", Key: "s"}}
	for i := 1; i <= 11; i++ {
		prompts = append(prompts, PromptTemplate{ID: "p" + string(rune('0'+i)), Name: "Prompt " + string(rune('0'+i))})
	}
	menu := NewPromptMenu(prompts)
	if got := names(menu.Visible()); len(got) != 9 || got[0] != SpecName || got[1] != "Prompt 1" || got[8] != "Prompt 8" {
		t.Fatalf("first page = %v", got)
	}
	if res := menu.Select("s"); res.Kind != PromptSelected || res.PromptID != "spec" {
		t.Fatalf("select s = %+v", res)
	}
	if res := menu.Select("p"); res.Kind != PromptSelected || res.PromptID != "p1" {
		t.Fatalf("select p = %+v", res)
	}
	if res := menu.Select("0"); res.Kind != PromptPage {
		t.Fatalf("select 0 = %+v, want page", res)
	}
	if res := menu.Select("1"); res.Kind != PromptSelected || res.PromptID != "p9" {
		t.Fatalf("select 1 after paging = %+v, want Prompt 9", res)
	}
	if !menu.Back() {
		t.Fatalf("Back should return to the first page")
	}
}

func TestNewSessionPrefillsJoinedItemsAndWaitsForSend(t *testing.T) {
	var stack JoinStack
	id := stack.AddPrompt("Write a spec", "Draft a spec")
	plan := PlanPrefill(stack, true, true, "")
	if plan.Kind != PrefillReady || plan.Text != "Draft a spec" {
		t.Fatalf("plan = %+v", plan)
	}
	if !reflect.DeepEqual(plan.JoinIDs, []string{id}) {
		t.Fatalf("plan ids = %v", plan.JoinIDs)
	}
	if plan.Submits() {
		t.Fatalf("prefill must never submit")
	}
}

func TestResumePrefillsOnlyWhenInputIsEmptyOtherwiseOffersInsert(t *testing.T) {
	var stack JoinStack
	id := stack.AddPrompt("Later", "Later prompt")
	if plan := PlanPrefill(stack, false, true, ""); plan.Kind != PrefillReady || plan.Text != "Later prompt" {
		t.Fatalf("empty resume plan = %+v", plan)
	}
	plan := PlanPrefill(stack, false, false, "")
	if plan.Kind != PrefillOfferInsert || plan.Text != "Later prompt" || !reflect.DeepEqual(plan.JoinIDs, []string{id}) {
		t.Fatalf("non-empty resume plan = %+v", plan)
	}
	if plan := PlanPrefill(JoinStack{}, true, true, ""); plan.Kind != PrefillNone {
		t.Fatalf("empty stack plan = %+v", plan)
	}
}

func TestInsertionIsUnavailableWithAnActionableReasonUntilTheProviderIsReady(t *testing.T) {
	var stack JoinStack
	stack.AddPrompt("Spec", "Feature: {title}.")
	cases := []struct {
		state  ProcessState
		reason string
	}{
		{ProcessState{Kind: ProcessStarting}, "still starting"},
		{ProcessState{Kind: ProcessRunning}, "working on a response"},
		{ProcessState{Kind: ProcessExited, ExitCode: int32Ptr(0)}, "has exited"},
		{ProcessState{Kind: ProcessFailed, Reason: "sandbox denied the launch"}, "could not start"},
	}
	for _, tc := range cases {
		plan := PlanInsertion(stack, "Card", map[string]bool{}, tc.state)
		if plan.Available {
			t.Fatalf("state %+v was available", tc.state)
		}
		if !strings.Contains(strings.ToLower(plan.Reason), tc.reason) {
			t.Fatalf("reason %q does not mention %q", plan.Reason, tc.reason)
		}
	}
	plan := PlanInsertion(stack, "Card", map[string]bool{}, ProcessState{Kind: ProcessReady})
	if !plan.Available || plan.Text != "Feature: Card." {
		t.Fatalf("ready plan = %+v", plan)
	}
}

func TestRepeatedInsertionSkipsAlreadyDeliveredIDsButKeepsDuplicateJoinsDistinct(t *testing.T) {
	var stack JoinStack
	first := stack.AddPrompt("Spec", "One {title}")
	duplicate := stack.AddPrompt("Spec", "One {title}")
	later := stack.AddPrompt("Later", "Two {title}")
	initial := PlanInsertion(stack, "Card", map[string]bool{}, ProcessState{Kind: ProcessReady})
	if initial.Text != "One Card\n\nOne Card\n\nTwo Card" {
		t.Fatalf("initial text = %q", initial.Text)
	}
	if !reflect.DeepEqual(initial.IDs, []string{first, duplicate, later}) {
		t.Fatalf("initial ids = %v", initial.IDs)
	}
	again := PlanInsertion(stack, "Card", map[string]bool{first: true, duplicate: true}, ProcessState{Kind: ProcessReady})
	if again.Text != "Two Card" || !reflect.DeepEqual(again.IDs, []string{later}) {
		t.Fatalf("repeat plan = %+v", again)
	}
	final := PlanInsertion(stack, "Card", map[string]bool{first: true, duplicate: true, later: true}, ProcessState{Kind: ProcessReady})
	if final.Available {
		t.Fatalf("repeated clicks must not repeat inserted joins: %+v", final)
	}
	if plan := PlanInsertion(JoinStack{}, "Card", map[string]bool{}, ProcessState{Kind: ProcessReady}); plan.Available {
		t.Fatalf("insertion without joins was available")
	}
}

func TestProcessLifecycleRequiresReadinessAndIgnoresLateCallbacksFromAnEarlierProcess(t *testing.T) {
	var lifecycle Lifecycle
	if lifecycle.State().Kind != ProcessIdle || lifecycle.State().Live() {
		t.Fatalf("initial state = %+v", lifecycle.State())
	}
	lifecycle.BeginStart()
	firstGen := lifecycle.Generation()
	if lifecycle.State().Kind != ProcessStarting || !lifecycle.State().Live() || lifecycle.State().NeedsRecovery() {
		t.Fatalf("starting state = %+v", lifecycle.State())
	}
	if lifecycle.MarkReady(firstGen + 1) {
		t.Fatalf("a stale generation became ready")
	}
	if !lifecycle.MarkReady(firstGen) || lifecycle.State().Kind != ProcessReady {
		t.Fatalf("ready state = %+v", lifecycle.State())
	}
	lifecycle.BeginRun()
	if lifecycle.State().Kind != ProcessRunning {
		t.Fatalf("run state = %+v", lifecycle.State())
	}
	lifecycle.FinishRun()
	if lifecycle.State().Kind != ProcessReady {
		t.Fatalf("finished run state = %+v", lifecycle.State())
	}
	lifecycle.BeginStart()
	secondGen := lifecycle.Generation()
	if firstGen == secondGen {
		t.Fatalf("generation did not advance")
	}
	if lifecycle.End(firstGen, int32Ptr(1)) {
		t.Fatalf("terminated process reported against the replacement")
	}
	if lifecycle.State().Kind != ProcessStarting {
		t.Fatalf("state changed by a stale callback: %+v", lifecycle.State())
	}
	if !lifecycle.End(secondGen, int32Ptr(1)) || lifecycle.State().Live() || !lifecycle.State().NeedsRecovery() {
		t.Fatalf("ended state = %+v", lifecycle.State())
	}
	if lifecycle.State().UnavailableReason() == "" {
		t.Fatalf("exited state must explain how to recover")
	}
}

func TestLifecycleStopInvalidatesLateCallbacks(t *testing.T) {
	var lifecycle Lifecycle
	lifecycle.BeginStart()
	gen := lifecycle.Generation()
	lifecycle.MarkReady(gen)
	lifecycle.Stop()
	if lifecycle.State().Kind != ProcessIdle {
		t.Fatalf("stopped state = %+v", lifecycle.State())
	}
	if lifecycle.End(gen, int32Ptr(0)) {
		t.Fatalf("a stopped process accepted a late exit")
	}
}

func TestReopenDecisionReusesLiveProcessesAndResumesRecordedConversations(t *testing.T) {
	cases := []struct {
		state        ProcessState
		provider     ProviderID
		conversation string
		want         ReopenKind
	}{
		{ProcessState{Kind: ProcessStarting}, ProviderCodex, "conversation", ReopenReuse},
		{ProcessState{Kind: ProcessReady}, ProviderCodex, "conversation", ReopenReuse},
		{ProcessState{Kind: ProcessRunning}, ProviderCodex, "conversation", ReopenReuse},
		{ProcessState{Kind: ProcessExited, ExitCode: int32Ptr(0)}, ProviderCodex, "conversation", ReopenResume},
		{ProcessState{Kind: ProcessFailed, Reason: "launch failed"}, ProviderOpenCode, "session", ReopenResume},
		{ProcessState{Kind: ProcessFailed, Reason: "launch failed"}, ProviderCodex, "", ReopenStartFresh},
	}
	for _, tc := range cases {
		if got := DecideReopen(tc.state, tc.provider, tc.conversation); got.Kind != tc.want {
			t.Fatalf("DecideReopen(%+v) = %+v, want %v", tc.state, got, tc.want)
		}
	}
}

func TestProviderCatalogReportsSpecificUnavailableReasonsAndResumeArguments(t *testing.T) {
	env := deterministicIsolationEnv("darwin", true)
	codex := CapabilityIn(ProviderCodex, func(string) bool { return true }, env)
	if !codex.Available || !codex.SupportsEmbeddedTerminal || !codex.SupportsExactResume || !codex.SupportsIsolation {
		t.Fatalf("codex capability = %+v", codex)
	}
	if codex.VerifiedOnThisMachine || codex.VerificationNote == "" {
		t.Fatalf("codex claimed live verification without evidence: %+v", codex)
	}
	claude := CapabilityIn(ProviderClaude, func(string) bool { return false }, env)
	if claude.Available || claude.UnavailableReason != "Claude Code CLI is not installed." {
		t.Fatalf("claude capability = %+v", claude)
	}
	exe, args := LaunchArgs(ProviderCodex, "11111111-1111-1111-1111-111111111111", true)
	if exe != "codex" || !contains(args, "resume") || !contains(args, "11111111-1111-1111-1111-111111111111") || contains(args, "exec") {
		t.Fatalf("codex launch = %s %v", exe, args)
	}
	if contains(args, codexNestedSandboxBypass) {
		t.Fatalf("LaunchArgs disabled Codex's own sandbox without an outer boundary: %v", args)
	}
	exe, args = LaunchArgs(ProviderOpenCode, "ses_fixture", true)
	if exe != "opencode" || len(args) < 2 || args[0] != "--session" || args[1] != "ses_fixture" || contains(args, "--prompt") {
		t.Fatalf("opencode launch = %s %v", exe, args)
	}
}

func TestProviderAvailabilityFailsClosedWithoutEnforcedIsolation(t *testing.T) {
	env := deterministicIsolationEnv("linux", false)
	codex := CapabilityIn(ProviderCodex, func(string) bool { return true }, env)
	if codex.Available {
		t.Fatalf("codex was offered without enforced isolation: %+v", codex)
	}
	if codex.SupportsIsolation || codex.VerifiedOnThisMachine {
		t.Fatalf("codex claimed isolation support: %+v", codex)
	}
	if !strings.Contains(strings.ToLower(codex.UnavailableReason), "bwrap") &&
		!strings.Contains(strings.ToLower(codex.UnavailableReason), "bubblewrap") &&
		!strings.Contains(strings.ToLower(codex.UnavailableReason), "isolation") {
		t.Fatalf("codex reason = %q", codex.UnavailableReason)
	}
	darwinWithoutWrapper := CapabilityIn(ProviderOpenCode, func(string) bool { return true }, deterministicIsolationEnv("darwin", false))
	if darwinWithoutWrapper.Available || !strings.Contains(strings.ToLower(darwinWithoutWrapper.UnavailableReason), "sandbox") {
		t.Fatalf("opencode capability = %+v", darwinWithoutWrapper)
	}
}

func TestSessionHistoryIsPerTargetAndNewSessionKeepsThePreviousConversation(t *testing.T) {
	state := NewState()
	state.Now = func() time.Time { return time.Unix(100, 0) }
	a := Target{CardID: "a"}
	b := Target{CardID: "b"}
	first := state.NewSession(a, ProviderCodex, "c1", "First")
	second := state.NewSession(a, ProviderCodex, "c2", "Second")
	state.NewSession(b, ProviderOpenCode, "c3", "Other")
	if got := ids(state.Sessions(a)); !reflect.DeepEqual(got, []string{second.ID, first.ID}) {
		t.Fatalf("sessions = %v", got)
	}
	if got := state.ActiveSession(a); got == nil || got.ID != second.ID {
		t.Fatalf("active session = %+v", got)
	}
	if got := state.Sessions(b); len(got) != 1 || got[0].Provider != ProviderOpenCode {
		t.Fatalf("other target sessions = %+v", got)
	}
}

func TestTaskSessionsAndJoinsAreScopedToTheFocusedCard(t *testing.T) {
	state := NewState()
	board := "board"
	item7 := 7
	fileSession := state.NewSession(Target{CardID: board}, ProviderCodex, "file", "File")
	taskSession := state.NewSession(Target{CardID: board, ItemID: &item7}, ProviderCodex, "task", "Task")
	if got := ids(state.Sessions(Target{CardID: board})); !reflect.DeepEqual(got, []string{fileSession.ID}) {
		t.Fatalf("document sessions = %v", got)
	}
	if got := ids(state.Sessions(Target{CardID: board, ItemID: &item7})); !reflect.DeepEqual(got, []string{taskSession.ID}) {
		t.Fatalf("task sessions = %v", got)
	}
	state.AddJoinPrompt(Target{CardID: board}, "File join", "file")
	state.AddJoinPrompt(Target{CardID: board, ItemID: &item7}, "Task join", "task")
	if got := state.Joins(Target{CardID: board}).Compose("", nil); got != "file" {
		t.Fatalf("document joins = %q", got)
	}
	if got := state.Joins(Target{CardID: board, ItemID: &item7}).Compose("", nil); got != "task" {
		t.Fatalf("task joins = %q", got)
	}
}

func TestNewSessionStartsInDirectApplyAndReviewIsSessionLocal(t *testing.T) {
	state := NewState()
	record := state.NewSession(Target{CardID: "card"}, ProviderCodex, "c1", "First")
	if record.EditMode != EditDirect {
		t.Fatalf("new session mode = %q", record.EditMode)
	}
	if !state.SetEditMode(record.ID, EditReview) {
		t.Fatalf("SetEditMode failed")
	}
	newer := state.NewSession(Target{CardID: "card"}, ProviderCodex, "c2", "Second")
	if newer.EditMode != EditDirect {
		t.Fatalf("new session inherited review mode")
	}
	if got := state.Session(record.ID); got == nil || got.EditMode != EditReview {
		t.Fatalf("older session mode = %+v", got)
	}
}

func TestOneActiveRunPerTargetButConcurrentTargetsAreAllowed(t *testing.T) {
	var registry RunRegistry
	a := Target{CardID: "a"}
	b := Target{CardID: "b"}
	if !registry.Begin(a) || registry.Begin(a) || !registry.Begin(b) {
		t.Fatalf("registry begin sequence failed")
	}
	if !registry.Active(a) || !registry.Active(b) {
		t.Fatalf("active targets = %v", registry.ActiveKeys())
	}
	registry.Finish(a)
	if !registry.Begin(a) {
		t.Fatalf("target could not restart after finishing")
	}
	registry.StopAll()
	if len(registry.ActiveKeys()) != 0 {
		t.Fatalf("StopAll left %v", registry.ActiveKeys())
	}
}

func TestStateRoundTripsJoinsSessionsActiveSessionAndRestore(t *testing.T) {
	state := NewState()
	state.Now = func() time.Time { return time.Unix(200, 0) }
	target := Target{CardID: "card", ItemID: intPtr(3)}
	a := state.AddJoinPrompt(target, "A", "Alpha")
	b := state.AddJoinFile(target, "B", "/tmp/b.md")
	consumed := state.ConsumeJoins(target, []string{a, b})
	if len(consumed) != 2 {
		t.Fatalf("consumed = %d", len(consumed))
	}
	state.RecordRestore(target, consumed)
	state.AddJoinPrompt(target, "C", "Gamma")
	state.NewSession(target, ProviderCodex, "conversation", "Session")

	data, err := state.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeState(data)
	if err != nil {
		t.Fatal(err)
	}
	if got := decoded.Joins(target).Compose("", nil); got != "Gamma" {
		t.Fatalf("decoded joins = %q", got)
	}
	if !decoded.HasRestore(target) {
		t.Fatalf("restore entry was not persisted")
	}
	if !decoded.RestoreJoins(target) {
		t.Fatalf("RestoreJoins failed")
	}
	if got := decoded.Joins(target).Compose("", nil); got != "Alpha\n\n[B](file:///tmp/b.md)\n\nGamma" {
		t.Fatalf("restored joins = %q", got)
	}
	if decoded.HasRestore(target) {
		t.Fatalf("restore entry was not consumed")
	}
	if got := decoded.ActiveSession(target); got == nil || got.ConversationID != "conversation" {
		t.Fatalf("active session after decode = %+v", got)
	}
}

func TestRestoreSurvivesRelaunchAndIsSupersededByANewHandoff(t *testing.T) {
	state := NewState()
	target := Target{CardID: "card"}
	a := state.AddJoinPrompt(target, "A", "Alpha")
	consumed := state.ConsumeJoins(target, []string{a})
	state.RecordRestore(target, consumed)
	data, _ := state.Marshal()
	decoded, err := DecodeState(data)
	if err != nil {
		t.Fatal(err)
	}
	b := decoded.AddJoinPrompt(target, "B", "Beta")
	decoded.RecordRestore(target, decoded.ConsumeJoins(target, []string{b}))
	if got := decoded.RestoreItems(target); len(got) != 1 || got[0].Name != "B" {
		t.Fatalf("superseding restore = %+v", got)
	}
}

func TestJoinedRowHidesWhenEmptyAndListsPromptAndFileNamesInOrder(t *testing.T) {
	row := PresentJoinedRow(JoinStack{}, 80)
	if !row.Empty() || len(row.Entries) != 0 || row.HiddenCount != 0 || row.Summary() != "Joined: none" {
		t.Fatalf("empty row = %+v", row)
	}
	var stack JoinStack
	stack.AddPrompt("Spec", "Spec")
	stack.AddFile("Ref", "/tmp/CrowFixture/reference.md")
	stack.AddPrompt("Review", "Review")
	row = PresentJoinedRow(stack, 80)
	if got := entryNames(row); !reflect.DeepEqual(got, []string{"Spec", "Ref", "Review"}) {
		t.Fatalf("row entries = %v", got)
	}
	if row.Entries[0].Kind != JoinPrompt || row.Entries[1].Kind != JoinFile || row.Entries[2].Kind != JoinPrompt {
		t.Fatalf("row kinds = %+v", row.Entries)
	}
	want := "Joined, in order: prompt “Spec”, file “Ref”, prompt “Review”"
	if row.Summary() != want {
		t.Fatalf("summary = %q, want %q", row.Summary(), want)
	}
}

func TestJoinedRowOverflowKeepsAFittingPrefixAndCountsTheRest(t *testing.T) {
	var stack JoinStack
	stack.AddPrompt("Write a very long specification prompt for credit card categorisation", "A")
	stack.AddPrompt("Second extremely long prompt that cannot fit on one card row", "B")
	stack.AddPrompt("Third prompt", "C")
	stack.AddFile("Reference notes", "/tmp/CrowFixture/reference.md")
	row := PresentJoinedRow(stack, 30)
	if row.HiddenCount == 0 || !row.HasOverflow() {
		t.Fatalf("row did not overflow: %+v", row)
	}
	if len(row.Entries) >= 4 {
		t.Fatalf("row kept too many entries: %+v", row.Entries)
	}
	if row.EstimatedWidth() > 30 {
		t.Fatalf("estimated width %d exceeds 30", row.EstimatedWidth())
	}
	if row.OverflowLabel() != "+"+itoa(row.HiddenCount) {
		t.Fatalf("overflow label = %q", row.OverflowLabel())
	}
	summary := row.Summary()
	for _, fragment := range []string{"Write a very long specification prompt for credit card categorisation", "Reference notes", "Third prompt"} {
		if !strings.Contains(summary, fragment) {
			t.Fatalf("summary %q is missing %q", summary, fragment)
		}
	}
}

func TestJoinedRowKeepsDuplicateShortJoinsVisibleInOrder(t *testing.T) {
	var stack JoinStack
	stack.AddPrompt("A", "1")
	stack.AddPrompt("A", "2")
	stack.AddFile("B", "/tmp/CrowFixture/b.md")
	row := PresentJoinedRow(stack, 80)
	if got := entryNames(row); !reflect.DeepEqual(got, []string{"A", "A", "B"}) {
		t.Fatalf("entries = %v", got)
	}
	if row.HiddenCount != 0 {
		t.Fatalf("short row hid entries: %+v", row)
	}
}

func TestJoinedRowSanitizesControlCharactersInNamesAndSummary(t *testing.T) {
	var stack JoinStack
	stack.AddPrompt("\x1b[31mSpec\x1b[0m\x07", "text")
	row := PresentJoinedRow(stack, 80)
	combined := row.Summary()
	for _, entry := range row.Entries {
		combined += "\n" + entry.Name
	}
	if strings.ContainsAny(combined, "\x1b\x07") {
		t.Fatalf("joined row leaked terminal control characters: %q", combined)
	}
	if !strings.Contains(row.Summary(), "Spec") {
		t.Fatalf("sanitized summary lost the name: %q", row.Summary())
	}
}

func names(prompts []PromptTemplate) []string {
	out := make([]string, len(prompts))
	for i, prompt := range prompts {
		out[i] = prompt.Name
	}
	return out
}

func ids(records []SessionRecord) []string {
	out := make([]string, len(records))
	for i, record := range records {
		out[i] = record.ID
	}
	return out
}

func entryNames(row JoinedRow) []string {
	out := make([]string, len(row.Entries))
	for i, entry := range row.Entries {
		out[i] = entry.Name
	}
	return out
}

func intPtr(value int) *int { return &value }

func int32Ptr(value int32) *int32 { return &value }

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	var digits []byte
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}
