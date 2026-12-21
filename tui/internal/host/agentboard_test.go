package host

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crow/tui/internal/agents"
	"crow/tui/internal/automation"
	"crow/tui/internal/handoff"
	"crow/tui/internal/workspace"
)

func agentBoardFixture(t *testing.T) linkedNoteFixture {
	t.Helper()
	return newLinkedNoteFixture(t,
		"---\nkanban-plugin: board\n---\n## Backlog\n- [ ] Task [[Note]]\n## Done\n",
		"# Note\n",
		"# Other\n",
	)
}

func TestGuardAgentBoardFailsClosedOnRetainedBoardDrafts(t *testing.T) {
	t.Run("editor board draft", func(t *testing.T) {
		f := agentBoardFixture(t)
		ws, err := workspace.Load(f.workspacePath)
		if err != nil {
			t.Fatal(err)
		}
		ws.AddDraft(workspace.Draft{
			ID: "draft-1", TargetPath: f.board, DraftPath: filepath.Join(f.dir, "draft-1.md"),
			TargetKind: "board", TargetText: "Task [[Note]]", ItemID: 4,
		})
		if err := ws.Save(f.workspacePath); err != nil {
			t.Fatal(err)
		}
		h := openLinkedNoteHost(t, f)
		err = h.GuardAgentBoard(f.board)
		if err == nil {
			t.Fatal("a retained board draft did not block the board write")
		}
		message := strings.ToLower(err.Error())
		if !strings.Contains(message, "board") || !strings.Contains(message, "draft") {
			t.Fatalf("message = %q, want an actionable board draft refusal", err.Error())
		}
	})

	t.Run("agent board draft", func(t *testing.T) {
		f := agentBoardFixture(t)
		ws, err := workspace.Load(f.workspacePath)
		if err != nil {
			t.Fatal(err)
		}
		itemID := 4
		ws.AgentState.SetDraft(agents.Target{CardID: "board:" + f.board, ItemID: &itemID}, agents.DraftRecord{
			ID: "agent-draft-1", CardID: "board:" + f.board, Path: filepath.Join(f.dir, "agent-draft-1.json"),
			TargetPath: f.board, TargetKind: "board", Title: "Task [[Note]]",
		})
		if err := ws.Save(f.workspacePath); err != nil {
			t.Fatal(err)
		}
		h := openLinkedNoteHost(t, f)
		err = h.GuardAgentBoard(f.board)
		if err == nil {
			t.Fatal("a retained agent board draft did not block the board write")
		}
		if message := strings.ToLower(err.Error()); !strings.Contains(message, "board") || !strings.Contains(message, "draft") {
			t.Fatalf("message = %q, want an actionable board draft refusal", err.Error())
		}
	})
}

func TestGuardAgentBoardFailsClosedWhenDetachedNeovimBoardBufferIsModified(t *testing.T) {
	f := agentBoardFixture(t)
	startDetachedEditorHost(t, f, f.board, func(string, string) (string, error) { return "1", nil })
	h := openLinkedNoteHost(t, f)
	before := readNote(t, f.board)
	err := h.GuardAgentBoard(f.board)
	if err == nil {
		t.Fatal("an unsaved detached Neovim edit on the board did not block the board write")
	}
	message := strings.ToLower(err.Error())
	if !strings.Contains(message, "board") || !strings.Contains(message, "neovim") || !strings.Contains(message, "unsaved") {
		t.Fatalf("message = %q, want an actionable board Neovim refusal", err.Error())
	}
	if got := readNote(t, f.board); got != before {
		t.Fatalf("refused board guard changed the board:\n%s", got)
	}
}

func TestGuardAgentBoardAllowsCleanDetachedNeovimBoardBuffer(t *testing.T) {
	f := agentBoardFixture(t)
	startDetachedEditorHost(t, f, f.board, func(string, string) (string, error) { return "0", nil })
	h := openLinkedNoteHost(t, f)
	if err := h.GuardAgentBoard(f.board); err != nil {
		t.Fatalf("a clean live detached Neovim board buffer was refused: %v", err)
	}
}

func TestGuardAgentBoardFailsClosedWhenDetachedNeovimStateIsUnavailable(t *testing.T) {
	f := agentBoardFixture(t)
	startDetachedEditorHost(t, f, f.board, func(string, string) (string, error) {
		return "", errors.New("remote query failed")
	})
	h := openLinkedNoteHost(t, f)
	err := h.GuardAgentBoard(f.board)
	if err == nil {
		t.Fatal("an unverified detached Neovim board state did not fail closed")
	}
	if message := strings.ToLower(err.Error()); !strings.Contains(message, "board") || !strings.Contains(message, "neovim") {
		t.Fatalf("message = %q, want an actionable board Neovim refusal", err.Error())
	}
}

func TestGuardAgentBoardDoesNotBlockOnOriginatingNoteDraftOrBuffer(t *testing.T) {
	f := agentBoardFixture(t)
	notePath := filepath.Join(f.vault, "Note.md")
	ws, err := workspace.Load(f.workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	ws.AddDraft(workspace.Draft{
		ID: "note-draft-1", TargetPath: notePath, DraftPath: filepath.Join(f.dir, "note-draft-1.md"),
		TargetKind: "note",
	})
	ws.AgentState.SetDraft(agents.Target{CardID: "note:" + notePath}, agents.DraftRecord{
		ID: "note-agent-draft-1", CardID: "note:" + notePath, Path: filepath.Join(f.dir, "note-agent-draft-1.json"),
		TargetPath: notePath, TargetKind: "note", Title: "Note",
	})
	if err := ws.Save(f.workspacePath); err != nil {
		t.Fatal(err)
	}
	startDetachedEditorHost(t, f, notePath, func(string, string) (string, error) { return "1", nil })
	h := openLinkedNoteHost(t, f)
	if err := h.GuardAgentBoard(f.board); err != nil {
		t.Fatalf("an unrelated originating note draft or Neovim buffer blocked the board guard: %v", err)
	}
	if err := h.GuardAgentNote(notePath); err == nil {
		t.Fatal("the note guard did not still refuse the dirty originating note")
	}
}

func TestGuardAgentBoardFailsClosedWhenWorkspaceCannotBeRead(t *testing.T) {
	f := agentBoardFixture(t)
	h := openLinkedNoteHost(t, f)
	if err := os.WriteFile(f.workspacePath, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := h.GuardAgentBoard(f.board)
	if err == nil {
		t.Fatal("an unreadable workspace did not fail the board guard closed")
	}
	if message := strings.ToLower(err.Error()); !strings.Contains(message, "workspace") {
		t.Fatalf("message = %q, want a workspace read failure", err.Error())
	}
}

func canonicalBoardPathForTest(path string) string {
	return automation.CanonicalPath(path)
}

func canonicalBoardIdentityForTest(path string) string {
	return "board:" + canonicalBoardPathForTest(path)
}

func TestGuardAgentBoardBlocksLegacyBoardTaskScopedAgentState(t *testing.T) {
	for _, tc := range []struct {
		name     string
		identity func(*testing.T, linkedNoteFixture, *workspace.Workspace) string
		state    string
	}{
		{
			name: "canonical board key session",
			identity: func(t *testing.T, f linkedNoteFixture, _ *workspace.Workspace) string {
				return canonicalBoardIdentityForTest(f.board)
			},
			state: "session",
		},
		{
			name: "workspace membership id session",
			identity: func(_ *testing.T, f linkedNoteFixture, ws *workspace.Workspace) string {
				ws.AddFile("member-board", f.board, "")
				return "member-board"
			},
			state: "session",
		},
		{
			name: "canonical board key joins",
			identity: func(t *testing.T, f linkedNoteFixture, _ *workspace.Workspace) string {
				return canonicalBoardIdentityForTest(f.board)
			},
			state: "joins",
		},
		{
			name: "workspace membership id restore",
			identity: func(_ *testing.T, f linkedNoteFixture, ws *workspace.Workspace) string {
				ws.AddFile("member-board", f.board, "")
				return "member-board"
			},
			state: "restore",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := agentBoardFixture(t)
			ws, err := workspace.Load(f.workspacePath)
			if err != nil {
				t.Fatal(err)
			}
			cardID := tc.identity(t, f, ws)
			itemID := 4
			target := agents.Target{CardID: cardID, ItemID: &itemID}
			switch tc.state {
			case "session":
				ws.AgentState.NewSession(target, agents.ProviderCodex, "legacy-conversation", "Task [[Note]]")
			case "joins":
				ws.AgentState.AddJoinPrompt(target, "Spec", "legacy join")
			case "restore":
				ws.AgentState.RecordRestore(target, nil)
			}
			if err := ws.Save(f.workspacePath); err != nil {
				t.Fatal(err)
			}
			h := openLinkedNoteHost(t, f)
			before := readNote(t, f.board)
			err = h.GuardAgentBoard(f.board)
			if err == nil {
				t.Fatal("legacy task-scoped board agent state did not block the board write")
			}
			message := strings.ToLower(err.Error())
			if !strings.Contains(message, "board") || !strings.Contains(message, "agent") {
				t.Fatalf("message = %q, want an actionable board agent-state refusal", err.Error())
			}
			if got := readNote(t, f.board); got != before {
				t.Fatalf("refused board guard changed the board:\n%s", got)
			}
		})
	}
}

func TestGuardAgentBoardBlocksActiveAndLineKeyedAutomationState(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state automation.RunState
		run   func(t *testing.T, f linkedNoteFixture) automation.Run
	}{
		{
			name:  "active run on board card key",
			state: automation.RunStarted,
			run: func(t *testing.T, f linkedNoteFixture) automation.Run {
				path := canonicalBoardPathForTest(f.board)
				return automation.Run{
					ID: "run-active", RuleID: "build", RuleName: "Build",
					CardKey:  handoff.BoardKey(path, 4),
					ColumnID: handoff.BoardKey(path, 3),
					Event:    automation.EventAdded, State: automation.RunStarted,
				}
			},
		},
		{
			name:  "active run on board canonical column selector",
			state: automation.RunStarted,
			run: func(t *testing.T, f linkedNoteFixture) automation.Run {
				path := canonicalBoardPathForTest(f.board)
				return automation.Run{
					ID: "run-active-column", RuleID: "build", RuleName: "Build",
					CardKey:  "inbox:other",
					ColumnID: automation.BoardNameSelector(path),
					Event:    automation.EventAdded, State: automation.RunStarted,
				}
			},
		},
		{
			name:  "completed line-keyed automation history",
			state: automation.RunSucceeded,
			run: func(t *testing.T, f linkedNoteFixture) automation.Run {
				path := canonicalBoardPathForTest(f.board)
				return automation.Run{
					ID: "run-history", RuleID: "build", RuleName: "Build",
					CardKey:  handoff.BoardKey(path, 4),
					ColumnID: handoff.BoardKey(path, 3),
					Event:    automation.EventAdded, State: automation.RunSucceeded,
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := agentBoardFixture(t)
			ws, err := workspace.Load(f.workspacePath)
			if err != nil {
				t.Fatal(err)
			}
			ws.Automation.AppendRuns(tc.run(t, f))
			if err := ws.Save(f.workspacePath); err != nil {
				t.Fatal(err)
			}
			h := openLinkedNoteHost(t, f)
			before := readNote(t, f.board)
			err = h.GuardAgentBoard(f.board)
			if err == nil {
				t.Fatal("line-keyed automation state did not block the board write")
			}
			message := strings.ToLower(err.Error())
			if !strings.Contains(message, "board") || !strings.Contains(message, "automation") {
				t.Fatalf("message = %q, want an actionable board automation refusal", err.Error())
			}
			if got := readNote(t, f.board); got != before {
				t.Fatalf("refused board guard changed the board:\n%s", got)
			}
		})
	}
}

func TestGuardAgentBoardAllowsNoteKeyedSessionsAndCleanBoards(t *testing.T) {
	t.Run("note-keyed sessions", func(t *testing.T) {
		f := agentBoardFixture(t)
		notePath := filepath.Join(f.vault, "Note.md")
		ws, err := workspace.Load(f.workspacePath)
		if err != nil {
			t.Fatal(err)
		}
		ws.AddFile("member-note", notePath, "")
		ws.AgentState.NewSession(
			agents.Target{CardID: "note:" + canonicalBoardPathForTest(notePath)},
			agents.ProviderCodex, "note-conversation", "Note",
		)
		ws.AgentState.NewSession(
			agents.Target{CardID: "member-note"},
			agents.ProviderOpenCode, "member-note-conversation", "Note",
		)
		if err := ws.Save(f.workspacePath); err != nil {
			t.Fatal(err)
		}
		h := openLinkedNoteHost(t, f)
		if err := h.GuardAgentBoard(f.board); err != nil {
			t.Fatalf("note-keyed sessions blocked the board guard: %v", err)
		}
	})

	t.Run("unrelated board state", func(t *testing.T) {
		f := agentBoardFixture(t)
		otherBoard := filepath.Join(f.vault, "OtherBoard.md")
		otherPath := canonicalBoardPathForTest(otherBoard)
		ws, err := workspace.Load(f.workspacePath)
		if err != nil {
			t.Fatal(err)
		}
		itemID := 4
		ws.AgentState.NewSession(
			agents.Target{CardID: otherPath, ItemID: &itemID},
			agents.ProviderCodex, "other-board-conversation", "Other board task",
		)
		ws.Automation.AppendRuns(automation.Run{
			ID: "run-other", RuleID: "build", RuleName: "Build",
			CardKey: handoff.BoardKey(otherPath, 4), ColumnID: handoff.BoardKey(otherPath, 3),
			Event: automation.EventAdded, State: automation.RunStarted,
		})
		if err := ws.Save(f.workspacePath); err != nil {
			t.Fatal(err)
		}
		h := openLinkedNoteHost(t, f)
		if err := h.GuardAgentBoard(f.board); err != nil {
			t.Fatalf("state on another board blocked the clean board guard: %v", err)
		}
	})

	t.Run("ordinary clean board", func(t *testing.T) {
		f := agentBoardFixture(t)
		h := openLinkedNoteHost(t, f)
		if err := h.GuardAgentBoard(f.board); err != nil {
			t.Fatalf("an ordinary clean board was refused: %v", err)
		}
	})
}
