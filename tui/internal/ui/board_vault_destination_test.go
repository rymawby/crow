package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewBoardDefaultsToConnectedVault(t *testing.T) {
	root := t.TempDir()
	m := newLegacyTestModel(t, Options{})
	m.ws.AddVault("vault", root)
	m.dispatchPalette("cmd:create-board")
	if m.prompt == nil || m.prompt.kind != "new-board-folder" {
		t.Fatalf("expected vault folder choice, got %#v", m.prompt)
	}
	answerPrompt(t, m, "1")
	expectPromptKind(t, m, "new-board")
	answerPrompt(t, m, "Crow Kanban")
	if _, err := os.Stat(filepath.Join(root, "Crow Kanban.md")); err != nil {
		t.Fatalf("board missing in vault: %v", err)
	}
}

func TestNewBoardSelectsVaultAndFolder(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(second, "Projects"), 0700); err != nil {
		t.Fatal(err)
	}
	m := newLegacyTestModel(t, Options{})
	m.ws.AddVault("one", first)
	m.ws.AddVault("two", second)
	m.dispatchPalette("cmd:create-board")
	expectPromptKind(t, m, "new-board-vault")
	answerPrompt(t, m, "2")
	expectPromptKind(t, m, "new-board-folder")
	answerPrompt(t, m, "2")
	answerPrompt(t, m, "Planning")
	if _, err := os.Stat(filepath.Join(second, "Projects", "Planning.md")); err != nil {
		t.Fatal(err)
	}
}

func TestNewBoardRejectsPathTraversal(t *testing.T) {
	root := t.TempDir()
	m := newLegacyTestModel(t, Options{})
	m.ws.AddVault("vault", root)
	m.dispatchPalette("cmd:create-board")
	answerPrompt(t, m, "1")
	answerPrompt(t, m, "../escape")
	if m.prompt == nil || m.prompt.err == "" {
		t.Fatal("path traversal accepted")
	}
}

func TestNewBoardRequiresVaultAndSkipsSymlinkFolders(t *testing.T) {
	m := newLegacyTestModel(t, Options{})
	m.dispatchPalette("cmd:create-board")
	if m.prompt != nil || !strings.Contains(m.message, "vault") {
		t.Fatal("missing vault guidance")
	}
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	m.ws.AddVault("vault", root)
	m.dispatchPalette("cmd:create-board")
	if len(m.prompt.choices) != 1 {
		t.Fatalf("symlink appeared in choices: %v", m.prompt.choices)
	}
}
