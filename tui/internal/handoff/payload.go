package handoff

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// PayloadKind is one portable T3 transport. File is intentionally absent:
// T3 Code has no attachment ingress for the supported prompt link, so it is
// not offered rather than shown as a dead choice.
type PayloadKind string

const (
	PayloadText         PayloadKind = "text"
	PayloadLink         PayloadKind = "link"
	PayloadRenderedText PayloadKind = "renderedText"
)

func (p PayloadKind) Key() string {
	switch p {
	case PayloadText:
		return "t"
	case PayloadLink:
		return "l"
	case PayloadRenderedText:
		return "r"
	default:
		return ""
	}
}

func (p PayloadKind) Label() string {
	switch p {
	case PayloadText:
		return "Text"
	case PayloadLink:
		return "Link"
	case PayloadRenderedText:
		return "Full rendered text"
	default:
		return string(p)
	}
}

// PayloadChoice is one visible transport row. Rows are only built for payloads
// that can actually be produced for the current selection.
type PayloadChoice struct {
	ID     string
	Key    string
	Label  string
	Detail string
}

// LinkChoice is one resolvable, labelled link target. The row is offered only
// when Value is non-empty, so an unresolved or unauthorized reference never
// becomes a dead entry.
type LinkChoice struct {
	ID     string
	Key    string
	Label  string
	Detail string
	Value  string
}

// LinkInput describes the authorized link targets for one selection. A board
// task has no file/source/Obsidian identity of its own; it only contributes
// resolved linked-note targets.
type LinkInput struct {
	SourceURL   string
	FileURL     string
	FileLabel   string
	ObsidianURL string
	LinkedNotes []LinkChoice
}

// LinkChoices returns the ordered link rows: original source, source file (or
// the caller's label such as Card/Owning board), Obsidian location, then each
// authorized linked note. Unresolvable entries are omitted.
func LinkChoices(input LinkInput) []LinkChoice {
	var choices []LinkChoice
	add := func(id, label, detail, value string) {
		if strings.TrimSpace(value) == "" {
			return
		}
		choices = append(choices, LinkChoice{ID: id, Label: label, Detail: detail, Value: value})
	}
	add("source", "Original source", input.SourceURL, input.SourceURL)
	if strings.TrimSpace(input.FileURL) != "" {
		label := strings.TrimSpace(input.FileLabel)
		if label == "" {
			label = "Source file"
		}
		detail := input.FileURL
		if parsed, err := url.Parse(input.FileURL); err == nil && parsed.Scheme == "file" {
			detail = parsed.Path
		}
		add("file", label, detail, input.FileURL)
	}
	add("obsidian", "Obsidian location", "", input.ObsidianURL)
	for _, note := range input.LinkedNotes {
		if strings.TrimSpace(note.Value) == "" {
			continue
		}
		id := strings.TrimSpace(note.ID)
		if id == "" {
			id = "note-" + note.Value
		}
		label := note.Label
		if strings.TrimSpace(label) == "" {
			label = note.Value
		}
		choices = append(choices, LinkChoice{
			ID: id, Label: label, Detail: note.Detail, Value: note.Value,
		})
	}
	for index := range choices {
		choices[index].Key = strconv.Itoa(index + 1)
	}
	return choices
}

// PayloadChoices returns Text, Link when at least one link resolves, and Full
// rendered text when source text exists. File is never included.
func PayloadChoices(hasText bool, links []LinkChoice) []PayloadChoice {
	var choices []PayloadChoice
	if hasText {
		choices = append(choices, PayloadChoice{
			ID: string(PayloadText), Key: PayloadText.Key(), Label: PayloadText.Label(),
			Detail: "Raw Markdown inside the selected card",
		})
	}
	if len(links) > 0 {
		choices = append(choices, PayloadChoice{
			ID: string(PayloadLink), Key: PayloadLink.Key(), Label: PayloadLink.Label(),
			Detail: "Choose a link",
		})
	}
	if hasText {
		choices = append(choices, PayloadChoice{
			ID: string(PayloadRenderedText), Key: PayloadRenderedText.Key(), Label: PayloadRenderedText.Label(),
			Detail: "Readable text shown for the card, including resolved embeds",
		})
	}
	return choices
}

// PayloadSelection is the explicit user choice after the payload chooser.
type PayloadSelection struct {
	Kind PayloadKind
	Link *LinkChoice
}

// Text returns exactly the chosen payload. A missing link is an error rather
// than a silent fallback to another payload.
func (s PayloadSelection) Text(sourceText, renderedText string) (string, error) {
	switch s.Kind {
	case PayloadText:
		return sourceText, nil
	case PayloadRenderedText:
		return renderedText, nil
	case PayloadLink:
		if s.Link == nil || strings.TrimSpace(s.Link.Value) == "" {
			return "", errors.New("choose a resolvable link before preparing the T3 handoff")
		}
		return s.Link.Value, nil
	default:
		return "", fmt.Errorf("the %s payload is not available for T3 Code", s.Kind)
	}
}

// RenderedText returns the readable text Crow shows for a card. Front matter,
// fence markers, heading and list markers are simplified; ordinary links keep
// their label and target; a resolved embed is expanded once. The embed callback
// must only return authorized content and is never given remote targets.
func RenderedText(markdown string, embed func(target, fragment string) (string, bool)) string {
	return renderedText(markdown, embed, 0)
}

func renderedText(markdown string, embed func(target, fragment string) (string, bool), depth int) string {
	lines := strings.Split(stripRenderFrontMatter(markdown), "\n")
	output := make([]string, 0, len(lines))
	fenced := false
	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fenced = !fenced
			continue
		}
		line := raw
		if !fenced {
			line = replaceWikiReferences(line, embed, depth)
			line = simplifyMarkdownLine(line)
		}
		output = append(output, strings.TrimRightFunc(line, unicode.IsSpace))
	}
	text := strings.Join(output, "\n")
	for strings.Contains(text, "\n\n\n") {
		text = strings.ReplaceAll(text, "\n\n\n", "\n\n")
	}
	return strings.TrimSpace(text)
}

func stripRenderFrontMatter(markdown string) string {
	normalized := strings.ReplaceAll(strings.ReplaceAll(markdown, "\r\n", "\n"), "\r", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return normalized
	}
	remainder := normalized[len("---\n"):]
	closing := strings.Index(remainder, "\n---")
	if closing < 0 {
		return normalized
	}
	return strings.Trim(remainder[closing+len("\n---"):], "\n")
}

var wikiReferencePattern = regexp.MustCompile(`!?\[\[[^\]\n]+\]\]`)

func replaceWikiReferences(line string, embed func(target, fragment string) (string, bool), depth int) string {
	if !strings.Contains(line, "[[") {
		return line
	}
	return wikiReferencePattern.ReplaceAllStringFunc(line, func(raw string) string {
		target, fragment, label, embedded := parseWikiReference(raw)
		if embedded && depth < 1 && embed != nil {
			if body, ok := embed(target, fragment); ok {
				return renderedText(body, embed, depth+1)
			}
		}
		return label
	})
}

func parseWikiReference(raw string) (target, fragment, label string, embedded bool) {
	body := raw
	if strings.HasPrefix(body, "!") {
		embedded = true
		body = body[1:]
	}
	body = strings.TrimPrefix(body, "[[")
	body = strings.TrimSuffix(body, "]]")
	pieces := strings.SplitN(body, "|", 2)
	address := strings.SplitN(pieces[0], "#", 2)
	target = address[0]
	if len(address) > 1 {
		fragment = address[1]
	}
	label = target
	if len(pieces) > 1 {
		label = pieces[1]
	} else if target == "" && fragment != "" {
		label = fragment
	}
	return target, fragment, label, embedded
}

var (
	checklistPattern = regexp.MustCompile(`^\s*[-*+] \[[ xX]\] `)
	bulletPattern    = regexp.MustCompile(`^\s*[-*+] `)
	imagePattern     = regexp.MustCompile(`!\[([^\]]*)\]\(([^)]+)\)`)
	linkPattern      = regexp.MustCompile(`\[([^\]]+)\]\(([^)]+)\)`)
	boldStarPattern  = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	boldUnderPattern = regexp.MustCompile(`__([^_]+)__`)
	italicPattern    = regexp.MustCompile(`\*([^*]+)\*`)
	codePattern      = regexp.MustCompile("`([^`]+)`")
	blockIDPattern   = regexp.MustCompile(`\s+\^[A-Za-z0-9-]+$`)
)

func simplifyMarkdownLine(value string) string {
	trimmed := strings.TrimSpace(value)
	switch {
	case strings.HasPrefix(trimmed, "#"):
		value = strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
	case strings.HasPrefix(trimmed, ">"):
		value = strings.TrimSpace(strings.TrimLeft(trimmed, ">"))
	default:
		if location := checklistPattern.FindStringIndex(value); location != nil {
			marker := "○ "
			matched := value[location[0]:location[1]]
			if strings.Contains(matched, "[x]") || strings.Contains(matched, "[X]") {
				marker = "✓ "
			}
			value = value[:location[0]] + marker + value[location[1]:]
		} else if location := bulletPattern.FindStringIndex(value); location != nil {
			value = value[:location[0]] + "• " + value[location[1]:]
		}
	}
	value = imagePattern.ReplaceAllString(value, "$1 ($2)")
	value = linkPattern.ReplaceAllString(value, "$1 ($2)")
	value = boldStarPattern.ReplaceAllString(value, "$1")
	value = boldUnderPattern.ReplaceAllString(value, "$1")
	value = italicPattern.ReplaceAllString(value, "$1")
	value = simplifyUnderscoreItalics(value)
	value = codePattern.ReplaceAllString(value, "$1")
	value = blockIDPattern.ReplaceAllString(value, "")
	return value
}

// simplifyUnderscoreItalics removes a single underscore pair only when both
// boundaries are non-alphanumeric, matching the native rule without RE2
// lookaround support.
func simplifyUnderscoreItalics(value string) string {
	if !strings.Contains(value, "_") {
		return value
	}
	var builder strings.Builder
	builder.Grow(len(value))
	for index := 0; index < len(value); {
		if value[index] == '_' && (index == 0 || !isASCIIAlphanumeric(value[index-1])) {
			end := index + 1
			for end < len(value) && value[end] != '_' {
				end++
			}
			if end > index+1 && end < len(value) && (end+1 == len(value) || !isASCIIAlphanumeric(value[end+1])) {
				builder.WriteString(value[index+1 : end])
				index = end + 1
				continue
			}
		}
		builder.WriteByte(value[index])
		index++
	}
	return builder.String()
}

func isASCIIAlphanumeric(value byte) bool {
	return (value >= 'a' && value <= 'z') || (value >= 'A' && value <= 'Z') || (value >= '0' && value <= '9')
}
