package automation

import (
	"bytes"
	"errors"
	"reflect"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

var (
	// ErrRuleEditUnknown means the reviewed rule is no longer in the document.
	ErrRuleEditUnknown = errors.New("the rule no longer exists in the automation rules")
	// ErrRuleEditNoChange means the requested edit would not change anything.
	ErrRuleEditNoChange = errors.New("the rule already has that setting")
	// ErrRuleEditBoundary means a reorder would move past the first or last rule.
	ErrRuleEditBoundary = errors.New("the rule is already at the edge of its order")
	// ErrRuleEditDuplicate means the document repeats a rule identity.
	ErrRuleEditDuplicate = errors.New("the rule id is duplicated; no file was written")
)

// SetRuleEnabled writes only the targeted rule's enabled flag through the YAML
// node tree so comments, unknown fields and every other rule stay untouched.
// It never acknowledges, dispatches or executes anything.
func SetRuleEnabled(text, ruleID string, enabled bool) (string, Rule, error) {
	before, err := DecodeRules(text)
	if err != nil {
		return "", Rule{}, err
	}
	previous, ok := before.Rule(ruleID)
	if !ok {
		return "", Rule{}, ErrRuleEditUnknown
	}
	if previous.Enabled == enabled {
		return "", Rule{}, ErrRuleEditNoChange
	}
	root, err := decodeRulesNode(text)
	if err != nil {
		return "", Rule{}, err
	}
	ruleNode, err := uniqueRuleNode(&root, ruleID)
	if err != nil {
		return "", Rule{}, err
	}
	setMappingBool(ruleNode, "enabled", enabled)
	updated, after, err := encodeAndDecodeRules(&root)
	if err != nil {
		return "", Rule{}, err
	}
	expected := append([]Rule(nil), before.Rules...)
	for index := range expected {
		if expected[index].ID == ruleID {
			expected[index].Enabled = enabled
		}
	}
	if err := requireSameRulesExcept(before.Rules, after.Rules, expected); err != nil {
		return "", Rule{}, err
	}
	changed, _ := after.Rule(ruleID)
	return updated, changed, nil
}

// AssignRuleColumn rewrites one rule's column identity, configured heading name
// and scope. For board columns it writes the canonical name binding
// "board:<path>" plus the exact columnName and clears obsolete occurrence
// fingerprint fields. Only that rule node changes; comments and unrelated
// rules remain. Workspace and Inbox identities are stable.
func AssignRuleColumn(text, ruleID, columnID, columnName string, scope Scope, occurrence, occurrences int) (string, Rule, error) {
	columnID = strings.TrimSpace(columnID)
	columnName = strings.TrimSpace(columnName)
	if columnID == "" || columnName == "" {
		return "", Rule{}, errors.New("a column assignment needs an identity and a name")
	}
	scope = Scope(strings.ToLower(strings.TrimSpace(string(scope))))
	switch scope {
	case ScopeInbox, ScopeWorkspace:
		occurrence, occurrences = 0, 0
	case ScopeBoard:
		path, _, ok := ParseBoardSelector(columnID)
		if !ok {
			return "", Rule{}, errors.New("a board column assignment needs a board selector")
		}
		columnID = BoardNameSelector(path)
		// Duplicate headings remain ambiguous by name; no fingerprint is kept.
		occurrence, occurrences = 0, 0
	default:
		return "", Rule{}, errors.New("a column assignment needs a known scope")
	}
	before, err := DecodeRules(text)
	if err != nil {
		return "", Rule{}, err
	}
	previous, ok := before.Rule(ruleID)
	if !ok {
		return "", Rule{}, ErrRuleEditUnknown
	}
	if previous.ColumnID == columnID && previous.ColumnName == columnName && previous.Scope == scope &&
		previous.ColumnOccurrence == occurrence && previous.ColumnOccurrences == occurrences {
		return "", Rule{}, ErrRuleEditNoChange
	}
	root, err := decodeRulesNode(text)
	if err != nil {
		return "", Rule{}, err
	}
	ruleNode, err := uniqueRuleNode(&root, ruleID)
	if err != nil {
		return "", Rule{}, err
	}
	if err := setMappingValue(ruleNode, "column", columnID); err != nil {
		return "", Rule{}, err
	}
	if scope == ScopeBoard {
		if columnNode, err := mappingValue(ruleNode, "column"); err == nil {
			columnNode.Tag = "!!str"
			columnNode.Style = yaml.SingleQuotedStyle
		}
	}
	if err := setMappingValue(ruleNode, "scope", string(scope)); err != nil {
		return "", Rule{}, err
	}
	if err := setMappingValue(ruleNode, "columnName", columnName); err != nil {
		return "", Rule{}, err
	}
	removeMappingValue(ruleNode, "columnOccurrence")
	removeMappingValue(ruleNode, "columnOccurrences")
	updated, after, err := encodeAndDecodeRules(&root)
	if err != nil {
		return "", Rule{}, err
	}
	expected := append([]Rule(nil), before.Rules...)
	for index := range expected {
		if expected[index].ID == ruleID {
			expected[index].ColumnID = columnID
			expected[index].ColumnName = columnName
			expected[index].Scope = scope
			expected[index].ColumnOccurrence = occurrence
			expected[index].ColumnOccurrences = occurrences
		}
	}
	if err := requireSameRulesExcept(before.Rules, after.Rules, expected); err != nil {
		return "", Rule{}, err
	}
	changed, _ := after.Rule(ruleID)
	return updated, changed, nil
}

// MoveRule moves one rule by one position in effective order. It reorders the
// YAML sequence nodes so file order follows the review order. Rules that
// already carry an explicit order value have it updated to their new position;
// rules that rely on the default file position are left untouched. Comments
// and every other rule field are preserved.
func MoveRule(text, ruleID string, offset int) (string, Rule, error) {
	if offset != 1 && offset != -1 {
		return "", Rule{}, errors.New("a rule move needs a single position step")
	}
	before, err := DecodeRules(text)
	if err != nil {
		return "", Rule{}, err
	}
	ordered := before.OrderedRules()
	index := -1
	for position, rule := range ordered {
		if rule.ID == ruleID {
			index = position
			break
		}
	}
	if index < 0 {
		return "", Rule{}, ErrRuleEditUnknown
	}
	target := index + offset
	if target < 0 || target >= len(ordered) {
		return "", Rule{}, ErrRuleEditBoundary
	}
	desired := append([]Rule(nil), ordered...)
	desired[index], desired[target] = desired[target], desired[index]

	root, err := decodeRulesNode(text)
	if err != nil {
		return "", Rule{}, err
	}
	rulesNode, err := rulesSequenceNode(&root)
	if err != nil {
		return "", Rule{}, err
	}
	nodes := map[string]*yaml.Node{}
	for _, item := range rulesNode.Content {
		idNode, idErr := mappingValue(item, "id")
		if idErr != nil || strings.TrimSpace(idNode.Value) == "" {
			return "", Rule{}, &ConfigError{Kind: ConfigInvalid, Reason: "every rule needs an id before reordering."}
		}
		if _, seen := nodes[idNode.Value]; seen {
			return "", Rule{}, ErrRuleEditDuplicate
		}
		nodes[idNode.Value] = item
	}
	if len(nodes) != len(ordered) {
		return "", Rule{}, ErrRuleEditDuplicate
	}
	reordered := make([]*yaml.Node, 0, len(desired))
	for _, rule := range desired {
		node, ok := nodes[rule.ID]
		if !ok {
			return "", Rule{}, ErrRuleEditUnknown
		}
		reordered = append(reordered, node)
	}
	rulesNode.Content = reordered
	for position, rule := range desired {
		node := nodes[rule.ID]
		orderNode, orderErr := mappingValue(node, "order")
		if orderErr != nil {
			continue
		}
		if canonicalOrderValue(orderNode.Value) == position {
			continue
		}
		setMappingInt(node, "order", position)
	}
	updated, after, err := encodeAndDecodeRules(&root)
	if err != nil {
		return "", Rule{}, err
	}
	if after.Version != before.Version || len(after.Rules) != len(before.Rules) {
		return "", Rule{}, errors.New("the reorder would change the rule set; no file was written")
	}
	afterOrdered := after.OrderedRules()
	for position, rule := range desired {
		if afterOrdered[position].ID != rule.ID {
			return "", Rule{}, errors.New("the reorder did not produce the reviewed order; no file was written")
		}
	}
	beforeByID := map[string]Rule{}
	for _, rule := range before.Rules {
		beforeByID[rule.ID] = rule
	}
	for _, rule := range after.Rules {
		expected, ok := beforeByID[rule.ID]
		if !ok {
			return "", Rule{}, errors.New("the reorder would change another rule; no file was written")
		}
		expected.Order, rule.Order = 0, 0
		if !reflect.DeepEqual(rule, expected) {
			return "", Rule{}, errors.New("the reorder would change another rule; no file was written")
		}
	}
	changed, _ := after.Rule(ruleID)
	return updated, changed, nil
}

func decodeRulesNode(text string) (yaml.Node, error) {
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(text), &root); err != nil {
		return root, &ConfigError{Kind: ConfigInvalid, Reason: err.Error()}
	}
	if len(root.Content) == 0 {
		return root, &ConfigError{Kind: ConfigInvalid, Reason: "the root must be a mapping with a version and rules."}
	}
	return root, nil
}

func rulesSequenceNode(root *yaml.Node) (*yaml.Node, error) {
	if root == nil || len(root.Content) == 0 {
		return nil, &ConfigError{Kind: ConfigInvalid, Reason: "the root must be a mapping with a version and rules."}
	}
	rules, err := mappingValue(root.Content[0], "rules")
	if err != nil || rules.Kind != yaml.SequenceNode {
		return nil, &ConfigError{Kind: ConfigInvalid, Reason: "rules must be a list."}
	}
	return rules, nil
}

func encodeAndDecodeRules(root *yaml.Node) (string, RuleSet, error) {
	var buffer bytes.Buffer
	encoder := yaml.NewEncoder(&buffer)
	encoder.SetIndent(2)
	if err := encoder.Encode(root); err != nil {
		return "", RuleSet{}, &ConfigError{Kind: ConfigInvalid, Reason: err.Error()}
	}
	if err := encoder.Close(); err != nil {
		return "", RuleSet{}, &ConfigError{Kind: ConfigInvalid, Reason: err.Error()}
	}
	updated := buffer.String()
	after, err := DecodeRules(updated)
	if err != nil {
		return "", RuleSet{}, &ConfigError{Kind: ConfigInvalid, Reason: "the rewritten rules did not decode: " + err.Error()}
	}
	return updated, after, nil
}

func requireSameRulesExcept(before, after, expected []Rule) error {
	if len(after) != len(expected) || len(before) != len(after) {
		return errors.New("the edit would change the rule set; no file was written")
	}
	for index := range expected {
		if before[index].ID != after[index].ID || !reflect.DeepEqual(after[index], expected[index]) {
			return errors.New("the edit would change another rule; no file was written")
		}
	}
	return nil
}

func setMappingBool(mapping *yaml.Node, key string, value bool) {
	text := strconv.FormatBool(value)
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return
	}
	for index := 0; index+1 < len(mapping.Content); index += 2 {
		if mapping.Content[index].Value == key {
			mapping.Content[index+1].Kind = yaml.ScalarNode
			mapping.Content[index+1].Tag = "!!bool"
			mapping.Content[index+1].Value = text
			return
		}
	}
	mapping.Content = append(mapping.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: text},
	)
}

func canonicalOrderValue(value string) int {
	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return -1
	}
	return parsed
}

func removeMappingValue(mapping *yaml.Node, key string) {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return
	}
	for index := 0; index+1 < len(mapping.Content); index += 2 {
		if mapping.Content[index].Value != key {
			continue
		}
		mapping.Content = append(mapping.Content[:index], mapping.Content[index+2:]...)
		return
	}
}

func setMappingInt(mapping *yaml.Node, key string, value int) {
	text := strconv.Itoa(value)
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return
	}
	for index := 0; index+1 < len(mapping.Content); index += 2 {
		if mapping.Content[index].Value == key {
			mapping.Content[index+1].Kind = yaml.ScalarNode
			mapping.Content[index+1].Tag = "!!int"
			mapping.Content[index+1].Value = text
			return
		}
	}
	mapping.Content = append(mapping.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: text},
	)
}
