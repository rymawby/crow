# 010 — URL capture, Inbox, column automations and Linkage

Status: accepted; recorded 2026-12-06.

## Context

Crow now accepts cards from agents and launchers through `crow://add-card`, keeps them in a dedicated Inbox, files them into workspace or Obsidian destinations, and runs deterministic column actions. It also takes over external `linkage://` references and imports standalone Linkage history. These features cross workspace membership, board-file writes, plaintext configuration, external processes and a third-party app (T3 Code).

## Decision

- Every accepted `crow://add-card` capture lands in Inbox. Board/column URL routing is rejected with a diagnostic. A title-only capture is valid. A Linkage `open` reference is parsed without opening its target; valid-but-unavailable targets retain their reference and need a supplied title.
- `requestId` is a case-sensitive, workspace-scoped idempotency key. Crow stores the decoded payload with the Inbox row, reserves the id before commit, releases it on cancellation, and rolls back the reservation if the workspace write fails. A repeated id after filing or removal returns the original state without another Inbox row.
- Inbox items persist in workspace JSON beside Linkage references, origins and request associations. Older workspaces decode with an empty Inbox. Filing to the workspace creates or reuses a backing Markdown note and registers normal membership; filing to an Obsidian board uses the existing guarded task insertion. Inbox history survives later moves or removal.
- Column automation rules are versioned YAML in the configured scripts folder. Rules bind to stable column identities (`inbox`, `workflow:<status>`, or `board:<path>#<column id>`) rather than display names. Shell scripts receive versioned event JSON on standard input and run with their configured interpreter. A script exit and manual task completion are separate outcomes.
- Acknowledged rules and script revisions live in workspace state. External edits are compared by content revision; the changed revision pauses affected rules, produces Skipped records at dispatch time, and supplies no executable configuration until acknowledged. Acknowledging an invalid rules file is refused.
- Dispatch is deterministic in configured order. Shell steps wait for exit. A confirmed T3 launch continues to the next rule immediately. Failures are recorded and do not stop later rules. One active execution per card/rule blocks a duplicate; marking complete allows an immediate rerun with current settings.
- Linkage history import is read-only and repeat-safe. It preserves UUIDs, loops and hotkey preferences and merges by UUID, keeping newer entries. Crow registers `linkage` alongside `crow` so old links continue to resolve.
- T3 automation uses T3 Code’s supported CLI (`t3 thread start --json`, `t3 thread show --json`), not a deep link. Crow resolves the catalog project path/id, passes optional provider/model bindings, records the returned thread and run ids, and polls terminal status to clear the movement guard. `t3code://new` remains the manual draft link only.

## Consequences

Inbox and automation state belong to workspace JSON; Markdown remains authoritative for card content. Filing is the only point that makes destination Added and Inbox Removed events eligible, and a failed destination write leaves the active Inbox row intact. Native visual verification of the Inbox and Space-menu surfaces still requires an interactive WindowServer session; the implementation exposes menu-accessible Inbox filing and acknowledgment for keyboard operation. The CLI must be installed and the T3 server reachable; an unavailable CLI or rejected project is recorded as a failed action without retry.
