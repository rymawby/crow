package filing

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crow/tui/internal/capture"
	"crow/tui/internal/linkage"
	"crow/tui/internal/safeio"
	"crow/tui/internal/workspace"
)

func setupNoteMoveFixture(t *testing.T) (dir, vault, workspacePath, boardPath string, ws *workspace.Workspace, item capture.Item) {
	t.Helper()
	dir = t.TempDir()
	vault = filepath.Join(dir, "vault")
	inbox := filepath.Join(vault, "Inbox")
	if err := os.MkdirAll(inbox, 0o700); err != nil {
		t.Fatal(err)
	}
	boardPath = filepath.Join(vault, "Board.md")
	if err := os.WriteFile(boardPath, []byte("---\nkanban-plugin: board\n---\n## To do\n- [ ] Existing\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	workspacePath = filepath.Join(dir, "workspace.json")
	ws = workspace.New()
	ws.CaptureFolder = inbox
	ws.AddVault("v1", vault)
	note := filepath.Join(inbox, "Plan the launch.md")
	content := "---\ntitle: Plan the launch\norigin: Alfred\n---\n# Plan the launch\n\nLaunch details.\n"
	if err := os.WriteFile(note, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	item = ws.CommitCapture(capture.Request{Title: "Plan the launch", Origin: "Alfred", Body: "Launch details."}, "Plan the launch", note, nil, nil, time.Unix(1, 0))
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	return
}

func TestMoveOwnedInboxNoteMovesBesideBoardAndRewritesVaultReferences(t *testing.T) {
	_, vault, workspacePath, boardPath, ws, item := setupNoteMoveFixture(t)
	refPath := filepath.Join(vault, "Ref.md")
	ref := strings.Join([]string{
		"# Ref",
		"[[Plan the launch]]",
		"[[Plan the launch#Heading|alias]]",
		"![[Plan the launch]]",
		"[[Inbox/Plan the launch]]",
		"[relative](Inbox/Plan%20the%20launch.md#Frag)",
		"[[Unrelated]]",
		"",
	}, "\n")
	if err := os.WriteFile(refPath, []byte(ref), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := ToBoard(ws, workspacePath, item.ID, boardPath, 0, ws.CaptureFolder, time.Unix(2, 0))
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(vault, "Plan the launch.md")
	if _, err := os.Stat(filepath.Join(vault, "Inbox", "Plan the launch.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source note was not moved: %v", err)
	}
	if data, _ := os.ReadFile(dest); !strings.Contains(string(data), "Launch details.") {
		t.Fatalf("destination note = %q", data)
	}
	board := read(t, boardPath)
	if !strings.Contains(board, "## To do\n- [ ] [[Plan the launch]]\n- [ ] Existing") {
		t.Fatalf("board = %q", board)
	}
	updated := read(t, refPath)
	for _, want := range []string{
		"[[Plan the launch]]",
		"[[Plan the launch#Heading|alias]]",
		"![[Plan the launch]]",
		"[relative](Plan%20the%20launch.md#Frag)",
		"[[Unrelated]]",
	} {
		if !strings.Contains(updated, want) {
			t.Errorf("updated refs missing %q:\n%s", want, updated)
		}
	}
	if strings.Contains(updated, "Inbox/Plan the launch") || strings.Contains(updated, "Inbox/Plan%20the%20launch") {
		t.Fatalf("references still point at the old location:\n%s", updated)
	}
	if result.Item.DestinationLabel != "Board · To do" || len(ws.ActiveInbox()) != 0 {
		t.Fatalf("filed item = %#v active=%#v", result.Item, ws.ActiveInbox())
	}
}

func TestMoveLeavesExistingVaultNoteInPlaceAndCopyDuplicatesOnlyTheCard(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	if err := os.MkdirAll(vault, 0o700); err != nil {
		t.Fatal(err)
	}
	boardPath := filepath.Join(vault, "Board.md")
	if err := os.WriteFile(boardPath, []byte("---\nkanban-plugin: board\n---\n## Done\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(vault, "Existing.md")
	if err := os.WriteFile(existing, []byte("---\ntitle: Existing\n---\n# Existing\n\nEdit in place.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	workspacePath := filepath.Join(dir, "workspace.json")
	ws := workspace.New()
	ws.AddVault("v", vault)
	item := ws.CommitCapture(capture.Request{Title: "Existing"}, "Existing", existing, nil, nil, time.Unix(1, 0))
	ws.InboxItems[0].NoteKind = "existing"
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	copyResult, err := CopyToBoard(ws, workspacePath, item.ID, boardPath, 0, "", time.Unix(2, 0))
	if err != nil {
		t.Fatal(err)
	}
	if copyResult.Item.NotePath != existing {
		t.Fatalf("copy note path = %q", copyResult.Item.NotePath)
	}
	if _, err := os.Stat(existing); err != nil {
		t.Fatal(err)
	}
	if len(ws.ActiveInbox()) != 1 {
		t.Fatalf("copy changed active state: %#v", ws.ActiveInbox())
	}
	// Copying an owned note also leaves the original note in Inbox.
	ownedDir := filepath.Join(dir, "inbox")
	if err := os.MkdirAll(ownedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	owned := filepath.Join(ownedDir, "Owned.md")
	if err := os.WriteFile(owned, []byte("# Owned\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ws.CaptureFolder = ownedDir
	ownedItem := ws.CommitCapture(capture.Request{Title: "Owned"}, "Owned", owned, nil, nil, time.Unix(3, 0))
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	if _, err := CopyToBoard(ws, workspacePath, ownedItem.ID, boardPath, 0, ownedDir, time.Unix(4, 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(owned); err != nil {
		t.Fatalf("copying owned note moved it: %v", err)
	}
	board := read(t, boardPath)
	if !strings.Contains(board, "- [ ] [[Owned]]") || !strings.Contains(board, "- [ ] [[Existing]]") {
		t.Fatalf("copy board = %q", board)
	}
	// Moving the existing vault note leaves it in place and links it from the board.
	if _, err := ToBoard(ws, workspacePath, item.ID, boardPath, 0, "", time.Unix(5, 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(existing); err != nil {
		t.Fatalf("moving existing note moved it: %v", err)
	}
	if data, _ := os.ReadFile(existing); !strings.Contains(string(data), "Edit in place.") {
		t.Fatalf("existing note changed: %q", data)
	}
}

func TestCollisionReplaceMergeCreateNewAndCancel(t *testing.T) {
	setup := func(t *testing.T) (string, string, *workspace.Workspace, capture.Item) {
		dir := t.TempDir()
		vault := filepath.Join(dir, "vault")
		inbox := filepath.Join(vault, "Inbox")
		_ = os.MkdirAll(inbox, 0o700)
		boardPath := filepath.Join(vault, "Board.md")
		_ = os.WriteFile(boardPath, []byte("---\nkanban-plugin: board\n---\n## To do\n"), 0o600)
		existing := filepath.Join(vault, "Note.md")
		_ = os.WriteFile(existing, []byte("---\ntitle: Existing\nstatus: work\ncustom: old\n---\n# Existing\n\nExisting body.\n"), 0o600)
		note := filepath.Join(inbox, "Note.md")
		incoming := "---\ntitle: Incoming\nstatus: done\ncustom: new\nextra: kept\n---\n# Incoming\n\nIncoming body.\n"
		_ = os.WriteFile(note, []byte(incoming), 0o600)
		workspacePath := filepath.Join(dir, "workspace.json")
		ws := workspace.New()
		ws.CaptureFolder = inbox
		ws.AddVault("v", vault)
		item := ws.CommitCapture(capture.Request{Title: "Note"}, "Note", note, nil, nil, time.Unix(1, 0))
		_ = ws.Save(workspacePath)
		return vault, workspacePath, ws, item
	}
	// Collision without a choice errors and changes nothing.
	vault, workspacePath, ws, item := setup(t)
	boardPath := filepath.Join(vault, "Board.md")
	_, err := ToBoard(ws, workspacePath, item.ID, boardPath, 0, ws.CaptureFolder, time.Unix(2, 0))
	var collision *NoteCollisionError
	if !errors.As(err, &collision) {
		t.Fatalf("collision error = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(vault, "Inbox", "Note.md")); statErr != nil {
		t.Fatal("cancel/failed collision moved the source note")
	}
	if !strings.Contains(read(t, boardPath), "## To do\n") || strings.Contains(read(t, boardPath), "[[Note]]") {
		t.Fatalf("collision changed board: %q", read(t, boardPath))
	}
	// Replace uses the incoming note as destination.
	_, err = ToBoardWithOptions(ws, workspacePath, item.ID, boardPath, 0, ws.CaptureFolder, time.Unix(2, 0), MoveOptions{Collision: CollisionReplace})
	if err != nil {
		t.Fatal(err)
	}
	destText := read(t, filepath.Join(vault, "Note.md"))
	if !strings.Contains(destText, "Incoming body.") || strings.Contains(destText, "Existing body.") {
		t.Fatalf("replace destination = %q", destText)
	}
	if _, statErr := os.Stat(filepath.Join(vault, "Inbox", "Note.md")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatal("replace left source note")
	}

	// Merge prompts for each differing key and orders existing body, rule, incoming body.
	vault, workspacePath, ws, item = setup(t)
	boardPath = filepath.Join(vault, "Board.md")
	choices := map[string]string{"title": "existing", "status": "incoming", "custom": "merged value"}
	var prompts []string
	_, err = ToBoardWithOptions(ws, workspacePath, item.ID, boardPath, 0, ws.CaptureFolder, time.Unix(2, 0), MoveOptions{
		Collision: CollisionMerge,
		MergeResolver: func(key, existing, incoming string) (string, error) {
			prompts = append(prompts, key)
			choice := choices[key]
			if choice == "existing" {
				return existing, nil
			}
			if choice == "incoming" {
				return incoming, nil
			}
			return choice, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(prompts, ",") != "title,status,custom" {
		t.Fatalf("merge prompts = %v", prompts)
	}
	merged := read(t, filepath.Join(vault, "Note.md"))
	for _, want := range []string{"title: Existing", "status: done", "custom: merged value", "extra: kept", "Existing body.", "\n---\n", "Incoming body."} {
		if !strings.Contains(merged, want) {
			t.Errorf("merged note missing %q:\n%s", want, merged)
		}
	}
	if strings.Index(merged, "Existing body.") > strings.Index(merged, "Incoming body.") {
		t.Fatalf("merged body order wrong:\n%s", merged)
	}

	// Create new keeps existing note and links the unique new filename.
	vault, workspacePath, ws, item = setup(t)
	boardPath = filepath.Join(vault, "Board.md")
	refPath := filepath.Join(vault, "Ref.md")
	_ = os.WriteFile(refPath, []byte("# Ref\n[[Note]]\n"), 0o600)
	_, err = ToBoardWithOptions(ws, workspacePath, item.ID, boardPath, 0, ws.CaptureFolder, time.Unix(2, 0), MoveOptions{Collision: CollisionNew})
	if err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(vault, "Note.md")); !strings.Contains(got, "Existing body.") {
		t.Fatalf("create-new overwrote existing: %q", got)
	}
	if got := read(t, filepath.Join(vault, "Note 2.md")); !strings.Contains(got, "Incoming body.") {
		t.Fatalf("unique new note = %q", got)
	}
	if got := read(t, boardPath); !strings.Contains(got, "[[Note 2]]") {
		t.Fatalf("board link = %q", got)
	}
	if got := read(t, refPath); !strings.Contains(got, "[[Note 2]]") {
		t.Fatalf("reference was not rewritten to unique name: %q", got)
	}
}

func TestLinkRewritePreservesConcurrentObsidianEditsAndStopsOnInaccessibleVault(t *testing.T) {
	_, vault, workspacePath, boardTmp, ws, item := setupNoteMoveFixture(t)
	_ = boardTmp
	boardPath := filepath.Join(vault, "Board.md")
	refPath := filepath.Join(vault, "Ref.md")
	if err := os.WriteFile(refPath, []byte("# Ref\n[[Inbox/Plan the launch]]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	injected := false
	_, err := ToBoardWithOptions(ws, workspacePath, item.ID, boardPath, 0, ws.CaptureFolder, time.Unix(2, 0), MoveOptions{
		Collision: CollisionNew,
		BeforeLinkWrite: func(path string) {
			if boardIdentityPath(path) == boardIdentityPath(refPath) && !injected {
				injected = true
				// Obsidian concurrently edits another line and updates the link.
				_ = os.WriteFile(refPath, []byte("# Ref\nConcurrent note\n[[Plan the launch]]\n"), 0o600)
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	updated := read(t, refPath)
	if !strings.Contains(updated, "Concurrent note") {
		t.Fatalf("concurrent Obsidian edit was overwritten: %q", updated)
	}
	if strings.Count(updated, "[[Plan the launch]]") != 1 || strings.Contains(updated, "[[Inbox/Plan the launch]]") {
		t.Fatalf("concurrent link update was duplicated or stale: %q", updated)
	}

	// Inaccessible configured vault stops the move before changing anything.
	_, vault2, workspacePath2, _, ws2, item2 := setupNoteMoveFixture(t)
	boardPath2 := filepath.Join(vault2, "Board.md")
	ws2.Vaults = append(ws2.Vaults, workspace.Vault{ID: "gone", Path: filepath.Join(t.TempDir(), "missing")})
	if err := ws2.Save(workspacePath2); err != nil {
		t.Fatal(err)
	}
	beforeBoard := read(t, boardPath2)
	_, err = ToBoard(ws2, workspacePath2, item2.ID, boardPath2, 0, ws2.CaptureFolder, time.Unix(2, 0))
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "vault") {
		t.Fatalf("inaccessible vault error = %v", err)
	}
	if got := read(t, boardPath2); got != beforeBoard {
		t.Fatalf("board changed after inaccessible vault: %q", got)
	}
	if _, statErr := os.Stat(filepath.Join(vault2, "Inbox", "Plan the launch.md")); statErr != nil {
		t.Fatal("source note was moved despite inaccessible vault")
	}
}

func TestInjectedBoardFailureRollsBackNoteMoveAndLinks(t *testing.T) {
	_, vault, workspacePath, boardTmp, ws, item := setupNoteMoveFixture(t)
	_ = boardTmp
	boardPath := filepath.Join(vault, "Board.md")
	refPath := filepath.Join(vault, "Ref.md")
	originalRef := "# Ref\n[[Inbox/Plan the launch]]\n"
	if err := os.WriteFile(refPath, []byte(originalRef), 0o600); err != nil {
		t.Fatal(err)
	}
	originalBoard := read(t, boardPath)
	sourcePath := item.NotePath
	sourceContent := read(t, sourcePath)
	_, err := ToBoardWithOptions(ws, workspacePath, item.ID, boardPath, 0, ws.CaptureFolder, time.Unix(2, 0), MoveOptions{Collision: CollisionNew, BeforeBoardSave: func() error {
		return errors.New("injected board failure")
	}})
	if err == nil {
		t.Fatal("injected failure succeeded")
	}
	if got := read(t, boardPath); got != originalBoard {
		t.Fatalf("board changed after rollback: %q", got)
	}
	if got := read(t, sourcePath); got != sourceContent {
		t.Fatalf("source note lost or changed: %q", got)
	}
	if _, statErr := os.Stat(filepath.Join(vault, "Plan the launch.md")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("destination note left behind: %v", statErr)
	}
	if got := read(t, refPath); got != originalRef {
		t.Fatalf("references not rolled back: %q", got)
	}
	if len(ws.ActiveInbox()) != 1 || ws.ActiveInbox()[0].PendingTransfer != nil {
		t.Fatalf("Inbox state after rollback = %#v", ws.ActiveInbox())
	}
}

func TestRollbackWhenWorkspaceSaveFailsAfterBoardWrite(t *testing.T) {
	_, vault, workspacePath, _, ws, item := setupNoteMoveFixture(t)
	boardPath := filepath.Join(vault, "Board.md")
	refPath := filepath.Join(vault, "Ref.md")
	originalRef := "# Ref\n[[Inbox/Plan the launch]]\n"
	if err := os.WriteFile(refPath, []byte(originalRef), 0o600); err != nil {
		t.Fatal(err)
	}
	originalBoard := read(t, boardPath)
	sourcePath := item.NotePath
	sourceContent := read(t, sourcePath)
	// Another process updates the workspace after we reviewed it; the final
	// workspace save will fail after the board and note writes.
	_, err := ToBoardWithOptions(ws, workspacePath, item.ID, boardPath, 0, ws.CaptureFolder, time.Unix(2, 0), MoveOptions{
		BeforeBoardSave: func() error {
			other, loadErr := workspace.Load(workspacePath)
			if loadErr != nil {
				return loadErr
			}
			other.LastView = "Changed Elsewhere"
			return other.Save(workspacePath)
		},
	})
	if err == nil {
		t.Fatal("workspace conflict unexpectedly succeeded")
	}
	if got := read(t, boardPath); got != originalBoard {
		t.Fatalf("board was not restored: %q", got)
	}
	if _, statErr := os.Stat(filepath.Join(vault, "Plan the launch.md")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("moved destination was left behind: %v", statErr)
	}
	if got := read(t, sourcePath); got != sourceContent {
		t.Fatalf("source note was not restored: %q", got)
	}
	if got := read(t, refPath); got != originalRef {
		t.Fatalf("reference was not restored: %q", got)
	}
}

func TestUncommittedJournaledNoteMoveRollsBackThenRetriesWithoutDuplicates(t *testing.T) {
	_, vault, workspacePath, _, ws, item := setupNoteMoveFixture(t)
	boardPath := filepath.Join(vault, "Board.md")
	refPath := filepath.Join(vault, "Ref.md")
	beforeRef := "# Ref\n[[Inbox/Plan the launch]]\n"
	afterRef := "# Ref\n[[Plan the launch 2]]\n"
	if err := os.WriteFile(refPath, []byte(afterRef), 0o600); err != nil {
		t.Fatal(err)
	}
	// Simulate crash after destination/link writes but before the board save.
	dest := filepath.Join(vault, "Plan the launch 2.md")
	if err := os.WriteFile(dest, []byte(read(t, item.NotePath)), 0o600); err != nil {
		t.Fatal(err)
	}
	boardSnapshot, _ := safeio.Read(boardPath)
	sourceSnapshot, _ := safeio.Read(item.NotePath)
	refSnapshot, _ := safeio.Read(refPath)
	plannedBoard := strings.Replace(boardSnapshot.Text, "## To do\n", "## To do\n- [ ] [[Plan the launch 2]]\n", 1)
	pending := &capture.PendingTransfer{
		ID: "pending-note", Kind: "move", BoardPath: boardPath,
		ColumnTitle: "To do", ColumnOccurrence: 1, ColumnID: 4,
		ReviewedRevision: boardSnapshot.Revision.String(), PlannedRevision: boardMoveRevision(plannedBoard),
		TaskText: "[[Plan the launch 2]]", InsertedLines: 1,
		NoteMove: &capture.PendingNoteMove{
			OldPath: sourceSnapshot.Text[:0] + item.NotePath, SourcePath: item.NotePath,
			SourceRevision: sourceSnapshot.Revision.String(), SourceContent: sourceSnapshot.Text,
			DestinationPath: dest, NewPath: dest, DestinationContent: sourceSnapshot.Text,
			Links: []capture.PendingNoteLink{{Path: refPath, BeforeRevision: refSnapshot.Revision.String(), BeforeText: beforeRef, AfterText: afterRef}},
		},
		CreatedAt: linkage.Time{Time: time.Unix(5, 0)},
	}
	// The plan's old path must be the source path (possibly symlink-resolved).
	pending.NoteMove.OldPath = boardIdentityPath(item.NotePath)
	ws.SetInboxPendingTransfer(item.ID, pending)
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	result, err := ToBoardWithOptions(ws, workspacePath, item.ID, boardPath, 0, ws.CaptureFolder, time.Unix(3, 0), MoveOptions{Collision: CollisionNew})
	if err != nil {
		t.Fatalf("retry after uncommitted journal failed: %v", err)
	}
	if result.Recovered {
		t.Fatalf("uncommitted transfer should have been rolled back and retried fresh: %+v", result)
	}
	retryRef := "# Ref\n[[Plan the launch]]\n"
	if got := read(t, refPath); got != retryRef {
		t.Fatalf("retry references = %q", got)
	}
	if got := read(t, boardPath); strings.Count(got, "[[Plan the launch]]") != 1 {
		t.Fatalf("board duplicated or missed task: %q", got)
	}
	if _, err := os.Stat(filepath.Join(vault, "Plan the launch.md")); err != nil {
		t.Fatalf("final destination missing: %v", err)
	}
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rolled-back destination remained: %v", err)
	}
	if _, err := os.Stat(item.NotePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source note remained: %v", err)
	}
}

func TestCommittedJournaledNoteMoveFinishesSourceRemovalWithoutDuplicateTask(t *testing.T) {
	_, vault, workspacePath, _, ws, item := setupNoteMoveFixture(t)
	boardPath := filepath.Join(vault, "Board.md")
	boardBefore, _ := safeio.Read(boardPath)
	plannedBoard := strings.Replace(boardBefore.Text, "## To do\n", "## To do\n- [ ] [[Plan the launch 2]]\n", 1)
	dest := filepath.Join(vault, "Plan the launch 2.md")
	sourceSnapshot, _ := safeio.Read(item.NotePath)
	if err := os.WriteFile(dest, []byte(sourceSnapshot.Text), 0o600); err != nil {
		t.Fatal(err)
	}
	// Destination board already has the committed task; source note removal was interrupted.
	if err := os.WriteFile(boardPath, []byte(plannedBoard), 0o600); err != nil {
		t.Fatal(err)
	}
	pending := &capture.PendingTransfer{
		ID: "pending-committed", Kind: "move", BoardPath: boardPath,
		ColumnTitle: "To do", ColumnOccurrence: 1, ColumnID: 4,
		ReviewedRevision: boardBefore.Revision.String(), PlannedRevision: boardMoveRevision(plannedBoard),
		TaskText: "[[Plan the launch 2]]", InsertedLines: 1,
		NoteMove: &capture.PendingNoteMove{
			OldPath: boardIdentityPath(item.NotePath), SourcePath: item.NotePath,
			SourceRevision: sourceSnapshot.Revision.String(), SourceContent: sourceSnapshot.Text,
			DestinationPath: dest, NewPath: dest, DestinationContent: sourceSnapshot.Text,
		},
		CreatedAt: linkage.Time{Time: time.Unix(5, 0)},
	}
	ws.SetInboxPendingTransfer(item.ID, pending)
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	result, err := ToBoardWithOptions(ws, workspacePath, item.ID, boardPath, 0, ws.CaptureFolder, time.Unix(3, 0), MoveOptions{Collision: CollisionNew})
	if err != nil {
		t.Fatalf("committed recovery failed: %v", err)
	}
	if !result.Recovered {
		t.Fatalf("expected recovered result: %+v", result)
	}
	if _, err := os.Stat(item.NotePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source note was not removed on recovery: %v", err)
	}
	if got := read(t, boardPath); strings.Count(got, "[[Plan the launch 2]]") != 1 {
		t.Fatalf("recovery duplicated or changed board task: %q", got)
	}
	active := len(ws.ActiveInbox())
	filed := len(ws.FiledInbox())
	if active != 0 || filed != 1 {
		t.Fatalf("recovered filing state active=%d filed=%d", active, filed)
	}
}

func TestMovingNoteUpdatesPreviouslyCopiedCardReferencesOnTheBoard(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	inbox := filepath.Join(vault, "Inbox")
	if err := os.MkdirAll(inbox, 0o700); err != nil {
		t.Fatal(err)
	}
	boardPath := filepath.Join(vault, "Board.md")
	if err := os.WriteFile(boardPath, []byte("---\nkanban-plugin: board\n---\n## To do\n- [ ] [[Note]]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "Note.md"), []byte("# Existing\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(inbox, "Note.md")
	if err := os.WriteFile(source, []byte("# Incoming\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	workspacePath := filepath.Join(dir, "workspace.json")
	ws := workspace.New()
	ws.CaptureFolder = inbox
	ws.AddVault("v", vault)
	item := ws.CommitCapture(capture.Request{Title: "Note"}, "Note", source, nil, nil, time.Unix(1, 0))
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	if _, err := ToBoardWithOptions(ws, workspacePath, item.ID, boardPath, 0, inbox, time.Unix(2, 0), MoveOptions{Collision: CollisionNew}); err != nil {
		t.Fatal(err)
	}
	board := read(t, boardPath)
	if strings.Count(board, "[[Note 2]]") != 2 || strings.Contains(board, "[[Note]]") {
		t.Fatalf("board references to moved note were not updated together with the new card:\n%s", board)
	}
	if got := read(t, filepath.Join(vault, "Note 2.md")); !strings.Contains(got, "# Incoming") {
		t.Fatalf("unique destination = %q", got)
	}
}
