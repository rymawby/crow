package automation

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type ChangeKind string

const (
	ChangeRules      ChangeKind = "rules"
	ChangeScript     ChangeKind = "script"
	ChangePermission ChangeKind = "permission"
	// ChangeBinding pauses one rule whose board-column selector no longer
	// resolves to the heading it records. It is computed from the current
	// board revision and is cleared by an explicit rebind.
	ChangeBinding ChangeKind = "binding"
)

// PendingChange is one externally edited rule file or script awaiting an exact
// revision acknowledgment. Pending edits never supply executable config.
type PendingChange struct {
	Kind            ChangeKind
	Path            string
	Revision        string
	AffectedRuleIDs []string
	Valid           bool
	Message         string
}

// Acknowledgment records the exact rule text and script revisions the user has
// approved. It is durable host state.
type Acknowledgment struct {
	RulesText       string            `json:"rulesText,omitempty"`
	RulesRevision   string            `json:"rulesRevision,omitempty"`
	ScriptRevisions map[string]string `json:"scriptRevisions,omitempty"`
	// Baselined records that the host observed the current on-disk revisions
	// once. A baseline is not permission to execute scripts. Enabled is set
	// only by an explicit acknowledgment.
	Baselined bool `json:"baselined,omitempty"`
	Enabled   bool `json:"enabled,omitempty"`
}

func Baseline(rulesText string, scripts map[string]string) Acknowledgment {
	return Acknowledgment{
		RulesText:       rulesText,
		RulesRevision:   Revision(rulesText),
		ScriptRevisions: copyRevisions(scripts),
		Baselined:       true,
	}
}

// Acknowledge is the explicit user permission to execute the exact on-disk
// rules and scripts. A baseline never grants it.
func Acknowledge(rulesText string, scripts map[string]string) Acknowledgment {
	return Acknowledgment{
		RulesText:       rulesText,
		RulesRevision:   Revision(rulesText),
		ScriptRevisions: copyRevisions(scripts),
		Baselined:       true,
		Enabled:         true,
	}
}

// EnablementChanges reports the one-time permission step for a baselined
// workspace. It is separate from external-edit detection so an imported or
// pre-existing rule file cannot silently start executing.
func EnablementChanges(ack Acknowledgment, rules RuleSet) []PendingChange {
	if ack.Enabled || len(rules.Rules) == 0 {
		return nil
	}
	affected := make([]string, 0, len(rules.Rules))
	for _, rule := range rules.Rules {
		affected = append(affected, rule.ID)
	}
	return []PendingChange{{
		Kind: ChangePermission, AffectedRuleIDs: affected, Valid: true,
		Message: "Acknowledge the exact rules and scripts to enable automation in this workspace.",
	}}
}

func copyRevisions(scripts map[string]string) map[string]string {
	copied := make(map[string]string, len(scripts))
	for path, revision := range scripts {
		copied[path] = revision
	}
	return copied
}

// DetectExternalChanges compares acknowledged content with on-disk content. A
// changed rule or shared script pauses every affected rule until the user
// acknowledges the exact new revision.
func DetectExternalChanges(ack Acknowledgment, diskRulesText string, diskScripts map[string]string, acknowledgedRules *RuleSet) []PendingChange {
	var changes []PendingChange
	rulesRevision := Revision(diskRulesText)
	known := ack.RulesRevision
	if known == "" && ack.RulesText != "" {
		known = Revision(ack.RulesText)
	}
	if known != rulesRevision {
		valid := true
		message := "Automation rules changed outside Crow. Acknowledge the exact revision to activate it."
		if ack.RulesText != "" || ack.RulesRevision != "" {
			if _, err := DecodeRules(diskRulesText); err != nil {
				valid = false
				message = "Automation rules changed outside Crow but are invalid: " + errorText(err)
			}
		}
		var affected []string
		if acknowledgedRules != nil {
			for _, rule := range acknowledgedRules.Rules {
				affected = append(affected, rule.ID)
			}
		}
		changes = append(changes, PendingChange{
			Kind: ChangeRules, Revision: rulesRevision, AffectedRuleIDs: affected, Valid: valid, Message: message,
		})
	}

	paths := make([]string, 0, len(diskScripts))
	diskCanonical := make(map[string]bool, len(diskScripts))
	for path := range diskScripts {
		paths = append(paths, path)
		diskCanonical[CanonicalPath(path)] = true
	}
	sort.Strings(paths)
	for _, rawPath := range paths {
		path := CanonicalPath(rawPath)
		knownRevision := ack.ScriptRevisions[path]
		if knownRevision == "" {
			knownRevision = ack.ScriptRevisions[rawPath]
		}
		if knownRevision == diskScripts[rawPath] {
			continue
		}
		var affected []string
		if acknowledgedRules != nil {
			for _, rule := range acknowledgedRules.Rules {
				if rule.Action.Kind != ActionScript || rule.Action.Script == "" {
					continue
				}
				if CanonicalPath(rule.Action.Script) == path {
					affected = append(affected, rule.ID)
				}
			}
		}
		changes = append(changes, PendingChange{
			Kind: ChangeScript, Path: path, Revision: diskScripts[rawPath],
			AffectedRuleIDs: affected, Valid: true,
			Message: filepath.Base(path) + " changed outside Crow. Acknowledge it before affected automations launch.",
		})
	}
	var removed []string
	seenRemoved := map[string]bool{}
	for rawPath := range ack.ScriptRevisions {
		path := CanonicalPath(rawPath)
		if diskCanonical[path] || seenRemoved[path] {
			continue
		}
		seenRemoved[path] = true
		removed = append(removed, path)
	}
	sort.Strings(removed)
	for _, path := range removed {
		var affected []string
		if acknowledgedRules != nil {
			for _, rule := range acknowledgedRules.Rules {
				if rule.Action.Kind != ActionScript || rule.Action.Script == "" {
					continue
				}
				if CanonicalPath(rule.Action.Script) == path {
					affected = append(affected, rule.ID)
				}
			}
		}
		changes = append(changes, PendingChange{
			Kind: ChangeScript, Path: path, AffectedRuleIDs: affected, Valid: true,
			Message: filepath.Base(path) + " was removed outside Crow. Acknowledge it before affected automations launch.",
		})
	}
	return changes
}

// CanonicalPath resolves a path the same way for rule references and disk
// scans. A missing path still gets a stable absolute clean form; its nearest
// existing ancestor is resolved so a missing file inside a symlinked folder is
// still recognized as inside that folder.
func CanonicalPath(path string) string {
	absolute, err := filepath.Abs(path)
	if err != nil {
		absolute = path
	}
	if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
		return filepath.Clean(resolved)
	}
	current := filepath.Clean(absolute)
	var missing []string
	for {
		parent := filepath.Dir(current)
		if parent == current {
			return filepath.Clean(absolute)
		}
		missing = append(missing, filepath.Base(current))
		current = parent
		resolved, err := filepath.EvalSymlinks(current)
		if err != nil {
			continue
		}
		parts := make([]string, 0, len(missing)+1)
		parts = append(parts, resolved)
		for index := len(missing) - 1; index >= 0; index-- {
			parts = append(parts, missing[index])
		}
		return filepath.Clean(filepath.Join(parts...))
	}
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return strings.TrimSpace(err.Error())
}

// ScriptRevisionsFromFolder records exact revisions for every regular file in
// the scripts folder. The rules document itself is excluded so it has a single
// acknowledgment path.
func ScriptRevisionsFromFolder(folder string) map[string]string {
	result := map[string]string{}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return result
	}
	for _, entry := range entries {
		if entry.IsDir() || entry.Name() == "rules.yaml" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(folder, entry.Name()))
		if err != nil {
			continue
		}
		result[CanonicalPath(filepath.Join(folder, entry.Name()))] = Revision(string(data))
	}
	return result
}
