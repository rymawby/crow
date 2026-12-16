package capture

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// TaskLine is one continuation line of a board task block. Text keeps the
// exact indentation and Ending keeps the exact line break so moving a board
// task through Inbox can reconstruct the complete block later.
type TaskLine struct {
	Text   string `json:"text"`
	Ending string `json:"ending,omitempty"`
}

// TaskSource is the structured original board task represented by an Inbox
// capture created by Move to Inbox. Prefix includes the bullet, checkbox and
// separator (for example "- [x] "). Details keep continuation indentation and
// line endings. Older captures omit this field and keep using BoardTaskText.
type TaskSource struct {
	Prefix          string     `json:"prefix"`
	Checked         bool       `json:"checked"`
	Title           string     `json:"title"`
	FirstLineEnding string     `json:"firstLineEnding,omitempty"`
	Details         []TaskLine `json:"details,omitempty"`
}

type blockLine struct {
	text   string
	ending string
}

func splitBlockLines(block string) []blockLine {
	var lines []blockLine
	start := 0
	for index := 0; index < len(block); index++ {
		switch block[index] {
		case '\r':
			ending := "\r"
			if index+1 < len(block) && block[index+1] == '\n' {
				ending = "\r\n"
				index++
			}
			lines = append(lines, blockLine{block[start : index-len(ending)+1], ending})
			start = index + 1
		case '\n':
			lines = append(lines, blockLine{block[start:index], "\n"})
			start = index + 1
		}
	}
	if start < len(block) || len(lines) == 0 {
		lines = append(lines, blockLine{text: block[start:]})
	}
	return lines
}

func validTaskPrefix(prefix string) bool {
	if len(prefix) != 6 {
		return false
	}
	if prefix[0] != '-' && prefix[0] != '*' {
		return false
	}
	if prefix[1] != ' ' || prefix[2] != '[' || prefix[4] != ']' || (prefix[5] != ' ' && prefix[5] != '\t') {
		return false
	}
	return prefix[3] == ' ' || prefix[3] == 'x' || prefix[3] == 'X'
}

func validLineEnding(ending string) bool {
	return ending == "" || ending == "\n" || ending == "\r\n" || ending == "\r"
}

// ParseTaskBlock converts one full Markdown task block into structured source
// fields. It accepts the same task syntax as the board parser.
func ParseTaskBlock(block string) (TaskSource, error) {
	lines := splitBlockLines(block)
	first := lines[0].text
	if len(first) < 6 {
		return TaskSource{}, errors.New("the task block does not begin with a checkbox task")
	}
	prefix := first[:6]
	if !validTaskPrefix(prefix) {
		return TaskSource{}, errors.New("the task block does not begin with a checkbox task")
	}
	source := TaskSource{
		Prefix:          prefix,
		Checked:         prefix[3] != ' ',
		Title:           first[6:],
		FirstLineEnding: lines[0].ending,
	}
	for _, line := range lines[1:] {
		source.Details = append(source.Details, TaskLine{Text: line.text, Ending: line.ending})
	}
	return source, nil
}

// Markdown reconstructs the exact original task block.
func (s TaskSource) Markdown() (string, error) {
	if !validTaskPrefix(s.Prefix) {
		return "", errors.New("the structured task prefix is invalid")
	}
	if strings.ContainsAny(s.Title, "\r\n") || !validLineEnding(s.FirstLineEnding) {
		return "", errors.New("the structured task title is invalid")
	}
	var builder strings.Builder
	builder.WriteString(s.Prefix)
	builder.WriteString(s.Title)
	builder.WriteString(s.FirstLineEnding)
	for _, line := range s.Details {
		if strings.ContainsAny(line.Text, "\r\n") || !validLineEnding(line.Ending) {
			return "", errors.New("the structured task detail is invalid")
		}
		if strings.TrimSpace(line.Text) != "" {
			first, _ := utf8.DecodeRuneInString(line.Text)
			if !unicode.IsSpace(first) {
				return "", errors.New("the structured task detail lost its indentation")
			}
		}
		builder.WriteString(line.Text)
		builder.WriteString(line.Ending)
	}
	return builder.String(), nil
}

// DisplayTitle is the readable Inbox title without checkbox syntax.
func (s TaskSource) DisplayTitle() string {
	title := strings.TrimSpace(s.Title)
	if title == "" {
		return "Untitled task"
	}
	return title
}

// DisplayBody is the readable card body: continuation lines with their common
// board indentation removed, links and nested Markdown preserved, and outer
// blank lines trimmed. The exact bytes remain in Details for reconstruction.
func (s TaskSource) DisplayBody() string {
	if len(s.Details) == 0 {
		return ""
	}
	texts := make([]string, len(s.Details))
	for index, line := range s.Details {
		texts[index] = line.Text
	}
	common := ""
	have := false
	for _, value := range texts {
		if strings.TrimSpace(value) == "" {
			continue
		}
		indent := value[:len(value)-len(strings.TrimLeftFunc(value, unicode.IsSpace))]
		if !have {
			common = indent
			have = true
			continue
		}
		for !strings.HasPrefix(indent, common) {
			common = common[:len(common)-1]
		}
	}
	if common != "" {
		for index, value := range texts {
			if strings.HasPrefix(value, common) {
				texts[index] = value[len(common):]
			}
		}
	}
	start, end := 0, len(texts)
	for start < end && strings.TrimSpace(texts[start]) == "" {
		start++
	}
	for end > start && strings.TrimSpace(texts[end-1]) == "" {
		end--
	}
	return strings.Join(texts[start:end], "\n")
}
