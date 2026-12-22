package cli

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestSettingsCLIPersistsDefaultAgentProvider(t *testing.T) {
	dir := t.TempDir()
	env := automationEnv(t, dir, nil)

	code, out, errOut := run(t, env, "settings", "set", "--agent-provider", "opencode", "--json")
	if code != 0 {
		t.Fatalf("set = %d %s", code, errOut)
	}
	var saved map[string]any
	if err := json.Unmarshal([]byte(out), &saved); err != nil {
		t.Fatal(err)
	}
	if saved["AgentDefaultProvider"] != "opencode" {
		t.Fatalf("saved default = %s, want opencode", out)
	}

	code, out, errOut = run(t, env, "settings", "show", "--json")
	if code != 0 {
		t.Fatalf("show = %d %s", code, errOut)
	}
	var shown map[string]any
	if err := json.Unmarshal([]byte(out), &shown); err != nil {
		t.Fatal(err)
	}
	if shown["AgentDefaultProvider"] != "opencode" {
		t.Fatalf("shown default = %s, want opencode", out)
	}

	code, _, errOut = run(t, env, "settings", "set", "--agent-provider", "not-a-provider")
	if code == 0 || !strings.Contains(errOut, "provider") {
		t.Fatalf("invalid provider = %d %s, want a specific error", code, errOut)
	}
}

func TestSettingsCLIShowReportsRolesConfigPath(t *testing.T) {
	dir := t.TempDir()
	rolesPath := filepath.Join(dir, "custom-roles.json")
	env := automationEnv(t, dir, map[string]string{"CROW_ROLES_PATH": rolesPath})
	code, out, errOut := run(t, env, "settings", "show", "--json")
	if code != 0 {
		t.Fatalf("show = %d %s", code, errOut)
	}
	var shown map[string]any
	if err := json.Unmarshal([]byte(out), &shown); err != nil {
		t.Fatal(err)
	}
	if shown["RolesConfigPath"] != rolesPath {
		t.Fatalf("RolesConfigPath = %v, want %s", shown["RolesConfigPath"], rolesPath)
	}
	code, out, errOut = run(t, env, "settings", "show")
	if code != 0 || !strings.Contains(out, rolesPath) {
		t.Fatalf("settings text = %d %q %q", code, out, errOut)
	}
}

func TestSettingsCLIAcceptsPi(t *testing.T) {
	env := automationEnv(t, t.TempDir(), nil)
	code, out, errOut := run(t, env, "settings", "set", "--agent-provider", "pi", "--json")
	var saved map[string]any
	if err := json.Unmarshal([]byte(out), &saved); err != nil {
		t.Fatal(err)
	}
	if code != 0 || saved["AgentDefaultProvider"] != "pi" {
		t.Fatalf("set Pi: code %d, out %s, error %s", code, out, errOut)
	}
}
