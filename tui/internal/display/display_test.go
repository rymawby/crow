package display

import (
	"strings"
	"testing"
)

func TestSanitizeStripsTerminalEscapesAndControlCharacters(t *testing.T) {
	got := Sanitize("\x1b[31mred\x1b[0m\x07\tline\nnext\x1b]8;;https://evil\x07link")
	for _, forbidden := range []string{"\x1b", "\x07", "\x1b]"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("sanitized output still contains %q: %q", forbidden, got)
		}
	}
	if !strings.Contains(got, "red") || !strings.Contains(got, "line") || !strings.Contains(got, "next") || !strings.Contains(got, "link") {
		t.Errorf("sanitized output lost content: %q", got)
	}
	if strings.Count(got, "\n") != 1 {
		t.Errorf("expected one newline, got %q", got)
	}
}

func TestSanitizeStripsBidiControls(t *testing.T) {
	got := Sanitize("safe\u202eevil\u2066text")
	if strings.ContainsAny(got, "\u202e\u2066") {
		t.Errorf("bidi controls survived: %q", got)
	}
}

func TestSanitizeLineNeverEmitsNewlines(t *testing.T) {
	got := SanitizeLine("a\nb\tc")
	if strings.ContainsAny(got, "\n\t") {
		t.Errorf("line still contains control whitespace: %q", got)
	}
}
