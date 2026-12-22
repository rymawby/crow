// Package orchestration owns role/model configuration, harness adapter
// boundaries, recoverable run records and guarded local Git merge operations
// for Crow board orchestration. It keeps all writes revision- or
// state-checked and never shells out through a string command.
package orchestration

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"crow/tui/internal/frontmatter"
	"crow/tui/internal/safeio"

	"gopkg.in/yaml.v3"
)

type Role string

const (
	RoleOrchestrator Role = "orchestrator"
	RoleImplementer  Role = "implementer"
	RoleVerifier     Role = "verifier"
)

var allRoles = []Role{RoleOrchestrator, RoleImplementer, RoleVerifier}

func AllRoles() []Role { return append([]Role(nil), allRoles...) }

func ParseRole(raw string) (Role, error) {
	role := Role(strings.ToLower(strings.TrimSpace(raw)))
	for _, allowed := range allRoles {
		if role == allowed {
			return role, nil
		}
	}
	return "", fmt.Errorf("unknown role %q; choose orchestrator, implementer or verifier", raw)
}

const (
	SourceRunOverride = "run-override"
	SourceCard        = "card"
	SourceConfig      = "config"
	SourceDefault     = "default"
)

// Identity is one exact harness/provider/model route. An empty field is never
// defaulted at use time: configuration validation rejects incomplete routes.
type Identity struct {
	Harness  string `json:"harness"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

var supportedHarnesses = map[string]bool{
	"codex":    true,
	"opencode": true,
	"pi":       true,
	"claude":   true,
}

func validateToken(label, value string) error {
	if value == "" {
		return fmt.Errorf("%s is required", label)
	}
	if strings.TrimSpace(value) != value {
		return fmt.Errorf("%s %q must not have surrounding whitespace", label, value)
	}
	if len(value) > 256 {
		return fmt.Errorf("%s is too long", label)
	}
	for _, r := range value {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return fmt.Errorf("%s %q must be a single token without whitespace or control characters", label, value)
		}
	}
	return nil
}

func (identity Identity) Validate() error {
	if strings.TrimSpace(identity.Harness) == "" {
		return errors.New("harness is required")
	}
	if !supportedHarnesses[identity.Harness] {
		return fmt.Errorf("unsupported harness %q; supported harnesses are codex, opencode, pi and claude", identity.Harness)
	}
	if err := validateToken("provider", identity.Provider); err != nil {
		return err
	}
	if err := validateToken("model", identity.Model); err != nil {
		return err
	}
	return nil
}

func DefaultRoles() map[Role]Identity {
	return map[Role]Identity{
		RoleOrchestrator: {Harness: "codex", Provider: "openai-codex", Model: "gpt-6.1-terra"},
		RoleVerifier:     {Harness: "codex", Provider: "openai-codex", Model: "gpt-6.1-terra"},
		RoleImplementer:  {Harness: "opencode", Provider: "opencode-go", Model: "deepseek-v4.1-flash"},
	}
}

// DefaultRolesPath resolves roles.json beside the terminal workspace,
// overridable with CROW_ROLES_PATH like keybindings.json and project-folders.json.
func DefaultRolesPath(workspacePath string, getenv func(string) string) string {
	if getenv != nil {
		if value := strings.TrimSpace(getenv("CROW_ROLES_PATH")); value != "" {
			return value
		}
	}
	return filepath.Join(filepath.Dir(workspacePath), "roles.json")
}

type RoleRequest struct {
	NotePath      string
	ConfigPath    string
	WorkspacePath string
	Getenv        func(string) string
	Overrides     map[Role]Identity
}

type ResolvedRole struct {
	Role Role `json:"role"`
	Identity
	Source string `json:"source"`
}

type RoleResolution struct {
	ConfigPath   string                `json:"configPath"`
	ConfigLoaded bool                  `json:"configLoaded"`
	NotePath     string                `json:"notePath,omitempty"`
	Roles        map[Role]ResolvedRole `json:"roles"`
}

// ResolveRoles resolves each role with precedence run override > card
// frontmatter > roles.json > shipped default. Any present but invalid value
// fails the whole resolution rather than substituting another model.
func ResolveRoles(request RoleRequest) (RoleResolution, error) {
	result := RoleResolution{Roles: map[Role]ResolvedRole{}}
	configPath := strings.TrimSpace(request.ConfigPath)
	explicitConfig := configPath != ""
	if configPath == "" && strings.TrimSpace(request.WorkspacePath) != "" {
		envPath := ""
		if request.Getenv != nil {
			envPath = strings.TrimSpace(request.Getenv("CROW_ROLES_PATH"))
		}
		explicitConfig = envPath != ""
		configPath = DefaultRolesPath(request.WorkspacePath, request.Getenv)
	}
	result.ConfigPath = configPath

	identities := map[Role]Identity{}
	sources := map[Role]string{}
	for role, identity := range DefaultRoles() {
		identities[role] = identity
		sources[role] = SourceDefault
	}
	if configPath != "" {
		configured, loaded, err := loadRoleConfig(configPath, explicitConfig)
		if err != nil {
			return RoleResolution{}, err
		}
		result.ConfigLoaded = loaded
		for role, identity := range configured {
			identities[role] = identity
			sources[role] = SourceConfig
		}
	}
	if strings.TrimSpace(request.NotePath) != "" {
		notePath, err := filepath.Abs(strings.TrimSpace(request.NotePath))
		if err != nil {
			return RoleResolution{}, err
		}
		notePath = filepath.Clean(notePath)
		result.NotePath = notePath
		cardRoles, err := cardRoleIdentities(notePath)
		if err != nil {
			return RoleResolution{}, err
		}
		for role, identity := range cardRoles {
			identities[role] = identity
			sources[role] = SourceCard
		}
	}
	if len(request.Overrides) > 0 {
		keys := make([]Role, 0, len(request.Overrides))
		for role := range request.Overrides {
			keys = append(keys, role)
		}
		sort.Slice(keys, func(i, j int) bool { return normalizedRoleKey(keys[i]) < normalizedRoleKey(keys[j]) })
		for _, raw := range keys {
			role, err := ParseRole(string(raw))
			if err != nil {
				return RoleResolution{}, fmt.Errorf("run override: %w", err)
			}
			identity := request.Overrides[raw]
			if err := identity.Validate(); err != nil {
				return RoleResolution{}, fmt.Errorf("run override for %s: %w", role, err)
			}
			identities[role] = identity
			sources[role] = SourceRunOverride
		}
	}
	for _, role := range allRoles {
		identity := identities[role]
		if err := identity.Validate(); err != nil {
			return RoleResolution{}, fmt.Errorf("resolved %s role: %w", role, err)
		}
		result.Roles[role] = ResolvedRole{Role: role, Identity: identity, Source: sources[role]}
	}
	return result, nil
}

func normalizedRoleKey(role Role) string { return strings.ToLower(strings.TrimSpace(string(role))) }

func loadRoleConfig(path string, explicit bool) (map[Role]Identity, bool, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		if explicit {
			return nil, false, fmt.Errorf("roles configuration not found: %s", path)
		}
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("roles configuration could not be read: %w", err)
	}
	if info.IsDir() {
		return nil, false, fmt.Errorf("roles configuration path is a directory: %s", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false, fmt.Errorf("roles configuration could not be read: %w", err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, false, fmt.Errorf("roles configuration is empty: %s", path)
	}
	value, err := decodeJSONStrict(data)
	if err != nil {
		return nil, false, fmt.Errorf("roles configuration %s: %w", path, err)
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, false, fmt.Errorf("roles configuration %s must be a JSON object", path)
	}
	for key := range object {
		if key != "version" && key != "roles" {
			return nil, false, fmt.Errorf("roles configuration has unknown key %q", key)
		}
	}
	versionValue, ok := object["version"]
	if !ok {
		return nil, false, fmt.Errorf("roles configuration requires version 1")
	}
	version, ok := versionValue.(json.Number)
	if !ok {
		return nil, false, fmt.Errorf("roles configuration version must be the number 1")
	}
	parsedVersion, err := strconv.Atoi(version.String())
	if err != nil || parsedVersion != 1 {
		return nil, false, fmt.Errorf("unsupported roles configuration version %s; expected 1", version.String())
	}
	configured := map[Role]Identity{}
	rawRoles, present := object["roles"]
	if !present {
		return configured, true, nil
	}
	rolesObject, ok := rawRoles.(map[string]any)
	if !ok {
		return nil, false, errors.New("roles configuration roles must be an object")
	}
	for rawRole, rawIdentity := range rolesObject {
		role, err := ParseRole(rawRole)
		if err != nil {
			return nil, false, fmt.Errorf("roles configuration: %w", err)
		}
		if normalizedRoleKey(Role(rawRole)) != string(role) {
			return nil, false, fmt.Errorf("roles configuration role %q must be lowercase %s", rawRole, role)
		}
		identity, err := decodeConfigIdentity(rawIdentity)
		if err != nil {
			return nil, false, fmt.Errorf("roles configuration %s: %w", role, err)
		}
		configured[role] = identity
	}
	return configured, true, nil
}

func decodeConfigIdentity(raw any) (Identity, error) {
	object, ok := raw.(map[string]any)
	if !ok {
		return Identity{}, errors.New("identity must be an object with harness, provider and model")
	}
	for key := range object {
		if key != "harness" && key != "provider" && key != "model" {
			return Identity{}, fmt.Errorf("identity has unknown key %q", key)
		}
	}
	fields := map[string]string{}
	for _, key := range []string{"harness", "provider", "model"} {
		value, present := object[key]
		if !present {
			return Identity{}, fmt.Errorf("identity is missing %s", key)
		}
		text, ok := value.(string)
		if !ok {
			return Identity{}, fmt.Errorf("identity %s must be a string", key)
		}
		fields[key] = text
	}
	identity := Identity{Harness: fields["harness"], Provider: fields["provider"], Model: fields["model"]}
	if identity.Harness == "" {
		return Identity{}, errors.New("identity harness is required")
	}
	if identity.Provider == "" {
		return Identity{}, errors.New("identity provider is required")
	}
	if identity.Model == "" {
		return Identity{}, errors.New("identity model is required")
	}
	if err := identity.Validate(); err != nil {
		return Identity{}, err
	}
	return identity, nil
}

// decodeJSONStrict rejects duplicate object keys and trailing values so a
// configuration typo cannot be silently overwritten by a duplicate.
func decodeJSONStrict(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	value, err := decodeJSONValue(decoder)
	if err != nil {
		return nil, fmt.Errorf("not valid JSON: %w", err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("contains trailing data after the JSON value")
	}
	return value, nil
}

func decodeJSONValue(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	delim, isDelim := token.(json.Delim)
	if !isDelim {
		return token, nil
	}
	switch delim {
	case '{':
		object := map[string]any{}
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			key, ok := keyToken.(string)
			if !ok {
				return nil, errors.New("object key must be a string")
			}
			if _, exists := object[key]; exists {
				return nil, fmt.Errorf("duplicate JSON key %q", key)
			}
			value, err := decodeJSONValue(decoder)
			if err != nil {
				return nil, err
			}
			object[key] = value
		}
		if _, err := decoder.Token(); err != nil {
			return nil, err
		}
		return object, nil
	case '[':
		var array []any
		for decoder.More() {
			value, err := decodeJSONValue(decoder)
			if err != nil {
				return nil, err
			}
			array = append(array, value)
		}
		if _, err := decoder.Token(); err != nil {
			return nil, err
		}
		return array, nil
	default:
		return nil, fmt.Errorf("unexpected JSON delimiter %q", delim)
	}
}

func cardRoleIdentities(notePath string) (map[Role]Identity, error) {
	snapshot, err := safeio.Read(notePath)
	if err != nil {
		return nil, fmt.Errorf("card note could not be read for role configuration: %w", err)
	}
	text := snapshot.Text
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	if strings.HasPrefix(normalized, "---\n") || normalized == "---" {
		rawFront, _, has := frontmatter.Split(text)
		_ = rawFront
		if !has {
			return nil, errors.New("card note front matter is not closed; resolve the malformed front matter before resolving roles")
		}
	}
	document, err := frontmatter.Parse(text)
	if err != nil {
		return nil, fmt.Errorf("card note front matter is invalid: %w", err)
	}
	seen := map[string]bool{}
	found := map[Role]Identity{}
	for _, field := range document.Fields {
		if !isRoleField(field.Key) {
			continue
		}
		if seen[field.Key] {
			return nil, fmt.Errorf("card note front matter defines %s more than once; resolve the duplicate role key", field.Key)
		}
		seen[field.Key] = true
		role := Role(field.Key)
		identity, err := decodeRoleNode(field.Key, field.Node)
		if err != nil {
			return nil, err
		}
		found[role] = identity
	}
	return found, nil
}

func isRoleField(key string) bool {
	switch key {
	case string(RoleOrchestrator), string(RoleImplementer), string(RoleVerifier):
		return true
	}
	return false
}

func roleKey(key string) (Role, bool) {
	if !isRoleField(key) {
		return "", false
	}
	return Role(key), true
}

func decodeRoleNode(field string, node *yaml.Node) (Identity, error) {
	if node == nil || node.Kind != yaml.MappingNode {
		return Identity{}, fmt.Errorf("card note role %q must be a mapping with harness, provider and model", field)
	}
	values := map[string]string{}
	seen := map[string]bool{}
	for index := 0; index+1 < len(node.Content); index += 2 {
		keyNode, valueNode := node.Content[index], node.Content[index+1]
		if keyNode.Kind != yaml.ScalarNode || keyNode.Tag != "!!str" {
			return Identity{}, fmt.Errorf("card note role %q contains a non-string key", field)
		}
		key := keyNode.Value
		if key != "harness" && key != "provider" && key != "model" {
			return Identity{}, fmt.Errorf("card note role %q has unknown key %q", field, key)
		}
		if seen[key] {
			return Identity{}, fmt.Errorf("card note role %q defines %s more than once", field, key)
		}
		seen[key] = true
		if valueNode.Kind != yaml.ScalarNode || valueNode.Tag != "!!str" || valueNode.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
			return Identity{}, fmt.Errorf("card note role %q field %s must be a single-line string", field, key)
		}
		values[key] = valueNode.Value
	}
	for _, key := range []string{"harness", "provider", "model"} {
		value, ok := values[key]
		if !ok || value == "" {
			return Identity{}, fmt.Errorf("card note role %q is incomplete: %s is required; remove the key or complete it instead of relying on a default", field, key)
		}
	}
	identity := Identity{Harness: values["harness"], Provider: values["provider"], Model: values["model"]}
	if err := identity.Validate(); err != nil {
		return Identity{}, fmt.Errorf("card note role %q is invalid: %w", field, err)
	}
	return identity, nil
}
