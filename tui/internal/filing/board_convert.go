package filing

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"crow/tui/internal/cardcreation"
	"crow/tui/internal/frontmatter"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
)

var metadataLinePattern = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9 _-]*):\s*(.*)$`)
var hashtagPattern = regexp.MustCompile(`(?:^|\s)#([\pL\pN_/-]+)`)

// ConvertBoardCard turns one plain board task into a Markdown note beside the
// board and replaces the task block with a wiki link, preserving checkbox
// state, position, line endings and unrelated board content. guard runs before
// each write; any failure rolls the newly created note back.
func ConvertBoardCard(boardPath string, expected safeio.Revision, itemID int, guard Guard) (string, error) {
	canonical, err := canonicalBoardPath(boardPath)
	if err != nil {
		return "", err
	}
	snapshot, err := safeio.Read(canonical)
	if err != nil {
		return "", err
	}
	if expected != (safeio.Revision{}) && snapshot.Revision != expected {
		return "", errors.New("the board changed on disk; reopen it before converting this card")
	}
	if !markdown.IsKanbanBoard(snapshot.Text) {
		return "", errors.New("the file lacks an Obsidian Kanban board marker")
	}
	board := markdown.ParseBoard(snapshot.Text)
	var item markdown.Item
	found := false
	for _, column := range board.Columns {
		for _, candidate := range column.Cards {
			if candidate.ID == itemID {
				item = candidate
				found = true
				break
			}
		}
		if found {
			break
		}
	}
	if !found {
		return "", markdown.ErrInvalidTarget
	}
	if guard != nil {
		if err := guard(canonical); err != nil {
			return "", err
		}
	}
	title := strings.TrimSpace(item.Text)
	if title == "" {
		title = "Untitled"
	}
	fields, description := boardCardFrontMatter(title, item.Details)
	body := "# " + title + "\n"
	if strings.TrimSpace(description) != "" {
		body += "\n" + strings.TrimRight(description, "\n") + "\n"
	}
	content, err := frontmatter.Encode(fields, body)
	if err != nil {
		return "", err
	}
	notePath, err := cardcreation.CreateNote(filepath.Dir(canonical), title, content)
	if err != nil {
		return "", fmt.Errorf("the card note could not be created: %w", err)
	}
	rollback := func() {
		if data, readErr := os.ReadFile(notePath); readErr == nil && string(data) == content {
			_ = os.Remove(notePath)
		}
	}
	// Recheck the board revision after creating the note so a concurrent edit
	// cannot be overwritten.
	fresh, err := safeio.Read(canonical)
	if err != nil {
		rollback()
		return "", err
	}
	if fresh.Revision != snapshot.Revision {
		rollback()
		return "", errors.New("the board changed on disk; the card and note creation were rolled back")
	}
	block, err := markdown.TaskMarkdown(snapshot.Text, itemID)
	if err != nil {
		rollback()
		return "", err
	}
	prefix := "- [ ] "
	if len(block) >= 6 {
		prefix = block[:6]
	}
	linkName := strings.TrimSuffix(filepath.Base(notePath), filepath.Ext(notePath))
	updated, err := markdown.ReplaceTask(snapshot.Text, itemID, prefix+"[["+linkName+"]]")
	if err != nil {
		rollback()
		return "", err
	}
	if guard != nil {
		if err := guard(canonical); err != nil {
			rollback()
			return "", err
		}
	}
	if _, err := safeio.Save(canonical, updated, snapshot.Revision); err != nil {
		rollback()
		return "", err
	}
	return notePath, nil
}

func boardCardFrontMatter(title string, details []string) ([]frontmatter.Field, string) {
	fields := []frontmatter.Field{{Key: "title", Node: frontmatter.String(title)}}
	description := strings.Join(details, "\n")
	if strings.TrimSpace(description) != "" {
		fields = append(fields, frontmatter.Field{Key: "description", Node: frontmatter.String(description)})
	}
	metadata := map[string]string{}
	var extraOrder []string
	for _, line := range details {
		trimmed := strings.TrimSpace(line)
		matches := metadataLinePattern.FindStringSubmatch(trimmed)
		if len(matches) != 3 {
			continue
		}
		rawKey := strings.TrimSpace(matches[1])
		value := strings.TrimSpace(matches[2])
		if rawKey == "" || value == "" {
			continue
		}
		key, known := canonicalMetadataKey(rawKey)
		if !known {
			key = rawKey
		}
		if _, exists := metadata[key]; !exists && !known {
			extraOrder = append(extraOrder, key)
		}
		if existing, exists := metadata[key]; exists && existing != "" && key == "tags" {
			metadata[key] = existing + "," + value
		} else {
			metadata[key] = value
		}
	}
	origin := metadata["origin"]
	if origin == "" {
		origin = "board"
	}
	addField := func(key, value string) {
		if value != "" {
			fields = append(fields, frontmatter.Field{Key: key, Node: frontmatter.String(value)})
		}
	}
	addField("origin", origin)
	hashtags := collectBoardTags(title, description)
	explicitTags := splitTags(metadata["tags"])
	seen := map[string]bool{}
	var tags []string
	for _, tag := range append(explicitTags, hashtags...) {
		if tag == "" || seen[strings.ToLower(tag)] {
			continue
		}
		seen[strings.ToLower(tag)] = true
		tags = append(tags, tag)
	}
	if len(tags) > 0 {
		fields = append(fields, frontmatter.Field{Key: "tags", Node: frontmatter.List(tags)})
	}
	for _, key := range []string{"date", "created", "updated", "due", "project", "status", "source", "source_url"} {
		if value := metadata[key]; value != "" {
			addField(key, value)
		}
	}
	for _, key := range extraOrder {
		if value := metadata[key]; value != "" {
			if key == "checked" {
				continue
			}
			fields = append(fields, frontmatter.Field{Key: key, Node: frontmatter.String(value)})
		}
	}
	return fields, description
}

func canonicalMetadataKey(raw string) (string, bool) {
	normalized := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(raw), " ", "_"))
	switch normalized {
	case "title":
		return "title", true
	case "description", "summary":
		return "description", true
	case "origin", "source":
		return normalized, true
	case "tags", "tag":
		return "tags", true
	case "date", "created", "updated", "due":
		return normalized, true
	case "project", "status":
		return normalized, true
	case "source_url", "url":
		if normalized == "url" {
			return "source_url", true
		}
		return "source_url", true
	default:
		return raw, false
	}
}

func splitTags(value string) []string {
	value = strings.TrimSpace(value)
	value = strings.TrimPrefix(value, "[")
	value = strings.TrimSuffix(value, "]")
	var tags []string
	for _, part := range strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == ';' || unicode.IsSpace(r)
	}) {
		part = strings.Trim(strings.TrimSpace(part), "\"'")
		part = strings.TrimPrefix(part, "#")
		if part != "" {
			tags = append(tags, part)
		}
	}
	return tags
}

func collectBoardTags(title, description string) []string {
	var tags []string
	for _, input := range []string{title, description} {
		for _, match := range hashtagPattern.FindAllStringSubmatch(input, -1) {
			if len(match) == 2 && match[1] != "" {
				tags = append(tags, match[1])
			}
		}
	}
	return tags
}
