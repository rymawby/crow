package sessions

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"crow/tui/internal/agents"
)

type testProcess struct {
	mu      sync.Mutex
	out     bytes.Buffer
	notify  chan struct{}
	writes  bytes.Buffer
	resizes [][2]int
	done    chan struct{}
	closed  bool
	code    int32
	onWrite func([]byte)
}

func newTestProcess() *testProcess {
	return &testProcess{notify: make(chan struct{}), done: make(chan struct{})}
}

func (p *testProcess) Read(b []byte) (int, error) {
	for {
		p.mu.Lock()
		if p.out.Len() > 0 {
			n, _ := p.out.Read(b)
			p.mu.Unlock()
			return n, nil
		}
		if p.closed {
			p.mu.Unlock()
			return 0, io.EOF
		}
		ch := p.notify
		p.mu.Unlock()
		<-ch
	}
}

func (p *testProcess) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return 0, io.ErrClosedPipe
	}
	n, _ := p.writes.Write(b)
	if p.onWrite != nil {
		p.onWrite(append([]byte(nil), b...))
	}
	return n, nil
}

func (p *testProcess) Resize(cols, rows int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.resizes = append(p.resizes, [2]int{cols, rows})
	return nil
}

func (p *testProcess) Wait() (int32, error) {
	<-p.done
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.code, nil
}

func (p *testProcess) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.closed = true
		close(p.done)
		close(p.notify)
	}
	return nil
}

func (p *testProcess) Feed(text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.out.WriteString(text)
	close(p.notify)
	p.notify = make(chan struct{})
}

func (p *testProcess) Written() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.writes.String()
}

func (p *testProcess) Exit(code int32) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.code = code
	p.closed = true
	close(p.done)
	close(p.notify)
}

type testStarter struct {
	mu       sync.Mutex
	launches []agents.Launch
	procs    []*testProcess
}

func (s *testStarter) Start(launch agents.Launch) (agents.Process, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.launches = append(s.launches, launch)
	proc := newTestProcess()
	s.procs = append(s.procs, proc)
	return proc, nil
}

func (s *testStarter) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.launches)
}

func (s *testStarter) launch(index int) agents.Launch {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.launches[index]
}

func (s *testStarter) proc(index int) *testProcess {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.procs[index]
}

func testHost(t *testing.T) (*Server, *testStarter, string, string) {
	t.Helper()
	dir := t.TempDir()
	note := filepath.Join(dir, "card.md")
	if err := os.WriteFile(note, []byte("# Card\n\nBody\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	starter := &testStarter{}
	root := filepath.Join(dir, "sessions")
	server := NewServer(Options{
		Root: root, WorkspacePath: filepath.Join(dir, "workspace.json"),
		Starter: starter, NvimExecutable: "nvim",
		ExecutableExists: func(string) bool { return true },
		Now:              time.Now,
	})
	t.Cleanup(server.Shutdown)
	return server, starter, note, dir
}

func eventually(t *testing.T, condition func() bool, message string) {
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

func TestOpenEditorUsesRealNoteAndReusesLiveEditorForSplitReopen(t *testing.T) {
	server, starter, note, _ := testHost(t)
	resp := server.Handle(Request{Op: "open-editor", Key: NoteKey(note), CardKey: "card-1", Title: "Card", NotePath: note})
	if resp.Error != "" {
		t.Fatal(resp.Error)
	}
	if starter.count() != 1 {
		t.Fatalf("starts = %d, want one nvim", starter.count())
	}
	launch := starter.launch(0)
	if launch.Args[len(launch.Args)-1] != note || strings.Contains(strings.Join(launch.Args, " "), "--clean") {
		t.Fatalf("nvim launch = %#v", launch)
	}
	if !strings.Contains(strings.Join(launch.Args, " "), "--listen") {
		t.Fatalf("nvim launch lacks a conflict-inspection listen socket: %#v", launch.Args)
	}
	view := resp.Snapshot.Sessions[0]
	if view.Mode != ModeEditorFull || view.Focus != PaneEditor || !view.EditorLive {
		t.Fatalf("view = %+v", view)
	}
	agent := server.Handle(Request{Op: "open-agent", Key: NoteKey(note), CardKey: "card-1", Title: "Card", NotePath: note, WorkingFolder: filepath.Dir(note), Provider: agents.ProviderCodex})
	if agent.Error != "" {
		t.Fatal(agent.Error)
	}
	if starter.count() != 2 {
		t.Fatalf("starts = %d, want editor reused + one agent", starter.count())
	}
	view = agent.Snapshot.Sessions[0]
	if view.Mode != ModeSplit || view.Focus != PaneAgent || !view.EditorLive || !view.AgentLive {
		t.Fatalf("split view = %+v", view)
	}
	agentLaunch := starter.launch(1)
	if agentLaunch.Dir != filepath.Dir(note) {
		t.Fatalf("agent dir = %q", agentLaunch.Dir)
	}
	if !hasEnv(agentLaunch.Env, "CROW_CARD_NOTE="+note) {
		t.Fatalf("agent env missing note path: %v", agentLaunch.Env)
	}
	if strings.Contains(strings.Join(agentLaunch.Args, " "), "approval_policy=\"never\"") {
		t.Fatalf("new session launch broadened provider permissions: %#v", agentLaunch.Args)
	}
	// Double leader again reuses the same live editor and focuses it full-screen.
	reopen := server.Handle(Request{Op: "open-editor", Key: NoteKey(note), CardKey: "card-1", Title: "Card", NotePath: note})
	if starter.count() != 2 || reopen.Snapshot.Sessions[0].Mode != ModeEditorFull {
		t.Fatalf("reopen started another process or stayed split: %d %+v", starter.count(), reopen.Snapshot.Sessions[0])
	}
	if !reopen.Snapshot.Sessions[0].AgentLive {
		t.Fatal("full-screen editor stopped the agent")
	}
	returnSplit := server.Handle(Request{Op: "set-mode", Key: NoteKey(note), Mode: ModeSplit})
	if returnSplit.Snapshot.Sessions[0].Mode != ModeSplit {
		t.Fatalf("split return = %+v", returnSplit.Snapshot.Sessions[0])
	}
}

func hasEnv(env []string, want string) bool {
	for _, value := range env {
		if value == want {
			return true
		}
	}
	return false
}

func TestAgentLaunchIncludesBoardOriginAndEmbeddedCrowBoardSkill(t *testing.T) {
	server, starter, note, dir := testHost(t)
	board := filepath.Join(dir, "Board.md")
	cardKey := "board:" + board + "#7"
	columnKey := "board:" + board + "#3"
	response := server.Handle(Request{
		Op: "open-agent", Key: NoteKey(note), CardKey: cardKey, Title: "Card",
		NotePath: note, BoardPath: board, ColumnKey: columnKey, BoardColumn: 2,
		WorkingFolder: dir, Provider: agents.ProviderCodex,
	})
	if response.Error != "" {
		t.Fatal(response.Error)
	}
	launch := starter.launch(1)
	for _, want := range []string{
		"CROW_CARD_NOTE=" + note,
		"CROW_CARD_KEY=" + cardKey,
		"CROW_BOARD_PATH=" + board,
		"CROW_COLUMN_KEY=" + columnKey,
		"CROW_BOARD_COLUMN=2",
		"CROW_SESSION_KEY=" + NoteKey(note),
		"CROW_WORKSPACE_PATH=" + filepath.Join(dir, "workspace.json"),
		"CROW_AGENT_SKILL=crow-board",
	} {
		if !hasEnv(launch.Env, want) {
			t.Errorf("agent environment missing %q", want)
		}
	}
	prompt := strings.Join(launch.Args, "\n")
	for _, want := range []string{
		"crow-board", note, board, cardKey, columnKey,
		"agent_status", "input_required", "working", "done", "error",
		"crow card status", "crow card create",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("provider context missing %q", want)
		}
	}
}

func TestRestartAgentWithDefaultProviderRetainsEditorAndHistory(t *testing.T) {
	server, starter, note, _ := testHost(t)
	key := NoteKey(note)
	opened := server.Handle(Request{Op: "open-agent", Key: key, NotePath: note, WorkingFolder: filepath.Dir(note), Provider: agents.ProviderOpenCode})
	if opened.Error != "" {
		t.Fatal(opened.Error)
	}
	oldConversation := opened.Snapshot.Sessions[0].ConversationID
	invalid := server.Handle(Request{Op: "restart-agent-provider", Key: key, Provider: agents.ProviderID("missing")})
	if invalid.Error == "" || starter.count() != 2 {
		t.Fatalf("invalid provider interrupted the session: %+v", invalid)
	}
	restarted := server.Handle(Request{Op: "restart-agent-provider", Key: key, Provider: agents.ProviderPi})
	if restarted.Error != "" {
		t.Fatal(restarted.Error)
	}
	view := restarted.Snapshot.Sessions[0]
	if view.Provider != "pi" || !view.AgentLive || !view.EditorLive || starter.count() != 3 {
		t.Fatalf("want only the agent restarted with Pi: %+v", view)
	}
	if len(view.History) != 1 || view.History[0].Provider != "opencode" || view.History[0].ConversationID != oldConversation {
		t.Fatalf("original conversation not archived: %+v", view.History)
	}
}

func TestFocusInputResizeAndIndependentResetsRetainHistory(t *testing.T) {
	server, starter, note, _ := testHost(t)
	key := NoteKey(note)
	server.Handle(Request{Op: "open-agent", Key: key, CardKey: "card-1", Title: "Card", NotePath: note, WorkingFolder: filepath.Dir(note), Provider: agents.ProviderOpenCode})
	view := server.Handle(Request{Op: "snapshot"}).Snapshot.Sessions[0]
	oldAgentProcess := starter.proc(1)
	oldConv := view.ConversationID
	if oldConv == "" {
		t.Fatal("OpenCode session id was not generated")
	}
	// Focus starts on the agent in split; input goes only there.
	server.Handle(Request{Op: "input", Key: key, Data: []byte("hello")})
	if got := oldAgentProcess.Written(); got != "hello" {
		t.Fatalf("agent write = %q", got)
	}
	if got := starter.proc(0).Written(); got != "" {
		t.Fatalf("unfocused editor received %q", got)
	}
	server.Handle(Request{Op: "focus", Key: key, Pane: PaneEditor})
	server.Handle(Request{Op: "input", Key: key, Data: []byte("i")})
	if got := starter.proc(0).Written(); got != "i" {
		t.Fatalf("editor write = %q", got)
	}
	server.Handle(Request{Op: "resize", Key: key, EditorCols: 44, EditorRows: 20, AgentCols: 50, AgentRows: 20})
	eventually(t, func() bool {
		return len(starter.proc(0).resizes) > 0 && len(starter.proc(1).resizes) > 0
	}, "resize did not reach both PTYs")
	// Editor reset is immediate, replaces nvim, preserves agent.
	beforeStarts := starter.count()
	editorReset := server.Handle(Request{Op: "reset-editor", Key: key})
	if editorReset.Error != "" || starter.count() != beforeStarts+1 {
		t.Fatalf("editor reset err=%q starts=%d->%d", editorReset.Error, beforeStarts, starter.count())
	}
	if starter.proc(1) != oldAgentProcess || !editorReset.Snapshot.Sessions[0].AgentLive {
		t.Fatal("editor reset replaced the agent process")
	}
	// Agent reset records previous conversation and starts a new id.
	agentReset := server.Handle(Request{Op: "reset-agent", Key: key})
	if agentReset.Error != "" {
		t.Fatal(agentReset.Error)
	}
	resetView := agentReset.Snapshot.Sessions[0]
	if len(resetView.History) != 1 || resetView.History[0].ConversationID != oldConv || resetView.History[0].TranscriptPath == "" {
		t.Fatalf("history = %+v", resetView.History)
	}
	if _, err := os.Stat(resetView.History[0].TranscriptPath); err != nil {
		t.Fatalf("transcript not accessible: %v", err)
	}
	if resetView.ConversationID == oldConv || resetView.ConversationID == "" {
		t.Fatalf("new conversation id = %q, old %q", resetView.ConversationID, oldConv)
	}
	// Combined reset applies both rules.
	combined := server.Handle(Request{Op: "reset-both", Key: key})
	if combined.Error != "" || len(combined.Snapshot.Sessions[0].History) != 2 {
		t.Fatalf("combined reset = %+v err=%q", combined.Snapshot.Sessions[0], combined.Error)
	}
	// Resume old history launches with the original conversation id.
	starts := starter.count()
	resumed := server.Handle(Request{Op: "resume-history", Key: key, HistoryID: resetView.History[0].ID})
	if resumed.Error != "" || starter.count() != starts+1 {
		t.Fatalf("resume history = %q starts %d->%d", resumed.Error, starts, starter.count())
	}
	launch := starter.launch(starts)
	joined := strings.Join(launch.Args, " ")
	if !strings.Contains(joined, oldConv) {
		t.Fatalf("resume launch did not use old conversation id %q: %#v", oldConv, launch.Args)
	}
}

func TestAgentActivityRecordsCompletionFromCoalescedReports(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	server := NewServer(Options{Root: t.TempDir(), Now: func() time.Time { return now }})
	sess := &session{activity: ActivityNeutral}
	server.observeAgentChunkLocked(sess, []byte("plain state=working\r\n\x1b]7501;state=wor"))
	if sess.activity != ActivityNeutral {
		t.Fatalf("plain text or incomplete report set activity to %q", sess.activity)
	}
	server.observeAgentChunkLocked(sess, []byte("king\x07\x1b]7501;state=idle\x07"))
	if sess.activity != ActivityCompleted || !sess.activityAt.Equal(now) {
		t.Fatalf("coalesced reports gave %q at %s", sess.activity, sess.activityAt)
	}
	completed := now
	now = now.Add(time.Hour)
	server.observeAgentChunkLocked(sess, []byte("\x1b]7501;state=idle\x07"))
	if sess.activity != ActivityCompleted || !sess.activityAt.Equal(completed) {
		t.Fatalf("repeated idle changed completion to %q at %s", sess.activity, sess.activityAt)
	}
}

func TestActivityUsesReliableOSCSignalsAndIsPerCard(t *testing.T) {
	server, starter, note, dir := testHost(t)
	key := NoteKey(note)
	server.Handle(Request{Op: "open-agent", Key: key, NotePath: note, WorkingFolder: dir, Provider: agents.ProviderCodex})
	proc := starter.proc(1)
	view := server.Handle(Request{Op: "snapshot"}).Snapshot.Sessions[0]
	if view.Activity != ActivityNeutral && view.Activity != ActivityWaiting {
		t.Fatalf("initial activity = %q, want neutral", view.Activity)
	}
	proc.Feed("\x1b]7501;state=working:app=fixture\x07working")
	eventually(t, func() bool {
		return server.Handle(Request{Op: "snapshot"}).Snapshot.Sessions[0].Activity == ActivityWorking
	}, "working OSC did not set working")
	// A second card stays independent.
	other := filepath.Join(dir, "other.md")
	_ = os.WriteFile(other, []byte("# Other\n"), 0o600)
	otherKey := NoteKey(other)
	server.Handle(Request{Op: "open-agent", Key: otherKey, NotePath: other, WorkingFolder: dir, Provider: agents.ProviderCodex})
	snap := server.Handle(Request{Op: "snapshot"}).Snapshot
	for _, session := range snap.Sessions {
		if session.Key == otherKey && session.Activity == ActivityWorking {
			t.Fatal("activity leaked from the first card to another")
		}
	}
	proc.Feed("\x1b]7501;state=idle:app=fixture\x07done")
	eventually(t, func() bool {
		for _, session := range server.Handle(Request{Op: "snapshot"}).Snapshot.Sessions {
			if session.Key == key {
				return session.Activity == ActivityCompleted
			}
		}
		return false
	}, "idle after working did not become completed")
	// A non-reliable process shows neutral active rather than guessing.
	otherProc := starter.proc(3)
	otherProc.Feed("plain shell output\r\n")
	time.Sleep(30 * time.Millisecond)
	for _, session := range server.Handle(Request{Op: "snapshot"}).Snapshot.Sessions {
		if session.Key == otherKey && session.Activity != ActivityNeutral {
			t.Fatalf("unknown activity = %q, want neutral", session.Activity)
		}
	}
	server.Handle(Request{Op: "reset-agent", Key: otherKey})
	starter.proc(4).Exit(2)
	eventually(t, func() bool {
		for _, session := range server.Handle(Request{Op: "snapshot"}).Snapshot.Sessions {
			if session.Key == otherKey {
				return session.Activity == ActivityError
			}
		}
		return false
	}, "nonzero exit did not become error")
}

func TestHostRestartMarksInterruptedUntilExplicitFreshStart(t *testing.T) {
	server, _, note, dir := testHost(t)
	key := NoteKey(note)
	server.Handle(Request{Op: "open-agent", Key: key, CardKey: "card-1", Title: "Card", NotePath: note, WorkingFolder: dir, Provider: agents.ProviderCodex})
	server.Handle(Request{Op: "focus", Key: key, Pane: PaneEditor})
	server.Handle(Request{Op: "snapshot"})
	root := filepath.Join(dir, "sessions")
	stateBeforeDeath, err := os.ReadFile(filepath.Join(root, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	server.Shutdown()
	if server.Handle(Request{Op: "snapshot"}).Error == "" {
		t.Fatal("shutdown server still served requests")
	}
	// A crashed host leaves its last persisted running state behind.
	if err := os.WriteFile(filepath.Join(root, "state.json"), stateBeforeDeath, 0o600); err != nil {
		t.Fatal(err)
	}
	starter2 := &testStarter{}
	restarted := NewServer(Options{
		Root: root, WorkspacePath: filepath.Join(dir, "workspace.json"),
		Starter: starter2, NvimExecutable: "nvim",
		ExecutableExists: func(string) bool { return true }, Now: time.Now,
	})
	defer restarted.Shutdown()
	snap := restarted.Handle(Request{Op: "snapshot"}).Snapshot
	if len(snap.Sessions) != 1 || !snap.Sessions[0].Interrupted || snap.Sessions[0].EditorLive || snap.Sessions[0].AgentLive {
		t.Fatalf("restored snapshots = %+v, want interrupted without live claims", snap.Sessions)
	}
	if snap.Sessions[0].Focus != PaneEditor || snap.Sessions[0].Mode != ModeSplit {
		t.Fatalf("restored pane state = %+v", snap.Sessions[0])
	}
	// Opening must not silently start a fresh process.
	open := restarted.Handle(Request{Op: "open-editor", Key: key, NotePath: note})
	if !open.Snapshot.Sessions[0].Interrupted || len(starter2.launches) != 0 {
		t.Fatalf("interrupted session auto-started or lost flag: %+v starts=%d", open.Snapshot.Sessions[0], len(starter2.launches))
	}
	fresh := restarted.Handle(Request{Op: "fresh-start", Key: key})
	if fresh.Error != "" || fresh.Snapshot.Sessions[0].Interrupted || len(starter2.launches) == 0 {
		t.Fatalf("fresh start = %+v err=%q starts=%d", fresh.Snapshot.Sessions[0], fresh.Error, len(starter2.launches))
	}
	if len(fresh.Snapshot.Sessions[0].History) != 1 || fresh.Snapshot.Sessions[0].History[0].TranscriptPath == "" {
		t.Fatalf("fresh start did not retain previous conversation history: %+v", fresh.Snapshot.Sessions[0].History)
	}
}

func TestConcurrentDiskEditWithUnsavedNeovimPreservesBothVersions(t *testing.T) {
	dir := t.TempDir()
	note := filepath.Join(dir, "card.md")
	if err := os.WriteFile(note, []byte("# Card\n\noriginal\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	starter := &testStarter{}
	root := filepath.Join(dir, "sessions")
	server := NewServer(Options{
		Root: root, WorkspacePath: filepath.Join(dir, "workspace.json"),
		Starter: starter, NvimExecutable: "nvim",
		ExecutableExists: func(string) bool { return true }, Now: time.Now,
		NvimRemote: func(socket, expression string) (string, error) {
			if strings.Contains(expression, "modified") {
				return "1", nil
			}
			return "# Card\n\nunsaved neovim edit\n", nil
		},
	})
	defer server.Shutdown()
	key := NoteKey(note)
	server.Handle(Request{Op: "open-editor", Key: key, NotePath: note, CardKey: "card"})
	// Agent/external writer changes disk.
	if err := os.WriteFile(note, []byte("# Card\n\nagent edit\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Force baseline revision to differ via a short poll.
	eventually(t, func() bool {
		view := server.Handle(Request{Op: "snapshot"}).Snapshot.Sessions[0]
		return view.Conflict != nil
	}, "conflict was not detected")
	view := server.Handle(Request{Op: "snapshot"}).Snapshot.Sessions[0]
	if view.Conflict.DiskText != "# Card\n\nagent edit\n" || view.Conflict.LocalText != "# Card\n\nunsaved neovim edit\n" {
		t.Fatalf("conflict = %+v", view.Conflict)
	}
	if disk, _ := os.ReadFile(note); string(disk) != "# Card\n\nagent edit\n" {
		t.Fatalf("conflict overwrote disk: %q", disk)
	}
	for _, path := range []string{view.Conflict.DiskSnapshotPath, view.Conflict.LocalSnapshotPath} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("conflict snapshot missing %s: %v", path, err)
		}
	}
	resolved := server.Handle(Request{Op: "resolve-conflict", Key: key, Resolution: "keep-both"})
	if resolved.Error != "" || resolved.Snapshot.Sessions[0].Conflict != nil {
		t.Fatalf("resolve = %+v err=%q", resolved.Snapshot.Sessions[0], resolved.Error)
	}
	if disk, _ := os.ReadFile(note); string(disk) != "# Card\n\nagent edit\n" {
		t.Fatalf("keep-both changed disk note: %q", disk)
	}
	entries, _ := os.ReadDir(dir)
	foundLocal := false
	for _, entry := range entries {
		if strings.Contains(entry.Name(), "conflict") && strings.HasSuffix(entry.Name(), ".md") {
			foundLocal = true
		}
	}
	if !foundLocal {
		t.Fatalf("keep-both did not preserve the local version: %v", entries)
	}
}

func TestEditorStateReportsDetachedNeovimModifiedBufferAndQueryFailures(t *testing.T) {
	server, _, note, _ := testHost(t)
	remote := "1"
	var remoteErr error
	var mu sync.Mutex
	calls := 0
	server.nvimRemote = func(socket, expression string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if remoteErr != nil {
			return "", remoteErr
		}
		return remote, nil
	}
	resp := server.Handle(Request{Op: "open-editor", Key: NoteKey(note), NotePath: note, Title: "Card"})
	if resp.Error != "" {
		t.Fatal(resp.Error)
	}

	state := server.Handle(Request{Op: "editor-state", NotePath: note})
	if state.Error != "" {
		t.Fatalf("editor-state error = %q", state.Error)
	}
	if state.Editor == nil || !state.Editor.Found || !state.Editor.Live || !state.Editor.Modified {
		t.Fatalf("editor-state = %+v", state.Editor)
	}

	mu.Lock()
	remote = "0"
	mu.Unlock()
	state = server.Handle(Request{Op: "editor-state", NotePath: note})
	if state.Error != "" || state.Editor == nil || !state.Editor.Live || state.Editor.Modified {
		t.Fatalf("clean editor-state = %+v err=%q", state.Editor, state.Error)
	}

	mu.Lock()
	remoteErr = io.ErrUnexpectedEOF
	mu.Unlock()
	failed := server.Handle(Request{Op: "editor-state", NotePath: note})
	if failed.Error == "" || !strings.Contains(strings.ToLower(failed.Error), "neovim") {
		t.Fatalf("failed editor-state = %+v", failed)
	}

	missing := server.Handle(Request{Op: "editor-state", NotePath: filepath.Join(filepath.Dir(note), "other.md")})
	if missing.Error != "" || missing.Editor == nil || missing.Editor.Found {
		t.Fatalf("missing editor-state = %+v err=%q", missing.Editor, missing.Error)
	}
}

func TestKeybindingsDefaultsAndOverrideFile(t *testing.T) {
	defaults := DefaultKeybindings()
	if defaults.Leader != "space" || defaults.EditCard != "leader leader" || defaults.PaneSwitch != "ctrl+g" ||
		defaults.ReturnBoard != "ctrl+b" || defaults.ReturnSplit != "ctrl+o" {
		t.Fatalf("defaults = %+v", defaults)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "keybindings.json")
	if err := os.WriteFile(path, []byte(`{"paneSwitch":"ctrl+y","returnBoard":"ctrl+shift+b"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadKeybindings(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.PaneSwitch != "ctrl+y" || loaded.ReturnBoard != "ctrl+shift+b" {
		t.Fatalf("loaded = %+v", loaded)
	}
	if loaded.ReturnSplit != "ctrl+o" || loaded.Leader != "space" {
		t.Fatalf("defaults were not preserved: %+v", loaded)
	}
	if _, err := LoadKeybindings(filepath.Join(dir, "missing.json")); err != nil {
		t.Fatalf("missing keybindings file should use defaults: %v", err)
	}
}

func TestOpenAgentRejectsInvalidWorkingFolderRecoverably(t *testing.T) {
	server, starter, note, dir := testHost(t)
	key := NoteKey(note)
	resp := server.Handle(Request{Op: "open-agent", Key: key, NotePath: note, WorkingFolder: filepath.Join(dir, "gone"), Provider: agents.ProviderCodex})
	if resp.Error == "" || !strings.Contains(strings.ToLower(resp.Error), "folder") {
		t.Fatalf("invalid folder error = %q", resp.Error)
	}
	if starter.count() != 0 {
		t.Fatal("agent started despite an invalid working folder")
	}
}

func TestConflictResolutionKeepEditorAndKeepDisk(t *testing.T) {
	dir := t.TempDir()
	note := filepath.Join(dir, "card.md")
	if err := os.WriteFile(note, []byte("# Card\n\noriginal\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	starter := &testStarter{}
	remoteBuffer := "# Card\n\nlocal edit\n"
	server := NewServer(Options{
		Root: filepath.Join(dir, "sessions"), WorkspacePath: filepath.Join(dir, "workspace.json"),
		Starter: starter, NvimExecutable: "nvim", ExecutableExists: func(string) bool { return true }, Now: time.Now,
		NvimRemote: func(socket, expression string) (string, error) {
			if strings.Contains(expression, "modified") {
				return "1", nil
			}
			return remoteBuffer, nil
		},
	})
	defer server.Shutdown()
	key := NoteKey(note)
	server.Handle(Request{Op: "open-editor", Key: key, NotePath: note, CardKey: "card"})
	_ = os.WriteFile(note, []byte("# Card\n\ndisk edit\n"), 0o600)
	eventually(t, func() bool { return server.Handle(Request{Op: "snapshot"}).Snapshot.Sessions[0].Conflict != nil }, "conflict not detected")
	keepingEditor := server.Handle(Request{Op: "resolve-conflict", Key: key, Resolution: "keep-editor"})
	if keepingEditor.Error != "" || keepingEditor.Snapshot.Sessions[0].Conflict != nil {
		t.Fatalf("keep-editor = %+v err=%q", keepingEditor.Snapshot.Sessions[0], keepingEditor.Error)
	}
	if data, _ := os.ReadFile(note); strings.TrimSpace(string(data)) != "# Card\n\nlocal edit" {
		t.Fatalf("keep-editor disk = %q", data)
	}
	// A second conflict keeping disk leaves disk untouched.
	remoteBuffer = "# Card\n\nanother local\n"
	_ = os.WriteFile(note, []byte("# Card\n\nnewer disk\n"), 0o600)
	eventually(t, func() bool { return server.Handle(Request{Op: "snapshot"}).Snapshot.Sessions[0].Conflict != nil }, "second conflict not detected")
	keepingDisk := server.Handle(Request{Op: "resolve-conflict", Key: key, Resolution: "keep-disk"})
	if keepingDisk.Error != "" || keepingDisk.Snapshot.Sessions[0].Conflict != nil {
		t.Fatalf("keep-disk = %+v err=%q", keepingDisk.Snapshot.Sessions[0], keepingDisk.Error)
	}
	if data, _ := os.ReadFile(note); strings.TrimSpace(string(data)) != "# Card\n\nnewer disk" {
		t.Fatalf("keep-disk disk = %q", data)
	}
}
