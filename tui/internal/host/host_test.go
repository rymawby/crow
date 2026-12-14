package host

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"crow/tui/internal/automation"
	"crow/tui/internal/capture"
	"crow/tui/internal/filing"
	"crow/tui/internal/handoff"
	"crow/tui/internal/ingress"
	"crow/tui/internal/markdown"
	"crow/tui/internal/workspace"
)

const testRules = `
version: 1
rules:
  - id: inbox-script
    name: Inbox script
    column: inbox
    event: added
    action:
      type: script
      script: /scripts/inbox.sh
    completion: manual
`

type fakeScripts struct {
	mu      sync.Mutex
	calls   []automation.ScriptRequest
	result  automation.ScriptResult
	failure error
}

func (f *fakeScripts) Run(request automation.ScriptRequest) automation.ScriptResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, request)
	return f.result
}

func (f *fakeScripts) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type fakeLauncher struct {
	mu     sync.Mutex
	calls  []automation.Handoff
	result automation.LaunchResult
}

func (f *fakeLauncher) Launch(hand automation.Handoff) automation.LaunchResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, hand)
	return f.result
}

func (f *fakeLauncher) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type fakeRunner struct {
	mu     sync.Mutex
	shows  map[string]handoff.ProcessResult
	fail   map[string]bool
	starts []string
}

func (f *fakeRunner) Run(executable string, arguments []string, stdin []byte, timeout time.Duration) handoff.ProcessResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(arguments) > 0 && arguments[0] == "thread" && len(arguments) > 1 {
		switch arguments[1] {
		case "show":
			for id, result := range f.shows {
				for _, argument := range arguments {
					if argument == id {
						return result
					}
				}
			}
			for id := range f.fail {
				for _, argument := range arguments {
					if argument == id {
						return handoff.ProcessResult{Status: 1, Error: []byte("thread unreachable")}
					}
				}
			}
		case "start":
			f.starts = append(f.starts, strings.Join(arguments, " "))
		}
	}
	return handoff.ProcessResult{Status: 0, Output: []byte(`{"threadId":"thread-started"}`)}
}

func testHost(t *testing.T, dir string, options Options) *Host {
	t.Helper()
	if options.Now == nil {
		options.Now = func() time.Time { return time.Unix(1000, 0) }
	}
	if options.Getenv == nil {
		options.Getenv = func(string) string { return "" }
	}
	options.GOOS = "linux"
	h, err := Open(options)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func writeRules(t *testing.T, folder, text string) {
	t.Helper()
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "rules.yaml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeWorkspace(t *testing.T, path string) *workspace.Workspace {
	t.Helper()
	ws := workspace.New()
	if err := ws.Save(path); err != nil {
		t.Fatal(err)
	}
	return ws
}

func inboxEvent() automation.Event {
	return automation.Event{
		Kind: automation.EventAdded, CardKey: "inbox:item-1", ColumnID: "inbox",
		ColumnName: "Inbox", Title: "Test capture", Origin: "Alfred",
	}
}

func TestBaselineRequiresExplicitPermissionAndPausesExternalEdits(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	writeWorkspace(t, workspacePath)
	folder := filepath.Join(dir, "automation")
	writeRules(t, folder, testRules)
	scripts := &fakeScripts{}
	h := testHost(t, dir, Options{WorkspacePath: workspacePath, AutomationFolder: folder, ScriptExecutor: scripts})

	changed, err := h.EnsureBaseline()
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("the first baseline was not persisted")
	}
	status, err := h.AutomationStatus()
	if err != nil {
		t.Fatal(err)
	}
	if status.Enabled {
		t.Fatal("a baseline auto-enabled migrated rule scripts")
	}
	if !status.Baselined || len(status.Pending) == 0 {
		t.Fatalf("status = %+v", status)
	}
	outcome, err := h.DispatchCommitted(inboxEvent(), "rev-1")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 0 {
		t.Fatal("a script ran without acknowledgment")
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunSkipped {
		t.Fatalf("unacknowledged runs = %+v", outcome.Runs)
	}
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	outcome, err = h.DispatchCommitted(inboxEvent(), "rev-2")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 1 {
		t.Fatalf("acknowledged script calls = %d", scripts.count())
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunStarted {
		t.Fatalf("acknowledged runs = %+v", outcome.Runs)
	}

	writeRules(t, folder, strings.Replace(testRules, "Inbox script", "Inbox script edited", 1))
	status, err = h.AutomationStatus()
	if err != nil {
		t.Fatal(err)
	}
	if len(status.Pending) != 1 || status.Pending[0].Valid == false {
		t.Fatalf("external change status = %+v", status)
	}
	outcome, err = h.DispatchCommitted(inboxEvent(), "rev-3")
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 1 {
		t.Fatal("an externally edited script ran before acknowledgment")
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunSkipped {
		t.Fatalf("external change runs = %+v", outcome.Runs)
	}
}

func TestCommittedEventClaimIsSharedAcrossCooperatingHosts(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	writeWorkspace(t, workspacePath)
	folder := filepath.Join(dir, "automation")
	writeRules(t, folder, testRules)
	first := &fakeScripts{}
	second := &fakeScripts{}
	h1 := testHost(t, dir, Options{WorkspacePath: workspacePath, AutomationFolder: folder, ScriptExecutor: first})
	h2 := testHost(t, dir, Options{WorkspacePath: workspacePath, AutomationFolder: folder, ScriptExecutor: second})
	if _, err := h1.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	firstOutcome, err := h1.DispatchCommitted(inboxEvent(), "rev-shared")
	if err != nil {
		t.Fatal(err)
	}
	secondOutcome, err := h2.DispatchCommitted(inboxEvent(), "rev-shared")
	if err != nil {
		t.Fatal(err)
	}
	if !firstOutcome.Dispatched || secondOutcome.Duplicate {
		// The first must dispatch, the second must be a duplicate.
	}
	if !firstOutcome.Dispatched {
		t.Fatalf("first outcome = %+v", firstOutcome)
	}
	if !secondOutcome.Duplicate {
		t.Fatalf("second outcome = %+v", secondOutcome)
	}
	if first.count() != 1 || second.count() != 0 {
		t.Fatalf("script calls = %d/%d", first.count(), second.count())
	}
	ws, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws.Automation.Runs) != 1 {
		t.Fatalf("persisted runs = %+v", ws.Automation.Runs)
	}
}

func TestManualDraftNeverStartsAndExplicitStartPersistsThenSettles(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	writeWorkspace(t, workspacePath)
	launcher := &fakeLauncher{result: automation.StartedRunLaunch(automation.ThreadRef{ThreadID: "thread-manual", ProjectID: "p1", RunID: "run-1"})}
	runner := &fakeRunner{shows: map[string]handoff.ProcessResult{
		"thread-manual": {Status: 0, Output: []byte(`{"thread":{"threadId":"thread-manual","status":"completed","link":"https://t3/threads/p1/thread-manual"}}`)},
	}}
	project := handoff.Project{ID: "p1", Title: "Crow", Path: dir, Repository: "owner/crow"}
	h := testHost(t, dir, Options{
		WorkspacePath: workspacePath,
		Projects:      []handoff.Project{project},
		T3Launcher:    launcher,
		T3CLI:         &handoff.CLI{Executable: "/fake/t3", Runner: runner, Timeout: time.Second},
	})
	target := ManualTarget{CardKey: "workspace:card-1", ColumnID: "workflow:work"}
	draft, err := h.Manual(ManualInput{Mode: handoff.ModePrepareDraft, Target: target, Project: project, Payload: "Build the card", Title: "Build"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(draft.Draft.URL, "t3code://new?") || draft.Draft.Text != "Build the card" {
		t.Fatalf("draft = %+v", draft)
	}
	if launcher.count() != 0 {
		t.Fatal("preparing a draft started a run")
	}
	if ws, _ := workspace.Load(workspacePath); len(ws.Automation.Runs) != 0 {
		t.Fatal("preparing a draft recorded a run")
	}

	started, err := h.Manual(ManualInput{Mode: handoff.ModeStartAndTrack, Target: target, Project: project, Payload: "Build the card", Title: "Build"})
	if err != nil {
		t.Fatal(err)
	}
	if launcher.count() != 1 || started.Run.ThreadID != "thread-manual" || !started.Persisted {
		t.Fatalf("started = %+v launcher calls = %d", started, launcher.count())
	}
	ws, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws.Automation.Runs) != 1 || !ws.Automation.Runs[0].IsManual() {
		t.Fatalf("persisted runs = %+v", ws.Automation.Runs)
	}
	if !h.BlocksMovement(target.CardKey) {
		t.Fatal("an active manual run did not block movement")
	}
	if _, err := h.Manual(ManualInput{Mode: handoff.ModeStartAndTrack, Target: target, Project: project, Payload: "Again", Title: "Again"}); err == nil {
		t.Fatal("a duplicate manual start was allowed")
	}
	if launcher.count() != 1 {
		t.Fatalf("duplicate start launched %d times", launcher.count())
	}
	poll, err := h.RefreshThreads()
	if err != nil {
		t.Fatal(err)
	}
	if !poll.Changed || len(poll.Settled) != 1 || poll.Settled[0] != "thread-manual" {
		t.Fatalf("poll = %+v", poll)
	}
	if h.BlocksMovement(target.CardKey) {
		t.Fatal("a settled run still blocked movement")
	}
}

func TestCommittedEventsUseStableCardColumnAndFrontMatterData(t *testing.T) {
	dir := t.TempDir()
	note := filepath.Join(dir, "note.md")
	if err := os.WriteFile(note, []byte("---\nproject: Crow\nmodel: fast\ntags: [a, b]\n---\n# Note\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	item := capture.Item{ID: "item-1", Title: "Captured", Origin: "Alfred", NotePath: note}
	event := CaptureEvent(item)
	if event.Kind != automation.EventAdded || event.CardKey != "inbox:item-1" || event.ColumnID != "inbox" || event.Title != "Captured" {
		t.Fatalf("capture event = %+v", event)
	}
	if event.FrontMatter["project"] != "Crow" || event.FrontMatter["model"] != "fast" {
		t.Fatalf("front matter = %+v", event.FrontMatter)
	}
	filed := capture.Item{ID: "item-2", Title: "Filed"}
	workflow := FilingEvent(filing.Result{Item: filed, MembershipID: "membership-1"}, markdown.Work)
	if workflow.CardKey != "workspace:membership-1" || workflow.ColumnID != "workflow:work" || workflow.ColumnName != "Work" {
		t.Fatalf("workflow event = %+v", workflow)
	}
	itemID := 4
	board := FilingEvent(filing.Result{Item: filed, BoardPath: "/tmp/Board.md", ColumnID: 2, ColumnTitle: "Done", BoardItemID: &itemID}, "")
	if board.CardKey != "board:/tmp/Board.md#4" || board.ColumnID != "board:/tmp/Board.md#2" || board.ColumnName != "Done" {
		t.Fatalf("board event = %+v", board)
	}
}

func TestSettingsRoundTripWithoutExecutableInput(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	writeWorkspace(t, workspacePath)
	folder := filepath.Join(dir, "automation")
	catalog := filepath.Join(dir, "t3.json")
	h := testHost(t, dir, Options{WorkspacePath: workspacePath})
	settings, err := h.SaveSettings(SettingsUpdate{AutomationFolder: &folder, T3ProjectsPath: &catalog, T3CLIPath: strPtr("/opt/t3")})
	if err != nil {
		t.Fatal(err)
	}
	if settings.AutomationFolder != folder || settings.T3ProjectsPath != catalog || settings.T3CLIPath != "/opt/t3" {
		t.Fatalf("settings = %+v", settings)
	}
	reopened := testHost(t, dir, Options{WorkspacePath: workspacePath})
	settings, err = reopened.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if settings.AutomationFolder != folder || settings.T3CLIPath != "/opt/t3" {
		t.Fatalf("reopened settings = %+v", settings)
	}
}

func TestCaptureAndFilingHooksDoNotUndoTheCommit(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	writeWorkspace(t, workspacePath)
	folder := filepath.Join(dir, "automation")
	writeRules(t, folder, testRules)
	service := ingress.Service{
		WorkspacePath: workspacePath,
		StagingRoot:   filepath.Join(dir, "staging"),
		Now:           func() time.Time { return time.Unix(1, 0) },
	}
	scripts := &fakeScripts{result: automation.ScriptResult{Status: 2, Error: "script failed"}}
	h := testHost(t, dir, Options{WorkspacePath: workspacePath, AutomationFolder: folder, ScriptExecutor: scripts})
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	service.Committed = h.CaptureCommitted
	result, err := service.CaptureRequest(capture.Request{Title: "Hook capture"})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Outcome.Created || scripts.count() != 1 {
		t.Fatalf("capture = %+v calls = %d", result, scripts.count())
	}
	ws, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws.Automation.Runs) != 1 || ws.Automation.Runs[0].State != automation.RunFailed {
		t.Fatalf("recorded runs = %+v", ws.Automation.Runs)
	}
}

func strPtr(value string) *string { return &value }

func TestManualBoardRunDetachesOnRevisionChangeAndStaysClearable(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	ws := writeWorkspace(t, workspacePath)
	boardPath := filepath.Join(dir, "Board.md")
	boardText := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Task A\n## Done\n"
	if err := os.WriteFile(boardPath, []byte(boardText), 0o600); err != nil {
		t.Fatal(err)
	}
	board := markdown.ParseBoard(boardText)
	if len(board.Columns) == 0 || len(board.Columns[0].Cards) == 0 {
		t.Fatalf("board parse = %+v", board)
	}
	itemID := board.Columns[0].Cards[0].ID
	columnID := board.Columns[0].ID
	run := automation.NewManualRun(automation.ThreadRef{ThreadID: "thread-board"}, automation.ManualRunInput{
		CardKey:   handoff.BoardKey(boardPath, itemID),
		ColumnID:  "board:" + boardPath + "#" + strconv.Itoa(columnID),
		CardTitle: "Task A", CardRevision: "rev-1", ProjectID: "p1", Now: time.Unix(2, 0),
	})
	ws.Automation.AppendRuns(run)
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	h := testHost(t, dir, Options{WorkspacePath: workspacePath})
	target := ManualTarget{
		CardKey: handoff.BoardKey(boardPath, itemID), ColumnID: "board:" + boardPath + "#" + strconv.Itoa(columnID),
		CardTitle: "Task A", CardRevision: "rev-1",
	}
	if runs := h.AttachedRuns(target); len(runs) != 1 {
		t.Fatalf("attached runs = %+v", runs)
	}
	target.CardRevision = "rev-2"
	if runs := h.AttachedRuns(target); len(runs) != 0 {
		t.Fatalf("a changed revision still attached: %+v", runs)
	}
	detached := h.DetachedRuns("card-1", boardPath, boardText, "rev-2")
	if len(detached) != 1 {
		t.Fatalf("detached runs = %+v", detached)
	}
	count, err := h.CompleteManualForCard("card-1", boardPath)
	if err != nil || count != 1 {
		t.Fatalf("complete = %d err = %v", count, err)
	}
	if runs := h.DetachedRuns("card-1", boardPath, boardText, "rev-2"); len(runs) != 0 {
		t.Fatalf("cleared run still listed: %+v", runs)
	}
}

func TestUnreachableThreadStaysTrackedAsUnknownUntilManuallyCompleted(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	writeWorkspace(t, workspacePath)
	launcher := &fakeLauncher{result: automation.StartedRunLaunch(automation.ThreadRef{ThreadID: "thread-unknown", ProjectID: "p1"})}
	runner := &fakeRunner{shows: map[string]handoff.ProcessResult{}, fail: map[string]bool{"thread-unknown": true}}
	project := handoff.Project{ID: "p1", Title: "Crow", Path: dir}
	h := testHost(t, dir, Options{
		WorkspacePath: workspacePath, Projects: []handoff.Project{project},
		T3Launcher: launcher,
		T3CLI:      &handoff.CLI{Executable: "/fake/t3", Runner: runner, Timeout: time.Second},
	})
	target := ManualTarget{CardKey: "workspace:card-unknown", ColumnID: "workflow:work"}
	if _, err := h.Manual(ManualInput{Mode: handoff.ModeStartAndTrack, Target: target, Project: project, Payload: "Build", Title: "Build"}); err != nil {
		t.Fatal(err)
	}
	poll, err := h.RefreshThreads()
	if err != nil {
		t.Fatal(err)
	}
	if len(poll.Unknown) != 1 || poll.Unknown[0] != "thread-unknown" {
		t.Fatalf("poll = %+v", poll)
	}
	ws, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws.Automation.Runs) != 1 || !ws.Automation.Runs[0].Active() || ws.Automation.Runs[0].ThreadStatus != "unknown" {
		t.Fatalf("unknown run = %+v", ws.Automation.Runs)
	}
	if !h.BlocksMovement(target.CardKey) {
		t.Fatal("an unknown thread stopped blocking movement")
	}
	if count, err := h.CompleteManual(target.CardKey); err != nil || count != 1 {
		t.Fatalf("manual completion = %d err = %v", count, err)
	}
	if h.BlocksMovement(target.CardKey) {
		t.Fatal("manual completion left the movement guard")
	}
}

type delayedFixtureLaunch struct {
	started chan struct{}
	release chan struct{}
	calls   atomic.Int32
}

func (f *delayedFixtureLaunch) Launch(automation.Handoff) automation.LaunchResult {
	if f.calls.Add(1) == 1 {
		close(f.started)
		<-f.release
	}
	return automation.StartedRunLaunch(automation.ThreadRef{ThreadID: "fixture-thread", RunID: "fixture-run"})
}

func TestConcurrentManualStartIsRejectedWhileFirstLaunchIsPending(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "workspace.json")
	writeWorkspace(t, path)
	launcher := &delayedFixtureLaunch{started: make(chan struct{}), release: make(chan struct{})}
	project := handoff.Project{ID: "fixture", Path: dir, Title: "Fixture"}
	options := Options{WorkspacePath: path, T3Launcher: launcher, Projects: []handoff.Project{project}}
	first, second := testHost(t, dir, options), testHost(t, dir, options)
	input := ManualInput{Mode: handoff.ModeStartAndTrack, Target: ManualTarget{CardKey: "workspace:card-1"}, Project: project, Title: "Fixture", Payload: "Fixture"}
	done := make(chan error, 1)
	go func() { _, err := first.Manual(input); done <- err }()
	select {
	case <-launcher.started:
	case <-time.After(3 * time.Second):
		close(launcher.release)
		t.Fatal("the first fixture launch did not start")
	}
	_, err := second.Manual(input)
	close(launcher.release)
	if firstErr := <-done; firstErr != nil {
		t.Fatal(firstErr)
	}
	if err == nil || launcher.calls.Load() != 1 {
		t.Fatalf("overlapping manual starts reached the launcher %d times (second error %v)", launcher.calls.Load(), err)
	}
}
