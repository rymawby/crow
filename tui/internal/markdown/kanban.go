package markdown

import (
	"errors"
	"strings"
	"unicode"
)

// Board is a read-only projection of an Obsidian Kanban document. Item and
// column IDs are source line indices; they are valid only for one revision.
type Board struct {
	Columns []Column
}

type Column struct {
	ID    int
	Title string
	Cards []Item
}

type Item struct {
	ID      int
	Text    string
	Checked bool
	Details []string
}

var (
	ErrInvalidTarget = errors.New("the card no longer exists at that position")
	ErrUnsafeContent = errors.New("the content cannot be written safely")
	ErrInvalidColumn = errors.New("a column title cannot be empty or contain a line break")
)

type line struct {
	text   string
	ending string
}

func splitText(text string) []line {
	var result []line
	start := 0
	for i := 0; i < len(text); i++ {
		if text[i] == '\r' {
			part := text[start:i]
			if i+1 < len(text) && text[i+1] == '\n' {
				result = append(result, line{part, "\r\n"})
				i++
			} else {
				result = append(result, line{part, "\r"})
			}
			start = i + 1
		} else if text[i] == '\n' {
			result = append(result, line{text[start:i], "\n"})
			start = i + 1
		}
	}
	if start < len(text) || len(result) == 0 {
		result = append(result, line{text[start:], ""})
	}
	return result
}

// LineCount reports the exact line count splitText uses for a document.
// Callers use the difference between two revisions to map shifted line ids.
func LineCount(text string) int {
	return len(splitText(text))
}

func joinText(lines []line) string {
	var builder strings.Builder
	for _, value := range lines {
		builder.WriteString(value.text)
		builder.WriteString(value.ending)
	}
	return builder.String()
}

func ParseBoard(markdown string) Board {
	var columns []Column
	lines := splitText(markdown)
	start := 0
	if closing := frontMatterEnd(lines); closing >= 0 {
		start = closing + 1
	}
	var fence fenceState
	for lineNumber := start; lineNumber < len(lines); lineNumber++ {
		value := lines[lineNumber].text
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		if marker, count, ok := fenceRun(trimmed); ok {
			if fence.open {
				if fence.inDetail {
					appendFencedDetail(&columns, value, trimmed)
				}
				if marker == fence.marker && count >= fence.length {
					fence = fenceState{}
				}
				continue
			}
			fence = fenceState{
				open:     true,
				marker:   marker,
				length:   count,
				inDetail: startsWithSpace(value) && hasActiveCard(columns),
			}
			if fence.inDetail {
				appendFencedDetail(&columns, value, trimmed)
			}
			continue
		}
		if fence.open {
			if fence.inDetail {
				appendFencedDetail(&columns, value, trimmed)
			}
			continue
		}
		// Columns are level-two headings at the start of a line. Indented
		// headings belong to the card above them, like all nested content.
		if strings.HasPrefix(value, "## ") {
			columns = append(columns, Column{ID: lineNumber, Title: strings.TrimSpace(value[3:])})
			continue
		}
		if len(columns) == 0 {
			continue
		}
		current := &columns[len(columns)-1]
		// Top-level tasks may separate the checkbox from the title with a space
		// or a tab, as Markdown and Obsidian both allow.
		if strings.HasPrefix(value, "- [") || strings.HasPrefix(value, "* [") {
			if len(value) < 6 || value[4] != ']' || (value[5] != ' ' && value[5] != '\t') ||
				!strings.ContainsRune(" xX", rune(value[3])) {
				continue
			}
			current.Cards = append(current.Cards, Item{
				ID:      lineNumber,
				Text:    value[6:],
				Checked: value[3] != ' ',
			})
			continue
		}
		if len(current.Cards) > 0 && startsWithSpace(value) {
			last := &current.Cards[len(current.Cards)-1]
			last.Details = append(last.Details, trimmed)
		}
	}
	return Board{Columns: columns}
}

// FragmentLocation is the structural target of a heading or ^block fragment
// inside one board revision. ColumnID and ItemID are source line identities;
// either may be -1 when the fragment is not a column or card.
type FragmentLocation struct {
	Line     int
	ColumnID int
	ItemID   int
}

// LocateBoardFragment resolves an explicit heading or ^block fragment against
// board structure. It ignores fenced content, keeps duplicate headings ordered
// by their first occurrence, and reports a card for headings or blocks inside
// that card's block.
func LocateBoardFragment(markdown, fragment string) (FragmentLocation, bool) {
	if fragment == "" {
		return FragmentLocation{}, false
	}
	lines := splitText(markdown)
	start := 0
	if closing := frontMatterEnd(lines); closing >= 0 {
		start = closing + 1
	}
	targetLine := -1
	buildTarget := false
	if strings.HasPrefix(fragment, "^") {
		buildTarget = true
	}
	var fenceMarker byte
	fenceLength := 0
	inFence := false
	for lineNumber := start; lineNumber < len(lines); lineNumber++ {
		value := lines[lineNumber].text
		trimmed := strings.TrimSpace(value)
		if marker, count, ok := fenceRun(trimmed); ok {
			if !inFence {
				inFence = true
				fenceMarker = marker
				fenceLength = count
			} else if marker == fenceMarker && count >= fenceLength {
				inFence = false
			}
			continue
		}
		if inFence || trimmed == "" {
			continue
		}
		if buildTarget {
			if strings.HasSuffix(trimmed, " "+fragment) {
				targetLine = lineNumber
				break
			}
			continue
		}
		if !strings.HasPrefix(trimmed, "#") {
			continue
		}
		title := strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
		if strings.EqualFold(title, fragment) {
			targetLine = lineNumber
			break
		}
	}
	if targetLine < 0 {
		return FragmentLocation{}, false
	}
	board := ParseBoard(markdown)
	columnIndex := -1
	for index, column := range board.Columns {
		if column.ID <= targetLine {
			columnIndex = index
		}
	}
	if columnIndex < 0 {
		return FragmentLocation{}, false
	}
	column := board.Columns[columnIndex]
	if column.ID == targetLine {
		return FragmentLocation{Line: targetLine, ColumnID: column.ID, ItemID: -1}, true
	}
	itemID := -1
	for _, card := range column.Cards {
		if card.ID <= targetLine {
			itemID = card.ID
		}
	}
	if itemID < 0 {
		return FragmentLocation{}, false
	}
	return FragmentLocation{Line: targetLine, ColumnID: -1, ItemID: itemID}, true
}

// frontMatterEnd returns the closing delimiter line for a closed top-of-file
// YAML front matter block. An unclosed block is not treated as front matter.
func frontMatterEnd(lines []line) int {
	if len(lines) == 0 || strings.TrimSpace(strings.TrimPrefix(lines[0].text, "\uFEFF")) != "---" {
		return -1
	}
	for index := 1; index < len(lines); index++ {
		if strings.TrimSpace(lines[index].text) == "---" {
			return index
		}
	}
	return -1
}

type fenceState struct {
	open     bool
	marker   byte
	length   int
	inDetail bool
}

func fenceRun(trimmed string) (byte, int, bool) {
	if trimmed == "" {
		return 0, 0, false
	}
	marker := trimmed[0]
	if marker != '`' && marker != '~' {
		return 0, 0, false
	}
	count := 0
	for count < len(trimmed) && trimmed[count] == marker {
		count++
	}
	if count < 3 {
		return 0, 0, false
	}
	return marker, count, true
}

// appendFencedDetail keeps indented fenced content in its card's Markdown
// while preventing headings or tasks inside the fence from becoming structure.
func appendFencedDetail(columns *[]Column, value, trimmed string) {
	if len(*columns) == 0 {
		return
	}
	current := &(*columns)[len(*columns)-1]
	if len(current.Cards) == 0 || !startsWithSpace(value) {
		return
	}
	last := &current.Cards[len(current.Cards)-1]
	last.Details = append(last.Details, trimmed)
}

func hasActiveCard(columns []Column) bool {
	return len(columns) > 0 && len(columns[len(columns)-1].Cards) > 0
}

func startsWithSpace(value string) bool {
	if value == "" {
		return false
	}
	return unicode.IsSpace([]rune(value)[0])
}

func isCard(board Board, itemID int) bool {
	for _, column := range board.Columns {
		for _, card := range column.Cards {
			if card.ID == itemID {
				return true
			}
		}
	}
	return false
}

func TaskMarkdown(markdown string, itemID int) (string, error) {
	lines := splitText(markdown)
	if !isCard(ParseBoard(markdown), itemID) || itemID < 0 || itemID >= len(lines) {
		return "", ErrInvalidTarget
	}
	end := blockEnd(lines, itemID)
	return joinText(lines[itemID:end]), nil
}

func blockEnd(lines []line, itemID int) int {
	end := itemID + 1
	for end < len(lines) {
		value := lines[end].text
		if startsWithSpace(value) && strings.TrimSpace(value) != "" {
			end++
			continue
		}
		if strings.TrimSpace(value) == "" {
			next := end
			for next < len(lines) && strings.TrimSpace(lines[next].text) == "" {
				next++
			}
			if next < len(lines) && startsWithSpace(lines[next].text) && strings.TrimSpace(lines[next].text) != "" {
				end = next
				continue
			}
		}
		break
	}
	return end
}

func EditTaskText(markdown string, itemID int, text string) (string, error) {
	if strings.ContainsAny(text, "\r\n") || !isCard(ParseBoard(markdown), itemID) {
		return "", ErrInvalidTarget
	}
	lines := splitText(markdown)
	if itemID < 0 || itemID >= len(lines) || len(lines[itemID].text) < 6 {
		return "", ErrInvalidTarget
	}
	lines[itemID].text = lines[itemID].text[:6] + text
	return joinText(lines), nil
}

func ReplaceTask(markdown string, itemID int, text string) (string, error) {
	if !isCard(ParseBoard(markdown), itemID) {
		return "", ErrInvalidTarget
	}
	lines := splitText(markdown)
	end := blockEnd(lines, itemID)
	preferred := lines[itemID].ending
	if preferred == "" {
		preferred = "\n"
		for _, value := range lines {
			if value.ending != "" {
				preferred = value.ending
				break
			}
		}
	}
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	replacement := strings.Split(normalized, "\n")
	for len(replacement) > 0 && replacement[len(replacement)-1] == "" {
		replacement = replacement[:len(replacement)-1]
	}
	if len(replacement) == 0 {
		return "", ErrInvalidTarget
	}
	first := replacement[0]
	trimmed := strings.TrimSpace(first)
	if !strings.HasPrefix(trimmed, "- [ ]") && !strings.HasPrefix(trimmed, "- [x]") &&
		!strings.HasPrefix(trimmed, "- [X]") && !strings.HasPrefix(trimmed, "-") {
		first = lines[itemID].text[:6] + first
		replacement[0] = first
	}
	newLines := make([]line, len(replacement))
	for index, value := range replacement {
		ending := preferred
		if index == len(replacement)-1 && lines[end-1].ending == "" {
			ending = ""
		}
		newLines[index] = line{value, ending}
	}
	lines = append(lines[:itemID], append(newLines, lines[end:]...)...)
	return joinText(lines), nil
}

func RemoveTask(markdown string, itemID int) (string, error) {
	if !isCard(ParseBoard(markdown), itemID) {
		return "", ErrInvalidTarget
	}
	lines := splitText(markdown)
	end := blockEnd(lines, itemID)
	lines = append(lines[:itemID], lines[end:]...)
	return joinText(lines), nil
}

func MoveTask(markdown string, itemID, destinationID, vertical int) (string, error) {
	board := ParseBoard(markdown)
	sourceColumn, destinationColumn := -1, -1
	for index, column := range board.Columns {
		for _, card := range column.Cards {
			if card.ID == itemID {
				sourceColumn = index
			}
		}
		if column.ID == destinationID {
			destinationColumn = index
		}
	}
	if sourceColumn < 0 || destinationColumn < 0 || (sourceColumn == destinationColumn && vertical == 0) {
		return "", ErrInvalidTarget
	}
	lines := splitText(markdown)
	if itemID < 0 || itemID >= len(lines) {
		return "", ErrInvalidTarget
	}
	end := blockEnd(lines, itemID)
	dest := board.Columns[destinationColumn]
	insertion := dest.ID + 1
	if sourceColumn == destinationColumn {
		cardIndex := -1
		for index, card := range dest.Cards {
			if card.ID == itemID {
				cardIndex = index
				break
			}
		}
		if cardIndex < 0 {
			return "", ErrInvalidTarget
		}
		neighbor := cardIndex - 1
		if vertical > 0 {
			neighbor = cardIndex + 1
		}
		if neighbor < 0 || neighbor >= len(dest.Cards) {
			return "", ErrInvalidTarget
		}
		if vertical < 0 {
			insertion = dest.Cards[neighbor].ID
		} else {
			insertion = dest.Cards[neighbor].ID + 1
			for insertion < len(lines) {
				value := lines[insertion].text
				if startsWithSpace(value) && strings.TrimSpace(value) != "" {
					insertion++
					continue
				}
				if strings.TrimSpace(value) == "" {
					next := insertion
					for next < len(lines) && strings.TrimSpace(lines[next].text) == "" {
						next++
					}
					if next < len(lines) && startsWithSpace(lines[next].text) && strings.TrimSpace(lines[next].text) != "" {
						insertion = next
						continue
					}
				}
				break
			}
		}
	}
	if insertion > len(lines) || (insertion >= itemID && insertion < end) {
		return "", ErrUnsafeContent
	}
	preferred := "\n"
	for _, value := range lines {
		if value.ending != "" {
			preferred = value.ending
			break
		}
	}
	hadFinalNewline := lines[len(lines)-1].ending != ""
	moving := append([]line(nil), lines[itemID:end]...)
	lines = append(lines[:itemID], lines[end:]...)
	if insertion > itemID {
		insertion -= end - itemID
	}
	if insertion > 0 && lines[insertion-1].ending == "" {
		lines[insertion-1].ending = preferred
	}
	if insertion < len(lines) && moving[len(moving)-1].ending == "" {
		moving[len(moving)-1].ending = preferred
	}
	combined := make([]line, 0, len(lines)+len(moving))
	combined = append(combined, lines[:insertion]...)
	combined = append(combined, moving...)
	combined = append(combined, lines[insertion:]...)
	lines = combined
	if !hadFinalNewline && len(lines) > 0 {
		lines[len(lines)-1].ending = ""
	}
	return joinText(lines), nil
}

func AddColumn(markdown, title string) (string, error) {
	name := strings.TrimSpace(title)
	if name == "" || strings.ContainsAny(name, "\r\n") {
		return "", ErrInvalidColumn
	}
	if markdown == "" {
		return "## " + name + "\n", nil
	}
	lines := splitText(markdown)
	preferred := "\n"
	for _, value := range lines {
		if value.ending != "" {
			preferred = value.ending
			break
		}
	}
	settings := -1
	for index, value := range lines {
		if strings.HasPrefix(strings.TrimSpace(value.text), "%% kanban:settings") {
			settings = index
			break
		}
	}
	insertion := len(lines)
	if settings >= 0 {
		insertion = settings
		for insertion > 0 && strings.TrimSpace(lines[insertion-1].text) == "" {
			insertion--
		}
	}
	if insertion > 0 && lines[insertion-1].ending == "" {
		lines[insertion-1].ending = preferred
	}
	newLine := line{"## " + name, preferred}
	lines = append(lines[:insertion], append([]line{newLine}, lines[insertion:]...)...)
	return joinText(lines), nil
}

func InsertTask(markdown string, columnID int, text string) (string, error) {
	board := ParseBoard(markdown)
	found := false
	for _, column := range board.Columns {
		if column.ID == columnID {
			found = true
			break
		}
	}
	if !found {
		return "", ErrInvalidTarget
	}
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	content := strings.Split(normalized, "\n")
	for len(content) > 0 && strings.TrimSpace(content[0]) == "" {
		content = content[1:]
	}
	for len(content) > 0 && strings.TrimSpace(content[len(content)-1]) == "" {
		content = content[:len(content)-1]
	}
	if len(content) == 0 || strings.TrimSpace(content[0]) == "" {
		return "", ErrUnsafeContent
	}
	first := content[0]
	trimmed := strings.TrimSpace(first)
	var entries []string
	if strings.HasPrefix(trimmed, "- [ ] ") || strings.HasPrefix(trimmed, "- [x] ") || strings.HasPrefix(trimmed, "- [X] ") {
		entries = append(entries, first)
	} else {
		entries = append(entries, "- [ ] "+first)
	}
	for _, value := range content[1:] {
		switch {
		case strings.TrimSpace(value) == "":
			entries = append(entries, "")
		case startsWithSpace(value):
			entries = append(entries, value)
		default:
			entries = append(entries, "  "+value)
		}
	}
	lines := splitText(markdown)
	preferred := "\n"
	for _, value := range lines {
		if value.ending != "" {
			preferred = value.ending
			break
		}
	}
	insertion := columnID + 1
	hadFinalNewline := lines[len(lines)-1].ending != ""
	if columnID < 0 || columnID >= len(lines) {
		return "", ErrInvalidTarget
	}
	if lines[columnID].ending == "" {
		lines[columnID].ending = preferred
	}
	newLines := make([]line, len(entries))
	for index, value := range entries {
		ending := preferred
		if index == len(entries)-1 && insertion == len(lines) && !hadFinalNewline {
			ending = ""
		}
		newLines[index] = line{value, ending}
	}
	lines = append(lines[:insertion], append(newLines, lines[insertion:]...)...)
	return joinText(lines), nil
}

// InsertTaskBlock inserts an existing full task block at the top of a column
// while preserving the block's own checkbox spelling, indentation and line
// endings. Only the destination heading/EOF newline convention is adjusted
// when needed; unrelated destination lines stay byte-for-byte unchanged.
func InsertTaskBlock(markdown string, columnID int, block string) (string, error) {
	board := ParseBoard(markdown)
	found := false
	for _, column := range board.Columns {
		if column.ID == columnID {
			found = true
			break
		}
	}
	if !found {
		return "", ErrInvalidTarget
	}
	blockLines := splitText(block)
	if len(blockLines) == 0 || strings.TrimSpace(blockLines[0].text) == "" {
		return "", ErrUnsafeContent
	}
	first := blockLines[0].text
	if len(first) < 6 || (first[0] != '-' && first[0] != '*') || first[1] != ' ' || first[2] != '[' ||
		first[4] != ']' || (first[3] != ' ' && first[3] != 'x' && first[3] != 'X') ||
		(first[5] != ' ' && first[5] != '\t') {
		return "", ErrUnsafeContent
	}
	for _, value := range blockLines[1:] {
		if strings.TrimSpace(value.text) != "" && !startsWithSpace(value.text) {
			return "", ErrUnsafeContent
		}
	}
	lines := splitText(markdown)
	if columnID < 0 || columnID >= len(lines) {
		return "", ErrInvalidTarget
	}
	preferred := "\n"
	for _, value := range lines {
		if value.ending != "" {
			preferred = value.ending
			break
		}
	}
	insertion := columnID + 1
	hadFinalNewline := lines[len(lines)-1].ending != ""
	if lines[columnID].ending == "" {
		lines[columnID].ending = preferred
	}
	moving := append([]line(nil), blockLines...)
	last := len(moving) - 1
	if last >= 0 {
		switch {
		case moving[last].ending == "" && (insertion < len(lines) || hadFinalNewline):
			moving[last].ending = preferred
		case moving[last].ending != "" && insertion == len(lines) && !hadFinalNewline:
			moving[last].ending = ""
		}
	}
	combined := make([]line, 0, len(lines)+len(moving))
	combined = append(combined, lines[:insertion]...)
	combined = append(combined, moving...)
	combined = append(combined, lines[insertion:]...)
	return joinText(combined), nil
}
