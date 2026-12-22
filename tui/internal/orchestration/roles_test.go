package orchestration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crow/tui/internal/frontmatter"
)

func writeRoleFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRoleResolutionPrecedenceAndProvenance(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config", "roles.json")
	writeRoleFixture(t, configPath, `{
  "version": 1,
  "roles": {
    "orchestrator": {"harness": "codex", "provider": "openai-codex", "model": "configured-orchestrator"},
    "verifier": {"harness": "codex", "provider": "openai-codex", "model": "configured-verifier"}
  }
}`)
	notePath := filepath.Join(dir, "Plan.md")
	writeRoleFixture(t, notePath, "---\r\ntitle: Plan\r\ncustom: kept\r\nimplementer:\r\n  harness: opencode\r\n  provider: opencode-go\r\n  model: card-implementer\r\n---\r\n# Plan\r\n")

	resolution, err := ResolveRoles(RoleRequest{
		NotePath: notePath, ConfigPath: configPath,
		Overrides: map[Role]Identity{
			RoleVerifier: {Harness: "codex", Provider: "openai-codex", Model: "run-verifier"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resolution.ConfigPath != configPath || !resolution.ConfigLoaded || resolution.NotePath != notePath {
		t.Fatalf("resolution metadata = %+v", resolution)
	}
	want := map[Role]ResolvedRole{
		RoleOrchestrator: {Role: RoleOrchestrator, Identity: Identity{Harness: "codex", Provider: "openai-codex", Model: "configured-orchestrator"}, Source: SourceConfig},
		RoleImplementer:  {Role: RoleImplementer, Identity: Identity{Harness: "opencode", Provider: "opencode-go", Model: "card-implementer"}, Source: SourceCard},
		RoleVerifier:     {Role: RoleVerifier, Identity: Identity{Harness: "codex", Provider: "openai-codex", Model: "run-verifier"}, Source: SourceRunOverride},
	}
	for role, expected := range want {
		got, ok := resolution.Roles[role]
		if !ok {
			t.Fatalf("missing role %s: %+v", role, resolution.Roles)
		}
		if got.Identity != expected.Identity || got.Source != expected.Source {
			t.Errorf("role %s = %+v, want %+v", role, got, expected)
		}
	}
}

func TestRoleResolutionShippedDefaultsAndDefaultConfigPath(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	env := func(key string) string {
		if key == "CROW_ROLES_PATH" {
			return filepath.Join(dir, "custom-roles.json")
		}
		return ""
	}
	if got := DefaultRolesPath(workspacePath, env); got != filepath.Join(dir, "custom-roles.json") {
		t.Fatalf("override path = %q", got)
	}
	if got := DefaultRolesPath(workspacePath, func(string) string { return "" }); got != filepath.Join(dir, "roles.json") {
		t.Fatalf("default path = %q", got)
	}
	resolution, err := ResolveRoles(RoleRequest{WorkspacePath: workspacePath, Getenv: func(string) string { return "" }})
	if err != nil {
		t.Fatal(err)
	}
	if resolution.ConfigLoaded || resolution.ConfigPath != filepath.Join(dir, "roles.json") {
		t.Fatalf("default missing config resolution = %+v", resolution)
	}
	want := map[Role]Identity{
		RoleOrchestrator: {Harness: "codex", Provider: "openai-codex", Model: "gpt-6.1-terra"},
		RoleVerifier:     {Harness: "codex", Provider: "openai-codex", Model: "gpt-6.1-terra"},
		RoleImplementer:  {Harness: "opencode", Provider: "opencode-go", Model: "deepseek-v4.1-flash"},
	}
	for role, identity := range want {
		got := resolution.Roles[role]
		if got.Identity != identity || got.Source != SourceDefault {
			t.Errorf("role %s = %+v, want shipped %+v", role, got, identity)
		}
	}
}

func TestRoleConfigStrictValidation(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    string
	}{
		{"invalid json", `{`, "not valid JSON"},
		{"missing version", `{"roles":{}}`, "version"},
		{"unsupported version", `{"version":2,"roles":{}}`, "version"},
		{"fractional version", `{"version":1.5,"roles":{}}`, "version"},
		{"unknown top level", `{"version":1,"roles":{},"extra":true}`, "unknown"},
		{"unknown role", `{"version":1,"roles":{"reviewer":{"harness":"codex","provider":"openai-codex","model":"m"}}}`, "reviewer"},
		{"roles not object", `{"version":1,"roles":[]}`, "roles"},
		{"role not object", `{"version":1,"roles":{"verifier":"codex"}}`, "verifier"},
		{"missing model", `{"version":1,"roles":{"verifier":{"harness":"codex","provider":"openai-codex"}}}`, "model"},
		{"extra identity key", `{"version":1,"roles":{"verifier":{"harness":"codex","provider":"openai-codex","model":"m","temperature":1}}}`, "temperature"},
		{"wrong type", `{"version":1,"roles":{"verifier":{"harness":1,"provider":"openai-codex","model":"m"}}}`, "harness"},
		{"empty field", `{"version":1,"roles":{"verifier":{"harness":"codex","provider":"","model":"m"}}}`, "provider"},
		{"unsupported harness", `{"version":1,"roles":{"verifier":{"harness":"shell","provider":"p","model":"m"}}}`, "harness"},
		{"newline model", `{"version":1,"roles":{"verifier":{"harness":"codex","provider":"p","model":"m\nrm"}}}`, "model"},
		{"duplicate json key", `{"version":1,"roles":{"verifier":{"harness":"codex","provider":"p","model":"m"},"verifier":{"harness":"codex","provider":"p","model":"n"}}}`, "duplicate"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			configPath := filepath.Join(dir, "roles.json")
			writeRoleFixture(t, configPath, test.content)
			_, err := ResolveRoles(RoleRequest{ConfigPath: configPath})
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(test.want)) {
				t.Fatalf("error = %v, want mention of %q", err, test.want)
			}
		})
	}

	dir := t.TempDir()
	if _, err := ResolveRoles(RoleRequest{ConfigPath: filepath.Join(dir, "missing.json")}); err == nil {
		t.Fatal("explicit missing config path succeeded")
	}
	if _, err := ResolveRoles(RoleRequest{ConfigPath: dir}); err == nil {
		t.Fatal("directory config path succeeded")
	}
}

func TestNoteRoleFrontmatterMustBeCompleteAndValid(t *testing.T) {
	valid := "---\nverifier:\n  harness: codex\n  provider: openai-codex\n  model: card-model\n---\n# Plan\n"
	cases := []struct {
		name string
		note string
		want string
	}{
		{"incomplete", "---\nverifier:\n  harness: codex\n  provider: openai-codex\n---\n# Plan\n", "model"},
		{"extra key", "---\nverifier:\n  harness: codex\n  provider: openai-codex\n  model: m\n  note: x\n---\n# Plan\n", "note"},
		{"scalar", "---\nverifier: codex\n---\n# Plan\n", "verifier"},
		{"null", "---\nverifier:\n---\n# Plan\n", "verifier"},
		{"wrong type", "---\nverifier:\n  harness: codex\n  provider: [a]\n  model: m\n---\n# Plan\n", "provider"},
		{"unsupported harness", "---\nverifier:\n  harness: shell\n  provider: p\n  model: m\n---\n# Plan\n", "harness"},
		{"duplicate role", "---\nverifier:\n  harness: codex\n  provider: p\n  model: m\nverifier:\n  harness: codex\n  provider: p\n  model: n\n---\n# Plan\n", "verifier"},
		{"duplicate field", "---\nverifier:\n  harness: codex\n  harness: opencode\n  provider: p\n  model: m\n---\n# Plan\n", "harness"},
		{"malformed yaml", "---\nverifier: [unclosed\n---\n# Plan\n", "YAML"},
		{"unclosed frontmatter", "---\nverifier: \n  harness: codex\n", "front matter"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			notePath := filepath.Join(dir, "Plan.md")
			writeRoleFixture(t, notePath, test.note)
			_, err := ResolveRoles(RoleRequest{NotePath: notePath})
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(test.want)) {
				t.Fatalf("error = %v, want mention of %q", err, test.want)
			}
		})
	}

	dir := t.TempDir()
	notePath := filepath.Join(dir, "Plan.md")
	writeRoleFixture(t, notePath, valid)
	if got, err := os.ReadFile(notePath); err != nil || string(got) != valid {
		t.Fatalf("resolution changed note: %q %v", got, err)
	}
	if _, err := ResolveRoles(RoleRequest{NotePath: notePath}); err != nil {
		t.Fatal(err)
	}
}

func TestRoleOverridesAreValidatedWithoutSilentSubstitution(t *testing.T) {
	if _, err := ResolveRoles(RoleRequest{
		Overrides: map[Role]Identity{RoleVerifier: {Harness: "shell", Provider: "p", Model: "m"}},
	}); err == nil {
		t.Fatal("unsupported harness override accepted")
	}
	if _, err := ResolveRoles(RoleRequest{
		Overrides: map[Role]Identity{"reviewer": {Harness: "codex", Provider: "p", Model: "m"}},
	}); err == nil {
		t.Fatal("unknown role override accepted")
	}
	if _, err := ResolveRoles(RoleRequest{
		Overrides: map[Role]Identity{RoleVerifier: {Harness: "codex", Provider: "p"}},
	}); err == nil {
		t.Fatal("incomplete override accepted")
	}
}

func TestRoleFrontmatterIsPreservedByFrontmatterScalarWrites(t *testing.T) {
	note := "---\r\nverifier:\r\n  harness: codex\r\n  provider: openai-codex\r\n  model: custom\r\ncustom: keep\r\n---\r\n# Plan\r\n"
	updated, changed, err := frontmatter.SetScalar(note, "agent_status", "working")
	if err != nil || !changed {
		t.Fatalf("set scalar = changed %v err %v", changed, err)
	}
	for _, want := range []string{
		"verifier:\r\n  harness: codex\r\n  provider: openai-codex\r\n  model: custom\r\n",
		"custom: keep\r\n", "# Plan\r\n",
	} {
		if !strings.Contains(updated, want) {
			t.Errorf("updated front matter missing %q:\n%s", want, updated)
		}
	}
	if strings.Contains(strings.ReplaceAll(updated, "\r\n", ""), "\n") {
		t.Errorf("line endings changed:\n%q", updated)
	}
}
