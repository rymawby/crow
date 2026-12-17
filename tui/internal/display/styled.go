package display

import (
	"strings"
	"unicode/utf8"
)

// SanitizeStyledLine removes terminal control sequences and dangerous control
// characters from one terminal-rendered line while preserving SGR styling and
// OSC 8 hyperlinks produced by Crow's virtual terminal emulator. It is for
// trusted emulator cell snapshots, not arbitrary Markdown; use Sanitize or
// SanitizeLine for user content.
func SanitizeStyledLine(value string) string {
	var out strings.Builder
	for i := 0; i < len(value); {
		if value[i] == 0x1b {
			next := i + 1
			if next >= len(value) {
				i++
				continue
			}
			switch value[next] {
			case '[':
				end := next + 1
				for end < len(value) && (value[end] < 0x40 || value[end] > 0x7e) {
					end++
				}
				if end >= len(value) {
					i = len(value)
					continue
				}
				if value[end] == 'm' {
					valid := true
					for j := next + 1; j < end; j++ {
						if value[j] < 0x20 || value[j] > 0x3f {
							valid = false
							break
						}
					}
					if valid {
						out.WriteString(value[i : end+1])
					}
				}
				i = end + 1
				continue
			case ']':
				end := -1
				termLen := 0
				for j := next + 1; j < len(value); j++ {
					if value[j] == 0x07 {
						end = j
						termLen = 1
						break
					}
					if value[j] == 0x1b && j+1 < len(value) && value[j+1] == '\\' {
						end = j
						termLen = 2
						break
					}
				}
				if end < 0 {
					i = len(value)
					continue
				}
				payload := value[next+1 : end]
				if strings.HasPrefix(payload, "8;") && validOSC8Payload(payload) {
					out.WriteString(value[i : end+termLen])
				}
				i = end + termLen
				continue
			case 'P', '_', '^', 'X':
				j := next + 1
				for j < len(value) {
					if value[j] == 0x07 {
						j++
						break
					}
					if value[j] == 0x1b && j+1 < len(value) && value[j+1] == '\\' {
						j += 2
						break
					}
					j++
				}
				i = j
				continue
			default:
				i += 2
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(value[i:])
		if r == utf8.RuneError && size == 1 {
			out.WriteByte(' ')
			i++
			continue
		}
		switch {
		case r == '\n' || r == '\r':
			out.WriteByte(' ')
		case r == '\t':
			out.WriteString("    ")
		case r < 0x20 || (r >= 0x7f && r <= 0x9f) || isBidiControl(r):
			out.WriteByte(' ')
		default:
			out.WriteString(value[i : i+size])
		}
		i += size
	}
	return out.String()
}

func validOSC8Payload(payload string) bool {
	parts := strings.SplitN(payload, ";", 3)
	if len(parts) != 3 {
		return false
	}
	for _, r := range payload {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || isBidiControl(r) {
			return false
		}
	}
	return true
}
