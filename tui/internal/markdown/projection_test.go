package markdown

import "testing"

func TestCRLFFrontMatterAndFencedContentProjectCorrectly(t *testing.T) {
	text := "---\r\ntitle: CRLF title\r\nstatus: work\r\n---\r\n```\r\n# Wrong heading\r\n~~~\r\n#wrong\r\n```\r\n# Real heading\r\nA **bold** [link](https://example.com/#fragment).\r\n#real"
	got := Parse(text, "fallback.md")
	if got.Title != "CRLF title" {
		t.Errorf("title = %q, want %q", got.Title, "CRLF title")
	}
	if got.Workflow != Work {
		t.Errorf("workflow = %q, want work", got.Workflow)
	}
	if got.Preview != "A bold link." {
		t.Errorf("preview = %q, want %q", got.Preview, "A bold link.")
	}
	assertStrings(t, "tags", got.Tags, []string{"real"})
}

func TestFenceLengthAndHashtagExclusions(t *testing.T) {
	text := "````\n```\n# hidden heading\n#hidden\n````\n# Real\nOrdinary text with #visible and `#inline` and \\#escaped.\n[link](https://example.test/#fragment)"
	got := Parse(text, "fallback.md")
	if got.Title != "Real" {
		t.Errorf("title = %q, want Real", got.Title)
	}
	assertStrings(t, "tags", got.Tags, []string{"visible"})
}

func TestHashtagsExcludeMultibacktickAndMultilineCodeSpans(t *testing.T) {
	text := "# Note\n`` code #hidden `` and `continued\n#still-hidden` then #shown\n[link](https://example.test/a_(b)/#fragment)"
	got := Parse(text, "note.md")
	assertStrings(t, "tags", got.Tags, []string{"shown"})
}

func TestUnknownStatusAndInvalidMetadataFallBackWithWarning(t *testing.T) {
	text := "---\ntitle: [not, a, title]\nstatus: waiting\ntags: not-an-array\nsource_url: javascript:alert(1)\n---\n# Heading\nBody"
	got := Parse(text, "fallback.md")
	if got.Title != "Heading" {
		t.Errorf("title = %q, want Heading", got.Title)
	}
	if got.Workflow != Triage {
		t.Errorf("workflow = %q, want triage", got.Workflow)
	}
	if got.SourceURL != nil {
		t.Errorf("source URL = %v, want nil", got.SourceURL)
	}
	if len(got.Warnings) < 4 {
		t.Errorf("warnings = %#v, want at least 4", got.Warnings)
	}
}

func TestComplexKeysAndCustomTagsDoNotConstructObjects(t *testing.T) {
	text := "---\n? [complex, key]\n: ignored\ntitle: !custom unsafe\ntags: [safe, !custom bad]\nunknown:\n  nested: value\n---\n# Fallback\nBody"
	got := Parse(text, "fallback.md")
	if got.Title != "Fallback" {
		t.Errorf("title = %q, want Fallback", got.Title)
	}
	if len(got.Tags) != 0 {
		t.Errorf("tags = %#v, want none", got.Tags)
	}
	if len(got.Warnings) < 3 {
		t.Errorf("warnings = %#v, want at least 3", got.Warnings)
	}
}

func TestProjectionUsesMetadataAndExcludesCodeTags(t *testing.T) {
	text := "---\ntitle: Example\nstatus: BACKLOG\ntags: [One, two]\n---\n# Ignored\nProse here.\n\n#one #three `#hidden` [link](https://a.test/#url)"
	got := Parse(text, "fallback.md")
	if got.Title != "Example" {
		t.Errorf("title = %q, want Example", got.Title)
	}
	if got.Workflow != Backlog {
		t.Errorf("workflow = %q, want backlog", got.Workflow)
	}
	assertStrings(t, "tags", got.Tags, []string{"One", "two", "three"})
	if got.Preview != "Prose here." {
		t.Errorf("preview = %q, want %q", got.Preview, "Prose here.")
	}
}

func TestMalformedMetadataFallsBackWithoutChangingInput(t *testing.T) {
	text := "---\ntitle: [broken\n---\n# Real title\nBody"
	got := Parse(text, "fallback.md")
	if got.Title != "Real title" {
		t.Errorf("title = %q, want Real title", got.Title)
	}
	if len(got.Warnings) == 0 {
		t.Error("expected a metadata warning")
	}
}

func TestEmptyFileUsesFilenameAndNoInventedContent(t *testing.T) {
	got := Parse("", "Empty note.md")
	if got.Title != "Empty note" {
		t.Errorf("title = %q, want Empty note", got.Title)
	}
	if got.Preview != "" {
		t.Errorf("preview = %q, want empty", got.Preview)
	}
	if got.Workflow != Triage {
		t.Errorf("workflow = %q, want triage", got.Workflow)
	}
}

func assertStrings(t *testing.T, name string, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s = %#v, want %#v", name, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s = %#v, want %#v", name, got, want)
		}
	}
}
