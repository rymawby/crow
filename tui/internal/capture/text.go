package capture

import (
	"net/url"
	"strings"
)

// BackingText is the Markdown note content for an Inbox card. A note created by
// newMarkdown starts empty; this text is written only at filing, and only into
// a still-empty note.
func BackingText(item Item) string {
	var lines []string
	lines = append(lines, "# "+item.Title)
	if strings.TrimSpace(item.Body) != "" {
		lines = append(lines, "", item.Body)
	}
	if raw := item.SourceURL; raw != "" {
		lines = append(lines, "", "["+linkLabel(item, raw)+"]("+raw+")")
	} else if item.RawLink != "" {
		lines = append(lines, "", "["+linkLabel(item, item.RawLink)+"]("+item.RawLink+")")
	}
	if len(item.Attachments) > 0 {
		lines = append(lines, "", "## Attachments")
		for _, attachment := range item.Attachments {
			fileURL := (&url.URL{Scheme: "file", Path: attachment.Path}).String()
			name := strings.ReplaceAll(attachment.Name, "]", `\]`)
			if attachment.IsImage {
				lines = append(lines, "!["+name+"](<"+fileURL+">)")
			} else {
				lines = append(lines, "- ["+name+"](<"+fileURL+">)")
			}
		}
	}
	if strings.TrimSpace(item.Origin) != "" {
		lines = append(lines, "", "Origin: "+item.Origin)
	}
	return strings.Join(lines, "\n") + "\n"
}

// BoardTaskText is inserted through the guarded Obsidian task path. The first
// line becomes the task and the remaining lines become indented details.
func BoardTaskText(item Item) string {
	title := strings.TrimSpace(item.Title)
	if title == "" {
		title = "Inbox capture"
	}
	lines := []string{title}
	if strings.TrimSpace(item.Body) != "" {
		lines = append(lines, strings.Split(item.Body, "\n")...)
	}
	if raw := item.SourceURL; raw != "" {
		lines = append(lines, "["+linkLabel(item, raw)+"]("+raw+")")
	} else if item.RawLink != "" {
		lines = append(lines, "["+linkLabel(item, item.RawLink)+"]("+item.RawLink+")")
	}
	for _, attachment := range item.Attachments {
		fileURL := (&url.URL{Scheme: "file", Path: attachment.Path}).String()
		name := strings.ReplaceAll(attachment.Name, "]", `\]`)
		if attachment.IsImage {
			lines = append(lines, "!["+name+"](<"+fileURL+">)")
		} else {
			lines = append(lines, "- ["+name+"](<"+fileURL+">)")
		}
	}
	if strings.TrimSpace(item.Origin) != "" {
		lines = append(lines, "Origin: "+item.Origin)
	}
	return strings.Join(lines, "\n")
}

func linkLabel(item Item, raw string) string {
	if item.SourceURL != "" {
		if parsed, err := url.Parse(item.SourceURL); err == nil && parsed.Host != "" {
			return parsed.Host
		}
	}
	if strings.TrimSpace(item.Title) != "" {
		return item.Title
	}
	return raw
}
