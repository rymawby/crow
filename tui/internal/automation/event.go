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
