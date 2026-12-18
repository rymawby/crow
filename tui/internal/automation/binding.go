package automation

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// BoardOutline is the current column structure of one board revision, supplied
// by a caller that parsed the Markdown. It keeps this package independent of the
// board parser.
type BoardOutline struct {
	Path      string
	Revision  string
	Available bool
	Problem   string
	Columns   []ColumnOutline
}

// ColumnOutline is one ordered level-two heading.
type ColumnOutline struct {
	ID    int
	Title string
	Cards int
}

// BindingState classifies one board-column rule selector against the board
// revision the caller supplied.
type BindingState string

const (
	// BindingCurrent means the selector still resolves to a column carrying
	// the heading name the rule records.
	BindingCurrent BindingState = "current"
	// BindingShifted means the heading moved and exactly one current column
	// carries the recorded name.
	BindingShifted BindingState = "shifted"
	// BindingAmbiguous means several current columns carry the recorded name,
	// so Crow must not choose one.
	BindingAmbiguous BindingState = "ambiguous"
	// BindingUnresolved means the recorded heading is not present at all; the
	// selector may point at another column after a structural change.
	BindingUnresolved BindingState = "unresolved"
	// BindingUnavailable means the referenced board could not be read.
	BindingUnavailable BindingState = "unavailable"
)

// Stale reports whether dispatch must pause this rule until the user rebinds.
// An unreadable board is included: the selector cannot be verified, so
// dispatching it would be a guess.
func (s BindingState) Stale() bool {
	return s == BindingShifted || s == BindingAmbiguous || s == BindingUnresolved || s == BindingUnavailable
}

// ColumnChoice is one selectable column with duplicate-heading occurrence
// labels so repeated headings stay distinct.
type ColumnChoice struct {
	ID          int
	Title       string
	Position    int
	Occurrence  int
	Occurrences int
	Cards       int
}

// Label is the explicit chooser label. Duplicate headings carry their
// occurrence so two identical names never collapse into one target.
func (c ColumnChoice) Label() string {
	label := fmt.Sprintf("column %d · %s", c.Position, c.Title)
	if c.Occurrences > 1 {
		label += fmt.Sprintf(" (%d of %d)", c.Occurrence, c.Occurrences)
	}
	return label
}

// BindingReview is one board-column rule resolved against a board revision.
// SuggestedID is -1 when Crow must not pick a column for the user.
type BindingReview struct {
	RuleID        string
	RuleName      string
	Order         int
	Enabled       bool
	Selector      string
	BoardPath     string
	ColumnID      int
	ColumnName    string
	ResolvedTitle string
	// ResolvedOccurrence and ResolvedOccurrences describe the duplicate
	// heading that currently sits on the selector: its 1-based occurrence and
	// how many headings share its trimmed name.
	ResolvedOccurrence  int
	ResolvedOccurrences int
	BoardRevision       string
	State               BindingState
	Reason              string
	Candidates          []ColumnChoice
	Columns             []ColumnChoice
	SuggestedID         int
}

// ParseBoardSelector parses a board-column selector. New bindings use the
// canonical name selector "board:<path>" (columnID -1) with a required
// columnName. Existing documents may still carry the revision line hint
// "board:<path>#<column id>", which remains a migration hint only.
func ParseBoardSelector(selector string) (string, int, bool) {
	const prefix = "board:"
	if !strings.HasPrefix(selector, prefix) {
		return "", 0, false
	}
	rest := selector[len(prefix):]
	if strings.TrimSpace(rest) == "" {
		return "", 0, false
	}
	if index := strings.LastIndex(rest, "#"); index > 0 && index < len(rest)-1 {
		suffix := rest[index+1:]
		if columnID, err := strconv.Atoi(suffix); err == nil {
			if columnID < 0 {
				return "", 0, false
			}
			path := strings.TrimSpace(rest[:index])
			if path == "" {
				return "", 0, false
			}
			return path, columnID, true
		}
		if len(suffix) > 1 && suffix[0] == '-' {
			allDigits := true
			for _, ch := range suffix[1:] {
				if ch < '0' || ch > '9' {
					allDigits = false
					break
				}
			}
			if allDigits {
				return "", 0, false
			}
		}
	}
	path := strings.TrimSpace(rest)
	if path == "" {
		return "", 0, false
	}
	return path, -1, true
}

// BoardColumnSelector renders a revision-scoped line selector used by events,
// mutations and reviewed chooser targets. It is not authoritative for rule
// identity once a rule records columnName.
func BoardColumnSelector(path string, columnID int) string {
	return "board:" + path + "#" + strconv.Itoa(columnID)
}

// BoardNameSelector renders the canonical durable board rule selector. The
// exact heading name is recorded separately as columnName.
func BoardNameSelector(path string) string {
	return "board:" + strings.TrimSpace(path)
}

// ReviewBindings resolves every board-column rule against the supplied board
// outlines. Rules that are not board selectors are ignored. Board identity is
// the board path plus the exact configured heading name; the legacy line id is
// only a hint. Duplicate headings are ambiguous targets and always pause.
func ReviewBindings(rules RuleSet, outlines map[string]BoardOutline) []BindingReview {
	var reviews []BindingReview
	for _, rule := range rules.OrderedRules() {
		path, columnID, ok := ParseBoardSelector(rule.ColumnID)
		if !ok {
			continue
		}
		review := BindingReview{
			RuleID: rule.ID, RuleName: rule.Name, Order: rule.Order, Enabled: rule.Enabled,
			Selector: rule.ColumnID, BoardPath: path, ColumnID: columnID,
			ColumnName: rule.ColumnName, SuggestedID: -1,
		}
		outline, known := outlines[CanonicalPath(path)]
		if !known {
			outline = BoardOutline{Path: path, Available: false, Problem: "the board is not available to this workspace"}
		}
		if !outline.Available {
			review.State = BindingUnavailable
			review.Reason = "the board for this rule could not be read"
			if strings.TrimSpace(outline.Problem) != "" {
				review.Reason += ": " + strings.TrimSpace(outline.Problem)
			}
			reviews = append(reviews, review)
			continue
		}
		review.BoardRevision = outline.Revision
		review.Columns = columnChoices(outline)
		if columnID >= 0 {
			for _, choice := range review.Columns {
				if choice.ID != columnID {
					continue
				}
				review.ResolvedTitle = choice.Title
				review.ResolvedOccurrence = choice.Occurrence
				review.ResolvedOccurrences = choice.Occurrences
			}
		}
		configured := strings.TrimSpace(rule.ColumnName)
		for _, choice := range review.Columns {
			if configured != "" && strings.TrimSpace(choice.Title) == configured {
				review.Candidates = append(review.Candidates, choice)
			}
		}
		switch {
		case configured == "":
			// Legacy nameless rules cannot infer identity from a line id.
			if review.ResolvedOccurrences > 1 {
				review.State = BindingAmbiguous
				review.Reason = fmt.Sprintf("column %d currently resolves to %q (%d of %d) and the rule records no heading name; duplicate headings are ambiguous, so choose the intended column explicitly",
					columnID, review.ResolvedTitle, review.ResolvedOccurrence, review.ResolvedOccurrences)
			} else if review.ResolvedTitle != "" {
				review.State = BindingUnresolved
				review.Reason = fmt.Sprintf("column %d currently resolves to %q but the rule records no heading name; choose the intended heading explicitly",
					columnID, review.ResolvedTitle)
			} else {
				review.State = BindingUnresolved
				review.Reason = fmt.Sprintf("column %d is not a heading in the current board and the rule records no heading name; choose the intended heading explicitly", columnID)
			}
		case len(review.Candidates) == 0:
			review.State = BindingUnresolved
			if review.ResolvedTitle != "" && columnID >= 0 {
				review.Reason = fmt.Sprintf("the board has no column named %q (column %d now resolves to %q); choose the intended column explicitly",
					configured, columnID, review.ResolvedTitle)
			} else {
				review.Reason = fmt.Sprintf("the board has no column named %q; choose the intended column explicitly", configured)
			}
		case len(review.Candidates) > 1:
			review.State = BindingAmbiguous
			review.Reason = fmt.Sprintf("%d columns are named %q; duplicate heading names are ambiguous automation targets; resolve the duplicate heading or choose another column",
				len(review.Candidates), configured)
		default:
			review.State = BindingCurrent
			resolved := review.Candidates[0]
			review.ResolvedTitle = resolved.Title
			review.ResolvedOccurrence = resolved.Occurrence
			review.ResolvedOccurrences = resolved.Occurrences
		}
		reviews = append(reviews, review)
	}
	return reviews
}

func columnChoices(outline BoardOutline) []ColumnChoice {
	totals := map[string]int{}
	for _, column := range outline.Columns {
		totals[strings.TrimSpace(column.Title)]++
	}
	seen := map[string]int{}
	choices := make([]ColumnChoice, 0, len(outline.Columns))
	for index, column := range outline.Columns {
		title := strings.TrimSpace(column.Title)
		seen[title]++
		choices = append(choices, ColumnChoice{
			ID: column.ID, Title: column.Title, Position: index + 1,
			Occurrence: seen[title], Occurrences: totals[title], Cards: column.Cards,
		})
	}
	return choices
}

// BindingChanges turns stale bindings into pause records so dispatch records a
// skipped run instead of matching the wrong shifted column.
func BindingChanges(reviews []BindingReview) []PendingChange {
	var changes []PendingChange
	for _, review := range reviews {
		if !review.State.Stale() {
			continue
		}
		name := strings.TrimSpace(review.RuleName)
		if name == "" {
			name = review.RuleID
		}
		reason := strings.TrimSpace(review.Reason)
		if reason == "" {
			reason = "its board column selector needs review."
		}
		if !strings.HasSuffix(reason, ".") && !strings.HasSuffix(reason, "!") && !strings.HasSuffix(reason, "?") {
			reason += "."
		}
		changes = append(changes, PendingChange{
			Kind: ChangeBinding, Path: review.BoardPath, Revision: review.BoardRevision,
			AffectedRuleIDs: []string{review.RuleID}, Valid: true,
			Message: fmt.Sprintf("Rule %q: %s Rebind the column before it can run.", name, reason),
		})
	}
	return changes
}

var (
	errRebindUnknownRule  = errors.New("the rule no longer exists in the automation rules")
	errRebindStaleRule    = errors.New("the rule selector changed after review; inspect the binding again")
	errRebindAlreadyBound = errors.New("the rule already binds that column")
	errRebindInvalid      = errors.New("a rebind needs an existing target column with a heading and occurrence")
)

// RebindColumn rewrites one rule to the canonical name binding for the chosen
// column: its board path selector, exact heading name, and removal of obsolete
// duplicate-heading fingerprint fields. It refuses when the selector changed
// since review and verifies that nothing else in the document changed.
func RebindColumn(text, ruleID, expectedSelector string, target ColumnChoice) (string, Rule, error) {
	targetTitle := strings.TrimSpace(target.Title)
	if target.ID < 0 || targetTitle == "" {
		return "", Rule{}, errRebindInvalid
	}
	path, _, ok := ParseBoardSelector(expectedSelector)
	if !ok {
		return "", Rule{}, errRebindStaleRule
	}
	before, err := DecodeRules(text)
	if err != nil {
		return "", Rule{}, err
	}
	previous, ok := before.Rule(ruleID)
	if !ok {
		return "", Rule{}, errRebindUnknownRule
	}
	if previous.ColumnID != expectedSelector {
		return "", Rule{}, errRebindStaleRule
	}
	targetSelector := BoardNameSelector(path)
	if targetSelector == expectedSelector && strings.TrimSpace(previous.ColumnName) == targetTitle &&
		previous.ColumnOccurrence == 0 && previous.ColumnOccurrences == 0 {
		return "", Rule{}, errRebindAlreadyBound
	}

	var root yaml.Node
	if err := yaml.Unmarshal([]byte(text), &root); err != nil {
		return "", Rule{}, &ConfigError{Kind: ConfigInvalid, Reason: err.Error()}
	}
	ruleNode, err := uniqueRuleNode(&root, ruleID)
	if err != nil {
		return "", Rule{}, err
	}
	columnNode, err := mappingValue(ruleNode, "column")
	if err != nil {
		return "", Rule{}, err
	}
	if columnNode.Value != expectedSelector {
		return "", Rule{}, errRebindStaleRule
	}
	columnNode.Value = targetSelector
	columnNode.Tag = "!!str"
	columnNode.Style = yaml.SingleQuotedStyle
	if err := setMappingValue(ruleNode, "columnName", targetTitle); err != nil {
		return "", Rule{}, err
	}
	removeMappingValue(ruleNode, "columnOccurrence")
	removeMappingValue(ruleNode, "columnOccurrences")

	var buffer bytes.Buffer
	encoder := yaml.NewEncoder(&buffer)
	encoder.SetIndent(2)
	if err := encoder.Encode(&root); err != nil {
		return "", Rule{}, &ConfigError{Kind: ConfigInvalid, Reason: err.Error()}
	}
	if err := encoder.Close(); err != nil {
		return "", Rule{}, &ConfigError{Kind: ConfigInvalid, Reason: err.Error()}
	}
	updated := buffer.String()
	after, err := DecodeRules(updated)
	if err != nil {
		return "", Rule{}, &ConfigError{Kind: ConfigInvalid, Reason: "the rewritten rules did not decode: " + err.Error()}
	}
	if after.Version != before.Version || len(after.Rules) != len(before.Rules) {
		return "", Rule{}, errors.New("the rebind would change the rule set; no file was written")
	}
	changed := after.Rules[0]
	seen := false
	for index := range before.Rules {
		want, got := before.Rules[index], after.Rules[index]
		if want.ID == ruleID {
			if seen {
				return "", Rule{}, errors.New("the rule id is duplicated; no file was written")
			}
			seen = true
			want.ColumnID = targetSelector
			want.ColumnName = targetTitle
			want.ColumnOccurrence = 0
			want.ColumnOccurrences = 0
			changed = got
		}
		if !reflect.DeepEqual(got, want) {
			return "", Rule{}, errors.New("the rebind would change another rule; no file was written")
		}
	}
	if !seen {
		return "", Rule{}, errRebindUnknownRule
	}
	return updated, changed, nil
}

func uniqueRuleNode(root *yaml.Node, ruleID string) (*yaml.Node, error) {
	if root == nil || len(root.Content) == 0 {
		return nil, &ConfigError{Kind: ConfigInvalid, Reason: "the root must be a mapping with a version and rules."}
	}
	rules, err := mappingValue(root.Content[0], "rules")
	if err != nil || rules.Kind != yaml.SequenceNode {
		return nil, &ConfigError{Kind: ConfigInvalid, Reason: "rules must be a list."}
	}
	var found *yaml.Node
	for _, item := range rules.Content {
		idNode, err := mappingValue(item, "id")
		if err != nil || idNode.Value != ruleID {
			continue
		}
		if found != nil {
			return nil, &ConfigError{Kind: ConfigInvalid, Reason: "rule " + ruleID + " is duplicated."}
		}
		found = item
	}
	if found == nil {
		return nil, errRebindUnknownRule
	}
	return found, nil
}

func mappingValue(mapping *yaml.Node, key string) (*yaml.Node, error) {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil, errors.New("expected a mapping")
	}
	for index := 0; index+1 < len(mapping.Content); index += 2 {
		if mapping.Content[index].Value == key {
			return mapping.Content[index+1], nil
		}
	}
	return nil, errors.New("missing " + key)
}

func setMappingValue(mapping *yaml.Node, key, value string) error {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return errors.New("expected a mapping")
	}
	for index := 0; index+1 < len(mapping.Content); index += 2 {
		if mapping.Content[index].Value != key {
			continue
		}
		mapping.Content[index+1].Value = value
		return nil
	}
	keyNode := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}
	valueNode := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
	// Insert the recorded heading right after the selector so related keys
	// stay together.
	insertAt := len(mapping.Content)
	for index := 0; index+1 < len(mapping.Content); index += 2 {
		if mapping.Content[index].Value == "column" {
			insertAt = index + 2
			break
		}
	}
	content := make([]*yaml.Node, 0, len(mapping.Content)+2)
	content = append(content, mapping.Content[:insertAt]...)
	content = append(content, keyNode, valueNode)
	content = append(content, mapping.Content[insertAt:]...)
	mapping.Content = content
	return nil
}
