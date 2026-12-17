package automation

import (
	"encoding/json"
	"strings"
)

// Event is a committed card change. Card content and linked Markdown are data;
// values can bind action inputs but never become executable syntax.
type Event struct {
	Kind        EventKind
	CardKey     string
	ColumnID    string
	ColumnName  string
	Title       string
	Origin      string
	Tags        []string
	LinkPlugin  string
	LinkType    string
	FrontMatter map[string]string
	// SourcePath is the owning Markdown file for board card events. CardText is
	// the task line together with its indented details. Both are data used by
	// safe actions (such as the front matter update action); they never alter
	// script invocation syntax.
	SourcePath string
	CardText   string
	// PreviousColumnID is the destination board column selector from the
	// revision before a committed local in-app move shifted its heading line.
	// Occurrence fields describe the destination column in the current board
	// so stale bindings are only carried across a trusted local move when the
	// heading identity still matches.
	PreviousColumnID  string
	ColumnOccurrence  int
	ColumnOccurrences int
}

// Value resolves one deterministic binding field.
func (e Event) Value(field string) (string, bool) {
	key := strings.ToLower(field)
	switch key {
	case "title", "card.title":
		return e.Title, e.Title != ""
	case "origin", "card.origin":
		return e.Origin, e.Origin != ""
	case "tags", "card.tags":
		if len(e.Tags) == 0 {
			return "", false
		}
		return strings.Join(e.Tags, ","), true
	case "linkage.plugin", "link.plugin":
		return e.LinkPlugin, e.LinkPlugin != ""
	case "linkage.type", "link.type":
		return e.LinkType, e.LinkType != ""
	case "column", "column.name":
		return e.ColumnName, e.ColumnName != ""
	default:
		if strings.HasPrefix(key, "frontmatter.") {
			value, ok := e.FrontMatter[field[len("frontmatter."):]]
			return value, ok && strings.TrimSpace(value) != ""
		}
		value, ok := e.FrontMatter[field]
		return value, ok && strings.TrimSpace(value) != ""
	}
}

// EventMatchesColumn reports whether a rule selector resolves to this event's
// column. The normal path compares exact stable identities. During a committed
// local board move, the destination heading line can shift; the selector from
// the reviewed pre-move revision is accepted only when the recorded heading
// name and duplicate-heading fingerprint agree with the current column.
func EventMatchesColumn(event Event, rule Rule) bool {
	if rule.ColumnID == event.ColumnID {
		return true
	}
	if event.PreviousColumnID == "" || rule.ColumnID != event.PreviousColumnID {
		return false
	}
	configured := strings.TrimSpace(rule.ColumnName)
	if configured != "" && configured != strings.TrimSpace(event.ColumnName) {
		return false
	}
	if configured == "" && event.ColumnOccurrences == 0 {
		return false
	}
	if event.ColumnOccurrences > 0 {
		hasFingerprint := rule.ColumnOccurrence > 0 || rule.ColumnOccurrences > 0
		if hasFingerprint {
			return rule.ColumnOccurrence == event.ColumnOccurrence && rule.ColumnOccurrences == event.ColumnOccurrences
		}
		if event.ColumnOccurrences > 1 {
			return false
		}
	}
	return true
}

// Matches evaluates every declared condition with AND semantics.
func (e Event) Matches(rule Rule) bool {
	for _, match := range rule.Matches {
		value, _ := e.Value(match.Field)
		value = strings.TrimSpace(value)
		switch match.Op {
		case MatchPresent:
			if value == "" {
				return false
			}
		case MatchEquals:
			expected := strings.TrimSpace(match.Value)
			if expected == "" || !strings.EqualFold(value, expected) {
				return false
			}
		case MatchContains:
			if match.Value == "" || !strings.Contains(strings.ToLower(value), strings.ToLower(match.Value)) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (e Event) MissingRequiredInputs(rule Rule) []string {
	var missing []string
	for _, field := range rule.RequiredInputs {
		value, _ := e.Value(field)
		if strings.TrimSpace(value) == "" {
			missing = append(missing, field)
		}
	}
	return missing
}

// JSON renders the versioned event payload sent to scripts on standard input.
func (e Event) JSON() []byte {
	data, err := json.Marshal(EventJSON(e))
	if err != nil {
		return nil
	}
	return data
}

func EventJSON(e Event) map[string]any {
	payload := map[string]any{
		"kind":        string(e.Kind),
		"card":        e.CardKey,
		"column":      map[string]any{"id": e.ColumnID, "name": e.ColumnName},
		"title":       e.Title,
		"tags":        append([]string(nil), e.Tags...),
		"frontMatter": cloneStrings(e.FrontMatter),
	}
	if e.Origin != "" {
		payload["origin"] = e.Origin
	}
	if e.LinkPlugin != "" {
		payload["linkage"] = map[string]any{"plugin": e.LinkPlugin, "type": e.LinkType}
	}
	return payload
}

// ObservedEventID derives a stable id for one committed change. The host passes
// the source revision that produced the observation; repeated notifications for
// the same change then collapse through Ledger.ClaimEvent.
func ObservedEventID(event Event, sourceRevision string) string {
	parts := []string{string(event.Kind), event.CardKey, event.ColumnID, event.Title, sourceRevision}
	return Revision(strings.Join(parts, "\x00"))
}

func cloneStrings(values map[string]string) map[string]string {
	if values == nil {
		return map[string]string{}
	}
	copied := make(map[string]string, len(values))
	for key, value := range values {
		copied[key] = value
	}
	return copied
}
