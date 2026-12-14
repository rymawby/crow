package ui

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"crow/tui/internal/display"
	"crow/tui/internal/filters"
	"crow/tui/internal/markdown"
	"crow/tui/internal/workspace"
)

// filterDraft is the stepped saved-filter builder. A dedicated form is replaced
// by sequential prompts in the terminal so it works at narrow widths and reuses
// the tested prompt input.
type filterDraft struct {
	// id is non-empty when an existing saved filter is being edited in place.
	// An empty id means the draft will create a new filter.
	id        string
	parent    string
	name      string
	text      string
	projects  []string
	sources   []string
	tags      []string
	allTags   bool
	statuses  []markdown.Workflow
	locked    *bool
	available *bool
}

func (d *filterDraft) stepTitle(step string) string {
	if d != nil && d.id != "" {
		return "Edit saved view · " + step
	}
	return "Save filter · " + step
}

func (m *Model) beginSaveFilter() {
	parent := m.view
	if parent == "" {
		parent = filters.DefaultParentView
	}
	if current := m.activeSavedFilter(); current != nil {
		parent = current.ParentOr(filters.DefaultParentView)
	}
	m.filterDraft = &filterDraft{parent: parent, text: strings.TrimSpace(m.filter)}
	m.openPrompt("filter-name", m.filterDraft.stepTitle("name"), "", "A name is required. Duplicate names are allowed and distinguished by detail.")
}

// beginEditFilter reopens the stepped builder seeded from an existing saved
// filter. The stable ID is kept so the edit replaces that definition in place
// instead of creating a duplicate.
func (m *Model) beginEditFilter(id string) {
	current, ok := m.ws.Filters.ByID(id)
	if !ok {
		m.setMessage("That saved view no longer exists.", false)
		return
	}
	m.filterDraft = &filterDraft{
		id:        current.ID,
		parent:    current.ParentOr(filters.DefaultParentView),
		name:      current.Name,
		text:      current.Text,
		projects:  append([]string(nil), current.Projects...),
		sources:   append([]string(nil), current.Sources...),
		tags:      append([]string(nil), current.Tags...),
		allTags:   current.RequireAllTags,
		statuses:  append([]markdown.Workflow(nil), current.Statuses...),
		locked:    copyBool(current.Locked),
		available: copyBool(current.Available),
	}
	m.openPrompt("filter-name", m.filterDraft.stepTitle("name"), current.Name, "A name is required. Duplicate names are allowed and distinguished by detail.")
}

func (m *Model) submitFilterStep(kind, value string) error {
	if m.filterDraft == nil {
		return errors.New("the filter builder is no longer open")
	}
	draft := m.filterDraft
	switch kind {
	case "filter-name":
		if value == "" {
			return errors.New("a saved filter needs a name")
		}
		draft.name = value
		m.openPrompt("filter-text", draft.stepTitle("text"), draft.text, "Text matches only the card title and preview. Enter skips this field.")
	case "filter-text":
		draft.text = value
		m.openPrompt("filter-projects", draft.stepTitle("projects"), strings.Join(draft.projects, ", "), "Comma-separated project names. Enter keeps the current value.")
	case "filter-projects":
		draft.projects = filters.ParseGroups(value)
		m.openPrompt("filter-sources", draft.stepTitle("sources"), strings.Join(draft.sources, ", "), "Comma-separated sources such as markdown or obsidian.")
	case "filter-sources":
		draft.sources = filters.ParseGroups(value)
		m.openPrompt("filter-tags", draft.stepTitle("tags"), strings.Join(draft.tags, ", "), "Comma-separated tags. Enter leaves tags unrestricted.")
	case "filter-tags":
		draft.tags = filters.ParseGroups(value)
		if len(draft.tags) > 0 {
			mode := "any"
			if draft.allTags {
				mode = "all"
			}
			m.openPrompt("filter-tag-mode", draft.stepTitle("tag match"), mode, "Enter all or any. All requires every tag.")
			return nil
		}
		m.openPrompt("filter-statuses", draft.stepTitle("statuses"), workflowList(draft.statuses), "Comma-separated statuses: triage, backlog, work, done, archive. Enter allows any.")
	case "filter-tag-mode":
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "all":
			draft.allTags = true
		case "any":
			draft.allTags = false
		default:
			return errors.New("enter all or any for the tag match")
		}
		m.openPrompt("filter-statuses", draft.stepTitle("statuses"), workflowList(draft.statuses), "Comma-separated statuses: triage, backlog, work, done, archive. Enter allows any.")
	case "filter-statuses":
		statuses, err := filters.ParseStatuses(value)
		if err != nil {
			return err
		}
		draft.statuses = statuses
		m.openPrompt("filter-conditions", draft.stepTitle("availability"), conditionsValue(draft.locked, draft.available), "Comma-separated: locked, unlocked, available, missing. Enter allows both.")
	case "filter-conditions":
		locked, available, err := parseConditions(value)
		if err != nil {
			return err
		}
		draft.locked = locked
		draft.available = available
		return m.finishSaveFilter()
	default:
		return errors.New("unknown filter step")
	}
	return nil
}

func (m *Model) finishSaveFilter() error {
	draft := m.filterDraft
	if draft == nil {
		return errors.New("the filter builder is no longer open")
	}
	filter := filters.Filter{
		ID:             draft.id,
		Name:           draft.name,
		Text:           draft.text,
		Projects:       draft.projects,
		Sources:        draft.sources,
		Tags:           draft.tags,
		Statuses:       draft.statuses,
		RequireAllTags: draft.allTags,
		Locked:         draft.locked,
		Available:      draft.available,
		ParentView:     draft.parent,
	}
	editing := draft.id != ""
	var anchor workspaceSelectionAnchor
	if editing && m.screen == ScreenWorkspace && m.view == draft.id {
		anchor = m.captureWorkspaceSelection()
	}
	previousFilters := slices.Clone(m.ws.Filters)
	var saved filters.Filter
	var err error
	if editing {
		saved, err = m.ws.Filters.Update(filter)
	} else {
		saved, err = m.ws.Filters.Add(filter)
	}
	if err != nil {
		return err
	}
	if !m.saveWorkspace() {
		m.ws.Filters = previousFilters
		return errors.New("the saved filter could not be persisted")
	}
	m.filterDraft = nil
	if !editing {
		m.filter = ""
		m.setView(saved.ID)
		m.setMessage("Saved view "+display.SanitizeLine(saved.Name)+".", false)
		return nil
	}
	if m.screen == ScreenWorkspace && m.view == saved.ID {
		preserved := m.restoreWorkspaceSelection(anchor)
		m.clampSelection()
		if !preserved && len(m.columnCards(m.selection.Col)) == 0 {
			m.selectFirstCard()
		}
		m.adjustColumns()
		m.ensureVisible()
		if preserved {
			m.setMessage("Updated saved view "+display.SanitizeLine(saved.Name)+".", false)
		} else {
			m.setMessage("Updated saved view "+display.SanitizeLine(saved.Name)+". The selected card no longer matches; focus moved to the nearest visible card.", false)
		}
		return nil
	}
	m.setMessage("Updated saved view "+display.SanitizeLine(saved.Name)+".", false)
	return nil
}

// workspaceSelectionAnchor remembers the selected workspace card by identity so
// a criteria edit can keep it when earlier cards appear or disappear.
type workspaceSelectionAnchor struct {
	path       string
	membership string
}

func (m *Model) captureWorkspaceSelection() workspaceSelectionAnchor {
	var anchor workspaceSelectionAnchor
	if card := m.focusedCard(); card != nil {
		anchor.path = card.Path
		anchor.membership = card.Membership.ID
	}
	return anchor
}

// restoreWorkspaceSelection returns true when the anchored card is still
// visible under the edited criteria.
func (m *Model) restoreWorkspaceSelection(anchor workspaceSelectionAnchor) bool {
	if anchor.path == "" && anchor.membership == "" {
		return false
	}
	for col := range m.visibleWorkflows() {
		for row, card := range m.columnCards(col) {
			same := anchor.path != "" && card.Path == anchor.path
			if !same && anchor.membership != "" {
				same = card.Membership.ID == anchor.membership
			}
			if same {
				m.selection = position{Col: col, Row: row}
				return true
			}
		}
	}
	return false
}

func copyBool(value *bool) *bool {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

// saveCurrentFilter routes Save Current Filter as a View… to the aggregate
// filter form or the standalone board view form.
func (m *Model) saveCurrentFilter() {
	if m.screen == ScreenBoard && m.board != nil {
		m.beginSaveBoardView()
		return
	}
	m.beginSaveFilter()
}

func (m *Model) beginSaveBoardView() {
	if m.board == nil {
		return
	}
	if strings.TrimSpace(m.board.filter) == "" {
		m.setMessage("Filter is already empty; there is nothing to save as a view.", false)
		return
	}
	m.openPrompt("board-view-name", "Save board view · name", "", "The current board filter text is saved with this name. Board bytes are untouched.")
}

func (m *Model) submitBoardViewName(value string) error {
	if m.board == nil {
		return errors.New("no board is open")
	}
	if value == "" {
		return errors.New("a saved view needs a name")
	}
	view := m.ws.AddStandaloneView(workspaceView(m.board.path, value, m.board.filter))
	if !m.saveWorkspace() {
		return errors.New("the saved board view could not be persisted")
	}
	m.setMessage("Saved board view "+display.SanitizeLine(view.Name)+". The board file was not changed.", false)
	return nil
}

// standaloneViewDraft edits one saved board view's name and filter text while
// keeping its stable identity and board reference.
type standaloneViewDraft struct {
	id   string
	name string
	text string
}

func (m *Model) beginEditStandaloneView(id string) {
	view, ok := m.ws.StandaloneView(id)
	if !ok {
		m.setMessage("That saved board view no longer exists.", false)
		return
	}
	m.standaloneDraft = &standaloneViewDraft{
		id:   view.ID,
		name: view.Name,
		text: view.Text,
	}
	m.openPrompt("sview-edit-name", "Edit board view · name", view.Name, "Only the saved name changes; the board file is untouched.")
}

func (m *Model) submitStandaloneEdit(kind, value string) error {
	draft := m.standaloneDraft
	if draft == nil {
		return errors.New("the saved board view editor is no longer open")
	}
	switch kind {
	case "sview-edit-name":
		if value == "" {
			return errors.New("a saved view needs a name")
		}
		draft.name = value
		m.openPrompt("sview-edit-text", "Edit board view · text", draft.text, "Text matches task titles and their own indented Markdown. The board file is untouched.")
	case "sview-edit-text":
		if value == "" {
			return errors.New("a saved board view needs filter text")
		}
		draft.text = value
		return m.finishStandaloneEdit()
	default:
		return errors.New("unknown saved board view step")
	}
	return nil
}

func (m *Model) finishStandaloneEdit() error {
	draft := m.standaloneDraft
	if draft == nil {
		return errors.New("the saved board view editor is no longer open")
	}
	previous, ok := m.ws.StandaloneView(draft.id)
	if !ok {
		return errors.New("that saved board view no longer exists")
	}
	applied := m.screen == ScreenBoard && m.board != nil &&
		m.board.savedViewID == draft.id && m.board.filter == previous.Text
	var anchor boardSelectionAnchor
	if applied {
		anchor = m.captureBoardSelection()
	}
	previousViews := slices.Clone(m.ws.StandaloneViews)
	if !m.ws.UpdateStandaloneView(workspace.StandaloneView{ID: draft.id, Name: draft.name, Text: draft.text}) {
		return errors.New("that saved board view could not be updated")
	}
	if !m.saveWorkspace() {
		m.ws.StandaloneViews = previousViews
		return errors.New("the saved board view could not be persisted")
	}
	m.standaloneDraft = nil
	if applied {
		m.board.filter = draft.text
		preserved := m.restoreBoardSelection(anchor)
		if !preserved {
			// A standalone filter must not leave a card action pointed at a task
			// that the edited criteria hid. Keep the column focus and clear the
			// row selection instead of silently targeting a different task.
			m.board.selection.Row = -1
		}
		m.adjustBoardColumns()
		m.ensureVisible()
		if preserved {
			m.setMessage("Updated saved board view "+display.SanitizeLine(draft.name)+". The board file was not changed.", false)
		} else {
			m.setMessage("Updated saved board view "+display.SanitizeLine(draft.name)+". The selected task no longer matches; selection cleared. The board file was not changed.", false)
		}
		return nil
	}
	m.setMessage("Updated saved board view "+display.SanitizeLine(draft.name)+". The board file was not changed.", false)
	return nil
}

// boardSelectionAnchor remembers a board card by its stable task ID within the
// displayed revision.
type boardSelectionAnchor struct {
	itemID  int
	hasItem bool
}

func (m *Model) captureBoardSelection() boardSelectionAnchor {
	var anchor boardSelectionAnchor
	if item := m.selectedBoardItem(); item != nil {
		anchor.itemID = item.ID
		anchor.hasItem = true
	}
	return anchor
}

func (m *Model) restoreBoardSelection(anchor boardSelectionAnchor) bool {
	if !anchor.hasItem {
		return false
	}
	for col, cards := range m.boardColumns() {
		for row, item := range cards {
			if item.ID == anchor.itemID {
				m.board.selection = position{Col: col, Row: row}
				return true
			}
		}
	}
	return false
}

func (m *Model) applyStandaloneView(id string) {
	view, ok := m.ws.StandaloneView(id)
	if !ok {
		m.setMessage("That saved board view no longer exists.", false)
		return
	}
	if err := m.openBoard(view.BoardPath, true); err != nil {
		m.setMessage("The saved board view could not open its board: "+err.Error(), true)
		return
	}
	m.board.savedViewID = view.ID
	m.board.filter = view.Text
	m.board.selection.Row = 0
	m.clampSelection()
	m.adjustBoardColumns()
	m.ensureVisible()
	m.setMessage("Applied saved board view "+display.SanitizeLine(view.Name)+".", false)
}

func (m *Model) renameFilter(id, name string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("a saved view needs a name")
	}
	if err := m.ws.Filters.Rename(id, name); err != nil {
		return err
	}
	if !m.saveWorkspace() {
		return errors.New("the rename could not be persisted")
	}
	m.setMessage("Renamed saved view to "+display.SanitizeLine(name)+".", false)
	return nil
}

func (m *Model) removeFilter(id string) {
	parent := m.ws.Filters.ParentOf(id, filters.DefaultParentView)
	if !m.ws.Filters.Remove(id) {
		m.setMessage("That saved view no longer exists.", false)
		return
	}
	if !m.saveWorkspace() {
		return
	}
	if m.view == id {
		m.setView(parent)
	}
	m.setMessage("Removed the saved view. Its criterion definition was deleted; no note was changed.", false)
}

func (m *Model) renameStandaloneView(id, name string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("a saved view needs a name")
	}
	if !m.ws.RenameStandaloneView(id, name) {
		return errors.New("that saved board view no longer exists")
	}
	if !m.saveWorkspace() {
		return errors.New("the rename could not be persisted")
	}
	m.setMessage("Renamed saved board view to "+display.SanitizeLine(name)+".", false)
	return nil
}

func (m *Model) removeStandaloneView(id string) {
	if !m.ws.RemoveStandaloneView(id) {
		m.setMessage("That saved board view no longer exists.", false)
		return
	}
	if !m.saveWorkspace() {
		return
	}
	m.setMessage("Removed the saved board view. The board file was not changed.", false)
}

// viewLabel is the visible name of the active view: a saved filter's name or
// the built-in view label.
func (m *Model) viewLabel() string {
	if current := m.activeSavedFilter(); current != nil {
		return current.Name
	}
	if m.view == "" {
		return allWork
	}
	return m.view
}

// filterSummary describes both the transient text search and the active saved
// filter so they are never conflated.
func (m *Model) filterSummary() string {
	var parts []string
	if text := strings.TrimSpace(m.activeFilter()); text != "" {
		parts = append(parts, "filter “"+text+"”")
	}
	if current := m.activeSavedFilter(); current != nil {
		parts = append(parts, "saved “"+current.Name+"”")
	}
	return strings.Join(parts, " · ")
}

func (m *Model) hasActiveFilter() bool {
	return strings.TrimSpace(m.activeFilter()) != "" || m.activeSavedFilter() != nil
}

func (m *Model) anyCardsVisible() bool {
	for index := range m.visibleWorkflows() {
		if len(m.columnCards(index)) > 0 {
			return true
		}
	}
	return false
}

func workflowList(statuses []markdown.Workflow) string {
	values := make([]string, 0, len(statuses))
	for _, status := range statuses {
		values = append(values, string(status))
	}
	return strings.Join(values, ", ")
}

func conditionsValue(locked, available *bool) string {
	var values []string
	if locked != nil {
		if *locked {
			values = append(values, "locked")
		} else {
			values = append(values, "unlocked")
		}
	}
	if available != nil {
		if *available {
			values = append(values, "available")
		} else {
			values = append(values, "missing")
		}
	}
	return strings.Join(values, ", ")
}

func parseConditions(value string) (*bool, *bool, error) {
	var locked, available *bool
	for _, part := range filters.ParseGroups(value) {
		switch strings.ToLower(part) {
		case "locked":
			locked = boolPointer(true)
		case "unlocked":
			locked = boolPointer(false)
		case "available":
			available = boolPointer(true)
		case "missing":
			available = boolPointer(false)
		default:
			return nil, nil, fmt.Errorf("unknown condition %q; use locked, unlocked, available or missing", part)
		}
	}
	return locked, available, nil
}

func boolPointer(value bool) *bool {
	copy := value
	return &copy
}

func workspaceView(boardPath, name, text string) workspace.StandaloneView {
	return workspace.StandaloneView{BoardPath: boardPath, Name: name, Text: text}
}
