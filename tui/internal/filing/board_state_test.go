package filing

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crow/tui/internal/agents"
	"crow/tui/internal/automation"
	"crow/tui/internal/capture"
	"crow/tui/internal/handoff"
	"crow/tui/internal/linkage"
	"crow/tui/internal/markdown"
	"crow/tui/internal/workspace"
)

func intRef(value int) *int {
	copied := value
	return &copied
}

func testBoardTarget(path string, itemID int) agents.Target {
	return agents.Target{CardID: "board:" + boardIdentityPath(path), ItemID: intRef(itemID)}
}

func testBoardRun(path string, itemID int, active bool) automation.Run {
	state := automation.RunSucceeded
	if active {
		state = automation.RunStarted
	}
	return automation.Run{
		ID: "run-" + boardIdentityPath(path) + "-" + string(rune('a'+itemID%26)), RuleID: "build", RuleName: "Build",
		CardKey:  handoff.BoardKey(boardIdentityPath(path), itemID),
		ColumnID: handoff.BoardKey(boardIdentityPath(path), 3),
		Event:    automation.EventAdded, State: state, Completion: automation.CompletionT3Tracked,
		StartedAt: time.Unix(1, 0),
	}
}

func TestMoveBoardCardBlocksLaterSourceCardStateAndRuns(t *testing.T) {
	for _, kind := range []string{"agent", "automation", "draft"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			workspacePath := filepath.Join(dir, "workspace.json")
			sourcePath := filepath.Join(dir, "Source.md")
			destinationPath := filepath.Join(dir, "Destination.md")
			source := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Moving\n- [ ] Same\n- [ ] Same\n"
			destination := "---\nkanban-plugin: board\n---\n## Done\n- [ ] Existing\n"
			if err := os.WriteFile(sourcePath, []byte(source), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(destinationPath, []byte(destination), 0o600); err != nil {
				t.Fatal(err)
			}
			ws := workspace.New()
			later := testBoardTarget(sourcePath, 6) // second duplicate title, later line
			switch kind {
			case "agent":
				ws.AgentState.AddJoinPrompt(later, "Spec", "later join")
				ws.AgentState.NewSession(later, agents.ProviderCodex, "later-conversation", "Same")
			case "automation":
				ws.Automation.AppendRuns(testBoardRun(sourcePath, 6, true))
			case "draft":
				ws.AddDraft(workspace.Draft{
					ID: "draft-later", TargetPath: sourcePath, DraftPath: filepath.Join(dir, "draft.md"),
					TargetKind: "board", TargetText: "Same", ItemID: 6,
				})
			}
			if err := ws.Save(workspacePath); err != nil {
				t.Fatal(err)
			}
			// The destination also has a later card; neither later card may shift
			// with task-scoped state still keyed by its old line position.
			_, err := MoveBoardCard(ws, workspacePath, BoardMoveRequest{
				SourcePath: sourcePath, SourceRevision: mustSnapshot(t, sourcePath).Revision, SourceItemID: 4,
				DestinationPath: destinationPath, DestinationRevision: mustSnapshot(t, destinationPath).Revision,
				DestinationColumnIndex: 0, Now: time.Unix(10, 0),
			}, nil, BoardMoveHooks{})
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), "blocked") {
				t.Fatalf("later source card state did not block move: err=%v", err)
			}
			if got := read(t, sourcePath); got != source {
				t.Fatalf("blocked move changed source:\n%s", got)
			}
			if got := read(t, destinationPath); got != destination {
				t.Fatalf("blocked move changed destination:\n%s", got)
			}
			reloaded, err := workspace.Load(workspacePath)
			if err != nil {
				t.Fatal(err)
			}
			if len(reloaded.PendingBoardTransfers) != 0 {
				t.Fatalf("blocked move left journal: %#v", reloaded.PendingBoardTransfers)
			}
			switch kind {
			case "agent":
				if len(reloaded.AgentState.Joins(later).Items) != 1 || len(reloaded.AgentState.Sessions(later)) != 1 {
					t.Fatalf("later card agent state changed: %#v", reloaded.AgentState.Targets)
				}
			case "automation":
				if len(reloaded.Automation.RunsForCard(later.Key())) != 1 {
					t.Fatalf("later card automation run changed: %#v", reloaded.Automation.Runs)
				}
			case "draft":
				found := false
				for _, draft := range reloaded.Drafts {
					if draft.ID == "draft-later" && draft.ItemID == 6 {
						found = true
					}
				}
				if !found {
					t.Fatalf("later card draft changed: %#v", reloaded.Drafts)
				}
			}
		})
	}
}

func TestMoveBoardCardBlocksLaterDestinationCardStateRunsAndDrafts(t *testing.T) {
	for _, kind := range []string{"agent", "automation", "draft"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			workspacePath := filepath.Join(dir, "workspace.json")
			sourcePath := filepath.Join(dir, "Source.md")
			destinationPath := filepath.Join(dir, "Destination.md")
			source := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Moving\n"
			destination := "---\nkanban-plugin: board\n---\n## Done\n- [ ] Existing\n- [ ] Later\n"
			if err := os.WriteFile(sourcePath, []byte(source), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(destinationPath, []byte(destination), 0o600); err != nil {
				t.Fatal(err)
			}
			ws := workspace.New()
			later := testBoardTarget(destinationPath, 5)
			switch kind {
			case "agent":
				ws.AgentState.AddJoinPrompt(later, "Spec", "destination join")
				ws.AgentState.NewSession(later, agents.ProviderCodex, "destination-conversation", "Later")
			case "automation":
				ws.Automation.AppendRuns(testBoardRun(destinationPath, 5, true))
			case "draft":
				ws.AddDraft(workspace.Draft{
					ID: "draft-destination", TargetPath: destinationPath, DraftPath: filepath.Join(dir, "draft.md"),
					TargetKind: "board", TargetText: "Later", ItemID: 5,
				})
			}
			if err := ws.Save(workspacePath); err != nil {
				t.Fatal(err)
			}
			_, err := MoveBoardCard(ws, workspacePath, BoardMoveRequest{
				SourcePath: sourcePath, SourceRevision: mustSnapshot(t, sourcePath).Revision, SourceItemID: 4,
				DestinationPath: destinationPath, DestinationRevision: mustSnapshot(t, destinationPath).Revision,
				DestinationColumnIndex: 0, Now: time.Unix(10, 0),
			}, nil, BoardMoveHooks{})
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), "blocked") {
				t.Fatalf("later destination card state did not block move: err=%v", err)
			}
			if got := read(t, sourcePath); got != source {
				t.Fatalf("blocked move changed source:\n%s", got)
			}
			if got := read(t, destinationPath); got != destination {
				t.Fatalf("blocked move changed destination:\n%s", got)
			}
			reloaded, err := workspace.Load(workspacePath)
			if err != nil {
				t.Fatal(err)
			}
			if len(reloaded.PendingBoardTransfers) != 0 {
				t.Fatalf("blocked move left journal: %#v", reloaded.PendingBoardTransfers)
			}
			switch kind {
			case "agent":
				if len(reloaded.AgentState.Joins(later).Items) != 1 || len(reloaded.AgentState.Sessions(later)) != 1 {
					t.Fatalf("later destination agent state changed: %#v", reloaded.AgentState.Targets)
				}
			case "automation":
				if len(reloaded.Automation.RunsForCard(later.Key())) != 1 {
					t.Fatalf("later destination automation run changed: %#v", reloaded.Automation.Runs)
				}
			case "draft":
				found := false
				for _, draft := range reloaded.Drafts {
					if draft.ID == "draft-destination" && draft.ItemID == 5 {
						found = true
					}
				}
				if !found {
					t.Fatalf("later destination draft changed: %#v", reloaded.Drafts)
				}
			}
		})
	}
}

func TestMoveBoardCardToInboxBlocksLaterSourceCardStateAndSelectedState(t *testing.T) {
	t.Run("later card", func(t *testing.T) {
		dir := t.TempDir()
		workspacePath := filepath.Join(dir, "workspace.json")
		sourcePath := filepath.Join(dir, "Source.md")
		source := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Moving\n- [ ] Later\n"
		if err := os.WriteFile(sourcePath, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
		ws := workspace.New()
		later := testBoardTarget(sourcePath, 5)
		ws.AgentState.AddJoinPrompt(later, "Spec", "later join")
		ws.AgentState.NewSession(later, agents.ProviderCodex, "later-conversation", "Later")
		ws.Automation.AppendRuns(testBoardRun(sourcePath, 5, true))
		if err := ws.Save(workspacePath); err != nil {
			t.Fatal(err)
		}
		_, err := MoveBoardCard(ws, workspacePath, BoardMoveRequest{
			SourcePath: sourcePath, SourceRevision: mustSnapshot(t, sourcePath).Revision, SourceItemID: 4,
			Now: time.Unix(10, 0),
		}, nil, BoardMoveHooks{})
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "blocked") {
			t.Fatalf("later source state did not block Move to Inbox: err=%v", err)
		}
		if got := read(t, sourcePath); got != source {
			t.Fatalf("blocked Move to Inbox changed source:\n%s", got)
		}
		reloaded, err := workspace.Load(workspacePath)
		if err != nil {
			t.Fatal(err)
		}
		if len(reloaded.ActiveInbox()) != 0 || len(reloaded.PendingBoardTransfers) != 0 {
			t.Fatalf("blocked Move to Inbox wrote Inbox/journal: inbox=%#v pending=%#v", reloaded.ActiveInbox(), reloaded.PendingBoardTransfers)
		}
		if len(reloaded.AgentState.Joins(later).Items) != 1 || len(reloaded.AgentState.Sessions(later)) != 1 ||
			len(reloaded.Automation.RunsForCard(later.Key())) != 1 {
			t.Fatalf("later source state changed: agent=%#v runs=%#v", reloaded.AgentState.Targets, reloaded.Automation.Runs)
		}
	})

	t.Run("selected plain task", func(t *testing.T) {
		dir := t.TempDir()
		workspacePath := filepath.Join(dir, "workspace.json")
		sourcePath := filepath.Join(dir, "Source.md")
		source := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Moving\n- [ ] Keep\n"
		if err := os.WriteFile(sourcePath, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
		ws := workspace.New()
		selected := testBoardTarget(sourcePath, 4)
		ws.AgentState.NewSession(selected, agents.ProviderCodex, "selected-conversation", "Moving")
		if err := ws.Save(workspacePath); err != nil {
			t.Fatal(err)
		}
		_, err := MoveBoardCard(ws, workspacePath, BoardMoveRequest{
			SourcePath: sourcePath, SourceRevision: mustSnapshot(t, sourcePath).Revision, SourceItemID: 4,
			State: BoardMoveState{SourceAgentKey: selected.Key()},
			Now:   time.Unix(10, 0),
		}, nil, BoardMoveHooks{})
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "blocked") {
			t.Fatalf("selected task state did not block Move to Inbox: err=%v", err)
		}
		if got := read(t, sourcePath); got != source {
			t.Fatalf("blocked Move to Inbox changed source:\n%s", got)
		}
		reloaded, err := workspace.Load(workspacePath)
		if err != nil {
			t.Fatal(err)
		}
		if len(reloaded.ActiveInbox()) != 0 || len(reloaded.PendingBoardTransfers) != 0 {
			t.Fatalf("blocked Move to Inbox wrote Inbox/journal: inbox=%#v pending=%#v", reloaded.ActiveInbox(), reloaded.PendingBoardTransfers)
		}
		if len(reloaded.AgentState.Sessions(selected)) != 1 {
			t.Fatalf("selected task state changed: %#v", reloaded.AgentState.Targets)
		}
	})
}

func TestInboxToBoardBlocksWhenLaterDestinationCardHasStateOrRun(t *testing.T) {
	for _, kind := range []string{"agent", "automation"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			workspacePath := filepath.Join(dir, "workspace.json")
			boardPath := filepath.Join(dir, "Board.md")
			original := "---\nkanban-plugin: board\n---\n## Done\n- [ ] Existing\n- [ ] Later\n"
			if err := os.WriteFile(boardPath, []byte(original), 0o600); err != nil {
				t.Fatal(err)
			}
			ws := workspace.New()
			item := ws.CommitCapture(capture.Request{Title: "Reading", Body: "Body"}, "Reading", "", nil, nil, time.Unix(1, 0))
			later := testBoardTarget(boardPath, 5)
			switch kind {
			case "agent":
				ws.AgentState.AddJoinPrompt(later, "Spec", "later join")
				ws.AgentState.NewSession(later, agents.ProviderCodex, "later-conversation", "Later")
			case "automation":
				ws.Automation.AppendRuns(testBoardRun(boardPath, 5, true))
			}
			if err := ws.Save(workspacePath); err != nil {
				t.Fatal(err)
			}
			_, err := ToBoardAtRevision(ws, workspacePath, item.ID, boardPath, 0, "", time.Unix(2, 0), mustSnapshot(t, boardPath).Revision)
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), "blocked") {
				t.Fatalf("later destination state did not block Inbox-to-board transfer: err=%v", err)
			}
			if got := read(t, boardPath); got != original {
				t.Fatalf("blocked Inbox transfer changed board:\n%s", got)
			}
			reloaded, err := workspace.Load(workspacePath)
			if err != nil {
				t.Fatal(err)
			}
			active, ok := reloaded.InboxItem(item.ID)
			if !ok || active.IsFiled() || active.PendingTransfer != nil || len(active.Copies) != 0 || len(reloaded.ActiveInbox()) != 1 {
				t.Fatalf("blocked Inbox transfer changed capture state: %#v pending=%#v", active, reloaded.ActiveInbox())
			}
			switch kind {
			case "agent":
				if len(reloaded.AgentState.Joins(later).Items) != 1 || len(reloaded.AgentState.Sessions(later)) != 1 {
					t.Fatalf("later destination agent state changed: %#v", reloaded.AgentState.Targets)
				}
			case "automation":
				if len(reloaded.Automation.RunsForCard(later.Key())) != 1 {
					t.Fatalf("later destination run changed: %#v", reloaded.Automation.Runs)
				}
			}
		})
	}
}

func TestBoardMoveRecoveryBlocksWhenLaterSourceStateExists(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	sourcePath := filepath.Join(dir, "Source.md")
	destinationPath := filepath.Join(dir, "Destination.md")
	source := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Moving\n- [ ] Later\n"
	destination := "---\nkanban-plugin: board\n---\n## Done\n- [ ] Existing\n"
	if err := os.WriteFile(sourcePath, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destinationPath, []byte(destination), 0o600); err != nil {
		t.Fatal(err)
	}
	sourceSnapshot := mustSnapshot(t, sourcePath)
	destinationSnapshot := mustSnapshot(t, destinationPath)
	block, err := markdown.TaskMarkdown(source, 4)
	if err != nil {
		t.Fatal(err)
	}
	removed, err := markdown.RemoveTask(source, 4)
	if err != nil {
		t.Fatal(err)
	}
	updatedDest, err := markdown.InsertTaskBlock(destination, 3, block)
	if err != nil {
		t.Fatal(err)
	}
	insertedBlock, err := markdown.TaskMarkdown(updatedDest, 4)
	if err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	later := testBoardTarget(sourcePath, 5)
	ws.AgentState.NewSession(later, agents.ProviderCodex, "later-conversation", "Later")
	ws.AddBoardTransfer(workspace.BoardTransfer{
		ID: "recovery-later-state", Kind: BoardMoveKindBoard,
		SourcePath: sourcePath, SourceColumnID: 2, SourceColumnTitle: "To do", SourceItemID: 4,
		SourceCardText: "Moving", SourceReviewedRevision: sourceSnapshot.Revision.String(),
		SourcePlannedRevision: sha256String(removed), SourceTaskHash: sha256String(block),
		DestinationPath: destinationPath, DestinationColumnID: 3, DestinationColumnTitle: "Done",
		DestinationColumnOccurrence: 1, DestinationItemID: 4,
		DestinationReviewedRevision: destinationSnapshot.Revision.String(),
		DestinationPlannedRevision:  sha256String(updatedDest),
		DestinationTaskHash:         sha256String(insertedBlock),
		CreatedAt:                   linkage.Time{Time: time.Unix(10, 0)},
	})
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	// The destination write committed, then the process stopped before removing
	// the source. The later source card's state must not be renumbered silently.
	if err := os.WriteFile(destinationPath, []byte(updatedDest), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	outcomes := ReconcileBoardTransfers(loaded, workspacePath, "", nil, BoardMoveHooks{}, time.Unix(11, 0))
	if len(outcomes) != 1 || outcomes[0].Err == nil || outcomes[0].Cleared {
		t.Fatalf("recovery outcomes = %#v, want blocked review error", outcomes)
	}
	if !strings.Contains(strings.ToLower(outcomes[0].Err.Error()), "state") && !strings.Contains(strings.ToLower(outcomes[0].Err.Error()), "blocked") {
		t.Fatalf("recovery error = %v, want state/blocked explanation", outcomes[0].Err)
	}
	if got := read(t, sourcePath); got != source {
		t.Fatalf("blocked recovery changed source:\n%s", got)
	}
	if got := read(t, destinationPath); got != updatedDest {
		t.Fatalf("blocked recovery duplicated or rewrote destination:\n%s", got)
	}
	final, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(final.PendingBoardTransfers) != 1 {
		t.Fatalf("blocked recovery dropped journal: %#v", final.PendingBoardTransfers)
	}
	if len(final.AgentState.Sessions(later)) != 1 {
		t.Fatalf("blocked recovery changed later state: %#v", final.AgentState.Targets)
	}
}

func boardColumnIDForTest(t *testing.T, text, title string) int {
	t.Helper()
	for _, column := range markdown.ParseBoard(text).Columns {
		if column.Title == title {
			return column.ID
		}
	}
	t.Fatalf("column %q not found in %q", title, text)
	return 0
}

func boardCardIDForTest(t *testing.T, text, cardText string) int {
	t.Helper()
	for _, column := range markdown.ParseBoard(text).Columns {
		for _, card := range column.Cards {
			if card.Text == cardText {
				return card.ID
			}
		}
	}
	t.Fatalf("card %q not found in %q", cardText, text)
	return 0
}

func completedRun(id, path string, columnID, itemID int) automation.Run {
	return automation.Run{
		ID: id, RuleID: "build", RuleName: "Build",
		CardKey:  handoff.BoardKey(boardIdentityPath(path), itemID),
		ColumnID: handoff.BoardKey(boardIdentityPath(path), columnID),
		Event:    automation.EventAdded, State: automation.RunSucceeded, Completion: automation.CompletionT3Tracked,
		StartedAt: time.Unix(1, 0),
	}
}

func runByIDForTest(t *testing.T, ws *workspace.Workspace, id string) automation.Run {
	t.Helper()
	for _, run := range ws.Automation.Runs {
		if run.ID == id {
			return run
		}
	}
	t.Fatalf("run %q missing from %#v", id, ws.Automation.Runs)
	return automation.Run{}
}

func TestBoardMoveRemapsShiftedAutomationHistoryOnBothBoards(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	sourcePath := filepath.Join(dir, "Source.md")
	destinationPath := filepath.Join(dir, "Destination.md")
	source := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Moving\n- [ ] Later\n## After\n- [ ] Tail\n"
	destination := "---\nkanban-plugin: board\n---\n## Done\n- [ ] Existing\n- [ ] LaterDest\n## LaterCol\n- [ ] TailDest\n"
	if err := os.WriteFile(sourcePath, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destinationPath, []byte(destination), 0o600); err != nil {
		t.Fatal(err)
	}
	sourceBoard := markdown.ParseBoard(source)
	destinationBoard := markdown.ParseBoard(destination)
	sourceIDs := map[string]int{}
	for _, column := range sourceBoard.Columns {
		for _, card := range column.Cards {
			sourceIDs[card.Text] = card.ID
		}
	}
	destIDs := map[string]int{}
	for _, column := range destinationBoard.Columns {
		for _, card := range column.Cards {
			destIDs[card.Text] = card.ID
		}
	}
	ws := workspace.New()
	ws.Automation.AppendRuns(
		completedRun("selected", sourcePath, boardColumnIDForTest(t, source, "To do"), sourceIDs["Moving"]),
		completedRun("source-later", sourcePath, boardColumnIDForTest(t, source, "To do"), sourceIDs["Later"]),
		completedRun("source-tail", sourcePath, boardColumnIDForTest(t, source, "After"), sourceIDs["Tail"]),
		completedRun("dest-existing", destinationPath, boardColumnIDForTest(t, destination, "Done"), destIDs["Existing"]),
		completedRun("dest-later", destinationPath, boardColumnIDForTest(t, destination, "Done"), destIDs["LaterDest"]),
		completedRun("dest-tail", destinationPath, boardColumnIDForTest(t, destination, "LaterCol"), destIDs["TailDest"]),
	)
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	result, err := MoveBoardCard(ws, workspacePath, BoardMoveRequest{
		SourcePath: sourcePath, SourceRevision: mustSnapshot(t, sourcePath).Revision, SourceItemID: sourceIDs["Moving"],
		DestinationPath: destinationPath, DestinationRevision: mustSnapshot(t, destinationPath).Revision,
		DestinationColumnIndex: 0, Now: time.Unix(10, 0),
		State: BoardMoveState{
			SourceAutomationKey:      handoff.BoardKey(boardIdentityPath(sourcePath), sourceIDs["Moving"]),
			DestinationAutomationKey: handoff.BoardKey(boardIdentityPath(destinationPath), boardColumnIDForTest(t, destination, "Done")+1),
		},
	}, nil, BoardMoveHooks{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Incomplete || result.SourcePath == "" || !result.DestinationCommitted || !result.SourceRemoved {
		t.Fatalf("result = %#v", result)
	}
	sourceAfter := read(t, sourcePath)
	destinationAfter := read(t, destinationPath)
	reloaded, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.PendingBoardTransfers) != 0 {
		t.Fatalf("journal left after remap: %#v", reloaded.PendingBoardTransfers)
	}
	// Source later card and later column heading both shifted upward by one.
	sourceLater := boardCardIDForTest(t, sourceAfter, "Later")
	sourceTail := boardCardIDForTest(t, sourceAfter, "Tail")
	sourceAfterCol := boardColumnIDForTest(t, sourceAfter, "After")
	if sourceLater != sourceIDs["Later"]-1 || sourceTail != sourceIDs["Tail"]-1 || sourceAfterCol != boardColumnIDForTest(t, source, "After")-1 {
		t.Fatalf("source shifted ids unexpectedly: later=%d tail=%d afterCol=%d", sourceLater, sourceTail, sourceAfterCol)
	}
	// Destination existing/Later/Tail cards and later column shifted downward by one.
	destExisting := boardCardIDForTest(t, destinationAfter, "Existing")
	destLater := boardCardIDForTest(t, destinationAfter, "LaterDest")
	destTail := boardCardIDForTest(t, destinationAfter, "TailDest")
	destLaterCol := boardColumnIDForTest(t, destinationAfter, "LaterCol")
	destDone := boardColumnIDForTest(t, destinationAfter, "Done")
	inserted := boardCardIDForTest(t, destinationAfter, "Moving")
	if inserted != destDone+1 {
		t.Fatalf("inserted card id = %d, want top of Done %d", inserted, destDone+1)
	}
	if destExisting != destIDs["Existing"]+1 || destLater != destIDs["LaterDest"]+1 || destTail != destIDs["TailDest"]+1 ||
		destLaterCol != boardColumnIDForTest(t, destination, "LaterCol")+1 {
		t.Fatalf("destination shifted ids unexpectedly: existing=%d later=%d tail=%d col=%d", destExisting, destLater, destTail, destLaterCol)
	}
	checks := map[string]struct {
		path, column string
		item         int
	}{
		"selected":      {destinationPath, destinationPath, inserted},
		"source-later":  {sourcePath, sourcePath, sourceLater},
		"source-tail":   {sourcePath, sourcePath, sourceTail},
		"dest-existing": {destinationPath, destinationPath, destExisting},
		"dest-later":    {destinationPath, destinationPath, destLater},
		"dest-tail":     {destinationPath, destinationPath, destTail},
	}
	columnIDs := map[string]int{
		"selected":      destDone,
		"source-later":  boardColumnIDForTest(t, sourceAfter, "To do"),
		"source-tail":   sourceAfterCol,
		"dest-existing": destDone,
		"dest-later":    destDone,
		"dest-tail":     destLaterCol,
	}
	for id, want := range checks {
		run := runByIDForTest(t, reloaded, id)
		if wantKey := handoff.BoardKey(boardIdentityPath(want.path), want.item); run.CardKey != wantKey {
			t.Errorf("run %s CardKey = %q, want %q", id, run.CardKey, wantKey)
		}
		if wantCol := handoff.BoardKey(boardIdentityPath(want.column), columnIDs[id]); run.ColumnID != wantCol {
			t.Errorf("run %s ColumnID = %q, want %q", id, run.ColumnID, wantCol)
		}
	}
}

func TestInboxToBoardRemapsShiftedAutomationHistoryOnDestination(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	boardPath := filepath.Join(dir, "Board.md")
	original := "---\nkanban-plugin: board\n---\n## Done\n- [ ] Existing\n- [ ] Later\n## LaterCol\n- [ ] Tail\n"
	if err := os.WriteFile(boardPath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	board := markdown.ParseBoard(original)
	itemIDs := map[string]int{}
	for _, column := range board.Columns {
		for _, card := range column.Cards {
			itemIDs[card.Text] = card.ID
		}
	}
	ws := workspace.New()
	item := ws.CommitCapture(capture.Request{Title: "Reading", Body: "Selected"}, "Reading", "", nil, nil, time.Unix(1, 0))
	ws.Automation.AppendRuns(
		completedRun("dest-later", boardPath, boardColumnIDForTest(t, original, "Done"), itemIDs["Later"]),
		completedRun("dest-tail", boardPath, boardColumnIDForTest(t, original, "LaterCol"), itemIDs["Tail"]),
	)
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	result, err := ToBoardAtRevision(ws, workspacePath, item.ID, boardPath, 0, "", time.Unix(2, 0), mustSnapshot(t, boardPath).Revision)
	if err != nil {
		t.Fatal(err)
	}
	if result.BoardItemID == nil {
		t.Fatalf("result = %#v", result)
	}
	after := read(t, boardPath)
	inserted := boardCardIDForTest(t, after, "Reading")
	later := boardCardIDForTest(t, after, "Later")
	tail := boardCardIDForTest(t, after, "Tail")
	laterCol := boardColumnIDForTest(t, after, "LaterCol")
	doneCol := boardColumnIDForTest(t, after, "Done")
	if inserted != doneCol+1 || later != itemIDs["Later"]+2 || tail != itemIDs["Tail"]+2 ||
		laterCol != boardColumnIDForTest(t, original, "LaterCol")+2 {
		t.Fatalf("board shift unexpected: inserted=%d later=%d tail=%d laterCol=%d after=%q", inserted, later, tail, laterCol, after)
	}
	reloaded, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	laterRun := runByIDForTest(t, reloaded, "dest-later")
	if laterRun.CardKey != handoff.BoardKey(boardIdentityPath(boardPath), later) ||
		laterRun.ColumnID != handoff.BoardKey(boardIdentityPath(boardPath), doneCol) {
		t.Fatalf("dest-later run = %#v", laterRun)
	}
	tailRun := runByIDForTest(t, reloaded, "dest-tail")
	if tailRun.CardKey != handoff.BoardKey(boardIdentityPath(boardPath), tail) ||
		tailRun.ColumnID != handoff.BoardKey(boardIdentityPath(boardPath), laterCol) {
		t.Fatalf("dest-tail run = %#v", tailRun)
	}
}

func TestBoardMoveRecoveryRemapsShiftedAutomationHistory(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	sourcePath := filepath.Join(dir, "Source.md")
	destinationPath := filepath.Join(dir, "Destination.md")
	source := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Moving\n- [ ] Later\n"
	destination := "---\nkanban-plugin: board\n---\n## Done\n- [ ] Existing\n- [ ] LaterDest\n"
	if err := os.WriteFile(sourcePath, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destinationPath, []byte(destination), 0o600); err != nil {
		t.Fatal(err)
	}
	block, err := markdown.TaskMarkdown(source, 4)
	if err != nil {
		t.Fatal(err)
	}
	removed, err := markdown.RemoveTask(source, 4)
	if err != nil {
		t.Fatal(err)
	}
	updatedDest, err := markdown.InsertTaskBlock(destination, 3, block)
	if err != nil {
		t.Fatal(err)
	}
	insertedBlock, err := markdown.TaskMarkdown(updatedDest, 4)
	if err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	sourceLater := testBoardTarget(sourcePath, 5)
	destLater := testBoardTarget(destinationPath, 5)
	ws.Automation.AppendRuns(
		completedRun("source-later", sourcePath, boardColumnIDForTest(t, source, "To do"), 5),
		completedRun("dest-later", destinationPath, boardColumnIDForTest(t, destination, "Done"), 5),
	)
	ws.AddBoardTransfer(workspace.BoardTransfer{
		ID: "recovery-remap", Kind: BoardMoveKindBoard,
		SourcePath: sourcePath, SourceColumnID: 2, SourceColumnTitle: "To do", SourceItemID: 4,
		SourceCardText: "Moving", SourceReviewedRevision: mustSnapshot(t, sourcePath).Revision.String(),
		SourcePlannedRevision: sha256String(removed), SourceTaskHash: sha256String(block), SourceRemovedLines: 1,
		DestinationPath: destinationPath, DestinationColumnID: 3, DestinationColumnTitle: "Done",
		DestinationColumnOccurrence: 1, DestinationItemID: 4,
		DestinationReviewedRevision: mustSnapshot(t, destinationPath).Revision.String(),
		DestinationPlannedRevision:  sha256String(updatedDest),
		DestinationTaskHash:         sha256String(insertedBlock),
		DestinationInsertedLines:    1,
		CreatedAt:                   linkage.Time{Time: time.Unix(10, 0)},
	})
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destinationPath, []byte(updatedDest), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	outcomes := ReconcileBoardTransfers(loaded, workspacePath, "", nil, BoardMoveHooks{}, time.Unix(11, 0))
	if len(outcomes) != 1 || outcomes[0].Err != nil || !outcomes[0].Result.Recovered {
		t.Fatalf("recovery outcomes = %#v", outcomes)
	}
	sourceAfter := read(t, sourcePath)
	destinationAfter := read(t, destinationPath)
	final, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(final.PendingBoardTransfers) != 0 {
		t.Fatalf("journal left: %#v", final.PendingBoardTransfers)
	}
	sourceLaterID := boardCardIDForTest(t, sourceAfter, "Later")
	destLaterID := boardCardIDForTest(t, destinationAfter, "LaterDest")
	sourceRun := runByIDForTest(t, final, "source-later")
	if sourceRun.CardKey != handoff.BoardKey(boardIdentityPath(sourcePath), sourceLaterID) {
		t.Fatalf("source run CardKey = %q, want item %d (target %v)", sourceRun.CardKey, sourceLaterID, sourceLater)
	}
	destRun := runByIDForTest(t, final, "dest-later")
	if destRun.CardKey != handoff.BoardKey(boardIdentityPath(destinationPath), destLaterID) {
		t.Fatalf("dest run CardKey = %q, want item %d (target %v)", destRun.CardKey, destLaterID, destLater)
	}
}

func TestInboxToBoardRecoveryRemapsShiftedAutomationHistory(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	boardPath := filepath.Join(dir, "Board.md")
	original := "---\nkanban-plugin: board\n---\n## Done\n- [ ] Existing\n- [ ] Later\n"
	if err := os.WriteFile(boardPath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot := mustSnapshot(t, boardPath)
	task := "Reading\nSelected"
	updated, err := markdown.InsertTask(original, 3, task)
	if err != nil {
		t.Fatal(err)
	}
	planned := sha256String(updated)
	ws := workspace.New()
	item := ws.CommitCapture(capture.Request{Title: "Reading", Body: "Selected"}, "Reading", "", nil, nil, time.Unix(1, 0))
	ws.Automation.AppendRuns(completedRun("dest-later", boardPath, boardColumnIDForTest(t, original, "Done"), 5))
	ws.InboxItems[0].PendingTransfer = &capture.PendingTransfer{
		ID: "pending-remap", Kind: "copy", BoardPath: boardPath,
		ColumnTitle: "Done", ColumnOccurrence: 1, ColumnID: 3,
		ReviewedRevision: snapshot.Revision.String(), PlannedRevision: planned,
		TaskText: task, InsertedLines: 2, CreatedAt: linkage.Time{Time: time.Unix(2, 0)},
	}
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(boardPath, []byte(updated), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := CopyToBoardAtRevision(ws, workspacePath, item.ID, boardPath, 0, "", time.Unix(3, 0), mustSnapshot(t, boardPath).Revision)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Recovered {
		t.Fatalf("result = %#v", result)
	}
	after := read(t, boardPath)
	laterID := boardCardIDForTest(t, after, "Later")
	reloaded, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	run := runByIDForTest(t, reloaded, "dest-later")
	if run.CardKey != handoff.BoardKey(boardIdentityPath(boardPath), laterID) {
		t.Fatalf("recovered run CardKey = %q, want item %d", run.CardKey, laterID)
	}
	loadedItem, _ := reloaded.InboxItem(item.ID)
	if loadedItem.PendingTransfer != nil || len(loadedItem.Copies) != 1 {
		t.Fatalf("recovered item = %#v", loadedItem)
	}
}

func TestBoardMoveBlocksWhileAnotherTransferTouchesEitherBoard(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	sourcePath := filepath.Join(dir, "Source.md")
	destinationPath := filepath.Join(dir, "Destination.md")
	source := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Moving\n"
	destination := "---\nkanban-plugin: board\n---\n## Done\n- [ ] Existing\n"
	if err := os.WriteFile(sourcePath, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destinationPath, []byte(destination), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	ws.AddBoardTransfer(workspace.BoardTransfer{
		ID: "other-pending", Kind: BoardMoveKindBoard,
		SourcePath: sourcePath, SourceReviewedRevision: "reviewed",
		SourcePlannedRevision: "planned", SourceTaskHash: "hash",
		DestinationPath: destinationPath, DestinationReviewedRevision: "reviewed",
		DestinationPlannedRevision: "planned", DestinationTaskHash: "hash",
		CreatedAt: linkage.Time{Time: time.Unix(1, 0)},
	})
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	_, err := MoveBoardCard(ws, workspacePath, BoardMoveRequest{
		SourcePath: sourcePath, SourceRevision: mustSnapshot(t, sourcePath).Revision, SourceItemID: 4,
		DestinationPath: destinationPath, DestinationRevision: mustSnapshot(t, destinationPath).Revision,
		DestinationColumnIndex: 0, Now: time.Unix(2, 0),
	}, nil, BoardMoveHooks{})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "blocked") || !strings.Contains(strings.ToLower(err.Error()), "interrupted") {
		t.Fatalf("pending transfer conflict error = %v", err)
	}
	if read(t, sourcePath) != source || read(t, destinationPath) != destination {
		t.Fatal("pending transfer conflict changed a board")
	}
	reloaded, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.PendingBoardTransfers) != 1 || reloaded.PendingBoardTransfers[0].ID != "other-pending" {
		t.Fatalf("pending journal changed: %#v", reloaded.PendingBoardTransfers)
	}
}

func TestMoveBoardCardToInboxRemapsLaterSourceAutomationHistory(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	sourcePath := filepath.Join(dir, "Source.md")
	source := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Moving\n- [ ] Later\n"
	if err := os.WriteFile(sourcePath, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	ws.Automation.AppendRuns(completedRun("source-later", sourcePath, boardColumnIDForTest(t, source, "To do"), 5))
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	result, err := MoveBoardCard(ws, workspacePath, BoardMoveRequest{
		SourcePath: sourcePath, SourceRevision: mustSnapshot(t, sourcePath).Revision, SourceItemID: 4,
		Now: time.Unix(10, 0),
	}, nil, BoardMoveHooks{})
	if err != nil {
		t.Fatal(err)
	}
	if result.InboxItem == nil || !result.SourceRemoved || result.Kind != BoardMoveKindInbox {
		t.Fatalf("result = %#v", result)
	}
	after := read(t, sourcePath)
	laterID := boardCardIDForTest(t, after, "Later")
	if laterID != 4 {
		t.Fatalf("later id = %d, want 4 after source removal", laterID)
	}
	reloaded, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	run := runByIDForTest(t, reloaded, "source-later")
	if run.CardKey != handoff.BoardKey(boardIdentityPath(sourcePath), laterID) {
		t.Fatalf("later run CardKey = %q, want item %d", run.CardKey, laterID)
	}
	if len(reloaded.ActiveInbox()) != 1 || len(reloaded.PendingBoardTransfers) != 0 {
		t.Fatalf("Inbox/journal = %#v / %#v", reloaded.ActiveInbox(), reloaded.PendingBoardTransfers)
	}
}

func TestMoveBoardCardToInboxBlocksSelectedAutomationHistory(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	sourcePath := filepath.Join(dir, "Source.md")
	source := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Moving\n- [ ] Keep\n"
	if err := os.WriteFile(sourcePath, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	ws.Automation.AppendRuns(completedRun("selected", sourcePath, boardColumnIDForTest(t, source, "To do"), 4))
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	_, err := MoveBoardCard(ws, workspacePath, BoardMoveRequest{
		SourcePath: sourcePath, SourceRevision: mustSnapshot(t, sourcePath).Revision, SourceItemID: 4,
		State: BoardMoveState{SourceAutomationKey: boardAutomationKey(sourcePath, 4)},
		Now:   time.Unix(10, 0),
	}, nil, BoardMoveHooks{})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "blocked") {
		t.Fatalf("selected automation history did not block Move to Inbox: err=%v", err)
	}
	if read(t, sourcePath) != source {
		t.Fatal("blocked Move to Inbox changed source")
	}
	reloaded, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.ActiveInbox()) != 0 || len(reloaded.PendingBoardTransfers) != 0 || len(reloaded.Automation.RunsForCard(boardAutomationKey(sourcePath, 4))) != 1 {
		t.Fatalf("blocked Move to Inbox changed state: inbox=%#v pending=%#v runs=%#v", reloaded.ActiveInbox(), reloaded.PendingBoardTransfers, reloaded.Automation.Runs)
	}
}

func TestInboxToBoardBlocksWhileAnotherTransferTouchesDestinationBoard(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	boardPath := filepath.Join(dir, "Board.md")
	original := "---\nkanban-plugin: board\n---\n## Done\n- [ ] Existing\n"
	if err := os.WriteFile(boardPath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	item := ws.CommitCapture(capture.Request{Title: "Reading", Body: "Selected"}, "Reading", "", nil, nil, time.Unix(1, 0))
	ws.AddBoardTransfer(workspace.BoardTransfer{
		ID: "other-pending", Kind: BoardMoveKindBoard,
		SourcePath: filepath.Join(dir, "Other.md"), SourceReviewedRevision: "reviewed",
		SourcePlannedRevision: "planned", SourceTaskHash: "hash",
		DestinationPath: boardPath, DestinationReviewedRevision: "reviewed",
		DestinationPlannedRevision: "planned", DestinationTaskHash: "hash",
		CreatedAt: linkage.Time{Time: time.Unix(1, 0)},
	})
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	_, err := CopyToBoardAtRevision(ws, workspacePath, item.ID, boardPath, 0, "", time.Unix(2, 0), mustSnapshot(t, boardPath).Revision)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "blocked") || !strings.Contains(strings.ToLower(err.Error()), "interrupted") {
		t.Fatalf("pending transfer conflict error = %v", err)
	}
	if read(t, boardPath) != original {
		t.Fatal("pending transfer conflict changed board")
	}
	reloaded, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	active, ok := reloaded.InboxItem(item.ID)
	if !ok || active.IsFiled() || active.PendingTransfer != nil || len(active.Copies) != 0 || len(reloaded.PendingBoardTransfers) != 1 {
		t.Fatalf("pending conflict changed Inbox/journal: item=%#v pending=%#v", active, reloaded.PendingBoardTransfers)
	}
}

func TestInboxToBoardIgnoresAndClearsOrphanedDestinationAgentState(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	boardPath := filepath.Join(dir, "Board.md")
	original := "---\nkanban-plugin: board\n---\n## Done\n\n\n- [ ] Existing\n"
	if err := os.WriteFile(boardPath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	board := markdown.ParseBoard(original)
	column := board.Columns[0]
	orphanID := column.ID + 1 // blank line, not a card; also the insertion target
	ws := workspace.New()
	item := ws.CommitCapture(capture.Request{Title: "Reading", Body: "Body"}, "Reading", "", nil, nil, time.Unix(1, 0))
	orphan := testBoardTarget(boardPath, orphanID)
	if !strings.Contains(orphan.Key(), "#") {
		t.Fatalf("orphan target key = %q", orphan.Key())
	}
	ws.AgentState.AddJoinPrompt(orphan, "spec", "stale join")
	ws.AgentState.NewSession(orphan, agents.ProviderCodex, "stale-conversation", "Deleted card")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	result, err := ToBoardAtRevision(ws, workspacePath, item.ID, boardPath, 0, "", time.Unix(2, 0), mustSnapshot(t, boardPath).Revision)
	if err != nil {
		t.Fatalf("orphaned destination state blocked Inbox-to-board transfer: %v", err)
	}
	if result.BoardItemID == nil || *result.BoardItemID != orphanID {
		t.Fatalf("inserted board item ID = %v, want %d", result.BoardItemID, orphanID)
	}
	updated := read(t, boardPath)
	if strings.Index(updated, "- [ ] Reading") < 0 || strings.Index(updated, "- [ ] Existing") < 0 {
		t.Fatalf("updated board missing inserted or existing card:\n%s", updated)
	}
	reloaded, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reloaded.AgentState.Targets[orphan.Key()]; ok {
		t.Fatalf("orphaned state remained at destination insertion position: %#v", reloaded.AgentState.Targets)
	}
	inserted := testBoardTarget(boardPath, orphanID)
	if len(reloaded.AgentState.Joins(inserted).Items) != 0 || len(reloaded.AgentState.Sessions(inserted)) != 0 {
		t.Fatalf("inserted card inherited orphaned state: joins=%#v sessions=%#v", reloaded.AgentState.Joins(inserted), reloaded.AgentState.Sessions(inserted))
	}
}

func TestBoardToBoardMoveIgnoresAndClearsOrphanedAgentStateOnBothBoards(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	sourcePath := filepath.Join(dir, "Source.md")
	destinationPath := filepath.Join(dir, "Destination.md")
	source := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Moving\n\n- [ ] Later\n"
	destination := "---\nkanban-plugin: board\n---\n## Done\n\n\n- [ ] Existing\n"
	if err := os.WriteFile(sourcePath, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destinationPath, []byte(destination), 0o600); err != nil {
		t.Fatal(err)
	}
	sourceBoard := markdown.ParseBoard(source)
	destinationBoard := markdown.ParseBoard(destination)
	sourceOrphanID := sourceBoard.Columns[0].Cards[0].ID + 1 // blank line after Moving
	destinationOrphanID := destinationBoard.Columns[0].ID + 1
	ws := workspace.New()
	sourceOrphan := testBoardTarget(sourcePath, sourceOrphanID)
	destinationOrphan := testBoardTarget(destinationPath, destinationOrphanID)
	ws.AgentState.AddJoinPrompt(sourceOrphan, "spec", "stale source join")
	ws.AgentState.AddJoinPrompt(destinationOrphan, "spec", "stale destination join")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	if _, err := MoveBoardCard(ws, workspacePath, BoardMoveRequest{
		SourcePath: sourcePath, SourceRevision: mustSnapshot(t, sourcePath).Revision,
		SourceItemID: sourceBoard.Columns[0].Cards[0].ID,
		DestinationPath: destinationPath, DestinationRevision: mustSnapshot(t, destinationPath).Revision,
		DestinationColumnIndex: 0, Now: time.Unix(10, 0),
	}, nil, BoardMoveHooks{}); err != nil {
		t.Fatalf("orphaned state blocked board-to-board move: %v", err)
	}
	reloaded, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reloaded.AgentState.Targets[sourceOrphan.Key()]; ok {
		t.Fatalf("source orphan state remained: %#v", reloaded.AgentState.Targets)
	}
	if _, ok := reloaded.AgentState.Targets[destinationOrphan.Key()]; ok {
		t.Fatalf("destination orphan state remained: %#v", reloaded.AgentState.Targets)
	}
}
