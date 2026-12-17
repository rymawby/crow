package display

import (
	"strings"
	"testing"
)

func TestSanitizeStyledLinePreservesSGRAndOSC8WhileStrippingOtherControls(t *testing.T) {
	sgr := "\x1b[38;2;1;2;3;48;5;4;1mtext\x1b[0m"
	link := "\x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\"
	input := sgr + " " + link + " \x1b]52;c;ZXZpbA==\x07\x1b[2J\x07evil\u202e\x00"
	got := SanitizeStyledLine(input)
	if !strings.Contains(got, sgr) {
		t.Fatalf("SGR sequence was lost: %q", got)
	}
	if !strings.Contains(got, link) {
		t.Fatalf("OSC 8 hyperlink was lost: %q", got)
	}
	for _, forbidden := range []string{"\x1b]52", "\x1b[2J", "\x07", "\u202e", "\x00"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("disallowed sequence %q survived: %q", forbidden, got)
		}
	}
	if !strings.Contains(got, "evil") {
		t.Fatalf("readable text was lost: %q", got)
	}
}
