package agentboard

import "strings"

// IntakeKind is a classification supplied by the caller, not inferred from text.
type IntakeKind uint8

const (
	IntakeOther IntakeKind = iota
	IntakeSpecification
	IntakeImplementation
)

// IntakeRouteRequest describes a reviewed, ordered snapshot of board headings.
// ExplicitIndex, when non-nil, identifies a user-selected zero-based occurrence;
// ExplicitHeading, if also supplied, must match it. Otherwise ExplicitHeading
// must uniquely match a heading. Both take precedence over automatic routing.
// ContextHeadings are caller-supplied headings supported by clear board context
// and intent, not arbitrary candidates; they are considered only if no known
// heading matches the classified work. Other work is never inferred.
type IntakeRouteRequest struct {
	Columns         []string
	Kind            IntakeKind
	ExplicitHeading string
	ExplicitIndex   *int
	ContextHeadings []string
}

// SelectIntakeColumn returns an index into the supplied snapshot only when a
// destination is unambiguous. False means the caller must ask the user; no
// column is created. Matching ignores surrounding whitespace and case. This
// pure helper does not inspect a board or authorize a write: callers must
// re-read and validate the exact occurrence and revision before committing.
func SelectIntakeColumn(r IntakeRouteRequest) (int, bool) {
	norm := func(s string) string { return strings.ToLower(strings.TrimSpace(s)) }
	explicit := norm(r.ExplicitHeading)
	if r.ExplicitIndex != nil {
		i := *r.ExplicitIndex
		if i < 0 || i >= len(r.Columns) || norm(r.Columns[i]) == "" || (explicit != "" && norm(r.Columns[i]) != explicit) {
			return 0, false
		}
		return i, true
	}
	match := func(names map[string]bool) (int, int) {
		index, count := 0, 0
		for i, heading := range r.Columns {
			if names[norm(heading)] && norm(heading) != "" {
				index, count = i, count+1
			}
		}
		return index, count
	}
	if explicit != "" {
		i, count := match(map[string]bool{explicit: true})
		return i, count == 1
	}
	var ranked []string
	switch r.Kind {
	case IntakeSpecification:
		ranked = []string{"spec", "specs", "specification", "specifications"}
	case IntakeImplementation:
		ranked = []string{"do", "in progress", "doing", "work"}
	default:
		return 0, false
	}
	// A deterministic preference chooses among distinct recognized names;
	// multiple occurrences of the preferred name remain ambiguous.
	for _, heading := range ranked {
		if i, count := match(map[string]bool{heading: true}); count != 0 {
			return i, count == 1
		}
	}
	context := make(map[string]bool, len(r.ContextHeadings))
	for _, heading := range r.ContextHeadings {
		context[norm(heading)] = true
	}
	i, count := match(context)
	return i, count == 1
}
