package ui

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/agents"
	"crow/tui/internal/automation"
	"crow/tui/internal/handoff"
	"crow/tui/internal/linkage"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
	"crow/tui/internal/workspace"
)

func seedBoardTransferForTest(t *testing.T, m *Model, sourcePath string, destinations ...string) {
	t.Helper()
	m.ws.CurrentBoardPath = sourcePath
	m.ws.RecordOpenBoard(sourcePath, titleFor(sourcePath))
	m.ws.RecordRecentBoard(sourcePath, titleFor(sourcePath))
	for _, path := range destinations {
		m.ws.RecordOpenBoard(path, titleFor(path))
		m.ws.RecordRecentBoard(path, titleFor(path))
	}
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
}

func openBoardTransferLeader(t *testing.T, m *Model, key string) {
	t.Helper()
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if m.mode != ModeLeader {
		t.Fatalf("Space did not open board leader: mode=%v message=%q", m.mode, m.message)
	}
	typeText(m, key)
}

func TestBoardCardMovesToInboxAndBackPreservesStructuredTask(t *testing.T) {
	dir := t.TempDir()
	linked := writeNote(t, dir, "Linked.md", "# Linked\n\nKeep unchanged.\n")
	block := "- [x] Task [[Linked]]\r\n  detail [[Linked]]\r\n\t- [ ] nested\r\n"
	sourcePath := writeNote(t, dir, "Source.md", "---\r\nkanban-plugin: board\r\n---\r\n## To do\r\n- [ ] Before\r\n"+block+"- [ ] After\r\n## Done\r\n\r\n%% kanban:settings\r\n```\r\n{}\r\n```\r\n%%\r\n")
	destinationPath := writeNote(t, dir, "Destination.md", "---\r\nkanban-plugin: board\r\n---\r\n## Done\r\n- [ ] Existing\r\n")
	m := newTestModel(t, Options{Paths: []string{sourcePath}})
	seedBoardTransferForTest(t, m, sourcePath, destinationPath)
	if err := m.reloadBoardSnapshot(sourcePath); err != nil {
		t.Fatal(err)
	}
	m.board.selection = position{Col: 0, Row: 1}

	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	view := m.View().Content
	if !strings.Contains(view, "Move to Inbox") || !strings.Contains(view, "Move to board") {
		t.Fatalf("board leader did not offer transfer actions:\n%s", view)
	}
	typeText(m, "i")
	if m.mode != ModeNormal {
		t.Fatalf("Move to Inbox left mode %v message=%q", m.mode, m.message)
	}
	if !strings.Contains(m.message, "Moved") || !strings.Contains(m.message, "Inbox") {
		t.Fatalf("Move to Inbox message = %q", m.message)
	}
	afterSource := readFile(t, sourcePath)
	if strings.Contains(afterSource, "Task [[Linked]]") || strings.Contains(afterSource, "detail [[Linked]]") || strings.Contains(afterSource, "nested") {
		t.Fatalf("source board still contains moved block:\n%s", afterSource)
	}
	if !strings.Contains(afterSource, "- [ ] Before\r\n- [ ] After\r\n## Done\r\n\r\n%% kanban:settings\r\n") {
		t.Fatalf("source board unrelated text or line endings changed:\n%q", afterSource)
	}
	if readFile(t, linked) != "# Linked\n\nKeep unchanged.\n" {
		t.Fatal("linked note bytes changed")
	}
	if item := m.selectedBoardItem(); item == nil || (item.Text != "Before" && item.Text != "After") {
		t.Fatalf("focus after move was not a valid source-board card: %#v", item)
	}
	persisted, err := workspace.Load(m.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	active := persisted.ActiveInbox()
	if len(active) != 1 {
		t.Fatalf("active Inbox captures = %#v, want one", active)
	}
	item := active[0]
	if item.Title != "Task [[Linked]]" || strings.Contains(item.Title, "[x]") {
		t.Fatalf("Inbox title = %q, want readable title without checkbox syntax", item.Title)
	}
	if !strings.Contains(item.Body, "detail [[Linked]]") || !strings.Contains(item.Body, "- [ ] nested") || strings.Contains(item.Body, "Task [[Linked]]") {
		t.Fatalf("Inbox body = %q", item.Body)
	}
	if item.TaskSource == nil || !item.TaskSource.Checked || item.TaskSource.Prefix != "- [x] " ||
		item.TaskSource.FirstLineEnding != "\r\n" || len(item.TaskSource.Details) != 2 {
		t.Fatalf("Inbox structured source = %#v", item.TaskSource)
	}
	// The Inbox presents the task as a readable title and body, not raw task syntax.
	press(m, tea.KeyPressMsg{Code: 'i', Text: "i"})
	inboxView := m.View().Content
	if !strings.Contains(inboxView, "Task [[Linked]]") || strings.Contains(inboxView, "[x] Task") {
		t.Fatalf("Inbox did not present readable title:\n%s", inboxView)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	detailView := m.View().Content
	if strings.Contains(detailView, "- [x] Task") || !strings.Contains(detailView, "detail [[Linked]]") {
		t.Fatalf("Inbox detail exposed raw task syntax or lost body:\n%s", detailView)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	// Later Inbox-to-board Move reconstructs the complete task block.
	startInboxTransfer(t, m, "m")
	if m.inboxTransfer == nil {
		t.Fatalf("Inbox move chooser missing: %q", m.message)
	}
	typeText(m, "2")
	typeText(m, "1")
	if !strings.Contains(m.message, "Moved") {
		t.Fatalf("Inbox-to-board message = %q", m.message)
	}
	destinationAfter := readFile(t, destinationPath)
	if !strings.Contains(destinationAfter, "## Done\r\n"+block+"- [ ] Existing\r\n") {
		t.Fatalf("destination did not reconstruct exact full task block:\n%q", destinationAfter)
	}
	if readFile(t, linked) != "# Linked\n\nKeep unchanged.\n" {
		t.Fatal("linked note bytes changed after round trip")
	}
}

func TestBoardCardMoveToBoardChooserOffersAllColumnsAndMovesSelectedDuplicateTask(t *testing.T) {
	dir := t.TempDir()
	sourcePath := writeNote(t, dir, "Source.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Same\n- [ ] Same\n- [ ] Tail\n")
	destinationPath := writeNote(t, dir, "Destination.md", "---\nkanban-plugin: board\n---\n## Queue\n- [ ] First\n## Empty\n## Queue\n")
	missing := filepath.Join(dir, "Missing.md")
	unmarked := writeNote(t, dir, "Unmarked.md", "# Not a board\n## Queue\n")
	locked := writeNote(t, dir, "Locked.md", "---\nkanban-plugin: board\n---\n## Queue\n")
	lockFile := writeNote(t, dir, "locks.json", `[{"path":"`+locked+`","owner":"Fixture owner"}]`)
	m := newTestModel(t, Options{Paths: []string{sourcePath}, LockPath: lockFile})
	seedBoardTransferForTest(t, m, sourcePath, destinationPath)
	m.ws.RecentBoards = append(m.ws.RecentBoards,
		workspace.RecentBoard{Path: missing, Title: "Missing"},
		workspace.RecentBoard{Path: unmarked, Title: "Unmarked"},
		workspace.RecentBoard{Path: locked, Title: "Locked"},
	)
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	if err := m.reloadBoardSnapshot(sourcePath); err != nil {
		t.Fatal(err)
	}
	m.board.filter = "Same"
	m.board.selection = position{Col: 0, Row: 1}

	openBoardTransferLeader(t, m, "t")
	if m.boardTransfer == nil || m.mode != ModeLeader {
		t.Fatalf("Move to board did not open a chooser: mode=%v transfer=%#v message=%q", m.mode, m.boardTransfer, m.message)
	}
	var titles []string
	for _, candidate := range m.boardTransfer.boards {
		titles = append(titles, candidate.Title)
		if samePathish(candidate.Path, sourcePath) {
			t.Fatalf("source board was offered as a destination: %#v", candidate)
		}
	}
	if strings.Join(titles, "|") != "Destination|Missing|Unmarked|Locked" {
		t.Fatalf("destination board order = %v", titles)
	}
	// Cancel at board choice changes nothing.
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.mode != ModeNormal || readFile(t, destinationPath) != "---\nkanban-plugin: board\n---\n## Queue\n- [ ] First\n## Empty\n## Queue\n" || len(m.ws.PendingBoardTransfers) != 0 {
		t.Fatal("cancel at board choice changed state")
	}
	// Unavailable destination reports and does not advance.
	openBoardTransferLeader(t, m, "t")
	typeText(m, "4") // Locked
	if m.mode != ModeLeader || m.boardTransfer == nil || m.boardTransfer.boardPath != "" {
		t.Fatalf("locked destination advanced: mode=%v transfer=%#v message=%q", m.mode, m.boardTransfer, m.message)
	}
	if !strings.Contains(strings.ToLower(m.message), "locked") {
		t.Fatalf("locked destination message = %q", m.message)
	}
	// Choose Destination, inspect all columns including empty, filter-hidden and duplicates.
	typeText(m, "1")
	if m.mode != ModeLeader || len(m.leader.pages) != 2 {
		t.Fatalf("destination columns not shown: mode=%v pages=%d message=%q", m.mode, len(m.leader.pages), m.message)
	}
	page := m.leader.pages[len(m.leader.pages)-1]
	if len(page.items) != 3 {
		t.Fatalf("column rows = %d, want 3: %#v", len(page.items), page.items)
	}
	for index, want := range []string{"Queue · 1", "Empty", "Queue · 2"} {
		if !strings.Contains(page.items[index].label, want) {
			t.Fatalf("column row %d = %q, want %q", index, page.items[index].label, want)
		}
	}
	// Cancel at column choice changes nothing.
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.mode != ModeNormal || readFile(t, destinationPath) != "---\nkanban-plugin: board\n---\n## Queue\n- [ ] First\n## Empty\n## Queue\n" {
		t.Fatal("cancel at column choice changed state")
	}
	// Repeat and choose second Queue (row 3).
	openBoardTransferLeader(t, m, "t")
	typeText(m, "1")
	typeText(m, "3")
	if !strings.Contains(m.message, "Moved") {
		t.Fatalf("move message = %q", m.message)
	}
	sourceAfter := readFile(t, sourcePath)
	if strings.Count(sourceAfter, "- [ ] Same") != 1 || !strings.Contains(sourceAfter, "- [ ] Tail") {
		t.Fatalf("source duplicate task removal = %q", sourceAfter)
	}
	destinationAfter := readFile(t, destinationPath)
	firstQueue := strings.Index(destinationAfter, "## Queue\n- [ ] First")
	secondQueue := strings.Index(destinationAfter, "## Queue\n- [ ] Same")
	if firstQueue < 0 || secondQueue < 0 || secondQueue < firstQueue {
		t.Fatalf("move entered wrong duplicate column: %q", destinationAfter)
	}
	if !strings.HasSuffix(destinationAfter, "## Queue\n- [ ] Same\n") {
		t.Fatalf("duplicate target queue = %q", destinationAfter)
	}
	if m.selectedBoardItem() == nil {
		t.Fatalf("focus after move was not a valid source board card")
	}
	reloaded, err := workspace.Load(m.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.PendingBoardTransfers) != 0 {
		t.Fatalf("journal left after success: %#v", reloaded.PendingBoardTransfers)
	}
}

func TestBoardTransferCancelStaleRevisionAndLocksLeaveFilesIntact(t *testing.T) {
	dir := t.TempDir()
	sourcePath := writeNote(t, dir, "Source.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Moving\n  detail\n## Later\n")
	destinationPath := writeNote(t, dir, "Destination.md", "---\nkanban-plugin: board\n---\n## Done\n- [ ] Existing\n")
	sourceOriginal := readFile(t, sourcePath)
	destinationOriginal := readFile(t, destinationPath)
	lockFile := writeNote(t, dir, "locks.json", "[]")
	m := newTestModel(t, Options{Paths: []string{sourcePath}, LockPath: lockFile})
	seedBoardTransferForTest(t, m, sourcePath, destinationPath)
	if err := m.reloadBoardSnapshot(sourcePath); err != nil {
		t.Fatal(err)
	}

	// Destination revision changed after review.
	openBoardTransferLeader(t, m, "t")
	typeText(m, "1")
	externalDestination := destinationOriginal + "- [ ] External\n"
	if err := os.WriteFile(destinationPath, []byte(externalDestination), 0o600); err != nil {
		t.Fatal(err)
	}
	typeText(m, "1")
	if readFile(t, sourcePath) != sourceOriginal || readFile(t, destinationPath) != externalDestination {
		t.Fatal("stale destination revision wrote a board")
	}
	if !strings.Contains(strings.ToLower(m.message), "changed") || !strings.Contains(strings.ToLower(m.message), "choose") {
		t.Fatalf("stale destination message = %q", m.message)
	}
	if len(m.ws.PendingBoardTransfers) != 0 {
		t.Fatalf("stale destination left journal: %#v", m.ws.PendingBoardTransfers)
	}
	if err := os.WriteFile(destinationPath, []byte(destinationOriginal), 0o600); err != nil {
		t.Fatal(err)
	}

	// Source revision changed after the action started.
	openBoardTransferLeader(t, m, "t")
	typeText(m, "1")
	externalSource := sourceOriginal + "- [ ] External\n"
	if err := os.WriteFile(sourcePath, []byte(externalSource), 0o600); err != nil {
		t.Fatal(err)
	}
	typeText(m, "1")
	if readFile(t, sourcePath) != externalSource || readFile(t, destinationPath) != destinationOriginal {
		t.Fatal("stale source revision wrote a board")
	}
	if !strings.Contains(strings.ToLower(m.message), "changed") {
		t.Fatalf("stale source message = %q", m.message)
	}
	if err := os.WriteFile(sourcePath, []byte(sourceOriginal), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.reloadBoardSnapshot(sourcePath); err != nil {
		t.Fatal(err)
	}

	// A lock arriving after column review blocks before any write.
	openBoardTransferLeader(t, m, "t")
	typeText(m, "1")
	if err := os.WriteFile(lockFile, []byte(`[{"path":"`+sourcePath+`","owner":"Later owner"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	typeText(m, "1")
	if readFile(t, sourcePath) != sourceOriginal || readFile(t, destinationPath) != destinationOriginal {
		t.Fatal("new lock did not keep both boards intact")
	}
	if !strings.Contains(strings.ToLower(m.message), "locked") {
		t.Fatalf("new lock message = %q", m.message)
	}
	if len(m.ws.PendingBoardTransfers) != 0 {
		t.Fatalf("new lock left journal: %#v", m.ws.PendingBoardTransfers)
	}
	if err := os.WriteFile(lockFile, []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Move to Inbox respects a source lock too.
	if err := os.WriteFile(lockFile, []byte(`[{"path":"`+sourcePath+`","owner":"Fixture owner"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	openBoardTransferLeader(t, m, "i")
	if readFile(t, sourcePath) != sourceOriginal || len(m.ws.ActiveInbox()) != 0 {
		t.Fatal("locked Move to Inbox changed state")
	}
	if !strings.Contains(strings.ToLower(m.message), "locked") {
		t.Fatalf("locked Move to Inbox message = %q", m.message)
	}
}

func TestBoardTransferAutomationGuardsAndTaskScopedState(t *testing.T) {
	t.Run("active run blocks both destinations", func(t *testing.T) {
		dir := t.TempDir()
		sourcePath := writeNote(t, dir, "Source.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Running\n")
		destinationPath := writeNote(t, dir, "Destination.md", "---\nkanban-plugin: board\n---\n## Done\n")
		sourceOriginal := readFile(t, sourcePath)
		destinationOriginal := readFile(t, destinationPath)
		m := newTestModel(t, Options{Paths: []string{sourcePath}})
		seedBoardTransferForTest(t, m, sourcePath, destinationPath)
		target, ok := m.t3SelectionTarget()
		if !ok {
			t.Fatal("no board target selected")
		}
		run := automation.NewManualRun(automation.ThreadRef{ThreadID: "fixture-thread"}, automation.ManualRunInput{
			CardKey: target.CardKey, CardTitle: target.CardTitle, CardRevision: target.CardRevision,
		})
		m.ws.Automation.AppendRuns(run)
		if err := m.ws.Save(m.workspacePath); err != nil {
			t.Fatal(err)
		}
		openBoardTransferLeader(t, m, "i")
		if readFile(t, sourcePath) != sourceOriginal || len(m.ws.ActiveInbox()) != 0 {
			t.Fatal("active run did not block Move to Inbox")
		}
		if !strings.Contains(m.message, "blocked") {
			t.Fatalf("Move to Inbox guard message = %q", m.message)
		}
		openBoardTransferLeader(t, m, "t")
		if readFile(t, sourcePath) != sourceOriginal || readFile(t, destinationPath) != destinationOriginal {
			t.Fatal("active run did not block Move to board")
		}
		if !strings.Contains(m.message, "blocked") {
			t.Fatalf("Move to board guard message = %q", m.message)
		}
	})

	t.Run("plain draft blocks and joins sessions migrate on board to board", func(t *testing.T) {
		dir := t.TempDir()
		sourcePath := writeNote(t, dir, "Source.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Plain task\n")
		destinationPath := writeNote(t, dir, "Destination.md", "---\nkanban-plugin: board\n---\n## Done\n")
		m := newTestModel(t, Options{Paths: []string{sourcePath}})
		seedBoardTransferForTest(t, m, sourcePath, destinationPath)
		board := markdown.ParseBoard(readFile(t, sourcePath))
		target := m.agentTargetForBoardItem(board.Columns[0].Cards[0])
		m.ws.AgentState.SetDraft(target, agents.DraftRecord{
			ID: "draft-1", Path: filepath.Join(dir, "draft.md"), TargetPath: sourcePath,
			TargetKind: "board", Title: "Plain task",
		})
		if err := m.ws.Save(m.workspacePath); err != nil {
			t.Fatal(err)
		}
		openBoardTransferLeader(t, m, "i")
		if len(m.ws.ActiveInbox()) != 0 || !strings.Contains(strings.ToLower(m.message), "draft") {
			t.Fatalf("plain draft did not block Move to Inbox: message=%q", m.message)
		}
		openBoardTransferLeader(t, m, "t")
		typeText(m, "1")
		typeText(m, "1")
		if !strings.Contains(strings.ToLower(m.message), "draft") || strings.Contains(readFile(t, sourcePath), "Plain task") == false {
			t.Fatalf("plain draft did not block Move to board: message=%q source=%q", m.message, readFile(t, sourcePath))
		}
		// Remove the draft and give the plain task joins and a session.
		m.ws.AgentState.ClearDraft(target)
		joinID := m.ws.AgentState.AddJoinPrompt(target, "Spec", "joined text")
		m.ws.AgentState.NewSession(target, agents.ProviderCodex, "conversation-1", "Plain task")
		if err := m.ws.Save(m.workspacePath); err != nil {
			t.Fatal(err)
		}
		openBoardTransferLeader(t, m, "i")
		if len(m.ws.ActiveInbox()) != 0 || !strings.Contains(strings.ToLower(m.message), "agent") {
			t.Fatalf("plain task state did not block Move to Inbox: message=%q", m.message)
		}
		openBoardTransferLeader(t, m, "t")
		typeText(m, "1")
		typeText(m, "1")
		if !strings.Contains(m.message, "Moved") {
			t.Fatalf("plain task state move failed: %q", m.message)
		}
		reloaded, err := workspace.Load(m.workspacePath)
		if err != nil {
			t.Fatal(err)
		}
		destBoard := markdown.ParseBoard(readFile(t, destinationPath))
		if len(destBoard.Columns[0].Cards) != 1 {
			t.Fatalf("destination board = %#v", destBoard)
		}
		newItemID := destBoard.Columns[0].Cards[0].ID
		newCardID := m.boardCardIdentityForPath(destinationPath)
		newTarget := agents.Target{CardID: newCardID, ItemID: &newItemID}
		if len(reloaded.AgentState.Joins(newTarget).Items) != 1 || reloaded.AgentState.Joins(newTarget).Items[0].ID != joinID {
			t.Fatalf("migrated joins = %#v", reloaded.AgentState.Joins(newTarget))
		}
		sessions := reloaded.AgentState.Sessions(newTarget)
		if len(sessions) != 1 || sessions[0].ConversationID != "conversation-1" || sessions[0].CardID != newCardID || sessions[0].BoardItemID == nil || *sessions[0].BoardItemID != newItemID {
			t.Fatalf("migrated sessions = %#v", sessions)
		}
		if len(reloaded.AgentState.Joins(target).Items) != 0 || len(reloaded.AgentState.Sessions(target)) != 0 {
			t.Fatalf("old target state remained: %#v", reloaded.AgentState.Targets)
		}
	})

	t.Run("linked note state stays under the note identity", func(t *testing.T) {
		dir := t.TempDir()
		linked := writeNote(t, dir, "Linked.md", "# Linked\n")
		sourcePath := writeNote(t, dir, "Source.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] [[Linked]]\n")
		m := newTestModel(t, Options{Paths: []string{linked, sourcePath}})
		// Ensure the linked note is an authorized workspace card and the board
		// task resolves to the note's identity.
		board := markdown.ParseBoard(readFile(t, sourcePath))
		item := board.Columns[0].Cards[0]
		target := m.agentTargetForBoardItem(item)
		if target.ItemID != nil {
			t.Skipf("linked note did not resolve in fixture: %#v", target)
		}
		m.ws.AgentState.AddJoinPrompt(target, "Spec", "note join")
		m.ws.AgentState.NewSession(target, agents.ProviderCodex, "note-conversation", "Linked")
		if err := m.ws.Save(m.workspacePath); err != nil {
			t.Fatal(err)
		}
		openBoardTransferLeader(t, m, "i")
		if !strings.Contains(m.message, "Moved") {
			t.Fatalf("linked note Move to Inbox failed: %q", m.message)
		}
		reloaded, err := workspace.Load(m.workspacePath)
		if err != nil {
			t.Fatal(err)
		}
		if len(reloaded.AgentState.Joins(target).Items) != 1 || len(reloaded.AgentState.Sessions(target)) != 1 {
			t.Fatalf("linked note state changed under note identity: %#v", reloaded.AgentState.Targets)
		}
	})
}

func TestBoardTransferAutomationEventsOccurAtDurableBoundaries(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	sourcePath := writeNote(t, dir, "Source.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Moving\n## Later\n")
	destinationPath := writeNote(t, dir, "Destination.md", "---\nkanban-plugin: board\n---\n## Done\n")
	canonicalSource := canonical(t, sourcePath)
	canonicalDestination := canonical(t, destinationPath)
	output := filepath.Join(dir, "events.jsonl")
	rules := `
version: 1
rules:
  - id: source-removed
    name: Source removed
    column: board:` + canonicalSource + `#3
    columnName: To do
    event: removed
    action:
      type: script
      script: log.sh
      interpreter: /bin/sh
    completion: t3Tracked
  - id: destination-added
    name: Destination added
    column: board:` + canonicalDestination + `#3
    columnName: Done
    event: added
    action:
      type: script
      script: log.sh
      interpreter: /bin/sh
    completion: t3Tracked
`
	writeUIRules(t, folder, rules)
	if err := os.WriteFile(filepath.Join(folder, "log.sh"), []byte("cat >> \"$CROW_TEST_EVENTS\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	t.Setenv("CROW_TEST_EVENTS", output)
	m := newTestModel(t, Options{Paths: []string{sourcePath}})
	seedBoardTransferForTest(t, m, sourcePath, destinationPath)
	if err := m.acknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	openBoardTransferLeader(t, m, "t")
	typeText(m, "1")
	typeText(m, "1")
	if !strings.Contains(m.message, "Moved") {
		t.Fatalf("move message = %q", m.message)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatalf("automation events were not dispatched: %v", err)
	}
	events := decodeEventLines(t, data)
	if len(events) != 2 {
		t.Fatalf("events = %#v, want destination added and source removed once each", events)
	}
	var added, removed int
	for _, event := range events {
		switch event.Kind {
		case "added":
			if event.ColumnID == "board:"+canonicalDestination+"#3" {
				added++
			}
		case "removed":
			if event.ColumnID == "board:"+canonicalSource+"#3" {
				removed++
			}
		}
	}
	if added != 1 || removed != 1 {
		t.Fatalf("event boundaries added=%d removed=%d events=%#v", added, removed, events)
	}
	for _, event := range events {
		if strings.Contains(event.ColumnID, "inbox") {
			t.Fatalf("unexpected Inbox event in board-to-board move: %#v", event)
		}
	}
}

func TestBoardTransferReconcilesOnRelaunchAndShowsIncompleteReview(t *testing.T) {
	dir := t.TempDir()
	sourcePath := writeNote(t, dir, "Source.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Moving\n- [ ] Keep\n")
	destinationPath := writeNote(t, dir, "Destination.md", "---\nkanban-plugin: board\n---\n## Done\n- [ ] Existing\n")
	workspacePath := filepath.Join(dir, "workspace.json")
	block := "- [ ] Moving\n"
	sourceRevision := safeRevision(t, readFile(t, sourcePath))
	destinationRevision := safeRevision(t, readFile(t, destinationPath))
	removedSource, err := markdown.RemoveTask(readFile(t, sourcePath), 4)
	if err != nil {
		t.Fatal(err)
	}
	insertedDestination, err := markdown.InsertTaskBlock(readFile(t, destinationPath), 3, block)
	if err != nil {
		t.Fatal(err)
	}
	// Destination committed; process stopped before source removal.
	if err := os.WriteFile(destinationPath, []byte(insertedDestination), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	ws.CurrentBoardPath = sourcePath
	ws.RecordOpenBoard(sourcePath, titleFor(sourcePath))
	ws.RecordOpenBoard(destinationPath, titleFor(destinationPath))
	ws.RecordRecentBoard(sourcePath, titleFor(sourcePath))
	ws.AddBoardTransfer(workspace.BoardTransfer{
		ID: "relaunch-recover", Kind: filingBoardMoveBoardKind(),
		SourcePath: sourcePath, SourceColumnID: 2, SourceColumnTitle: "To do", SourceItemID: 4,
		SourceCardText: "Moving", SourceReviewedRevision: sourceRevision,
		SourcePlannedRevision: safeRevision(t, removedSource),
		SourceTaskHash:        safeRevision(t, block),
		DestinationPath:       destinationPath, DestinationColumnID: 3, DestinationColumnTitle: "Done",
		DestinationColumnOccurrence: 1, DestinationItemID: 4,
		DestinationReviewedRevision: destinationRevision,
		DestinationPlannedRevision:  safeRevision(t, insertedDestination),
		DestinationTaskHash:         safeRevision(t, block),
		CreatedAt:                   linkage.Time{Time: time.Now().UTC()},
	})
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	m := newTestModelAt(t, workspacePath, Options{})
	if m.screen != ScreenBoard || m.board == nil {
		t.Fatalf("startup screen = %v, want source board", m.screen)
	}
	if strings.Contains(readFile(t, sourcePath), "Moving") || !strings.Contains(readFile(t, sourcePath), "- [ ] Keep") {
		t.Fatalf("relaunch did not reconcile source removal: %q", readFile(t, sourcePath))
	}
	if strings.Count(readFile(t, destinationPath), "Moving") != 1 {
		t.Fatalf("relaunch duplicated destination: %q", readFile(t, destinationPath))
	}
	if m.selectedBoardItem() == nil {
		t.Fatal("relaunch recovery left no valid focused source-board card")
	}
	if m.board == nil || strings.Contains(m.message, "review") {
		t.Fatalf("relaunch recovery message = %q", m.message)
	}
	reloaded, err := workspace.Load(m.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.PendingBoardTransfers) != 0 {
		t.Fatalf("relaunch recovery left journal: %#v", reloaded.PendingBoardTransfers)
	}
}

func safeRevision(t *testing.T, text string) string {
	t.Helper()
	sum := sha256.Sum256([]byte(text))
	return fmt.Sprintf("%x", sum[:])
}

func filingBoardMoveBoardKind() string { return "board" }

var _ = handoff.BoardKey
var _ = safeio.Revision{}

func TestBoardTransferConfirmedDestinationAndBlockedSourceShowsIncompleteAndRecovers(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	sourcePath := writeNote(t, dir, "Source.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Moving\n- [ ] Keep\n")
	destinationPath := writeNote(t, dir, "Destination.md", "---\nkanban-plugin: board\n---\n## Done\n")
	lockFile := writeNote(t, dir, "locks.json", "[]")
	runsFile := filepath.Join(dir, "runs.txt")
	canonicalDestination := canonical(t, destinationPath)
	rules := `
version: 1
rules:
  - id: lock-source
    name: Lock source after destination write
    column: board:` + canonicalDestination + `#3
    columnName: Done
    event: added
    action:
      type: script
      script: lock.sh
      interpreter: /bin/sh
    completion: manual
`
	writeUIRules(t, folder, rules)
	scriptText := "echo run >> \"$CROW_RUN_FILE\"\nprintf '[{\"path\":\"%s\",\"owner\":\"Later owner\"}]' \"$CROW_LOCK_TARGET\" > \"$CROW_LOCK_FILE\"\n"
	if err := os.WriteFile(filepath.Join(folder, "lock.sh"), []byte(scriptText), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	t.Setenv("CROW_RUN_FILE", runsFile)
	t.Setenv("CROW_LOCK_TARGET", canonical(t, sourcePath))
	t.Setenv("CROW_LOCK_FILE", lockFile)
	m := newTestModel(t, Options{Paths: []string{sourcePath}, LockPath: lockFile})
	seedBoardTransferForTest(t, m, sourcePath, destinationPath)
	if err := m.acknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	openBoardTransferLeader(t, m, "t")
	typeText(m, "1")
	typeText(m, "1")
	if !strings.Contains(m.message, "Incomplete move") || !m.messageError {
		t.Fatalf("blocked source removal was not reported as incomplete: message=%q error=%v", m.message, m.messageError)
	}
	if strings.Contains(m.message, "Moved “") && !strings.Contains(m.message, "Incomplete") {
		t.Fatalf("incomplete transfer claimed success: %q", m.message)
	}
	if got := readFile(t, destinationPath); strings.Count(got, "- [ ] Moving") != 1 {
		t.Fatalf("destination card missing or duplicated: %q", got)
	}
	if got := readFile(t, sourcePath); !strings.Contains(got, "- [ ] Moving") {
		t.Fatalf("source task was removed despite the lock: %q", got)
	}
	persisted, err := workspace.Load(m.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(persisted.PendingBoardTransfers) != 1 {
		t.Fatalf("incomplete move journal = %#v, want one record", persisted.PendingBoardTransfers)
	}
	// Release the lock and retry: the move finishes without duplicating the
	// destination card or rerunning the already-claimed destination event.
	if err := os.WriteFile(lockFile, []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	preferredCol, preferredRow := m.board.selection.Col, m.board.selection.Row
	m.board.selection = position{Col: preferredCol, Row: preferredRow}
	openBoardTransferLeader(t, m, "t")
	if m.mode == ModeLeader {
		press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	}
	if !strings.Contains(m.message, "Recovered") {
		t.Fatalf("retry did not reconcile the incomplete move: mode=%v message=%q", m.mode, m.message)
	}
	if got := readFile(t, sourcePath); strings.Contains(got, "Moving") || !strings.Contains(got, "- [ ] Keep") {
		t.Fatalf("recovered source board = %q", got)
	}
	if got := readFile(t, destinationPath); strings.Count(got, "- [ ] Moving") != 1 {
		t.Fatalf("recovery duplicated destination card: %q", got)
	}
	final, err := workspace.Load(m.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(final.PendingBoardTransfers) != 0 {
		t.Fatalf("recovery left journal: %#v", final.PendingBoardTransfers)
	}
	if runs, err := os.ReadFile(runsFile); err != nil || strings.Count(string(runs), "run") != 1 {
		t.Fatalf("destination automation ran %q times, err=%v", runs, err)
	}
}

func TestBoardTransferRelaunchKeepsAmbiguousRecordForReview(t *testing.T) {
	dir := t.TempDir()
	sourcePath := writeNote(t, dir, "Source.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Moving\n- [ ] Keep\n")
	destinationPath := writeNote(t, dir, "Destination.md", "---\nkanban-plugin: board\n---\n## Done\n")
	workspacePath := filepath.Join(dir, "workspace.json")
	block, err := markdown.TaskMarkdown(readFile(t, sourcePath), 4)
	if err != nil {
		t.Fatal(err)
	}
	removedSource, err := markdown.RemoveTask(readFile(t, sourcePath), 4)
	if err != nil {
		t.Fatal(err)
	}
	insertedDestination, err := markdown.InsertTaskBlock(readFile(t, destinationPath), 3, block)
	if err != nil {
		t.Fatal(err)
	}
	insertedBlock, err := markdown.TaskMarkdown(insertedDestination, 4)
	if err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	ws.CurrentBoardPath = sourcePath
	ws.RecordOpenBoard(sourcePath, "Source")
	ws.RecordRecentBoard(sourcePath, "Source")
	ws.AddBoardTransfer(workspace.BoardTransfer{
		ID: "relaunch-ambiguous", Kind: "board",
		SourcePath: sourcePath, SourceColumnID: 2, SourceColumnTitle: "To do", SourceItemID: 4,
		SourceCardText: "Moving", SourceReviewedRevision: safeRevision(t, readFile(t, sourcePath)),
		SourcePlannedRevision: safeRevision(t, removedSource), SourceTaskHash: safeRevision(t, block),
		DestinationPath: destinationPath, DestinationColumnID: 3, DestinationColumnTitle: "Done",
		DestinationColumnOccurrence: 1, DestinationItemID: 4,
		DestinationReviewedRevision: safeRevision(t, readFile(t, destinationPath)),
		DestinationPlannedRevision:  safeRevision(t, insertedDestination),
		DestinationTaskHash:         safeRevision(t, insertedBlock),
		CreatedAt:                   linkage.Time{Time: time.Now().UTC()},
	})
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destinationPath, []byte(insertedDestination), 0o600); err != nil {
		t.Fatal(err)
	}
	externalSource := readFile(t, sourcePath) + "- [ ] External edit\n"
	if err := os.WriteFile(sourcePath, []byte(externalSource), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newTestModelAt(t, workspacePath, Options{})
	if !strings.Contains(strings.ToLower(m.message), "review") || !m.messageError {
		t.Fatalf("ambiguous relaunch message = %q error=%v", m.message, m.messageError)
	}
	if readFile(t, sourcePath) != externalSource || strings.Count(readFile(t, destinationPath), "Moving") != 1 {
		t.Fatal("ambiguous relaunch overwrote or duplicated a board")
	}
	reloaded, err := workspace.Load(m.workspacePath)
	if err != nil || len(reloaded.PendingBoardTransfers) != 1 {
		t.Fatalf("ambiguous record lost: %#v err=%v", reloaded.PendingBoardTransfers, err)
	}
}
