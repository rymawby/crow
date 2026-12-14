package markdown

import (
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

// Workflow is the fixed Crow workflow column of an imported note.
type Workflow string

const (
	Triage  Workflow = "triage"
	Backlog Workflow = "backlog"
	Work    Workflow = "work"
	Done    Workflow = "done"
	Archive Workflow = "archive"
)

// Workflows is the fixed column order from the product specification.
var Workflows = []Workflow{Triage, Backlog, Work, Done, Archive}

func (w Workflow) Label() string {
	switch w {
	case Triage:
		return "Triage"
	case Backlog:
		return "Backlog"
	case Work:
		return "Work"
	case Done:
		return "Done"
	case Archive:
		return "Archive"
	default:
		return string(w)
	}
}

func ParseWorkflow(value string) (Workflow, bool) {
	switch Workflow(strings.ToLower(strings.TrimSpace(value))) {
	case Triage:
		return Triage, true
	case Backlog:
		return Backlog, true
	case Work:
		return Work, true
	case Done:
		return Done, true
	case Archive:
		return Archive, true
	default:
		return "", false
	}
}

// Projection is the deterministic card metadata derived from one Markdown
// source. The source text is never stored here.
type Projection struct {
	Title     string
	Preview   string
	Project   string
	Source    string
	SourceURL *url.URL
	Tags      []string
	Workflow  Workflow
	Warnings  []string
}

type frontMatter struct {
	fields   map[string]*yaml.Node
	warnings []string
	body     []string
}

// Parse derives the Crow card projection from Markdown. It never mutates,
// rewrites or normalizes the source text.
func Parse(text, filename string) Projection {
	lines := splitLines(text)
	front := readFrontMatter(lines)
	warnings := front.warnings

	stringField := func(key string) string {
		node, ok := front.fields[key]
		if !ok {
			return ""
		}
		if node.Kind != yaml.ScalarNode || node.Tag != "!!str" {
			warnings = append(warnings, "Invalid "+key+" metadata.")
			return ""
		}
		return strings.TrimSpace(node.Value)
	}

	title := stringField("title")
	summary := stringField("summary")
	project := stringField("project")
	source := stringField("source")
	if source == "" {
		source = "markdown"
	}
	status := stringField("status")
	workflow := Triage
	if status != "" {
		if parsed, ok := ParseWorkflow(status); ok {
			workflow = parsed
		} else {
			warnings = append(warnings, "Unknown status: "+status)
		}
	}

	var sourceURL *url.URL
	if raw := stringField("source_url"); raw != "" {
		if candidate, err := url.Parse(raw); err == nil && candidate.Host != "" &&
			(strings.EqualFold(candidate.Scheme, "http") || strings.EqualFold(candidate.Scheme, "https")) {
			sourceURL = candidate
		} else {
			warnings = append(warnings, "Invalid source URL.")
		}
	}

	var tags []string
	if node, ok := front.fields["tags"]; ok {
		if node.Kind == yaml.SequenceNode {
			valid := true
			var values []string
			for _, child := range node.Content {
				if child.Kind != yaml.ScalarNode || child.Tag != "!!str" {
					valid = false
					break
				}
				values = append(values, child.Value)
			}
			if valid {
				tags = values
			} else {
				warnings = append(warnings, "Tags must be an array of strings.")
			}
		} else {
			warnings = append(warnings, "Tags must be an array of strings.")
		}
	}

	var heading string
	headingFound := false
	var paragraph []string
	proseDone := false
	var fenceMarker rune
	fenceCount := 0
	fenced := false
	for _, line := range front.body {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			marker := []rune(trimmed)[0]
			if marker == '`' || marker == '~' {
				count := 0
				for _, r := range trimmed {
					if r != marker {
						break
					}
					count++
				}
				if count >= 3 {
					if !fenced {
						fenced, fenceMarker, fenceCount = true, marker, count
					} else if marker == fenceMarker && count >= fenceCount {
						fenced = false
					}
					continue
				}
			}
		}
		if fenced {
			continue
		}
		if !headingFound && strings.HasPrefix(trimmed, "# ") {
			heading = strings.TrimSpace(closingHashes.ReplaceAllString(strings.TrimPrefix(trimmed, "# "), ""))
			headingFound = true
		}
		switch {
		case trimmed == "":
			if len(paragraph) > 0 {
				proseDone = true
			}
		case proseDone:
		case strings.HasPrefix(trimmed, "#"),
			strings.HasPrefix(trimmed, ">"),
			strings.HasPrefix(trimmed, "- "),
			strings.HasPrefix(trimmed, "* "),
			strings.HasPrefix(trimmed, "+ "),
			orderedItem.MatchString(trimmed),
			trimmed == "---" || trimmed == "***" || trimmed == "___":
		default:
			paragraph = append(paragraph, trimmed)
		}
	}

	tagText := tagSearchText(strings.Join(front.body, "\n"))
	for _, value := range scanTags(tagText) {
		tags = append(tags, value)
	}

	seen := map[string]bool{}
	unique := tags[:0]
	for _, tag := range tags {
		tag = strings.Trim(tag, "# ")
		if tag == "" || seen[strings.ToLower(tag)] {
			continue
		}
		seen[strings.ToLower(tag)] = true
		unique = append(unique, tag)
	}
	tags = unique

	preview := summary
	if preview == "" {
		preview = strings.Join(paragraph, " ")
	}
	preview = markdownLink.ReplaceAllString(preview, "${1}")
	preview = previewEmphasis.ReplaceAllString(preview, "")

	if title == "" {
		title = heading
	}
	if title == "" {
		base := filepath.Base(filename)
		title = strings.TrimSuffix(base, filepath.Ext(base))
	}

	return Projection{
		Title:     title,
		Preview:   preview,
		Project:   project,
		Source:    source,
		SourceURL: sourceURL,
		Tags:      tags,
		Workflow:  workflow,
		Warnings:  warnings,
	}
}

var (
	closingHashes   = regexp.MustCompile(`\s+#+\s*$`)
	orderedItem     = regexp.MustCompile(`^\d+[.)]\s`)
	markdownLink    = regexp.MustCompile(`!?\[([^\]]+)\]\([^)]*\)`)
	previewEmphasis = regexp.MustCompile("[`*_~]")
)

func splitLines(text string) []string {
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	return strings.Split(normalized, "\n")
}

func readFrontMatter(lines []string) frontMatter {
	result := frontMatter{fields: map[string]*yaml.Node{}, body: lines}
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return result
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		result.warnings = append(result.warnings, "Front matter has no closing delimiter.")
		return result
	}
	yamlText := strings.Join(lines[1:end], "\n")
	result.body = lines[end+1:]
	if strings.TrimSpace(yamlText) == "" {
		return result
	}
	var document yaml.Node
	if err := yaml.Unmarshal([]byte(yamlText), &document); err != nil {
		result.warnings = append(result.warnings, "Malformed front matter: "+err.Error())
		return result
	}
	if len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		result.warnings = append(result.warnings, "Front matter must be a mapping.")
		return result
	}
	mapping := document.Content[0]
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		key, value := mapping.Content[i], mapping.Content[i+1]
		if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
			result.warnings = append(result.warnings, "Front matter contains a non-string key.")
			continue
		}
		result.fields[key.Value] = value
	}
	return result
}

// tagSearchText removes link destinations and code spans before hashtags are
// recognized. It mirrors the macOS parser so both front ends agree.
func tagSearchText(line string) string {
	chars := []rune(line)
	var out strings.Builder
	for index := 0; index < len(chars); {
		if chars[index] == '\\' && index+1 < len(chars) {
			out.WriteRune(chars[index])
			out.WriteRune(chars[index+1])
			index += 2
			continue
		}
		if chars[index] == '`' {
			end := index
			for end < len(chars) && chars[end] == '`' {
				end++
			}
			length := end - index
			cursor := end
			closing := -1
			for cursor < len(chars) {
				if chars[cursor] != '`' {
					cursor++
					continue
				}
				runEnd := cursor
				for runEnd < len(chars) && chars[runEnd] == '`' {
					runEnd++
				}
				if runEnd-cursor == length {
					closing = runEnd
					break
				}
				cursor = runEnd
			}
			if closing >= 0 {
				out.WriteRune(' ')
				index = closing
				continue
			}
		}
		if chars[index] == ']' && index+1 < len(chars) && chars[index+1] == '(' {
			cursor := index + 2
			depth := 1
			for cursor < len(chars) && depth > 0 {
				if chars[cursor] == '\\' && cursor+1 < len(chars) {
					cursor += 2
					continue
				}
				if chars[cursor] == '(' {
					depth++
				}
				if chars[cursor] == ')' {
					depth--
				}
				cursor++
			}
			if depth == 0 {
				out.WriteRune(']')
				index = cursor
				continue
			}
		}
		out.WriteRune(chars[index])
		index++
	}
	return out.String()
}

func scanTags(text string) []string {
	chars := []rune(text)
	var tags []string
	for index := 0; index < len(chars); index++ {
		if chars[index] != '#' {
			continue
		}
		if index > 0 {
			if chars[index-1] == '\\' || !unicode.IsSpace(chars[index-1]) {
				continue
			}
		}
		cursor := index + 1
		component := readTagComponent(chars, &cursor)
		if component == "" {
			continue
		}
		tag := component
		for cursor < len(chars) && chars[cursor] == '/' {
			cursor++
			next := readTagComponent(chars, &cursor)
			if next == "" {
				break
			}
			tag += "/" + next
		}
		tags = append(tags, tag)
		index = cursor - 1
	}
	return tags
}

func readTagComponent(chars []rune, cursor *int) string {
	start := *cursor
	for *cursor < len(chars) && isTagRune(chars[*cursor]) {
		*cursor = *cursor + 1
	}
	return string(chars[start:*cursor])
}

func isTagRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-'
}
