package ui

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/agents"
	"crow/tui/internal/automation"
	"crow/tui/internal/handoff"
	"crow/tui/internal/workspace"
)

type uiOpener struct {
	urls []string
	err  error
}

func (o *uiOpener) OpenPath(path string) error { return o.err }
func (o *uiOpener) OpenURL(rawURL string) error {
	o.urls = append(o.urls, rawURL)
	return o.err
}

func t3FixtureCatalog(t *testing.T, dir string) {
	t.Helper()
	catalog := filepath.Join(dir, "t3-projects.json")
	if err := os.WriteFile(catalog, []byte(`[{"id":"p1","title":"Crow","path":"`+dir+`","repository":"owner/crow"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	cli := filepath.Join(dir, "t3")
	if err := os.WriteFile(cli, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CROW_T3_PROJECTS_PATH", catalog)
	t.Setenv("CROW_T3_CLI_PATH", cli)
}

func t3PayloadFixture(t *testing.T, dir string) (*Model, string, *uiOpener, *uiLauncher) {
	t.Helper()
	t3FixtureCatalog(t, dir)
	vault := filepath.Join(dir, "vault")
	if err := os.MkdirAll(filepath.Join(vault, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(vault, "Card.md")
	noteText := "---\ntitle: Fixture\nsource_url: https://example.com/item\n---\n# Fixture\n\nBody with [[Other]] and [[Second]].\n"
	if err := os.WriteFile(note, []byte(noteText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "Other.md"), []byte("# Other\n\nOther body.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "Second.md"), []byte("# Second\n\nSecond body.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	ws.AddFile("card-1", note, "")
	ws.AddVault("vault-1", vault)
	ws.AgentState.AddJoinPrompt(agents.Target{CardID: "card-1"}, "Spec", "Feature: {title}.")
	workspacePath := filepath.Join(dir, "workspace.json")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	launcher := &uiLauncher{result: automation.StartedRunLaunch(automation.ThreadRef{ThreadID: "thread-payload"})}
	opener := &uiOpener{}
	model, err := New(Options{
		WorkspacePath:      workspacePath,
		NoColor:            true,
		Opener:             opener,
		AutomationLauncher: launcher,
	})
	if err != nil {
		t.Fatal(err)
	}
	return enterLegacyTestWorkspace(t, model), note, opener, launcher
}

func t3MenuIDs(model *Model) []string {
	if model.actionMenu == nil {
		return nil
	}
	ids := make([]string, 0, len(model.actionMenu.items))
	for _, item := range model.actionMenu.items {
		ids = append(ids, item.ID)
	}
	return ids
}

func t3FindMenuID(model *Model, prefix string) string {
	if model.actionMenu == nil {
		return ""
	}
	for _, item := range model.actionMenu.items {
		if strings.HasPrefix(item.ID, prefix) {
			return item.ID
		}
	}
	return ""
}

func t3ChoosePayload(t *testing.T, model *Model, mode handoff.Mode, kind handoff.PayloadKind) {
	t.Helper()
	if !model.runT3Action("t3-mode:" + string(mode)) {
		t.Fatalf("mode %q was not routed", mode)
	}
	if !model.runT3Action("t3-payload:" + string(mode) + ":" + string(kind)) {
		t.Fatalf("payload %q was not routed", kind)
	}
}

func TestUIT3PayloadChoicesGateStartAndComposeJoinedTextOnce(t *testing.T) {
	dir := t.TempDir()
	model, note, _, launcher := t3PayloadFixture(t, dir)
	before := readFile(t, note)

	if !model.runT3Action("t3-mode:" + string(handoff.ModeStartAndTrack)) {
		t.Fatal("the Start and track row was not routed")
	}
	ids := t3MenuIDs(model)
	for _, want := range []string{
		"t3-payload:startAndTrack:text",
		"t3-payload:startAndTrack:link",
		"t3-payload:startAndTrack:renderedText",
	} {
		found := false
		for _, id := range ids {
			if id == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("payload rows are missing %q: %v", want, ids)
		}
	}
	for _, id := range ids {
		if strings.Contains(strings.ToLower(id), ":file") {
			t.Fatalf("File must not be offered: %v", ids)
		}
	}
	if launcher.count() != 0 {
		t.Fatal("opening the payload chooser started a run")
	}

	if !model.runT3Action("t3-payload:" + string(handoff.ModeStartAndTrack) + ":" + string(handoff.PayloadText)) {
		t.Fatal("the Text payload was not routed")
	}
	if launcher.count() != 0 {
		t.Fatal("choosing a payload started a run")
	}
	if project := t3FindMenuID(model, "t3-project:"); project == "" {
		t.Fatalf("the project chooser did not open: %v", t3MenuIDs(model))
	}
	ws, err := workspace.Load(model.workspacePath)
	if err != nil || len(ws.Automation.Runs) != 0 {
		t.Fatalf("choosing a payload recorded a run: %+v %v", ws.Automation.Runs, err)
	}

	if !model.runT3Action("t3-project:startAndTrack:p1") {
		t.Fatal("the project row was not routed")
	}
	if launcher.count() != 1 {
		t.Fatalf("project selection launched %d times", launcher.count())
	}
	raw := "---\ntitle: Fixture\nsource_url: https://example.com/item\n---\n# Fixture\n\nBody with [[Other]] and [[Second]].\n"
	want := "Feature: Fixture.\n\n" + raw
	if got := launcher.calls[0].Prompt; got != want {
		t.Fatalf("composed prompt = %q, want %q", got, want)
	}
	if launcher.calls[0].Project != "p1" || launcher.calls[0].RuleID != automation.ManualRuleID {
		t.Fatalf("handoff = %+v", launcher.calls[0])
	}

	ws, err = workspace.Load(model.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if joins := ws.AgentState.Joins(agents.Target{CardID: "card-1"}); len(joins.Items) != 0 {
		t.Fatalf("included joins were not consumed: %+v", joins.Items)
	}
	restored := ws.AgentState.RestoreItems(agents.Target{CardID: "card-1"})
	if len(restored) != 1 || restored[0].Text != "Feature: {title}." {
		t.Fatalf("restore album = %+v", restored)
	}
	if !ws.Automation.HasActiveManual("workspace:card-1") {
		t.Fatalf("confirmed run was not tracked: %+v", ws.Automation.Runs)
	}
	if indicator := model.t3AttachedIndicator(); !strings.Contains(indicator, "T3 in progress") {
		t.Fatalf("indicator = %q", indicator)
	}
	if got := readFile(t, note); got != before {
		t.Fatalf("the T3 start rewrote the source note: %q", got)
	}
}

func TestUIT3LinkPayloadRequiresAnExplicitAuthorizedChoice(t *testing.T) {
	dir := t.TempDir()
	model, _, _, launcher := t3PayloadFixture(t, dir)
	secondPath := filepath.Join(dir, "vault", "Second.md")
	secondValue, ok := model.obsidianAppURL(secondPath)
	if !ok {
		t.Fatal("the fixture vault did not resolve an Obsidian URL")
	}

	if !model.runT3Action("t3-mode:" + string(handoff.ModeStartAndTrack)) {
		t.Fatal("mode was not routed")
	}
	if !model.runT3Action("t3-payload:startAndTrack:link") {
		t.Fatal("the Link payload was not routed")
	}
	labels := []string{}
	for _, item := range model.actionMenu.items {
		labels = append(labels, item.Title)
	}
	for _, want := range []string{"Original source", "Source file", "Obsidian location", "Other"} {
		found := false
		for _, label := range labels {
			if strings.Contains(label, want) {
				found = true
			}
		}
		if !found {
			t.Fatalf("link rows are missing %q: %v", want, labels)
		}
	}
	if launcher.count() != 0 {
		t.Fatal("opening the link chooser started a run")
	}

	var secondID string
	for _, item := range model.actionMenu.items {
		if strings.Contains(item.Title, "Second") {
			secondID = item.ID
		}
	}
	if secondID == "" {
		t.Fatalf("the Second link was not offered: %v", labels)
	}
	if !model.runT3Action(secondID) {
		t.Fatal("the link row was not routed")
	}
	if launcher.count() != 0 {
		t.Fatal("choosing a link started a run")
	}
	if !model.runT3Action("t3-project:startAndTrack:p1") {
		t.Fatal("the project row was not routed")
	}
	if launcher.count() != 1 {
		t.Fatalf("link start launched %d times", launcher.count())
	}
	want := "Feature: Fixture.\n\n" + secondValue
	if got := launcher.calls[0].Prompt; got != want {
		t.Fatalf("link prompt = %q, want %q", got, want)
	}
}

func TestUIT3ChoiceCancellationNeverSubmits(t *testing.T) {
	dir := t.TempDir()
	model, _, _, launcher := t3PayloadFixture(t, dir)

	if !model.runT3Action("t3-mode:" + string(handoff.ModeStartAndTrack)) {
		t.Fatal("mode was not routed")
	}
	if !model.runT3Action("t3-payload:startAndTrack:link") {
		t.Fatal("the Link payload was not routed")
	}
	model.handleActionKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	if model.actionMenu != nil || model.mode != ModeNormal {
		t.Fatalf("Escape did not close the chooser: mode=%v menu=%+v", model.mode, model.actionMenu)
	}
	if launcher.count() != 0 {
		t.Fatal("cancelling launched a run")
	}
	ws, err := workspace.Load(model.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws.Automation.Runs) != 0 || len(ws.AgentState.Joins(agents.Target{CardID: "card-1"}).Items) != 1 {
		t.Fatalf("cancelling changed durable state: runs=%+v joins=%+v", ws.Automation.Runs, ws.AgentState.Joins(agents.Target{CardID: "card-1"}))
	}
}

func TestUIT3DraftConsumesJoinsOnlyAfterDeliveryAndPreservesThemOnFailure(t *testing.T) {
	dir := t.TempDir()
	model, _, opener, launcher := t3PayloadFixture(t, dir)
	target := agents.Target{CardID: "card-1"}

	if !model.runT3Action("t3-mode:" + string(handoff.ModePrepareDraft)) {
		t.Fatal("draft mode was not routed")
	}
	if !model.runT3Action("t3-payload:prepareDraft:text") {
		t.Fatal("the Text payload was not routed")
	}
	if launcher.count() != 0 {
		t.Fatal("choosing a draft payload started a run")
	}
	if !model.runT3Action("t3-project:prepareDraft:p1") {
		t.Fatal("the draft project row was not routed")
	}
	if launcher.count() != 0 {
		t.Fatal("preparing a draft launched a run")
	}
	if len(opener.urls) != 1 || !strings.HasPrefix(opener.urls[0], "t3code://new?") {
		t.Fatalf("draft URLs = %v", opener.urls)
	}
	parsed, err := url.Parse(opener.urls[0])
	if err != nil {
		t.Fatal(err)
	}
	if got := parsed.Query().Get("prompt"); got != "Feature: Fixture.\n\n---\ntitle: Fixture\nsource_url: https://example.com/item\n---\n# Fixture\n\nBody with [[Other]] and [[Second]].\n" {
		t.Fatalf("draft prompt = %q", got)
	}
	ws, err := workspace.Load(model.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws.AgentState.Joins(target).Items) != 0 || len(ws.AgentState.RestoreItems(target)) != 1 {
		t.Fatalf("delivered draft did not consume and record joins: %+v %+v", ws.AgentState.Joins(target), ws.AgentState.RestoreItems(target))
	}

	// A second fixture with a failing opener must keep the joins pending.
	dir = t.TempDir()
	model, _, opener, _ = t3PayloadFixture(t, dir)
	opener.err = os.ErrPermission
	if !model.runT3Action("t3-mode:"+string(handoff.ModePrepareDraft)) ||
		!model.runT3Action("t3-payload:prepareDraft:text") ||
		!model.runT3Action("t3-project:prepareDraft:p1") {
		t.Fatal("the failing draft flow was not routed")
	}
	ws, err = workspace.Load(model.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if joins := ws.AgentState.Joins(target); len(joins.Items) != 1 {
		t.Fatalf("a failed draft delivery consumed joins: %+v", joins.Items)
	}
}

func TestUIT3StartRejectsARevisionChangeAfterThePayloadChooser(t *testing.T) {
	dir := t.TempDir()
	model, note, _, launcher := t3PayloadFixture(t, dir)
	if !model.runT3Action("t3-mode:" + string(handoff.ModeStartAndTrack)) {
		t.Fatal("mode was not routed")
	}
	if !model.runT3Action("t3-payload:startAndTrack:text") {
		t.Fatal("payload was not routed")
	}
	if err := os.WriteFile(note, []byte("---\ntitle: Fixture\n---\n# Changed\n\nExternal edit.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !model.runT3Action("t3-project:startAndTrack:p1") {
		t.Fatal("the project row was not routed")
	}
	if launcher.count() != 0 {
		t.Fatalf("a changed source launched %d times", launcher.count())
	}
	if !strings.Contains(strings.ToLower(model.message), "changed") && !strings.Contains(strings.ToLower(model.message), "reopen") {
		t.Fatalf("no stale-source message was shown: %q", model.message)
	}
	ws, err := workspace.Load(model.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if joins := ws.AgentState.Joins(agents.Target{CardID: "card-1"}); len(joins.Items) != 1 {
		t.Fatalf("a refused start consumed joins: %+v", joins.Items)
	}
}

func TestUIT3FailedLaunchRecordsNothingAndKeepsJoins(t *testing.T) {
	dir := t.TempDir()
	model, _, _, launcher := t3PayloadFixture(t, dir)
	target := agents.Target{CardID: "card-1"}
	launcher.result = automation.FailedLaunch("fixture failure")

	if !model.runT3Action("t3-mode:"+string(handoff.ModeStartAndTrack)) ||
		!model.runT3Action("t3-payload:startAndTrack:text") ||
		!model.runT3Action("t3-project:startAndTrack:p1") {
		t.Fatal("the failing start flow was not routed")
	}
	if launcher.count() != 1 {
		t.Fatalf("failed start attempted %d launches", launcher.count())
	}
	ws, err := workspace.Load(model.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws.Automation.Runs) != 0 {
		t.Fatalf("a failed launch recorded runs: %+v", ws.Automation.Runs)
	}
	if joins := ws.AgentState.Joins(target); len(joins.Items) != 1 {
		t.Fatalf("a failed launch consumed joins: %+v", joins.Items)
	}
	if indicator := model.t3AttachedIndicator(); indicator != "" {
		t.Fatalf("a failed launch showed an indicator: %q", indicator)
	}
}

func TestUIT3LinkedNoteBoardTaskSendsTheNoteButTracksTheTask(t *testing.T) {
	dir := t.TempDir()
	t3FixtureCatalog(t, dir)
	vault := filepath.Join(dir, "vault")
	if err := os.MkdirAll(filepath.Join(vault, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(vault, "Linked Note.md")
	linkedText := "---\ntitle: Linked Note\n---\n# Linked Note\n\nLinked body.\n"
	if err := os.WriteFile(linked, []byte(linkedText), 0o600); err != nil {
		t.Fatal(err)
	}
	boardPath := filepath.Join(vault, "Board.md")
	boardText := "---\nkanban-plugin: board\n---\n## To do\n- [ ] [[Linked Note]]\n## Done\n"
	if err := os.WriteFile(boardPath, []byte(boardText), 0o600); err != nil {
		t.Fatal(err)
	}
	canonicalLinked, err := canonicalPath(linked)
	if err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	ws.AddVault("vault-1", vault)
	ws.AgentState.AddJoinPrompt(agents.Target{CardID: "note:" + canonicalLinked}, "Spec", "Note prompt.")
	workspacePath := filepath.Join(dir, "workspace.json")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	launcher := &uiLauncher{result: automation.StartedRunLaunch(automation.ThreadRef{ThreadID: "thread-task"})}
	model, err := New(Options{WorkspacePath: workspacePath, NoColor: true, AutomationLauncher: launcher})
	if err != nil {
		t.Fatal(err)
	}
	if err := model.openBoard(boardPath, true); err != nil {
		t.Fatal(err)
	}
	boardPath = model.board.path
	boardRevision := model.board.snapshot.Revision.String()

	if !model.runT3Action("t3-mode:" + string(handoff.ModeStartAndTrack)) {
		t.Fatal("mode was not routed")
	}
	if !model.runT3Action("t3-payload:startAndTrack:text") {
		t.Fatal("payload was not routed")
	}
	if !model.runT3Action("t3-project:startAndTrack:p1") {
		t.Fatal("project was not routed")
	}
	if launcher.count() != 1 {
		t.Fatalf("linked-note task launched %d times", launcher.count())
	}
	want := "Note prompt.\n\n" + linkedText
	if got := launcher.calls[0].Prompt; got != want {
		t.Fatalf("linked-note prompt = %q, want %q", got, want)
	}
	ws, err = workspace.Load(model.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	item := model.selectedBoardItem()
	if item == nil {
		t.Fatal("the task was no longer selected")
	}
	key := handoff.BoardKey(boardPath, item.ID)
	if len(ws.Automation.Runs) != 1 || ws.Automation.Runs[0].CardKey != key ||
		ws.Automation.Runs[0].CardTitle != item.Text || ws.Automation.Runs[0].CardRevision != boardRevision {
		t.Fatalf("tracking identity = %+v, want key %q title %q revision %q", ws.Automation.Runs, key, item.Text, boardRevision)
	}
	if indicator := model.t3AttachedIndicator(); !strings.Contains(indicator, "T3 in progress") {
		t.Fatalf("task indicator = %q", indicator)
	}
}

func TestDraftJoinConsumptionPreservesAConcurrentWorkspaceUpdate(t *testing.T) {
	model, _, _, _ := t3PayloadFixture(t, t.TempDir())
	target := agents.Target{CardID: "card-1"}
	before := model.ws.AgentState.Joins(target).Items
	if err := workspace.Mutate(model.workspacePath, func(latest *workspace.Workspace) error {
		latest.AgentState.AddJoinPrompt(target, "Later", "Added concurrently.")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	model.consumeT3JoinsAfterDraft(target, []string{before[0].ID})
	stored, err := workspace.Load(model.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	remaining := stored.AgentState.Joins(target).Items
	if len(remaining) != 1 || remaining[0].ID == before[0].ID || len(stored.AgentState.RestoreItems(target)) != 1 {
		t.Fatalf("concurrent join was not preserved or handed-off join was not consumed: %+v", remaining)
	}
}
