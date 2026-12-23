package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/agents"
	"crow/tui/internal/sessions"
)

func runCmdWithTimeout(t *testing.T, cmd tea.Cmd, timeout time.Duration) tea.Msg {
	t.Helper()
	if cmd == nil {
		return nil
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		return msg
	case <-time.After(timeout):
		t.Fatalf("command blocked for more than %s", timeout)
		return nil
	}
}

func settleActiveTabs(t *testing.T, m *Model) {
	t.Helper()
	for i := 0; i < 500; i++ {
		cmd := m.takePendingActiveTabsCmd()
		if cmd == nil {
			return
		}
		finishActiveTabProjectionCmd(t, m, cmd)
	}
	t.Fatal("active tab projection did not settle")
}

func finishActiveTabProjectionCmd(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	for cmd != nil {
		msg := runCmdWithTimeout(t, cmd, 2*time.Second)
		if msg == nil {
			return
		}
		if _, batch := msg.(tea.BatchMsg); batch {
			return
		}
		_, next := m.Update(msg)
		cmd = next
	}
}

func driveActiveTabActivation(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	for step := 0; step < 8 && cmd != nil; step++ {
		msg := runCmdWithTimeout(t, cmd, 2*time.Second)
		if msg == nil {
			return
		}
		if _, batch := msg.(tea.BatchMsg); batch {
			return
		}
		_, next := m.Update(msg)
		switch msg.(type) {
		case activeTabAttachMsg:
			return
		case activeTabPreparedMsg:
			cmd = next
		default:
			return
		}
	}
}

func pressAndSettleActiveTabs(t *testing.T, m *Model, msg tea.KeyPressMsg) {
	t.Helper()
	cmd := press(m, msg)
	finishActiveTabProjectionCmd(t, m, cmd)
	settleActiveTabs(t, m)
}

func writeFileForReloadTest(t *testing.T, path, content string) error {
	t.Helper()
	return os.WriteFile(path, []byte(content), 0o600)
}

func reloadAndSettleActiveBoard(t *testing.T, m *Model) {
	t.Helper()
	cmd := m.reloadActiveBoardSourceCmd()
	if cmd != nil {
		msg := runCmdWithTimeout(t, cmd, 2*time.Second)
		if msg == nil {
			t.Fatal("board reload returned no message")
		}
		_, next := m.Update(msg)
		finishActiveTabProjectionCmd(t, m, next)
	}
	settleActiveTabs(t, m)
}

func pressActiveTabKey(t *testing.T, m *Model, msg tea.KeyPressMsg) {
	t.Helper()
	cmd := press(m, msg)
	driveActiveTabActivation(t, m, cmd)
}

func clickActiveStrip(t *testing.T, m *Model, msg tea.MouseMsg) {
	t.Helper()
	_, cmd := m.Update(msg)
	driveActiveTabActivation(t, m, cmd)
}

func refreshObservedPathsAndSettle(t *testing.T, m *Model, paths []string) {
	t.Helper()
	cmd := m.refreshObservedPaths(paths)
	if cmd != nil {
		msg := runCmdWithTimeout(t, cmd, 2*time.Second)
		if msg != nil {
			if batch, ok := msg.(tea.BatchMsg); ok {
				for _, nested := range batch {
					nestedMsg := runCmdWithTimeout(t, nested, 2*time.Second)
					if nestedMsg == nil {
						continue
					}
					_, next := m.Update(nestedMsg)
					finishActiveTabProjectionCmd(t, m, next)
				}
			} else {
				_, next := m.Update(msg)
				finishActiveTabProjectionCmd(t, m, next)
			}
		}
	}
	settleActiveTabs(t, m)
}

func assertUIFast(t *testing.T, label string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		fn()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(300 * time.Millisecond):
		t.Fatalf("%s blocked waiting on active-tab IO", label)
	}
}

func fixtureManyActiveTabs(t *testing.T, count int) (dir, boardPath string, notes map[string]string, starter *fakeAgentStarter, client *sessions.Client) {
	t.Helper()
	dir = t.TempDir()
	var board strings.Builder
	board.WriteString("---\nkanban-plugin: board\n---\n## Do\n")
	notes = map[string]string{}
	names := make([]string, 0, count)
	for i := 0; i < count; i++ {
		name := fmt.Sprintf("Alpha%02d", i)
		names = append(names, name)
		board.WriteString("- [ ] [[" + name + "]]\n")
	}
	boardPath = writeNote(t, dir, "Board.md", board.String())
	for _, name := range names {
		notes[name] = writeNote(t, dir, name+".md", "# "+name+"\n")
	}
	starter = &fakeAgentStarter{}
	_, client = uiSessionHost(t, dir, starter, sessions.Options{})
	for _, name := range names {
		startFixtureAgent(t, starter, client, dir, notes[name], name)
	}
	return dir, boardPath, notes, starter, client
}

func newManyTabModel(t *testing.T, dir, boardPath string, client *sessions.Client) *Model {
	t.Helper()
	m := newLegacyTestModel(t, Options{
		Paths: []string{boardPath}, SessionHost: client,
		AgentExecutable: func(string) bool { return true }, AgentDefaultProvider: agents.ProviderPi,
	})
	m.sessionRequest(sessions.Request{Op: "snapshot"})
	settleActiveTabs(t, m)
	return m
}

func TestActiveTabsActivationHostIOIsNonBlockingAndLateResultDiscarded(t *testing.T) {
	dir := t.TempDir()
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Alpha]]\n- [ ] [[Beta]]\n")
	alpha := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	beta := writeNote(t, dir, "Beta.md", "# Beta\n")
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	alphaView := startFixtureAgent(t, starter, client, dir, alpha, "Alpha")
	betaView := startFixtureAgent(t, starter, client, dir, beta, "Beta")
	m := newLegacyTestModel(t, Options{
		Paths: []string{board}, SessionHost: client,
		AgentExecutable: func(string) bool { return true }, AgentDefaultProvider: agents.ProviderPi,
	})
	m.sessionRequest(sessions.Request{Op: "snapshot"})
	settleActiveTabs(t, m)
	starts := starter.StartCount()

	blocked := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	var calls int32
	m.activeTabIO.sessionDo = func(c *sessions.Client, req sessions.Request) (sessions.Response, error) {
		if atomic.AddInt32(&calls, 1) == 1 {
			close(blocked)
			<-release
		}
		return c.Do(req)
	}

	cmdCh := make(chan tea.Cmd, 1)
	go func() {
		cmdCh <- press(m, tea.KeyPressMsg{Code: '1', Text: "!", Mod: tea.ModSuper | tea.ModShift})
	}()
	var activationCmd tea.Cmd
	select {
	case activationCmd = <-cmdCh:
	case <-time.After(300 * time.Millisecond):
		unblock()
		<-cmdCh
		t.Fatalf("active-tab activation blocked the UI goroutine while host IO was waiting")
	}
	if activationCmd == nil {
		t.Fatal("activation returned no command to run off the UI goroutine")
	}
	resultCh := make(chan tea.Msg, 1)
	go func() { resultCh <- activationCmd() }()
	select {
	case <-blocked:
	case <-time.After(time.Second):
		t.Fatal("activation never started the injected host snapshot request")
	}
	assertUIFast(t, "View during blocked activation", func() {
		_ = m.View().Content
	})
	assertUIFast(t, "resize during blocked activation", func() {
		m.Update(tea.WindowSizeMsg{Width: 100, Height: 25})
	})

	// A newer activation must supersede the blocked one without waiting for
	// its host response.
	cmdB := press(m, tea.KeyPressMsg{Code: '2', Text: "@", Mod: tea.ModSuper | tea.ModShift})
	driveActiveTabActivation(t, m, cmdB)
	if m.mode != ModeSession || m.sessionKey != betaView.Key {
		t.Fatalf("newer activation did not select Beta: mode=%v key=%q message=%q", m.mode, m.sessionKey, m.message)
	}

	unblock()
	var lateMsg tea.Msg
	select {
	case lateMsg = <-resultCh:
	case <-time.After(time.Second):
		t.Fatal("late activation result did not return after release")
	}
	if lateMsg != nil {
		_, next := m.Update(lateMsg)
		_ = next
	}
	if m.mode != ModeSession || m.sessionKey != betaView.Key {
		t.Fatalf("late completion of older Alpha activation redirected selection: mode=%v key=%q want Beta", m.mode, m.sessionKey)
	}
	if starter.StartCount() != starts {
		t.Fatalf("tab activation started providers: %d -> %d", starts, starter.StartCount())
	}
	if m.sessionKey == alphaView.Key {
		t.Fatal("late Alpha activation attached Alpha after Beta was selected")
	}

	// Now block the attach phase, cancel with a modal key, and make sure the
	// late attach completion cannot dismiss the modal or switch sessions.
	attachBlocked := make(chan struct{})
	attachRelease := make(chan struct{})
	var attachOnce sync.Once
	unblockAttach := func() { attachOnce.Do(func() { close(attachRelease) }) }
	t.Cleanup(unblockAttach)
	m.activeTabIO.sessionDo = func(c *sessions.Client, req sessions.Request) (sessions.Response, error) {
		if req.Op == "attach-agent" {
			close(attachBlocked)
			<-attachRelease
		}
		return c.Do(req)
	}
	cmd1 := press(m, tea.KeyPressMsg{Code: '1', Text: "!", Mod: tea.ModSuper | tea.ModShift})
	phase1 := runCmdWithTimeout(t, cmd1, time.Second)
	if phase1 == nil {
		t.Fatal("Alpha activation returned no prepared phase")
	}
	_, phase2Cmd := m.Update(phase1)
	if phase2Cmd == nil {
		t.Fatalf("prepared Alpha activation did not schedule attach: mode=%v key=%q message=%q", m.mode, m.sessionKey, m.message)
	}
	attachCh := make(chan tea.Msg, 1)
	go func() { attachCh <- phase2Cmd() }()
	select {
	case <-attachBlocked:
	case <-time.After(time.Second):
		t.Fatal("attach phase did not start")
	}
	// Typing goes to the current Beta pane, cancels the pending activation,
	// and the late attach completion cannot switch away afterward.
	press(m, tea.KeyPressMsg{Code: 'X', Text: "X"})
	if m.mode != ModeSession || m.sessionKey != betaView.Key {
		t.Fatalf("typing during pending attach did not stay in Beta: mode=%v key=%q message=%q", m.mode, m.sessionKey, m.message)
	}
	unblockAttach()
	lateAttach := <-attachCh
	if lateAttach != nil {
		_, _ = m.Update(lateAttach)
	}
	if m.mode != ModeSession || m.sessionKey != betaView.Key {
		t.Fatalf("late attach completion redirected input after user typing: mode=%v key=%q want Session/Beta", m.mode, m.sessionKey)
	}
	if m.sessionKey == alphaView.Key {
		t.Fatal("late attach switched to Alpha after user input cancelled the activation")
	}

	// A board move during a blocked attach must also reject the late
	// completion: Alpha is no longer eligible in Do.
	boardBlocked := make(chan struct{})
	boardRelease := make(chan struct{})
	var boardOnce sync.Once
	unblockBoard := func() { boardOnce.Do(func() { close(boardRelease) }) }
	t.Cleanup(unblockBoard)
	m.activeTabIO.sessionDo = func(c *sessions.Client, req sessions.Request) (sessions.Response, error) {
		if req.Op == "attach-agent" {
			close(boardBlocked)
			<-boardRelease
		}
		return c.Do(req)
	}
	cmdAlphaAgain := press(m, tea.KeyPressMsg{Code: '1', Text: "!", Mod: tea.ModSuper | tea.ModShift})
	preparedAgain := runCmdWithTimeout(t, cmdAlphaAgain, time.Second)
	if preparedAgain == nil {
		t.Fatal("second Alpha activation returned no prepared phase")
	}
	_, attachAgainCmd := m.Update(preparedAgain)
	if attachAgainCmd == nil {
		t.Fatal("second Alpha activation did not schedule attach")
	}
	attachAgainCh := make(chan tea.Msg, 1)
	go func() { attachAgainCh <- attachAgainCmd() }()
	select {
	case <-boardBlocked:
	case <-time.After(time.Second):
		t.Fatal("second attach phase did not start")
	}
	movedBoard := "---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Beta]]\n## Done\n- [ ] [[Alpha]]\n"
	if err := m.commitBoard(movedBoard); err != nil {
		t.Fatalf("commitBoard during attach: %v", err)
	}
	unblockBoard()
	lateBoardAttach := <-attachAgainCh
	if lateBoardAttach != nil {
		_, next := m.Update(lateBoardAttach)
		finishActiveTabProjectionCmd(t, m, next)
	}
	settleActiveTabs(t, m)
	if m.mode != ModeSession || m.sessionKey != betaView.Key {
		t.Fatalf("late attach ignored board move and switched away from Beta: mode=%v key=%q", m.mode, m.sessionKey)
	}
	if m.findActiveTabIndex(alphaView.Key) >= 0 {
		t.Fatalf("moved card remained in active tabs: %+v", m.activeTabs)
	}
}

func TestActiveTabsPassiveProjectionMovesIOOffUIAndDiscardsStaleResult(t *testing.T) {
	const count = 20
	dir, boardPath, notes, starter, client := fixtureManyActiveTabs(t, count)
	m := newManyTabModel(t, dir, boardPath, client)
	if len(m.activeTabs) != count {
		t.Fatalf("initial tabs = %d, want %d", len(m.activeTabs), count)
	}
	for i, tab := range m.activeTabs {
		wantNumber := i + 1
		if i >= 9 {
			wantNumber = 0
		}
		if tab.Number != wantNumber {
			t.Fatalf("tab %d number = %d, want %d", i, tab.Number, wantNumber)
		}
	}
	starts := starter.StartCount()

	// Build a stale host snapshot whose first tab title differs.
	staleSnapshot := sessions.Snapshot{Sessions: append([]sessions.SessionView(nil), m.sessionSnapshot.Sessions...)}
	staleSnapshot.Sessions[0].Title = "StaleTitle00"
	if staleSnapshot.Sessions[0].Key != m.activeTabs[0].Key {
		t.Fatal("fixture first session is not first tab; adjust stale title target")
	}

	blocked := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	var armed int32 = 1
	m.activeTabIO.stat = func(path string) (os.FileInfo, error) {
		if filepath.Base(path) == "Alpha19.md" && atomic.CompareAndSwapInt32(&armed, 1, 0) {
			close(blocked)
			<-release
		}
		return os.Stat(path)
	}

	// A passive host refresh must return to the UI immediately; card/link
	// filesystem resolution runs off the render/update goroutine.
	applyDone := make(chan struct{})
	go func() {
		m.applySessionHostSnapshot(staleSnapshot)
		close(applyDone)
	}()
	select {
	case <-applyDone:
	case <-time.After(300 * time.Millisecond):
		unblock()
		<-applyDone
		t.Fatalf("passive refresh blocked the UI goroutine on card filesystem resolution")
	}
	cmdP1 := m.takePendingActiveTabsCmd()
	if cmdP1 == nil {
		t.Fatal("passive refresh scheduled no background tab projection")
	}
	p1Ch := make(chan tea.Msg, 1)
	go func() { p1Ch <- cmdP1() }()
	select {
	case <-blocked:
	case <-time.After(time.Second):
		t.Fatal("background projection never reached the injected card stat block")
	}
	assertUIFast(t, "View with blocked tab projection", func() {
		_ = m.View().Content
	})
	assertUIFast(t, "resize with blocked tab projection", func() {
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	})

	// While the older projection is still blocked on IO, the board is
	// reordered and a fresh authoritative host snapshot arrives.
	reversed := make([]string, 0, count)
	for i := count - 1; i >= 0; i-- {
		reversed = append(reversed, fmt.Sprintf("Alpha%02d", i))
	}
	var updated strings.Builder
	updated.WriteString("---\nkanban-plugin: board\n---\n## Do\n")
	for _, name := range reversed {
		updated.WriteString("- [ ] [[" + name + "]]\n")
	}
	if err := m.commitBoard(updated.String()); err != nil {
		t.Fatalf("commitBoard: %v", err)
	}
	freshSnapshot := sessions.Snapshot{Sessions: append([]sessions.SessionView(nil), staleSnapshot.Sessions...)}
	for i := range freshSnapshot.Sessions {
		base := filepath.Base(freshSnapshot.Sessions[i].NotePath)
		base = strings.TrimSuffix(base, filepath.Ext(base))
		freshSnapshot.Sessions[i].Title = "Fresh" + strings.TrimPrefix(base, "Alpha")
	}
	m.applySessionHostSnapshot(freshSnapshot)
	cmdP2 := m.takePendingActiveTabsCmd()
	if cmdP2 == nil {
		t.Fatal("newer board/host state scheduled no fresh projection")
	}
	msgP2 := runCmdWithTimeout(t, cmdP2, 2*time.Second)
	if msgP2 == nil {
		t.Fatal("fresh projection returned no message")
	}
	_, _ = m.Update(msgP2)
	if len(m.activeTabs) != count {
		t.Fatalf("fresh projection tabs = %d, want %d", len(m.activeTabs), count)
	}
	if m.activeTabs[0].Title != "Fresh19" || m.activeTabs[0].Key != betaKeyForNote(t, notes["Alpha19"]) {
		t.Fatalf("fresh projection did not commit newest board/host state: first=%+v", m.activeTabs[0])
	}
	if m.activeTabs[count-1].Key != betaKeyForNote(t, notes["Alpha00"]) {
		t.Fatalf("fresh projection order tail = %+v", m.activeTabs[count-1])
	}

	// Releasing the old blocked projection now produces a complete stale
	// result; applying it late must not overwrite the newer projection.
	unblock()
	var msgP1 tea.Msg
	select {
	case msgP1 = <-p1Ch:
	case <-time.After(time.Second):
		t.Fatal("stale projection did not return after release")
	}
	if msgP1 == nil {
		t.Fatal("stale projection returned nil message")
	}
	staleProjection, ok := msgP1.(activeTabProjectionMsg)
	if !ok {
		t.Fatalf("stale projection returned %T", msgP1)
	}
	if len(staleProjection.tabs) != count || staleProjection.tabs[0].Title != "StaleTitle00" {
		t.Fatalf("blocked projection did not return its complete stale result before discard: %d tabs first=%+v", len(staleProjection.tabs), staleProjection.tabs[0])
	}
	_, _ = m.Update(msgP1)
	if len(m.activeTabs) != count || m.activeTabs[0].Title != "Fresh19" ||
		m.activeTabs[0].Key != betaKeyForNote(t, notes["Alpha19"]) ||
		m.activeTabs[count-1].Key != betaKeyForNote(t, notes["Alpha00"]) {
		t.Fatalf("late stale projection overwrote newer tabs: first=%+v last=%+v", m.activeTabs[0], m.activeTabs[count-1])
	}
	if m.activeTabsStale {
		t.Fatalf("active tabs unexpectedly stale: %s", m.activeTabsStaleReason)
	}
	if starter.StartCount() != starts {
		t.Fatalf("passive projection started providers: %d -> %d", starts, starter.StartCount())
	}
}

func betaKeyForNote(t *testing.T, path string) string {
	t.Helper()
	canonical, err := canonicalPath(path)
	if err != nil {
		t.Fatal(err)
	}
	return sessions.NoteKey(canonical)
}

func cloneActivitySnapshot(m *Model) sessions.Snapshot {
	if m.sessionSnapshot == nil {
		return sessions.Snapshot{}
	}
	snapshot := sessions.Snapshot{Sessions: append([]sessions.SessionView(nil), m.sessionSnapshot.Sessions...)}
	return snapshot
}

func simulateOrdinarySessionActivity(m *Model, revision int) sessions.Snapshot {
	snapshot := cloneActivitySnapshot(m)
	for index := range snapshot.Sessions {
		view := &snapshot.Sessions[index]
		view.EditorLines = append(append([]string(nil), view.EditorLines...), fmt.Sprintf("redraw-%d", revision))
		view.EditorCursor.Col++
		view.AgentLines = append(append([]string(nil), view.AgentLines...), fmt.Sprintf("agent-tick-%d", revision))
		view.AgentCursor.Row++
		if view.Activity == sessions.ActivityWaiting {
			view.Activity = sessions.ActivityWorking
		} else {
			view.Activity = sessions.ActivityWaiting
		}
		view.ActivityAt = view.UpdatedAt.Add(time.Duration(revision) * time.Second)
		view.StatusMessage = fmt.Sprintf("ordinary-status-%d", revision)
		view.UpdatedAt = view.UpdatedAt.Add(time.Duration(revision) * time.Second)
	}
	return snapshot
}

func newTwoSessionActivationFixture(t *testing.T) (*Model, string, map[string]string, *fakeAgentStarter, *sessions.Client, sessions.SessionView, sessions.SessionView) {
	t.Helper()
	dir := t.TempDir()
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Alpha]]\n- [ ] [[Beta]]\n")
	alpha := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	beta := writeNote(t, dir, "Beta.md", "# Beta\n")
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	alphaView := startFixtureAgent(t, starter, client, dir, alpha, "Alpha")
	betaView := startFixtureAgent(t, starter, client, dir, beta, "Beta")
	m := newLegacyTestModel(t, Options{
		Paths: []string{board}, SessionHost: client,
		AgentExecutable: func(string) bool { return true }, AgentDefaultProvider: agents.ProviderPi,
	})
	m.sessionRequest(sessions.Request{Op: "snapshot"})
	settleActiveTabs(t, m)
	if len(m.activeTabs) != 2 {
		t.Fatalf("fixture tabs = %#v", m.activeTabs)
	}
	return m, board, map[string]string{"Alpha": alpha, "Beta": beta}, starter, client, alphaView, betaView
}

func TestActiveTabsOrdinarySessionActivityDuringActivationDoesNotRejectSwitch(t *testing.T) {
	m, _, _, starter, client, alphaView, betaView := newTwoSessionActivationFixture(t)
	pressActiveTabKey(t, m, tea.KeyPressMsg{Code: '2', Text: "@", Mod: tea.ModSuper | tea.ModShift})
	if m.mode != ModeSession || m.sessionKey != betaView.Key {
		t.Fatalf("fixture did not open Beta: mode=%v key=%q message=%q", m.mode, m.sessionKey, m.message)
	}
	starts := starter.StartCount()

	// Keypress starts phase one. While the prepared result is in flight, an
	// ordinary host snapshot refresh reports delayed editor/agent redraws and
	// updated timestamps; identity, liveness and board membership are unchanged.
	cmd := press(m, tea.KeyPressMsg{Code: '1', Text: "!", Mod: tea.ModSuper | tea.ModShift})
	prepared := runCmdWithTimeout(t, cmd, 2*time.Second)
	if prepared == nil {
		t.Fatal("activation returned no prepared command result")
	}
	m.finishSessionPoll(sessionPollMsg{snapshot: simulateOrdinarySessionActivity(m, 1), snapshotVersion: m.sessionSnapshotVersion, client: client})
	settleActiveTabs(t, m)
	_, attachCmd := m.Update(prepared)
	if attachCmd == nil {
		t.Fatalf("ordinary session activity rejected prepared activation: mode=%v key=%q message=%q", m.mode, m.sessionKey, m.message)
	}

	// Let the attach response complete, but deliver a second ordinary activity
	// refresh before applying it, as a 120ms host poll can do while attach IO
	// is in flight.
	attachRaw := runCmdWithTimeout(t, attachCmd, 2*time.Second)
	if attachRaw == nil {
		t.Fatal("attach phase returned no result")
	}
	if _, ok := attachRaw.(activeTabAttachMsg); !ok {
		t.Fatalf("attach phase returned %T, want activeTabAttachMsg", attachRaw)
	}
	m.finishSessionPoll(sessionPollMsg{snapshot: simulateOrdinarySessionActivity(m, 2), snapshotVersion: m.sessionSnapshotVersion, client: client})
	settleActiveTabs(t, m)
	_, next := m.Update(attachRaw)
	_ = next
	if m.mode != ModeSession || m.sessionKey != alphaView.Key {
		t.Fatalf("ordinary session activity rejected attach: mode=%v key=%q want Session/Alpha message=%q", m.mode, m.sessionKey, m.message)
	}
	if strings.Contains(strings.ToLower(m.message), "changed before attachment") {
		t.Fatalf("ordinary session activity produced rejection notice: %q", m.message)
	}
	if starter.StartCount() != starts {
		t.Fatalf("ordinary activity + switch started providers: %d -> %d", starts, starter.StartCount())
	}
	settleActiveTabs(t, m)
	if view, ok := m.currentSessionViewForKey(betaView.Key); !ok || !view.AgentLive {
		t.Fatalf("Beta session was disturbed by activity refresh/switch: %+v ok=%v", view, ok)
	}
}

func TestActiveTabsAppliedBoardSourceChangeDuringBlockedAttachRejectsStaleTarget(t *testing.T) {
	m, boardPath, notes, starter, _, alphaView, _ := newTwoSessionActivationFixture(t)
	starts := starter.StartCount()
	attachEntered := make(chan struct{})
	attachRelease := make(chan struct{})
	var releaseOnce sync.Once
	releaseAttach := func() { releaseOnce.Do(func() { close(attachRelease) }) }
	t.Cleanup(releaseAttach)
	m.activeTabIO.sessionDo = func(c *sessions.Client, req sessions.Request) (sessions.Response, error) {
		if req.Op == "attach-agent" {
			close(attachEntered)
			<-attachRelease
		}
		return c.Do(req)
	}
	prepared := runCmdWithTimeout(t, press(m, tea.KeyPressMsg{Code: '1', Text: "!", Mod: tea.ModSuper | tea.ModShift}), 2*time.Second)
	if prepared == nil {
		t.Fatal("activation returned no prepared result")
	}
	_, attachCmd := m.Update(prepared)
	if attachCmd == nil {
		t.Fatalf("activation did not schedule attach: mode=%v key=%q message=%q", m.mode, m.sessionKey, m.message)
	}
	attachCh := make(chan tea.Msg, 1)
	go func() { attachCh <- attachCmd() }()
	select {
	case <-attachEntered:
	case <-time.After(time.Second):
		releaseAttach()
		t.Fatal("attach phase never entered the blocked host call")
	}

	// External edit moves Alpha out of Do while attach is blocked. A passive
	// poll reads and applies that newer board without changing the board
	// generation used when the activation began; the committed tab snapshot
	// may also still be the old one until its async projection runs.
	if err := os.WriteFile(boardPath, []byte("---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Beta]]\n## Done\n- [ ] [[Alpha]]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	poll := m.sessionPollCmd()
	if poll == nil {
		releaseAttach()
		t.Fatal("expected a session poll command")
	}
	pollMsg := runCmdWithTimeout(t, poll, 2*time.Second)
	if pollMsg == nil {
		releaseAttach()
		t.Fatal("poll returned no message")
	}
	m.finishSessionPoll(pollMsg.(sessionPollMsg))

	releaseAttach()
	var late tea.Msg
	select {
	case late = <-attachCh:
	case <-time.After(2 * time.Second):
		t.Fatal("blocked attach did not return after release")
	}
	if late != nil {
		_, next := m.Update(late)
		finishActiveTabProjectionCmd(t, m, next)
	}
	settleActiveTabs(t, m)
	if m.mode == ModeSession || m.sessionKey == alphaView.Key {
		t.Fatalf("stale board attach moved to moved-out Alpha: mode=%v key=%q message=%q", m.mode, m.sessionKey, m.message)
	}
	if !strings.Contains(strings.ToLower(m.message), "changed") && !strings.Contains(strings.ToLower(m.message), "no longer") && !strings.Contains(strings.ToLower(m.message), "unavailable") {
		t.Fatalf("stale board reject notice not actionable: %q", m.message)
	}
	if m.findActiveTabIndex(alphaView.Key) >= 0 {
		t.Fatalf("moved-out Alpha remained in tabs: %#v", m.activeTabs)
	}
	if starter.StartCount() != starts {
		t.Fatalf("stale board reject started providers: %d -> %d", starts, starter.StartCount())
	}
	if view, ok := m.currentSessionViewForKey(alphaView.Key); !ok || !view.AgentLive {
		t.Fatalf("moved-out Alpha session was stopped or lost: %+v ok=%v notes=%v", view, ok, notes)
	}
}

func TestActiveTabsAppliedBoardSourceChangeDuringPrepareRejectsStaleTarget(t *testing.T) {
	m, boardPath, notes, starter, _, alphaView, _ := newTwoSessionActivationFixture(t)
	starts := starter.StartCount()
	prepared := runCmdWithTimeout(t, press(m, tea.KeyPressMsg{Code: '1', Text: "!", Mod: tea.ModSuper | tea.ModShift}), 2*time.Second)
	if prepared == nil {
		t.Fatal("activation returned no prepared result")
	}
	if err := os.WriteFile(boardPath, []byte("---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Beta]]\n## Done\n- [ ] [[Alpha]]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	poll := m.sessionPollCmd()
	if poll == nil {
		t.Fatal("expected a session poll command")
	}
	pollMsg := runCmdWithTimeout(t, poll, 2*time.Second)
	if pollMsg == nil {
		t.Fatal("poll returned no message")
	}
	m.finishSessionPoll(pollMsg.(sessionPollMsg))
	_, next := m.Update(prepared)
	if next != nil {
		if msg := runCmdWithTimeout(t, next, 2*time.Second); msg != nil {
			if _, batch := msg.(tea.BatchMsg); !batch {
				_, after := m.Update(msg)
				finishActiveTabProjectionCmd(t, m, after)
			}
		}
	}
	settleActiveTabs(t, m)
	if m.mode == ModeSession || m.sessionKey == alphaView.Key {
		t.Fatalf("stale prepared board attached moved-out Alpha: mode=%v key=%q message=%q", m.mode, m.sessionKey, m.message)
	}
	if !strings.Contains(strings.ToLower(m.message), "changed") && !strings.Contains(strings.ToLower(m.message), "no longer") && !strings.Contains(strings.ToLower(m.message), "unavailable") {
		t.Fatalf("stale prepared board reject notice not actionable: %q", m.message)
	}
	if m.findActiveTabIndex(alphaView.Key) >= 0 {
		t.Fatalf("moved-out Alpha remained in tabs after prepared board reject: %#v", m.activeTabs)
	}
	if starter.StartCount() != starts {
		t.Fatalf("stale prepared board reject started providers: %d -> %d", starts, starter.StartCount())
	}
	if view, ok := m.currentSessionViewForKey(alphaView.Key); !ok || !view.AgentLive {
		t.Fatalf("moved-out Alpha session was stopped or lost: %+v ok=%v notes=%v", view, ok, notes)
	}
}

func TestActiveTabsTargetExitOrIdentityChangeDuringBlockedAttachRejects(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(t *testing.T, m *Model, client *sessions.Client, starter *fakeAgentStarter, alphaView sessions.SessionView)
	}{
		{
			name: "target exits",
			mutate: func(t *testing.T, m *Model, client *sessions.Client, starter *fakeAgentStarter, alphaView sessions.SessionView) {
				t.Helper()
				// Fixture launch order: Alpha editor, Alpha agent, Beta editor, Beta agent.
				starter.ProcessAt(1).Exit(0)
				resp, err := client.Do(sessions.Request{Op: "snapshot"})
				if err != nil || resp.Error != "" {
					t.Fatalf("snapshot after exit: err=%v resp=%q", err, resp.Error)
				}
				m.finishSessionPoll(sessionPollMsg{snapshot: resp.Snapshot, snapshotVersion: m.sessionSnapshotVersion, client: client})
			},
		},
		{
			name: "target identity changes",
			mutate: func(t *testing.T, m *Model, _ *sessions.Client, _ *fakeAgentStarter, alphaView sessions.SessionView) {
				t.Helper()
				changed := cloneActivitySnapshot(m)
				for index := range changed.Sessions {
					if changed.Sessions[index].Key == alphaView.Key {
						changed.Sessions[index].Key = "note:" + filepath.Join(filepath.Dir(alphaView.NotePath), "different-identity.md")
					}
				}
				m.finishSessionPoll(sessionPollMsg{snapshot: changed, snapshotVersion: m.sessionSnapshotVersion})
			},
		},
		{
			name: "target becomes ambiguous",
			mutate: func(t *testing.T, m *Model, _ *sessions.Client, _ *fakeAgentStarter, alphaView sessions.SessionView) {
				t.Helper()
				ambiguous := cloneActivitySnapshot(m)
				extra := alphaView
				extra.Key = "note:" + filepath.Join(filepath.Dir(alphaView.NotePath), "second-alpha-session.md")
				extra.Title = "Alpha duplicate"
				ambiguous.Sessions = append(ambiguous.Sessions, extra)
				m.finishSessionPoll(sessionPollMsg{snapshot: ambiguous, snapshotVersion: m.sessionSnapshotVersion})
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _, _, starter, client, alphaView, _ := newTwoSessionActivationFixture(t)
			starts := starter.StartCount()
			entered := make(chan struct{})
			release := make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			t.Cleanup(unblock)
			m.activeTabIO.sessionDo = func(c *sessions.Client, req sessions.Request) (sessions.Response, error) {
				if req.Op == "attach-agent" {
					close(entered)
					<-release
				}
				return c.Do(req)
			}
			prepared := runCmdWithTimeout(t, press(m, tea.KeyPressMsg{Code: '1', Text: "!", Mod: tea.ModSuper | tea.ModShift}), 2*time.Second)
			if prepared == nil {
				t.Fatal("activation returned no prepared result")
			}
			_, attachCmd := m.Update(prepared)
			if attachCmd == nil {
				t.Fatalf("activation did not schedule attach: mode=%v key=%q message=%q", m.mode, m.sessionKey, m.message)
			}
			resultCh := make(chan tea.Msg, 1)
			go func() { resultCh <- attachCmd() }()
			select {
			case <-entered:
			case <-time.After(time.Second):
				unblock()
				t.Fatal("attach phase never entered the blocked host call")
			}
			tc.mutate(t, m, client, starter, alphaView)
			unblock()
			var late tea.Msg
			select {
			case late = <-resultCh:
			case <-time.After(2 * time.Second):
				t.Fatal("blocked attach did not return after release")
			}
			if late != nil {
				_, next := m.Update(late)
				finishActiveTabProjectionCmd(t, m, next)
			}
			settleActiveTabs(t, m)
			if m.mode == ModeSession || m.sessionKey == alphaView.Key {
				t.Fatalf("unsafe target was attached: mode=%v key=%q message=%q", m.mode, m.sessionKey, m.message)
			}
			if !strings.Contains(strings.ToLower(m.message), "no longer") && !strings.Contains(strings.ToLower(m.message), "unavailable") && !strings.Contains(strings.ToLower(m.message), "changed") {
				t.Fatalf("rejection notice not actionable: %q", m.message)
			}
			if starter.StartCount() != starts {
				t.Fatalf("unsafe target reject started providers: %d -> %d", starts, starter.StartCount())
			}
		})
	}
}
