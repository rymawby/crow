// Package filters holds the portable saved-filter domain rules. It mirrors the
// macOS SavedFilter contract so a terminal workspace can persist the same
// criteria without depending on the native JSON file.
//
// Criteria groups combine with AND; values inside a group combine with OR. Tags
// can require all or any selected tags. Text matches only the projected title
// and preview, as the product specification requires.
package filters

import (
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"crow/tui/internal/markdown"
)

// DefaultParentView is the view a filter returns to when it is cleared.
const DefaultParentView = "All work"

// ErrDuplicateID rejects two saved filters that claim the same identity.
var ErrDuplicateID = errors.New("a saved filter with that ID already exists")

// Candidate is the subset of a projected card that filter criteria inspect.
type Candidate struct {
	Title     string
	Preview   string
	Project   string
	Source    string
	Tags      []string
	Status    markdown.Workflow
	Locked    bool
	Available bool
	// Filename is the fallback title when Title is empty.
	Filename string
}

// Filter is one named, reusable saved filter.
type Filter struct {
	ID             string              `json:"id"`
	Name           string              `json:"name"`
	Text           string              `json:"text"`
	Projects       []string            `json:"projects,omitempty"`
	Sources        []string            `json:"sources,omitempty"`
	Tags           []string            `json:"tags,omitempty"`
	Statuses       []markdown.Workflow `json:"statuses,omitempty"`
	RequireAllTags bool                `json:"requireAllTags,omitempty"`
	Locked         *bool               `json:"locked,omitempty"`
	Available      *bool               `json:"available,omitempty"`
	ParentView     string              `json:"parentView,omitempty"`
}

// New builds a filter with the default parent view.
func New(id, name string) Filter {
	return Filter{ID: id, Name: strings.TrimSpace(name), ParentView: DefaultParentView}
}

// Matches reports whether every populated criteria group accepts the candidate.
// Empty groups are ignored, so an empty filter matches every card.
func (f Filter) Matches(c Candidate) bool {
	title := c.Title
	if title == "" {
		title = c.Filename
	}
	if text := strings.TrimSpace(f.Text); text != "" {
		content := title + " " + c.Preview
		if !containsFold(content, text) {
			return false
		}
	}
	project := c.Project
	if project == "" {
		project = "No project"
	}
	if !matchesAny(f.Projects, project) {
		return false
	}
	source := c.Source
	if source == "" {
		source = "markdown"
	}
	if !matchesAny(f.Sources, source) {
		return false
	}
	if len(f.Statuses) > 0 {
		found := false
		for _, status := range f.Statuses {
			if status == c.Status {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if f.Locked != nil && *f.Locked != c.Locked {
		return false
	}
	if f.Available != nil && *f.Available != c.Available {
		return false
	}
	requested := normalizedTags(f.Tags)
	if len(requested) > 0 {
		actual := make(map[string]bool, len(c.Tags))
		for _, tag := range c.Tags {
			actual[strings.ToLower(strings.TrimSpace(tag))] = true
		}
		if f.RequireAllTags {
			for _, tag := range requested {
				if !actual[tag] {
					return false
				}
			}
		} else {
			found := false
			for _, tag := range requested {
				if actual[tag] {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
	}
	return true
}

// Validate checks a name and statuses before a filter is saved.
func (f Filter) Validate() error {
	if strings.TrimSpace(f.Name) == "" {
		return errors.New("a saved filter needs a name")
	}
	for _, status := range f.Statuses {
		if _, ok := markdown.ParseWorkflow(string(status)); !ok {
			return fmt.Errorf("unknown status %q", status)
		}
	}
	return nil
}

// Normalized trims group values, drops empty entries and applies the default
// parent view. It always returns independent slices.
func (f Filter) Normalized() Filter {
	normalized := f
	normalized.Name = strings.TrimSpace(f.Name)
	normalized.Text = strings.TrimSpace(f.Text)
	normalized.Projects = cleanGroups(f.Projects)
	normalized.Sources = cleanGroups(f.Sources)
	normalized.Tags = cleanGroups(f.Tags)
	normalized.Statuses = append([]markdown.Workflow(nil), f.Statuses...)
	normalized.ParentView = strings.TrimSpace(f.ParentView)
	if normalized.ParentView == "" {
		normalized.ParentView = DefaultParentView
	}
	return normalized
}

// ParentOr returns the filter's parent view or fallback when it is unset.
func (f Filter) ParentOr(fallback string) string {
	if parent := strings.TrimSpace(f.ParentView); parent != "" {
		return parent
	}
	return fallback
}

// ParseGroups splits comma-separated builder input into trimmed values.
func ParseGroups(value string) []string {
	var result []string
	for _, part := range strings.Split(value, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}

// ParseStatuses parses comma-separated workflow names and reports the first
// invalid value. Blank input selects every status.
func ParseStatuses(value string) ([]markdown.Workflow, error) {
	groups := ParseGroups(value)
	if len(groups) == 0 {
		return nil, nil
	}
	statuses := make([]markdown.Workflow, 0, len(groups))
	for _, group := range groups {
		status, ok := markdown.ParseWorkflow(group)
		if !ok {
			return nil, fmt.Errorf("unknown status %q", group)
		}
		statuses = append(statuses, status)
	}
	return statuses, nil
}

// StatusesValid reports whether every comma-separated status is recognized.
func StatusesValid(value string) bool {
	_, err := ParseStatuses(value)
	return err == nil
}

// Collection is an ordered set of saved filters. Duplicate names are valid;
// identity is the stable ID.
type Collection []Filter

// Add validates and appends a filter, assigning an ID when it has none.
func (c *Collection) Add(f Filter) (Filter, error) {
	f = f.Normalized()
	if err := f.Validate(); err != nil {
		return Filter{}, err
	}
	if f.ID == "" {
		f.ID = NewID()
	} else if _, exists := c.ByID(f.ID); exists {
		return Filter{}, ErrDuplicateID
	}
	*c = append(*c, f)
	return f, nil
}

// Update replaces every criterion of an existing filter while preserving its
// stable identity and position. It is not a rename or a new save.
func (c *Collection) Update(f Filter) (Filter, error) {
	f = f.Normalized()
	if f.ID == "" {
		return Filter{}, errors.New("a saved filter needs its identifier")
	}
	if err := f.Validate(); err != nil {
		return Filter{}, err
	}
	for index := range *c {
		if (*c)[index].ID != f.ID {
			continue
		}
		(*c)[index] = f
		return f, nil
	}
	return Filter{}, errors.New("that saved filter no longer exists")
}

// ByID returns the filter with id.
func (c Collection) ByID(id string) (Filter, bool) {
	for _, filter := range c {
		if filter.ID == id {
			return filter, true
		}
	}
	return Filter{}, false
}

// Rename changes only the name of the filter with id.
func (c *Collection) Rename(id, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("a saved filter needs a name")
	}
	for index := range *c {
		if (*c)[index].ID == id {
			(*c)[index].Name = name
			return nil
		}
	}
	return errors.New("that saved filter no longer exists")
}

// Remove deletes the filter with id and reports whether it existed.
func (c *Collection) Remove(id string) bool {
	for index := range *c {
		if (*c)[index].ID == id {
			*c = append((*c)[:index], (*c)[index+1:]...)
			return true
		}
	}
	return false
}

// ParentOf returns the parent view of id, or fallback when the filter is gone.
func (c Collection) ParentOf(id, fallback string) string {
	if filter, ok := c.ByID(id); ok {
		return filter.ParentOr(fallback)
	}
	return fallback
}

// NewID returns a stable, UUID-shaped identifier for a new saved filter.
func NewID() string {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		// crypto/rand failures are practically unrecoverable, but keep creating a
		// usable identifier rather than crashing the composer.
		copy(value[:], fmt.Sprintf("%016d", 0))
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", value[0:4], value[4:6], value[6:8], value[8:10], value[10:16])
}

func matchesAny(values []string, candidate string) bool {
	if len(values) == 0 {
		return true
	}
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), candidate) {
			return true
		}
	}
	return false
}

func containsFold(content, query string) bool {
	return strings.Contains(strings.ToLower(content), strings.ToLower(query))
}

// cleanGroups trims values, removes empty entries and drops case-insensitive
// duplicates while preserving first-seen spelling and order.
func cleanGroups(values []string) []string {
	var result []string
	seen := map[string]bool{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		key := strings.ToLower(value)
		if seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, value)
	}
	return result
}

func normalizedTags(tags []string) []string {
	var result []string
	for _, tag := range tags {
		tag = strings.ToLower(strings.TrimFunc(tag, func(r rune) bool {
			return r == '#' || unicode.IsSpace(r)
		}))
		if tag != "" {
			result = append(result, tag)
		}
	}
	return result
}
