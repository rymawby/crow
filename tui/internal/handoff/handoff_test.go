package handoff

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"crow/tui/internal/agents"
	"crow/tui/internal/automation"
)

type cliCall struct {
	executable string
	args       []string
	stdin      []byte
	timeout    time.Duration
}

type fakeRunner struct {
	calls  []cliCall
	result ProcessResult
}

func (f *fakeRunner) Run(executable string, args []string, stdin []byte, timeout time.Duration) ProcessResult {
	f.calls = append(f.calls, cliCall{executable: executable, args: args, stdin: stdin, timeout: timeout})
	return f.result
}

type fakeLauncher struct {
	handoffs []automation.Handoff
	result   automation.LaunchResult
}

func (f *fakeLauncher) Launch(handoff automation.Handoff) automation.LaunchResult {
	f.handoffs = append(f.handoffs, handoff)
	return f.result
}

func TestCatalogGuidanceNamesThePathAndOverride(t *testing.T) {
	guidance := ConfigurationGuidance("/tmp/crow-test/t3-projects.json")
	if !strings.Contains(guidance, "/tmp/crow-test/t3-projects.json") || !strings.Contains(guidance, "CROW_T3_PROJECTS_PATH") {
		t.Fatalf("guidance = %q", guidance)
	}
	if !strings.Contains(InstallationGuidance, "CROW_T3_CLI_PATH") || !strings.Contains(InstallationGuidance, "~/.t3/bin/t3") {
		t.Fatalf("installation guidance = %q", InstallationGuidance)
	}
}

func TestCatalogDistinguishesARealCLITargetFromCrowsLocalIdentity(t *testing.T) {
	data := []byte(`[{"title":"Path","path":"/tmp/project"},{"id":"real-id","title":"ID"},{"title":"Draft","repository":"owner/name"}]`)
	projects, err := DecodeCatalog(data)
	if err != nil {
		t.Fatal(err)
	}
	if got := []bool{projects[0].CanStartWithCLI(), projects[1].CanStartWithCLI(), projects[2].CanStartWithCLI()}; !reflect.DeepEqual(got, []bool{true, true, false}) {
		t.Fatalf("CLI eligibility = %v", got)
	}
	if got := []bool{projects[0].CanPrepareDraft(), projects[1].CanPrepareDraft(), projects[2].CanPrepareDraft()}; !reflect.DeepEqual(got, []bool{false, false, true}) {
		t.Fatalf("draft eligibility = %v", got)
	}
	if projects[2].ID != "project-2" {
		t.Fatalf("synthesized id = %q", projects[2].ID)
	}
	loaded := LoadCatalog("/does/not/exist.json", `[{"title":"Inline","path":"/tmp/inline"}]`)
	if len(loaded) != 1 || loaded[0].Title != "Inline" {
		t.Fatalf("inline catalog = %+v", loaded)
	}
}

func TestDefaultCatalogPathHonorsOverridesAndPlatformDirectories(t *testing.T) {
	env := map[string]string{"HOME": "/home/owner", "CROW_T3_PROJECTS_PATH": "/tmp/fixture.json"}
	getenv := func(key string) string { return env[key] }
	if got := DefaultCatalogPath(getenv, "linux", "/home/owner"); got != "/tmp/fixture.json" {
		t.Fatalf("override path = %q", got)
	}
	delete(env, "CROW_T3_PROJECTS_PATH")
	if got := DefaultCatalogPath(getenv, "darwin", "/Users/owner"); got != "/Users/owner/Library/Application Support/Crow/t3-projects.json" {
		t.Fatalf("darwin path = %q", got)
	}
	env["XDG_CONFIG_HOME"] = "/home/owner/.config"
	if got := DefaultCatalogPath(getenv, "linux", "/home/owner"); got != "/home/owner/.config/crow/t3-projects.json" {
		t.Fatalf("linux xdg path = %q", got)
	}
	delete(env, "XDG_CONFIG_HOME")
	if got := DefaultCatalogPath(getenv, "linux", "/home/owner"); got != "/home/owner/.config/crow/t3-projects.json" {
		t.Fatalf("linux fallback path = %q", got)
	}
}

func TestHandoffModesAreDistinctAndExplainMissingCLIAndProjects(t *testing.T) {
	project := Project{ID: "crow", Title: "Crow", Repository: "owner/name", Path: "/tmp/crow"}
	noCLI := ModeChoices(false, []Project{project}, "/tmp/crow-test/t3-projects.json")
	if len(noCLI) != 2 || noCLI[0].ID != "startAndTrack" || noCLI[1].ID != "prepareDraft" {
		t.Fatalf("choices = %+v", noCLI)
	}
	if noCLI[0].Label == noCLI[1].Label || noCLI[0].UnavailableReason == "" {
		t.Fatalf("start choice = %+v", noCLI[0])
	}
	if !strings.Contains(noCLI[0].UnavailableReason, "CROW_T3_CLI_PATH") {
		t.Fatalf("start reason = %q", noCLI[0].UnavailableReason)
	}
	if noCLI[1].UnavailableReason != "" {
		t.Fatalf("draft should be available: %+v", noCLI[1])
	}
	noProjects := ModeChoices(true, nil, "/tmp/crow-test/t3-projects.json")
	for _, choice := range noProjects {
		if !strings.Contains(choice.UnavailableReason, "/tmp/crow-test/t3-projects.json") {
			t.Fatalf("choice %q reason = %q", choice.ID, choice.UnavailableReason)
		}
	}
	if got := ProjectChoices([]Project{project}, ModeStartAndTrack); len(got) != 1 || got[0].ID != "crow" {
		t.Fatalf("start project choices = %+v", got)
	}
	draftOnly := Project{ID: "remote", Title: "Remote", Repository: "owner/name"}
	if got := ProjectChoices([]Project{draftOnly}, ModeStartAndTrack); len(got) != 0 {
		t.Fatalf("draft-only project appeared in start choices: %+v", got)
	}
}

func TestCLIArgumentsAndParsing(t *testing.T) {
	args := StartArguments("Crow", "Build it", "Build it", "codex", "fast")
	wantPrefix := []string{"thread", "start", "--json", "--title", "Build it", "--provider", "codex", "--model", "fast", "Crow", "-"}
	if !reflect.DeepEqual(args, wantPrefix) {
		t.Fatalf("start args = %v", args)
	}
	if got := StartArguments("Crow", "Build it", "Build it", "", ""); !reflect.DeepEqual(got, []string{"thread", "start", "--json", "--title", "Build it", "Crow", "-"}) {
		t.Fatalf("default start args = %v", got)
	}
	if got := ShowArguments("thread-1"); !reflect.DeepEqual(got, []string{"thread", "show", "--json", "--messages", "0", "thread-1"}) {
		t.Fatalf("show args = %v", got)
	}

	start, err := ParseStart([]byte(`{"threadId":"thread-1","projectId":"project-1","runId":"run-1"}`))
	if err != nil || start.ThreadID != "thread-1" || start.RunID != "run-1" {
		t.Fatalf("parse start = %+v %v", start, err)
	}
	if _, err := ParseStart([]byte(`{"projectId":"p"}`)); err == nil {
		t.Fatalf("missing threadId was accepted")
	}

	snapshot, err := ParseShow([]byte(`{"thread":{"threadId":"thread-1","status":"completed","projectId":"p","link":"https://t3/t","pendingRequestCount":0}}`))
	if err != nil || !snapshot.IsTerminal() || !snapshot.Succeeded() {
		t.Fatalf("snapshot = %+v %v", snapshot, err)
	}
	running, err := ParseShow([]byte(`{"thread":{"threadId":"thread-1","status":"running","activeRunId":"run-1"}}`))
	if err != nil || running.IsTerminal() {
		t.Fatalf("running snapshot = %+v %v", running, err)
	}
	waiting, err := ParseShow([]byte(`{"thread":{"threadId":"thread-1","status":"waiting"}}`))
	if err != nil || !waiting.IsWaiting() {
		t.Fatalf("waiting snapshot = %+v %v", waiting, err)
	}
	if _, err := ParseShow([]byte(`{"thread":{}}`)); err == nil {
		t.Fatalf("missing status was accepted")
	}
}

func TestCLIStartAndShowUseTheRunnerAndRejectFailures(t *testing.T) {
	runner := &fakeRunner{result: ProcessResult{Status: 0, Output: []byte(`{"threadId":"thread-1","projectId":"project-1","runId":"run-1"}`)}}
	cli := &CLI{Executable: "/tmp/t3", Runner: runner, Timeout: 5 * time.Second}
	started, err := cli.Start("Crow", "Build it", "Build it", "codex", "fast")
	if err != nil || started.ThreadID != "thread-1" {
		t.Fatalf("Start = %+v %v", started, err)
	}
	if len(runner.calls) != 1 || string(runner.calls[0].stdin) != "Build it" {
		t.Fatalf("runner calls = %+v", runner.calls)
	}
	if runner.calls[0].args[len(runner.calls[0].args)-1] != "-" {
		t.Fatalf("stdin sentinel missing: %v", runner.calls[0].args)
	}

	runner.result = ProcessResult{Status: 0, Output: []byte(`{"thread":{"threadId":"thread-1","status":"idle"}}`)}
	snapshot, err := cli.Show("thread-1")
	if err != nil || !snapshot.IsTerminal() {
		t.Fatalf("Show = %+v %v", snapshot, err)
	}

	runner.result = ProcessResult{TimedOut: true}
	if _, err := cli.Start("Crow", "Build it", "Build it", "", ""); !isCLIError(err, CLIErrTimedOut) {
		t.Fatalf("timeout error = %v", err)
	}
	runner.result = ProcessResult{Status: 1, Error: []byte("project missing")}
	if _, err := cli.Start("Crow", "Build it", "Build it", "", ""); !isCLIError(err, CLIErrRejected) {
		t.Fatalf("rejected error = %v", err)
	}
	runner.result = ProcessResult{Status: 0, Output: []byte("not json")}
	if _, err := cli.Show("thread-1"); !isCLIError(err, CLIErrMalformed) {
		t.Fatalf("malformed error = %v", err)
	}
	if _, err := (&CLI{}).Start("Crow", "x", "x", "", ""); !isCLIError(err, CLIErrExecutableNotFound) {
		t.Fatalf("missing executable error = %v", err)
	}
}

func TestDiscoverExecutableHonorsOverrideAndFallbacks(t *testing.T) {
	root := t.TempDir()
	explicit := filepath.Join(root, "t3")
	if err := os.WriteFile(explicit, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"CROW_T3_CLI_PATH": explicit, "HOME": root}
	if got := DiscoverExecutable(func(key string) string { return env[key] }, func(path string) bool { return path == explicit }); got != explicit {
		t.Fatalf("explicit executable = %q", got)
	}
	if got := DiscoverExecutable(func(string) string { return "" }, func(string) bool { return false }); got != "" {
		t.Fatalf("missing executable = %q", got)
	}
}

func TestLauncherResolvesProjectAndProviderModelDefaults(t *testing.T) {
	project := Project{
		ID: "crow", Title: "Crow", Repository: "owner/name", Path: "/tmp/crow",
		Provider: "codex", Model: "project-model",
	}
	runner := &fakeRunner{result: ProcessResult{Status: 0, Output: []byte(`{"threadId":"thread-1","projectId":"project-1","runId":"run-1"}`)}}
	launcher := &Launcher{Projects: []Project{project}, CLI: &CLI{Executable: "/tmp/t3", Runner: runner, Timeout: time.Second}}
	result := launcher.Launch(automation.Handoff{Prompt: "Build it\nDetail", Project: "crow"})
	if result.Kind != automation.LaunchStartedRun || result.Thread.ThreadID != "thread-1" {
		t.Fatalf("launch result = %+v", result)
	}
	if len(runner.calls) != 1 {
		t.Fatalf("runner calls = %d", len(runner.calls))
	}
	if !containsSequence(runner.calls[0].args, "--provider", "codex", "--model", "project-model") {
		t.Fatalf("provider defaults missing: %v", runner.calls[0].args)
	}
	if !containsSequence(runner.calls[0].args, "--title", "Build it") {
		t.Fatalf("title missing: %v", runner.calls[0].args)
	}

	runner.calls = nil
	launcher.Launch(automation.Handoff{Prompt: "x", Project: "crow", Model: "explicit"})
	if !containsSequence(runner.calls[0].args, "--provider", "codex", "--model", "explicit") {
		t.Fatalf("project provider did not address the explicit model: %v", runner.calls[0].args)
	}
	noProvider := &Launcher{
		Projects: []Project{{ID: "plain", Title: "Plain", Path: "/tmp/plain"}},
		CLI:      &CLI{Executable: "/tmp/t3", Runner: runner, Timeout: time.Second},
	}
	runner.calls = nil
	noProvider.Launch(automation.Handoff{Prompt: "x", Project: "plain", Model: "explicit"})
	if contains(runner.calls[0].args, "--model") {
		t.Fatalf("model without a provider instance was sent: %v", runner.calls[0].args)
	}
	runner.calls = nil
	launcher.Launch(automation.Handoff{Prompt: "x", Project: "crow", Provider: "claude", Model: "explicit"})
	if !containsSequence(runner.calls[0].args, "--provider", "claude", "--model", "explicit") {
		t.Fatalf("explicit pair missing: %v", runner.calls[0].args)
	}
}

func TestLauncherReportsMissingCLIAndProject(t *testing.T) {
	launcher := &Launcher{Projects: nil}
	if result := launcher.Launch(automation.Handoff{Prompt: "x", Project: "missing"}); result.Kind != automation.LaunchFailed || !strings.Contains(result.Message, "No T3 project") {
		t.Fatalf("missing project result = %+v", result)
	}
	project := Project{ID: "crow", Title: "Crow", Path: "/tmp/crow"}
	launcher = &Launcher{Projects: []Project{project}, CLI: &CLI{}}
	if result := launcher.Launch(automation.Handoff{Prompt: "x", Project: "crow"}); result.Kind != automation.LaunchFailed || !strings.Contains(result.Message, "not found") {
		t.Fatalf("missing CLI result = %+v", result)
	}
}

func TestBoardKeysSplitAtTheFinalLineIDSoHashInAFilenameIsNotMisread(t *testing.T) {
	if got := BoardKey("/vault/board.md", 4); got != "board:/vault/board.md#4" {
		t.Fatalf("BoardKey = %q", got)
	}
	if path, item, ok := BoardLocation("board:/vault/board.md#4"); !ok || path != "/vault/board.md" || item != 4 {
		t.Fatalf("plain location = %q %d %v", path, item, ok)
	}
	if path, item, ok := BoardLocation("board:/vault/plan#2.md#7"); !ok || path != "/vault/plan#2.md" || item != 7 {
		t.Fatalf("hashed location = %q %d %v", path, item, ok)
	}
	if path, item, ok := BoardLocation("board:/vault/plan#2#9"); !ok || path != "/vault/plan#2" || item != 9 {
		t.Fatalf("trailing location = %q %d %v", path, item, ok)
	}
	for _, key := range []string{"workspace:ABC", "board:/vault/board.md#nope", "board:#4"} {
		if _, _, ok := BoardLocation(key); ok {
			t.Fatalf("%q was accepted as a board key", key)
		}
	}
}

func manualProject() Project {
	return Project{ID: "crow", Title: "Crow", Path: "/tmp/crow", Provider: "codex", Model: "gpt"}
}

func manualTarget() Target {
	return Target{CardKey: "workspace:A", ColumnID: "workflow:work"}
}

func TestManualStartRecordsConfirmedRunAndBlocksDuplicates(t *testing.T) {
	project := manualProject()
	launcher := &fakeLauncher{result: automation.StartedRunLaunch(automation.ThreadRef{ThreadID: "thread-1", ProjectID: "project-1", RunID: "run-1"})}
	var ledger automation.Ledger
	saves := 0
	var consumed []agents.JoinItem
	now := time.Unix(1000, 0)
	manager := &Manager{
		Projects: []Project{project}, CatalogPath: "/tmp/catalog.json", Ledger: &ledger, Launcher: launcher,
		Save: func() error { saves++; return nil },
		Now:  func() time.Time { return now },
		Consume: func(items []agents.JoinItem) error {
			consumed = append(consumed, items...)
			return nil
		},
	}
	var joins agents.JoinStack
	joins.AddPrompt("Spec", "Feature: {title}.")
	result, err := manager.Start(StartRequest{
		Target: manualTarget(), Project: project, Payload: "# Fixture", Title: "Credit Card Categorisation", Joins: joins,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Persisted || saves != 1 || len(result.IncludedJoinIDs) != 1 {
		t.Fatalf("start result = %+v saves = %d", result, saves)
	}
	if len(consumed) != 1 || len(result.IncludedJoins) != 1 || consumed[0].ID != result.IncludedJoinIDs[0] {
		t.Fatalf("consumed joins = %+v included = %+v", consumed, result.IncludedJoins)
	}
	run := result.Run
	if !run.Manual() || run.ThreadID != "thread-1" || run.RunID != "run-1" || run.CardKey != "workspace:A" {
		t.Fatalf("run = %+v", run)
	}
	if run.Project != "project-1" || run.Provider != "codex" || run.Model != "gpt" {
		t.Fatalf("run project settings = %+v", run)
	}
	if len(launcher.handoffs) != 1 || !strings.Contains(launcher.handoffs[0].Prompt, "Feature: Credit Card Categorisation.") || !strings.Contains(launcher.handoffs[0].Prompt, "# Fixture") {
		t.Fatalf("handoff prompt = %q", launcher.handoffs[0].Prompt)
	}
	if !ledger.HasActiveAutomation("workspace:A") {
		t.Fatalf("confirmed run did not become active")
	}

	_, err = manager.Start(StartRequest{Target: manualTarget(), Project: project, Payload: "# Fixture", Title: "Fixture"})
	if err == nil || !isStartError(err, StartDuplicate) {
		t.Fatalf("duplicate error = %v", err)
	}
	if len(launcher.handoffs) != 1 {
		t.Fatalf("duplicate start launched again: %d", len(launcher.handoffs))
	}
}

func TestLinkedNotePayloadTracksTheOriginatingBoardTask(t *testing.T) {
	project := manualProject()
	launcher := &fakeLauncher{result: automation.StartedRunLaunch(automation.ThreadRef{ThreadID: "thread-1"})}
	var ledger automation.Ledger
	manager := &Manager{
		Projects: []Project{project}, Ledger: &ledger, Launcher: launcher, Save: func() error { return nil },
	}
	revision := base64.StdEncoding.EncodeToString([]byte("board-revision"))
	target := Target{
		CardKey: BoardKey("/tmp/board.md", 7), ColumnID: BoardKey("/tmp/board.md", 2),
		CardTitle: "[[Note]]", CardRevision: revision,
	}
	result, err := manager.Start(StartRequest{
		Target: target, Project: project, Payload: "# Note\n\nNote body text.", Title: "Note",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Run.CardKey != target.CardKey || result.Run.CardTitle != "[[Note]]" || result.Run.CardRevision != revision {
		t.Fatalf("tracking identity = %+v", result.Run)
	}
	if !strings.Contains(launcher.handoffs[0].Prompt, "Note body text.") {
		t.Fatalf("payload prompt = %q", launcher.handoffs[0].Prompt)
	}
	if got := manager.AttachedRuns(target); len(got) != 1 || got[0].ThreadID != "thread-1" {
		t.Fatalf("attached runs = %+v", got)
	}
}

func TestManualStartRejectsInvalidProjectAndStalePayload(t *testing.T) {
	launcher := &fakeLauncher{result: automation.StartedRunLaunch(automation.ThreadRef{ThreadID: "thread-1"})}
	var ledger automation.Ledger
	manager := &Manager{Projects: nil, CatalogPath: "/tmp/catalog.json", Ledger: &ledger, Launcher: launcher}

	draftOnly := Project{ID: "remote", Title: "Remote", Repository: "owner/name"}
	_, err := manager.Start(StartRequest{Target: manualTarget(), Project: draftOnly, Payload: "x"})
	if !isStartError(err, StartInvalidProject) || len(launcher.handoffs) != 0 {
		t.Fatalf("invalid project error = %v launches = %d", err, len(launcher.handoffs))
	}

	project := manualProject()
	manager.Projects = []Project{project}
	_, err = manager.Start(StartRequest{
		Target: manualTarget(), Project: project, Payload: "x",
		Validate: func() error { return errors.New("the card changed") },
	})
	if !isStartError(err, StartStale) || len(launcher.handoffs) != 0 || len(ledger.Runs) != 0 {
		t.Fatalf("stale error = %v launches = %d runs = %d", err, len(launcher.handoffs), len(ledger.Runs))
	}
}

func TestManualStartFailureOrDraftCreatesNothingAndIsNotRetried(t *testing.T) {
	project := manualProject()
	cases := []struct {
		name   string
		result automation.LaunchResult
	}{
		{"failed", automation.FailedLaunch("CLI could not start")},
		{"uncertain", automation.UncertainLaunch("CLI timed out")},
		{"draft", automation.DraftOpenedLaunch("t3code://new", "T3 prepared a draft instead")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			launcher := &fakeLauncher{result: tc.result}
			var ledger automation.Ledger
			manager := &Manager{Projects: []Project{project}, Ledger: &ledger, Launcher: launcher, Save: func() error { return nil }}
			_, err := manager.Start(StartRequest{Target: manualTarget(), Project: project, Payload: "x"})
			if !isStartError(err, StartLaunch) {
				t.Fatalf("error = %v", err)
			}
			if len(ledger.Runs) != 0 {
				t.Fatalf("failed launch recorded %+v", ledger.Runs)
			}
			if len(launcher.handoffs) != 1 {
				t.Fatalf("launch was retried %d times", len(launcher.handoffs))
			}
		})
	}
}

func TestConfirmedLaunchWithFailedSaveIsReportedAsSessionOnly(t *testing.T) {
	project := manualProject()
	launcher := &fakeLauncher{result: automation.StartedRunLaunch(automation.ThreadRef{ThreadID: "thread-1"})}
	var ledger automation.Ledger
	manager := &Manager{
		Projects: []Project{project}, Ledger: &ledger, Launcher: launcher,
		Save: func() error { return errors.New("workspace unavailable") },
	}
	result, err := manager.Start(StartRequest{Target: manualTarget(), Project: project, Payload: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Persisted {
		t.Fatalf("unsaved tracking was reported as durable")
	}
	if !strings.Contains(result.Warning, "could not save") || !strings.Contains(result.Warning, "session") {
		t.Fatalf("warning = %q", result.Warning)
	}
	if len(ledger.Runs) != 1 || !ledger.HasActiveAutomation("workspace:A") {
		t.Fatalf("session-only run was dropped")
	}
}

func TestConfirmedLaunchWithoutPersistenceCallbackIsReportedAsSessionOnly(t *testing.T) {
	project := manualProject()
	launcher := &fakeLauncher{result: automation.StartedRunLaunch(automation.ThreadRef{ThreadID: "thread-1"})}
	var ledger automation.Ledger
	manager := &Manager{Projects: []Project{project}, Ledger: &ledger, Launcher: launcher}
	result, err := manager.Start(StartRequest{Target: manualTarget(), Project: project, Payload: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Persisted || !strings.Contains(result.Warning, "session only") {
		t.Fatalf("result = %+v", result)
	}
	if len(ledger.Runs) != 1 || !ledger.HasActiveAutomation("workspace:A") {
		t.Fatalf("session-only run was dropped")
	}
}

func TestTrackingAttachesOnlyWithMatchingTitleAndBoardRevision(t *testing.T) {
	project := manualProject()
	launcher := &fakeLauncher{result: automation.StartedRunLaunch(automation.ThreadRef{ThreadID: "thread-b"})}
	var ledger automation.Ledger
	manager := &Manager{Projects: []Project{project}, Ledger: &ledger, Launcher: launcher, Save: func() error { return nil }}
	revision := base64.StdEncoding.EncodeToString([]byte("board-revision-1"))
	target := Target{CardKey: "board:/tmp/board.md#5", ColumnID: "board:/tmp/board.md#2", CardTitle: "Task A", CardRevision: revision}
	_, err := manager.Start(StartRequest{Target: target, Project: project, Payload: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if got := manager.AttachedRuns(target); len(got) != 1 || got[0].ThreadID != "thread-b" {
		t.Fatalf("attached runs = %+v", got)
	}
	otherTitle := target
	otherTitle.CardTitle = "Task B"
	if got := manager.AttachedRuns(otherTitle); len(got) != 0 {
		t.Fatalf("run attached to a different task: %+v", got)
	}
	otherRevision := target
	otherRevision.CardRevision = base64.StdEncoding.EncodeToString([]byte("board-revision-2"))
	if got := manager.AttachedRuns(otherRevision); len(got) != 0 {
		t.Fatalf("run attached after the board revision changed: %+v", got)
	}
}

func TestManualCompletionStopsOnlyManualTrackingAndSettlementClearsIt(t *testing.T) {
	var ledger automation.Ledger
	ledger.AppendRuns(
		automation.NewManualRun(automation.ThreadRef{ThreadID: "thread-manual"}, automation.ManualRunInput{CardKey: "workspace:A", ColumnID: "workflow:work"}),
		automation.Run{RuleID: "build", RuleName: "Build", CardKey: "workspace:A", ColumnID: "workflow:work", Event: automation.EventAdded, State: automation.RunStarted, ThreadID: "thread-rule", Completion: automation.CompletionT3Tracked},
	)
	manager := &Manager{Ledger: &ledger, Save: func() error { return nil }}
	count, err := manager.CompleteManual("workspace:A")
	if err != nil || count != 1 {
		t.Fatalf("CompleteManual = %d %v", count, err)
	}
	if ledger.HasActiveManual("workspace:A") {
		t.Fatalf("manual run still active")
	}
	if !ledger.HasActiveAutomation("workspace:A") {
		t.Fatalf("configured rule run was cleared")
	}

	var settled automation.Ledger
	settled.AppendRuns(automation.NewManualRun(automation.ThreadRef{ThreadID: "thread-manual"}, automation.ManualRunInput{CardKey: "workspace:A", ColumnID: "workflow:work"}))
	manager = &Manager{Ledger: &settled, Save: func() error { return nil }}
	if !manager.Settle("thread-manual", "completed", "https://t3/thread") {
		t.Fatalf("Settle reported no change")
	}
	if settled.HasActiveManual("workspace:A") || settled.Runs[0].ThreadStatus != "completed" {
		t.Fatalf("settled run = %+v", settled.Runs[0])
	}
}

func TestDetachedBoardRunStaysTrackedAndCanBeCleared(t *testing.T) {
	path := "/tmp/board.md"
	revision1 := base64.StdEncoding.EncodeToString([]byte("board-revision-1"))
	var ledger automation.Ledger
	run := automation.NewManualRun(automation.ThreadRef{ThreadID: "thread-1"}, automation.ManualRunInput{
		CardKey: BoardKey(path, 5), ColumnID: BoardKey(path, 1), CardTitle: "Task A", CardRevision: revision1,
	})
	ledger.AppendRuns(run)
	manager := &Manager{Ledger: &ledger, Save: func() error { return nil }}

	boardText := "## Todo\n\n\n\n\n- [ ] Task A\n## Done\n"
	currentRevision := base64.StdEncoding.EncodeToString([]byte("board-revision-2"))
	if got := manager.DetachedRuns("board-id", path, boardText, currentRevision); len(got) != 1 {
		t.Fatalf("detached runs = %+v", got)
	}
	if got := manager.TrackedManualRuns("board-id", path); len(got) != 1 {
		t.Fatalf("tracked runs = %+v", got)
	}
	if got := manager.DetachedRuns("board-id", path, "## Todo\n\n\n\n\n- [ ] Task A\n## Done\n", revision1); len(got) != 0 {
		t.Fatalf("matching run was reported detached: %+v", got)
	}
	count, err := manager.CompleteManual(BoardKey(path, 5))
	if err != nil || count != 1 || ledger.HasActiveManual(BoardKey(path, 5)) {
		t.Fatalf("complete detached run = %d %v", count, err)
	}
}

func TestCompleteManualForCardClearsDetachedBoardRunsByPath(t *testing.T) {
	path := "/tmp/board.md"
	var ledger automation.Ledger
	ledger.AppendRuns(
		automation.NewManualRun(automation.ThreadRef{ThreadID: "thread-workspace"}, automation.ManualRunInput{CardKey: "workspace:board-id", ColumnID: "workflow:work"}),
		automation.NewManualRun(automation.ThreadRef{ThreadID: "thread-detached"}, automation.ManualRunInput{CardKey: BoardKey(path, 9), ColumnID: BoardKey(path, 1), CardTitle: "Gone", CardRevision: "cmV2"}),
		automation.NewManualRun(automation.ThreadRef{ThreadID: "thread-other"}, automation.ManualRunInput{CardKey: BoardKey("/tmp/other.md", 9), ColumnID: BoardKey("/tmp/other.md", 1)}),
	)
	manager := &Manager{Ledger: &ledger, Save: func() error { return nil }}
	count, err := manager.CompleteManualForCard("board-id", path)
	if err != nil || count != 2 {
		t.Fatalf("CompleteManualForCard = %d %v", count, err)
	}
	if ledger.HasActiveManual("workspace:board-id") || ledger.HasActiveManual(BoardKey(path, 9)) {
		t.Fatalf("card runs stayed active")
	}
	if !ledger.HasActiveManual(BoardKey("/tmp/other.md", 9)) {
		t.Fatalf("another card's run was cleared")
	}
}

func TestUnknownThreadsStayTracked(t *testing.T) {
	requested := []string{"thread-1", "thread-2", "thread-3"}
	snapshots := []ThreadSnapshot{{ThreadID: "thread-2", Status: "running", ActiveRunID: "run-2"}}
	if got := UnknownThreadIDs(requested, snapshots); !reflect.DeepEqual(got, []string{"thread-1", "thread-3"}) {
		t.Fatalf("unknown threads = %v", got)
	}
}

func TestThreadUpdateMarksUnreachableThreadsUnknown(t *testing.T) {
	var ledger automation.Ledger
	ledger.AppendRuns(automation.NewManualRun(automation.ThreadRef{ThreadID: "thread-1"}, automation.ManualRunInput{CardKey: "workspace:A", ColumnID: "workflow:work"}))
	manager := &Manager{Ledger: &ledger, Save: func() error { return nil }}
	changed, err := manager.ApplySnapshots([]ThreadSnapshot{{ThreadID: "thread-1", Status: "running"}}, []string{"thread-2"})
	if err != nil || !changed {
		t.Fatalf("ApplySnapshots = %v %v", changed, err)
	}
	if ledger.Runs[0].ThreadStatus != "running" {
		t.Fatalf("status = %q", ledger.Runs[0].ThreadStatus)
	}
	manager.ApplySnapshots(nil, []string{"thread-1"})
	if ledger.Runs[0].ThreadStatus != "unknown" {
		t.Fatalf("unreachable status = %q", ledger.Runs[0].ThreadStatus)
	}
	manager.ApplySnapshots([]ThreadSnapshot{{ThreadID: "thread-1", Status: "completed", Link: "https://t3/thread"}}, nil)
	if ledger.HasActiveManual("workspace:A") || ledger.Runs[0].ThreadLink != "https://t3/thread" {
		t.Fatalf("settled run = %+v", ledger.Runs[0])
	}
}

type showRunner struct {
	results map[string]ProcessResult
}

func (r *showRunner) Run(executable string, args []string, stdin []byte, timeout time.Duration) ProcessResult {
	if len(args) == 0 {
		return ProcessResult{Status: -1}
	}
	return r.results[args[len(args)-1]]
}

func TestRefreshThreadsPollsTerminalAndUnreachableRuns(t *testing.T) {
	var ledger automation.Ledger
	ledger.AppendRuns(
		automation.NewManualRun(automation.ThreadRef{ThreadID: "thread-1"}, automation.ManualRunInput{CardKey: "workspace:A", ColumnID: "workflow:work"}),
		automation.NewManualRun(automation.ThreadRef{ThreadID: "thread-2"}, automation.ManualRunInput{CardKey: "workspace:B", ColumnID: "workflow:work"}),
	)
	runner := &showRunner{results: map[string]ProcessResult{
		"thread-1": {Status: 0, Output: []byte(`{"thread":{"threadId":"thread-1","status":"completed","link":"https://t3/thread-1"}}`)},
		"thread-2": {Status: 1, Error: []byte("unreachable")},
	}}
	manager := &Manager{Ledger: &ledger, Save: func() error { return nil }}
	cli := &CLI{Executable: "/tmp/t3", Runner: runner, Timeout: time.Second}
	if ids := manager.TrackedThreadIDs(); !reflect.DeepEqual(ids, []string{"thread-1", "thread-2"}) {
		t.Fatalf("tracked ids = %v", ids)
	}
	changed, err := manager.RefreshThreads(cli)
	if err != nil || !changed {
		t.Fatalf("RefreshThreads = %v %v", changed, err)
	}
	if ledger.HasActiveManual("workspace:A") || ledger.Runs[0].ThreadLink != "https://t3/thread-1" {
		t.Fatalf("terminal thread = %+v", ledger.Runs[0])
	}
	if !ledger.HasActiveManual("workspace:B") || ledger.Runs[1].ThreadStatus != "unknown" {
		t.Fatalf("unreachable thread = %+v", ledger.Runs[1])
	}
}

func TestPrepareDraftExpandsTitleAndEnforcesTheLinkLimit(t *testing.T) {
	var joins agents.JoinStack
	joins.AddPrompt("Spec", "Feature: {title}.")
	draft, err := PrepareDraft(joins, "Card body", "Credit Card Categorisation", "rymawby/crow")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(draft.URL)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Scheme != "t3code" || parsed.Host != "new" {
		t.Fatalf("draft url = %q", draft.URL)
	}
	query := parsed.Query()
	if query.Get("repo") != "rymawby/crow" {
		t.Fatalf("repo = %q", query.Get("repo"))
	}
	if query.Get("prompt") != "Feature: Credit Card Categorisation.\n\nCard body" {
		t.Fatalf("prompt = %q", query.Get("prompt"))
	}
	if len(draft.IncludedJoinIDs) != 1 {
		t.Fatalf("included joins = %v", draft.IncludedJoinIDs)
	}

	if _, err := PrepareDraft(agents.JoinStack{}, strings.Repeat("x", 8001), "", "rymawby/crow"); !isDraftError(err, DraftTooLong) {
		t.Fatalf("length error = %v", err)
	}
	if _, err := PrepareDraft(agents.JoinStack{}, strings.Repeat("😀", 4000), "", "rymawby/crow"); err != nil {
		t.Fatalf("8,000 UTF-16 units should be accepted: %v", err)
	}
	if _, err := PrepareDraft(agents.JoinStack{}, strings.Repeat("😀", 4001), "", "rymawby/crow"); !isDraftError(err, DraftTooLong) {
		t.Fatalf("8,001 UTF-16 units error = %v", err)
	}
	if _, err := PrepareDraft(agents.JoinStack{}, "", "", "rymawby/crow"); !isDraftError(err, DraftEmpty) {
		t.Fatalf("empty error = %v", err)
	}
	if _, err := PrepareDraft(agents.JoinStack{}, "x", "", "not a repo"); !isDraftError(err, DraftInvalidRepository) {
		t.Fatalf("repository error = %v", err)
	}
}

func TestLedgerRoundTripsManualTracking(t *testing.T) {
	var ledger automation.Ledger
	run := automation.NewManualRun(automation.ThreadRef{ThreadID: "thread-1", ProjectID: "p", RunID: "r"}, automation.ManualRunInput{
		CardKey: "board:/tmp/board.md#3", ColumnID: "board:/tmp/board.md#1", CardTitle: "Task",
		CardRevision: "cmV2", Provider: "codex", Model: "gpt",
	})
	ledger.AppendRuns(run)
	data, err := json.Marshal(ledger)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := automation.DecodeLedger(data)
	if err != nil {
		t.Fatal(err)
	}
	restored := decoded.Runs[0]
	if !restored.Manual() || restored.ThreadID != "thread-1" || restored.CardTitle != "Task" || restored.CardRevision != "cmV2" {
		t.Fatalf("restored run = %+v", restored)
	}
	if !decoded.HasActiveManual("board:/tmp/board.md#3") {
		t.Fatalf("manual run was not active after reload")
	}
}

func isCLIError(err error, kind CLIErrorKind) bool {
	var target *CLIError
	return errors.As(err, &target) && target.Kind == kind
}

func isStartError(err error, kind StartErrorKind) bool {
	var target *StartError
	return errors.As(err, &target) && target.Kind == kind
}

func isDraftError(err error, kind DraftErrorKind) bool {
	var target *DraftError
	return errors.As(err, &target) && target.Kind == kind
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

func containsSequence(values []string, sequence ...string) bool {
	for i := 0; i+len(sequence) <= len(values); i++ {
		match := true
		for j, item := range sequence {
			if values[i+j] != item {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func TestCLIUsesFixtureProcessAndKeepsPromptOffArgv(t *testing.T) {
	dir := t.TempDir()
	executable := filepath.Join(dir, "fake-t3")
	fixture := "#!/bin/sh\n" + `case "$2" in
start)
    test "$#" -eq 7 && test "$7" = '-' || exit 12
    payload=$(cat)
    test "$payload" = 'fixture $(not a command)' || exit 13
    printf '{"threadId":"fixture-thread","runId":"fixture-run"}\n'
    ;;
show)
    test "$6" = 'fixture-thread' || exit 14
    printf '{"thread":{"threadId":"fixture-thread","status":"completed","pendingRequestCount":0}}\n'
    ;;
*) exit 15 ;;
esac
`
	if err := os.WriteFile(executable, []byte(fixture), 0o700); err != nil {
		t.Fatal(err)
	}
	cli := CLI{Executable: executable, Timeout: 3 * time.Second}
	start, err := cli.Start("fixture-project", "fixture $(not a command)", "Fixture title", "", "")
	if err != nil || start.ThreadID != "fixture-thread" || start.RunID != "fixture-run" {
		t.Fatalf("start = %+v, %v", start, err)
	}
	upstream, err := cli.Show(start.ThreadID)
	if err != nil || upstream.ThreadID != start.ThreadID || !upstream.IsTerminal() {
		t.Fatalf("show = %+v, %v", upstream, err)
	}
}
