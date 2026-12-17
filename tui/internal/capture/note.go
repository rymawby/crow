package capture

import (
	"fmt"

	"gopkg.in/yaml.v3"
	"strings"
	"time"
	"unicode"

	"crow/tui/internal/frontmatter"
)

// NoteContent is the portable Markdown note for an Inbox capture. Every
// available capture field is preserved as valid YAML front matter; the
// readable body stays the existing backing text.
func NoteContent(item Item) (string, error) {
	var fields []frontmatter.Field
	appendField := func(key string, node *yaml.Node) {
		if node != nil {
			fields = append(fields, frontmatter.Field{Key: key, Node: node})
		}
	}
	appendField("title", frontmatter.String(item.Title))
	if strings.TrimSpace(item.Origin) != "" {
		appendField("origin", frontmatter.String(item.Origin))
	}
	if strings.TrimSpace(item.SourceURL) != "" {
		appendField("source_url", frontmatter.String(item.SourceURL))
	}
	if strings.TrimSpace(item.RawLink) != "" {
		appendField("link", frontmatter.String(item.RawLink))
	}
	if item.Reference != nil {
		appendField("linkage", frontmatter.Map([]frontmatter.Field{
			{Key: "pluginID", Node: frontmatter.String(item.Reference.PluginID)},
			{Key: "payload", Node: stringMapNode(item.Reference.Payload)},
		}))
	}
	tags := noteTags(item)
	if len(tags) > 0 {
		appendField("tags", frontmatter.List(tags))
	}
	if !item.CapturedAt.IsZero() {
		appendField("captured", frontmatter.String(item.CapturedAt.UTC().Format(time.RFC3339)))
	}
	if strings.TrimSpace(item.RequestID) != "" {
		appendField("request_id", frontmatter.String(item.RequestID))
	}
	if len(item.Attachments) > 0 {
		var attachments []*yaml.Node
		for _, attachment := range item.Attachments {
			attachments = append(attachments, frontmatter.Map([]frontmatter.Field{
				{Key: "name", Node: frontmatter.String(attachment.Name)},
				{Key: "path", Node: frontmatter.String(attachment.Path)},
				{Key: "byteCount", Node: frontmatter.String(fmt.Sprintf("%d", attachment.ByteCount))},
				{Key: "isImage", Node: frontmatter.Bool(attachment.IsImage)},
			}))
		}
		appendField("attachments", &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: attachments})
	}
	if item.TaskSource != nil {
		source := item.TaskSource
		var details []*yaml.Node
		for _, line := range source.Details {
			details = append(details, frontmatter.Map([]frontmatter.Field{
				{Key: "text", Node: frontmatter.String(line.Text)},
				{Key: "ending", Node: frontmatter.String(line.Ending)},
			}))
		}
		appendField("task_source", frontmatter.Map([]frontmatter.Field{
			{Key: "prefix", Node: frontmatter.String(source.Prefix)},
			{Key: "checked", Node: frontmatter.Bool(source.Checked)},
			{Key: "title", Node: frontmatter.String(source.Title)},
			{Key: "firstLineEnding", Node: frontmatter.String(source.FirstLineEnding)},
			{Key: "details", Node: &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: details}},
		}))
	}
	if strings.TrimSpace(item.NoteKind) != "" {
		appendField("note_kind", frontmatter.String(item.NoteKind))
	}
	return frontmatter.Encode(fields, BackingText(item))
}

func stringMapNode(values map[string]string) *yaml.Node {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	// stable, deterministic order
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	entries := make([]frontmatter.Field, 0, len(keys))
	for _, key := range keys {
		entries = append(entries, frontmatter.Field{Key: key, Node: frontmatter.String(values[key])})
	}
	return frontmatter.Map(entries)
}

func noteTags(item Item) []string {
	seen := map[string]bool{}
	var tags []string
	for _, source := range []string{item.Title, item.Body} {
		for _, tag := range scanNoteTags(source) {
			if strings.TrimSpace(tag) == "" || seen[strings.ToLower(tag)] {
				continue
			}
			seen[strings.ToLower(tag)] = true
			tags = append(tags, tag)
		}
	}
	return tags
}

func scanNoteTags(text string) []string {
	var tags []string
	runes := []rune(text)
	for index := 0; index < len(runes); index++ {
		if runes[index] != '#' {
			continue
		}
		if index > 0 && (runes[index-1] == '\\' || !unicode.IsSpace(runes[index-1])) {
			continue
		}
		cursor := index + 1
		start := cursor
		for cursor < len(runes) && (unicode.IsLetter(runes[cursor]) || unicode.IsDigit(runes[cursor]) || runes[cursor] == '_' || runes[cursor] == '-') {
			cursor++
		}
		if cursor == start {
			continue
		}
		tags = append(tags, string(runes[start:cursor]))
		index = cursor - 1
	}
	return tags
}
