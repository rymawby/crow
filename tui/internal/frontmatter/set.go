package frontmatter

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

type textLine struct {
	text   string
	ending string
}

func splitTextLines(text string) []textLine {
	var lines []textLine
	start := 0
	for index := 0; index < len(text); index++ {
		switch text[index] {
		case '\r':
			ending := "\r"
			if index+1 < len(text) && text[index+1] == '\n' {
				ending = "\r\n"
				index++
			}
			lines = append(lines, textLine{text: text[start : index+1-len(ending)], ending: ending})
			start = index + 1
		case '\n':
			lines = append(lines, textLine{text: text[start:index], ending: "\n"})
			start = index + 1
		}
	}
	if start < len(text) || len(lines) == 0 {
		lines = append(lines, textLine{text: text[start:], ending: ""})
	}
	return lines
}

func joinTextLines(lines []textLine) string {
	var builder strings.Builder
	for _, line := range lines {
		builder.WriteString(line.text)
		builder.WriteString(line.ending)
	}
	return builder.String()
}

func preferredEnding(lines []textLine) string {
	counts := map[string]int{}
	first := ""
	for _, line := range lines {
		if line.ending == "" {
			continue
		}
		if first == "" {
			first = line.ending
		}
		counts[line.ending]++
	}
	best := first
	bestCount := 0
	for ending, count := range counts {
		if count > bestCount {
			best = ending
			bestCount = count
		}
	}
	if best == "" {
		return "\n"
	}
	return best
}

func encodeKeyValue(key, value string) ([]string, error) {
	var buffer bytes.Buffer
	encoder := yaml.NewEncoder(&buffer)
	encoder.SetIndent(2)
	node := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		String(value),
	}}
	if err := encoder.Encode(node); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	rendered := strings.TrimSuffix(buffer.String(), "\n")
	rendered = strings.TrimPrefix(rendered, "---\n")
	rendered = strings.TrimSuffix(rendered, "\n...")
	rendered = strings.TrimSuffix(rendered, "\n")
	if rendered == "" {
		return nil, errors.New("could not render front matter value")
	}
	return strings.Split(strings.ReplaceAll(rendered, "\r\n", "\n"), "\n"), nil
}

// SetScalar sets one top-level front matter property to a YAML string scalar.
// It creates a leading front matter block when absent, preserves unrelated
// lines and line-ending conventions, and returns changed=false when the
// existing string scalar already matches. Malformed, duplicated or unsupported
// front matter is rejected without returning modified text.
func SetScalar(text, key, value string) (string, bool, error) {
	if strings.TrimSpace(key) == "" {
		return text, false, errors.New("front matter property is empty")
	}
	lines := splitTextLines(text)
	bom := ""
	firstText := lines[0].text
	if strings.HasPrefix(firstText, "\uFEFF") {
		bom = "\uFEFF"
		firstText = strings.TrimPrefix(firstText, "\uFEFF")
	}
	preferred := preferredEnding(lines)
	encoded, err := encodeKeyValue(key, value)
	if err != nil {
		return text, false, err
	}

	if strings.TrimPrefix(firstText, " ") != firstText || strings.TrimSpace(firstText) != "---" {
		// No leading front matter: prepend one without touching the body.
		ending := preferred
		front := []textLine{{text: bom + "---", ending: ending}}
		for _, line := range encoded {
			front = append(front, textLine{text: line, ending: ending})
		}
		front = append(front, textLine{text: "---", ending: ending})
		body := append([]textLine(nil), lines...)
		body[0].text = strings.TrimPrefix(body[0].text, "\uFEFF")
		return joinTextLines(append(front, body...)), true, nil
	}
	closing := -1
	for index := 1; index < len(lines); index++ {
		if strings.TrimSpace(lines[index].text) == "---" {
			closing = index
			break
		}
	}
	if closing < 0 {
		return text, false, errors.New("front matter has no closing delimiter")
	}
	rawLines := make([]string, 0, closing-1)
	for index := 1; index < closing; index++ {
		rawLines = append(rawLines, lines[index].text)
	}
	raw := strings.Join(rawLines, "\n")
	var root yaml.Node
	if strings.TrimSpace(raw) != "" {
		if err := yaml.Unmarshal([]byte(raw), &root); err != nil {
			return text, false, fmt.Errorf("front matter is not valid YAML: %w", err)
		}
	}
	var mapping *yaml.Node
	if len(root.Content) > 0 {
		mapping = root.Content[0]
	}
	if mapping != nil && mapping.Kind != yaml.MappingNode {
		return text, false, errors.New("front matter must be a YAML mapping")
	}
	seen := map[string]bool{}
	if mapping != nil {
		for index := 0; index+1 < len(mapping.Content); index += 2 {
			keyNode := mapping.Content[index]
			if keyNode.Kind != yaml.ScalarNode || keyNode.Tag != "!!str" {
				return text, false, errors.New("front matter contains a non-string key")
			}
			if seen[keyNode.Value] {
				return text, false, fmt.Errorf("front matter contains duplicate property %q", keyNode.Value)
			}
			seen[keyNode.Value] = true
		}
		for index := 0; index+1 < len(mapping.Content); index += 2 {
			keyNode, valueNode := mapping.Content[index], mapping.Content[index+1]
			if keyNode.Value != key {
				continue
			}
			// Target property exists: it must be a scalar and is replaced in
			// place without touching any unrelated line.
			if valueNode.Kind != yaml.ScalarNode {
				return text, false, fmt.Errorf("front matter property %q is not a scalar", key)
			}
			if valueNode.Tag == "!!str" && valueNode.Value == value {
				return text, false, nil
			}
			lineIndex := 1 + keyNode.Line - 1
			if lineIndex < 1 || lineIndex >= closing {
				return text, false, errors.New("front matter property location could not be resolved")
			}
			end := lineIndex + 1
			inlineScalar := valueNode.Line == keyNode.Line &&
				valueNode.Style != yaml.LiteralStyle && valueNode.Style != yaml.FoldedStyle
			if !inlineScalar {
				limit := closing
				for index := lineIndex + 1; index < limit; {
					line := lines[index]
					if strings.HasPrefix(line.text, " ") || strings.HasPrefix(line.text, "\t") {
						end = index + 1
						index++
						continue
					}
					if strings.TrimSpace(line.text) == "" {
						next := index
						for next < limit && strings.TrimSpace(lines[next].text) == "" {
							next++
						}
						if next < limit && (strings.HasPrefix(lines[next].text, " ") || strings.HasPrefix(lines[next].text, "\t")) {
							end = next + 1
							index = next
							continue
						}
					}
					break
				}
			}
			ending := lines[lineIndex].ending
			if ending == "" {
				ending = preferred
			}
			replacement := make([]textLine, 0, len(encoded))
			for _, line := range encoded {
				replacement = append(replacement, textLine{text: line, ending: ending})
			}
			if len(replacement) > 0 {
				replacement[len(replacement)-1].ending = lines[lineIndex].ending
				if replacement[len(replacement)-1].ending == "" {
					replacement[len(replacement)-1].ending = ending
				}
			}
			updated := make([]textLine, 0, len(lines)-(end-lineIndex)+len(replacement))
			updated = append(updated, lines[:lineIndex]...)
			updated = append(updated, replacement...)
			updated = append(updated, lines[end:]...)
			return joinTextLines(updated), true, nil
		}
	}
	// Property absent: insert before the closing delimiter, preserving all
	// existing front matter text.
	ending := preferred
	if closing > 0 && lines[closing-1].ending != "" {
		ending = lines[closing-1].ending
	} else if lines[closing].ending != "" {
		ending = lines[closing].ending
	}
	inserted := make([]textLine, 0, len(encoded))
	for _, line := range encoded {
		inserted = append(inserted, textLine{text: line, ending: ending})
	}
	updated := make([]textLine, 0, len(lines)+len(inserted))
	updated = append(updated, lines[:closing]...)
	updated = append(updated, inserted...)
	updated = append(updated, lines[closing:]...)
	return joinTextLines(updated), true, nil
}
