package agentboard

import "testing"

func TestSelectIntakeColumn(t *testing.T) {
	index := func(i int) *int { return &i }
	tests := []struct {
		name    string
		request IntakeRouteRequest
		want    int
		ok      bool
	}{
		{"spec", IntakeRouteRequest{Columns: []string{"Backlog", "Spec", "Do"}, Kind: IntakeSpecification}, 1, true},
		{"implementation", IntakeRouteRequest{Columns: []string{"Backlog", "In progress"}, Kind: IntakeImplementation}, 1, true},
		{"explicit overrides", IntakeRouteRequest{Columns: []string{"Spec", "Done"}, Kind: IntakeSpecification, ExplicitHeading: " done "}, 1, true},
		{"missing explicit does not fallback", IntakeRouteRequest{Columns: []string{"Spec"}, Kind: IntakeSpecification, ExplicitHeading: "Missing"}, 0, false},
		{"duplicate explicit", IntakeRouteRequest{Columns: []string{"Spec", "spec"}, ExplicitHeading: "Spec"}, 0, false},
		{"duplicate automatic", IntakeRouteRequest{Columns: []string{"Spec", "spec"}, Kind: IntakeSpecification}, 0, false},
		{"exact occurrence", IntakeRouteRequest{Columns: []string{"Spec", "spec"}, ExplicitHeading: "Spec", ExplicitIndex: index(1)}, 1, true},
		{"mismatched occurrence", IntakeRouteRequest{Columns: []string{"Spec", "Do"}, ExplicitHeading: "Spec", ExplicitIndex: index(1)}, 0, false},
		{"out of bounds", IntakeRouteRequest{Columns: []string{"Spec"}, ExplicitIndex: index(2)}, 0, false},
		{"context fallback", IntakeRouteRequest{Columns: []string{"Ideas", "Queued"}, Kind: IntakeSpecification, ContextHeadings: []string{"Queued"}}, 1, true},
		{"context ambiguous", IntakeRouteRequest{Columns: []string{"Ideas", "Queued"}, Kind: IntakeSpecification, ContextHeadings: []string{"Ideas", "Queued"}}, 0, false},
		{"clear heading before context", IntakeRouteRequest{Columns: []string{"Spec", "Queued"}, Kind: IntakeSpecification, ContextHeadings: []string{"Queued"}}, 0, true},
		{"best clear heading", IntakeRouteRequest{Columns: []string{"In progress", "Do"}, Kind: IntakeImplementation}, 1, true},
		{"best spec heading", IntakeRouteRequest{Columns: []string{"Specifications", "Spec"}, Kind: IntakeSpecification}, 1, true},
		{"other does not infer", IntakeRouteRequest{Columns: []string{"Do"}, Kind: IntakeOther, ContextHeadings: []string{"Do"}}, 0, false},
		{"no guess", IntakeRouteRequest{Columns: []string{"Backlog", "Done"}, Kind: IntakeImplementation}, 0, false},
		{"empty", IntakeRouteRequest{Kind: IntakeSpecification}, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := SelectIntakeColumn(tt.request)
			if ok != tt.ok || (ok && got != tt.want) {
				t.Fatalf("got (%d, %v), want (%d, %v)", got, ok, tt.want, tt.ok)
			}
		})
	}
}
