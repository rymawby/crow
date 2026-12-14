# 020 — Duplicate-heading automation bindings

Status: accepted; recorded 2026-12-15.

## Context

Board-column automation selectors are revision-scoped source line indices
(`board:<path>#<column id>`). Rules also recorded the heading name, but Obsidian
Kanban columns have no durable identity beyond their heading. When two columns
share a heading, an external shift could move a different identical heading onto
the old line number. The binding review then classified the rule as current and
dispatch could run the rule against the wrong column.

The [column automations contract](../specs/2026-12-04-column-automations.md)
requires duplicate names to identify distinct targets and requires a paused
binding with rebind when external change prevents unique resolution. The
[terminal binding evidence](../handoffs/2026-12-14-terminal-binding-rebind-evidence.md)
recorded the remaining same-title gap.

## Decision

- Extend the version 1 rule document with optional `columnOccurrence` and
  `columnOccurrences`. They are the 1-based occurrence of the bound heading
  among identically named headings, and how many such headings existed at bind
  time. The pair is a bounded fingerprint, not a durable column identity.
- Write the pair only through an explicit column assignment or an explicit
  rebind, using the same revision-checked YAML node edit as other rule controls.
  No dispatch, observation, acknowledgment, status or plain review writes it.
- Treat a binding with a complete pair as current only when both values match
  the column on the selector. A same-title mismatch is **shifted** when the
  duplicate count is unchanged and exactly one column holds the recorded
  occurrence; otherwise it is **ambiguous** with no suggestion.
- Treat a rule without the pair that binds one of several identically named
  headings as **ambiguous**. Older unique-heading bindings stay current. This is
  a deliberate conservative pause: line index plus title cannot prove which
  duplicate the user meant.
- Pauses reuse the existing binding `PendingChange` path, so a matching event is
  recorded **Skipped**. Review, assignment and rebinding still enable, claim,
  dispatch and run nothing. An already-enabled acknowledgment is carried only
  for the exact resulting rules revision.
- Do not store card content as part of the fingerprint: cards move and change
  as part of normal use, so a content hash would pause automation constantly.

## Consequences

A same-title shift or replacement that changes the duplicate layout now pauses
and demands an explicit choice instead of dispatching against the reachable
column. Older duplicate-heading rules need one explicit review before they run
again, while unique-heading rules keep working unchanged. Assignment through the
rules screen records the pair, so a freshly assigned duplicate does not
immediately pause.

The guarantee is bounded. Swapping two identically named columns while
preserving the occurrence and total count is indistinguishable from the selector
and heading; detecting it would need stable content identity that the board
model does not provide. The fingerprint is also not a substitute for the generic
`safeio` revision check against non-cooperating writers.
