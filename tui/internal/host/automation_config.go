package host

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"crow/tui/internal/automation"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
	"crow/tui/internal/workspace"
)

// RuleView is one configured rule plus the exact script state the editor
// surface displays. It never enables or executes anything.
type RuleView struct {
	Rule           automation.Rule
	ScriptPath     string
	ScriptRevision string
	ScriptExists   bool
	ScriptEditable bool
	ScriptPending  bool
	ScriptProblem  string
	Pending        []automation.PendingChange
}

// RuleCatalog is the read-only configuration view used by the terminal rule
// and script editor. Opening it does not write a baseline, acknowledge a
// revision or dispatch an event.
type RuleCatalog struct {
	RulesPath     string
	Folder        string
	RulesRevision string
	Enabled       bool
	Baselined     bool
	RulesError    string
	Rules         []RuleView
	Pending       []automation.PendingChange
}

// RuleCatalog loads the ordered rules and resolves each script path relative to
// the configured automation folder. A relative script is displayed and edited
// at the same path the executor uses with that folder as its working directory.
func (h *Host) RuleCatalog() (RuleCatalog, error) {
	ws, err := workspace.Load(h.workspacePath)
	if err != nil {
		return RuleCatalog{}, err
	}
	disk := h.readAutomation()
	status := h.previewAutomationStatus(ws, disk)
	catalog := RuleCatalog{
		RulesPath:     h.rulesPath(),
		Folder:        h.automationFolder(),
		RulesRevision: status.RulesRevision,
		Enabled:       status.Enabled,
		Baselined:     status.Baselined,
		RulesError:    status.RulesError,
		Pending:       status.Pending,
	}
	if disk.rulesErr != nil {
		return catalog, nil
	}
	for _, rule := range disk.rules.OrderedRules() {
		view := RuleView{Rule: rule}
		for _, change := range status.Pending {
			for _, id := range change.AffectedRuleIDs {
				if id == rule.ID {
					view.Pending = append(view.Pending, change)
					break
				}
			}
		}
		if rule.Action.Kind == automation.ActionScript && strings.TrimSpace(rule.Action.Script) != "" {
			view.ScriptPath = h.resolveScriptPath(rule.Action.Script)
			view.ScriptEditable = h.scriptEditable(view.ScriptPath)
			if snapshot, err := safeio.Read(view.ScriptPath); err == nil {
				view.ScriptExists = true
				view.ScriptRevision = snapshot.Revision.String()
			} else if !errors.Is(err, os.ErrNotExist) {
				view.ScriptProblem = err.Error()
			}
			for _, change := range status.Pending {
				if change.Kind == automation.ChangeScript &&
					automation.CanonicalPath(change.Path) == automation.CanonicalPath(view.ScriptPath) {
					view.ScriptPending = true
					break
				}
			}
		}
		catalog.Rules = append(catalog.Rules, view)
	}
	return catalog, nil
}

// SaveAutomationRules validates an edited rules document, writes it only when
// the current file still matches the reviewed revision and never grants
// permission. The new revision appears as pending until an explicit
// acknowledgment; no event is claimed or dispatched.
func (h *Host) SaveAutomationRules(text, expectedRevision string) (Status, error) {
	if _, err := automation.DecodeRules(text); err != nil {
		return Status{}, fmt.Errorf("the edited automation rules are not valid: %w", err)
	}
	path := h.rulesPath()
	snapshot, err := safeio.Read(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) || expectedRevision != "" {
			return Status{}, err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return Status{}, err
		}
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return Status{}, err
		}
		if _, err := file.WriteString(text); err != nil {
			file.Close()
			return Status{}, err
		}
		if err := file.Sync(); err != nil {
			file.Close()
			return Status{}, err
		}
		if err := file.Close(); err != nil {
			return Status{}, err
		}
	} else {
		if expectedRevision == "" || snapshot.Revision.String() != expectedRevision {
			return Status{}, safeio.ErrChanged
		}
		if _, err := safeio.Save(path, text, snapshot.Revision); err != nil {
			return Status{}, err
		}
	}
	return h.PreviewAutomationStatus()
}

// SaveAutomationScript writes an edited script only when its rule still exists
// in the reviewed rules revision, the file is referenced by that rules document
// and the script itself still matches its reviewed revision. It runs nothing
// and does not acknowledge the new revision.
func (h *Host) SaveAutomationScript(scriptPath, expectedScriptRevision, expectedRulesRevision, text string) (Status, error) {
	_, target, err := h.reviewedScript(scriptPath, expectedRulesRevision)
	if err != nil {
		return Status{}, err
	}
	snapshot, err := safeio.Read(target)
	if err != nil {
		return Status{}, fmt.Errorf("the configured script could not be read: %w", err)
	}
	if expectedScriptRevision == "" || snapshot.Revision.String() != expectedScriptRevision {
		return Status{}, safeio.ErrChanged
	}
	if _, err := safeio.Save(target, text, snapshot.Revision); err != nil {
		return Status{}, err
	}
	return h.PreviewAutomationStatus()
}

// CreateAutomationScript creates a missing script only when the reviewed rules
// still reference it, the exact rules revision is supplied and the target stays
// inside the automation folder. It never acknowledges, dispatches or runs the
// new file. A file that appeared after review is reported as a revision
// conflict instead of being replaced.
func (h *Host) CreateAutomationScript(scriptPath, expectedRulesRevision, text string) (Status, error) {
	_, target, err := h.reviewedScript(scriptPath, expectedRulesRevision)
	if err != nil {
		return Status{}, err
	}
	if _, readErr := safeio.Read(target); readErr == nil {
		return Status{}, safeio.ErrChanged
	} else if !errors.Is(readErr, os.ErrNotExist) {
		return Status{}, fmt.Errorf("the configured script could not be checked: %w", readErr)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return Status{}, err
	}
	file, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
	if errors.Is(err, os.ErrExist) {
		return Status{}, safeio.ErrChanged
	}
	if err != nil {
		return Status{}, err
	}
	if _, err := file.WriteString(text); err != nil {
		file.Close()
		return Status{}, err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return Status{}, err
	}
	if err := file.Close(); err != nil {
		return Status{}, err
	}
	return h.PreviewAutomationStatus()
}

var errRulesChangedAfterReview = fmt.Errorf("automation rules changed after review; inspect the rules again: %w", safeio.ErrChanged)

// reviewedScript applies the shared script-edit boundary: an exact reviewed
// rules revision, a path inside the automation folder and an active reference
// from that reviewed document.
func (h *Host) reviewedScript(scriptPath, expectedRulesRevision string) (automationDisk, string, error) {
	if strings.TrimSpace(scriptPath) == "" {
		return automationDisk{}, "", errors.New("no script source was selected")
	}
	if strings.TrimSpace(expectedRulesRevision) == "" {
		return automationDisk{}, "", errors.New("review the automation rules before editing a script")
	}
	disk := h.readAutomation()
	if disk.rulesErr != nil {
		return automationDisk{}, "", fmt.Errorf("the automation rules are not valid: %w", disk.rulesErr)
	}
	if automation.Revision(disk.rulesText) != expectedRulesRevision {
		return automationDisk{}, "", errRulesChangedAfterReview
	}
	target := h.resolveScriptPath(scriptPath)
	if !h.scriptEditable(target) {
		return automationDisk{}, "", errors.New("the configured script is outside the automation folder; edit it outside Crow or move it into the folder")
	}
	if !h.scriptReferenced(disk.rules, target) {
		return automationDisk{}, "", errors.New("that file is not referenced by a configured automation rule")
	}
	return disk, target, nil
}

func (h *Host) scriptReferenced(rules automation.RuleSet, target string) bool {
	for _, rule := range rules.Rules {
		if rule.Action.Kind != automation.ActionScript || strings.TrimSpace(rule.Action.Script) == "" {
			continue
		}
		if automation.CanonicalPath(h.resolveScriptPath(rule.Action.Script)) == automation.CanonicalPath(target) {
			return true
		}
	}
	return false
}

// RuleColumnChoice is one stable column identity the rules screen can assign.
// Opening the list reads locally known boards and writes nothing.
type RuleColumnChoice struct {
	ID            string
	Name          string
	Label         string
	Detail        string
	Scope         automation.Scope
	BoardPath     string
	BoardRevision string
	ColumnID      int
	// ColumnOccurrence and ColumnOccurrences label duplicate headings and are
	// recorded in the rule as the duplicate-heading fingerprint.
	ColumnOccurrence  int
	ColumnOccurrences int
}

// RuleColumnChoices lists Inbox, the fixed workspace columns and the columns
// of locally known boards. Only readable marked Kanban boards contribute; the
// list is a review surface, not a permission grant.
func (h *Host) RuleColumnChoices() ([]RuleColumnChoice, error) {
	ws, err := workspace.Load(h.workspacePath)
	if err != nil {
		return nil, err
	}
	choices := []RuleColumnChoice{{
		ID: "inbox", Name: "Inbox", Scope: automation.ScopeInbox,
		Label: "Inbox · capture column", Detail: "inbox",
	}}
	for _, workflow := range markdown.Workflows {
		choices = append(choices, RuleColumnChoice{
			ID: "workflow:" + string(workflow), Name: workflow.Label(), Scope: automation.ScopeWorkspace,
			Label: workflow.Label() + " · workspace column", Detail: "workflow:" + string(workflow),
		})
	}
	paths := map[string]bool{}
	remember := func(path string) {
		path = strings.TrimSpace(path)
		if path != "" {
			paths[filepath.Clean(path)] = true
		}
	}
	remember(ws.CurrentBoardPath)
	for _, board := range ws.OpenBoards {
		remember(board.Path)
	}
	for _, board := range ws.RecentBoards {
		remember(board.Path)
	}
	for _, view := range ws.StandaloneViews {
		remember(view.BoardPath)
	}
	disk := h.readAutomation()
	if disk.rulesErr == nil {
		for _, rule := range disk.rules.Rules {
			if path, _, ok := automation.ParseBoardSelector(rule.ColumnID); ok {
				remember(path)
			}
		}
	}
	ordered := make([]string, 0, len(paths))
	for path := range paths {
		ordered = append(ordered, path)
	}
	sort.Strings(ordered)
	for _, path := range ordered {
		snapshot, readErr := safeio.Read(path)
		if readErr != nil || !markdown.IsKanbanBoard(snapshot.Text) {
			continue
		}
		columns := markdown.ParseBoard(snapshot.Text).Columns
		totals := map[string]int{}
		for _, column := range columns {
			totals[strings.TrimSpace(column.Title)]++
		}
		seen := map[string]int{}
		for index, column := range columns {
			title := strings.TrimSpace(column.Title)
			seen[title]++
			label := fmt.Sprintf("%s · column %d · %s", filepath.Base(path), index+1, column.Title)
			if totals[title] > 1 {
				label += fmt.Sprintf(" (%d of %d)", seen[title], totals[title])
			}
			choices = append(choices, RuleColumnChoice{
				ID: automation.BoardColumnSelector(path, column.ID), Name: column.Title,
				Scope: automation.ScopeBoard, Label: label, Detail: path,
				BoardPath: path, BoardRevision: snapshot.Revision.String(), ColumnID: column.ID,
				ColumnOccurrence: seen[title], ColumnOccurrences: totals[title],
			})
		}
	}
	return choices, nil
}

// AssignRuleColumn rewrites one rule's column identity after checking the exact
// reviewed rules revision and, for a board column, the reviewed board revision.
// It never acknowledges, dispatches or runs anything.
func (h *Host) AssignRuleColumn(ruleID, expectedRulesRevision string, choice RuleColumnChoice) (Status, error) {
	target, err := h.resolveRuleColumnChoice(choice)
	if err != nil {
		return Status{}, err
	}
	return h.saveRuleDocument(expectedRulesRevision, func(text string) (string, error) {
		updated, _, editErr := automation.AssignRuleColumn(
			text, ruleID, target.ID, target.Name, target.Scope,
			target.ColumnOccurrence, target.ColumnOccurrences,
		)
		return updated, editErr
	})
}

// SetRuleEnabled rewrites only the selected rule's enabled flag. The new
// document stays pending until the user explicitly acknowledges it.
func (h *Host) SetRuleEnabled(ruleID, expectedRulesRevision string, enabled bool) (Status, error) {
	return h.saveRuleDocument(expectedRulesRevision, func(text string) (string, error) {
		updated, _, editErr := automation.SetRuleEnabled(text, ruleID, enabled)
		return updated, editErr
	})
}

// MoveRule moves one rule by one position in effective order. The new document
// stays pending until the user explicitly acknowledges it.
func (h *Host) MoveRule(ruleID, expectedRulesRevision string, offset int) (Status, error) {
	return h.saveRuleDocument(expectedRulesRevision, func(text string) (string, error) {
		updated, _, editErr := automation.MoveRule(text, ruleID, offset)
		return updated, editErr
	})
}

// saveRuleDocument applies a visual rule edit to the exact rules revision the
// screen displayed. A stale revision is reported as a conflict, never merged.
func (h *Host) saveRuleDocument(expectedRulesRevision string, edit func(string) (string, error)) (Status, error) {
	if strings.TrimSpace(expectedRulesRevision) == "" {
		return Status{}, errors.New("review the automation rules before changing them")
	}
	disk := h.readAutomation()
	if disk.rulesErr != nil {
		return Status{}, fmt.Errorf("the automation rules are not valid: %w", disk.rulesErr)
	}
	if automation.Revision(disk.rulesText) != expectedRulesRevision {
		return Status{}, safeio.ErrChanged
	}
	updated, err := edit(disk.rulesText)
	if err != nil {
		return Status{}, err
	}
	if _, err := safeio.Save(h.rulesPath(), updated, disk.rulesSnapshot.Revision); err != nil {
		if errors.Is(err, safeio.ErrChanged) {
			return Status{}, safeio.ErrChanged
		}
		return Status{}, err
	}
	return h.PreviewAutomationStatus()
}

func (h *Host) resolveRuleColumnChoice(choice RuleColumnChoice) (RuleColumnChoice, error) {
	switch {
	case choice.ID == "inbox":
		return RuleColumnChoice{ID: "inbox", Name: "Inbox", Scope: automation.ScopeInbox}, nil
	case strings.HasPrefix(choice.ID, "workflow:"):
		workflow, ok := markdown.ParseWorkflow(strings.TrimPrefix(choice.ID, "workflow:"))
		if !ok {
			return RuleColumnChoice{}, errors.New("the chosen workspace column is not known")
		}
		return RuleColumnChoice{
			ID: "workflow:" + string(workflow), Name: workflow.Label(), Scope: automation.ScopeWorkspace,
		}, nil
	default:
		path, columnID, ok := automation.ParseBoardSelector(choice.ID)
		if !ok {
			return RuleColumnChoice{}, errors.New("the chosen column identity is not supported")
		}
		snapshot, err := safeio.Read(path)
		if err != nil {
			return RuleColumnChoice{}, fmt.Errorf("the reviewed board could not be read: %w", err)
		}
		if choice.BoardRevision == "" || snapshot.Revision.String() != choice.BoardRevision {
			return RuleColumnChoice{}, errors.New("the board changed after review; choose the column again")
		}
		if !markdown.IsKanbanBoard(snapshot.Text) {
			return RuleColumnChoice{}, errors.New("the reviewed file is not a marked Obsidian Kanban board")
		}
		columns := markdown.ParseBoard(snapshot.Text).Columns
		totals := map[string]int{}
		for _, column := range columns {
			totals[strings.TrimSpace(column.Title)]++
		}
		seen := map[string]int{}
		for _, column := range columns {
			title := strings.TrimSpace(column.Title)
			seen[title]++
			if column.ID != columnID {
				continue
			}
			return RuleColumnChoice{
				ID: automation.BoardColumnSelector(path, column.ID), Name: column.Title,
				Scope: automation.ScopeBoard, BoardPath: path,
				BoardRevision: snapshot.Revision.String(), ColumnID: column.ID,
				ColumnOccurrence: seen[title], ColumnOccurrences: totals[title],
			}, nil
		}
		return RuleColumnChoice{}, errors.New("the chosen column is no longer in the board; choose it again")
	}
}

// resolveScriptPath matches the executor's working directory for relative
// script names while keeping absolute configured paths unchanged.
func (h *Host) resolveScriptPath(script string) string {
	script = strings.TrimSpace(script)
	if script == "" {
		return ""
	}
	if filepath.IsAbs(script) {
		return filepath.Clean(script)
	}
	return filepath.Join(h.automationFolder(), filepath.FromSlash(script))
}

// scriptEditable keeps the automation editor inside the configured scripts
// folder. Rule matching may reference an outside path, but Crow will not turn
// this screen into a generic file editor for it.
func (h *Host) scriptEditable(script string) bool {
	folder := automation.CanonicalPath(h.automationFolder())
	target := automation.CanonicalPath(script)
	relative, err := filepath.Rel(folder, target)
	if err != nil || filepath.IsAbs(relative) {
		return false
	}
	return relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// scriptPauseRules widens a changed-script pause to every rule whose script
// resolves to that file. A rule may store a folder-relative name while the
// acknowledgment records its absolute revision, so comparing only the raw
// strings would let the edited script run for the affected rule.
func (h *Host) scriptPauseRules(changes []automation.PendingChange, rules automation.RuleSet) []automation.PendingChange {
	for index := range changes {
		change := &changes[index]
		if change.Kind != automation.ChangeScript || strings.TrimSpace(change.Path) == "" {
			continue
		}
		target := automation.CanonicalPath(change.Path)
		affected := make(map[string]bool, len(change.AffectedRuleIDs))
		for _, id := range change.AffectedRuleIDs {
			affected[id] = true
		}
		for _, rule := range rules.Rules {
			if rule.Action.Kind != automation.ActionScript || strings.TrimSpace(rule.Action.Script) == "" {
				continue
			}
			raw := automation.CanonicalPath(rule.Action.Script)
			resolved := automation.CanonicalPath(h.resolveScriptPath(rule.Action.Script))
			if (raw == target || resolved == target) && !affected[rule.ID] {
				change.AffectedRuleIDs = append(change.AffectedRuleIDs, rule.ID)
				affected[rule.ID] = true
			}
		}
	}
	return changes
}
