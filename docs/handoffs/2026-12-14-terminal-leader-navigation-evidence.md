# Terminal leader navigation — linked boards, Open boards and Apps evidence

Date: 2026-12-14

Status: linked-board shortlist, Open boards switch/close/history and the
eligible Apps rows are implemented in the portable terminal UI; Go behavior
tests, the full race suite, vet, cross-builds and a disposable macOS ARM64 real
PTY pass. Live Obsidian/Obsidian-vault launching and installed-platform
verification remain open.

Scope owner: this slice edits `tui/internal/ui/leader.go`,
`tui/internal/ui/leader_nav.go` (new), `tui/internal/ui/leader_nav_test.go`
(new), `tui/cmd/crow/leader_nav_pty_test.go` (new), the leader action routing in
`tui/internal/ui/actions.go`, and the small `Options`/`Model` fields in
`tui/internal/ui/model.go`. README, help text and the parity audit are updated.
No real note, live launcher, provider, T3 project, URL registration, commit,
push, PR or production workspace was used.

Related contracts:

- [Leader key](../specs/2026-12-01-leader-key.md) — Space `k`, Apps, Open boards
  and stale-target behavior.
- [Leader edit and reveal](../specs/2026-12-02-leader-key-edit-selected-card.md)
  — captured-target revalidation.
- [Leader agent sessions](../specs/2026-12-02-leader-key-agent-sessions.md) —
  `a` remains Apps; T3/join identity is unchanged.
- [Manual T3 handoff](../specs/2026-12-14-manual-t3-handoff.md) — T3 stays
  visible for a selected card with explicit Start/Prepare choices.
- [Terminal leader popup](../specs/2026-12-14-terminal-leader-popup.md),
  [terminal Crow](../specs/2026-12-14-terminal-crow.md) and the
  [TUI-only cutover](../specs/2026-12-14-tui-only-cutover.md).

## Implemented behavior

### Linked board targets (`Space k`)

- A focused workspace card that is itself a marked Kanban board with at least
  one level-two column is the direct target. The source is opened read-only.
- A zero-column board card, a plain note, and an opened board task resolve
  authorized wiki links in their own text (for a task, the task line plus its
  indented content). Link order is preserved and duplicates are removed.
- Ambiguous or missing references are omitted; a target must still be a marked
  board with at least one column. The source file and, for an opened board, the
  current board are never offered.
- One target opens immediately. Several targets open a numbered shortlist
  labelled `Kanban boards` with original board-order numbers and the same
  nine-row page / `0 More boards` overflow as Move. Selecting a row opens only
  that board. No target omits the root `k` row; pressing `k` then closes the
  menu and does not fall through to board movement.
- Before opening, the captured workspace-card or board-task revision is
  re-read from disk and the resolved target set is recomputed. A changed or
  vanished target cancels with `The card changed. Reopen the command menu.`
  Opening never rewrites the note or board.

### Open boards (`Space o`)

- The group is the terminal equivalent of Saved views → Open boards. Numbered
  rows list every persisted open board; selecting one switches to it and
  revalidates that it is still recorded.
- `x` closes the current board, reusing `closeOpenBoard`: it switches to the
  last remaining open board or returns to the workspace. `c` opens a numbered
  submenu that can close any listed board, including a non-current one. Closing
  never deletes the board file.
- `b` retraces the per-window board/workspace history through the existing
  `goBack` path, which restores the earlier view, selection and detail where
  available.
- Rows are omitted when there are no open boards and no history; `x` is shown
  only while a board is current.

### Apps (`Space a`)

- T3 Code remains present for a selected card, with the existing explicit
  Start and track / Prepare draft chooser, completion row when a manual run is
  attached, and refresh row. It is never started by this slice.
- Obsidian is offered only when the focused source resolves to an owning vault
  (nearest enclosing `.obsidian` directory, otherwise the longest connected
  vault) and an installed app can handle `obsidian://`. The URL is
  `obsidian://open?vault=<name>&file=<relative path without extension>`; spaces
  become `%20` and path separators remain readable. A board task opens its
  owning board.
- Open in default editor is offered for an available, unlocked source and uses
  the existing platform opener on the note (workspace card) or owning board
  (board task). It performs no Crow write.
- The Apps group is omitted when there is no focused card. Obsidian and editor
  rows are omitted rather than shown as dead entries when their conditions do
  not hold. Dispatching re-reads the card revision and rechecks the source,
  vault and app availability.

### Validation and platform probe

`systemObsidianAvailable` only inspects installed paths; it never launches the
application. On macOS it checks `/Applications/Obsidian.app` and
`~/Applications/Obsidian.app`. On Linux it checks an `obsidian` executable and
an `obsidian.desktop` entry that advertises `obsidian://`.
`CROW_OBSIDIAN_APP` points the check at a disposable bundle or executable for
isolated tests. `Options.ObsidianAvailable` injects the check in tests.

## Red/green evidence (observed 2026-12-14)

The new helper surface was first added as inert stubs (`leaderBoardTargets`,
`appLeaderItems`, `openBoardsLeaderItems` returning nil) and wired into the
leader. The tests compiled and failed as behavioral assertions:

```text
cd tui && go test ./internal/ui -run 'TestLeader(OpensLinkedBoard|LinkedBoard|BoardShortlist|Apps|OpenBoards)' -count=1
--- FAIL: TestLeaderOpensLinkedBoardFromWorkspaceNote
    leader_nav_test.go:81: the leader did not offer the linked board
--- FAIL: TestLeaderLinkedBoardShortlistExcludesTheCurrentBoard
    leader_nav_test.go:112: the shortlist did not list both linked boards
--- FAIL: TestLeaderLinkedBoardSelectionRevalidatesTheTarget
    leader_nav_test.go:142: no stale-target message was shown: ""
--- FAIL: TestLeaderBoardShortlistRejectsAChangedCardRevision
    leader_nav_test.go:166: the stale menu did not ask the user to reopen it: ""
--- FAIL: TestLeaderAppsOffersVaultObsidianAndDefaultEditor
    leader_nav_test.go:187: Apps did not open as a leader group: mode=0
--- FAIL: TestLeaderAppsOnABoardTaskTargetsTheOwningBoard
    leader_nav_test.go:273: Obsidian URL = []string(nil), want "obsidian://open?vault=001&file=Board"
--- FAIL: TestLeaderOpenBoardsSwitchesClosesAndGoesBack
    leader_nav_test.go:321: Open boards did not open as a leader group: mode=0
```

After implementation, the same selection, the new self-board/zero-column,
non-current close, Obsidian escaping and vanished-source tests, and the full UI
package passed. New coverage:

- linked board from a workspace note, own board with columns, zero-column card
  without links, shortlist ordering and current-board exclusion, and shortlist
  overflow retaining original numbers under `0 More boards`;
- vanished linked target and external workspace revision rejection;
- Apps T3/Obsidian/editor rows, outside-vault omission, unavailable-app
  omission, owning-board behavior, Obsidian URL escaping and a vanished source;
- Open boards switch, close current, close non-current, empty-list return and
  history back, with the board files still present.

Green runs:

```text
cd tui
gofmt -l .                                  # no output
go vet ./...                                # pass
go test ./... -count=1                      # all packages ok
go test -race ./... -count=1                # all packages ok
go test ./internal/ui -count=1 -v           # 203 runs
go test ./cmd/crow -count=1 -v              # 11 runs
GOOS=darwin  GOARCH=arm64 go build -o /tmp/crow-leader-darwin ./cmd/crow
GOOS=linux   GOARCH=arm64 go build -o /tmp/crow-leader-linux-arm64 ./cmd/crow
GOOS=linux   GOARCH=amd64 go build -o /tmp/crow-leader-linux-amd64 ./cmd/crow
                                            # all builds ok
```

## Disposable real-PTY evidence

`TestLeaderNavigationInARealPTY` starts the real `run` entry point inside a
`creack/pty` terminal with a 120×30 `vt` emulator. The fixture is a temporary
vault containing `.obsidian`, `Child A.md`, `Child B.md` and `Parent.md`; the
workspace JSON contains only that parent membership and vault, and
`CROW_OBSIDIAN_APP` points at a disposable regular file so no installed
application is required. `CROW_DISABLE_CAPTURE_URL=1` keeps URL delivery out of
the run.

Observed in the emulator:

- `Space k` showed `Open as Kanban board`, then `Kanban boards` with
  `1  Child A` and `2  Child B`; `2` opened `Child B.md` with `B task` visible
  and `Opened board Child B.md`.
- `Space o` showed the Open boards rows; `b` returned to the workspace with
  `Went back to the previous destination.` and the `Parent` card selected.
- `Space a` showed T3 Code, Obsidian and Open in default editor; Escape closed
  the menu without launching anything.
- The parent note bytes were unchanged after the run.

No installed Obsidian, default editor, T3 provider or live URL handler was
launched.

A rebuilt macOS ARM64 binary (`GOOS=darwin GOARCH=arm64 go build`) was also
driven directly by a stdlib Python `pty` harness at 120×30 with the same
fixture. It observed the Apps rows (`T3 Code`, `Obsidian`, `Open in default
editor`), the linked-board shortlist and `Child B` opening, the Open boards rows
and Go back returning to `Parent`; the parent note SHA-256 was unchanged. The
Apps dismissal check was ambiguous in the Python transcript because the
workspace header stays visible under the popup, so no dismissal claim is made
from that harness; the Go PTY test checks the menu transition.

## Limits and remaining work

- Live `obsidian://` delivery into a registered Obsidian vault was not
  exercised. The URL construction, vault selection and eligibility are covered
  at the model level, and the default probe is non-launching.
- Installed macOS LaunchServices and Linux desktop-handler delivery remain
  platform-installation checks, not portable Go evidence.
- Open boards have no pointer `×` control in the terminal; `Space o x` and the
  `c` submenu are the keyboard equivalents. The persisted list and active board
  still follow the existing workspace JSON behavior on relaunch.
- A locked source omits Open in default editor (matching the native disabled
  state); Obsidian remains available because it is read-only. This is a
  context-filtering choice, not a disabled row.
- The linked-board target check performs one small regular-file read per
  authorized wiki reference when the menu opens. Named pipes and other
  non-regular targets are skipped before reading.
- A full VoiceOver/accessibility and system Reduce Motion/Transparency/Contrast
  pass was not run; the terminal rows use existing plain-text keys, labels and
  the established leader footer.
- No live provider, T3 project, URL registration, commit, push or PR was used.

## Independent verification

The real leader keyboard test passed in Linux ARM64 and AMD64 containers.
Review reproduced a plain Markdown heading incorrectly turning its source note
into a board target. Self-board navigation now requires the Kanban marker,
so ordinary notes still offer their linked boards. The regression, full
macOS race suite, and vet passed.
