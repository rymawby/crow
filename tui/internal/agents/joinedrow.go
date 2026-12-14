package agents

import (
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"

	"crow/tui/internal/display"
)

// JoinedRow is a terminal-width-aware view of a card's pending joins. It keeps
// join order, distinguishes prompts from files by text as well as by glyph, and
// always exposes the complete ordered list in Summary.
type JoinedRow struct {
	Width       int
	Entries     []RowEntry
	HiddenCount int
	TotalCount  int
	Items       []JoinItem
}

type RowEntry struct {
	ID        string
	Name      string
	Kind      JoinKind
	Truncated bool
}

const (
	joinedLabel      = "Joined"
	joinedLabelWidth = 6
	rowLabelSpacing  = 1
	rowChipChrome    = 2
	rowChipSpacing   = 1
)

func PresentJoinedRow(stack JoinStack, width int) JoinedRow {
	row := JoinedRow{Width: width, TotalCount: len(stack.Items), Items: append([]JoinItem(nil), stack.Items...)}
	if len(stack.Items) == 0 {
		return row
	}
	budget := width - joinedLabelWidth - rowLabelSpacing
	if budget <= 0 {
		row.HiddenCount = len(stack.Items)
		return row
	}
	fullWidths := make([]int, len(stack.Items))
	fullTotal := 0
	for index, item := range stack.Items {
		fullWidths[index] = rowChipWidth(display.SanitizeLine(item.DisplayName()))
		if index > 0 {
			fullTotal += rowChipSpacing
		}
		fullTotal += fullWidths[index]
	}
	if fullTotal <= budget {
		for _, item := range stack.Items {
			row.Entries = append(row.Entries, RowEntry{ID: item.ID, Name: display.SanitizeLine(item.DisplayName()), Kind: item.Kind})
		}
		return row
	}

	used := 0
	for index, item := range stack.Items {
		remaining := len(stack.Items) - index
		reserve := 0
		if remaining > 1 {
			reserve = rowOverflowWidth(remaining) + rowChipSpacing
		}
		full := fullWidths[index]
		leading := 0
		if len(row.Entries) > 0 {
			leading = rowChipSpacing
		}
		if used+leading+full+reserve <= budget {
			row.Entries = append(row.Entries, RowEntry{ID: item.ID, Name: display.SanitizeLine(item.DisplayName()), Kind: item.Kind})
			used += leading + full
			continue
		}
		room := budget - used - leading - reserve - rowChipChrome
		if room >= 4 {
			name := truncateToWidth(display.SanitizeLine(item.DisplayName()), room)
			row.Entries = append(row.Entries, RowEntry{ID: item.ID, Name: name, Kind: item.Kind, Truncated: true})
			used += leading + rowChipWidth(name)
		}
		row.HiddenCount = len(stack.Items) - len(row.Entries)
		break
	}
	if row.HiddenCount == 0 && len(row.Entries) < len(stack.Items) {
		row.HiddenCount = len(stack.Items) - len(row.Entries)
	}
	if row.HiddenCount > 0 {
		for len(row.Entries) > 0 && used+rowChipSpacing+rowOverflowWidth(row.HiddenCount) > budget {
			removed := row.Entries[len(row.Entries)-1]
			row.Entries = row.Entries[:len(row.Entries)-1]
			row.HiddenCount++
			used -= rowChipWidth(removed.Name)
			if len(row.Entries) > 0 {
				used -= rowChipSpacing
			}
			if removed.Truncated {
				break
			}
		}
	}
	return row
}

func (r JoinedRow) Empty() bool { return r.TotalCount == 0 }

func (r JoinedRow) HasOverflow() bool { return r.HiddenCount > 0 }

func (r JoinedRow) OverflowLabel() string {
	if r.HiddenCount <= 0 {
		return ""
	}
	return "+" + strconv.Itoa(r.HiddenCount)
}

func (r JoinedRow) EstimatedWidth() int {
	if r.Empty() {
		return joinedLabelWidth
	}
	width := joinedLabelWidth + rowLabelSpacing
	for index, entry := range r.Entries {
		if index > 0 {
			width += rowChipSpacing
		}
		width += rowChipWidth(entry.Name)
	}
	if r.HasOverflow() {
		if len(r.Entries) > 0 {
			width += rowChipSpacing
		}
		width += rowOverflowWidth(r.HiddenCount)
	}
	return width
}

// Summary is the single accessible text for the complete ordered stack,
// including entries hidden by width.
func (r JoinedRow) Summary() string {
	if r.Empty() {
		return "Joined: none"
	}
	described := make([]string, 0, len(r.Items))
	for _, item := range r.Items {
		kind := "prompt"
		if item.IsReadOnlyReference() {
			kind = "file"
		}
		described = append(described, kind+" “"+display.SanitizeLine(item.DisplayName())+"”")
	}
	return "Joined, in order: " + strings.Join(described, ", ")
}

func rowChipWidth(name string) int { return rowChipChrome + runewidth.StringWidth(name) }

func rowOverflowWidth(hidden int) int { return runewidth.StringWidth("+" + strconv.Itoa(hidden)) }

func truncateToWidth(name string, maxWidth int) string {
	if maxWidth < 2 {
		return ""
	}
	target := maxWidth - 1
	var builder strings.Builder
	width := 0
	for _, value := range name {
		valueWidth := runewidth.RuneWidth(value)
		if width+valueWidth > target {
			break
		}
		builder.WriteRune(value)
		width += valueWidth
	}
	if builder.Len() == 0 {
		return "…"
	}
	return builder.String() + "…"
}
