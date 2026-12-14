package host

import (
	"errors"
	"fmt"
	"strings"
	"syscall"

	"crow/tui/internal/agents"
	"crow/tui/internal/automation"
	"crow/tui/internal/handoff"
	"crow/tui/internal/safeio"
	"crow/tui/internal/workspace"
)

type PollResult struct {
	Changed   bool
	Snapshots int
	Settled   []string
	Unknown   []string
	Error     string
}

type threadUpdate struct {
	id       string
	snapshot *handoff.ThreadSnapshot
	unknown  bool
}

func threadUpdatesChange(ws *workspace.Workspace, updates []threadUpdate) bool {
	for _, entry := range updates {
		for _, run := range ws.Automation.Runs {
			if !run.Active() || run.ThreadID != entry.id {
				continue
			}
			if entry.unknown {
				if run.ThreadStatus != "unknown" {
					return true
				}
				continue
			}
			if entry.snapshot.IsTerminal() {
				return true
			}
			if run.ThreadStatus != entry.snapshot.Status {
				return true
			}
			if entry.snapshot.Link != "" && run.ThreadLink != entry.snapshot.Link {
				return true
			}
		}
	}
	return false
}

type ManualTarget struct {
	CardKey      string
	ColumnID     string
	CardTitle    string
	CardRevision string
}

type ManualInput struct {
	Mode    handoff.Mode
	Target  ManualTarget
	Project handoff.Project
	Payload string
	Title   string
	Joins   agents.JoinStack
	// JoinTarget identifies where pending joins live. A linked-note board task
	// sends the note but tracks the originating task, so these differ.
	JoinTarget agents.Target
	Validate   func() error
}

type ManualOutcome struct {
	Mode            handoff.Mode
	Run             automation.Run
	Persisted       bool
	Warning         string
	Draft           handoff.Draft
	IncludedJoinIDs []string
}

// Manual performs exactly one explicit choice. PrepareDraft builds an unsent
// link and never launches or persists a run; StartAndTrack launches the
// supported T3 CLI and persists confirmed tracking.
func (h *Host) Manual(input ManualInput) (ManualOutcome, error) {
	project, err := h.resolveProject(input.Project)
	if err != nil {
		return ManualOutcome{}, err
	}
	switch input.Mode {
	case handoff.ModePrepareDraft:
		if !project.CanPrepareDraft() {
			return ManualOutcome{}, fmt.Errorf("%s has no owner/name repository for a draft. %s", firstNonEmpty(project.Title, project.ID, "This project"), handoff.ConfigurationGuidance(h.catalogPath))
		}
		draft, err := handoff.PrepareDraft(input.Joins, input.Payload, input.Title, project.Repository)
		if err != nil {
			return ManualOutcome{}, err
		}
		return ManualOutcome{Mode: handoff.ModePrepareDraft, Draft: draft, IncludedJoinIDs: draft.IncludedJoinIDs}, nil
	case handoff.ModeStartAndTrack:
	case "":
		return ManualOutcome{}, errors.New("choose Start and track or Prepare draft; a project or payload alone never starts a run")
	default:
		return ManualOutcome{}, fmt.Errorf("unknown T3 handoff mode %q", input.Mode)
	}

	if strings.TrimSpace(input.Target.CardKey) == "" {
		return ManualOutcome{}, errors.New("select an identifiable card before starting a T3 run")
	}
	launchLock := h.workspacePath + ".t3-" + automation.Revision(input.Target.CardKey)
	unlock, err := safeio.TryLockFile(launchLock)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return ManualOutcome{}, errors.New("a T3 launch for this card is already in progress")
	}
	if err != nil {
		return ManualOutcome{}, fmt.Errorf("could not coordinate the T3 launch: %w", err)
	}
	defer unlock()

	ws, err := workspace.Load(h.workspacePath)
	if err != nil {
		return ManualOutcome{}, err
	}
	local := ws.Automation
	var consumedJoins []agents.JoinItem
	manager := &handoff.Manager{
		Projects:    h.loadProjects(),
		CatalogPath: h.catalogPath,
		Ledger:      &local,
		Launcher:    h.t3Launcher(),
		Now:         h.now,
		Consume: func(items []agents.JoinItem) error {
			if strings.TrimSpace(input.JoinTarget.CardID) == "" || len(items) == 0 {
				return nil
			}
			consumedJoins = append(consumedJoins, items...)
			return nil
		},
		Save: func() error {
			return workspace.Mutate(h.workspacePath, func(current *workspace.Workspace) error {
				for _, run := range local.Runs {
					if !hasRun(current.Automation.Runs, run.ID) {
						current.Automation.AppendRuns(run)
					}
				}
				if len(consumedJoins) > 0 && strings.TrimSpace(input.JoinTarget.CardID) != "" {
					ids := make([]string, 0, len(consumedJoins))
					for _, item := range consumedJoins {
						ids = append(ids, item.ID)
					}
					removed := current.AgentState.ConsumeJoins(input.JoinTarget, ids)
					if len(removed) > 0 {
						current.AgentState.RecordRestore(input.JoinTarget, removed)
					}
				}
				return nil
			})
		},
	}
	result, err := manager.Start(handoff.StartRequest{
		Target: handoff.Target{
			CardKey: input.Target.CardKey, ColumnID: input.Target.ColumnID,
			CardTitle: input.Target.CardTitle, CardRevision: input.Target.CardRevision,
		},
		Project: project, Payload: input.Payload, Title: input.Title, Joins: input.Joins,
		Validate: input.Validate,
	})
	if err != nil {
		return ManualOutcome{}, err
	}
	return ManualOutcome{
		Mode: handoff.ModeStartAndTrack, Run: result.Run, Persisted: result.Persisted,
		Warning: result.Warning, IncludedJoinIDs: result.IncludedJoinIDs,
	}, nil
}

func (h *Host) resolveProject(project handoff.Project) (handoff.Project, error) {
	projects := h.loadProjects()
	wanted := strings.TrimSpace(firstNonEmpty(project.ID, project.Title, project.Path, project.Repository))
	if wanted == "" {
		return handoff.Project{}, errors.New("choose a configured T3 Code project")
	}
	for _, candidate := range projects {
		if strings.EqualFold(candidate.ID, wanted) || strings.EqualFold(candidate.Title, wanted) ||
			(candidate.Repository != "" && strings.EqualFold(candidate.Repository, wanted)) ||
			(candidate.Path != "" && strings.EqualFold(candidate.Path, wanted)) {
			return candidate, nil
		}
	}
	for _, candidate := range projects {
		if candidate.ID == project.ID && project.ID != "" {
			return candidate, nil
		}
	}
	return handoff.Project{}, fmt.Errorf("%s is not in the configured T3 Code project catalog. %s", firstNonEmpty(project.Title, project.ID, "This project"), handoff.ConfigurationGuidance(h.catalogPath))
}

func (h *Host) RefreshThreads() (PollResult, error) {
	ws, err := workspace.Load(h.workspacePath)
	if err != nil {
		return PollResult{}, err
	}
	seen := map[string]bool{}
	var ids []string
	for _, run := range ws.Automation.Runs {
		if !run.Active() || run.ThreadID == "" || seen[run.ThreadID] {
			continue
		}
		seen[run.ThreadID] = true
		ids = append(ids, run.ThreadID)
	}
	if len(ids) == 0 {
		return PollResult{}, nil
	}
	cli := h.cli()
	result := PollResult{}
	var updates []threadUpdate
	for _, id := range ids {
		snapshot, err := cli.Show(id)
		if err != nil {
			result.Unknown = append(result.Unknown, id)
			updates = append(updates, threadUpdate{id: id, unknown: true})
			continue
		}
		result.Snapshots++
		if snapshot.IsTerminal() {
			result.Settled = append(result.Settled, snapshot.ThreadID)
		}
		copied := snapshot
		updates = append(updates, threadUpdate{id: id, snapshot: &copied})
	}
	// A periodic poll must not rewrite the workspace when no status actually
	// changed: cooperating UI saves compare the workspace revision, and a
	// no-op write every poll would make the next user save look stale.
	if !threadUpdatesChange(ws, updates) {
		return result, nil
	}
	changed := false
	if err := workspace.Mutate(h.workspacePath, func(current *workspace.Workspace) error {
		for _, entry := range updates {
			if entry.unknown {
				if current.Automation.MarkThreadUnknown(entry.id) {
					changed = true
				}
				continue
			}
			if entry.snapshot.IsTerminal() {
				if current.Automation.SettleThread(entry.snapshot.ThreadID, entry.snapshot.Status, entry.snapshot.Link) {
					changed = true
				}
				continue
			}
			if current.Automation.UpdateThread(entry.snapshot.ThreadID, entry.snapshot.Status, entry.snapshot.Link) {
				changed = true
			}
		}
		return nil
	}); err != nil {
		result.Error = err.Error()
		return result, err
	}
	result.Changed = changed
	return result, nil
}

func (h *Host) CompleteManual(cardKey string) (int, error) {
	count := 0
	if err := workspace.Mutate(h.workspacePath, func(ws *workspace.Workspace) error {
		count = ws.Automation.CompleteManual(cardKey)
		return nil
	}); err != nil {
		return 0, err
	}
	return count, nil
}

func (h *Host) CompleteManualForCard(cardID, boardPath string) (int, error) {
	workspaceKey := "workspace:" + cardID
	count := 0
	if err := workspace.Mutate(h.workspacePath, func(ws *workspace.Workspace) error {
		count = ws.Automation.CompleteManualRuns(func(run automation.Run) bool {
			if run.CardKey == workspaceKey {
				return true
			}
			path, _, ok := handoff.BoardLocation(run.CardKey)
			return ok && path == boardPath
		})
		return nil
	}); err != nil {
		return 0, err
	}
	return count, nil
}

func (h *Host) AttachedRuns(target ManualTarget) []automation.Run {
	ws, err := workspace.Load(h.workspacePath)
	if err != nil {
		return nil
	}
	manager := &handoff.Manager{Ledger: &ws.Automation}
	return manager.AttachedRuns(handoff.Target{
		CardKey: target.CardKey, ColumnID: target.ColumnID,
		CardTitle: target.CardTitle, CardRevision: target.CardRevision,
	})
}

func (h *Host) TrackedManualRuns(cardID, boardPath string) []automation.Run {
	ws, err := workspace.Load(h.workspacePath)
	if err != nil {
		return nil
	}
	manager := &handoff.Manager{Ledger: &ws.Automation}
	return manager.TrackedManualRuns(cardID, boardPath)
}

func (h *Host) DetachedRuns(cardID, boardPath, boardText, revision string) []automation.Run {
	ws, err := workspace.Load(h.workspacePath)
	if err != nil {
		return nil
	}
	manager := &handoff.Manager{Ledger: &ws.Automation}
	return manager.DetachedRuns(cardID, boardPath, boardText, revision)
}

func (h *Host) BlocksMovement(cardKey string) bool {
	ws, err := workspace.Load(h.workspacePath)
	if err != nil {
		return false
	}
	return ws.Automation.HasActiveAutomation(cardKey)
}

func hasRun(runs []automation.Run, id string) bool {
	for _, run := range runs {
		if run.ID == id {
			return true
		}
	}
	return false
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
