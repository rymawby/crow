package handoff

import (
	"reflect"
	"strings"
	"testing"
)

func payloadIDs(choices []PayloadChoice) []string {
	ids := make([]string, 0, len(choices))
	for _, choice := range choices {
		ids = append(ids, choice.ID)
	}
	return ids
}

func linkLabels(choices []LinkChoice) []string {
	labels := make([]string, 0, len(choices))
	for _, choice := range choices {
		labels = append(labels, choice.Label)
	}
	return labels
}

func TestPayloadChoicesOfferTextLinkAndRenderedTextOnly(t *testing.T) {
	links := LinkChoices(LinkInput{
		SourceURL:   "https://example.com/item",
		FileURL:     "file:///tmp/notes/fixture.md",
		FileLabel:   "Source file",
		ObsidianURL: "obsidian://open?vault=Vault&file=fixture",
	})
	choices := PayloadChoices(true, links)
	if got := payloadIDs(choices); !reflect.DeepEqual(got, []string{"text", "link", "renderedText"}) {
		t.Fatalf("payload choices = %v", got)
	}
	if choices[0].Label != "Text" || choices[1].Label != "Link" || choices[2].Label != "Full rendered text" {
		t.Fatalf("payload labels = %v", linkLabelsPayload(choices))
	}
	if !strings.Contains(choices[2].Detail, "resolved embeds") {
		t.Fatalf("rendered detail = %q", choices[2].Detail)
	}
	for _, choice := range choices {
		if choice.ID == "file" || strings.EqualFold(choice.Label, "file") {
			t.Fatalf("File must not be offered without an attachment ingress: %+v", choice)
		}
	}

	if got := payloadIDs(PayloadChoices(true, nil)); !reflect.DeepEqual(got, []string{"text", "renderedText"}) {
		t.Fatalf("linkless payload choices = %v", got)
	}
	if got := payloadIDs(PayloadChoices(false, links)); !reflect.DeepEqual(got, []string{"link"}) {
		t.Fatalf("link-only payload choices = %v", got)
	}
	if got := PayloadChoices(false, nil); len(got) != 0 {
		t.Fatalf("empty source offered payloads = %+v", got)
	}
}

func linkLabelsPayload(choices []PayloadChoice) []string {
	labels := make([]string, 0, len(choices))
	for _, choice := range choices {
		labels = append(labels, choice.Label)
	}
	return labels
}

func TestLinkChoicesOnlyOfferResolvableTargetsInOrder(t *testing.T) {
	links := LinkChoices(LinkInput{
		SourceURL:   "https://example.com/item",
		FileURL:     "file:///tmp/notes/fixture.md",
		FileLabel:   "Source file",
		ObsidianURL: "obsidian://open?vault=Vault&file=fixture",
	})
	if got := linkLabels(links); !reflect.DeepEqual(got, []string{"Original source", "Source file", "Obsidian location"}) {
		t.Fatalf("link labels = %v", got)
	}
	for index, choice := range links {
		if choice.Key != string(rune('1'+index)) {
			t.Fatalf("link %d key = %q", index, choice.Key)
		}
		if strings.TrimSpace(choice.Value) == "" {
			t.Fatalf("link %d has no value: %+v", index, choice)
		}
	}
	if links[1].Detail != "/tmp/notes/fixture.md" {
		t.Fatalf("file link detail = %q", links[1].Detail)
	}

	if got := LinkChoices(LinkInput{}); len(got) != 0 {
		t.Fatalf("empty link input offered %+v", got)
	}

	board := LinkChoices(LinkInput{FileURL: "file:///tmp/board.md", FileLabel: "Owning board"})
	if len(board) != 1 || board[0].Label != "Owning board" {
		t.Fatalf("board link = %+v", board)
	}

	note := LinkChoice{ID: "note-other", Label: "Other note", Detail: "/tmp/other.md", Value: "file:///tmp/other.md"}
	withNote := LinkChoices(LinkInput{FileURL: "file:///tmp/a.md", LinkedNotes: []LinkChoice{note, {ID: "unresolved", Label: "Unresolved"}}})
	if got := linkLabels(withNote); !reflect.DeepEqual(got, []string{"Source file", "Other note"}) {
		t.Fatalf("linked-note labels = %v", got)
	}
	if withNote[1].Key != "2" {
		t.Fatalf("linked-note key = %q", withNote[1].Key)
	}
}

func TestRenderedTextStripsFrontMatterSimplifiesLinksAndExpandsResolvedEmbeds(t *testing.T) {
	markdown := "---\ntitle: Fixture\n---\n" +
		"# Heading\n" +
		"Read [the docs](https://example.com/docs) and [[Other note|other]] now.\n" +
		"![[Embedded]]\n" +
		"![[Missing]]\n" +
		"- [ ] Task\n" +
		"- [x] Done\n" +
		"* Bullet\n" +
		"**Bold** and _italic_ and `code`.\n" +
		"```\n* literal\n```\n"
	rendered := RenderedText(markdown, func(target, fragment string) (string, bool) {
		if target == "Embedded" {
			return "# Embedded title\nEmbedded body", true
		}
		return "", false
	})
	for _, want := range []string{
		"Heading",
		"the docs (https://example.com/docs)",
		"other",
		"Embedded body",
		"Missing",
		"○ Task",
		"✓ Done",
		"• Bullet",
		"Bold and italic and code.",
		"* literal",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("rendered text is missing %q:\n%s", want, rendered)
		}
	}
	for _, absent := range []string{"title: Fixture", "![[Embedded]]", "# Embedded title"} {
		if strings.Contains(rendered, absent) {
			t.Fatalf("rendered text kept %q:\n%s", absent, rendered)
		}
	}
	if strings.Count(rendered, "\n\n\n") != 0 {
		t.Fatalf("rendered text kept a blank-line run:\n%s", rendered)
	}
}

func TestRenderedTextRespectsFragmentsAndOnlyExpandsTopLevelEmbeds(t *testing.T) {
	markdown := "See ![[Target#Plan]] and ![[Nested]].\n"
	rendered := RenderedText(markdown, func(target, fragment string) (string, bool) {
		switch target {
		case "Target":
			if fragment != "Plan" {
				t.Fatalf("embed fragment = %q", fragment)
			}
			return "Plan body with ![[Inner]].", true
		case "Inner":
			return "inner body", true
		}
		return "", false
	})
	if !strings.Contains(rendered, "Plan body with Inner.") {
		t.Fatalf("fragment embed was not expanded at the top level: %q", rendered)
	}
	if strings.Contains(rendered, "inner body") {
		t.Fatalf("nested embed expanded beyond one level: %q", rendered)
	}
}

func TestPayloadSelectionProducesOnlyTheChosenText(t *testing.T) {
	if text, err := (PayloadSelection{Kind: PayloadText}).Text("# Raw", "Rendered"); err != nil || text != "# Raw" {
		t.Fatalf("text payload = %q %v", text, err)
	}
	if text, err := (PayloadSelection{Kind: PayloadRenderedText}).Text("# Raw", "Rendered"); err != nil || text != "Rendered" {
		t.Fatalf("rendered payload = %q %v", text, err)
	}
	link := &LinkChoice{Label: "Source file", Value: "file:///tmp/fixture.md"}
	if text, err := (PayloadSelection{Kind: PayloadLink, Link: link}).Text("# Raw", "Rendered"); err != nil || text != "file:///tmp/fixture.md" {
		t.Fatalf("link payload = %q %v", text, err)
	}
	if _, err := (PayloadSelection{Kind: PayloadLink}).Text("# Raw", "Rendered"); err == nil {
		t.Fatal("a link payload without a chosen link was accepted")
	}
	if _, err := (PayloadSelection{Kind: "file"}).Text("# Raw", "Rendered"); err == nil {
		t.Fatal("a File payload was accepted without an attachment ingress")
	}
}
