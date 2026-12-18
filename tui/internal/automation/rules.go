// Package automation owns the portable column-automation contract: versioned
// rule configuration, deterministic matching, acknowledged external changes,
// idempotent event dispatch, script/T3 action boundaries and tracked run
// lifecycle. It performs no implicit launches; every external action goes
// through an injected executor or launcher.
package automation

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

type EventKind string

const (
	EventAdded   EventKind = "added"
	EventEdited  EventKind = "edited"
	EventRemoved EventKind = "removed"
)

type Scope string

const (
	ScopeInbox     Scope = "inbox"
	ScopeWorkspace Scope = "workspace"
	ScopeBoard     Scope = "board"
)

type MatchOperator string

const (
	MatchPresent  MatchOperator = "present"
	MatchEquals   MatchOperator = "equals"
	MatchContains MatchOperator = "contains"
)

type Match struct {
	Field string        `json:"field"`
	Op    MatchOperator `json:"op"`
	Value string        `json:"value,omitempty"`
}

type ActionKind string

const (
	ActionScript      ActionKind = "script"
	ActionT3          ActionKind = "t3"
	ActionFrontmatter ActionKind = "frontmatter"
)

type Completion string

const (
	CompletionManual    Completion = "manual"
	CompletionT3Tracked Completion = "t3Tracked"
)

// Action names the data bindings for one rule action. Card content is data:
// it chooses a configured project, model, provider or prompt, never shell
// syntax.
type Action struct {
	Kind            ActionKind
	Script          string
	Interpreter     string
	ProjectInput    string
	ProjectFallback string
	ModelInput      string
	Model           string
	ProviderInput   string
	Provider        string
	PromptInput     string
	PromptTemplate  string
	// Frontmatter action configuration. Property is the scalar top-level front
	// matter key; Value is the string scalar to set.
	Property string
	Value    string
}

type Rule struct {
	ID         string
	Name       string
	Scope      Scope
	ColumnID   string
	ColumnName string
	// ColumnOccurrence and ColumnOccurrences are the duplicate-heading
	// fingerprint recorded beside the selector: the 1-based position of the
	// bound column among headings with the same trimmed name, and how many
	// such headings existed at bind time. A zero pair means an older rule
	// document that predates the fingerprint.
	ColumnOccurrence  int
	ColumnOccurrences int
	Event             EventKind
	Enabled           bool
	Order             int
	Matches           []Match
	RequiredInputs    []string
	Action            Action
	Completion        Completion
}

type RuleSet struct {
	Version int
	Rules   []Rule
}

// OrderedRules preserves configured order and file order for equal order
// values.
func (r RuleSet) OrderedRules() []Rule {
	ordered := append([]Rule(nil), r.Rules...)
	for index := 1; index < len(ordered); index++ {
		for position := index; position > 0 && ordered[position].Order < ordered[position-1].Order; position-- {
			ordered[position], ordered[position-1] = ordered[position-1], ordered[position]
		}
	}
	return ordered
}

func (r RuleSet) Rule(id string) (Rule, bool) {
	for _, rule := range r.Rules {
		if rule.ID == id {
			return rule, true
		}
	}
	return Rule{}, false
}

type ConfigErrorKind string

const (
	ConfigUnsupportedVersion ConfigErrorKind = "unsupported-version"
	ConfigInvalid            ConfigErrorKind = "invalid"
)

type ConfigError struct {
	Kind    ConfigErrorKind
	Version int
	Reason  string
}

func (e *ConfigError) Error() string {
	switch e.Kind {
	case ConfigUnsupportedVersion:
		return fmt.Sprintf("Automation rules use unsupported version %d.", e.Version)
	default:
		return "Automation rules are invalid: " + e.Reason
	}
}

type ruleDocument struct {
	Version int                `yaml:"version"`
	Rules   []ruleDocumentRule `yaml:"rules"`
}

type ruleDocumentRule struct {
	ID                string          `yaml:"id"`
	Name              string          `yaml:"name"`
	Column            string          `yaml:"column"`
	ColumnName        string          `yaml:"columnName"`
	ColumnOccurrence  int             `yaml:"columnOccurrence"`
	ColumnOccurrences int             `yaml:"columnOccurrences"`
	Event             string          `yaml:"event"`
	Scope             string          `yaml:"scope"`
	Enabled           *bool           `yaml:"enabled"`
	Order             *int            `yaml:"order"`
	Matches           []matchDocument `yaml:"match"`
	Required          []string        `yaml:"required"`
	Action            actionDocument  `yaml:"action"`
	Completion        string          `yaml:"completion"`
}

type matchDocument struct {
	Field string `yaml:"field"`
	Op    string `yaml:"op"`
	Value any    `yaml:"value"`
}

type actionDocument struct {
	Type            string  `yaml:"type"`
	Kind            string  `yaml:"kind"`
	Script          string  `yaml:"script"`
	Interpreter     string  `yaml:"interpreter"`
	ProjectInput    string  `yaml:"projectInput"`
	ProjectFallback string  `yaml:"projectFallback"`
	ModelInput      string  `yaml:"modelInput"`
	Model           string  `yaml:"model"`
	ProviderInput   string  `yaml:"providerInput"`
	Provider        string  `yaml:"provider"`
	PromptInput     string  `yaml:"promptInput"`
	PromptTemplate  string  `yaml:"promptTemplate"`
	Property        string  `yaml:"property"`
	Value           *string `yaml:"value"`
}

// DecodeRules parses the versioned YAML rule document. Complex mapping keys are
// rejected before YAML decoding, matching the native safety behavior.
func DecodeRules(text string) (RuleSet, error) {
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(text), &root); err != nil {
		return RuleSet{}, &ConfigError{Kind: ConfigInvalid, Reason: err.Error()}
	}
	if len(root.Content) == 0 {
		return RuleSet{}, &ConfigError{Kind: ConfigInvalid, Reason: "the root must be a mapping with a version and rules."}
	}
	if hasNonScalarKey(root.Content[0]) {
		return RuleSet{}, &ConfigError{Kind: ConfigInvalid, Reason: "the root must use string keys."}
	}
	var document ruleDocument
	if err := yaml.Unmarshal([]byte(text), &document); err != nil {
		return RuleSet{}, &ConfigError{Kind: ConfigInvalid, Reason: err.Error()}
	}
	if document.Version != 1 {
		return RuleSet{}, &ConfigError{Kind: ConfigUnsupportedVersion, Version: document.Version}
	}
	if document.Rules == nil {
		return RuleSet{}, &ConfigError{Kind: ConfigInvalid, Reason: "rules must be a list."}
	}
	rules := make([]Rule, 0, len(document.Rules))
	for index, raw := range document.Rules {
		if strings.TrimSpace(raw.ID) == "" || strings.TrimSpace(raw.Column) == "" {
			return RuleSet{}, &ConfigError{Kind: ConfigInvalid, Reason: fmt.Sprintf("Rule %d needs id and column.", index+1)}
		}
		if _, columnID, board := ParseBoardSelector(raw.Column); board && columnID < 0 && strings.TrimSpace(raw.ColumnName) == "" {
			return RuleSet{}, &ConfigError{Kind: ConfigInvalid, Reason: fmt.Sprintf("Rule %s needs columnName for a board column.", raw.ID)}
		}
		event := EventAdded
		if raw.Event != "" {
			value := EventKind(strings.ToLower(raw.Event))
			switch value {
			case EventAdded, EventEdited, EventRemoved:
				event = value
			default:
				return RuleSet{}, &ConfigError{Kind: ConfigInvalid, Reason: fmt.Sprintf("Rule %s has an unknown event.", raw.ID)}
			}
		}
		scope := ScopeWorkspace
		switch strings.ToLower(raw.Scope) {
		case "inbox":
			scope = ScopeInbox
		case "board":
			scope = ScopeBoard
		case "workspace":
			scope = ScopeWorkspace
		case "":
			if raw.Column == "inbox" {
				scope = ScopeInbox
			}
		default:
			return RuleSet{}, &ConfigError{Kind: ConfigInvalid, Reason: fmt.Sprintf("Rule %s has an unknown scope.", raw.ID)}
		}
		var matches []Match
		for _, entry := range raw.Matches {
			if strings.TrimSpace(entry.Field) == "" {
				return RuleSet{}, &ConfigError{Kind: ConfigInvalid, Reason: fmt.Sprintf("Rule %s has a match without a field.", raw.ID)}
			}
			op := MatchPresent
			if entry.Op != "" {
				op = MatchOperator(strings.ToLower(entry.Op))
				switch op {
				case MatchPresent, MatchEquals, MatchContains:
				default:
					return RuleSet{}, &ConfigError{Kind: ConfigInvalid, Reason: fmt.Sprintf("Rule %s has an unknown match operator.", raw.ID)}
				}
			}
			value := ""
			if entry.Value != nil {
				value = fmt.Sprint(entry.Value)
			}
			matches = append(matches, Match{Field: entry.Field, Op: op, Value: value})
		}
		actionType := raw.Action.Type
		if actionType == "" {
			actionType = raw.Action.Kind
		}
		if actionType == "" {
			actionType = "script"
		}
		kind := ActionKind(strings.ToLower(actionType))
		if kind != ActionScript && kind != ActionT3 && kind != ActionFrontmatter {
			return RuleSet{}, &ConfigError{Kind: ConfigInvalid, Reason: fmt.Sprintf("Rule %s has an unknown action type.", raw.ID)}
		}
		actionValue := ""
		if raw.Action.Value != nil {
			actionValue = *raw.Action.Value
		}
		action := Action{
			Kind: kind, Script: raw.Action.Script, Interpreter: raw.Action.Interpreter,
			ProjectInput: raw.Action.ProjectInput, ProjectFallback: raw.Action.ProjectFallback,
			ModelInput: raw.Action.ModelInput, Model: raw.Action.Model,
			ProviderInput: raw.Action.ProviderInput, Provider: raw.Action.Provider,
			PromptInput: raw.Action.PromptInput, PromptTemplate: raw.Action.PromptTemplate,
			Property: raw.Action.Property, Value: actionValue,
		}
		if kind == ActionScript && strings.TrimSpace(action.Script) == "" {
			return RuleSet{}, &ConfigError{Kind: ConfigInvalid, Reason: fmt.Sprintf("Rule %s needs a script.", raw.ID)}
		}
		if kind == ActionFrontmatter {
			if strings.TrimSpace(action.Property) == "" {
				return RuleSet{}, &ConfigError{Kind: ConfigInvalid, Reason: fmt.Sprintf("Rule %s needs a property.", raw.ID)}
			}
			if raw.Action.Value == nil {
				return RuleSet{}, &ConfigError{Kind: ConfigInvalid, Reason: fmt.Sprintf("Rule %s needs a value.", raw.ID)}
			}
		}
		completion := CompletionManual
		if kind == ActionT3 {
			completion = CompletionT3Tracked
		}
		if raw.Completion != "" {
			switch strings.ToLower(raw.Completion) {
			case "manual":
				completion = CompletionManual
			case "t3tracked":
				completion = CompletionT3Tracked
			default:
				return RuleSet{}, &ConfigError{Kind: ConfigInvalid, Reason: fmt.Sprintf("Rule %s has an unknown completion behavior.", raw.ID)}
			}
		}
		enabled := true
		if raw.Enabled != nil {
			enabled = *raw.Enabled
		}
		order := index
		if raw.Order != nil {
			order = *raw.Order
		}
		name := raw.Name
		if name == "" {
			name = raw.ID
		}
		rules = append(rules, Rule{
			ID: raw.ID, Name: name, Scope: scope, ColumnID: raw.Column, ColumnName: raw.ColumnName,
			ColumnOccurrence: raw.ColumnOccurrence, ColumnOccurrences: raw.ColumnOccurrences,
			Event: event, Enabled: enabled, Order: order, Matches: matches,
			RequiredInputs: raw.Required, Action: action, Completion: completion,
		})
	}
	return RuleSet{Version: document.Version, Rules: rules}, nil
}

func hasNonScalarKey(node *yaml.Node) bool {
	if node == nil {
		return false
	}
	switch node.Kind {
	case yaml.DocumentNode:
		for _, child := range node.Content {
			if hasNonScalarKey(child) {
				return true
			}
		}
	case yaml.MappingNode:
		for index := 0; index+1 < len(node.Content); index += 2 {
			if node.Content[index].Kind != yaml.ScalarNode {
				return true
			}
			if hasNonScalarKey(node.Content[index+1]) {
				return true
			}
		}
	case yaml.SequenceNode:
		for _, child := range node.Content {
			if hasNonScalarKey(child) {
				return true
			}
		}
	}
	return false
}

// Revision is the SHA-256 of the exact rule or script text.
func Revision(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func newID() string {
	var buffer [16]byte
	if _, err := rand.Read(buffer[:]); err != nil {
		panic("automation: cannot read random identity: " + err.Error())
	}
	return hex.EncodeToString(buffer[:])
}
