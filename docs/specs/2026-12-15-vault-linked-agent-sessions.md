# Feature: Agent sessions for vault-linked board notes

Status: implemented and verified with Go behavior tests, race/vet suites and cross-builds

Date: 2026-12-15

Related: [leader agent sessions](2026-12-02-leader-key-agent-sessions.md), [terminal Crow](2026-12-14-terminal-crow.md), [vaults and wiki links](../adr/004-vaults-and-wiki-links.md), and [terminal agent UI evidence](../handoffs/2026-12-14-terminal-agent-ui-evidence.md).

## Problem and outcome

A standalone Kanban board task such as `[[Popscreen Build Funnel]]` resolves to an authorized note in the board's Obsidian vault. Terminal Crow previously refused to open an agent session unless that linked note was also an explicit workspace membership, even though single-note board tasks and ordinary vault notes are already authorized and edit-safe. The native app allows vault-only linked notes to be edited through their vault access and saves them without turning them into workspace cards. Terminal Crow should match that behavior: `Space Shift+A` on a linked board task should open an isolated agent session for the linked note, and explicit Save should write the linked note through the existing revision/lock/isolation path while leaving board and workspace membership unchanged.

## Scope and constraints

- In scope: agent target resolution and session creation for a board task whose text is exactly one resolved wiki link to an authorized vault note; draft save/recovery identity for that note; terminal tests/docs.
- Out of scope: automatically adding all vault notes as workspace cards, changing link ambiguity/missing behavior, editing unlinked/archived/excluded notes, native SwiftUI changes, or writing board tasks when the task links to a note.
- Compatibility: linked notes that are workspace members keep their stable membership ID as the session target. Vault-only linked notes use the existing `note:<canonical-path>` target identity, keep `MemberID` empty, and do not create or modify workspace membership records. Plain board tasks and unlinked cards keep their existing behavior.
- Safety: only notes resolved by the authorized vault index qualify. Session content stays isolated in the staging draft; explicit Save still checks lock and revision, preserves line endings and unrelated bytes, and never deletes or moves files. The board file is untouched.

## Behavior and acceptance criteria

- Given a standalone board task whose text is exactly `[[Note]]` and `Note.md` resolves in an authorized vault, when the user presses `Space Shift+A`, an agent session opens targeting `Note.md` even when `Note` is not a workspace member. The panel/spec title and path identify the linked note.
- Saving an agent draft for that vault-only linked note updates only `Note.md`, leaves the board bytes unchanged, leaves `ws.Files` unchanged, and persists workspace state without creating a membership.
- Agent target resolution for joins/state agrees with the session spec (`note:<canonical-path>`), so joined prompts and session records attach to the linked note rather than the board task.
- A missing, ambiguous, archived or excluded link still falls back to the existing board-task behavior or refusal; no unauthorized path can be targeted.
- Existing workspace-member linked note sessions, plain board task sessions and linked-note saves continue to pass.

## Design and decisions

Remove the terminal-only membership prerequisite in `agentSpecForSelection` for linked board tasks. Reuse `agentTargetForBoardItem` (which already returns a membership ID when present and `note:<canonical>` otherwise), read the authorized note snapshot, and keep the existing `Kind: "note"` save/recovery path. This mirrors the native contract without adding notes to workspace membership.

## Test plan

- Red test first in `tui/internal/ui/agent_test.go`: a vault-only `[[Popscreen Build Funnel]]` task opens an agent session, targets the linked note with the `note:` identity and empty member ID, saves only the note, preserves the board, and leaves workspace memberships empty.
- Regression: full Go test suite, vet, race checks on `internal/ui` and `cmd/crow`, cross-builds, and rebuild `build/crow-terminal`.

## Evidence and remaining work

### Test-first red evidence (observed 2026-12-15)

`TestBoardLinkedTaskAllowsVaultOnlyNoteAgentSession` was added first in `tui/internal/ui/agent_test.go` against a disposable vault note `Popscreen Build Funnel.md` linked from a Kanban task. Before the fix, `Space Shift+A` did not open the agent panel for the vault-only note (the leader's agent action was unavailable because `agentSpecForSelection` required workspace membership).

### Green behavior evidence

- Updated `agentSpecForSelection` to resolve the linked vault note without requiring workspace membership, using the existing `note:<canonical>` target identity and empty `MemberID` when the note is vault-only.
- `TestBoardLinkedTaskAllowsVaultOnlyNoteAgentSession` passes: the session opens for the vault-only linked note, target identity matches `agentTarget()`, Ctrl+S writes only the linked note, the board bytes stay unchanged, and workspace memberships remain empty. Existing `TestBoardLinkedTaskTargetsTheNoteInsteadOfTheBoard` still passes for workspace-member linked notes.
- Full Go suite, `go vet`, race checks on `internal/ui` and `cmd/crow`, and macOS ARM64/Linux AMD64 cross-builds passed; `build/crow-terminal` was rebuilt.
