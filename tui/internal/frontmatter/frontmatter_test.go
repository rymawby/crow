package frontmatter

import (
	"strings"
	"testing"
)

func TestSetScalarCreatesFrontMatterAndPreservesBody(t *testing.T) {
	original := "# Note\r\n\r\nBody text\r\n"
	updated, changed, err := SetScalar(original, "project", "Crow")
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("creating front matter reported no change")
	}
	want := "---\r\nproject: Crow\r\n---\r\n# Note\r\n\r\nBody text\r\n"
	if updated != want {
		t.Fatalf("updated = %q, want %q", updated, want)
	}
}

func TestSetScalarReplacesExistingPropertyWithoutDuplicates(t *testing.T) {
	original := "---\ntitle: Keep me\nproject: Old\ntags: [one, two]\n---\n# Body\n"
	updated, changed, err := SetScalar(original, "project", "Crow")
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("replacement reported no change")
	}
	if strings.Count(updated, "project:") != 1 || !strings.Contains(updated, "project: Crow") {
		t.Fatalf("updated = %q", updated)
	}
	if !strings.Contains(updated, "title: Keep me") || !strings.Contains(updated, "tags: [one, two]") || !strings.HasSuffix(updated, "---\n# Body\n") {
		t.Fatalf("unrelated content changed: %q", updated)
	}
}

func TestSetScalarIdempotentWhenValueMatches(t *testing.T) {
	original := "---\nproject: Crow\n---\nBody\n"
	updated, changed, err := SetScalar(original, "project", "Crow")
	if err != nil {
		t.Fatal(err)
	}
	if changed || updated != original {
		t.Fatalf("matching value changed file: changed=%v updated=%q", changed, updated)
	}
}

func TestSetScalarPreservesCommentsAndCRLFOnReplacement(t *testing.T) {
	original := "---\r\n# keep comment\r\ntitle: Keep\r\nproject: Old\r\ncustom:\r\n  nested: yes\r\n---\r\nBody\r\n"
	updated, changed, err := SetScalar(original, "project", "Crow")
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("replacement reported no change")
	}
	want := "---\r\n# keep comment\r\ntitle: Keep\r\nproject: Crow\r\ncustom:\r\n  nested: yes\r\n---\r\nBody\r\n"
	if updated != want {
		t.Fatalf("updated = %q, want %q", updated, want)
	}
}

func TestSetScalarAppendsToExistingFrontMatter(t *testing.T) {
	original := "---\ntitle: Keep\n---\nBody\n"
	updated, changed, err := SetScalar(original, "project", "Crow")
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	want := "---\ntitle: Keep\nproject: Crow\n---\nBody\n"
	if updated != want {
		t.Fatalf("updated = %q, want %q", updated, want)
	}
}

func TestSetScalarHandlesEmptyFrontMatterAndQuotesSpecialValues(t *testing.T) {
	updated, changed, err := SetScalar("---\n---\nBody\n", "project", "true")
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if !strings.Contains(updated, `project: "true"`) && !strings.Contains(updated, "project: 'true'") {
		t.Fatalf("boolean-looking scalar was not quoted: %q", updated)
	}
	if _, _, err := SetScalar("---\ntitle: Note\n---\nBody\n", "project", "A: B"); err != nil {
		t.Fatal(err)
	}
	updated, _, err = SetScalar("---\ntitle: Note\n---\nBody\n", "project", "A: B")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(updated); err != nil {
		t.Fatalf("quoted scalar produced invalid YAML: %v\n%s", err, updated)
	}
}

func TestSetScalarRejectsMalformedAndUnsupportedFrontMatter(t *testing.T) {
	cases := map[string]string{
		"unclosed":       "---\nproject: Old\nBody\n",
		"malformed yaml": "---\nproject: [\n---\nBody\n",
		"non mapping":    "---\n- one\n- two\n---\nBody\n",
		"non-scalar key": "---\n? [a, b]\n: value\n---\nBody\n",
		"duplicate key":  "---\nproject: One\nproject: Two\n---\nBody\n",
		"complex target": "---\nproject:\n  nested: One\n---\nBody\n",
	}
	for name, original := range cases {
		t.Run(name, func(t *testing.T) {
			updated, changed, err := SetScalar(original, "project", "Crow")
			if err == nil {
				t.Fatalf("expected error, got changed=%v updated=%q", changed, updated)
			}
			if changed || updated != original {
				t.Fatalf("failed update returned modified text: changed=%v updated=%q", changed, updated)
			}
		})
	}
}
