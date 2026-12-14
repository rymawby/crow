package markdown

import (
	"strings"

	"gopkg.in/yaml.v3"
)

// IsKanbanBoard reports whether a document carries Obsidian Kanban's explicit
// front matter marker. Headings alone never qualify.
func IsKanbanBoard(markdown string) bool {
	value, ok := kanbanPluginValue(markdown)
	if !ok {
		return false
	}
	switch strings.ToLower(value) {
	case "board", "basic":
		return true
	default:
		return false
	}
}

func kanbanPluginValue(markdown string) (string, bool) {
	text := strings.TrimPrefix(markdown, "\uFEFF")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return "", false
	}
	var body []string
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) == "---" {
			var document yaml.Node
			if err := yaml.Unmarshal([]byte(strings.Join(body, "\n")), &document); err != nil {
				return "", false
			}
			if len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
				return "", false
			}
			mapping := document.Content[0]
			for i := 0; i+1 < len(mapping.Content); i += 2 {
				key, value := mapping.Content[i], mapping.Content[i+1]
				if key.Kind == yaml.ScalarNode && key.Tag == "!!str" && key.Value == "kanban-plugin" {
					return value.Value, true
				}
			}
			return "", false
		}
		body = append(body, line)
	}
	return "", false
}
