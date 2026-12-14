package workspace

import "testing"

func TestUpdateStandaloneViewKeepsIdentityBoardAndOrder(t *testing.T) {
	w := New()
	first := w.AddStandaloneView(StandaloneView{BoardPath: "/tmp/one.md", Name: "First", Text: "one"})
	second := w.AddStandaloneView(StandaloneView{BoardPath: "/tmp/two.md", Name: "Second", Text: "two"})
	ok := w.UpdateStandaloneView(StandaloneView{
		ID:        first.ID,
		BoardPath: "/tmp/elsewhere.md",
		Name:      "First edited",
		Text:      "changed",
	})
	if !ok {
		t.Fatal("UpdateStandaloneView reported a missing view")
	}
	stored, found := w.StandaloneView(first.ID)
	if !found || stored.Name != "First edited" || stored.Text != "changed" {
		t.Fatalf("stored view = %#v", stored)
	}
	if stored.BoardPath != "/tmp/one.md" {
		t.Fatalf("board path = %q, want the existing board preserved", stored.BoardPath)
	}
	if len(w.StandaloneViews) != 2 || w.StandaloneViews[0].ID != first.ID || w.StandaloneViews[1].ID != second.ID {
		t.Fatalf("view order/identity changed: %#v", w.StandaloneViews)
	}
	if other, _ := w.StandaloneView(second.ID); other.Name != "Second" || other.Text != "two" {
		t.Fatalf("the other view changed: %#v", other)
	}
}

func TestUpdateStandaloneViewRejectsUnknownIdentityAndBlankName(t *testing.T) {
	w := New()
	view := w.AddStandaloneView(StandaloneView{BoardPath: "/tmp/one.md", Name: "First", Text: "one"})
	if w.UpdateStandaloneView(StandaloneView{ID: "missing", Name: "Missing"}) {
		t.Fatal("an unknown identity must be rejected")
	}
	if w.UpdateStandaloneView(StandaloneView{ID: view.ID, Name: "   ", Text: "changed"}) {
		t.Fatal("a blank name must be rejected")
	}
	stored, _ := w.StandaloneView(view.ID)
	if stored.Name != "First" || stored.Text != "one" {
		t.Fatalf("a rejected update changed the view: %#v", stored)
	}
}
