# 034 — Provisional board intake and explicit implementation completion

Status: accepted for the in-progress [agent-led intake feature](../specs/2026-12-21-agent-led-card-session-intake.md); recorded 2026-12-21. Extends [ADR 030](030-agent-board-skill-and-lifecycle.md).

## Context

A board-level conversation needs an agent to interpret the request before a title, column and linked note can be chosen. Existing sessions are created against a note path before the provider starts. Board task line identifiers shift when Markdown changes, and card creation and completion cross independent files and process boundaries.

## Decision

- Permit a detached, agent-only provisional session, with a durable request and temporary identity. The host records initial prompt delivery state and treats interrupted delivery as uncertain rather than replaying automatically. The original provider environment is a launch snapshot; agents use a guarded context command to discover the associated note and identity.
- A private host-root claim binds each provisional identity to one creation operation and journal. Creation uses a reviewed board revision and exact column occurrence; retries of the same completed operation reuse its result. Uncertain creation fails closed. On association the host retains a provisional alias and binds the same session to `note:<canonical path>`; existing note-keyed sessions retain their behavior.
- The embedded board skill directs the agent to create and document a card from the user's request. File operations remain guarded; skill guidance is not a write-safety boundary. `agent_status` remains separate from workflow `status` and does not itself move cards.
- An explicit `crow card complete` operation records an implementation result and moves the uniquely linked task to a unique existing Done column. It is not triggered by provider idleness or a completed spec. The note and board writes are separately durable, with partial failures reported. Board writes fail closed when legacy line-keyed state cannot safely be remapped.

## Consequences and limits

- Cross-file creation is not an atomic transaction. An interrupted `creating` journal may require manual reconciliation; uncertain provider delivery cannot be automatically replayed. The implementation must not claim otherwise.
- The first request, journal and provider transcript are retained locally in private Crow-owned session state. An agent's interpretation, title, note content, tool usage and decisions remain model-dependent.
- The working folder before a project is identified defaults to the board directory; users and agents must not infer project authority from that choice. Follow-up work is needed for a clear project selection path, user-facing reconciliation of uncertain operations and safe title correction.
- Actual-provider behavior and the optional `twg` Jira adapter require independent verification; fake-provider tests alone do not demonstrate model compliance or a third-party integration.
