# 030 — Agent board skill, launch origin and lifecycle metadata

Status: accepted; recorded 2026-12-18. Extends ADR 027 on persistent sessions and ADR 029 on safe
front matter updates.

## Context

A Crow-launched agent previously received only `CROW_CARD_NOTE` and, in some working-directory
configurations, a short initial prompt. It could not reliably identify the board task that launched
it, create a linked card without hand-editing board Markdown, or leave durable progress on the
supporting note. Reusing `status` for agent progress would conflict with the established aggregate
workflow values (`triage`, `backlog`, `work`, `done`, `archive`). Board task ids are line positions,
so they also cannot replace the stable note-path session key.

## Decision

- Ship a `crow-board` skill at `.agents/skills/crow-board/SKILL.md`, linked to the canonical
  `tui/internal/agentboard/SKILL.md` embedded in provider launch context. Launch context works even
  when the agent's project is not a Crow checkout.
- Keep `note:<canonical path>` as the stable session key. Add the originating board path, card key,
  column key and one-based column position to the session protocol, persisted host state, provider
  environment and initial prompt. Board card/column keys are launch-origin snapshots, not permanent
  foreign keys; the board's note link is the durable association and status reports may refresh the
  origin fields.
- Store agent lifecycle in `agent_status`: `input_required`, `working`, `done`, or `error`. Use
  `agent_status_detail` for the current question, progress, result or actionable error, and
  `agent_created`/`agent_updated` for timestamps. New agent cards also record `agent_board`,
  `agent_card`, `agent_column`, and `agent_session` when a session exists. Never overwrite ordinary
  `status`, board column position or checkbox state from agent lifecycle.
- Add `internal/agentboard` for exclusive note creation, exact-column linked-task insertion and
  line-preserving status updates. `crow card create` exposes the first operation headlessly;
  `crow card status` exposes the second with launch-environment defaults. Both commands are routed
  through the executable's headless dispatcher.
- Board creation uses the reviewed content revision and lock guard before note creation and again
  before the board save. Filename collisions use numeric suffixes. A failed board save rolls back
  only the just-created, still-unchanged note. Status updates preserve unrelated YAML/body/line
  endings and recheck locks, retained editor/agent drafts and live modified/conflicted Neovim
  buffers before a revision-checked save.
- Add board-level **New agent session** to the leader New group and command palette. It reuses the
  existing exact-column/zero-column creation flow, commits the note and unchecked wiki-linked card,
  then opens the persistent split. Existing-card **Open agent session** behavior remains intact.
- Lifecycle is actively reported by the agent through the skill/CLI. OSC 7501 continues to drive
  process activity cues only; Crow does not infer `done`, `input_required` or `error` from an idle
  provider and does not claim a metadata write until the CLI succeeds.

## Consequences

- Agent status is durable and monitorable without overloading workflow filtering. Older readers
  treat the new fields as opaque metadata.
- Board line shifts can make an old `agent_card` value stale as an address. This is explicit in the
  skill; resolving the current card requires its note link or refreshed launch context, not a title
  match.
- Two files are involved in creation, so this is rollback-on-failure rather than a claimed atomic
  multi-file transaction. An externally changed new note is preserved rather than deleted during
  rollback.
- Agent CLI writes deliberately fail closed while another editor has unresolved unsaved state. The
  agent must ask the user to resolve that state rather than bypassing the guard.
- Provider launch arguments now include the full skill and explicit paths on fresh launches and
  resume starts. Existing provider permission flags are unchanged. Real-provider authenticated
  behavior remains separate from fake-provider PTY verification.
