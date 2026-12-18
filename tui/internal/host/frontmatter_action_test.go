package host

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"crow/tui/internal/agents"
	"crow/tui/internal/automation"
	"crow/tui/internal/capture"
	"crow/tui/internal/filing"
	"crow/tui/internal/markdown"
	"crow/tui/internal/observation"
	"crow/tui/internal/safeio"
	"crow/tui/internal/sessions"
	"crow/tui/internal/workspace"
)

type linkedNoteFixture struct {
	dir           string
	vault         string
	board         string
	workspacePath string
	folder        string
}

func newLinkedNoteFixture(t *testing.T, boardText, noteText, otherText string) linkedNoteFixture {
	t.Helper()
	dir := t.TempDir()
	vault := filepath.Join(dir, "Vault")
	if err := os.MkdirAll(filepath.Join(vault, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	board := filepath.Join(vault, "Board.md")
	if err := os.WriteFile(board, []byte(boardText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "Note.md"), []byte(noteText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "Other.md"), []byte(otherText), 0o600); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, "automation")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	workspacePath := filepath.Join(dir, "workspace.json")
	ws := workspace.New()
	ws.AddVault("vault-1", vault)
	ws.RecordOpenBoard(board, "Board")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	return linkedNoteFixture{dir: dir, vault: vault, board: board, workspacePath: workspacePath, folder: folder}
}

func (f linkedNoteFixture) writeRules(t *testing.T, rules string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.folder, "rules.yaml"), []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f linkedNoteFixture) boardIDs(t *testing.T) (backlog, backlogColumn int) {
	t.Helper()
	data, err := os.ReadFile(f.board)
	if err != nil {
		t.Fatal(err)
	}
	board := markdown.ParseBoard(string(data))
	for _, column := range board.Columns {
		if column.Title == "Backlog" {
			if len(column.Cards) > 0 {
				return column.Cards[0].ID, column.ID
			}
			// The first card inserted at the top of a column sits on the next line.
			return column.ID + 1, column.ID
		}
	}
	t.Fatalf("fixture board has no Backlog column: %s", data)
	return 0, 0
}

func frontMatterRule(board string, columnID int) string {
	id := automation.BoardColumnSelector(board, columnID)
	name := ""
	if columnID < 0 {
		id = "workflow:backlog"
	} else {
		name = "    columnName: Backlog\n"
	}
	return "version: 1\nrules:\n  - id: project-crow\n    name: Set Crow project\n    column: '" + id + "'\n" + name + "    event: added\n    action:\n      type: frontmatter\n      property: project\n      value: Crow\n"
}

func (f linkedNoteFixture) firstCardText(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(f.board)
	if err != nil {
		t.Fatal(err)
	}
	board := markdown.ParseBoard(string(data))
	for _, column := range board.Columns {
		if column.Title == "Backlog" && len(column.Cards) > 0 {
			return cardText(column.Cards[0])
		}
	}
	t.Fatal("fixture board has no Backlog card")
	return ""
}

func (f linkedNoteFixture) event(t *testing.T, columnID int, text string) automation.Event {
	t.Helper()
	itemID, _ := f.boardIDs(t)
	if text == "" {
		text = f.firstCardText(t)
	}
	return automation.Event{
		Kind: automation.EventAdded, CardKey: observation.BoardCardKey(f.board, itemID),
		ColumnID: observation.BoardColumnID(f.board, columnID), ColumnName: "Backlog",
		Title: text, SourcePath: f.board, CardText: text,
	}
}

func cardText(item markdown.Item) string {
	return strings.Join(append([]string{item.Text}, item.Details...), "\n")
}

func openLinkedNoteHost(t *testing.T, f linkedNoteFixture) *Host {
	t.Helper()
	return testHost(t, f.dir, Options{
		WorkspacePath: f.workspacePath, AutomationFolder: f.folder,
		Getenv: os.Getenv,
	})
}

func TestFrontMatterActionCreatesAndReplacesProjectAndPreservesFiles(t *testing.T) {
	originalNote := "---\r\ntitle: Keep\r\n---\r\n# Note\r\n\r\nBody\r\n"
	f := newLinkedNoteFixture(t,
		"---\nkanban-plugin: board\n---\n## Backlog\n- [ ] Task [[Note]]\n  details [[Other]]\n",
		originalNote,
		"# Other\n",
	)
	_, columnID := f.boardIDs(t)
	f.writeRules(t, frontMatterRule(f.board, columnID))
	boardBefore, err := os.ReadFile(f.board)
	if err != nil {
		t.Fatal(err)
	}
	h := openLinkedNoteHost(t, f)
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	outcome, err := h.DispatchCommitted(f.event(t, columnID, ""), "rev-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunSucceeded || outcome.Runs[0].FinishedAt == nil {
		t.Fatalf("runs = %+v", outcome.Runs)
	}
	if outcome.Runs[0].BlocksMovement() {
		t.Fatal("completed front matter update left the card blocked")
	}
	updated, err := os.ReadFile(filepath.Join(f.vault, "Note.md"))
	if err != nil {
		t.Fatal(err)
	}
	want := "---\r\ntitle: Keep\r\nproject: Crow\r\n---\r\n# Note\r\n\r\nBody\r\n"
	if string(updated) != want {
		t.Fatalf("note = %q, want %q", updated, want)
	}
	boardAfter, err := os.ReadFile(f.board)
	if err != nil {
		t.Fatal(err)
	}
	if string(boardAfter) != string(boardBefore) {
		t.Fatalf("board changed:\n%s", boardAfter)
	}
	other, err := os.ReadFile(filepath.Join(f.vault, "Other.md"))
	if err != nil || string(other) != "# Other\n" {
		t.Fatalf("second linked note changed: %q %v", other, err)
	}

	// A second committed event with the same value is a no-op write.
	again, err := h.DispatchCommitted(f.event(t, columnID, ""), "rev-2")
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Runs) != 1 || again.Runs[0].State != automation.RunSucceeded || !strings.Contains(again.Runs[0].Message, "already") {
		t.Fatalf("idempotent runs = %+v", again.Runs)
	}
	unchanged, err := os.ReadFile(filepath.Join(f.vault, "Note.md"))
	if err != nil || string(unchanged) != want {
		t.Fatalf("idempotent update changed note: %q %v", unchanged, err)
	}
}

func TestFrontMatterActionSupportsWikiAndMarkdownLinksAndRejectsUnresolvableFirstLink(t *testing.T) {
	cases := []struct {
		name      string
		boardText string
		wantErr   string
		wantNote  string
	}{
		{
			name:      "wiki alias and heading fragment",
			boardText: "---\nkanban-plugin: board\n---\n## Backlog\n- [ ] [[Note#Heading|Alias]] then [[Other]]\n",
			wantNote:  "updated",
		},
		{
			name:      "markdown relative link",
			boardText: "---\nkanban-plugin: board\n---\n## Backlog\n- [ ] [Note](Note.md#Frag) then [[Other]]\n",
			wantNote:  "updated",
		},
		{
			name:      "first of multiple links",
			boardText: "---\nkanban-plugin: board\n---\n## Backlog\n- [ ] [[Other]] and [[Note]]\n",
			wantNote:  "untouched",
		},
		{
			name:      "missing first link does not fall through",
			boardText: "---\nkanban-plugin: board\n---\n## Backlog\n- [ ] [[Missing]] then [[Note]]\n",
			wantErr:   "missing",
		},
		{
			name:      "non-markdown wiki target",
			boardText: "---\nkanban-plugin: board\n---\n## Backlog\n- [ ] [[diagram.png]] then [[Note]]\n",
			wantErr:   "non-Markdown",
		},
		{
			name:      "non-markdown markdown target",
			boardText: "---\nkanban-plugin: board\n---\n## Backlog\n- [ ] [Diagram](diagram.png) then [[Note]]\n",
			wantErr:   "non-Markdown",
		},
		{
			name:      "card with no link",
			boardText: "---\nkanban-plugin: board\n---\n## Backlog\n- [ ] Plain task\n  no links here\n",
			wantErr:   "no Markdown or wiki note link",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newLinkedNoteFixture(t, tc.boardText, "# Note\n", "# Other\n")
			_, columnID := f.boardIDs(t)
			f.writeRules(t, frontMatterRule(f.board, columnID))
			h := openLinkedNoteHost(t, f)
			if _, err := h.AcknowledgeAutomation(); err != nil {
				t.Fatal(err)
			}
			outcome, err := h.DispatchCommitted(f.event(t, columnID, ""), "rev-"+tc.name)
			if err != nil {
				t.Fatal(err)
			}
			if len(outcome.Runs) != 1 {
				t.Fatalf("runs = %+v", outcome.Runs)
			}
			run := outcome.Runs[0]
			note := readNote(t, filepath.Join(f.vault, "Note.md"))
			other := readNote(t, filepath.Join(f.vault, "Other.md"))
			if tc.wantErr != "" {
				if run.State != automation.RunFailed || !strings.Contains(strings.ToLower(run.Message), strings.ToLower(tc.wantErr)) {
					t.Fatalf("run = %+v, want failure mentioning %q", run, tc.wantErr)
				}
				if note != "# Note\n" || other != "# Other\n" {
					t.Fatalf("failed action changed files: note=%q other=%q", note, other)
				}
				return
			}
			if run.State != automation.RunSucceeded {
				t.Fatalf("run = %+v", run)
			}
			if tc.wantNote == "updated" {
				if !strings.Contains(note, "project: Crow") || strings.Contains(other, "project:") {
					t.Fatalf("wrong target updated: note=%q other=%q", note, other)
				}
			} else if strings.Contains(note, "project:") || !strings.Contains(other, "project: Crow") {
				t.Fatalf("expected only Other updated: note=%q other=%q", note, other)
			}
		})
	}
}

func TestFrontMatterActionRejectsAmbiguousAndMalformedTargetsWithoutWriting(t *testing.T) {
	f := newLinkedNoteFixture(t,
		"---\nkanban-plugin: board\n---\n## Backlog\n- [ ] [[Duplicate]]\n",
		"---\ntitle: [\n---\n# Note\n",
		"# Other\n",
	)
	if err := os.MkdirAll(filepath.Join(f.vault, "Nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.vault, "Nested", "Duplicate.md"), []byte("# D\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.vault, "Duplicate.md"), []byte("# D\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, columnID := f.boardIDs(t)
	f.writeRules(t, frontMatterRule(f.board, columnID))
	h := openLinkedNoteHost(t, f)
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	outcome, err := h.DispatchCommitted(f.event(t, columnID, ""), "rev-amb")
	if err != nil {
		t.Fatal(err)
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunFailed || !strings.Contains(strings.ToLower(outcome.Runs[0].Message), "ambiguous") {
		t.Fatalf("ambiguous runs = %+v", outcome.Runs)
	}
	if readNote(t, filepath.Join(f.vault, "Duplicate.md")) != "# D\n" || readNote(t, filepath.Join(f.vault, "Nested", "Duplicate.md")) != "# D\n" {
		t.Fatal("ambiguous action changed a candidate")
	}

	malformed := newLinkedNoteFixture(t, "---\nkanban-plugin: board\n---\n## Backlog\n- [ ] [[Note]]\n", "---\ntitle: [\n---\n# Note\n", "# Other\n")
	_, malformedColumn := malformed.boardIDs(t)
	malformed.writeRules(t, frontMatterRule(malformed.board, malformedColumn))
	mh := openLinkedNoteHost(t, malformed)
	if _, err := mh.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	outcome, err = mh.DispatchCommitted(malformed.event(t, malformedColumn, ""), "rev-malformed")
	if err != nil {
		t.Fatal(err)
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunFailed {
		t.Fatalf("malformed runs = %+v", outcome.Runs)
	}
	if readNote(t, filepath.Join(malformed.vault, "Note.md")) != "---\ntitle: [\n---\n# Note\n" {
		t.Fatal("malformed front matter was overwritten")
	}
}

func TestFrontMatterActionRespectsLocksDirtyDraftsAndPreservesExternalEdits(t *testing.T) {
	// External edit before the action is preserved while the property is set.
	f := newLinkedNoteFixture(t, "---\nkanban-plugin: board\n---\n## Backlog\n- [ ] [[Note]]\n", "---\ntitle: Note\n---\n# Note\n", "# Other\n")
	_, columnID := f.boardIDs(t)
	f.writeRules(t, frontMatterRule(f.board, columnID))
	h := openLinkedNoteHost(t, f)
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(f.vault, "Note.md")
	if err := os.WriteFile(notePath, []byte("---\ntitle: Note\nexternal: kept\n---\n# Note\n\nExternal body\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outcome, err := h.DispatchCommitted(f.event(t, columnID, ""), "rev-external")
	if err != nil {
		t.Fatal(err)
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunSucceeded {
		t.Fatalf("external runs = %+v", outcome.Runs)
	}
	if got := readNote(t, notePath); !strings.Contains(got, "project: Crow") || !strings.Contains(got, "external: kept") || !strings.Contains(got, "External body") {
		t.Fatalf("external edit was lost: %q", got)
	}

	// Locked targets fail visibly without a write.
	locked := newLinkedNoteFixture(t, "---\nkanban-plugin: board\n---\n## Backlog\n- [ ] [[Note]]\n", "# Note\n", "# Other\n")
	_, lockedColumn := locked.boardIDs(t)
	locked.writeRules(t, frontMatterRule(locked.board, lockedColumn))
	locksPath := filepath.Join(locked.dir, "locks.json")
	if err := os.WriteFile(locksPath, []byte(`[{"path":"`+filepath.Join(locked.vault, "Note.md")+`","owner":"Fixture","updated":"now"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CROW_LOCK_FIXTURE", locksPath)
	lh := openLinkedNoteHost(t, locked)
	if _, err := lh.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	outcome, err = lh.DispatchCommitted(locked.event(t, lockedColumn, "[[Note]]"), "rev-lock")
	if err != nil {
		t.Fatal(err)
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunFailed || !strings.Contains(strings.ToLower(outcome.Runs[0].Message), "locked") {
		t.Fatalf("locked runs = %+v", outcome.Runs)
	}
	if got := readNote(t, filepath.Join(locked.vault, "Note.md")); got != "# Note\n" {
		t.Fatalf("locked note changed: %q", got)
	}
	t.Setenv("CROW_LOCK_FIXTURE", "")

	// Retained editor and agent drafts block the write.
	dirty := newLinkedNoteFixture(t, "---\nkanban-plugin: board\n---\n## Backlog\n- [ ] [[Note]]\n", "# Note\n", "# Other\n")
	_, dirtyColumn := dirty.boardIDs(t)
	dirty.writeRules(t, frontMatterRule(dirty.board, dirtyColumn))
	ws, err := workspace.Load(dirty.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	ws.AddDraft(workspace.Draft{ID: "draft-1", TargetPath: filepath.Join(dirty.vault, "Note.md"), DraftPath: filepath.Join(dirty.dir, "draft-1.md"), TargetKind: "note"})
	if err := ws.Save(dirty.workspacePath); err != nil {
		t.Fatal(err)
	}
	dh := openLinkedNoteHost(t, dirty)
	if _, err := dh.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	outcome, err = dh.DispatchCommitted(dirty.event(t, dirtyColumn, ""), "rev-draft")
	if err != nil {
		t.Fatal(err)
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunFailed || !strings.Contains(strings.ToLower(outcome.Runs[0].Message), "draft") {
		t.Fatalf("dirty draft runs = %+v", outcome.Runs)
	}
	if got := readNote(t, filepath.Join(dirty.vault, "Note.md")); got != "# Note\n" {
		t.Fatalf("draft-blocked note changed: %q", got)
	}

	// An agent draft record on the linked note also blocks.
	agentDirty := newLinkedNoteFixture(t, "---\nkanban-plugin: board\n---\n## Backlog\n- [ ] [[Note]]\n", "# Note\n", "# Other\n")
	_, agentColumn := agentDirty.boardIDs(t)
	agentDirty.writeRules(t, frontMatterRule(agentDirty.board, agentColumn))
	aws, err := workspace.Load(agentDirty.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	targetPath := filepath.Join(agentDirty.vault, "Note.md")
	aws.AgentState.SetDraft(agents.Target{CardID: "note:" + targetPath}, agents.DraftRecord{
		ID: "agent-draft", CardID: "note:" + targetPath, Path: filepath.Join(agentDirty.dir, "agent.json"), TargetPath: targetPath, TargetKind: "note", Title: "Note",
	})
	if err := aws.Save(agentDirty.workspacePath); err != nil {
		t.Fatal(err)
	}
	ah := openLinkedNoteHost(t, agentDirty)
	if _, err := ah.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	outcome, err = ah.DispatchCommitted(agentDirty.event(t, agentColumn, ""), "rev-agent-draft")
	if err != nil {
		t.Fatal(err)
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunFailed || !strings.Contains(strings.ToLower(outcome.Runs[0].Message), "draft") {
		t.Fatalf("agent draft runs = %+v", outcome.Runs)
	}
	if got := readNote(t, targetPath); got != "# Note\n" {
		t.Fatalf("agent-draft-blocked note changed: %q", got)
	}
}

func TestFrontMatterActionRunsInOrderAfterScriptAndObservedMoveCarriesCardDetails(t *testing.T) {
	f := newLinkedNoteFixture(t,
		"---\nkanban-plugin: board\n---\n## Backlog\n## Work\n- [ ] Task\n  detail link [[Note]]\n",
		"# Note\n",
		"# Other\n",
	)
	data, err := os.ReadFile(f.board)
	if err != nil {
		t.Fatal(err)
	}
	board := markdown.ParseBoard(string(data))
	backlogColumn := board.Columns[0]
	workColumn := board.Columns[1]
	rules := "version: 1\nrules:\n" +
		"  - id: first-script\n    name: First script\n    column: '" + observation.BoardColumnID(f.board, backlogColumn.ID) + "'\n    columnName: Backlog\n    event: added\n    order: 0\n    action:\n      type: script\n      script: /scripts/first.sh\n    completion: manual\n" +
		"  - id: project-crow\n    name: Set Crow project\n    column: '" + observation.BoardColumnID(f.board, backlogColumn.ID) + "'\n    columnName: Backlog\n    event: added\n    order: 1\n    action:\n      type: frontmatter\n      property: project\n      value: Crow\n"
	f.writeRules(t, rules)
	scripts := &fakeScripts{}
	h := testHost(t, f.dir, Options{WorkspacePath: f.workspacePath, AutomationFolder: f.folder, ScriptExecutor: scripts, Getenv: os.Getenv})
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	coordinator := observation.NewCoordinator()
	coordinator.Debounce = time.Nanosecond
	base, err := h.ScanObservation()
	if err != nil {
		t.Fatal(err)
	}
	coordinator.Observe(base, time.Unix(1, 0))
	updated, err := markdown.MoveTask(string(data), workColumn.Cards[0].ID, backlogColumn.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.board, []byte(updated), 0o600); err != nil {
		t.Fatal(err)
	}
	next, err := h.ScanObservation()
	if err != nil {
		t.Fatal(err)
	}
	_ = coordinator.Observe(next, time.Unix(2, 0))
	out := coordinator.Observe(next, time.Unix(3, 0))
	if len(out.Changes) != 2 || out.Changes[0].Kind != observation.Removed || out.Changes[0].ColumnName != "Work" ||
		out.Changes[1].Kind != observation.Added || out.Changes[1].ColumnName != "Backlog" || !strings.Contains(out.Changes[1].CardText, "[[Note]]") {
		t.Fatalf("observed changes = %+v", out.Changes)
	}
	outcome, err := h.DispatchObserved(out.Changes)
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 1 || len(outcome.Runs) != 2 {
		t.Fatalf("script count=%d runs=%+v", scripts.count(), outcome.Runs)
	}
	if outcome.Runs[0].RuleID != "first-script" || outcome.Runs[0].State != automation.RunStarted {
		t.Fatalf("first ordered run = %+v", outcome.Runs[0])
	}
	if outcome.Runs[1].RuleID != "project-crow" || outcome.Runs[1].State != automation.RunSucceeded {
		t.Fatalf("second ordered run = %+v", outcome.Runs[1])
	}
	if got := readNote(t, filepath.Join(f.vault, "Note.md")); !strings.Contains(got, "project: Crow") {
		t.Fatalf("note = %q", got)
	}
	// The other link in the same details line is not modified.
	if got := readNote(t, filepath.Join(f.vault, "Other.md")); got != "# Other\n" {
		t.Fatalf("unrelated note = %q", got)
	}
}

func TestFilingInboxCardIntoBoardRunsFrontMatterActionOnTaskDetailsLink(t *testing.T) {
	f := newLinkedNoteFixture(t, "---\nkanban-plugin: board\n---\n## Backlog\n", "# Note\n", "# Other\n")
	_, columnID := f.boardIDs(t)
	f.writeRules(t, frontMatterRule(f.board, columnID))
	h := openLinkedNoteHost(t, f)
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	ws, err := workspace.Load(f.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	item := ws.CommitCapture(capture.Request{Title: "Filed task", Body: "See [[Note]]"}, "Filed task", "", nil, nil, time.Unix(1, 0))
	if err := ws.Save(f.workspacePath); err != nil {
		t.Fatal(err)
	}
	snapshot, err := safeio.Read(f.board)
	if err != nil {
		t.Fatal(err)
	}
	captureFolder := filepath.Join(f.dir, "Captures")
	if err := os.MkdirAll(captureFolder, 0o700); err != nil {
		t.Fatal(err)
	}
	result, err := filing.ToBoardAtRevisionWithHook(ws, f.workspacePath, item.ID, f.board, 0, captureFolder, time.Unix(2, 0), snapshot.Revision, h.FilingCommitted)
	if err != nil {
		t.Fatal(err)
	}
	if result.Warning != "" {
		t.Fatalf("filing warning = %q", result.Warning)
	}
	if got := readNote(t, filepath.Join(f.vault, "Note.md")); !strings.Contains(got, "project: Crow") {
		t.Fatalf("filed card details link did not update note: %q", got)
	}
	if got := readNote(t, filepath.Join(f.vault, "Other.md")); got != "# Other\n" {
		t.Fatalf("unrelated note = %q", got)
	}
	board := readNote(t, f.board)
	if !strings.Contains(board, "Filed task") || !strings.Contains(board, "[[Note]]") {
		t.Fatalf("board = %q", board)
	}
}

type hostDetachedProcess struct {
	done chan struct{}
	once sync.Once
}

func newHostDetachedProcess() *hostDetachedProcess {
	return &hostDetachedProcess{done: make(chan struct{})}
}

func (p *hostDetachedProcess) Read([]byte) (int, error) {
	<-p.done
	return 0, io.EOF
}

func (p *hostDetachedProcess) Write(data []byte) (int, error) { return len(data), nil }
func (p *hostDetachedProcess) Resize(int, int) error          { return nil }

func (p *hostDetachedProcess) Wait() (int32, error) {
	<-p.done
	return 0, nil
}

func (p *hostDetachedProcess) Close() error {
	p.once.Do(func() { close(p.done) })
	return nil
}

type hostDetachedStarter struct{}

func (hostDetachedStarter) Start(agents.Launch) (agents.Process, error) {
	return newHostDetachedProcess(), nil
}

// startDetachedEditorHost runs a real session-host socket in a temporary
// session root with a live (fake-process) Neovim session on notePath. The
// injected remote query models Neovim's &modified answer without touching real
// notes or editors.
func startDetachedEditorHost(t *testing.T, f linkedNoteFixture, notePath string, remote func(string, string) (string, error)) {
	t.Helper()
	root := filepath.Join(f.dir, "sessions")
	t.Setenv("CROW_SESSION_ROOT", root)
	server := sessions.NewServer(sessions.Options{
		Root: root, WorkspacePath: f.workspacePath, Starter: hostDetachedStarter{},
		NvimExecutable: "nvim", ExecutableExists: func(string) bool { return true },
		NvimRemote: remote, Now: time.Now,
	})
	resp := server.Handle(sessions.Request{Op: "open-editor", Key: sessions.NoteKey(notePath), NotePath: notePath, Title: "Note"})
	if resp.Error != "" {
		t.Fatal(resp.Error)
	}
	socket := sessions.HostSocketPath(root)
	done := make(chan error, 1)
	go func() { done <- server.Serve(socket) }()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("session host socket did not appear")
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Cleanup(func() {
		server.Shutdown()
		select {
		case <-done:
		case <-time.After(time.Second):
		}
	})
}

func TestFrontMatterActionBlocksWhenDetachedNeovimBufferIsUnsaved(t *testing.T) {
	f := newLinkedNoteFixture(t,
		"---\nkanban-plugin: board\n---\n## Backlog\n- [ ] [[Note]]\n",
		"# Note\n",
		"# Other\n",
	)
	_, columnID := f.boardIDs(t)
	f.writeRules(t, frontMatterRule(f.board, columnID))
	notePath := filepath.Join(f.vault, "Note.md")
	startDetachedEditorHost(t, f, notePath, func(string, string) (string, error) { return "1", nil })
	h := openLinkedNoteHost(t, f)
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	outcome, err := h.DispatchCommitted(f.event(t, columnID, ""), "rev-detached-dirty")
	if err != nil {
		t.Fatal(err)
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunFailed {
		t.Fatalf("runs = %+v", outcome.Runs)
	}
	message := strings.ToLower(outcome.Runs[0].Message)
	if !strings.Contains(message, "neovim") || !strings.Contains(message, "unsaved") {
		t.Fatalf("message = %q, want an actionable Neovim unsaved-buffer refusal", outcome.Runs[0].Message)
	}
	if got := readNote(t, notePath); got != "# Note\n" {
		t.Fatalf("dirty detached Neovim note changed: %q", got)
	}
}

func TestFrontMatterActionAllowsCleanDetachedNeovimBuffer(t *testing.T) {
	f := newLinkedNoteFixture(t,
		"---\nkanban-plugin: board\n---\n## Backlog\n- [ ] [[Note]]\n",
		"# Note\n",
		"# Other\n",
	)
	_, columnID := f.boardIDs(t)
	f.writeRules(t, frontMatterRule(f.board, columnID))
	notePath := filepath.Join(f.vault, "Note.md")
	startDetachedEditorHost(t, f, notePath, func(string, string) (string, error) { return "0", nil })
	h := openLinkedNoteHost(t, f)
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	outcome, err := h.DispatchCommitted(f.event(t, columnID, ""), "rev-detached-clean")
	if err != nil {
		t.Fatal(err)
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunSucceeded {
		t.Fatalf("runs = %+v", outcome.Runs)
	}
	if got := readNote(t, notePath); !strings.Contains(got, "project: Crow") {
		t.Fatalf("clean detached Neovim note = %q", got)
	}
}

func TestFrontMatterActionFailsClosedWhenDetachedNeovimStateIsUnavailable(t *testing.T) {
	f := newLinkedNoteFixture(t,
		"---\nkanban-plugin: board\n---\n## Backlog\n- [ ] [[Note]]\n",
		"# Note\n",
		"# Other\n",
	)
	_, columnID := f.boardIDs(t)
	f.writeRules(t, frontMatterRule(f.board, columnID))
	notePath := filepath.Join(f.vault, "Note.md")
	startDetachedEditorHost(t, f, notePath, func(string, string) (string, error) {
		return "", errors.New("remote query failed")
	})
	h := openLinkedNoteHost(t, f)
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	outcome, err := h.DispatchCommitted(f.event(t, columnID, ""), "rev-detached-unverified")
	if err != nil {
		t.Fatal(err)
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunFailed {
		t.Fatalf("runs = %+v", outcome.Runs)
	}
	if !strings.Contains(strings.ToLower(outcome.Runs[0].Message), "neovim") {
		t.Fatalf("message = %q", outcome.Runs[0].Message)
	}
	if got := readNote(t, notePath); got != "# Note\n" {
		t.Fatalf("unverified detached Neovim note changed: %q", got)
	}
}

func TestFrontMatterActionRechecksDetachedNeovimBeforeSaving(t *testing.T) {
	f := newLinkedNoteFixture(t,
		"---\nkanban-plugin: board\n---\n## Backlog\n- [ ] [[Note]]\n",
		"# Note\n",
		"# Other\n",
	)
	_, columnID := f.boardIDs(t)
	f.writeRules(t, frontMatterRule(f.board, columnID))
	notePath := filepath.Join(f.vault, "Note.md")
	var mu sync.Mutex
	calls := 0
	startDetachedEditorHost(t, f, notePath, func(string, string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if calls == 1 {
			return "0", nil
		}
		return "1", nil
	})
	h := openLinkedNoteHost(t, f)
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	outcome, err := h.DispatchCommitted(f.event(t, columnID, ""), "rev-detached-race")
	if err != nil {
		t.Fatal(err)
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunFailed {
		t.Fatalf("runs = %+v", outcome.Runs)
	}
	mu.Lock()
	queries := calls
	mu.Unlock()
	if queries < 2 {
		t.Fatalf("Neovim state queries = %d, want a re-check before saving", queries)
	}
	if got := readNote(t, notePath); got != "# Note\n" {
		t.Fatalf("note was written after Neovim became dirty: %q", got)
	}
}

func readNote(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
