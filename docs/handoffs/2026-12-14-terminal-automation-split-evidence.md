# Terminal split script editor and interactive shell — evidence

Status: implemented and verified on macOS ARM64 with disposable fixtures. The
selected rule's plaintext script opens in an in-app split editor beside a
separately started interactive shell. The visual rule assign/enable/reorder
surface and creating a missing script inside Crow remain open.

Superseded 2026-12-14: the later [rule controls
evidence](2026-12-14-terminal-rule-controls-evidence.md) adds keyboard
assignment, enable/disable, reordering and missing-script creation through this
same guarded split editor. The split-editor limits below still apply.

Date: 2026-12-14

Related: [TUI-only cutover](../specs/2026-12-14-tui-only-cutover.md),
[column automations](../specs/2026-12-04-column-automations.md),
[ADR 018](../adr/018-terminal-automation-configuration-editing.md),
[terminal automation configuration evidence](2026-12-14-terminal-automation-config-evidence.md),
and [terminal parity audit](../TERMINAL-PARITY.md).

## Delivered paths

- [`tui/internal/ui/script_editor.go`](../../tui/internal/ui/script_editor.go)
  — `ModeScriptSplit`, the reviewed script buffer and the shell host. `Enter`
  or `s` on [`ModeRules`](../../tui/internal/ui/rules.go) opens the selected
  script here. The buffer supports insertion, newline, backspace, delete,
  arrows, Home/End, page moves and scrolling. `ctrl+s` saves, `ctrl+t` starts
  the shell, `ctrl+g`/`Tab` swaps focus and `ctrl+\` closes.
- [`tui/internal/agents/host.go`](../../tui/internal/agents/host.go) —
  `TerminalOptions.ReadyImmediately`. A plain interactive shell emits no
  provider bracketed-paste readiness marker, so the host now marks it ready as
  soon as the PTY exists instead of leaving input blocked and timing the live
  shell out. Provider terminals keep the existing readiness sequence.
- [`tui/internal/host/automation_config.go`](../../tui/internal/host/automation_config.go)
  — `RuleCatalog.Folder` exposes the automation folder the executor already
  uses, so the shell starts in the same working directory.
- [`tui/internal/ui/model.go`](../../tui/internal/ui/model.go) and
  [`render.go`](../../tui/internal/ui/render.go) — mode routing, the shell
  tick and the split screen. While the shell owns focus, `ctrl+c` is forwarded
  to the shell instead of quitting Crow.

## Boundaries preserved

- Opening the split reads the exact script bytes into memory. It starts no
  process, acknowledges no revision, dispatches no event and creates no draft
  file.
- The shell starts only from an explicit `ctrl+t`. It is launched with no
  command arguments. The configured script path is never passed to it, so
  typing in the shell is strictly the user's own input. The shell's working
  directory is the automation folder.
- `ctrl+s` reuses `Host.SaveAutomationScript`: the exact reviewed script
  revision and rules revision must still match, the file must remain inside the
  automation folder and still be referenced by the reviewed rules. A save never
  acknowledges the new revision, never dispatches and never runs anything.
- A save conflict keeps the local buffer and the external file. A dirty buffer
  is never discarded without an explicit confirmation; cancelling the
  confirmation returns to the buffer.
- Scripts outside the automation folder stay visible in `ModeRules` but do not
  open in the split editor. Missing scripts still require the user to create
  them outside Crow or change the rule; creating a missing script inside Crow is
  later work.
- `rules.yaml` keeps the isolated `$VISUAL`/`$EDITOR` path with its own
  revision check, so the external-editor path remains where it is appropriate.

## Observed red before implementation

The behavior tests were added first. They failed to build against the intended
API:

```text
internal/agents/host_test.go:126:49: unknown field ReadyImmediately in struct literal of type TerminalOptions
FAIL	crow/tui/internal/agents [build failed]
internal/ui/script_editor_test.go:84:19: undefined: ModeScriptSplit
internal/ui/script_editor_test.go:84:44: model.script undefined (type *Model has no field or method script)
internal/ui/script_editor_test.go:246:27: undefined: scriptTerminalFocus
FAIL	crow/tui/internal/ui [build failed]
```

After the first implementation, the save test exposed that `End`/`Enter`
inserted the line inside the script rather than appending at the buffered
cursor; the test was corrected to assert the editor's actual insert-at-cursor
behavior.

## Green verification

```text
cd tui
gofmt -l internal/automation internal/host internal/ui internal/agents cmd/crow platform   # no output
go vet ./...                                                                              # pass
go test ./... -count=1                                                                     # all packages ok
go test -race ./internal/ui ./internal/agents ./internal/host -count=1                     # all packages ok
GOOS=linux GOARCH=amd64 go build ./... && GOOS=darwin GOARCH=arm64 go build ./...          # cross-build-ok
```

New behavior tests cover: opening the split without a shell, file write,
acknowledgment or dispatch; editing and saving a script with the new revision
left pending; CRLF line-ending preservation; a save conflict that keeps the
local buffer and the external file; explicit shell start with the automation
folder as cwd and no Crow command; typed shell input remaining user input
(`ctrl+c` included); refusing a script outside the folder; confirmation before
discarding a dirty buffer; and the 32×14 layout. A real PTY unit test also runs
`/bin/sh` through the immediate-readiness terminal host.

## Disposable terminal evidence

```text
go test ./cmd/crow -run 'TestRuleAndScriptEditingInARealPTY|TestRuleReviewFitsNarrowPTY' -count=1 -v
--- PASS: TestRuleAndScriptEditingInARealPTY (1.00s)
--- PASS: TestRuleReviewFitsNarrowPTY (0.83s)
```

The 120×30 run used a temporary workspace, `rules.yaml`, an `inbox.sh` marker
fixture and a temporary `$EDITOR` for `rules.yaml`. It opened `Space u r`,
opened the split with `Enter`, inserted a line, saved with `ctrl+s`, observed
**Saved inbox.sh**, started `/bin/sh` with `ctrl+t`, ran `printf 'pty-shell-ok'`
inside that shell and observed the output, acknowledged the exact new script
and rules revisions, saved `rules.yaml` through the external editor, and quit.
The marker script never ran, the rules edit was not silently acknowledged and
the persisted workspace had no runs.

The 32×14 run opened the split, rendered the script buffer and the
**Terminal: not started** hint within 14 lines, and created no script, shell or
run.

## Remaining work and honest limits

- The shell is process-local to the split screen: closing the split stops it.
  Its scrollback is not persisted and does not survive relaunch.
- Unsaved split buffers are in memory only. They survive mode changes but not
  a Crow quit; there is no durable sidecar for this editor like the agent draft
  recovery path.
- The shell inherits the user's environment and shell startup files and is not
  sandboxed. It is an ordinary user shell, deliberately started, and Crow does
  not inject the configured script or any automation fields into it.
- The visual create/assign/enable/reorder surface and creating a missing script
  inside Crow remain open. Rules are still assigned and ordered through the
  documented versioned YAML.

Superseded 2026-12-14: the later [rule controls
evidence](2026-12-14-terminal-rule-controls-evidence.md) adds keyboard
assignment, enable/disable, reordering and missing-script creation. The shell
and unsaved-buffer limits above remain.
- No Linux PTY run was made for this slice; the platform-independent Go, race,
  vet and cross-build checks passed.
- No production workspace, note, script, provider, T3 project or installation
  was used or changed. Nothing was committed, pushed or opened as a PR.

## Independent verification

The real split editor and narrow-review terminal tests passed in Linux ARM64
and AMD64 containers. Review reproduced Ctrl+C quitting Crow with an unsaved
script. The quit shortcut now opens the same explicit discard confirmation as
Escape when the buffer is dirty. Repeating Ctrl+C cannot bypass it. Ctrl+C
still goes to the shell when the shell pane has focus.
