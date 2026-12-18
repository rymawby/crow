package host

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"crow/tui/internal/automation"
	"crow/tui/internal/markdown"
	"crow/tui/internal/observation"
	"crow/tui/internal/safeio"
	"crow/tui/internal/workspace"
)

// ScanObservation reads every authorized Markdown membership and every opened
// board once. The caller may run this off the UI goroutine and feed the result
// to observation.Coordinator. A source that cannot be read is omitted, never
// treated as deleted.
func (h *Host) ScanObservation() (observation.Scan, error) {
	var scan observation.Scan
	ws, err := workspace.Load(h.workspacePath)
	if err != nil {
		return scan, err
	}
	scan.WorkspaceRevision = workspaceRevision(h.workspacePath)

	boards := map[string]bool{}
	for _, open := range ws.OpenBoards {
		boards[filepath.Clean(open.Path)] = true
	}
	if strings.TrimSpace(ws.CurrentBoardPath) != "" {
		boards[filepath.Clean(ws.CurrentBoardPath)] = true
	}
	for _, file := range ws.Files {
		snapshot, err := safeio.Read(file.Path)
		if err != nil {
			key := "workspace:" + file.ID
			scan.UnavailableNotes = append(scan.UnavailableNotes, key)
			scan.UnavailableBoards = append(scan.UnavailableBoards, filepath.Clean(file.Path))
			continue
		}
		if markdown.IsKanbanBoard(snapshot.Text) {
			boards[filepath.Clean(file.Path)] = true
			continue
		}
		projection := markdown.Parse(snapshot.Text, filepath.Base(file.Path))
		status := projection.Workflow
		if file.Override != "" {
			if parsed, ok := markdown.ParseWorkflow(string(file.Override)); ok {
				status = parsed
			}
		}
		scan.Notes = append(scan.Notes, observation.NoteTarget{
			Path:        file.Path,
			CardKey:     "workspace:" + file.ID,
			ColumnID:    "workflow:" + string(status),
			ColumnName:  status.Label(),
			Title:       projection.Title,
			Tags:        append([]string(nil), projection.Tags...),
			FrontMatter: automation.FrontMatter(snapshot.Text),
			Revision:    snapshot.Revision.String(),
		})
	}
	paths := make([]string, 0, len(boards))
	for path := range boards {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		snapshot, err := safeio.Read(path)
		if err != nil {
			scan.UnavailableBoards = append(scan.UnavailableBoards, path)
			continue
		}
		if !markdown.IsKanbanBoard(snapshot.Text) {
			// It is still a watched path, but no longer a valid board. Keep
			// its baseline and let the UI show the recoverable error.
			scan.UnavailableBoards = append(scan.UnavailableBoards, path)
			continue
		}
		scan.Boards = append(scan.Boards, boardTarget(path, snapshot.Text, snapshot.Revision.String()))
	}
	sort.Slice(scan.Notes, func(i, j int) bool { return scan.Notes[i].CardKey < scan.Notes[j].CardKey })
	return scan, nil
}

// ObservationBoardTarget converts a board this process just wrote into the
// baseline snapshot the observation coordinator adopts without events.
func ObservationBoardTarget(path, text, revision string) observation.BoardTarget {
	return boardTarget(path, text, revision)
}

func boardTarget(path, text, revision string) observation.BoardTarget {
	board := markdown.ParseBoard(text)
	target := observation.BoardTarget{Path: path, Revision: revision}
	for _, column := range board.Columns {
		parsed := observation.BoardColumn{ID: column.ID, Title: column.Title}
		for _, item := range column.Cards {
			parsed.Cards = append(parsed.Cards, observation.BoardCard{
				ID: item.ID, Title: item.Text, Details: append([]string(nil), item.Details...), Checked: item.Checked,
			})
		}
		target.Columns = append(target.Columns, parsed)
	}
	return target
}

func workspaceRevision(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Sprintf("%x", sha256.Sum256(nil))
		}
		return ""
	}
	sum := sha256.Sum256(data)
	return fmt.Sprintf("%x", sum)
}

// ObservationOutcome summarizes one observed batch. Deferred and
// AlreadyCommitted describe committed transitions that were intentionally not
// dispatched again.
type ObservationOutcome struct {
	Runs             []automation.Run
	Deferred         []string
	AlreadyCommitted []string
	Duplicates       int
	Pending          []automation.PendingChange
	Warnings         []string
}

// ObservationEvent maps one derived change to the committed event shape used
// by the existing automation host. Note and card text remain data bindings.
func ObservationEvent(change observation.Change) automation.Event {
	kind := automation.EventAdded
	switch change.Kind {
	case observation.Removed:
		kind = automation.EventRemoved
	case observation.Edited:
		kind = automation.EventEdited
	}
	event := automation.Event{
		Kind: kind, CardKey: change.CardKey, ColumnID: change.ColumnID, ColumnName: change.ColumnName,
		ColumnOccurrence: change.ColumnOccurrence, ColumnOccurrences: change.ColumnOccurrences,
		Title: change.Title, Origin: change.Origin,
		Tags:        append([]string(nil), change.Tags...),
		FrontMatter: cloneFrontMatter(change.FrontMatter),
		CardText:    change.CardText,
	}
	if change.CardText != "" {
		event.SourcePath = change.Path
	}
	return event
}

// DispatchObserved claims and dispatches every unambiguous observed change. A
// destination Added that is the far half of an external move is deferred while
// an earlier task for the same card is still active. A board addition already
// recorded by a committed Crow filing is not dispatched twice.
func (h *Host) DispatchObserved(changes []observation.Change) (ObservationOutcome, error) {
	var outcome ObservationOutcome
	ws, err := workspace.Load(h.workspacePath)
	if err != nil {
		return outcome, err
	}
	for _, change := range changes {
		// Reload so a run started earlier in this batch can defer a
		// destination action from the same batch.
		if latest, err := workspace.Load(h.workspacePath); err == nil {
			ws = latest
		}
		if change.Kind == observation.Added && committedFiling(ws, change) {
			outcome.AlreadyCommitted = append(outcome.AlreadyCommitted, change.CardKey)
			continue
		}
		if change.Kind == observation.Added && change.MoveFrom != "" && destinationDeferred(ws, change) {
			outcome.Deferred = append(outcome.Deferred, change.CardKey)
			continue
		}
		result, err := h.DispatchCommitted(ObservationEvent(change), change.Revision)
		if err != nil {
			outcome.Warnings = append(outcome.Warnings, err.Error())
			continue
		}
		if result.Duplicate {
			outcome.Duplicates++
			continue
		}
		outcome.Runs = append(outcome.Runs, result.Runs...)
		outcome.Pending = append(outcome.Pending, result.Pending...)
		if result.Warning != "" {
			outcome.Warnings = append(outcome.Warnings, result.Warning)
		}
	}
	return outcome, nil
}

func committedFiling(ws *workspace.Workspace, change observation.Change) bool {
	if change.ItemID == 0 || change.Revision == "" {
		return false
	}
	for _, item := range ws.InboxItems {
		for _, copied := range item.Copies {
			if copied.BoardItemID != nil && *copied.BoardItemID == change.ItemID &&
				copied.DestinationRevision == change.Revision &&
				automation.CanonicalPath(copied.BoardPath) == automation.CanonicalPath(change.Path) {
				return true
			}
		}
		if !item.IsFiled() || !item.DestinationIsBoard || item.DestinationItemID == nil {
			continue
		}
		if filepath.Clean(item.DestinationPath) != filepath.Clean(change.Path) {
			continue
		}
		if *item.DestinationItemID == change.ItemID && item.DestinationRevision == change.Revision {
			return true
		}
	}
	return false
}

func destinationDeferred(ws *workspace.Workspace, change observation.Change) bool {
	title := strings.TrimSpace(change.Title)
	for _, run := range ws.Automation.Runs {
		if !run.Active() {
			continue
		}
		if run.CardKey == change.MoveFrom {
			return true
		}
		if title != "" && strings.EqualFold(strings.TrimSpace(run.CardTitle), title) {
			return true
		}
	}
	return false
}

func cloneFrontMatter(values map[string]string) map[string]string {
	if values == nil {
		return nil
	}
	copied := make(map[string]string, len(values))
	for key, value := range values {
		copied[key] = value
	}
	return copied
}
