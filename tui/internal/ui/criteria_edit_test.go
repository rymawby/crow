package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/filters"
	"crow/tui/internal/markdown"
)

func mustAddFilter(t *testing.T, m *Model, filter filters.Filter) filters.Filter {
	t.Helper()
	saved, err := m.ws.Filters.Add(filter)
	if err != nil {
		t.Fatal(err)
	}
	if !m.saveWorkspace() {
		t.Fatal("saving the workspace failed")
	}
	return saved
}

func TestEditSavedFilterSeedsEveryCriterionAndKeepsStableIdentity(t *testing.T) {
	dir := t.TempDir()
	alpha := writeNote(t, dir, "alpha.md", "---\nproject: Studio\nsource: obsidian\nstatus: work\ntags: [keep]\n---\n# Alpha\nlaunch plan\n")
	beta := writeNote(t, dir, "beta.md", "---\nproject: Studio\nsource: obsidian\nstatus: work\ntags: [keep]\n---\n# Beta\nlaunch plan\n")
	gamma := writeNote(t, dir, "gamma.md", "---\nproject: Other\nsource: markdown\nstatus: backlog\ntags: [misc]\n---\n# Gamma\nother\n")
	m := newLegacyTestModel(t, Options{Paths: []string{alpha, beta, gamma}})
	locked := false
	available := true
	original := mustAddFilter(t, m, filters.Filter{
		Name:           "Studio launch",
		Text:           "launch",
		Projects:       []string{"Studio"},
		Sources:        []string{"obsidian"},
		Tags:           []string{"keep"},
		Statuses:       []markdown.Workflow{markdown.Work},
		RequireAllTags: true,
		Locked:         &locked,
		Available:      &available,
		ParentView:     "Work",
	})
	m.dispatchPalette("filter:" + original.ID)
	if m.view != original.ID {
		t.Fatalf("view = %q, want the saved filter", m.view)
	}
	// A live text filter is transient and must survive a saved-criteria edit.
	m.filter = "plan"
	// Select Beta, the second visible Work card, so the edit proves the
	// selection stays on that card.
	for col, workflow := range m.visibleWorkflows() {
		if workflow != markdown.Work {
			continue
		}
		cards := m.columnCards(col)
		for row, card := range cards {
			if card.Projection.Title == "Beta" {
				m.selection = position{Col: col, Row: row}
			}
		}
	}
	if focus := m.focusedCard(); focus == nil || focus.Projection.Title != "Beta" {
		t.Fatalf("focus = %#v, want Beta before editing", focus)
	}

	m.dispatchPalette("filter-edit:" + original.ID)
	expectPromptKind(t, m, "filter-name")
	if m.prompt.value != "Studio launch" {
		t.Fatalf("seeded name = %q", m.prompt.value)
	}
	answerPrompt(t, m, "Studio launch edited")
	expectPromptKind(t, m, "filter-text")
	if m.prompt.value != "launch" {
		t.Fatalf("seeded text = %q", m.prompt.value)
	}
	answerPrompt(t, m, "launch")
	expectPromptKind(t, m, "filter-projects")
	if m.prompt.value != "Studio" {
		t.Fatalf("seeded projects = %q", m.prompt.value)
	}
	answerPrompt(t, m, "Studio")
	expectPromptKind(t, m, "filter-sources")
	if m.prompt.value != "obsidian" {
		t.Fatalf("seeded sources = %q", m.prompt.value)
	}
	answerPrompt(t, m, "obsidian")
	expectPromptKind(t, m, "filter-tags")
	if m.prompt.value != "keep" {
		t.Fatalf("seeded tags = %q", m.prompt.value)
	}
	answerPrompt(t, m, "keep")
	expectPromptKind(t, m, "filter-tag-mode")
	if m.prompt.value != "all" {
		t.Fatalf("seeded tag mode = %q", m.prompt.value)
	}
	answerPrompt(t, m, "all")
	expectPromptKind(t, m, "filter-statuses")
	if m.prompt.value != "work" {
		t.Fatalf("seeded statuses = %q", m.prompt.value)
	}
	answerPrompt(t, m, "work")
	expectPromptKind(t, m, "filter-conditions")
	if m.prompt.value != "unlocked, available" {
		t.Fatalf("seeded conditions = %q", m.prompt.value)
	}
	answerPrompt(t, m, "unlocked, available")

	if len(m.ws.Filters) != 1 {
		t.Fatalf("filters = %#v, want one edited filter", m.ws.Filters)
	}
	edited := m.ws.Filters[0]
	if edited.ID != original.ID {
		t.Fatalf("ID = %q, want the stable ID %q", edited.ID, original.ID)
	}
	if edited.Name != "Studio launch edited" || edited.Text != "launch" {
		t.Fatalf("edited name/text = %q / %q", edited.Name, edited.Text)
	}
	if edited.ParentView != "Work" {
		t.Fatalf("parent view = %q, want Work", edited.ParentView)
	}
	if !edited.RequireAllTags || len(edited.Projects) != 1 || len(edited.Sources) != 1 ||
		len(edited.Tags) != 1 || len(edited.Statuses) != 1 ||
		edited.Locked == nil || *edited.Locked || edited.Available == nil || !*edited.Available {
		t.Fatalf("edited criteria = %#v", edited)
	}
	if m.view != original.ID {
		t.Fatalf("view = %q, want the edited filter to remain active", m.view)
	}
	// The filter still matches both Work cards; the transient text is untouched.
	if m.filter != "plan" {
		t.Fatalf("transient filter = %q, want it untouched", m.filter)
	}
	if focus := m.focusedCard(); focus == nil || focus.Projection.Title != "Beta" {
		t.Fatalf("focus = %#v, want Beta preserved by identity", focus)
	}
	reloaded := newLegacyTestModelAt(t, m.workspacePath, Options{})
	if len(reloaded.ws.Filters) != 1 || reloaded.ws.Filters[0].ID != original.ID ||
		reloaded.ws.Filters[0].Name != "Studio launch edited" {
		t.Fatalf("persisted filters = %#v", reloaded.ws.Filters)
	}
}

func TestEditSavedFilterPreservesSelectionIdentityWhenEarlierCardsAppear(t *testing.T) {
	dir := t.TempDir()
	alpha := writeNote(t, dir, "alpha.md", "---\nstatus: work\ntags: [misc]\n---\n# Alpha\n")
	beta := writeNote(t, dir, "beta.md", "---\nstatus: work\ntags: [keep]\n---\n# Beta\n")
	gamma := writeNote(t, dir, "gamma.md", "---\nstatus: work\ntags: [keep]\n---\n# Gamma\n")
	m := newLegacyTestModel(t, Options{Paths: []string{alpha, beta, gamma}})
	original := mustAddFilter(t, m, filters.Filter{Name: "Keep", Tags: []string{"keep"}})
	m.dispatchPalette("filter:" + original.ID)
	for col, workflow := range m.visibleWorkflows() {
		if workflow != markdown.Work {
			continue
		}
		for row, card := range m.columnCards(col) {
			if card.Projection.Title == "Gamma" {
				m.selection = position{Col: col, Row: row}
			}
		}
	}
	if focus := m.focusedCard(); focus == nil || focus.Projection.Title != "Gamma" {
		t.Fatalf("focus = %#v, want Gamma before editing", focus)
	}

	m.dispatchPalette("filter-edit:" + original.ID)
	answerPrompt(t, m, "Keep")
	answerPrompt(t, m, "")
	answerPrompt(t, m, "")
	answerPrompt(t, m, "")
	answerPrompt(t, m, "") // clear the tags: tag-mode is skipped
	expectPromptKind(t, m, "filter-statuses")
	answerPrompt(t, m, "")
	expectPromptKind(t, m, "filter-conditions")
	answerPrompt(t, m, "")

	if focus := m.focusedCard(); focus == nil || focus.Projection.Title != "Gamma" {
		t.Fatalf("focus = %#v, want Gamma preserved after Alpha became visible", focus)
	}
	edited, ok := m.ws.Filters.ByID(original.ID)
	if !ok || len(edited.Tags) != 0 {
		t.Fatalf("edited filter = %#v", edited)
	}
}

func TestEditInactiveSavedFilterLeavesTheActiveViewAndSelectionAlone(t *testing.T) {
	dir := t.TempDir()
	alpha := writeNote(t, dir, "alpha.md", "---\nstatus: work\n---\n# Alpha\n")
	beta := writeNote(t, dir, "beta.md", "---\nstatus: work\n---\n# Beta\n")
	m := newLegacyTestModel(t, Options{Paths: []string{alpha, beta}})
	active := mustAddFilter(t, m, filters.Filter{Name: "Active", Text: "alpha"})
	inactive := mustAddFilter(t, m, filters.Filter{Name: "Inactive", Text: "beta"})
	m.dispatchPalette("filter:" + active.ID)
	selection := m.selection

	m.dispatchPalette("filter-edit:" + inactive.ID)
	answerPrompt(t, m, "Inactive edited")
	answerPrompt(t, m, "beta")
	answerPrompt(t, m, "")
	answerPrompt(t, m, "")
	answerPrompt(t, m, "")
	answerPrompt(t, m, "")
	answerPrompt(t, m, "")

	if m.view != active.ID || m.selection != selection {
		t.Fatalf("editing an inactive filter changed view/selection: view=%q selection=%#v", m.view, m.selection)
	}
	if stored, _ := m.ws.Filters.ByID(inactive.ID); stored.Name != "Inactive edited" {
		t.Fatalf("inactive filter = %#v", stored)
	}
	if stored, _ := m.ws.Filters.ByID(active.ID); stored.Name != "Active" || stored.Text != "alpha" {
		t.Fatalf("active filter changed: %#v", stored)
	}
}

func TestEditSavedFilterCancelAndValidationLeaveDefinitionUnchanged(t *testing.T) {
	dir := t.TempDir()
	alpha := writeNote(t, dir, "alpha.md", "# Alpha\nlaunch\n")
	m := newLegacyTestModel(t, Options{Paths: []string{alpha}})
	original := mustAddFilter(t, m, filters.Filter{Name: "Original", Text: "alpha", Statuses: []markdown.Workflow{markdown.Work}})
	m.dispatchPalette("filter:" + original.ID)
	selection := m.selection

	m.dispatchPalette("filter-edit:" + original.ID)
	expectPromptKind(t, m, "filter-name")
	answerPrompt(t, m, "Changed")
	expectPromptKind(t, m, "filter-text")
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.mode != ModeNormal || m.filterDraft != nil {
		t.Fatalf("after cancel: mode=%v draft=%#v", m.mode, m.filterDraft)
	}
	stored, ok := m.ws.Filters.ByID(original.ID)
	if !ok || stored.Name != "Original" || stored.Text != "alpha" {
		t.Fatalf("cancelled edit changed the filter: %#v", stored)
	}
	if m.view != original.ID || m.selection != selection {
		t.Fatalf("cancel changed view/selection: view=%q selection=%#v", m.view, m.selection)
	}

	m.dispatchPalette("filter-edit:" + original.ID)
	answerPrompt(t, m, "Original")
	answerPrompt(t, m, "alpha")
	answerPrompt(t, m, "")
	answerPrompt(t, m, "")
	answerPrompt(t, m, "")
	expectPromptKind(t, m, "filter-statuses")
	answerPrompt(t, m, "someday")
	if m.mode != ModePrompt || m.prompt == nil || m.prompt.kind != "filter-statuses" {
		t.Fatalf("invalid status closed the builder: mode=%v prompt=%#v", m.mode, m.prompt)
	}
	if !strings.Contains(m.prompt.err, "unknown status") {
		t.Fatalf("prompt error = %q", m.prompt.err)
	}
	if stored, _ := m.ws.Filters.ByID(original.ID); stored.Name != "Original" || stored.Text != "alpha" {
		t.Fatalf("invalid edit changed the filter: %#v", stored)
	}
	answerPrompt(t, m, "work")
	expectPromptKind(t, m, "filter-conditions")
	answerPrompt(t, m, "")
	if stored, _ := m.ws.Filters.ByID(original.ID); len(stored.Statuses) != 1 || stored.Statuses[0] != markdown.Work {
		t.Fatalf("valid retry did not update the filter: %#v", stored)
	}
}

func TestEditSavedFilterMovesFocusWhenTheSelectedCardNoLongerMatches(t *testing.T) {
	dir := t.TempDir()
	alpha := writeNote(t, dir, "alpha.md", "---\nstatus: work\ntags: [misc]\n---\n# Alpha\n")
	beta := writeNote(t, dir, "beta.md", "---\nstatus: work\ntags: [keep]\n---\n# Beta\n")
	m := newLegacyTestModel(t, Options{Paths: []string{alpha, beta}})
	original := mustAddFilter(t, m, filters.Filter{Name: "Keep", Tags: []string{"keep"}})
	m.dispatchPalette("filter:" + original.ID)
	if focus := m.focusedCard(); focus == nil || focus.Projection.Title != "Beta" {
		t.Fatalf("focus = %#v, want Beta", focus)
	}

	m.dispatchPalette("filter-edit:" + original.ID)
	answerPrompt(t, m, "Keep")
	answerPrompt(t, m, "Alpha")
	answerPrompt(t, m, "")
	answerPrompt(t, m, "")
	answerPrompt(t, m, "") // tags cleared
	answerPrompt(t, m, "")
	answerPrompt(t, m, "")
	if focus := m.focusedCard(); focus == nil || focus.Projection.Title != "Alpha" {
		t.Fatalf("focus = %#v, want the nearest visible card Alpha", focus)
	}
	if !strings.Contains(strings.ToLower(m.message), "no longer matches") {
		t.Fatalf("message = %q, want a selection-change notice", m.message)
	}
}

func TestEditSavedFilterMovesToAnotherColumnWhenTheSelectedColumnBecomesEmpty(t *testing.T) {
	dir := t.TempDir()
	alpha := writeNote(t, dir, "alpha.md", "---\nstatus: backlog\n---\n# Alpha\n")
	beta := writeNote(t, dir, "beta.md", "---\nstatus: work\n---\n# Beta\n")
	m := newLegacyTestModel(t, Options{Paths: []string{alpha, beta}})
	original := mustAddFilter(t, m, filters.Filter{Name: "All", ParentView: "All work"})
	m.dispatchPalette("filter:" + original.ID)
	for col, workflow := range m.visibleWorkflows() {
		if workflow == markdown.Work {
			m.selection = position{Col: col, Row: 0}
		}
	}
	if focus := m.focusedCard(); focus == nil || focus.Projection.Title != "Beta" {
		t.Fatalf("focus = %#v, want Beta", focus)
	}

	m.dispatchPalette("filter-edit:" + original.ID)
	answerPrompt(t, m, "All")
	answerPrompt(t, m, "Alpha")
	answerPrompt(t, m, "")
	answerPrompt(t, m, "")
	answerPrompt(t, m, "")
	answerPrompt(t, m, "")
	answerPrompt(t, m, "")
	if focus := m.focusedCard(); focus == nil || focus.Projection.Title != "Alpha" {
		t.Fatalf("focus = %#v, want Alpha in the remaining column", focus)
	}
}

func TestEditStandaloneViewClearsAHiddenBoardSelection(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n- [ ] Beta\n## Done\n- [ ] Gamma\n")
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	view := m.ws.AddStandaloneView(workspaceView(boardPath, "Beta view", "beta"))
	if !m.saveWorkspace() {
		t.Fatal("saving the workspace failed")
	}
	m.dispatchPalette("sview:" + view.ID)
	if item := m.selectedBoardItem(); item == nil || item.Text != "Beta" {
		t.Fatalf("selected item = %#v, want Beta", item)
	}

	m.dispatchPalette("sview-edit:" + view.ID)
	answerPrompt(t, m, "Beta view")
	answerPrompt(t, m, "gamma")

	if m.selectedBoardItem() != nil {
		t.Fatalf("a hidden task stayed selected: %#v", m.selectedBoardItem())
	}
	if m.board.selection.Row != -1 {
		t.Fatalf("selection row = %d, want cleared", m.board.selection.Row)
	}
	if !strings.Contains(strings.ToLower(m.message), "selection cleared") {
		t.Fatalf("message = %q, want a cleared-selection notice", m.message)
	}
}

func TestEditStandaloneViewSeedsAndUpdatesTheAppliedBoardWithoutWritingIt(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n- [ ] Beta\n## Done\n- [ ] Gamma\n")
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	view := m.ws.AddStandaloneView(workspaceView(boardPath, "Beta view", "beta"))
	if !m.saveWorkspace() {
		t.Fatal("saving the workspace failed")
	}
	before := readFile(t, boardPath)
	m.dispatchPalette("sview:" + view.ID)
	if m.screen != ScreenBoard || m.board == nil || m.board.filter != "beta" {
		t.Fatalf("applied view: screen=%v filter=%q", m.screen, m.board.filter)
	}
	if item := m.selectedBoardItem(); item == nil || item.Text != "Beta" {
		t.Fatalf("selected item = %#v, want Beta", item)
	}

	m.dispatchPalette("sview-edit:" + view.ID)
	expectPromptKind(t, m, "sview-edit-name")
	if m.prompt.value != "Beta view" {
		t.Fatalf("seeded view name = %q", m.prompt.value)
	}
	answerPrompt(t, m, "Renamed view")
	expectPromptKind(t, m, "sview-edit-text")
	if m.prompt.value != "beta" {
		t.Fatalf("seeded view text = %q", m.prompt.value)
	}
	answerPrompt(t, m, "a")

	stored, ok := m.ws.StandaloneView(view.ID)
	if !ok || stored.Name != "Renamed view" || stored.Text != "a" || stored.BoardPath != view.BoardPath {
		t.Fatalf("edited standalone view = %#v", stored)
	}
	if len(m.ws.StandaloneViews) != 1 {
		t.Fatalf("standalone views = %#v, want one", m.ws.StandaloneViews)
	}
	if m.board.filter != "a" {
		t.Fatalf("board filter = %q, want the edited saved text", m.board.filter)
	}
	if item := m.selectedBoardItem(); item == nil || item.Text != "Beta" {
		t.Fatalf("selected item = %#v, want Beta preserved by identity", item)
	}
	if readFile(t, boardPath) != before {
		t.Fatal("editing a standalone view wrote to the board file")
	}
	reloaded := newLegacyTestModelAt(t, m.workspacePath, Options{})
	stored, ok = reloaded.ws.StandaloneView(view.ID)
	if !ok || stored.Name != "Renamed view" || stored.Text != "a" {
		t.Fatalf("persisted standalone view = %#v", stored)
	}
}

func TestEditStandaloneViewLeavesAnUnappliedLiveFilterAlone(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n- [ ] Beta\n")
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	view := m.ws.AddStandaloneView(workspaceView(boardPath, "Beta view", "beta"))
	if !m.saveWorkspace() {
		t.Fatal("saving the workspace failed")
	}
	m.board.filter = "Alpha"

	m.dispatchPalette("sview-edit:" + view.ID)
	answerPrompt(t, m, "Beta view")
	answerPrompt(t, m, "Gamma")

	if m.board.filter != "Alpha" {
		t.Fatalf("editing an unapplied view replaced the live filter: %q", m.board.filter)
	}
	stored, ok := m.ws.StandaloneView(view.ID)
	if !ok || stored.Text != "Gamma" {
		t.Fatalf("stored view = %#v", stored)
	}
}

func TestEditStandaloneViewCancelAndValidationPreserveTheDefinition(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n")
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	view := m.ws.AddStandaloneView(workspaceView(boardPath, "Alpha view", "alpha"))
	if !m.saveWorkspace() {
		t.Fatal("saving the workspace failed")
	}
	before := readFile(t, boardPath)

	m.dispatchPalette("sview-edit:" + view.ID)
	answerPrompt(t, m, "Changed")
	expectPromptKind(t, m, "sview-edit-text")
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.mode != ModeNormal || m.prompt != nil {
		t.Fatalf("after cancel: mode=%v prompt=%#v", m.mode, m.prompt)
	}
	stored, ok := m.ws.StandaloneView(view.ID)
	if !ok || stored.Name != "Alpha view" || stored.Text != "alpha" {
		t.Fatalf("cancel changed the view: %#v", stored)
	}

	m.dispatchPalette("sview-edit:" + view.ID)
	answerPrompt(t, m, "   ")
	if m.mode != ModePrompt || m.prompt == nil || m.prompt.kind != "sview-edit-name" {
		t.Fatalf("blank name closed the editor: mode=%v prompt=%#v", m.mode, m.prompt)
	}
	if !strings.Contains(m.prompt.err, "name") {
		t.Fatalf("blank-name error = %q", m.prompt.err)
	}
	answerPrompt(t, m, "Alpha view")
	expectPromptKind(t, m, "sview-edit-text")
	answerPrompt(t, m, "   ")
	if m.mode != ModePrompt || m.prompt == nil || m.prompt.kind != "sview-edit-text" {
		t.Fatalf("blank text closed the editor: mode=%v prompt=%#v", m.mode, m.prompt)
	}
	if !strings.Contains(strings.ToLower(m.prompt.err), "text") {
		t.Fatalf("blank-text error = %q", m.prompt.err)
	}
	answerPrompt(t, m, "alpha")
	if readFile(t, boardPath) != before {
		t.Fatal("editing or cancelling a standalone view wrote to the board file")
	}
}

func TestPaletteOffersEditActionsForSavedFiltersAndStandaloneViews(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n")
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	// This domain test exercises legacy aggregate saved-filter palette rows;
	// force the retained internal workspace surface rather than a public board.
	m.screen = ScreenWorkspace
	m.board = nil
	filter := mustAddFilter(t, m, filters.Filter{Name: "Duplicate", Text: "alpha", ParentView: "All work"})
	mustAddFilter(t, m, filters.Filter{Name: "Duplicate", Text: "beta", ParentView: "Work"})
	view := m.ws.AddStandaloneView(workspaceView(boardPath, "Duplicate", "alpha"))
	if !m.saveWorkspace() {
		t.Fatal("saving the workspace failed")
	}

	items := m.buildPaletteItems()
	byID := map[string]paletteItem{}
	for _, item := range items {
		byID[item.ID] = item
	}
	filterEdit, ok := byID["filter-edit:"+filter.ID]
	if !ok || !filterEdit.Enabled || !strings.Contains(filterEdit.Title, "Edit saved view") {
		t.Fatalf("filter edit row = %#v (present=%v)", filterEdit, ok)
	}
	if filterEdit.Detail != "All work" {
		t.Fatalf("duplicate filter edit detail = %q, want the parent view", filterEdit.Detail)
	}
	viewEdit, ok := byID["sview-edit:"+view.ID]
	if !ok || !viewEdit.Enabled || !strings.Contains(viewEdit.Title, "Edit saved board view") {
		t.Fatalf("standalone view edit row = %#v (present=%v)", viewEdit, ok)
	}
	if viewEdit.Detail == "" {
		t.Fatal("a standalone view edit row needs board detail")
	}
}

func TestEditingAnotherStandaloneViewWithTheSameTextKeepsTheAppliedView(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n- [ ] Beta\n")
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	active := m.ws.AddStandaloneView(workspaceView(boardPath, "Active", "alpha"))
	inactive := m.ws.AddStandaloneView(workspaceView(boardPath, "Inactive", "alpha"))
	m.dispatchPalette("sview:" + active.ID)
	m.dispatchPalette("sview-edit:" + inactive.ID)
	answerPrompt(t, m, "Updated")
	answerPrompt(t, m, "beta")
	if m.board.filter != "alpha" {
		t.Fatalf("editing the inactive view changed the active filter to %q", m.board.filter)
	}
}

func TestFailedFilterEditDoesNotChangeTheLiveDefinition(t *testing.T) {
	m := newLegacyTestModel(t, Options{})
	original := mustAddFilter(t, m, filters.Filter{Name: "Original", Text: "alpha"})
	m.workspacePath = t.TempDir()
	m.filterDraft = &filterDraft{id: original.ID, name: "Changed", text: "beta"}
	if err := m.finishSaveFilter(); err == nil {
		t.Fatal("saving to a directory should fail")
	}
	if current, _ := m.ws.Filters.ByID(original.ID); current.Name != original.Name || current.Text != original.Text {
		t.Fatalf("failed save changed the live filter: %+v", current)
	}
}
