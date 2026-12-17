# 029 — Linked-note front matter automation action

Status: accepted; recorded 2026-12-17.

## Context

Column automations can already run configured scripts and start T3 Code, but a
user also needs a deterministic, safe way to label the first note linked from a
card that arrives in a board column (for example setting `project: Crow` on a
Backlog card). The update must use Crow's authorized link resolution and its
coordinated revision-checked writes without turning card content into a script
or executable path, and it must keep existing board-column selector and
acknowledgment safeguards.

## Decision

- Add a first-class `action.type: frontmatter` rule action with required
  `property` and `value` string fields. The action is data, not a shell command,
  and is available in both the terminal Go runtime and the native Swift core.
- Resolve only the first Markdown or wiki note link in document order from the
  card's task line and indented details, ignoring fenced and inline code. Do not
  fall through to later links. The target must be an authorized Markdown note;
  missing, ambiguous, unauthorized, inaccessible, self-referential or
  non-Markdown targets fail visibly without writing.
- Update only the target note's leading front matter through a line-preserving
  writer: create front matter when absent, replace one scalar property in place
  (or append it before the closing delimiter), leave an already matching string
  scalar untouched, and reject malformed, duplicate-key, non-mapping or
  non-scalar target metadata. Preserve unrelated lines, comments, nested YAML,
  body text and line endings.
- Perform the write through the existing coordinated file boundary with the
  observed revision and advisory lock checks, after refusing dirty editor/agent
  drafts for the target. The terminal host also queries the detached session
  host's `editor-state` endpoint for a live Neovim buffer targeting the note
  (including unresolved Neovim conflicts) before reading and again before
  saving; an unverifiable live-editor query fails closed. An action failure is
  recorded as a normal failed run and does not undo the committed card
  operation or stop later rules; a successful update records `.succeeded` and
  finishes immediately so it never leaves the card blocked.
- Carry the card task/details text on committed board events, and carry card
  details through the terminal's external observation path. A committed local
  board move that shifts the destination heading's line identity may carry the
  reviewed previous selector only when the heading name and duplicate-heading
  fingerprint agree with the current column; external shifts still pause for
  explicit rebind and rules with ambiguous duplicates remain paused.
- Keep project-folder mappings and board paths machine-local. Repository
  defaults contain no personal paths; documentation uses placeholders.

## Consequences

- Behavior tests cover terminal and native decoding, ordered dispatch, first
  link selection, front matter creation/replacement/idempotence/preservation,
  malformed metadata, locks, dirty drafts and detached Neovim buffers,
  ambiguity, locked/failed operations, creation/filing/moves and observation
  details.
- Native Swift continues to dispatch configured rules only from committed
  in-app operations; the external file observer/rebind workflow remains the
  terminal runtime's existing dispatch path. Interactive native UI checks
  remain a separate verification gap documented in the feature spec.
