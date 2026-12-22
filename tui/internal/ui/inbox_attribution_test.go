package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"crow/tui/internal/capture"
	"crow/tui/internal/sessions"
)

func newInboxAttributionModel(t *testing.T) *Model {
	t.Helper()
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	m := newLegacyTestModel(t, Options{
		Now:         func() time.Time { return now },
		SessionRoot: filepath.Join(t.TempDir(), "sessions"),
	})
	m.openInbox()
	m.width, m.height = 120, 40
	return m
}

func commitCapture(t *testing.T, m *Model, title, notePath string, now time.Time) capture.Item {
	t.Helper()
	item := m.ws.CommitCapture(capture.Request{Title: title, Origin: "Alfred", Body: "Captured body " + title}, title, notePath, nil, nil, now)
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	m.refresh()
	runCommand(m, m.inboxAttributionCmd())
	return item
}

func TestInboxCaptureProjectAttributionTileAndDetail(t *testing.T) {
	dir := t.TempDir()
	board := writeNote(t, dir, "Roadmap.md", "---\nkanban-plugin: board\nproject: Board Project\n---\n## Doing\n")
	note := writeNote(t, dir, "Work.md", "---\nproject: Note Project\nagent_board: "+board+"\n---\n# Work\n")
	m := newInboxAttributionModel(t)
	item := commitCapture(t, m, "Work capture", note, time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC))

	view := m.View().Content
	if !strings.Contains(view, "Project: Note Project") {
		t.Fatalf("capture card missing note project attribution:\n%s", view)
	}
	if strings.Contains(view, "Board Project") {
		t.Fatalf("note project should win over board project:\n%s", view)
	}

	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModeDetail || m.detail == nil || m.detail.inboxItem == nil {
		t.Fatalf("Enter did not open capture detail: mode=%v detail=%#v", m.mode, m.detail)
	}
	detail := m.View().Content
	if !strings.Contains(detail, "Project: Note Project") {
		t.Fatalf("capture detail missing same attribution:\n%s", detail)
	}
	if strings.Contains(detail, "Board project: Board Project") {
		t.Fatalf("capture detail showed board project over note project:\n%s", detail)
	}
	_ = item
}

func TestInboxCaptureBoardFallbackAndNoProjectDoesNotBorrowBoards(t *testing.T) {
	dir := t.TempDir()
	currentBoard := writeNote(t, dir, "Current.md", "---\nkanban-plugin: board\nproject: Current Project\n---\n## Doing\n")
	noteWithBoard := writeNote(t, dir, "Agent.md", "---\nproject:\nagent_board: "+currentBoard+"\n---\n# Agent\n")
	plainNote := writeNote(t, dir, "Plain.md", "# Plain\n")
	m := newInboxAttributionModel(t)
	m.ws.RecordOpenBoard(currentBoard, "Current")
	m.ws.CurrentBoardPath = currentBoard
	m.ws.RecordRecentBoard(currentBoard, "Current")

	withBoard := commitCapture(t, m, "Board fallback", noteWithBoard, time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC))
	plain := commitCapture(t, m, "Plain capture", plainNote, time.Date(2026, 12, 22, 9, 1, 0, 0, time.UTC))
	unlinked := commitCapture(t, m, "Unlinked capture", "", time.Date(2026, 12, 22, 9, 2, 0, 0, time.UTC))
	// A copy destination or pending move is not an originating board.
	for i := range m.ws.InboxItems {
		if m.ws.InboxItems[i].ID == plain.ID {
			m.ws.InboxItems[i].Copies = []capture.TransferRecord{{BoardPath: currentBoard, ColumnTitle: "Doing"}}
			m.ws.InboxItems[i].PendingTransfer = &capture.PendingTransfer{Kind: "move", BoardPath: currentBoard, ColumnTitle: "Doing"}
		}
	}
	m.refresh()

	view := m.View().Content
	// Note project is blank, so the note's recorded agent_board supplies origin history.
	if !strings.Contains(view, "Board project: Current Project") {
		t.Fatalf("linked note board fallback missing:\n%s", view)
	}
	plainRow := inboxRow{item: &plain}
	plainTile := strings.Join(m.inboxCardTile(plainRow, false, 100), "\n")
	if !strings.Contains(plainTile, "No project") || strings.Contains(plainTile, "Current Project") {
		t.Fatalf("plain capture borrowed current/recent/copy board:\n%s", plainTile)
	}
	unlinkedRow := inboxRow{item: &unlinked}
	unlinkedTile := strings.Join(m.inboxCardTile(unlinkedRow, false, 100), "\n")
	if !strings.Contains(unlinkedTile, "No project") || strings.Contains(unlinkedTile, "Current Project") {
		t.Fatalf("unlinked capture borrowed current/recent board:\n%s", unlinkedTile)
	}

	m.openInboxDetail(plain)
	if detail := m.View().Content; !strings.Contains(detail, "No project") || strings.Contains(detail, "Current Project") {
		t.Fatalf("plain capture detail borrowed a board:\n%s", detail)
	}
	m.mode = ModeNormal
	m.detail = nil
	m.openInboxDetail(*itemPtr(m, withBoard.ID))
	if detail := m.View().Content; !strings.Contains(detail, "Board project: Current Project") {
		t.Fatalf("board-attributed capture detail missing provenance:\n%s", detail)
	}
}

func itemPtr(m *Model, id string) *capture.Item {
	item, ok := m.ws.InboxItem(id)
	if !ok {
		return nil
	}
	return &item
}

func TestInboxSessionAttributionPrecedenceLegacyAndConflicts(t *testing.T) {
	dir := t.TempDir()
	board := writeNote(t, dir, "Session Board.md", "---\nkanban-plugin: board\nproject: Board Project\n---\n## Doing\n")
	otherBoard := writeNote(t, dir, "Other Board.md", "---\nkanban-plugin: board\nproject: Other Project\n---\n## Doing\n")
	plainBoard := writeNote(t, dir, "Plain Board.md", "---\nkanban-plugin: board\n---\n## Doing\n")
	noteProject := writeNote(t, dir, "With Project.md", "---\nproject: Note Project\n---\n# With Project\n")
	noteNoProjectConflicting := writeNote(t, dir, "No Project Conflict.md", "---\nagent_board: "+otherBoard+"\n---\n# Conflict\n")
	noteAgentBoard := writeNote(t, dir, "Agent Board.md", "---\nagent_board: "+board+"\n---\n# Agent Board\n")
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	m := newInboxAttributionModel(t)
	m.ws.RecordOpenBoard(board, "Session Board")
	runCommand(m, m.finishSessionPoll(sessionPollMsg{snapshot: sessions.Snapshot{Sessions: []sessions.SessionView{
		{Key: "note-wins", Title: "Note wins", NotePath: noteProject, BoardPath: board, Project: "Stale Snapshot", Activity: sessions.ActivityWorking, AgentLive: true, Provider: "codex", UpdatedAt: now},
		{Key: "board-fallback", Title: "Board fallback", NotePath: writeNote(t, dir, "No Project.md", "---\ntitle: Empty\n---\n"), BoardPath: board, Project: "Stale Snapshot", Activity: sessions.ActivityWaiting, AgentLive: true, Provider: "codex", UpdatedAt: now.Add(-time.Second)},
		{Key: "board-name", Title: "Board name", NotePath: writeNote(t, dir, "Plain Note.md", "# Plain\n"), BoardPath: plainBoard, Project: "Stale Snapshot", Activity: sessions.ActivityError, Provider: "codex", UpdatedAt: now.Add(-2 * time.Second)},
		{Key: "legacy-missing", Title: "Legacy missing", NotePath: filepath.Join(dir, "Missing Note.md"), BoardPath: filepath.Join(dir, "Gone Board.md"), Project: "Stale Snapshot", Activity: sessions.ActivityCompleted, UpdatedAt: now.Add(-3 * time.Second)},
		{Key: "legacy-none", Title: "Legacy none", NotePath: filepath.Join(dir, "Missing Note Two.md"), Project: "Stale Snapshot", Activity: sessions.ActivityCompleted, UpdatedAt: now.Add(-4 * time.Second)},
		{Key: "conflict", Title: "Conflict origin", NotePath: noteNoProjectConflicting, BoardPath: plainBoard, Activity: sessions.ActivityCompleted, UpdatedAt: now.Add(-5 * time.Second)},
		{Key: "agent-board", Title: "Agent board", NotePath: noteAgentBoard, Activity: sessions.ActivityCompleted, UpdatedAt: now.Add(-6 * time.Second)},
	}}}))
	view := m.View().Content
	if !strings.Contains(view, "Project: Note Project") {
		t.Fatalf("session note project missing:\n%s", view)
	}
	if !strings.Contains(view, "Board project: Board Project") {
		t.Fatalf("session board project provenance missing:\n%s", view)
	}
	if !strings.Contains(view, "Board: Plain Board") {
		t.Fatalf("session board-name fallback missing:\n%s", view)
	}
	if !strings.Contains(view, "Board: Gone Board") {
		t.Fatalf("legacy missing note/board did not derive board name:\n%s", view)
	}
	if strings.Contains(view, "Stale Snapshot") {
		t.Fatalf("stale session project snapshot was presented as current:\n%s", view)
	}
	rows := m.inboxRows()
	for _, row := range rows {
		if row.session == nil {
			continue
		}
		tile := strings.Join(m.inboxSessionCardTile(row.session, false, 100), "\n")
		switch row.session.Key {
		case "legacy-none":
			if !strings.Contains(tile, "No project") || strings.Contains(tile, "Stale") {
				t.Fatalf("legacy session without readable note/board = %q", tile)
			}
		case "conflict":
			if !strings.Contains(tile, "Board: Plain Board") || strings.Contains(tile, "Other Project") {
				t.Fatalf("conflicting session origin tile = %q", tile)
			}
		case "agent-board":
			if !strings.Contains(tile, "Board project: Board Project") {
				t.Fatalf("agent_board fallback tile = %q", tile)
			}
		}
	}
}

func TestInboxAttributionRefreshTracksMetadataAndDropsStaleFailures(t *testing.T) {
	dir := t.TempDir()
	board := writeNote(t, dir, "Roadmap.md", "---\nkanban-plugin: board\nproject: Board Project\n---\n## Doing\n")
	note := writeNote(t, dir, "Work.md", "---\nproject: First Project\n---\n# Work\n")
	m := newInboxAttributionModel(t)
	item := commitCapture(t, m, "Work capture", note, time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC))
	runCommand(m, m.finishSessionPoll(sessionPollMsg{snapshot: sessions.Snapshot{Sessions: []sessions.SessionView{
		{Key: "session", Title: "Session card", NotePath: note, BoardPath: board, Project: "Stale", Activity: sessions.ActivityWorking, AgentLive: true, UpdatedAt: time.Now()},
	}}}))
	if view := m.View().Content; !strings.Contains(view, "Project: First Project") {
		t.Fatalf("initial attribution missing:\n%s", view)
	}

	if err := os.WriteFile(note, []byte("---\nproject: Second Project\n---\n# Work\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runCommand(m, press(m, tea.KeyPressMsg{Code: 'r', Text: "r"}))
	if view := m.View().Content; !strings.Contains(view, "Project: Second Project") || strings.Contains(view, "Project: First Project") {
		t.Fatalf("refresh did not show updated note project:\n%s", view)
	}

	// Capture detail must reflect the same refreshed context without restarting.
	m.openInboxDetail(item)
	if detail := m.View().Content; !strings.Contains(detail, "Project: Second Project") {
		t.Fatalf("detail did not show refreshed project:\n%s", detail)
	}
	if err := os.WriteFile(note, []byte("---\nproject: Third Project\n---\n# Work\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.reloadWorkspaceFromDisk()
	runCommand(m, m.inboxAttributionCmd())
	if detail := m.View().Content; !strings.Contains(detail, "Project: Third Project") || strings.Contains(detail, "Second Project") {
		t.Fatalf("open detail kept stale attribution:\n%s", detail)
	}

	// Removing the note must not keep presenting its old project; the session's
	// recorded board context takes over and then degrades to the board name.
	if err := os.Remove(note); err != nil {
		t.Fatal(err)
	}
	m.mode = ModeNormal
	m.detail = nil
	runCommand(m, press(m, tea.KeyPressMsg{Code: 'r', Text: "r"}))
	view := m.View().Content
	if !strings.Contains(view, "Board project: Board Project") || strings.Contains(view, "Third Project") {
		t.Fatalf("removed note project stayed stale or board fallback missing:\n%s", view)
	}
	if err := os.Remove(board); err != nil {
		t.Fatal(err)
	}
	runCommand(m, press(m, tea.KeyPressMsg{Code: 'r', Text: "r"}))
	view = m.View().Content
	if !strings.Contains(view, "Board: Roadmap") || strings.Contains(view, "Board Project") {
		t.Fatalf("removed board project stayed stale or board name fallback missing:\n%s", view)
	}
}

func TestInboxAttributionObservationRefreshUpdatesTileAndDetailAndFailure(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Observed.md", "---\nproject: Observed One\n---\n# Observed\n")
	m := newInboxAttributionModel(t)
	item := commitCapture(t, m, "Observed capture", note, time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC))
	if view := m.View().Content; !strings.Contains(view, "Project: Observed One") {
		t.Fatalf("initial attribution missing:\n%s", view)
	}
	m.openInboxDetail(item)
	runAttributionCmd := func() {
		cmd := m.refreshInboxAttributionCmd()
		if cmd == nil {
			t.Fatal("observation attribution command was not scheduled")
		}
		msg, ok := cmd().(inboxAttributionMsg)
		if !ok {
			t.Fatalf("attribution command returned %T", msg)
		}
		m.Update(msg)
	}
	if err := os.WriteFile(note, []byte("---\nproject: Observed Two\n---\n# Observed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runAttributionCmd()
	if detail := m.View().Content; !strings.Contains(detail, "Project: Observed Two") {
		t.Fatalf("observation refresh did not update open capture detail:\n%s", detail)
	}
	if err := os.Remove(note); err != nil {
		t.Fatal(err)
	}
	runAttributionCmd()
	if detail := m.View().Content; !strings.Contains(detail, "No project") || strings.Contains(detail, "Observed Two") {
		t.Fatalf("read failure kept stale attribution in detail:\n%s", detail)
	}
}

func TestInboxAttributionRefreshDoesNotReadSynchronouslyOnUIGoroutine(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Async.md", "---\nproject: Initial Project\n---\n# Async\n")
	m := newInboxAttributionModel(t)
	commitCapture(t, m, "Async capture", note, time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC))
	if view := m.View().Content; !strings.Contains(view, "Project: Initial Project") {
		t.Fatalf("initial attribution missing:\n%s", view)
	}

	reads := map[string]int{}
	m.inboxAttrRead = func(path string) (string, error) {
		reads[path]++
		data, err := os.ReadFile(path)
		return string(data), err
	}
	if err := os.WriteFile(note, []byte("---\nproject: Refreshed Project\n---\n# Async\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := press(m, tea.KeyPressMsg{Code: 'r', Text: "r"})
	if reads[note] != 0 {
		t.Fatalf("refresh synchronously read linked note on UI goroutine: %#v", reads)
	}
	runCommand(m, cmd)
	if reads[note] == 0 {
		t.Fatalf("async refresh never read linked note: %#v", reads)
	}
	if view := m.View().Content; !strings.Contains(view, "Project: Refreshed Project") {
		t.Fatalf("async refresh did not update attribution:\n%s", view)
	}

	// A new session source is resolved off the UI goroutine too.
	reads = map[string]int{}
	sessionNote := writeNote(t, dir, "Session Async.md", "---\nproject: Session Project\n---\n# Session\n")
	attachCmd := m.finishSessionPoll(sessionPollMsg{snapshot: sessions.Snapshot{Sessions: []sessions.SessionView{
		{Key: "async-session", Title: "Async session", NotePath: sessionNote, Activity: sessions.ActivityWorking, AgentLive: true, UpdatedAt: time.Now()},
	}}})
	if reads[sessionNote] != 0 {
		t.Fatalf("session update synchronously read new source on UI goroutine: %#v", reads)
	}
	runCommand(m, attachCmd)
	if reads[sessionNote] == 0 {
		t.Fatalf("session update never read new source asynchronously: %#v", reads)
	}
	if view := m.View().Content; !strings.Contains(view, "Project: Session Project") {
		t.Fatalf("async session attribution missing:\n%s", view)
	}
}

func TestInboxAttributionPeriodicRefreshIsBoundedAndStillLive(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Bounded.md", "---\nproject: Bounded One\n---\n# Bounded\n")
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	m := newInboxAttributionModel(t)
	m.now = func() time.Time { return now }
	m.opts.Now = m.now
	commitCapture(t, m, "Bounded capture", note, time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC))

	reads := map[string]int{}
	m.inboxAttrRead = func(path string) (string, error) {
		reads[path]++
		data, err := os.ReadFile(path)
		return string(data), err
	}
	// The model was populated synchronously by refresh; run one async pass to
	// establish the interval baseline.
	runCommand(m, m.inboxAttributionCmd())
	reads = map[string]int{}
	for i := 0; i < 4; i++ {
		now = now.Add(time.Second)
		runCommand(m, m.inboxAttributionCmd())
	}
	if reads[note] != 0 {
		t.Fatalf("repeated ticks within the refresh interval re-read every source: %#v", reads)
	}

	// Changes still appear after the bounded interval, and explicit refresh is
	// immediate.
	now = now.Add(inboxAttributionRefreshInterval)
	if err := os.WriteFile(note, []byte("---\nproject: Bounded Two\n---\n# Bounded\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runCommand(m, m.inboxAttributionCmd())
	if reads[note] != 1 {
		t.Fatalf("bounded live refresh reads = %#v, want one read", reads)
	}
	if view := m.View().Content; !strings.Contains(view, "Project: Bounded Two") {
		t.Fatalf("bounded live refresh did not update attribution:\n%s", view)
	}
	reads = map[string]int{}
	if err := os.WriteFile(note, []byte("---\nproject: Bounded Three\n---\n# Bounded\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runCommand(m, m.refreshInboxAttributionCmd())
	if reads[note] != 1 || !strings.Contains(m.View().Content, "Project: Bounded Three") {
		t.Fatalf("explicit refresh did not read immediately: reads=%#v view:\n%s", reads, m.View().Content)
	}
}

func TestInboxAttributionProvenanceVisibleBeforeTruncation(t *testing.T) {
	dir := t.TempDir()
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\nproject: Long Board Project\n---\n## Doing\n")
	note := writeNote(t, dir, "Agent.md", "---\nproject:\nagent_board: "+board+"\n---\n# Agent\n")
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	m := newInboxAttributionModel(t)
	m.ws.RecordOpenBoard(board, "Board")
	m.ws.CurrentBoardPath = board
	commitCapture(t, m, "Board attributed", note, time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC))
	runCommand(m, m.finishSessionPoll(sessionPollMsg{snapshot: sessions.Snapshot{Sessions: []sessions.SessionView{
		{Key: "board-session", Title: "Board session", NotePath: note, BoardPath: board, Activity: sessions.ActivityWorking, AgentLive: true, UpdatedAt: now},
	}}}))

	for _, width := range []int{32, 120} {
		m.width, m.height = width, 30
		view := m.View().Content
		if !strings.Contains(view, "Board project:") {
			t.Fatalf("width %d lost board provenance before truncation:\n%s", width, view)
		}
		if strings.Contains(view, "Project: Long Board Project") && !strings.Contains(view, "Board project: Long Board Project") {
			t.Fatalf("width %d presented inferred board project as note project:\n%s", width, view)
		}
		if width == 120 && !strings.Contains(view, "Board project: Long Board Project") {
			t.Fatalf("wide view missing full board project label:\n%s", view)
		}
	}
}

func TestInboxCaptureUntrustedAgentBoardNotRead(t *testing.T) {
	dir := t.TempDir()
	unrelated := writeNote(t, dir, "Elsewhere/Unrelated Board.md", "---\nkanban-plugin: board\nproject: Secret Project\n---\n## Doing\n")
	note := writeNote(t, dir, "Untrusted.md", "---\nagent_board: "+unrelated+"\n---\n# Untrusted\n")
	m := newInboxAttributionModel(t)
	reads := map[string]int{}
	m.inboxAttrRead = func(path string) (string, error) {
		reads[path]++
		data, err := os.ReadFile(path)
		return string(data), err
	}
	item := commitCapture(t, m, "Untrusted capture", note, time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC))
	if reads[unrelated] != 0 {
		t.Fatalf("capture attribution read untrusted path named by note: %#v", reads)
	}
	view := m.View().Content
	if !strings.Contains(view, "No project") || strings.Contains(view, "Secret Project") {
		t.Fatalf("untrusted agent_board leaked attribution:\n%s", view)
	}
	m.openInboxDetail(item)
	if detail := m.View().Content; !strings.Contains(detail, "No project") || strings.Contains(detail, "Secret Project") {
		t.Fatalf("untrusted capture detail leaked attribution:\n%s", detail)
	}
	if reads[unrelated] != 0 {
		t.Fatalf("detail read untrusted path named by note: %#v", reads)
	}
}

func TestInboxAttributionNormalNarrowNoColorAndUnchangedSources(t *testing.T) {
	dir := t.TempDir()
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\nproject: Long Board Project\n---\n## Doing\n")
	note := writeNote(t, dir, "Unicode.md", "---\nproject: プロジェクト 🚀\n---\n# Unicode\n")
	otherNote := writeNote(t, dir, "Plain.md", "# Plain\n")
	m := newInboxAttributionModel(t)
	commitCapture(t, m, "Unicode capture", note, time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC))
	commitCapture(t, m, "Plain capture", otherNote, time.Date(2026, 12, 22, 9, 1, 0, 0, time.UTC))
	m.ws.RecordRecentBoard(board, "Board")
	m.ws.Save(m.workspacePath)
	runCommand(m, m.finishSessionPoll(sessionPollMsg{snapshot: sessions.Snapshot{Sessions: []sessions.SessionView{
		{Key: "session", Title: "Session card", NotePath: note, BoardPath: board, Activity: sessions.ActivityWorking, AgentLive: true, Provider: "codex", UpdatedAt: time.Now()},
	}}}))
	workspaceBefore, err := os.ReadFile(m.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	noteBefore, _ := os.ReadFile(note)
	boardBefore, _ := os.ReadFile(board)

	for _, width := range []int{120, 32} {
		m.width, m.height = width, 30
		m.color = false
		view := m.View().Content
		if strings.Contains(view, "\x1b") {
			t.Fatalf("width %d NO_COLOR emitted ANSI: %q", width, view)
		}
		for _, line := range strings.Split(view, "\n") {
			if got := ansi.StringWidth(line); got > width {
				t.Fatalf("width %d line width = %d > %d: %q", width, got, width, line)
			}
		}
		if !strings.Contains(view, "▶ Plain capture") || !strings.Contains(view, "Unicode capture") {
			t.Fatalf("width %d lost focus/selection or unicode card:\n%s", width, view)
		}
		// At narrow widths attribution is clamped from the start, retaining its
		// labelled prefix rather than wrapping into neighboring cards.
		if width == 32 && !strings.Contains(view, "Project:") {
			t.Fatalf("narrow view lost attribution prefix:\n%s", view)
		}
		if width == 120 && (!strings.Contains(view, "Project: プロジェクト 🚀") || !strings.Contains(view, "No project")) {
			t.Fatalf("wide view missing unicode or no-project attribution:\n%s", view)
		}
	}
	m.color = true
	m.width, m.height = 120, 40
	_ = m.View().Content
	m.View()
	noteAfter, _ := os.ReadFile(note)
	boardAfter, _ := os.ReadFile(board)
	workspaceAfter, _ := os.ReadFile(m.workspacePath)
	if string(noteAfter) != string(noteBefore) || string(boardAfter) != string(boardBefore) || string(workspaceAfter) != string(workspaceBefore) {
		t.Fatalf("rendering or refresh mutated source/workspace state")
	}
}
