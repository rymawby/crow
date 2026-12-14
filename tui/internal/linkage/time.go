package linkage

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"
)

// Foundation's JSONEncoder uses seconds since 2001-01-01 by default. Crow's
// terminal workspace writes RFC 3339, so decoding accepts both shapes.
const appleEpochOffset = 978307200

func (t Time) MarshalJSON() ([]byte, error) {
	if t.Time.IsZero() {
		return []byte("null"), nil
	}
	return json.Marshal(t.UTC().Format(time.RFC3339Nano))
}

func (t *Time) UnmarshalJSON(data []byte) error {
	trimmed := string(data)
	if trimmed == "null" || trimmed == `""` {
		t.Time = time.Time{}
		return nil
	}
	if len(trimmed) > 0 && trimmed[0] == '"' {
		var text string
		if err := json.Unmarshal(data, &text); err != nil {
			return err
		}
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05Z0700"} {
			if parsed, err := time.Parse(layout, text); err == nil {
				t.Time = parsed
				return nil
			}
		}
		return fmt.Errorf("linkage: unsupported date %q", text)
	}
	seconds, err := strconv.ParseFloat(trimmed, 64)
	if err != nil {
		return fmt.Errorf("linkage: unsupported date %q", trimmed)
	}
	t.Time = time.Unix(int64(seconds)+appleEpochOffset, 0).UTC()
	return nil
}

// DisplayString renders a preserved Linkage hotkey using the same modifier
// bits and key names as the macOS app.
func (h Hotkey) DisplayString() string {
	var parts []string
	if h.ModifierFlagsRaw&(1<<18) != 0 {
		parts = append(parts, "⌃")
	}
	if h.ModifierFlagsRaw&(1<<19) != 0 {
		parts = append(parts, "⌥")
	}
	if h.ModifierFlagsRaw&(1<<17) != 0 {
		parts = append(parts, "⇧")
	}
	if h.ModifierFlagsRaw&(1<<20) != 0 {
		parts = append(parts, "⌘")
	}
	parts = append(parts, keyName(h.KeyCode))
	return joinStrings(parts)
}

func keyName(code uint16) string {
	switch code {
	case 0x08:
		return "C"
	case 0x25:
		return "L"
	default:
		return fmt.Sprintf("Key %d", code)
	}
}

func joinStrings(values []string) string {
	out := ""
	for _, value := range values {
		out += value
	}
	return out
}
