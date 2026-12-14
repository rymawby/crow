package markdown

import "strings"

// NewBoardTemplate is the upstream Obsidian Kanban zero-column board content,
// used by the Create New Board flow. The top-of-file marker is required for the
// board to qualify as a standalone Obsidian Kanban board.
const NewBoardTemplate = "---\n\nkanban-plugin: board\n\n---\n\n"

// TaskMatches reports whether one task's title or own indented Markdown
// contains filter case-insensitively. Linked documents are outside this scope.
func TaskMatches(item Item, filter string) bool {
	query := strings.ToLower(strings.TrimSpace(filter))
	if query == "" {
		return true
	}
	content := strings.ToLower(item.Text + "\n" + strings.Join(item.Details, "\n"))
	return strings.Contains(content, query)
}

// FilterBoard keeps columns, their order and identities while removing cards
// that do not match a transient filter. A blank filter returns board unchanged.
// Filtering changes visibility only; source Markdown is untouched.
func FilterBoard(board Board, filter string) Board {
	if strings.TrimSpace(filter) == "" {
		return board
	}
	columns := make([]Column, len(board.Columns))
	for index, column := range board.Columns {
		columns[index] = Column{ID: column.ID, Title: column.Title}
		for _, item := range column.Cards {
			if TaskMatches(item, filter) {
				columns[index].Cards = append(columns[index].Cards, item)
			}
		}
	}
	return Board{Columns: columns}
}
