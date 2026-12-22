package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type cardRolesJSON struct {
	ConfigPath   string `json:"configPath"`
	ConfigLoaded bool   `json:"configLoaded"`
	NotePath     string `json:"notePath"`
	Roles        map[string]struct {
		Role     string `json:"role"`
		Harness  string `json:"harness"`
		Provider string `json:"provider"`
		Model    string `json:"model"`
		Source   string `json:"source"`
	} `json:"roles"`
}

func TestCardCLIRolesResolvesConfigCardAndOverrideWithProvenance(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "roles.json")
	if err := os.WriteFile(configPath, []byte(`{
  "version": 1,
  "roles": {
    "orchestrator": {"harness":"codex","provider":"openai-codex","model":"orchestrator-config"},
    "verifier": {"harness":"codex","provider":"openai-codex","model":"verifier-config"}
  }
}`), 0o600); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(dir, "Plan.md")
	if err := os.WriteFile(note, []byte("---\ntitle: Plan\nimplementer:\n  harness: opencode\n  provider: opencode-go\n  model: card-model\n---\n# Plan\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := automationEnv(t, dir, map[string]string{"CROW_CARD_NOTE": note, "CROW_ROLES_PATH": configPath})
	code, out, errOut := run(t, env, "card", "roles",
		"--override", "verifier=codex,openai-codex,run-model", "--json")
	if code != 0 {
		t.Fatalf("roles = %d out=%s err=%s", code, out, errOut)
	}
	var payload cardRolesJSON
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("roles JSON = %q: %v", out, err)
	}
	if payload.ConfigPath != configPath || !payload.ConfigLoaded || payload.NotePath != note {
		t.Fatalf("metadata = %+v", payload)
	}
	checks := map[string][4]string{
		"orchestrator": {"codex", "openai-codex", "orchestrator-config", "config"},
		"implementer":  {"opencode", "opencode-go", "card-model", "card"},
		"verifier":     {"codex", "openai-codex", "run-model", "run-override"},
	}
	for role, want := range checks {
		got := payload.Roles[role]
		if got.Harness != want[0] || got.Provider != want[1] || got.Model != want[2] || got.Source != want[3] {
			t.Errorf("role %s = %+v, want %v", role, got, want)
		}
	}
}

func TestCardCLIRolesFailsClosedOnInvalidConfigNoteAndOverrides(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "bad-roles.json")
	if err := os.WriteFile(configPath, []byte(`{"version":1,"roles":{"verifier":{"harness":"codex","provider":"openai-codex"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	env := automationEnv(t, dir, map[string]string{"CROW_ROLES_PATH": configPath})
	code, _, errOut := run(t, env, "card", "roles")
	if code == 0 || !strings.Contains(errOut, "model") {
		t.Fatalf("incomplete config = %d err=%q", code, errOut)
	}

	env = automationEnv(t, dir, nil)
	code, _, errOut = run(t, env, "card", "roles", "--override", "verifier=codex")
	if code == 0 || !strings.Contains(errOut, "override") {
		t.Fatalf("bad override = %d err=%q", code, errOut)
	}
	note := filepath.Join(dir, "Plan.md")
	if err := os.WriteFile(note, []byte("---\nverifier:\n  harness: codex\n  provider: openai-codex\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errOut = run(t, env, "card", "roles", "--note", note)
	if code == 0 || !strings.Contains(errOut, "model") {
		t.Fatalf("incomplete note role = %d err=%q", code, errOut)
	}

	code, out, errOut := run(t, env, "card", "roles")
	if code != 0 || !strings.Contains(out, "orchestrator") || !strings.Contains(out, "deepseek-v4.1-flash") {
		t.Fatalf("default roles = %d out=%s err=%s", code, out, errOut)
	}
}
