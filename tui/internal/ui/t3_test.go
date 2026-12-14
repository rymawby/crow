package ui

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"crow/tui/internal/automation"
	"crow/tui/internal/handoff"
	"crow/tui/internal/workspace"
)

type uiLauncher struct {
	mu     sync.Mutex
	calls  []automation.Handoff
	result automation.LaunchResult
}

func (l *uiLauncher) Launch(hand automation.Handoff) automation.LaunchResult {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, hand)
	return l.result
}

func (l *uiLauncher) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.calls)
}

func uiT3Model(t *testing.T, dir string) (*Model, string) {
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
	model := uiAutomationModel(t, dir)
	_ = workspace.New()
	return model, catalog
}

func TestUIT3ModeChoicesShowBothWithGuidance(t *testing.T) {
	dir := t.TempDir()
	model, _ := uiT3Model(t, dir)
	choices := model.t3ModeChoices()
	if len(choices) != 2 {
		t.Fatalf("mode choices = %+v", choices)
	}
	for _, choice := range choices {
		if !choice.Available() {
			t.Fatalf("choice %q unavailable: %s", choice.Label, choice.UnavailableReason)
		}
	}
	projects := model.t3ProjectChoices(handoff.ModeStartAndTrack)
	if len(projects) != 1 || projects[0].ID != "p1" {
		t.Fatalf("start projects = %+v", projects)
	}
	drafts := model.t3ProjectChoices(handoff.ModePrepareDraft)
	if len(drafts) != 1 {
		t.Fatalf("draft projects = %+v", drafts)
	}
}

func TestUIT3DraftNeverStartsAndStartTracksThenCompletes(t *testing.T) {
	dir := t.TempDir()
	model, _ := uiT3Model(t, dir)
	launcher := &uiLauncher{result: automation.StartedRunLaunch(automation.ThreadRef{ThreadID: "thread-ui", ProjectID: "p1", RunID: "run-ui"})}

	draft, err := model.t3StartWith(launcher, handoff.ModePrepareDraft, "p1", "Build", "Build the card")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(draft.Draft.URL, "t3code://new?") || launcher.count() != 0 {
		t.Fatalf("draft = %+v launches = %d", draft, launcher.count())
	}
	if ws, err := workspace.Load(model.workspacePath); err != nil || len(ws.Automation.Runs) != 0 {
		t.Fatalf("draft persisted a run: %+v err = %v", ws, err)
	}

	started, err := model.t3StartWith(launcher, handoff.ModeStartAndTrack, "p1", "Build", "Build the card")
	if err != nil {
		t.Fatal(err)
	}
	if launcher.count() != 1 || !started.Persisted || started.Run.ThreadID != "thread-ui" {
		t.Fatalf("started = %+v launches = %d", started, launcher.count())
	}
	if indicator := model.t3AttachedIndicator(); !strings.Contains(indicator, "T3 in progress") {
		t.Fatalf("indicator = %q", indicator)
	}
	if _, err := model.t3StartWith(launcher, handoff.ModeStartAndTrack, "p1", "Again", "Again"); err == nil {
		t.Fatal("a duplicate manual start succeeded")
	}
	if launcher.count() != 1 {
		t.Fatalf("duplicate launched %d times", launcher.count())
	}
	if count, err := model.t3CompleteSelected(); err != nil || count != 1 {
		t.Fatalf("complete = %d err = %v", count, err)
	}
	if indicator := model.t3AttachedIndicator(); indicator != "" {
		t.Fatalf("completed indicator = %q", indicator)
	}
}

func TestUIT3ActionsNeverStartOnProjectSelectionAlone(t *testing.T) {
	dir := t.TempDir()
	model, _ := uiT3Model(t, dir)
	launcher := &uiLauncher{result: automation.StartedRunLaunch(automation.ThreadRef{ThreadID: "thread-ui"})}
	items := model.t3ContextActions()
	var startID, draftID string
	for _, item := range items {
		switch item.ID {
		case "t3-mode:" + string(handoff.ModeStartAndTrack):
			startID = item.ID
		case "t3-mode:" + string(handoff.ModePrepareDraft):
			draftID = item.ID
		}
	}
	if startID == "" || draftID == "" {
		t.Fatalf("T3 mode rows missing: %+v", items)
	}
	if !model.runT3Action(startID) || !model.runT3Action(draftID) {
		t.Fatal("T3 mode rows were not routed")
	}
	if launcher.count() != 0 {
		t.Fatal("choosing a mode started a run")
	}
	if ws, _ := workspace.Load(model.workspacePath); len(ws.Automation.Runs) != 0 {
		t.Fatal("choosing a mode recorded a run")
	}
}

func TestUIT3StartRejectsAStaleBoardTask(t *testing.T) {
	dir := t.TempDir()
	model, _ := uiT3Model(t, dir)
	boardPath := filepath.Join(dir, "Board.md")
	boardText := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Task A\n## Done\n"
	if err := os.WriteFile(boardPath, []byte(boardText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := model.openBoard(boardPath, true); err != nil {
		t.Fatal(err)
	}
	launcher := &uiLauncher{result: automation.StartedRunLaunch(automation.ThreadRef{ThreadID: "thread-stale"})}
	if _, err := model.t3StartWith(launcher, handoff.ModeStartAndTrack, "p1", "Build", "Build the card"); err != nil {
		t.Fatal(err)
	}
	if _, err := model.t3CompleteSelected(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(boardPath, []byte(boardText+"- [ ] External edit\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := model.t3StartWith(launcher, handoff.ModeStartAndTrack, "p1", "Build", "Build the card"); err == nil {
		t.Fatal("a stale board target was accepted")
	}
	if launcher.count() != 1 {
		t.Fatalf("stale start launched %d times", launcher.count())
	}
}

func TestUIT3DetachedBoardRunIsVisibleAndClearable(t *testing.T) {
	dir := t.TempDir()
	model, _ := uiT3Model(t, dir)
	boardPath := filepath.Join(dir, "Board.md")
	boardText := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Task A\n## Done\n"
	if err := os.WriteFile(boardPath, []byte(boardText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := model.openBoard(boardPath, true); err != nil {
		t.Fatal(err)
	}
	boardPath = model.board.path
	launcher := &uiLauncher{result: automation.StartedRunLaunch(automation.ThreadRef{ThreadID: "thread-detached"})}
	if _, err := model.t3StartWith(launcher, handoff.ModeStartAndTrack, "p1", "Build", "Build the card"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(boardPath, []byte(boardText+"- [ ] External edit\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := model.rebuildBoard(boardPath); err != nil {
		t.Fatal(err)
	}
	var clearID string
	for _, item := range model.t3ContextActions() {
		if strings.HasPrefix(item.ID, "t3-complete-run:") {
			clearID = item.ID
		}
	}
	if clearID == "" {
		t.Fatal("the detached T3 run was not offered for clearing")
	}
	if !model.runT3Action(clearID) {
		t.Fatal("detached completion was not routed")
	}
	status, err := model.automationStatus()
	if err != nil {
		t.Fatal(err)
	}
	if len(status.ActiveRuns) != 0 {
		t.Fatalf("detached run stayed active: %+v", status.ActiveRuns)
	}
}
