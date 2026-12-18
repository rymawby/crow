// Package observation watches authorized Markdown notes and opened Obsidian
// boards. It establishes a launch baseline, debounces bursts, and derives only
// unambiguous Added, Removed and Edited changes. It never executes a rule.
package observation

import (
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Kind string

const (
	Added   Kind = "added"
	Removed Kind = "removed"
	Edited  Kind = "edited"
)

// NoteTarget is one workspace membership observed by content revision. The
// membership identity, not the path, is the stable card identity.
type NoteTarget struct {
	Path        string
	CardKey     string
	ColumnID    string
	ColumnName  string
	Title       string
	Origin      string
	Tags        []string
	FrontMatter map[string]string
	Revision    string
}

type BoardCard struct {
	ID      int
	Title   string
	Details []string
	Checked bool
}

type BoardColumn struct {
	ID    int
	Title string
	Cards []BoardCard
}

// BoardTarget is one authorized Obsidian board at one content revision.
type BoardTarget struct {
	Path     string
	Revision string
	Columns  []BoardColumn
}

// Scan is one full read of the watched workspace sources. A source that cannot
// be read is omitted; omission is never treated as a deletion.
type Scan struct {
	WorkspaceRevision string
	Notes             []NoteTarget
	Boards            []BoardTarget
	// UnavailableNotes lists membership card keys that are still in the
	// workspace but could not be read. Their baseline is retained for retry.
	UnavailableNotes []string
	// UnavailableBoards lists watched board paths that could not be read.
	// Their baseline is retained; a board that is simply no longer watched is
	// dropped so reopening it establishes a fresh baseline.
	UnavailableBoards []string
}

// Change is one derived card transition. Revision is the observed source
// revision after the transition; callers use it for durable deduplication.
type Change struct {
	Kind       Kind
	Path       string
	CardKey    string
	ColumnID   string
	ColumnName string
	// ColumnOccurrence and ColumnOccurrences describe the heading in the
	// observed revision so named board rules can follow unique headings and
	// pause ambiguous duplicates.
	ColumnOccurrence  int
	ColumnOccurrences int
	Title             string
	ItemID            int
	Revision          string
	Origin            string
	Tags              []string
	FrontMatter       map[string]string
	// MoveFrom is the previous card key when this Added change is the
	// destination half of one observed move.
	MoveFrom string
	// CardText carries a board task line and its indented details for safe
	// actions such as linked-note front matter updates.
	CardText string
}

// Suppressed records a source change that was observed but not promoted to an
// event, with the reason a human needs to resolve it.
type Suppressed struct {
	Path     string
	Identity string
	Reason   string
}

type Outcome struct {
	Baselined        bool
	WorkspaceChanged bool
	ChangedPaths     []string
	Changes          []Change
	Suppressed       []Suppressed
}

type pendingTarget[T any] struct {
	target    T
	changedAt time.Time
}

// Coordinator owns the launch baseline, debounce windows and settled diffs.
// It is used on one goroutine.
type Coordinator struct {
	Debounce time.Duration

	baselined     bool
	workspace     string
	notes         map[string]NoteTarget
	boards        map[string]BoardTarget
	pendingN      map[string]pendingTarget[NoteTarget]
	pendingB      map[string]pendingTarget[BoardTarget]
	missingNotes  map[string]bool
	missingBoards map[string]bool
}

func NewCoordinator() *Coordinator {
	return &Coordinator{
		Debounce:      300 * time.Millisecond,
		notes:         map[string]NoteTarget{},
		boards:        map[string]BoardTarget{},
		pendingN:      map[string]pendingTarget[NoteTarget]{},
		pendingB:      map[string]pendingTarget[BoardTarget]{},
		missingNotes:  map[string]bool{},
		missingBoards: map[string]bool{},
	}
}

func (c *Coordinator) debounce() time.Duration {
	if c.Debounce <= 0 {
		return 300 * time.Millisecond
	}
	return c.Debounce
}

// RecordNote adopts a note state this process just wrote. The next scan at the
// same revision is not an external edit.
func (c *Coordinator) RecordNote(target NoteTarget) {
	if c.notes == nil {
		c.reset()
	}
	c.notes[target.CardKey] = target
	delete(c.pendingN, target.CardKey)
}

// RecordBoard adopts a board state this process just wrote. The next scan at
// the same revision is not an external change.
func (c *Coordinator) RecordBoard(target BoardTarget) {
	if c.boards == nil {
		c.reset()
	}
	c.boards[target.Path] = target
	delete(c.pendingB, target.Path)
}

func (c *Coordinator) reset() {
	c.notes = map[string]NoteTarget{}
	c.boards = map[string]BoardTarget{}
	c.pendingN = map[string]pendingTarget[NoteTarget]{}
	c.pendingB = map[string]pendingTarget[BoardTarget]{}
	c.missingNotes = map[string]bool{}
	c.missingBoards = map[string]bool{}
}

// Observe folds one full scan. The first scan is the launch baseline and never
// replays earlier edits. A source whose burst has not been quiet for Debounce
// stays pending, so an atomic replacement is read once at its final revision.
func (c *Coordinator) Observe(scan Scan, now time.Time) Outcome {
	if c.notes == nil || c.boards == nil || c.pendingN == nil || c.pendingB == nil || c.missingNotes == nil || c.missingBoards == nil {
		c.reset()
	}
	var out Outcome
	if !c.baselined {
		c.baselined = true
		c.workspace = scan.WorkspaceRevision
		for _, note := range scan.Notes {
			c.notes[note.CardKey] = note
		}
		for _, board := range scan.Boards {
			c.boards[board.Path] = board
		}
		out.Baselined = true
		return out
	}
	if scan.WorkspaceRevision != c.workspace {
		out.WorkspaceChanged = true
		c.workspace = scan.WorkspaceRevision
	}

	currentNotes := make(map[string]NoteTarget, len(scan.Notes))
	for _, note := range scan.Notes {
		currentNotes[note.CardKey] = note
	}
	unavailableNotes := make(map[string]bool, len(scan.UnavailableNotes))
	for _, key := range scan.UnavailableNotes {
		unavailableNotes[key] = true
	}
	for key, base := range c.notes {
		target, ok := currentNotes[key]
		if !ok {
			if unavailableNotes[key] {
				// Keep the baseline so a temporary permission or read failure
				// is retried, not replayed as a deletion.
				continue
			}
			// A membership change belongs to the workspace commit path, not
			// to external content observation.
			delete(c.notes, key)
			delete(c.pendingN, key)
			delete(c.missingNotes, key)
			continue
		}
		delete(c.missingNotes, key)
		if target.Path != base.Path {
			// Relocation is not an external content edit.
			c.notes[key] = target
			delete(c.pendingN, key)
			continue
		}
		if target.Revision == base.Revision {
			delete(c.pendingN, key)
			continue
		}
		pending, exists := c.pendingN[key]
		if !exists || pending.target.Revision != target.Revision {
			pending = pendingTarget[NoteTarget]{target: target, changedAt: now}
		} else {
			pending.target = target
		}
		if now.Sub(pending.changedAt) < c.debounce() {
			c.pendingN[key] = pending
			continue
		}
		delete(c.pendingN, key)
		c.notes[key] = target
		out.ChangedPaths = append(out.ChangedPaths, target.Path)
		out.Changes = append(out.Changes, Change{
			Kind: Edited, Path: target.Path, CardKey: key,
			ColumnID: target.ColumnID, ColumnName: target.ColumnName,
			Title: target.Title, Revision: target.Revision,
			Origin: target.Origin, Tags: cloneStrings(target.Tags),
			FrontMatter: cloneMap(target.FrontMatter),
		})
	}
	for key, target := range currentNotes {
		if _, known := c.notes[key]; !known {
			c.notes[key] = target
		}
	}
	for key := range unavailableNotes {
		base, known := c.notes[key]
		if !known || c.missingNotes[key] {
			continue
		}
		c.missingNotes[key] = true
		out.ChangedPaths = append(out.ChangedPaths, base.Path)
	}

	currentBoards := make(map[string]BoardTarget, len(scan.Boards))
	for _, board := range scan.Boards {
		currentBoards[board.Path] = board
	}
	unavailableBoards := make(map[string]bool, len(scan.UnavailableBoards))
	for _, path := range scan.UnavailableBoards {
		unavailableBoards[path] = true
	}
	for path, base := range c.boards {
		target, ok := currentBoards[path]
		if !ok {
			if unavailableBoards[path] {
				// Missing or unreadable now. Keep the last baseline and retry;
				// an atomic replacement is never reported as a mass removal.
				continue
			}
			// The board is no longer watched (closed or no longer a member).
			// Reopening it must establish a fresh baseline rather than replay
			// edits made while it was closed.
			delete(c.boards, path)
			delete(c.pendingB, path)
			delete(c.missingBoards, path)
			continue
		}
		delete(c.missingBoards, path)
		if target.Revision == base.Revision {
			delete(c.pendingB, path)
			continue
		}
		pending, exists := c.pendingB[path]
		if !exists || pending.target.Revision != target.Revision {
			pending = pendingTarget[BoardTarget]{target: target, changedAt: now}
		} else {
			pending.target = target
		}
		if now.Sub(pending.changedAt) < c.debounce() {
			c.pendingB[path] = pending
			continue
		}
		delete(c.pendingB, path)
		changes, suppressed := diffBoard(base, target)
		c.boards[path] = target
		out.ChangedPaths = append(out.ChangedPaths, path)
		out.Changes = append(out.Changes, changes...)
		out.Suppressed = append(out.Suppressed, suppressed...)
	}
	for path, target := range currentBoards {
		if _, known := c.boards[path]; !known {
			c.boards[path] = target
		}
	}
	for path := range unavailableBoards {
		base, known := c.boards[path]
		if !known || c.missingBoards[path] {
			continue
		}
		c.missingBoards[path] = true
		out.ChangedPaths = append(out.ChangedPaths, base.Path)
	}

	sort.Strings(out.ChangedPaths)
	out.ChangedPaths = compactStrings(out.ChangedPaths)
	return out
}

type locatedCard struct {
	columnID    int
	columnTitle string
	card        BoardCard
}

type movePair struct {
	removed locatedCard
	added   locatedCard
}

func diffBoard(before, after BoardTarget) ([]Change, []Suppressed) {
	beforeByTitle := groupCards(before)
	afterByTitle := groupCards(after)
	titles := make([]string, 0, len(beforeByTitle)+len(afterByTitle))
	seen := map[string]bool{}
	for title := range beforeByTitle {
		if !seen[title] {
			seen[title] = true
			titles = append(titles, title)
		}
	}
	for title := range afterByTitle {
		if !seen[title] {
			seen[title] = true
			titles = append(titles, title)
		}
	}
	sort.Strings(titles)

	var changes []Change
	var suppressed []Suppressed
	var additions, removals []locatedCard
	var pairs []movePair
	for _, title := range titles {
		beforeCards, afterCards := beforeByTitle[title], afterByTitle[title]
		if len(beforeCards) > 1 || len(afterCards) > 1 {
			if !sameLocatedCards(beforeCards, afterCards) {
				suppressed = append(suppressed, Suppressed{
					Path: after.Path, Identity: title,
					Reason: "the task title is ambiguous on this board; no automation event was guessed",
				})
			}
			continue
		}
		switch {
		case len(beforeCards) == 1 && len(afterCards) == 0:
			removals = append(removals, beforeCards[0])
		case len(beforeCards) == 0 && len(afterCards) == 1:
			additions = append(additions, afterCards[0])
		case len(beforeCards) == 1 && len(afterCards) == 1:
			oldCard, newCard := beforeCards[0], afterCards[0]
			if !sameLogicalColumn(before, oldCard.columnID, after, newCard.columnID) {
				pairs = append(pairs, movePair{removed: oldCard, added: newCard})
				continue
			}
			if !sameCardBody(oldCard.card, newCard.card) {
				changes = append(changes, boardChange(after, Edited, newCard, after.Revision, ""))
			}
		}
	}

	// A removal paired with an addition in one column can be a rename, an
	// edit that changed the title, or a genuine replacement. None of those can
	// be proven from the board text alone, so report the ambiguity rather than
	// dispatching two guessed identities.
	for i := 0; i < len(removals); i++ {
		for j := 0; j < len(additions); j++ {
			if strings.TrimSpace(removals[i].columnTitle) != strings.TrimSpace(additions[j].columnTitle) {
				continue
			}
			suppressed = append(suppressed,
				Suppressed{
					Path: after.Path, Identity: removals[i].card.Title,
					Reason: "a title-only change in one column is ambiguous between a rename and a replacement",
				},
				Suppressed{
					Path: after.Path, Identity: additions[j].card.Title,
					Reason: "a title-only change in one column is ambiguous between a rename and a replacement",
				})
			removals[i].card.ID = -1
			additions[j].card.ID = -1
		}
	}

	for _, pair := range pairs {
		if columnIdentityStable(before, after, pair.removed.columnID, pair.removed.columnTitle) {
			changes = append(changes, boardChange(after, Removed, pair.removed, after.Revision, ""))
		} else {
			suppressed = append(suppressed, Suppressed{
				Path: after.Path, Identity: pair.removed.card.Title,
				Reason: "the source heading is missing or ambiguous across the board revisions",
			})
		}
		changes = append(changes, boardChange(after, Added, pair.added, after.Revision, boardCardKey(before.Path, pair.removed.card.ID)))
	}
	for _, removed := range removals {
		if removed.card.ID < 0 {
			continue
		}
		if !columnIdentityStable(before, after, removed.columnID, removed.columnTitle) {
			suppressed = append(suppressed, Suppressed{
				Path: after.Path, Identity: removed.card.Title,
				Reason: "the source heading is missing or ambiguous across the board revisions",
			})
			continue
		}
		changes = append(changes, boardChange(after, Removed, removed, after.Revision, ""))
	}
	for _, added := range additions {
		if added.card.ID < 0 {
			continue
		}
		changes = append(changes, boardChange(after, Added, added, after.Revision, ""))
	}
	sortBoardChanges(changes)
	return changes, suppressed
}

func groupCards(board BoardTarget) map[string][]locatedCard {
	grouped := map[string][]locatedCard{}
	for _, column := range board.Columns {
		for _, card := range column.Cards {
			key := strings.TrimSpace(card.Title)
			grouped[key] = append(grouped[key], locatedCard{columnID: column.ID, columnTitle: column.Title, card: card})
		}
	}
	return grouped
}

func sameLocatedCards(first, second []locatedCard) bool {
	if len(first) != len(second) {
		return false
	}
	for index := range first {
		if first[index].columnID != second[index].columnID || !sameCardBody(first[index].card, second[index].card) {
			return false
		}
	}
	return true
}

func sameCardBody(first, second BoardCard) bool {
	return first.Checked == second.Checked && slices.Equal(first.Details, second.Details)
}

// sameLogicalColumn matches a column across revisions by title and the
// occurrence order of duplicate headings. Obsidian column IDs are source line
// indices, so an unrelated inserted line must not turn one column into another.
func sameLogicalColumn(before BoardTarget, beforeColumnID int, after BoardTarget, afterColumnID int) bool {
	if beforeColumnID == afterColumnID {
		// The heading sits on the same source line, so this is the same
		// column even when its title was renamed.
		return true
	}
	first, second := logicalColumn(before, beforeColumnID), logicalColumn(after, afterColumnID)
	return first != "" && first == second
}

func logicalColumn(board BoardTarget, columnID int) string {
	occurrences := map[string]int{}
	for _, column := range board.Columns {
		title := strings.TrimSpace(column.Title)
		index := occurrences[title]
		occurrences[title]++
		if column.ID == columnID {
			return title + "\x00" + strconv.Itoa(index)
		}
	}
	return ""
}

func columnIdentityStable(before, after BoardTarget, columnID int, title string) bool {
	_, beforeCount := boardColumnOccurrences(before, columnID, title)
	_, afterCount := boardColumnOccurrences(after, columnID, title)
	if beforeCount == 1 && afterCount == 1 {
		return true
	}
	// Keep reporting moves between duplicate columns at their original
	// positions. The binding layer still prevents ambiguous rules running.
	if beforeCount > 1 && afterCount > 1 {
		for _, column := range after.Columns {
			if column.ID == columnID {
				return strings.TrimSpace(column.Title) == strings.TrimSpace(title)
			}
		}
	}
	return false
}

func boardChange(board BoardTarget, kind Kind, located locatedCard, revision, moveFrom string) Change {
	occurrence, occurrences := boardColumnOccurrences(board, located.columnID, located.columnTitle)
	return Change{
		Kind: kind, Path: board.Path, CardKey: boardCardKey(board.Path, located.card.ID),
		ColumnID: BoardColumnID(board.Path, located.columnID), ColumnName: located.columnTitle,
		ColumnOccurrence: occurrence, ColumnOccurrences: occurrences,
		Title: located.card.Title, ItemID: located.card.ID, Revision: revision, MoveFrom: moveFrom,
		CardText: cardBodyText(located.card),
	}
}

func boardColumnOccurrences(board BoardTarget, columnID int, title string) (int, int) {
	title = strings.TrimSpace(title)
	total := 0
	occurrence := 0
	for _, column := range board.Columns {
		if strings.TrimSpace(column.Title) != title {
			continue
		}
		total++
		if column.ID == columnID {
			occurrence = total
		}
	}
	if occurrence == 0 && total == 1 {
		occurrence = 1
	}
	return occurrence, total
}

func cardBodyText(card BoardCard) string {
	lines := make([]string, 0, 1+len(card.Details))
	lines = append(lines, card.Title)
	lines = append(lines, card.Details...)
	return strings.Join(lines, "\n")
}

// BoardCardKey is the stable card identity used by board automation events.
func BoardCardKey(path string, itemID int) string {
	return "board:" + path + "#" + strconv.Itoa(itemID)
}

// BoardColumnID is the column identity used by board automation rules.
func BoardColumnID(path string, columnID int) string {
	return "board:" + path + "#" + strconv.Itoa(columnID)
}

func boardCardKey(path string, itemID int) string { return BoardCardKey(path, itemID) }

func sortBoardChanges(changes []Change) {
	sort.SliceStable(changes, func(i, j int) bool {
		if changes[i].Kind != changes[j].Kind {
			// Removed events precede the destination Added event of a move.
			return changes[i].Kind == Removed
		}
		if changes[i].ColumnID != changes[j].ColumnID {
			return changes[i].ColumnID < changes[j].ColumnID
		}
		return changes[i].ItemID < changes[j].ItemID
	})
}

func compactStrings(values []string) []string {
	if len(values) < 2 {
		return values
	}
	kept := values[:1]
	for _, value := range values[1:] {
		if value != kept[len(kept)-1] {
			kept = append(kept, value)
		}
	}
	return kept
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	return append([]string(nil), values...)
}

func cloneMap(values map[string]string) map[string]string {
	if values == nil {
		return nil
	}
	copied := make(map[string]string, len(values))
	for key, value := range values {
		copied[key] = value
	}
	return copied
}
