package ui

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/automation"
	"crow/tui/internal/capture"
	"crow/tui/internal/host"
	"crow/tui/internal/markdown"
	"crow/tui/internal/observation"
	"crow/tui/internal/safeio"
	"crow/tui/internal/workspace"
)

type observationScripts struct {
	mu    sync.Mutex
	calls []automation.ScriptRequest
}

func (s *observationScripts) Run(request automation.ScriptRequest) automation.ScriptResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, request)
	return automation.ScriptResult{Status: 0}
}

func (s *observationScripts) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func runCommand(m *Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	msg := cmd()
	if msg == nil {
		return
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, nested := range batch {
			runCommand(m, nested)
		}
		return
	}
	m.Update(msg)
}

func mustObserve(t *testing.T, m *Model) {
	t.Helper()
	scan, err := m.observationScanNow()
	if err != nil {
		t.Fatal(err)
	}
	runCommand(m, m.applyObservation(scan))
}

func enableObservationAutomation(t *testing.T, m *Model) {
	t.Helper()
	h, err := m.automationHost()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	m.reloadWorkspaceFromDisk()
}

func TestExternalCaptureAppearsWithoutPressingReload(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "inbox")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	m := newLegacyTestModel(t, Options{})
	if err := m.setCaptureFolder(folder); err != nil {
		t.Fatal(err)
	}
	mustObserve(t, m)

	other, err := workspace.Load(m.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	other.CommitCapture(capture.Request{Title: "Arrived live", Origin: "Alfred"}, "Arrived live", "", nil, nil, time.Unix(10, 0))
	if err := other.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	mustObserve(t, m)
	mustObserve(t, m)

	if len(m.ws.ActiveInbox()) != 1 || m.ws.ActiveInbox()[0].Title != "Arrived live" {
		t.Fatalf("active Inbox = %#v, want the external capture without r", m.ws.ActiveInbox())
	}
	if !strings.Contains(strings.ToLower(m.message), "capture") {
		t.Fatalf("message = %q, want a quiet arrival notice", m.message)
	}
	press(m, tea.KeyPressMsg{Code: 'i', Text: "i"})
	if view := m.View().Content; !strings.Contains(view, "Arrived live") {
		t.Fatalf("Inbox view did not show the external capture:\n%s", view)
	}
}

func TestExternalNoteEditRefreshesAProjectionAndKeepsRetainedDraftAndFocus(t *testing.T) {
	dir := t.TempDir()
	alpha := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	beta := writeNote(t, dir, "Beta.md", "# Beta\n")
	draftPath := writeNote(t, dir, "draft-retained.md", "# Beta draft\n")
	now := time.Unix(200, 0)
	m := newLegacyTestModel(t, Options{Paths: []string{alpha, beta}, Now: func() time.Time { return now }, ObservationDebounce: time.Second})
	m.ws.AddDraft(workspace.Draft{
		ID: "draft-1", TargetPath: beta, DraftPath: draftPath, TargetKind: "note",
		TargetText: "# Beta draft\n", CreatedAt: time.Unix(1, 0).Format(time.RFC3339),
	})
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	m.refresh()
	focused := m.focusedCard()
	if focused == nil {
		t.Fatal("no card was focused")
	}
	focusedID := focused.Membership.ID
	mustObserve(t, m)

	if err := os.WriteFile(beta, []byte("# Beta changed\nexternal body\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	now = now.Add(10 * time.Millisecond)
	mustObserve(t, m)
	now = now.Add(2 * time.Second)
	mustObserve(t, m)

	if got := m.cardByTitle("Beta changed"); got == nil {
		t.Fatalf("cards = %#v, want the externally edited projection", m.cards)
	}
	if got := m.focusedCard(); got == nil || got.Membership.ID != focusedID {
		t.Fatalf("focus = %#v, want the original card", got)
	}
	if len(m.ws.Drafts) != 1 {
		t.Fatalf("drafts = %#v, want the retained draft preserved", m.ws.Drafts)
	}
	if data, err := os.ReadFile(draftPath); err != nil || string(data) != "# Beta draft\n" {
		t.Fatalf("retained draft = %q, %v", data, err)
	}
}

func TestExternalBoardEditRefreshesTheOpenBoardAndDispatchesOnce(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n## Done\n")
	folder := filepath.Join(dir, "automation")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	parsed := mustParseBoard(t, boardPath)
	columnID := parsed.Columns[1].ID
	canonicalBoard, err := canonicalPath(boardPath)
	if err != nil {
		t.Fatal(err)
	}
	rules := "version: 1\nrules:\n  - id: board-add\n    name: Board add\n    column: '" + observation.BoardColumnID(canonicalBoard, columnID) +
		"'\n    columnName: Done\n    event: added\n    action:\n      type: script\n      script: /scripts/add.sh\n    completion: manual\n"
	if err := os.WriteFile(filepath.Join(folder, "rules.yaml"), []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	now := time.Unix(100, 0)
	scripts := &observationScripts{}
	m := newLegacyTestModel(t, Options{
		Paths: []string{boardPath}, Now: func() time.Time { return now },
		AutomationScripts: scripts, ObservationDebounce: time.Second,
	})
	enableObservationAutomation(t, m)
	mustObserve(t, m)

	updated := readFile(t, boardPath) + "- [ ] External arrival\n"
	if err := os.WriteFile(boardPath, []byte(updated), 0o600); err != nil {
		t.Fatal(err)
	}
	now = now.Add(10 * time.Millisecond)
	mustObserve(t, m)
	if scripts.count() != 0 {
		t.Fatal("a debounced external change ran its script immediately")
	}
	now = now.Add(2 * time.Second)
	mustObserve(t, m)
	if view := m.View().Content; !strings.Contains(view, "External arriv") {
		t.Fatalf("the open board did not refresh without r:\n%s", view)
	}
	if scripts.count() != 1 {
		t.Fatalf("script runs = %d, want exactly one observed dispatch", scripts.count())
	}
	now = now.Add(3 * time.Second)
	mustObserve(t, m)
	if scripts.count() != 1 {
		t.Fatalf("script runs = %d, want the same observed change deduplicated", scripts.count())
	}
}

func TestOwnBoardMoveIsNotReportedAsAnExternalChange(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n## Done\n")
	folder := filepath.Join(dir, "automation")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	board := mustParseBoard(t, boardPath)
	canonicalBoard, err := canonicalPath(boardPath)
	if err != nil {
		t.Fatal(err)
	}
	destination := observation.BoardColumnID(canonicalBoard, board.Columns[1].ID)
	rules := "version: 1\nrules:\n  - id: board-added\n    name: Board added\n    column: '" + destination +
		"'\n    columnName: Done\n    event: added\n    action:\n      type: script\n      script: /scripts/add.sh\n    completion: manual\n"
	if err := os.WriteFile(filepath.Join(folder, "rules.yaml"), []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	scripts := &observationScripts{}
	m := newLegacyTestModel(t, Options{
		Paths: []string{boardPath}, AutomationScripts: scripts,
		Now: func() time.Time { return time.Unix(500, 0) }, ObservationDebounce: time.Millisecond,
	})
	enableObservationAutomation(t, m)
	mustObserve(t, m)
	press(m, tea.KeyPressMsg{Code: 'l', Text: "L", Mod: tea.ModShift})
	if words := readFile(t, boardPath); !strings.Contains(words, "## Done\n- [ ] Alpha") {
		t.Fatalf("board = %q, want the move applied", words)
	}
	committed := scripts.count()
	time.Sleep(2 * time.Millisecond)
	mustObserve(t, m)
	if scripts.count() != committed {
		t.Fatalf("script runs = %d, want Crow's own move not observed again (committed %d)", scripts.count(), committed)
	}
}

func TestAmbiguousExternalBoardEditIsReportedWithoutDispatch(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Repeat\n  first\n## Done\n- [ ] Repeat\n  second\n")
	folder := filepath.Join(dir, "automation")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	board := mustParseBoard(t, boardPath)
	canonicalBoard, err := canonicalPath(boardPath)
	if err != nil {
		t.Fatal(err)
	}
	rules := "version: 1\nrules:\n  - id: any-edit\n    name: Any edit\n    column: '" + observation.BoardColumnID(canonicalBoard, board.Columns[0].ID) +
		"'\n    columnName: To do\n    event: edited\n    action:\n      type: script\n      script: /scripts/edit.sh\n    completion: manual\n"
	if err := os.WriteFile(filepath.Join(folder, "rules.yaml"), []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	now := time.Unix(900, 0)
	scripts := &observationScripts{}
	m := newLegacyTestModel(t, Options{
		Paths: []string{boardPath}, Now: func() time.Time { return now },
		AutomationScripts: scripts, ObservationDebounce: time.Second,
	})
	enableObservationAutomation(t, m)
	mustObserve(t, m)
	updated := strings.Replace(readFile(t, boardPath), "  first", "  changed", 1)
	if err := os.WriteFile(boardPath, []byte(updated), 0o600); err != nil {
		t.Fatal(err)
	}
	now = now.Add(10 * time.Millisecond)
	mustObserve(t, m)
	now = now.Add(2 * time.Second)
	mustObserve(t, m)
	if scripts.count() != 0 {
		t.Fatal("an ambiguous duplicate title executed a rule")
	}
	if !strings.Contains(strings.ToLower(m.message), "ambig") {
		t.Fatalf("message = %q, want an ambiguity notice", m.message)
	}
}

func TestT3StatusPollIsAppliedWithoutBlockingAndPreservesTheScreen(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Note.md", "# Note\n")
	m := newLegacyTestModel(t, Options{Paths: []string{note}})
	manual := true
	m.ws.Automation.AppendRuns(automation.Run{
		ID: "manual-1", RuleID: automation.ManualRuleID, RuleName: automation.ManualRuleName,
		CardKey: "workspace:" + m.ws.Files[0].ID, State: automation.RunStarted,
		Completion: automation.CompletionT3Tracked, StartedAt: time.Unix(1, 0),
		ThreadID: "thread-1", ManualRun: &manual,
	})
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	m.t3Poller = func() (host.PollResult, error) {
		latest, err := workspace.Load(m.workspacePath)
		if err != nil {
			return host.PollResult{}, err
		}
		latest.Automation.MarkThreadUnknown("thread-1")
		if err := latest.Save(m.workspacePath); err != nil {
			return host.PollResult{}, err
		}
		return host.PollResult{Changed: true, Snapshots: 1, Settled: []string{"thread-1"}}, nil
	}
	if cmd := m.t3StatusTickCmd(); cmd == nil {
		t.Fatal("no periodic T3 status tick was scheduled")
	}
	cmd := m.t3StatusCmd()
	if cmd == nil {
		t.Fatal("no T3 poll command was produced")
	}
	m.Update(cmd())
	if m.screen != ScreenWorkspace || m.mode != ModeNormal {
		t.Fatalf("screen/mode = %v/%v, want the active view preserved", m.screen, m.mode)
	}
	if !strings.Contains(m.message, "T3") {
		t.Fatalf("message = %q, want a settled status notice", m.message)
	}
}

func mustParseBoard(t *testing.T, path string) markdown.Board {
	t.Helper()
	return markdown.ParseBoard(readFile(t, path))
}

func uiBoardIDs(t *testing.T, path string) (int, int) {
	t.Helper()
	board := mustParseBoard(t, path)
	return board.Columns[0].ID, board.Columns[0].Cards[0].ID
}

func TestManualReloadDoesNotEraseAFollowingObservedBoardDispatch(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n## Done\n")
	folder := filepath.Join(dir, "automation")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	board := mustParseBoard(t, boardPath)
	canonicalBoard, err := canonicalPath(boardPath)
	if err != nil {
		t.Fatal(err)
	}
	rules := "version: 1\nrules:\n  - id: done-add\n    name: Done add\n    column: '" + observation.BoardColumnID(canonicalBoard, board.Columns[1].ID) +
		"'\n    columnName: Done\n    event: added\n    action:\n      type: script\n      script: /scripts/add.sh\n    completion: manual\n"
	if err := os.WriteFile(filepath.Join(folder, "rules.yaml"), []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	now := time.Unix(600, 0)
	scripts := &observationScripts{}
	m := newLegacyTestModel(t, Options{
		Paths: []string{boardPath}, Now: func() time.Time { return now },
		AutomationScripts: scripts, ObservationDebounce: time.Second,
	})
	enableObservationAutomation(t, m)
	mustObserve(t, m)
	if err := os.WriteFile(boardPath, []byte(readFile(t, boardPath)+"- [ ] External\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The user presses r while the change is still unobserved. The manual
	// reload must not consume the external event.
	press(m, tea.KeyPressMsg{Code: 'r', Text: "r"})
	now = now.Add(2 * time.Second)
	mustObserve(t, m)
	now = now.Add(2 * time.Second)
	mustObserve(t, m)
	if scripts.count() != 1 {
		t.Fatalf("script runs = %d, want the observed external addition after r", scripts.count())
	}
}

func TestAgentOwnedRevisionIsNotReportedAsExternal(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Note.md", "# Note\n")
	folder := filepath.Join(dir, "automation")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	canonicalNote, err := canonicalPath(note)
	if err != nil {
		t.Fatal(err)
	}
	rules := "version: 1\nrules:\n  - id: note-edit\n    name: Note edit\n    column: 'workflow:triage'\n    event: edited\n    action:\n      type: script\n      script: /scripts/edit.sh\n    completion: manual\n"
	if err := os.WriteFile(filepath.Join(folder, "rules.yaml"), []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	now := time.Unix(700, 0)
	scripts := &observationScripts{}
	m := newLegacyTestModel(t, Options{
		Paths: []string{note}, Now: func() time.Time { return now },
		AutomationScripts: scripts, ObservationDebounce: time.Second,
	})
	enableObservationAutomation(t, m)
	mustObserve(t, m)
	external := "# Note\nAgent-applied body\n"
	if err := os.WriteFile(note, []byte(external), 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot, err := safeio.Read(note)
	if err != nil {
		t.Fatal(err)
	}
	m.agentRuntimes["agent-1"] = &agentRuntime{spec: agentSpec{Path: canonicalNote, Revision: snapshot.Revision}}
	now = now.Add(2 * time.Second)
	mustObserve(t, m)
	if scripts.count() != 0 {
		t.Fatalf("script runs = %d, want the agent-owned revision suppressed", scripts.count())
	}
}

func TestExternalBoardRefreshKeepsTheSameDuplicateColumnSelection(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Done\n- [ ] Same\n## Done\n- [ ] Same\n")
	now := time.Unix(800, 0)
	m := newLegacyTestModel(t, Options{
		Paths: []string{boardPath}, Now: func() time.Time { return now }, ObservationDebounce: time.Second,
	})
	if m.board == nil {
		t.Fatal("the board did not open")
	}
	m.board.selection = position{Col: 1, Row: 0}
	before := readFile(t, boardPath)
	updated := strings.Replace(before, "- [ ] Same\n", "- [ ] Same\n- [ ] Arrival\n", 1)
	if err := os.WriteFile(boardPath, []byte(updated), 0o600); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Second)
	mustObserve(t, m)
	now = now.Add(2 * time.Second)
	mustObserve(t, m)
	if m.board.selection.Col != 1 {
		t.Fatalf("selection column = %d, want the second duplicate Done column preserved", m.board.selection.Col)
	}
	if item := m.selectedBoardItem(); item == nil || item.Text != "Same" {
		t.Fatalf("selected item = %#v, want the same task in the second column", item)
	}
	if !strings.Contains(m.View().Content, "Arrival") {
		t.Fatalf("the board did not show the external arrival:\n%s", m.View().Content)
	}
}

func TestExternalBoardEditRefreshesAnOpenBoardWhileReviewingInbox(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n")
	now := time.Unix(850, 0)
	m := newLegacyTestModel(t, Options{
		Paths: []string{boardPath}, Now: func() time.Time { return now }, ObservationDebounce: time.Second,
	})
	press(m, tea.KeyPressMsg{Code: 'i', Text: "i"})
	if m.screen != ScreenInbox {
		t.Fatalf("screen = %v, want Inbox", m.screen)
	}
	if err := os.WriteFile(boardPath, []byte(readFile(t, boardPath)+"- [ ] Arrival\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Second)
	mustObserve(t, m)
	now = now.Add(2 * time.Second)
	mustObserve(t, m)
	if m.screen != ScreenInbox {
		t.Fatalf("screen = %v, observation must not switch screens", m.screen)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.screen != ScreenBoard {
		t.Fatalf("screen = %v, want the board returned from Inbox", m.screen)
	}
	if view := m.View().Content; !strings.Contains(view, "Arrival") {
		t.Fatalf("the board was stale after returning from Inbox:\n%s", view)
	}
}
