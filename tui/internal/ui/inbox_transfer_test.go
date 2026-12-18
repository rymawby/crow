package ui

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/capture"
	"crow/tui/internal/locks"
	"crow/tui/internal/workspace"
)

func addInboxCapture(t *testing.T, m *Model, title string, at time.Time) capture.Item {
	t.Helper()
	item := m.ws.CommitCapture(capture.Request{Title: title, Origin: "Alfred", Body: "Body of " + title}, title, "", nil, nil, at)
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	return item
}

func seedTransferBoard(t *testing.T, m *Model, path, title string, current, open bool) {
	t.Helper()
	if current {
		m.ws.CurrentBoardPath = path
	}
	if open {
		m.ws.RecordOpenBoard(path, title)
	}
	m.ws.RecordRecentBoard(path, title)
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
}

func openInboxForTest(m *Model) {
	press(m, tea.KeyPressMsg{Code: 'i', Text: "i"})
}

func startInboxTransfer(t *testing.T, m *Model, kindKey string) {
	t.Helper()
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if m.mode != ModeLeader {
		t.Fatalf("Space did not open the Inbox leader: mode=%v message=%q", m.mode, m.message)
	}
	typeText(m, kindKey)
}

func TestInboxCardWallIsSpatialResponsiveAndUsesSharedLeader(t *testing.T) {
	m := newLegacyTestModel(t, Options{})
	addInboxCapture(t, m, "Alpha capture", time.Unix(1, 0))
	addInboxCapture(t, m, "Bravo capture", time.Unix(2, 0))
	addInboxCapture(t, m, "Charlie capture", time.Unix(3, 0))
	addInboxCapture(t, m, "Delta capture", time.Unix(4, 0))
	addInboxCapture(t, m, "Echo capture", time.Unix(5, 0))
	openInboxForTest(m)
	if m.screen != ScreenInbox {
		t.Fatalf("screen = %v, want Inbox", m.screen)
	}
	wide := m.View().Content
	if !strings.Contains(wide, "Echo capture") || !strings.Contains(wide, "Delta capture") {
		t.Fatalf("wide wall did not show active cards:\n%s", wide)
	}
	// Wide width puts multiple cards on one visual row.
	sideBySide := false
	for _, line := range strings.Split(wide, "\n") {
		if strings.Contains(line, "Echo capture") && strings.Contains(line, "Delta capture") {
			sideBySide = true
		}
	}
	if !sideBySide {
		t.Fatalf("wide card wall did not place cards side by side:\n%s", wide)
	}
	// Newest is focused first. Spatial right then down moves by grid, and Vim
	// keys use the same geometry.
	if m.inboxCursor != 0 {
		t.Fatalf("initial cursor = %d", m.inboxCursor)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyRight})
	if m.inboxCursor != 1 {
		t.Fatalf("right cursor = %d, want 1", m.inboxCursor)
	}
	press(m, tea.KeyPressMsg{Code: 'l', Text: "l"})
	if m.inboxCursor != 2 {
		t.Fatalf("vim l cursor = %d, want 2", m.inboxCursor)
	}
	press(m, tea.KeyPressMsg{Code: 'j', Text: "j"})
	if m.inboxCursor != 4 {
		t.Fatalf("vim j cursor = %d, want last row same column", m.inboxCursor)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyLeft})
	if m.inboxCursor != 3 {
		t.Fatalf("left cursor = %d, want 3", m.inboxCursor)
	}
	press(m, tea.KeyPressMsg{Code: 'k', Text: "k"})
	if m.inboxCursor != 0 {
		t.Fatalf("vim k cursor = %d, want 0", m.inboxCursor)
	}
	press(m, tea.KeyPressMsg{Code: 'G', Text: "G"})
	if m.inboxCursor != 4 {
		t.Fatalf("G cursor = %d, want last", m.inboxCursor)
	}
	press(m, tea.KeyPressMsg{Code: 'g', Text: "g"})
	if m.inboxCursor != 0 {
		t.Fatalf("g cursor = %d, want first", m.inboxCursor)
	}

	// Space opens the shared bottom-right leader over the card wall.
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if m.mode != ModeLeader {
		t.Fatalf("Space mode = %v, want leader", m.mode)
	}
	leaderView := m.View().Content
	if !strings.Contains(leaderView, "Copy to board") || !strings.Contains(leaderView, "Move to board") ||
		!strings.Contains(leaderView, "Esc close") || !strings.Contains(leaderView, "Echo capture") {
		t.Fatalf("Inbox leader did not overlay the card wall:\n%s", leaderView)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.mode != ModeNormal || m.screen != ScreenInbox {
		t.Fatalf("Esc closed leader to mode=%v screen=%v", m.mode, m.screen)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModeDetail {
		t.Fatalf("Enter mode = %v, want detail", m.mode)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.mode != ModeNormal || m.screen != ScreenInbox {
		t.Fatalf("detail Esc = mode:%v screen:%v", m.mode, m.screen)
	}

	// Contextual actions no longer offer terminal workflow destinations.
	press(m, tea.KeyPressMsg{Code: 'm', Text: "m"})
	if m.mode != ModeAction {
		t.Fatalf("m mode = %v, want actions", m.mode)
	}
	var copyOffered, moveOffered bool
	for _, item := range m.actionMenu.items {
		if item.ID == "inbox-copy-board" {
			copyOffered = true
		}
		if item.ID == "inbox-move-board" {
			moveOffered = true
		}
		if strings.HasPrefix(item.ID, "inbox-file:") || strings.HasPrefix(item.ID, "inbox-board:") {
			t.Fatalf("workflow/legacy board destination appeared in Inbox actions: %#v", item)
		}
		if strings.Contains(item.Title, "File to Triage") || strings.Contains(item.Title, "File to Backlog") {
			t.Fatalf("workflow destination title appeared in Inbox actions: %#v", item)
		}
	}
	if !copyOffered || !moveOffered {
		t.Fatalf("Inbox actions did not offer copy and move: %#v", m.actionMenu.items)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})

	// Narrow width becomes a single stack, and horizontal focus stays put.
	m.Update(tea.WindowSizeMsg{Width: 32, Height: 16})
	narrow := m.View().Content
	for _, line := range strings.Split(narrow, "\n") {
		if strings.Contains(line, "Echo capture") && strings.Contains(line, "Delta capture") {
			t.Fatalf("narrow card wall was not a single stack:\n%s", narrow)
		}
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyRight})
	if m.inboxCursor != 0 {
		t.Fatalf("narrow right cursor = %d, want 0", m.inboxCursor)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyDown})
	if m.inboxCursor != 1 {
		t.Fatalf("narrow down cursor = %d, want 1", m.inboxCursor)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyTab})
	if m.inboxTab != 1 || m.inboxCursor != 0 {
		t.Fatalf("tab = %d cursor=%d, want Filed 0", m.inboxTab, m.inboxCursor)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.screen == ScreenInbox {
		t.Fatal("Escape did not leave Inbox")
	}
}

func TestInboxTransferDestinationsAreCurrentOpenRecentDeduplicatedAndUnavailable(t *testing.T) {
	dir := t.TempDir()
	current := writeNote(t, dir, "Current.md", "---\nkanban-plugin: board\n---\n## To do\n")
	openA := writeNote(t, dir, "Open A.md", "---\nkanban-plugin: board\n---\n## To do\n")
	openB := writeNote(t, dir, "Open B.md", "---\nkanban-plugin: board\n---\n## To do\n")
	recent1 := writeNote(t, dir, "Recent 1.md", "---\nkanban-plugin: board\n---\n## To do\n")
	recent2 := writeNote(t, dir, "Recent 2.md", "---\nkanban-plugin: board\n---\n## To do\n")
	linkCurrent := filepath.Join(dir, "Link Current.md")
	if err := os.Symlink(current, linkCurrent); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "Missing.md")
	unmarked := writeNote(t, dir, "Unmarked.md", "# Not a board\n## To do\n")
	locked := writeNote(t, dir, "Locked.md", "---\nkanban-plugin: board\n---\n## To do\n")
	lockFile := writeNote(t, dir, "locks.json", `[{"path":"`+locked+`","owner":"Fixture owner"}]`)

	m := newLegacyTestModel(t, Options{LockPath: lockFile})
	addInboxCapture(t, m, "Transfer me", time.Unix(1, 0))
	m.ws.CurrentBoardPath = current
	m.ws.OpenBoards = []workspace.OpenBoard{
		{Path: openA, Title: "Open A"},
		{Path: current, Title: "Current"},
		{Path: openB, Title: "Open B"},
	}
	m.ws.RecentBoards = []workspace.RecentBoard{
		{Path: recent1, Title: "Recent 1"},
		{Path: linkCurrent, Title: "Linked Current"},
		{Path: openA, Title: "Open A recent duplicate"},
		{Path: openB, Title: "Open B recent duplicate"},
		{Path: missing, Title: "Missing"},
		{Path: unmarked, Title: "Unmarked"},
		{Path: locked, Title: "Locked"},
		{Path: recent2, Title: "Recent 2"},
	}
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	openInboxForTest(m)
	startInboxTransfer(t, m, "c")
	if m.inboxTransfer == nil {
		t.Fatalf("copy did not open a destination chooser: mode=%v message=%q", m.mode, m.message)
	}
	var titles []string
	var groups []string
	for _, candidate := range m.inboxTransfer.boards {
		titles = append(titles, candidate.Title)
		groups = append(groups, candidate.Group)
	}
	wantTitles := []string{"Current", "Open A", "Open B", "Recent 1", "Missing", "Unmarked", "Locked", "Recent 2"}
	if strings.Join(titles, "|") != strings.Join(wantTitles, "|") {
		t.Fatalf("destination order/dedup = %v, want %v", titles, wantTitles)
	}
	if groups[0] != "Current" || groups[1] != "Open" || groups[3] != "Recent" {
		t.Fatalf("destination groups = %v", groups)
	}
	for index, candidate := range m.inboxTransfer.boards {
		switch candidate.Title {
		case "Missing", "Unmarked", "Locked":
			if candidate.Available {
				t.Errorf("unavailable destination %s was marked available", candidate.Title)
			}
			if index == 4 && !strings.Contains(strings.ToLower(candidate.Reason), "missing") {
				t.Errorf("missing reason = %q", candidate.Reason)
			}
			if index == 5 && !strings.Contains(strings.ToLower(candidate.Reason), "marker") {
				t.Errorf("unmarked reason = %q", candidate.Reason)
			}
			if index == 6 && !strings.Contains(strings.ToLower(candidate.Reason), "locked") {
				t.Errorf("locked reason = %q", candidate.Reason)
			}
		default:
			if !candidate.Available {
				t.Errorf("destination %s unavailable: %s", candidate.Title, candidate.Reason)
			}
		}
	}
	// Choosing a locked destination cannot advance or write.
	beforeLocked := readFile(t, locked)
	typeText(m, strconv.Itoa(7)) // 1-based row for Locked
	if m.mode != ModeLeader || m.inboxTransfer.boardPath != "" {
		t.Fatalf("locked selection advanced: mode=%v transfer=%#v", m.mode, m.inboxTransfer)
	}
	if !strings.Contains(strings.ToLower(m.message), "locked") || !strings.Contains(m.message, "Open Obsidian board") {
		t.Fatalf("locked selection message = %q", m.message)
	}
	if readFile(t, locked) != beforeLocked || len(m.ws.ActiveInbox()) != 1 {
		t.Fatal("locked destination selection wrote or changed Inbox state")
	}

	// Empty destination list explains the path to open a board.
	empty := newLegacyTestModel(t, Options{})
	addInboxCapture(t, empty, "No destinations", time.Unix(1, 0))
	openInboxForTest(empty)
	startInboxTransfer(t, empty, "m")
	if empty.mode == ModeLeader && empty.inboxTransfer != nil {
		t.Fatalf("empty transfer opened a chooser: %#v", empty.inboxTransfer)
	}
	if !strings.Contains(empty.message, "Open Obsidian board") || len(empty.ws.ActiveInbox()) != 1 {
		t.Fatalf("empty transfer message = %q", empty.message)
	}
}

func TestInboxTransferChooserListsEmptyFilterHiddenAndDuplicateColumnsAndWritesExactColumn(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n## Empty\n## Archive\n- [ ] Old\n## Archive\n")
	m := newLegacyTestModel(t, Options{})
	item := addInboxCapture(t, m, "Reading", time.Unix(1, 0))
	if err := m.openBoard(boardPath, true); err != nil {
		t.Fatal(err)
	}
	m.board.filter = "does-not-match-anything"
	press(m, tea.KeyPressMsg{Code: 'i', Text: "i"})
	startInboxTransfer(t, m, "c")
	if m.inboxTransfer == nil || len(m.inboxTransfer.boards) != 1 {
		t.Fatalf("chooser boards = %#v", m.inboxTransfer)
	}
	typeText(m, "1")
	if m.mode != ModeLeader || len(m.leader.pages) != 2 {
		t.Fatalf("board selection did not show columns: mode=%v pages=%d", m.mode, len(m.leader.pages))
	}
	page := m.leader.pages[len(m.leader.pages)-1]
	if len(page.items) != 4 {
		t.Fatalf("column rows = %d, want all four columns including empty/filter-hidden: %#v", len(page.items), page.items)
	}
	for index, want := range []string{"To do", "Empty", "Archive · 1", "Archive · 2"} {
		if !strings.Contains(page.items[index].label, want) {
			t.Fatalf("column %d label = %q, want %q", index, page.items[index].label, want)
		}
	}
	// Pick the second duplicate Archive column (row 4).
	typeText(m, "4")
	if m.mode != ModeNormal {
		t.Fatalf("commit mode = %v message=%q", m.mode, m.message)
	}
	board := readFile(t, boardPath)
	sections := strings.Split(board, "## Archive")
	if len(sections) != 3 {
		t.Fatalf("board Archive headings changed: %q", board)
	}
	if !strings.HasPrefix(sections[2], "\n- [ ] Reading\n") {
		t.Fatalf("copy did not enter the second Archive at its top:\n%s", board)
	}
	if strings.Contains(sections[1], "Reading") || !strings.Contains(sections[1], "- [ ] Old") {
		t.Fatalf("copy entered the wrong Archive column:\n%s", board)
	}
	active, _ := m.ws.InboxItem(item.ID)
	if active.IsFiled() || len(active.Copies) != 1 || active.Copies[0].ColumnOccurrence != 2 {
		t.Fatalf("copy record = %#v", active)
	}
}

func TestInboxTransferCancelRevisionLockAndCopyMoveFlows(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Existing\n## Done\n")
	original := readFile(t, boardPath)
	m := newLegacyTestModel(t, Options{})
	item := addInboxCapture(t, m, "Reading", time.Unix(1, 0))
	seedTransferBoard(t, m, boardPath, "Board", true, true)
	openInboxForTest(m)

	// Cancel during column choice writes nothing.
	startInboxTransfer(t, m, "c")
	typeText(m, "1")
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if readFile(t, boardPath) != original || len(m.ws.ActiveInbox()) != 1 || m.mode != ModeNormal {
		t.Fatal("cancelling at column choice wrote or left a modal open")
	}

	// A board revision change before commit keeps the capture intact.
	startInboxTransfer(t, m, "c")
	typeText(m, "1")
	external := original + "- [ ] External\n"
	if err := os.WriteFile(boardPath, []byte(external), 0o600); err != nil {
		t.Fatal(err)
	}
	typeText(m, "2")
	if readFile(t, boardPath) != external {
		t.Fatal("a stale board revision was overwritten")
	}
	current, _ := m.ws.InboxItem(item.ID)
	if current.IsFiled() || len(current.Copies) != 0 || len(m.ws.ActiveInbox()) != 1 {
		t.Fatalf("stale revision changed the capture: %#v", current)
	}
	if !strings.Contains(strings.ToLower(m.message), "changed") || !strings.Contains(strings.ToLower(m.message), "choose") {
		t.Fatalf("stale revision message = %q", m.message)
	}

	// Restore the board and test a lock arriving before commit.
	if err := os.WriteFile(boardPath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	lockFile := writeNote(t, dir, "locks.json", "[]")
	m.lockFixture = locks.Fixture{Path: lockFile}
	startInboxTransfer(t, m, "c")
	typeText(m, "1")
	if err := os.WriteFile(lockFile, []byte(`[{"path":"`+boardPath+`","owner":"Later owner"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	typeText(m, "2")
	if readFile(t, boardPath) != original {
		t.Fatal("locked board was written")
	}
	current, _ = m.ws.InboxItem(item.ID)
	if current.IsFiled() || len(current.Copies) != 0 || len(m.ws.ActiveInbox()) != 1 {
		t.Fatalf("lock change changed the capture: %#v", current)
	}
	if !strings.Contains(strings.ToLower(m.message), "locked") || !strings.Contains(strings.ToLower(m.message), "choose") {
		t.Fatalf("lock message = %q", m.message)
	}
	if err := os.WriteFile(lockFile, []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Copy keeps the capture active, is repeat-safe, and permits another column.
	startInboxTransfer(t, m, "c")
	typeText(m, "1")
	typeText(m, "2")
	if !strings.Contains(m.message, "Copied") {
		t.Fatalf("copy message = %q", m.message)
	}
	board := readFile(t, boardPath)
	if !strings.Contains(board, "## Done\n- [ ] Reading\n- [ ] Existing") &&
		!strings.Contains(board, "## Done\n- [ ] Reading\n  Body of Reading\n") {
		t.Fatalf("copy board = %q", board)
	}
	current, _ = m.ws.InboxItem(item.ID)
	if current.IsFiled() || len(m.ws.ActiveInbox()) != 1 || len(m.ws.FiledInbox()) != 0 || len(current.Copies) != 1 {
		t.Fatalf("copy changed Inbox state: %#v", current)
	}
	afterCopy := readFile(t, boardPath)
	startInboxTransfer(t, m, "c")
	typeText(m, "1")
	typeText(m, "2")
	if readFile(t, boardPath) != afterCopy || !strings.Contains(strings.ToLower(m.message), "already copied") {
		t.Fatalf("repeat copy wrote or did not report: board=%q message=%q", readFile(t, boardPath), m.message)
	}
	startInboxTransfer(t, m, "c")
	typeText(m, "1")
	typeText(m, "1")
	if strings.Count(readFile(t, boardPath), "- [ ] Reading") != 2 {
		t.Fatalf("copy to different column did not write: %q", readFile(t, boardPath))
	}

	// Move uses the same chooser, removes Active, and records Filed history.
	startInboxTransfer(t, m, "m")
	typeText(m, "1")
	typeText(m, "2")
	if len(m.ws.ActiveInbox()) != 0 || len(m.ws.FiledInbox()) != 1 {
		t.Fatalf("move Inbox state active=%#v filed=%#v", m.ws.ActiveInbox(), m.ws.FiledInbox())
	}
	filed := m.ws.FiledInbox()[0]
	if !filed.DestinationIsBoard || !samePathish(filed.DestinationPath, boardPath) || filed.DestinationLabel != "Board · Done" {
		t.Fatalf("move filed history = %#v", filed)
	}
	if strings.Count(readFile(t, boardPath), "- [ ] Reading") != 3 {
		t.Fatalf("move wrote unexpected board: %q", readFile(t, boardPath))
	}
	if m.screen != ScreenInbox {
		t.Fatalf("move left Inbox screen: %v", m.screen)
	}
}

func TestInboxCopyAndMoveAutomationEventBoundaries(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "automation")
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n## Done\n")
	// Column "Done" starts at source line 4 (0-based: front matter lines 0-2,
	// To do line 3, Done line 4).
	output := filepath.Join(dir, "events.jsonl")
	canonicalBoard := canonical(t, boardPath)
	rules := `
version: 1
rules:
  - id: dest-added
    name: Destination added
    column: board:` + canonicalBoard + `#4
    columnName: Done
    event: added
    action:
      type: script
      script: log.sh
      interpreter: /bin/sh
    completion: t3Tracked
  - id: inbox-removed
    name: Inbox removed
    column: inbox
    event: removed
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
	m := newLegacyTestModel(t, Options{})
	addInboxCapture(t, m, "Reading", time.Unix(1, 0))
	seedTransferBoard(t, m, boardPath, "Board", true, true)
	if err := m.acknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	openInboxForTest(m)
	startInboxTransfer(t, m, "c")
	typeText(m, "1")
	typeText(m, "2")
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatalf("copy did not dispatch destination added: %v", err)
	}
	events := decodeEventLines(t, data)
	if len(events) != 1 || events[0].Kind != "added" || events[0].ColumnID != "board:"+canonicalBoard+"#4" {
		t.Fatalf("copy events = %#v", events)
	}
	// Repeated copy must not dispatch Destination Added again.
	startInboxTransfer(t, m, "c")
	typeText(m, "1")
	typeText(m, "2")
	data, _ = os.ReadFile(output)
	if got := decodeEventLines(t, data); len(got) != 1 {
		t.Fatalf("repeat copy dispatched events: %#v", got)
	}
	// Move dispatches Inbox Removed after the committed destination write.
	startInboxTransfer(t, m, "m")
	typeText(m, "1")
	typeText(m, "2")
	data, err = os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	events = decodeEventLines(t, data)
	if len(events) != 3 {
		t.Fatalf("move events = %#v, want added+added+removed", events)
	}
	var removed, added int
	for _, event := range events {
		switch event.Kind {
		case "removed":
			if event.ColumnID == "inbox" && event.CardKey == "inbox:"+m.ws.FiledInbox()[0].ID {
				removed++
			}
		case "added":
			if event.ColumnID == "board:"+canonicalBoard+"#4" {
				added++
			}
		}
	}
	if removed != 1 || added != 2 {
		t.Fatalf("move event boundaries removed=%d added=%d events=%#v", removed, added, events)
	}
}

type decodedEvent struct {
	Kind     string `json:"kind"`
	CardKey  string `json:"card"`
	ColumnID string `json:"columnID"`
}

func decodeEventLines(t *testing.T, data []byte) []decodedEvent {
	t.Helper()
	var events []decodedEvent
	decoder := json.NewDecoder(bytes.NewReader(data))
	for {
		var raw struct {
			Kind   string `json:"kind"`
			Card   string `json:"card"`
			Column struct {
				ID string `json:"id"`
			} `json:"column"`
		}
		if err := decoder.Decode(&raw); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			t.Fatalf("decode event JSON: %v (%s)", err, data)
		}
		events = append(events, decodedEvent{Kind: raw.Kind, CardKey: raw.Card, ColumnID: raw.Column.ID})
	}
	return events
}
