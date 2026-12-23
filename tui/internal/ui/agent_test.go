package ui

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/agents"
	"crow/tui/internal/markdown"
	"crow/tui/internal/workspace"
)

// --- Fixtures ---------------------------------------------------------------

type fakeAgentProcess struct {
	mu          sync.Mutex
	out         bytes.Buffer
	notify      chan struct{}
	writes      bytes.Buffer
	resizes     [][2]int
	done        chan struct{}
	closed      bool
	exitCode    int32
	onWrite     func([]byte)
	readEntries int
	waiting     int
}

func newFakeAgentProcess() *fakeAgentProcess {
	return &fakeAgentProcess{notify: make(chan struct{}), done: make(chan struct{})}
}

func (p *fakeAgentProcess) Read(buffer []byte) (int, error) {
	p.mu.Lock()
	p.readEntries++
	for {
		if p.out.Len() > 0 {
			n, _ := p.out.Read(buffer)
			p.mu.Unlock()
			return n, nil
		}
		if p.closed {
			p.mu.Unlock()
			return 0, io.EOF
		}
		notify := p.notify
		p.waiting++
		p.mu.Unlock()
		<-notify
		p.mu.Lock()
		p.waiting--
	}
}

func (p *fakeAgentProcess) Write(buffer []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return 0, io.ErrClosedPipe
	}
	n, _ := p.writes.Write(buffer)
	if p.onWrite != nil {
		p.onWrite(buffer)
	}
	return n, nil
}

func (p *fakeAgentProcess) Resize(columns, rows int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.resizes = append(p.resizes, [2]int{columns, rows})
	return nil
}

func (p *fakeAgentProcess) Wait() (int32, error) {
	<-p.done
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.exitCode, nil
}

func (p *fakeAgentProcess) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.closed = true
		close(p.done)
		close(p.notify)
	}
	return nil
}

func (p *fakeAgentProcess) Feed(text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.out.WriteString(text)
	close(p.notify)
	p.notify = make(chan struct{})
}

// FeedAndWaitRead feeds provider output and waits until the terminal's read
// loop has consumed it and re-entered Read, which proves the mode/readiness
// sequence in the chunk has been processed (including MarkReady).
func (p *fakeAgentProcess) FeedAndWaitRead(text string) {
	p.mu.Lock()
	waiting := p.waiting > 0
	target := p.readEntries + 1
	if !waiting {
		target = p.readEntries + 2
	}
	if !p.closed {
		p.out.WriteString(text)
		close(p.notify)
		p.notify = make(chan struct{})
	}
	p.mu.Unlock()
	deadline := time.Now().Add(2 * time.Second)
	for {
		p.mu.Lock()
		done := p.closed || p.readEntries >= target
		p.mu.Unlock()
		if done || time.Now().After(deadline) {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

func (p *fakeAgentProcess) Exit(code int32) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.exitCode = code
	p.closed = true
	close(p.done)
	close(p.notify)
}

func (p *fakeAgentProcess) Written() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.writes.String()
}

type fakeAgentStarter struct {
	mu      sync.Mutex
	starts  []agents.Launch
	procs   []*fakeAgentProcess
	errs    []error
	onStart func(*fakeAgentProcess)
}

func (s *fakeAgentStarter) Start(launch agents.Launch) (agents.Process, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.starts = append(s.starts, launch)
	if len(s.errs) > 0 {
		err := s.errs[0]
		s.errs = s.errs[1:]
		if err != nil {
			return nil, err
		}
	}
	process := newFakeAgentProcess()
	s.procs = append(s.procs, process)
	if s.onStart != nil {
		s.onStart(process)
	}
	return process, nil
}

func (s *fakeAgentStarter) StartCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.starts)
}

func (s *fakeAgentStarter) StartAt(index int) agents.Launch {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.starts[index]
}

func (s *fakeAgentStarter) ProcessAt(index int) *fakeAgentProcess {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.procs[index]
}

func (s *fakeAgentStarter) Last() *fakeAgentProcess {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.procs) == 0 {
		return nil
	}
	return s.procs[len(s.procs)-1]
}

func newAgentTestModel(t *testing.T, notebook string) (*Model, *fakeAgentStarter) {
	t.Helper()
	starter := &fakeAgentStarter{}
	m := newLegacyTestModel(t, Options{
		Paths:             []string{notebook},
		AgentStarter:      starter,
		AgentExecutable:   func(string) bool { return true },
		AgentIsolationEnv: testAgentIsolationEnv(),
	})
	return m, starter
}

func openAgentKey(t *testing.T, m *Model) {
	t.Helper()
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	press(m, tea.KeyPressMsg{Code: 'A', Text: "A", Mod: tea.ModShift})
}

func readyAgent(t *testing.T, m *Model, process *fakeAgentProcess) {
	t.Helper()
	process.Feed("\x1b[?2004hREADY\r\n")
	eventuallyUI(t, func() bool {
		m.pollAgents()
		return m.agent != nil && m.agent.host.State().Kind == agents.ProcessReady
	}, "agent never became ready")
}

type testFileInfo struct{}

func (testFileInfo) Name() string       { return "fixture" }
func (testFileInfo) Size() int64        { return 0 }
func (testFileInfo) Mode() os.FileMode  { return 0o555 }
func (testFileInfo) ModTime() time.Time { return time.Time{} }
func (testFileInfo) IsDir() bool        { return false }
func (testFileInfo) Sys() any           { return nil }

// testAgentIsolationEnv is a deterministic seatbelt plan. The fake starter
// records the wrapper without executing it, so UI tests never depend on the
// host's installed sandbox tools.
func testAgentIsolationEnv() agents.IsolationEnv {
	return agents.IsolationEnv{
		GOOS:    "darwin",
		HomeDir: "/Users/crow-test",
		TempDir: "/private/tmp/crow-test",
		Stat: func(path string) (os.FileInfo, error) {
			if path == "/usr/bin/sandbox-exec" {
				return testFileInfo{}, nil
			}
			return os.Stat(path)
		},
	}
}

func eventuallyUI(t *testing.T, condition func() bool, message string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal(message)
}

func writeStage(t *testing.T, m *Model, content string) {
	t.Helper()
	if m.agent == nil {
		t.Fatal("no agent panel is open")
	}
	if err := os.WriteFile(m.agent.draftPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// --- Leader and target identity --------------------------------------------

func TestSpaceShiftAOpensAnAgentSessionForTheFocusedCard(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nBody stays in place.\n")
	m, starter := newAgentTestModel(t, note)
	openAgentKey(t, m)
	if m.mode != ModeAgent || m.agent == nil {
		t.Fatalf("mode=%v agent=%#v, want an open agent panel", m.mode, m.agent)
	}
	if starter.StartCount() != 1 {
		t.Fatalf("starts = %d, want one", starter.StartCount())
	}
	if m.agent.spec.Target.CardID != m.ws.Files[0].ID {
		t.Fatalf("target card = %q, want the membership identity", m.agent.spec.Target.CardID)
	}
	if m.agent.draft != readFile(t, note) {
		t.Fatalf("draft = %q, want the isolated copy of the note", m.agent.draft)
	}
	launch := starter.StartAt(0)
	if !strings.Contains(launch.Dir, "agent-sessions") {
		t.Fatalf("launch dir = %q, want an isolated staging directory", launch.Dir)
	}
	if readFile(t, note) != "# Alpha\nBody stays in place.\n" {
		t.Fatal("opening a session changed the source note")
	}
}

func TestLowercaseSpaceADoesNotOpenAnAgentSession(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\n")
	m, starter := newAgentTestModel(t, note)
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	press(m, tea.KeyPressMsg{Code: 'a', Text: "a"})
	if m.mode == ModeAgent || starter.StartCount() != 0 {
		t.Fatalf("lowercase Space a opened the agent session: mode=%v starts=%d", m.mode, starter.StartCount())
	}
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	typeText(m, "fa")
	expectPromptKind(t, m, "add-file")
}

func TestBoardPlainTaskUsesATaskScopedDraftAndSavesOnlyItsBlock(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] First\n- [ ] Second\n  only this detail\n## Done\n- [ ] Third\n")
	m, _ := newAgentTestModel(t, boardPath)
	press(m, tea.KeyPressMsg{Code: tea.KeyDown})
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatal("agent panel did not open")
	}
	if m.agent.spec.Kind != "board" || m.agent.spec.Title != "Second" {
		t.Fatalf("spec = %#v, want the focused board task", m.agent.spec)
	}
	if !strings.Contains(m.agent.draft, "Second") {
		t.Fatalf("draft = %q, want the task block", m.agent.draft)
	}
	m.agent.draft = "- [ ] Second\n  rewritten by the agent\n"
	press(m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	text := readFile(t, boardPath)
	if !strings.Contains(text, "- [ ] Second\n  rewritten by the agent") {
		t.Fatalf("board = %q, want only the focused block replaced", text)
	}
	if !strings.Contains(text, "- [ ] First") || !strings.Contains(text, "- [ ] Third") {
		t.Error("saving the focused task changed another card")
	}
}

func TestBoardLinkedTaskTargetsTheNoteInsteadOfTheBoard(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Other.md", "# Other\nOriginal note body.\n")
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] [[Other]]\n")
	m, _ := newAgentTestModel(t, boardPath)
	// Add the linked note to the workspace so the terminal session is allowed
	// to edit it, as the native contract does.
	m.ws.AddFile(newID(), note, "")
	if !m.saveWorkspace() {
		t.Fatal("save failed")
	}
	m.refresh()
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	if m.agent.spec.Kind != "note" || canonical(t, m.agent.spec.Path) != canonical(t, note) {
		t.Fatalf("spec = %#v, want the linked note", m.agent.spec)
	}
	m.agent.draft = "# Other\nRewritten note body.\n"
	press(m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if got := readFile(t, note); got != "# Other\nRewritten note body.\n" {
		t.Fatalf("note = %q, want the agent draft", got)
	}
	if strings.Contains(readFile(t, boardPath), "Rewritten") {
		t.Fatal("saving a linked-note task wrote the board")
	}
}

func TestBoardLinkedTaskAllowsVaultOnlyNoteAgentSession(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "Vault")
	if err := os.MkdirAll(filepath.Join(vault, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	note := writeNote(t, vault, "Popscreen Build Funnel.md", "# Popscreen Build Funnel\n\nOriginal spec.\n")
	boardPath := writeNote(t, vault, filepath.Join("kanban", "Board.md"), "---\nkanban-plugin: board\n---\n## In Progress\n- [ ] [[Popscreen Build Funnel]]\n")
	boardBefore := readFile(t, boardPath)
	starter := &fakeAgentStarter{}
	m := newTestModel(t, Options{
		Paths:             []string{boardPath, vault},
		AgentStarter:      starter,
		AgentExecutable:   func(string) bool { return true },
		AgentIsolationEnv: testAgentIsolationEnv(),
	})
	if m.screen != ScreenBoard || m.board == nil {
		t.Fatalf("screen=%v board=%#v, want standalone board", m.screen, m.board)
	}
	if len(m.ws.Files) != 0 {
		t.Fatalf("fixture unexpectedly has workspace memberships: %#v", m.ws.Files)
	}

	openAgentKey(t, m)
	if m.mode != ModeAgent || m.agent == nil {
		t.Fatalf("agent session did not open for vault-only linked note: mode=%v message=%q", m.mode, m.message)
	}
	spec := m.agent.spec
	if spec.Kind != "note" || canonicalPathOrClean(spec.Path) != canonicalPathOrClean(note) {
		t.Fatalf("spec = %#v, want linked vault note %s", spec, note)
	}
	wantTarget := "note:" + canonicalPathOrClean(note)
	if spec.Target.CardID != wantTarget || spec.MemberID != "" {
		t.Fatalf("target=%#v memberID=%q, want %q with no membership", spec.Target, spec.MemberID, wantTarget)
	}
	target, err := m.agentTarget()
	if err != nil {
		t.Fatalf("agentTarget failed for vault-only linked note: %v", err)
	}
	if target.Key() != spec.Target.Key() {
		t.Fatalf("agentTarget = %#v, want session target %#v", target, spec.Target)
	}

	updated := "# Popscreen Build Funnel\n\nImplemented through the linked note.\n"
	m.agent.draft = updated
	press(m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if got := readFile(t, note); got != updated {
		t.Fatalf("saved linked note = %q, want %q (message=%q)", got, updated, m.message)
	}
	if got := readFile(t, boardPath); got != boardBefore {
		t.Fatalf("saving the linked note changed the board:\n%s", got)
	}
	if len(m.ws.Files) != 0 {
		t.Fatalf("saving a vault-only linked note added workspace membership: %#v", m.ws.Files)
	}
	if starter.StartCount() != 1 {
		t.Fatalf("provider starts = %d, want one session start", starter.StartCount())
	}
}

// --- Detach, reopen and recovery -------------------------------------------

func TestClosingThePanelDetachesALiveProcessAndReopenReusesIt(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\n")
	m, starter := newAgentTestModel(t, note)
	openAgentKey(t, m)
	process := starter.Last()
	readyAgent(t, m, process)
	process.Feed("still running\r\n")
	m.pollAgents()
	press(m, tea.KeyPressMsg{Code: tea.KeyTab})
	if m.agent.focus != agentFocusDraft {
		t.Fatalf("focus = %v, want draft", m.agent.focus)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.mode != ModeNormal || m.agent != nil {
		t.Fatalf("mode=%v agent=%#v, want the panel detached", m.mode, m.agent)
	}
	if len(m.agentRuntimes) != 1 {
		t.Fatalf("runtimes = %d, want the live process kept", len(m.agentRuntimes))
	}
	openAgentKey(t, m)
	if starter.StartCount() != 1 {
		t.Fatalf("reopen started %d processes, want to reuse the live one", starter.StartCount())
	}
	if !strings.Contains(m.agent.host.Render(), "still running") {
		t.Fatalf("reopened terminal lost its contents: %q", m.agent.host.Render())
	}
}

func TestExitedSessionReopensWithAnExactResume(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\n")
	m, starter := newAgentTestModel(t, note)
	openAgentKey(t, m)
	process := starter.Last()
	readyAgent(t, m, process)
	record := m.ws.AgentState.ActiveSession(m.agent.spec.Target)
	m.ws.AgentState.SetConversation(record.ID, record.Provider, "conversation-123")
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	process.Exit(0)
	eventuallyUI(t, func() bool {
		m.pollAgents()
		return m.agent.lastProcessKind == agents.ProcessExited
	}, "provider exit was not observed")
	press(m, tea.KeyPressMsg{Code: '\\', Mod: tea.ModCtrl})
	if m.mode != ModeNormal {
		t.Fatalf("mode = %v, want the panel closed", m.mode)
	}
	openAgentKey(t, m)
	if starter.StartCount() != 2 {
		t.Fatalf("starts = %d, want one replacement", starter.StartCount())
	}
	args := starter.StartAt(1).Args
	if !containsString(args, "resume") || !containsString(args, "conversation-123") {
		t.Fatalf("resume args = %v, want the recorded conversation", args)
	}
}

func TestFailedResumeOffersRetryAndExplicitNewSession(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\n")
	m, starter := newAgentTestModel(t, note)
	openAgentKey(t, m)
	first := starter.Last()
	readyAgent(t, m, first)
	record := m.ws.AgentState.ActiveSession(m.agent.spec.Target)
	m.ws.AgentState.SetConversation(record.ID, record.Provider, "conversation-456")
	m.agent.draft = "# Alpha\nUnsaved draft before the failed resume.\n"
	first.Exit(1)
	eventuallyUI(t, func() bool {
		m.pollAgents()
		return m.agent.lastProcessKind == agents.ProcessExited
	}, "provider exit was not observed")
	press(m, tea.KeyPressMsg{Code: '\\', Mod: tea.ModCtrl})

	starter.mu.Lock()
	starter.errs = append(starter.errs, errors.New("resume failed: unknown conversation"))
	starter.mu.Unlock()
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatal("panel did not stay open after a failed resume")
	}
	if !strings.Contains(strings.ToLower(m.agent.status), "could not start") {
		t.Fatalf("status = %q, want an actionable failure", m.agent.status)
	}
	if !strings.Contains(m.agent.draft, "Unsaved draft before the failed resume.") {
		t.Fatalf("failed resume lost the unsaved draft: %q", m.agent.draft)
	}
	content := m.View().Content
	if !strings.Contains(content, "retry") || !strings.Contains(content, "new session") {
		t.Fatalf("failure view is missing recovery actions:\n%s", content)
	}
	press(m, tea.KeyPressMsg{Code: 'n', Text: "n"})
	if starter.StartCount() != 3 {
		t.Fatalf("new session did not start: %d", starter.StartCount())
	}
	records := m.ws.AgentState.Sessions(m.agent.spec.Target)
	if len(records) != 2 {
		t.Fatalf("session history = %d, want the failed conversation kept and a new one", len(records))
	}
	if records[0].ConversationID == "conversation-456" {
		t.Fatalf("new session reused the failed conversation: %+v", records[0])
	}
	starter.Last().Exit(1)
	eventuallyUI(t, func() bool {
		m.pollAgents()
		return m.agent.lastProcessKind == agents.ProcessExited
	}, "provider exit was not observed")
	press(m, tea.KeyPressMsg{Code: 'r', Text: "r"})
	if starter.StartCount() != 4 {
		t.Fatalf("retry did not start a replacement: %d", starter.StartCount())
	}
}

// --- Joined prompts, prefill and insertion ----------------------------------

func TestJoinedPromptsArePrefilledUnsentThenInsertedAndConsumedOnlyOnSubmit(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	m, starter := newAgentTestModel(t, note)
	target := agents.Target{CardID: m.ws.Files[0].ID}
	m.ws.AgentState.AddJoinPrompt(target, "Write a spec", "Draft a spec for {title}")
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	openAgentKey(t, m)
	process := starter.Last()
	readyAgent(t, m, process)
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(process.Written(), "Draft a spec for Alpha") && time.Now().Before(deadline) {
		m.pollAgents()
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(process.Written(), "Draft a spec for Alpha") {
		t.Fatalf("prefill was not delivered: status=%q writes=%q joins=%+v prefillSent=%v userTyped=%v live=%v kind=%v last=%v", m.agent.status, process.Written(), m.ws.AgentState.Joins(target), m.agent.prefillSent, m.agent.userTyped, m.agent.host.State().Live(), m.agent.host.State().Kind, m.agent.lastProcessKind)
	}
	if strings.Contains(process.Written(), "\r") {
		t.Fatalf("prefill submitted the prompt: %q", process.Written())
	}
	if got := m.ws.AgentState.Joins(target).Items; len(got) != 1 {
		t.Fatalf("prefill consumed joins before submission: %+v", got)
	}

	// The user types before asking for an insertion; existing text stays.
	press(m, tea.KeyPressMsg{Code: 'x', Text: "x"})
	if !m.agent.userTyped {
		t.Fatal("typing into the terminal was not observed")
	}
	m.ws.AgentState.AddJoinPrompt(target, "Later", "Second prompt")
	before := process.Written()
	press(m, tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
	after := process.Written()
	if after == before || !strings.Contains(after, "Second prompt") {
		t.Fatalf("insertion did not deliver the new join: %q", after)
	}
	if strings.Contains(after[len(before):], "\r") {
		t.Fatal("insertion submitted the prompt")
	}
	if len(m.ws.AgentState.Joins(target).Items) != 2 {
		t.Fatal("insertion consumed joins before submission")
	}

	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !strings.Contains(process.Written(), "\r") {
		t.Fatal("Enter was not forwarded as a submit")
	}
	if got := m.ws.AgentState.Joins(target).Items; len(got) != 0 {
		t.Fatalf("submitted batch was not consumed: %+v", got)
	}
}

func TestJoinsCanBeAddedFromTheLeaderMenuWithoutOpeningASession(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\n")
	m, starter := newAgentTestModel(t, note)
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	typeText(m, "jp")
	if m.mode != ModeAgentPrompts {
		t.Fatalf("mode = %v, want the prompt chooser", m.mode)
	}
	press(m, tea.KeyPressMsg{Code: 's', Text: "s"})
	if m.mode != ModeNormal {
		t.Fatalf("mode = %v, want the board", m.mode)
	}
	target := agents.Target{CardID: m.ws.Files[0].ID}
	if got := m.ws.AgentState.Joins(target).Items; len(got) != 1 || got[0].Name != agents.SpecName {
		t.Fatalf("joins = %+v, want the built-in prompt", got)
	}
	if starter.StartCount() != 0 {
		t.Fatal("joining a prompt started an agent")
	}
	if !strings.Contains(m.View().Content, "Joined") || !strings.Contains(m.View().Content, agents.SpecName) {
		t.Fatalf("card does not show the joined row:\n%s", m.View().Content)
	}

	reference := writeNote(t, dir, "reference.md", "read-only context\n")
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	typeText(m, "jf")
	expectPromptKind(t, m, "agent-join-file")
	answerPrompt(t, m, reference)
	joins := m.ws.AgentState.Joins(target).Items
	if len(joins) != 2 || joins[1].Kind != agents.JoinFile || canonical(t, joins[1].Path) != canonical(t, reference) {
		t.Fatalf("joins = %+v, want a file reference", joins)
	}
	reloaded := newLegacyTestModelAt(t, m.workspacePath, Options{})
	if got := reloaded.ws.AgentState.Joins(target).Items; len(got) != 2 {
		t.Fatalf("joins after relaunch = %+v", got)
	}
}

// --- Direct/Review, Undo and explicit Save ---------------------------------

func TestDirectApplyUpdatesTheDraftWithUndoAndLeavesDiskUntouched(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nIntro.\nConclusion.\n")
	m, starter := newAgentTestModel(t, note)
	openAgentKey(t, m)
	process := starter.Last()
	readyAgent(t, m, process)
	original := m.agent.draft
	writeStage(t, m, "# Alpha\nIntro.\nConclusion changed by the agent.\n")
	m.pollAgents()
	if !strings.Contains(m.agent.draft, "Conclusion changed by the agent.") {
		t.Fatalf("direct apply did not update the draft: %q", m.agent.draft)
	}
	if readFile(t, note) != original {
		t.Fatal("direct apply wrote the source note before Save")
	}
	m.Update(tea.WindowSizeMsg{Width: 200, Height: 30})
	press(m, tea.KeyPressMsg{Code: '\\', Mod: tea.ModCtrl})
	if !strings.Contains(m.View().Content, "unsaved") {
		t.Fatalf("the card does not show the unsaved agent edit:\n%s", m.View().Content)
	}
	openAgentKey(t, m)
	press(m, tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
	if m.agent.draft != original {
		t.Fatalf("undo did not restore the draft: %q", m.agent.draft)
	}
}

func TestReviewWaitsForApplyAndRejectLeavesTheDraft(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nIntro.\nConclusion.\n")
	m, starter := newAgentTestModel(t, note)
	openAgentKey(t, m)
	process := starter.Last()
	readyAgent(t, m, process)
	press(m, tea.KeyPressMsg{Code: 'v', Mod: tea.ModCtrl})
	if m.agent.mode != agents.EditReview {
		t.Fatalf("mode = %q, want review", m.agent.mode)
	}
	original := m.agent.draft
	writeStage(t, m, "# Alpha\nIntro.\nProposed conclusion.\n")
	m.pollAgents()
	if m.agent.draft != original {
		t.Fatalf("review applied before approval: %q", m.agent.draft)
	}
	if !strings.Contains(strings.ToLower(m.agent.status), "review") {
		t.Fatalf("status = %q, want a review prompt", m.agent.status)
	}
	press(m, tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl})
	if !strings.Contains(m.agent.draft, "Proposed conclusion.") {
		t.Fatalf("apply did not update the draft: %q", m.agent.draft)
	}
	applied := m.agent.draft
	writeStage(t, m, "# Alpha\nIntro.\nA different proposal.\n")
	m.pollAgents()
	press(m, tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl})
	if m.agent.draft != applied {
		t.Fatalf("reject changed the draft: %q", m.agent.draft)
	}
}

func TestSaveIsExplicitAndBlockedByAnExternalRevisionChange(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m, _ := newAgentTestModel(t, note)
	openAgentKey(t, m)
	m.agent.draft = "# Alpha\nSaved by the agent.\n"
	press(m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if got := readFile(t, note); got != "# Alpha\nSaved by the agent.\n" {
		t.Fatalf("note = %q, want the explicit save", got)
	}

	external := "# Alpha\nChanged externally.\n"
	if err := os.WriteFile(note, []byte(external), 0o600); err != nil {
		t.Fatal(err)
	}
	m.agent.draft = "# Alpha\nStale write.\n"
	press(m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if got := readFile(t, note); got != external {
		t.Fatalf("note = %q, an external revision was overwritten", got)
	}
	if !strings.Contains(strings.ToLower(m.message), "changed") && !strings.Contains(strings.ToLower(m.message), "blocked") {
		t.Fatalf("message = %q, want a revision guard", m.message)
	}
}

// --- Focus, quit and palette ------------------------------------------------

func TestEscapeIsFocusAwareAndTabReturnsToThePanel(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\n")
	m, starter := newAgentTestModel(t, note)
	openAgentKey(t, m)
	process := starter.Last()
	readyAgent(t, m, process)
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.mode != ModeAgent || !strings.Contains(process.Written(), "\x1b") {
		t.Fatalf("terminal Escape did not pass through: mode=%v writes=%q", m.mode, process.Written())
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyTab})
	if m.agent.focus != agentFocusDraft {
		t.Fatalf("focus = %v, want draft", m.agent.focus)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.mode != ModeNormal {
		t.Fatalf("draft Escape did not close the panel: %v", m.mode)
	}
}

func TestQuitWarnsAboutActiveAgentRunsAndStopsThemOnConfirmation(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\n")
	m, starter := newAgentTestModel(t, note)
	openAgentKey(t, m)
	process := starter.Last()
	readyAgent(t, m, process)
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m.pollAgents()
	press(m, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if m.mode != ModeConfirm || m.quit {
		t.Fatalf("mode=%v quit=%v, want the active-run warning", m.mode, m.quit)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.quit {
		t.Fatal("Stay still quit Crow")
	}
	press(m, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.quit {
		t.Fatal("Stop runs and quit did not quit")
	}
	if m.agentRuntimesLive() != 0 {
		t.Fatal("active runtimes were left running after the quit choice")
	}
}

func TestPaletteExposesAgentAndJoinCommands(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\n")
	m, _ := newAgentTestModel(t, note)
	m.openPalette()
	for _, id := range []string{"cmd:agent-open", "cmd:agent-join-prompt", "cmd:agent-join-file", "cmd:agent-remove-join", "cmd:agent-clear-joins"} {
		if paletteItemByID(m, id) == nil {
			t.Errorf("palette is missing %s", id)
		}
	}
}

func TestUnavailableProviderIsReportedWithoutStartingAProcess(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\n")
	starter := &fakeAgentStarter{}
	m := newLegacyTestModel(t, Options{
		Paths:           []string{note},
		AgentStarter:    starter,
		AgentExecutable: func(string) bool { return false },
	})
	openAgentKey(t, m)
	if starter.StartCount() != 0 {
		t.Fatal("a process started without an installed provider")
	}
	if !strings.Contains(strings.ToLower(m.message), "not installed") && !strings.Contains(strings.ToLower(m.message), "unavailable") {
		t.Fatalf("message = %q, want a provider explanation", m.message)
	}
}

func TestAgentDraftUsesStagingAndNeverWritesTheOriginalOnOpen(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nsecret body\n")
	m, _ := newAgentTestModel(t, note)
	openAgentKey(t, m)
	if canonical(t, m.agent.draftPath) == canonical(t, note) {
		t.Fatal("the agent draft path is the original note")
	}
	if !strings.Contains(readFile(t, m.agent.draftPath), "secret body") {
		t.Fatalf("staging draft = %q", readFile(t, m.agent.draftPath))
	}
	if readFile(t, note) != "# Alpha\nsecret body\n" {
		t.Fatal("opening the session wrote the original")
	}
}

func TestAgentJoinedRowDistinguishesPromptAndFileWithoutColor(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\n")
	m, _ := newAgentTestModel(t, note)
	target := agents.Target{CardID: m.ws.Files[0].ID}
	m.ws.AgentState.AddJoinPrompt(target, "Spec", "text")
	m.ws.AgentState.AddJoinFile(target, "Reference", filepath.Join(dir, "ref.md"))
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: 200, Height: 30})
	content := m.View().Content
	if !strings.Contains(content, "Joined") || !strings.Contains(content, "Spec") || !strings.Contains(content, "Reference") {
		t.Fatalf("joined row is missing from the card:\n%s", content)
	}
	if strings.Contains(content, "\x1b") {
		t.Fatalf("joined row leaked terminal escapes: %q", content)
	}
}

func TestLeaderAndPaletteAgentOpenScheduleProviderPolling(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\n")
	m, _ := newAgentTestModel(t, note)
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	cmd := press(m, tea.KeyPressMsg{Code: 'A', Text: "A", Mod: tea.ModShift})
	if cmd == nil {
		t.Fatal("leader Shift+A discarded the provider polling command")
	}
	press(m, tea.KeyPressMsg{Code: '\\', Mod: tea.ModCtrl})

	second := writeNote(t, dir, "beta.md", "# Beta\n")
	other, _ := newAgentTestModel(t, second)
	if cmd := other.dispatchPalette("cmd:agent-open"); cmd == nil {
		t.Fatal("palette agent open discarded the provider polling command")
	}
}

func TestJoinedFileIsStagedReadOnlyAndPrefilledAsAReference(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	reference := writeNote(t, dir, "reference.md", "read-only context\n")
	m, starter := newAgentTestModel(t, note)
	target := agents.Target{CardID: m.ws.Files[0].ID}
	m.ws.AgentState.AddJoinFile(target, "reference.md", reference)
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	openAgentKey(t, m)
	process := starter.Last()
	readyAgent(t, m, process)
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(process.Written(), "references") && time.Now().Before(deadline) {
		m.pollAgents()
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(process.Written(), "references") {
		t.Fatalf("the joined file was not prefilled: status=%q writes=%q joins=%+v prefillSent=%v userTyped=%v live=%v kind=%v last=%v", m.agent.status, process.Written(), m.ws.AgentState.Joins(target), m.agent.prefillSent, m.agent.userTyped, m.agent.host.State().Live(), m.agent.host.State().Kind, m.agent.lastProcessKind)
	}
	if strings.Contains(process.Written(), reference) {
		t.Fatalf("prefill exposed the original file path: %q", process.Written())
	}
	staged := m.agent.stagedReferences[reference]
	if staged == "" {
		t.Fatalf("staged references = %+v", m.agent.stagedReferences)
	}
	if got := readFile(t, staged); got != "read-only context\n" {
		t.Fatalf("staged reference = %q", got)
	}
	info, err := os.Stat(staged)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o200 != 0 {
		t.Fatalf("staged reference is writable: %v", info.Mode())
	}
}

func TestAgentPanelShowsStatusAndJoinedLabels(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	m, _ := newAgentTestModel(t, note)
	target := agents.Target{CardID: m.ws.Files[0].ID}
	m.ws.AgentState.AddJoinPrompt(target, "Write a spec", "spec")
	_ = m.ws.Save(m.workspacePath)
	openAgentKey(t, m)
	content := m.View().Content
	if !strings.Contains(content, "Status:") || !strings.Contains(content, "Joined:") {
		t.Fatalf("agent panel is missing status or joined labels:\n%s", content)
	}
	if !strings.Contains(content, "prompt “Write a spec”") {
		t.Fatalf("joined label is missing the prompt kind:\n%s", content)
	}
}

func TestRestoreJoinedPromptsPrependsTheConsumedBatch(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\n")
	m, _ := newAgentTestModel(t, note)
	target := agents.Target{CardID: m.ws.Files[0].ID}
	first := m.ws.AgentState.AddJoinPrompt(target, "A", "Alpha")
	consumed := m.ws.AgentState.ConsumeJoins(target, []string{first})
	m.ws.AgentState.RecordRestore(target, consumed)
	m.ws.AgentState.AddJoinPrompt(target, "B", "Beta")
	if handled, _ := m.runAgentAction("restore-joins"); !handled {
		t.Fatal("restore action was not routed")
	}
	items := m.ws.AgentState.Joins(target).Items
	if len(items) != 2 || items[0].Name != "A" || items[1].Name != "B" {
		t.Fatalf("restored joins = %+v, want A then B", items)
	}
	if m.ws.AgentState.HasRestore(target) {
		t.Fatal("restore entry was not consumed")
	}
}

func TestTwoLinkedTasksShareTheNoteIdentityWhilePlainTasksStayIndependent(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Other.md", "# Other\n")
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] [[Other]]\n- [ ] [[Other]]\n- [ ] Plain\n")
	m, _ := newAgentTestModel(t, boardPath)
	m.ws.AddFile(newID(), note, "")
	_ = m.saveWorkspace()
	m.refresh()
	board := markdown.ParseBoard(readFile(t, boardPath))
	linkedA := m.agentTargetForBoardItem(board.Columns[0].Cards[0])
	linkedB := m.agentTargetForBoardItem(board.Columns[0].Cards[1])
	plain := m.agentTargetForBoardItem(board.Columns[0].Cards[2])
	if linkedA.Key() != linkedB.Key() {
		t.Fatalf("linked tasks did not share the note identity: %q vs %q", linkedA.Key(), linkedB.Key())
	}
	if plain.Key() == linkedA.Key() || plain.ItemID == nil {
		t.Fatalf("plain task was not task-scoped: %+v", plain)
	}
}

func TestAgentPromptFolderSettingPersists(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\n")
	prompts := filepath.Join(dir, "prompts")
	if err := os.MkdirAll(prompts, 0o700); err != nil {
		t.Fatal(err)
	}
	m, _ := newAgentTestModel(t, note)
	if err := m.setAgentPromptFolder(prompts); err != nil {
		t.Fatal(err)
	}
	if canonical(t, m.promptFolder()) != canonical(t, prompts) {
		t.Fatalf("prompt folder = %q", m.promptFolder())
	}
	reloaded := newLegacyTestModelAt(t, m.workspacePath, Options{})
	if canonical(t, reloaded.promptFolder()) != canonical(t, prompts) {
		t.Fatalf("reloaded prompt folder = %q", reloaded.promptFolder())
	}
}

func TestAgentJoinedLabelsKeepAstralCharactersIntact(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	m, _ := newAgentTestModel(t, note)
	target := agents.Target{CardID: m.ws.Files[0].ID}
	m.ws.AgentState.AddJoinPrompt(target, "😀 Spec — 分類", "text")
	_ = m.ws.Save(m.workspacePath)
	m.Update(tea.WindowSizeMsg{Width: 200, Height: 30})
	content := m.View().Content
	if !strings.Contains(content, "😀 Spec — 分類") {
		t.Fatalf("joined label lost its Unicode text:\n%s", content)
	}
	if strings.Contains(content, "\uFFFD") || strings.Contains(content, "\x1b") {
		t.Fatalf("joined label split a rune or leaked an escape: %q", content)
	}
}

func TestAgentStatePersistsThroughWorkspaceRoundTrip(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\n")
	m, _ := newAgentTestModel(t, note)
	target := agents.Target{CardID: m.ws.Files[0].ID}
	m.ws.AgentState.AddJoinPrompt(target, "Spec", "text")
	m.ws.AgentState.NewSession(target, agents.ProviderCodex, "conversation", "Alpha")
	m.ws.AgentPromptFolder = filepath.Join(dir, "prompts")
	if !m.saveWorkspace() {
		t.Fatal("save failed")
	}
	reloaded, err := workspace.Load(m.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.AgentState.Joins(target).Items; len(got) != 1 {
		t.Fatalf("joins after load = %+v", got)
	}
	if got := reloaded.AgentState.ActiveSession(target); got == nil || got.ConversationID != "conversation" {
		t.Fatalf("session after load = %+v", got)
	}
	if reloaded.AgentPromptFolder == "" {
		t.Fatal("prompt folder was not persisted")
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// --- Enforced process isolation --------------------------------------------

func TestAgentOpenRefusesWhenThePlatformCannotEnforceIsolation(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\n")
	starter := &fakeAgentStarter{}
	m := newLegacyTestModel(t, Options{
		Paths:             []string{note},
		AgentStarter:      starter,
		AgentExecutable:   func(string) bool { return true },
		AgentIsolationEnv: agents.IsolationEnv{GOOS: "plan9"},
	})
	openAgentKey(t, m)
	if starter.StartCount() != 0 {
		t.Fatal("a provider started without an isolation mechanism")
	}
	if m.mode == ModeAgent {
		t.Fatalf("mode = %v, want the session to be refused", m.mode)
	}
	if !strings.Contains(strings.ToLower(m.message), "isolation") {
		t.Fatalf("message = %q, want the isolation reason", m.message)
	}
	if got := readFile(t, note); got != "# Alpha\n" {
		t.Fatalf("the source note changed: %q", got)
	}
}

func TestStartAgentRuntimeIsFailClosedWithoutAnEnforcedBoundary(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\n")
	m, starter := newAgentTestModel(t, note)
	spec, err := m.agentSpecForSelection()
	if err != nil {
		t.Fatal(err)
	}
	record := m.ws.AgentState.NewSession(spec.Target, agents.ProviderCodex, "", spec.Title)
	m.agentIsolationEnv = agents.IsolationEnv{GOOS: "plan9"}
	runtime := m.startAgentRuntime(record, spec, false, nil)
	if runtime == nil {
		t.Fatal("startAgentRuntime returned nothing")
	}
	if starter.StartCount() != 0 {
		t.Fatalf("starts = %d, want no process without isolation", starter.StartCount())
	}
	if !strings.Contains(strings.ToLower(runtime.status), "not started") || !strings.Contains(strings.ToLower(runtime.status), "isolation") {
		t.Fatalf("status = %q, want the fail-closed reason", runtime.status)
	}
	if runtime.isolation.Enforced {
		t.Fatal("runtime reports an enforced boundary")
	}
	if runtime.record.Status != agents.SessionFailed {
		t.Fatalf("session status = %q, want failed", runtime.record.Status)
	}
}

func TestAgentLaunchUsesTheSeatbeltWrapperAndProtectsTheOriginalAndReferences(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	reference := writeNote(t, dir, "Reference.md", "read-only context\n")
	m, starter := newAgentTestModel(t, note)
	target := agents.Target{CardID: m.ws.Files[0].ID}
	m.ws.AgentState.AddJoinFile(target, "Reference.md", reference)
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	if starter.StartCount() != 1 {
		t.Fatalf("starts = %d, want one isolated process", starter.StartCount())
	}
	launch := starter.StartAt(0)
	if launch.Executable != "/usr/bin/sandbox-exec" {
		t.Fatalf("executable = %q, want the fixed Seatbelt wrapper", launch.Executable)
	}
	if len(launch.Args) < 3 || launch.Args[0] != "-f" {
		t.Fatalf("args = %v, want -f <profile> before the provider", launch.Args)
	}
	profilePath := launch.Args[1]
	if profilePath != canonicalAgentPath(t, filepath.Join(m.agent.stagingDir, "isolation.sb")) {
		t.Fatalf("profile = %q, want the Crow staging profile", profilePath)
	}
	if launch.Args[2] != "codex" {
		t.Fatalf("provider = %q, want the provider executable after the wrapper", launch.Args[2])
	}
	if !containsString(launch.Args, "--dangerously-bypass-approvals-and-sandbox") {
		t.Fatalf("isolated Codex launch did not disable its non-nestable sandbox: %v", launch.Args)
	}
	profile := readFile(t, profilePath)
	for _, want := range []string{
		`(deny file-read* (literal "` + canonicalAgentPath(t, note) + `"))`,
		`(deny file-write* (literal "` + canonicalAgentPath(t, note) + `"))`,
		`(deny file-write* (literal "` + canonicalAgentPath(t, reference) + `"))`,
		`(deny file-write* (subpath "` + canonicalAgentPath(t, filepath.Join(m.agent.stagingDir, "references")) + `"))`,
		`(allow file-write* (subpath "` + canonicalAgentPath(t, m.agent.stagingDir) + `"))`,
	} {
		if !strings.Contains(profile, want) {
			t.Fatalf("profile is missing %q:\n%s", want, profile)
		}
	}
	info, err := os.Stat(profilePath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("profile mode = %v, want 0600", info.Mode().Perm())
	}
	if !strings.Contains(m.View().Content, "Isolation: seatbelt enforced") {
		t.Fatalf("the panel does not show the enforced boundary:\n%s", m.View().Content)
	}
	if readFile(t, note) != "# Alpha\n" {
		t.Fatal("opening the isolated session wrote the original note")
	}
	if got := readFile(t, reference); got != "read-only context\n" {
		t.Fatalf("opening the isolated session wrote the joined reference: %q", got)
	}
}

func canonicalAgentPath(t *testing.T, path string) string {
	t.Helper()
	absolute, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
		return resolved
	}
	return absolute
}

func TestReopeningASessionReplacesReadOnlyStagedReferences(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	reference := writeNote(t, dir, "Reference.md", "first context\n")
	m, _ := newAgentTestModel(t, note)
	target := agents.Target{CardID: m.ws.Files[0].ID}
	m.ws.AgentState.AddJoinFile(target, "Reference.md", reference)
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	openAgentKey(t, m)
	staged := m.agent.stagedReferences[reference]
	if staged == "" {
		t.Fatalf("staged references = %+v", m.agent.stagedReferences)
	}
	if err := os.WriteFile(reference, []byte("second context\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.prepareAgentStaging(m.agent); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, staged); got != "second context\n" {
		t.Fatalf("staged reference = %q, want the refreshed copy", got)
	}
	info, err := os.Stat(staged)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o400 {
		t.Fatalf("staged reference mode = %v, want read-only", info.Mode().Perm())
	}
}

func TestReopeningReplacesStagingSymlinksInsteadOfWritingProtectedFiles(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Alpha.md", "# Alpha\nOriginal body.\n")
	m, _ := newAgentTestModel(t, note)
	openAgentKey(t, m)
	if err := os.Remove(m.agent.draftPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(note, m.agent.draftPath); err != nil {
		t.Fatal(err)
	}
	m.agent.draft = "# Alpha\nCrow draft after restart.\n"
	if err := m.prepareAgentStaging(m.agent); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal body.\n" {
		t.Fatalf("a provider-created symlink redirected the draft write: %q", got)
	}
	info, err := os.Lstat(m.agent.draftPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		t.Fatal("the draft is still a symlink")
	}
	if got := readFile(t, m.agent.draftPath); got != "# Alpha\nCrow draft after restart.\n" {
		t.Fatalf("draft = %q", got)
	}

	outside := filepath.Join(dir, "outside")
	if err := os.Mkdir(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	references := filepath.Join(m.agent.stagingDir, "references")
	if err := os.RemoveAll(references); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, references); err != nil {
		t.Fatal(err)
	}
	if err := m.prepareAgentStaging(m.agent); err == nil {
		t.Fatal("staging followed a provider-created references symlink")
	}
	entries, err := os.ReadDir(outside)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("staging wrote outside its directory through a symlink: %v", entries)
	}
}
