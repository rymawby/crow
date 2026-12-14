# 018 — Terminal automation configuration editing

Status: accepted; recorded 2026-12-14.

## Context

The column-automation contract requires an easy way to inspect and edit rules
and script sources, while keeping pending edits non-executable and external
changes behind explicit acknowledgment. The terminal runtime already had
revision-checked drafts for notes, exact-rule acknowledgment, rebinding and a
read-only status surface, but no keyboard path to the rules document or a
script.

## Decision

- Add a read-only `ModeRules` catalog listing ordered rules, stable column
  identities, events, actions, completion behavior, exact script revisions and
  pending acknowledgment state. It is reachable from `Space u r`, the full
  action menu and the palette.
- Edit `rules.yaml` and existing scripts in `$VISUAL`/`$EDITOR` using an
  isolated draft under `drafts/`, not the live source. A save is revision
  checked against the file that was opened; invalid YAML is rejected before any
  write. A retained draft is never silently replaced and can be discarded
  explicitly.
- A save made inside Crow never acknowledges its own new revision. The affected
  rules remain skipped until the user explicitly acknowledges the exact new
  rules and script revisions. Saving dispatches no event and starts no process.
- Script editing is limited to files inside the configured automation folder,
  even when a rule references an outside path. A folder-relative script name is
  resolved against that folder for display, editing and dispatch-pause matching;
  the direct executor now applies the same resolution.
- Keep the split editor/interactive terminal and visual
  create/assign/enable/reorder controls as later work rather than weakening the
  explicit-approval boundary.

## Consequences

Rules and existing scripts are editable from the keyboard without production
state or implicit execution. The YAML document is the configuration surface for
assignment, enabled state and ordering until a dedicated visual surface exists.
A script outside the automation folder remains visible but must be edited
outside Crow. The external editor suspends the TUI rather than presenting the
requested split panel.

## Amendment 2026-12-14 — split script editor and interactive shell

The requested split panel now exists for scripts. `Enter`/`s` on a referenced
script opens an in-app plaintext buffer beside a terminal pane. Opening the
split reads bytes only. The terminal pane starts `$SHELL` only after an explicit
`ctrl+t`, with no command arguments and the automation folder as its working
directory; the configured script is never passed to it. `ctrl+s` reuses
`SaveAutomationScript` and therefore keeps the exact script and rules revision
checks, never acknowledges the new revision and never dispatches. A dirty buffer
requires explicit discard confirmation.

`rules.yaml` keeps the isolated external-editor path from the original decision,
because the versioned YAML remains the full assignment/ordering surface. The
`TerminalOptions.ReadyImmediately` option was added to the shared PTY host for
the shell only: a plain shell emits no provider readiness marker, and waiting for
one left live input blocked. Provider terminals keep their existing readiness
sequence.

This preserves the boundary in the original decision rather than weakening it:
the split editor and shell cannot acknowledge, enable or run a script.

## Amendment 2026-12-14 — keyboard assign, enable and reorder controls

The remaining column-level controls now live in `ModeRules` instead of a new
screen. `t`, `J`/`K` and `c` open an explicit confirmation for enable/disable,
one-position reordering and column assignment. The chooser offers Inbox, the
fixed workspace columns and the columns of locally known readable marked
boards; board choices are checked against the reviewed board revision.

Edits use a host API that requires the exact `rules.yaml` revision the screen
displayed and applies targeted YAML-node rewrites. Comments, unknown fields and
unrelated rules are preserved. Reordering swaps the two moved rules' sequence
positions; rules that already carry explicit `order` values are updated to their
new positions, while rules using the default file position are untouched.
Assignment records a stable `column`, `columnName` and `scope`.

A missing script referenced inside the automation folder can now be created
from the existing split editor. Creation is not a general file write: it
requires the exact reviewed rules revision, an active reference to the path and
that the path stay inside the automation folder, and it uses exclusive create so
an existing file is a conflict. The created file is not executable
configuration until acknowledgment.

No control acknowledges its own result. Saving a toggle, reorder, assignment or
new script leaves affected rules **Skipped** until the user explicitly
acknowledges the exact new rules and script revisions, and it never dispatches
an event or starts a process. This keeps the original approval boundary rather
than making the visual surface a permission shortcut.
