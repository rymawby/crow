# Feature: Update linked note front matter on column entry

Status: implemented for the terminal Go runtime and native Swift core/store; behavior tests and builds pass, interactive native UI verification remains open

Date: 2026-12-17

Related: [column automations](2026-12-04-column-automations.md), [architecture](../ARCHITECTURE.md), [ADR 010](../adr/010-url-capture-inbox-automations.md), [ADR 029](../adr/029-linked-note-front-matter-automation.md).

## Problem and outcome

A user can configure an Added automation on an Obsidian board column to set a front matter property on the first Markdown note linked from the arriving card. For the Crow board's Backlog, the intended property is `project: Crow`.

The rule action is data (`frontmatter` with a property and value), not a hardcoded board, property or project. Crow resolves the first card note link through its authorized vault resolution and writes only that linked note through its coordinated revision/lock-checked file boundary.

## Scope and constraints

- Support a configurable action, not a hardcoded board, property or project. Preserve existing automation rules and acknowledgment behavior.
- A card is the board task and its indented details; resolve its first Markdown or wiki note link in document order through Crow's authorized vault resolution. Do not fall through to later links if the first cannot be resolved. An absent, ambiguous, missing, inaccessible or non-Markdown target produces an actionable result without changing any file.
- Use coordinated, revision-checked writes and lock checks; preserve unrelated content and line endings, other front matter, external changes and dirty drafts. Do not overwrite a conflict. Do not modify the board or another note as a side effect. Do not use real notes for tests.
- Keep the project folder mapping machine-local; the terminal's `project-folders.json` maps `Crow` to the user's selected Crow checkout. Do not commit personal paths or change users' configuration during tests.

## Configuration

Rules remain versioned YAML (`version: 1`) in the configured automation folder. A linked-note update uses:

```yaml
version: 1
rules:
  - id: crow-backlog-project
    name: Set Crow project in Backlog
    column: 'board:/absolute/path/to/YourBoard.md#5'
    columnName: Backlog
    event: added
    action:
      type: frontmatter
      property: project
      value: Crow
```

- `column` binds to the stable board-column selector `board:<absolute board path>#<column heading line id>` in the current board revision. The terminal rules screen (`Space u r`, `c` to assign a column), the leader/palette actions and the native Settings rule list surface the existing selectors and acknowledgment state. Duplicate headings keep their identity and recorded `columnName` / occurrence fingerprint; ambiguous or stale selectors pause as **Skipped**.
- `property` is required and non-empty. `value` is required and is written as a YAML string scalar. Values that YAML would otherwise coerce (for example `true`) are quoted so they remain strings.
- Both fields are configuration data only. No card text, link or path becomes executable syntax.

### Setup and machine-local project folder mapping

1. Open/import the board and authorize the vault containing its linked notes (terminal: connect the vault folder; native: add the vault or open the board inside the vault). Only authorized vault/Markdown candidates are resolvable; unselected files outside authorization are never read.
2. Add or edit the rule in the chosen `rules.yaml`. Use your own board path and the current Backlog column id; the path above is a placeholder, not a repository default. On a fresh terminal workspace, acknowledge the exact valid rules/script revision (`Space u a` or the acknowledgment menu). Native Settings keeps the existing acknowledge-changed-configuration flow.
3. For session/agent work that resolves `project: Crow` to a checkout, map it machine-locally in `project-folders.json` beside the terminal workspace JSON (or the path in `CROW_PROJECT_FOLDERS_PATH`):

```json
{
  "projects": {
    "Crow": "/absolute/path/to/your/Crow/checkout"
  }
}
```

The action itself writes the literal string `Crow`; it does not read or rewrite `project-folders.json`. Tests use disposable temporary workspaces/vaults and never touch a user's mapping file.

## Behavior and acceptance criteria

- Given a matching enabled and acknowledged rule and a committed Added event, set the configured scalar property on the first linked note. Create front matter if absent; replace the existing property without duplicates; an already matching value is a no-op. Preserve valid unrelated YAML and text. Reject malformed or unsupported front matter without writing.
- An in-app creation, filing or cross-column move which commits to the target column invokes the rule once; canceled or failed operations do not. Existing external observation rules and ambiguity protections apply. Existing cards are not retroactively modified.
- Locked, changed, dirty, inaccessible or ambiguous targets fail visibly and leave data intact; no script may bypass Crow's revision and lock checks. A failed action does not undo the committed card move or prevent subsequent rules.
- Configuration remains editable and acknowledged under existing automation safeguards. Completion reflects the finished property update and does not leave the card indefinitely blocked.
- A configurable Crow Backlog rule can select the intended board and set `project` to `Crow`. Document setup and project-folder mapping; provide no real personal paths in repository defaults.

## Design and decisions

- Added a first-class `frontmatter` action kind to both runtimes. The terminal has `frontmatter.SetScalar` and `host.SetFrontMatter`; native has `FrontMatterDocument.setScalar` and `CrowStore.updateLinkedNoteFrontMatter`. Both dispatch paths pass card source/details text on committed board events. See [ADR 029](../adr/029-linked-note-front-matter-automation.md).
- Link scanning is a single left-to-right pass over masked card text (fenced and inline code ignored) for wiki links/embeds `[[…]]` / `![[…]]` and Markdown links `[label](target)`. The first link is authoritative: missing, ambiguous, unauthorized, inaccessible, board-self and non-Markdown targets fail without falling through to later links. Wiki links resolve through the authorized vault index with origin-vault precedence; relative Markdown targets resolve from the board's folder and must remain inside an authorized vault/candidate. Fragments and aliases are accepted but do not change the target file.
- Front matter is updated line-by-line only for the configured top-level key. Comments, nested mappings, other scalar/list fields, body text and original line endings stay intact. Synthetic front matter uses the file's existing preferred line ending. Duplicate keys, malformed YAML, unclosed blocks, non-mapping roots, non-string keys and a non-scalar existing target are rejected without modification.
- Writes use the observed snapshot revision through the existing coordinated file repository and check advisory locks/dirty drafts before reading and again before saving. A dirty native editor or agent draft for the target note blocks the update; terminal durable editor drafts, agent draft records and live unsaved Neovim buffers in the detached session host also block it. The host queries the running session host's `editor-state` endpoint for any loaded buffer targeting the note (and unresolved Neovim conflicts); a missing host means no detached editor, while an unverifiable live editor query fails closed. A failed action records a normal `.failed` automation run with an actionable message and continues to later matching rules. A successful or no-op update records `.succeeded` with `finishedAt` set immediately, so movement is never left blocked.
- Existing board-column stale-binding protection is preserved. A committed local same-board move may carry the reviewed pre-move destination selector only when heading name and duplicate-heading fingerprint agree with the post-move column; external observation still pauses shifted selectors for explicit rebind. Rules without a fingerprint on duplicate headings remain paused.

## Evidence and remaining work

### Red/green evidence

- **Terminal red:** `go test ./internal/frontmatter ./internal/automation ./internal/host ./internal/ui` initially failed with undefined `SetScalar`, `FrontMatterRequest`/`FrontMatterResult`, `ActionFrontmatter`, event `SourcePath`/`CardText` and configuration parsing; the UI behavior tests failed with `Automation rules are invalid: Rule project-crow has an unknown action type.` Before the local-move selector carry, the above-to-below move fixture produced a visible paused/skipped binding instead of updating the note.
- **Detached Neovim guard red/green:** `TestEditorStateReportsDetachedNeovimModifiedBufferAndQueryFailures` failed to compile without the `editor-state` protocol/response; `TestFrontMatterActionBlocksWhenDetachedNeovimBufferIsUnsaved`, `TestFrontMatterActionFailsClosedWhenDetachedNeovimStateIsUnavailable` and `TestFrontMatterActionRechecksDetachedNeovimBeforeSaving` initially observed `.succeeded` and wrote the note instead of refusing. After adding the socket query and pre-read/pre-save checks, these pass, `TestFrontMatterActionAllowsCleanDetachedNeovimBuffer` passes, and the real-Neovim test `TestRealNeovimEditorStateReportsUnsavedBuffer` verifies an unsaved insert buffer reports modified and `:w` clears it. The socket/query fixture uses temporary workspaces and a fake process/remote boundary; the real-editor test uses an isolated temporary note and XDG config.
- **Native red:** `swift test --filter LinkedNoteAutomationTests` initially failed to compile for the missing front matter action kind/fields, updater types, `CardNoteLinkParser` and `FrontMatterDocument`. After the core types were added, store integration tests still failed with `The card has no source board path, so its linked note could not be resolved; nothing was written.` until committed board events carried `sourcePath`/`cardText`; the move fixture then exposed the shifted destination line id until local-move selector carrying was added.
- **Terminal green:** `gofmt -l` clean, `go vet ./...` passed, `go test ./... -count=1` passed all packages (including the new frontmatter, automation, host, CLI, UI and existing PTY packages), `go build ./...` passed, and `go test -race ./internal/frontmatter ./internal/automation ./internal/host ./internal/ui ./internal/cli ./internal/observation ./internal/sessions -count=1` passed after the detached-session guard. New behavior tests cover front matter creation/replacement/idempotence/quoting/malformed cases, ordered dispatch with failure continuation, first-link/no-link/multiple-link/ambiguous/missing/non-Markdown/relative-Markdown targets, external edits, fixture locks, retained and agent drafts, detached Neovim unsaved/clean/unqueryable/recheck cases, committed move/create/filing/observation paths, canceled/failed creation suppression, and the committed local-move alias versus duplicate-heading mismatch rules.
- **Native green:** `swift test` passed 316 tests with 0 failures, including 10 new `LinkedNoteAutomationTests`; `swift build` and `scripts/build-app.sh` built `build/Crow.app` successfully. Store tests use disposable temporary vaults/workspaces, exercise creation, move, inbox filing, stale failure, fixture lock, dirty agent and editor drafts, ambiguous duplicate links and malformed target front matter.
- **Not verified:** interactive native window/keyboard/VoiceOver/small-window checks for this latest slice were not run in this session; no live T3/Obsidian/external service was contacted. Existing terminal PTY tests in `go test ./...` passed, but no new interactive PTY scenario was added specifically for the front matter action.

### Remaining limits

- The native Swift app has no external file-observation automation dispatcher; external observation and rebind review remain the terminal runtime's existing path. Native coverage is for committed in-app creation, filing, workspace moves and board moves.
- The terminal host blocks durable workspace editor drafts, agent draft records and live unsaved Neovim buffers owned by the detached session host. Neovim editors outside Crow's session host remain covered by advisory locks and revision checks rather than buffer inspection.
- Board selectors are revision-scoped line identities. A local committed move carries the previous selector safely when heading identity agrees; an external line shift or duplicate-heading mismatch still pauses as **Skipped** and requires explicit rebind (`Space u b` / Review column bindings). There is no automatic rule rewrite.
- As with every coordinated save on this platform, a non-cooperating writer changing a file between the final revision/lock check and atomic replacement can still win the race; the revision check narrows and reports ordinary conflicts. Files over the existing 5 MB/UTF-8 limits fail as inaccessible instead of being partially rewritten.
