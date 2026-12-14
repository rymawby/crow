package display

import "strings"

// Sanitize removes terminal escape sequences and replaces control characters
// in user content before it is rendered. Newlines are retained so callers can
// render multi-line bodies; use SanitizeLine for labels, paths and statuses.
func Sanitize(value string) string {
	var out strings.Builder
	runes := []rune(value)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == 0x1b {
			i = skipEscape(runes, i)
			continue
		}
		if r == '\n' {
			out.WriteRune(r)
			continue
		}
		if r == '\t' {
			out.WriteString("    ")
			continue
		}
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) || isBidiControl(r) {
			out.WriteRune(' ')
			continue
		}
		out.WriteRune(r)
	}
	return out.String()
}

func SanitizeLine(value string) string {
	return strings.Join(strings.Split(Sanitize(value), "\n"), " ")
}

func isBidiControl(r rune) bool {
	return (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069)
}

func skipEscape(runes []rune, index int) int {
	if index+1 >= len(runes) {
		return index
	}
	next := runes[index+1]
	switch next {
	case '[':
		for i := index + 2; i < len(runes); i++ {
			if runes[i] >= 0x40 && runes[i] <= 0x7e {
				return i
			}
		}
		return len(runes) - 1
	case ']':
		for i := index + 2; i < len(runes); i++ {
			if runes[i] == 0x07 {
				return i
			}
			if runes[i] == 0x1b && i+1 < len(runes) && runes[i+1] == '\\' {
				return i + 1
			}
		}
		return len(runes) - 1
	default:
		return index + 1
	}
}
