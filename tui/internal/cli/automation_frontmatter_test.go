package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crow/tui/internal/markdown"
	"crow/tui/internal/workspace"
)

func TestAutomationCLIDispatchFrontMatterActionUsesBoardCardFlags(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "Vault")
	if err := os.MkdirAll(filepath.Join(vault, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	board := filepath.Join(vault, "Board.md")
	boardText := "---\nkanban-plugin: board\n---\n## Backlog\n- [ ] Task [[Note]]\n"
	if err := os.WriteFile(board, []byte(boardText), 0o600); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(vault, "Note.md")
	if err := os.WriteFile(note, []byte("---\ntitle: Keep\n---\n# Note\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	columnID := markdown.ParseBoard(boardText).Columns[0].ID
	workspacePath := filepath.Join(dir, "workspace.json")
	ws := workspace.New()
	ws.AddVault("vault-1", vault)
	ws.RecordOpenBoard(board, "Board")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, "automation")
	rules := "version: 1\nrules:\n  - id: project-crow\n    name: Set Crow project\n    column: 'board:" + board + "#" + itoa(columnID) + "'\n    columnName: Backlog\n    event: added\n    action:\n      type: frontmatter\n      property: project\n      value: Crow\n"
	writeCLIRules(t, folder, rules)
	env := automationEnv(t, dir, map[string]string{
		"CROW_WORKSPACE_PATH":    workspacePath,
		"CROW_AUTOMATION_FOLDER": folder,
	})
	code, _, errOut := run(t, env, "automation", "acknowledge")
	if code != 0 {
		t.Fatalf("acknowledge = %d %s", code, errOut)
	}
	code, out, errOut := run(t, env, "automation", "dispatch",
		"--column", "board:"+board+"#"+itoa(columnID),
		"--card", "board:"+board+"#5",
		"--title", "Task [[Note]]",
		"--source-path", board,
		"--card-text", "Task [[Note]]",
		"--revision", "cli-frontmatter-1",
		"--json",
	)
	if code != 0 {
		t.Fatalf("dispatch = %d out=%s err=%s", code, out, errOut)
	}
	updated, err := os.ReadFile(note)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(updated), "project: Crow") || !strings.Contains(string(updated), "title: Keep") {
		t.Fatalf("note = %q", updated)
	}
	if got, _ := os.ReadFile(board); string(got) != boardText {
		t.Fatalf("board changed: %q", got)
	}
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := ""
	for value > 0 {
		digits = string(rune('0'+value%10)) + digits
		value /= 10
	}
	return digits
}
