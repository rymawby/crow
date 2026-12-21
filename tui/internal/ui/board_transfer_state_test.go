package ui

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"crow/tui/internal/agents"
	"crow/tui/internal/automation"
	"crow/tui/internal/markdown"
	"crow/tui/internal/workspace"
)

func TestBoardTransferUISourceLaterCardStateBlocksInboxAndBoardMoves(t *testing.T) {
	for _, kind := range []string{"agent", "automation"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			sourcePath := writeNote(t, dir, "Source.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Moving\n- [ ] Later\n")
			destinationPath := writeNote(t, dir, "Destination.md", "---\nkanban-plugin: board\n---\n## Done\n- [ ] Existing\n")
			sourceOriginal := readFile(t, sourcePath)
			destinationOriginal := readFile(t, destinationPath)
			m := newTestModel(t, Options{Paths: []string{sourcePath}})
			seedBoardTransferForTest(t, m, sourcePath, destinationPath)
			if err := m.reloadBoardSnapshot(sourcePath); err != nil {
				t.Fatal(err)
			}
			laterItem := m.board.board.Columns[0].Cards[1]
			laterTarget := m.agentTargetForBoardItem(laterItem)
			switch kind {
			case "agent":
				m.ws.AgentState.AddJoinPrompt(laterTarget, "Spec", "later join")
				m.ws.AgentState.NewSession(laterTarget, agents.ProviderCodex, "later-conversation", "Later")
			case "automation":
				m.ws.Automation.AppendRuns(testBoardRunForUI(sourcePath, laterItem.ID, true))
			}
			if err := m.ws.Save(m.workspacePath); err != nil {
				t.Fatal(err)
			}
			m.board.selection = position{Col: 0, Row: 0}

			openBoardTransferLeader(t, m, "i")
			if readFile(t, sourcePath) != sourceOriginal || len(m.ws.ActiveInbox()) != 0 {
				t.Fatal("Move to Inbox changed state despite later-card state")
			}
			if !strings.Contains(strings.ToLower(m.message), "blocked") {
				t.Fatalf("Move to Inbox message = %q", m.message)
			}
			openBoardTransferLeader(t, m, "t")
			typeText(m, "1")
			typeText(m, "1")
			if readFile(t, sourcePath) != sourceOriginal || readFile(t, destinationPath) != destinationOriginal {
				t.Fatal("Move to board changed boards despite later-card state")
			}
			if !strings.Contains(strings.ToLower(m.message), "blocked") {
				t.Fatalf("Move to board message = %q", m.message)
			}
			reloaded, err := workspace.Load(m.workspacePath)
			if err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "agent":
				if len(reloaded.AgentState.Joins(laterTarget).Items) != 1 || len(reloaded.AgentState.Sessions(laterTarget)) != 1 {
					t.Fatalf("later source agent state changed: %#v", reloaded.AgentState.Targets)
				}
			case "automation":
				if len(reloaded.Automation.RunsForCard(laterTarget.Key())) != 1 {
					t.Fatalf("later source automation run changed: %#v", reloaded.Automation.Runs)
				}
			}
		})
	}
}

func TestBoardTransferUIDestinationLaterCardStateBlocksMove(t *testing.T) {
	dir := t.TempDir()
	sourcePath := writeNote(t, dir, "Source.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Moving\n")
	destinationPath := writeNote(t, dir, "Destination.md", "---\nkanban-plugin: board\n---\n## Done\n- [ ] Existing\n- [ ] Same\n- [ ] Same\n")
	sourceOriginal := readFile(t, sourcePath)
	destinationOriginal := readFile(t, destinationPath)
	m := newTestModel(t, Options{Paths: []string{sourcePath}})
	seedBoardTransferForTest(t, m, sourcePath, destinationPath)
	if err := m.reloadBoardSnapshot(sourcePath); err != nil {
		t.Fatal(err)
	}
	destinationBoard := markdown.ParseBoard(destinationOriginal)
	laterItem := destinationBoard.Columns[0].Cards[2] // second duplicate title
	laterTarget := agents.Target{CardID: m.boardCardIdentityForPath(destinationPath), ItemID: &laterItem.ID}
	m.ws.AgentState.AddJoinPrompt(laterTarget, "Spec", "destination later join")
	m.ws.AgentState.NewSession(laterTarget, agents.ProviderCodex, "destination-later", "Same")
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	m.board.selection = position{Col: 0, Row: 0}
	openBoardTransferLeader(t, m, "t")
	typeText(m, "1")
	typeText(m, "1")
	if readFile(t, sourcePath) != sourceOriginal || readFile(t, destinationPath) != destinationOriginal {
		t.Fatal("Move to board changed boards despite later destination-card state")
	}
	if !strings.Contains(strings.ToLower(m.message), "blocked") || !strings.Contains(strings.ToLower(m.message), "state") {
		t.Fatalf("Move to board message = %q", m.message)
	}
	reloaded, err := workspace.Load(m.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.AgentState.Joins(laterTarget).Items) != 1 || len(reloaded.AgentState.Sessions(laterTarget)) != 1 {
		t.Fatalf("later destination agent state changed: %#v", reloaded.AgentState.Targets)
	}
}

func TestBoardTransferUILiveAgentProcessOnLaterCardBlocksSourceAndDestination(t *testing.T) {
	t.Run("source later", func(t *testing.T) {
		dir := t.TempDir()
		sourcePath := writeNote(t, dir, "Source.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Moving\n- [ ] Later\n")
		destinationPath := writeNote(t, dir, "Destination.md", "---\nkanban-plugin: board\n---\n## Done\n- [ ] Existing\n")
		sourceOriginal := readFile(t, sourcePath)
		destinationOriginal := readFile(t, destinationPath)
		m := newTestModel(t, Options{Paths: []string{sourcePath}})
		seedBoardTransferForTest(t, m, sourcePath, destinationPath)
		if err := m.reloadBoardSnapshot(sourcePath); err != nil {
			t.Fatal(err)
		}
		laterItem := m.board.board.Columns[0].Cards[1]
		target := m.agentTargetForBoardItem(laterItem)
		m.agentRuntimes["fixture-later"] = &agentRuntime{spec: agentSpec{
			Target: target, Title: laterItem.Text, Kind: "board", Path: sourcePath, BoardItemID: laterItem.ID,
		}}
		m.board.selection = position{Col: 0, Row: 0}
		openBoardTransferLeader(t, m, "i")
		if readFile(t, sourcePath) != sourceOriginal || len(m.ws.ActiveInbox()) != 0 || !strings.Contains(strings.ToLower(m.message), "blocked") {
			t.Fatalf("Move to Inbox was not blocked by later live runtime: message=%q", m.message)
		}
		openBoardTransferLeader(t, m, "t")
		typeText(m, "1")
		typeText(m, "1")
		if readFile(t, sourcePath) != sourceOriginal || readFile(t, destinationPath) != destinationOriginal || !strings.Contains(strings.ToLower(m.message), "blocked") {
			t.Fatalf("Move to board was not blocked by later live runtime: message=%q", m.message)
		}
	})

	t.Run("destination later", func(t *testing.T) {
		dir := t.TempDir()
		sourcePath := writeNote(t, dir, "Source.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Moving\n")
		destinationPath := writeNote(t, dir, "Destination.md", "---\nkanban-plugin: board\n---\n## Done\n- [ ] Existing\n- [ ] Later\n")
		sourceOriginal := readFile(t, sourcePath)
		destinationOriginal := readFile(t, destinationPath)
		m := newTestModel(t, Options{Paths: []string{sourcePath}})
		seedBoardTransferForTest(t, m, sourcePath, destinationPath)
		if err := m.reloadBoardSnapshot(sourcePath); err != nil {
			t.Fatal(err)
		}
		laterBoard := markdown.ParseBoard(destinationOriginal)
		laterItem := laterBoard.Columns[0].Cards[1]
		laterTarget := agents.Target{CardID: m.boardCardIdentityForPath(destinationPath), ItemID: &laterItem.ID}
		m.agentRuntimes["fixture-destination"] = &agentRuntime{spec: agentSpec{
			Target: laterTarget, Title: laterItem.Text, Kind: "board", Path: destinationPath, BoardItemID: laterItem.ID,
		}}
		m.board.selection = position{Col: 0, Row: 0}
		openBoardTransferLeader(t, m, "t")
		typeText(m, "1")
		typeText(m, "1")
		if readFile(t, sourcePath) != sourceOriginal || readFile(t, destinationPath) != destinationOriginal || !strings.Contains(strings.ToLower(m.message), "blocked") {
			t.Fatalf("Move to board was not blocked by destination live runtime: message=%q", m.message)
		}
	})
}

func TestInboxTransferUILiveAgentProcessOnLaterDestinationCardBlocks(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Done\n- [ ] Existing\n- [ ] Later\n")
	original := readFile(t, boardPath)
	m := newLegacyTestModel(t, Options{})
	addInboxCapture(t, m, "Reading", time.Unix(1, 0))
	seedTransferBoard(t, m, boardPath, "Board", true, true)
	laterBoard := markdown.ParseBoard(original)
	laterItem := laterBoard.Columns[0].Cards[1]
	laterTarget := agents.Target{CardID: m.boardCardIdentityForPath(boardPath), ItemID: &laterItem.ID}
	m.agentRuntimes["fixture-inbox-destination"] = &agentRuntime{spec: agentSpec{
		Target: laterTarget, Title: laterItem.Text, Kind: "board", Path: boardPath, BoardItemID: laterItem.ID,
	}}
	openInboxForTest(m)
	startInboxTransfer(t, m, "m")
	typeText(m, "1")
	typeText(m, "1")
	if readFile(t, boardPath) != original || len(m.ws.ActiveInbox()) != 1 {
		t.Fatal("Inbox-to-board transfer changed state despite destination live runtime")
	}
	if !strings.Contains(strings.ToLower(m.message), "blocked") || !strings.Contains(strings.ToLower(m.message), "active agent") {
		t.Fatalf("Inbox-to-board message = %q", m.message)
	}
}

func testBoardRunForUI(path string, itemID int, active bool) automation.Run {
	state := automation.RunSucceeded
	if active {
		state = automation.RunStarted
	}
	canonical, err := canonicalPath(path)
	if err != nil {
		canonical = path
	}
	cardKey := "board:" + canonical + "#" + strconv.Itoa(itemID)
	return automation.Run{
		ID: "run-later-ui", RuleID: "build", RuleName: "Build", CardKey: cardKey,
		ColumnID: "board:" + canonical + "#3", Event: automation.EventAdded, State: state,
		Completion: automation.CompletionT3Tracked, StartedAt: time.Unix(1, 0),
	}
}

func TestInboxTransferUIAllowsOrphanedDestinationAgentState(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Done\n\n\n- [ ] Existing\n")
	m := newLegacyTestModel(t, Options{})
	addInboxCapture(t, m, "Reading", time.Unix(1, 0))
	seedTransferBoard(t, m, boardPath, "Board", true, true)
	board := markdown.ParseBoard(readFile(t, boardPath))
	orphanID := board.Columns[0].ID + 1
	orphan := agents.Target{CardID: m.boardCardIdentityForPath(boardPath), ItemID: &orphanID}
	m.ws.AgentState.AddJoinPrompt(orphan, "spec", "stale join")
	m.ws.AgentState.NewSession(orphan, agents.ProviderCodex, "stale-conversation", "Deleted card")
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	openInboxForTest(m)
	startInboxTransfer(t, m, "m")
	typeText(m, "1")
	typeText(m, "1")
	if !strings.Contains(m.message, "Moved") || strings.Contains(strings.ToLower(m.message), "blocked") {
		t.Fatalf("Inbox-to-board message = %q", m.message)
	}
	updated := readFile(t, boardPath)
	if !strings.Contains(updated, "- [ ] Reading") || strings.Contains(strings.ToLower(updated), "blocked") {
		t.Fatalf("board after transfer:\n%s", updated)
	}
	reloaded, err := workspace.Load(m.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reloaded.AgentState.Targets[orphan.Key()]; ok {
		t.Fatalf("orphaned state remained after transfer: %#v", reloaded.AgentState.Targets)
	}
}
