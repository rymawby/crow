# Terminal T3 payload selection and composition evidence

Date: 2026-12-14

Status: explicit Text, Link and Full rendered text payload selection, authorized
link choice, and joined-prompt composition are implemented in the portable
terminal UI. Go behavior tests, the race suite, vet, cross-builds and a
disposable macOS ARM64 real PTY with a stub T3 executable passed. No live T3
project, provider, Obsidian delivery or attachment ingress was used.

Scope owner: this slice edits `tui/internal/handoff/payload.go` and
`payload_test.go` (new), the T3 action and payload-source routing in
`tui/internal/ui/t3.go`, small `Model` fields in `tui/internal/ui/model.go`,
the manual-start join boundary in `tui/internal/host/manual.go`,
`tui/internal/ui/t3_payload_test.go` (new),
`tui/cmd/crow/t3_payload_pty_test.go` (new), and the parity/README/architecture
notes. No production note, workspace, project catalog or registered handler was
used, and nothing was committed, pushed or opened as a PR.

Related contracts:

- [Leader key](../specs/2026-12-01-leader-key.md) — payload table, link
  eligibility and the File-omission decision.
- [Leader agent sessions](../specs/2026-12-02-leader-key-agent-sessions.md) —
  join order, T3 composition, the 8,000-unit draft limit and consumption.
- [Board joined items](../specs/2026-12-08-board-joined-items.md) and
  [joined prompt insertion](../specs/2026-12-08-joined-prompt-insertion.md) —
  stored snapshots, `{title}` expansion and restore order.
- [Manual T3 handoff](../specs/2026-12-14-manual-t3-handoff.md) — Start and
  track versus Prepare draft, originating-task tracking and stale checks.
- [Terminal leader popup](../specs/2026-12-14-terminal-leader-popup.md),
  [terminal Crow](../specs/2026-12-14-terminal-crow.md) and the
  [TUI-only cutover](../specs/2026-12-14-tui-only-cutover.md).

## Implemented behavior

### Payload chooser

`Space a t s` or `Space a t d` now opens an explicit payload chooser before the
project chooser. The rows are built for the current selection and omit anything
that cannot be produced:

- **Text** — the raw Markdown of the workspace note or note-linked board task,
  or the selected task block including its indented content. Front matter is
  preserved.
- **Link** — present only when at least one authorized target resolves.
- **Full rendered text** — front matter and fence markers are removed, headings,
  quotes, bullets and checkboxes are simplified, ordinary links keep their label
  and target, and an authorized wiki embed is expanded one level. Missing or
  unauthorized embeds remain their label.
- **File** is never offered. The supported T3 prompt link and CLI have no
  attachment parameter, and this slice invents no attachment path.

Choosing a payload does not start or open anything. Text and Full rendered text
go straight to the project chooser. Link opens a second explicit chooser.

### Authorized links

The link chooser offers, in order, the card’s `source_url` as **Original
source**, the note as **Source file**, **Obsidian location** when an authorized
vault resolves, and each non-embed wiki-linked note by name. Duplicate paths
are omitted and a note never offers itself. A plain board task exposes only the
authorized notes named in its task block; a task that is exactly a wiki link is
treated as that note and exposes the note’s source/file/vault/linked-note
choices.

Selecting a link stores exactly that value; the project chooser still follows,
and only its selection may submit. The value prefers an `obsidian://` location
for linked notes and falls back to a `file://` URL. Original source values are
HTTP(S) only because the projection already rejects other schemes.

### Joins, order and submission boundaries

The composed text is always the pending joins in order, blank line, then the
selected payload. `{title}` expands once at composition time from the payload’s
displayed title; stored snapshots stay verbatim. A board task that links a note
uses the note’s text, title and joins while the run and indicator stay keyed to
the originating board task and board revision.

- **Start and track** submits once through the supported CLI. Included joins
  are consumed in the same workspace mutation that records the confirmed run,
  and a one-shot restore album is recorded. A failed or uncertain launch
  consumes nothing. If the workspace write fails, the run and consumption stay
  session-only and the existing non-durable warning is shown.
- **Prepare draft** builds one unsent `t3code://new` link. Joins are consumed
  only after the opener accepts the link. A failed or cancelled open keeps the
  joins and has no other side effect. The 8,000 UTF-16-unit limit still rejects
  an oversized composed draft without truncation.
- Choosing a mode, payload, link or project never submits. Escape cancels the
  chooser with no durable change. The original note or board is only read.

### Stale selection

The payload source is re-read before the project dispatch. The payload identity,
its content revision and the tracking identity must still match the values
captured when the chooser opened; otherwise the start or draft is refused with
`The card changed or is unavailable. Reopen the command menu.` Start still
revalidates the tracking target immediately before launch. A changed workspace
note now also compares its captured revision before a manual start.

## Red/green evidence (observed 2026-12-14)

### Domain red

`tui/internal/handoff/payload_test.go` was written first. The first run failed
to compile because `PayloadChoice`, `LinkChoice`, `LinkChoices`, `PayloadChoices`,
`RenderedText` and `PayloadSelection` did not exist:

```text
internal/handoff/payload_test.go:9:27: undefined: PayloadChoice
internal/handoff/payload_test.go:17:27: undefined: LinkChoice
internal/handoff/payload_test.go:26:11: undefined: LinkChoices
...
FAIL	crow/tui/internal/handoff [build failed]
```

Inert stubs were then added and the same tests produced behavioral failures:

```text
--- FAIL: TestPayloadChoicesOfferTextLinkAndRenderedTextOnly
    payload_test.go:34: payload choices = []
--- FAIL: TestLinkChoicesOnlyOfferResolvableTargetsInOrder
    payload_test.go:72: link labels = []
--- FAIL: TestRenderedTextStripsFrontMatterSimplifiesLinksAndExpandsResolvedEmbeds
    payload_test.go:135: rendered text is missing "the docs (https://example.com/docs)"
--- FAIL: TestRenderedTextRespectsFragmentsAndOnlyExpandsTopLevelEmbeds
    payload_test.go:163: fragment embed was not expanded at the top level
--- FAIL: TestPayloadSelectionProducesOnlyTheChosenText
    payload_test.go:172: text payload = "" <nil>
```

### UI red

The new UI tests ran against the previous mode→project flow and failed as
behavioral assertions before the payload step existed:

```text
--- FAIL: TestUIT3PayloadChoicesGateStartAndComposeJoinedTextOnce
    t3_payload_test.go:137: payload rows are missing "t3-payload:startAndTrack:text": [t3-project:startAndTrack:p1]
--- FAIL: TestUIT3LinkPayloadRequiresAnExplicitAuthorizedChoice
    t3_payload_test.go:213: the Link payload was not routed
--- FAIL: TestUIT3ChoiceCancellationNeverSubmits
    t3_payload_test.go:269: the Link payload was not routed
--- FAIL: TestUIT3DraftConsumesJoinsOnlyAfterDeliveryAndPreservesThemOnFailure
    t3_payload_test.go:296: the Text payload was not routed
--- FAIL: TestUIT3StartRejectsARevisionChangeAfterThePayloadChooser
    t3_payload_test.go:350: payload was not routed
--- FAIL: TestUIT3LinkedNoteBoardTaskSendsTheNoteButTracksTheTask
    t3_payload_test.go:409: payload was not routed
```

The first PTY attempt exposed a harness deadlock (the `vt` emulator’s response
pipe was never drained), and the next two runs corrected fixture expectations
for the launcher’s existing outer `TrimSpace` and for consumed joins not being
resent. Those were test-harness failures, not implementation red; no
implementation-red claim is made for the PTY.

### Green

```text
cd tui
gofmt -l .                                  # no output
go vet ./...                                # pass
go test ./... -count=1                      # all packages ok
go test -race ./... -count=1                # all packages ok
GOOS=darwin  GOARCH=arm64 go build -o /tmp/crow-t3payload-darwin ./cmd/crow
GOOS=linux   GOARCH=arm64 go build -o /tmp/crow-t3payload-linux-arm64 ./cmd/crow
GOOS=linux   GOARCH=amd64 go build -o /tmp/crow-t3payload-linux-amd64 ./cmd/crow
                                             # all builds ok
go test ./cmd/crow -run TestT3PayloadSelectionInARealPTY -count=1 -v
                                             # pass
```

New coverage:

- payload choices in Text, Link, Full rendered text order with File absent, and
  linkless or empty-source omission;
- link row order, sequential keys, empty-value omission, board label and linked
  notes with duplicate/unresolved omission;
- rendered-text front-matter removal, link simplification, resolved and missing
  embeds, checkbox/bullet/emphasis/code simplification, fragment handling and
  one-level embed expansion;
- payload selection error for a missing link or an unsupported File transport;
- mode → payload → project gating, exact join-prefix-plus-payload composition,
  one launch, join consumption and restore recording, and unchanged note bytes;
- explicit Link chooser, authorized value matching and no launch from choosing
  the payload or link;
- Escape cancellation leaving no run and no consumed join;
- draft composition, consumption only after delivery, and preservation on a
  failed opener;
- stale workspace revision after the payload chooser refusing the launch and
  keeping the joins;
- a failed launch recording no run, consuming no joins and showing no indicator;
- a note-linked board task sending the linked note and note joins while tracking
  the task key, title and board revision;
- the real PTY flow described below.

## Disposable real-PTY evidence

`TestT3PayloadSelectionInARealPTY` starts the real `run` entry point inside a
`creack/pty` terminal with a 120×30 `vt` emulator. The fixture is a temporary
workspace note with a joined prompt and a temporary T3 project catalog. The
`CROW_T3_CLI_PATH` executable is a disposable shell script: it reads the
composed prompt from stdin, writes it to a temporary file and returns a fixed
thread id; `thread show` reports a non-terminal waiting thread. No live T3
binary or provider is invoked.

Observed in the emulator:

- `Space a t s` showed Text, Link and Full rendered text and no File row.
- Enter on Text then Enter on the project reported `T3 Code started`, showed
  `T3 in progress` on the card, and wrote
  `Prompt for Fixture.\n\n<raw note Markdown>` to the stub.
- The saved workspace consumed the joined prompt, recorded one restore album
  and stored the returned thread id. The note bytes were unchanged.
- `Space a t c` stopped tracking and removed the indicator.
- A second `Space a t s` then `r` selected Full rendered text; the stub received
  the join-free rendered text (`Fixture\n\nBody line.`), confirming that the
  consumed batch was not silently resent.
- After a second explicit completion, `Space a t s` then `l` opened the link
  chooser, `Source file` was selected explicitly, and the stub received that
  note’s `file://` URL.

## Limits and remaining work

- No live T3 Code project, CLI, provider or thread was contacted. The CLI
  boundary and composition are covered with a stub executable only.
- No attachment ingress exists or was invented; File is intentionally absent.
- A Crow card URL is not offered because no registered Crow resolver exists.
  Obsidian location URLs are constructed but not delivered; no installed
  Obsidian or Linux handler was exercised.
- Full rendered text is the card-readable projection, not a full Markdown
  renderer: fences are dropped, HTML/tables stay as text, and only authorized
  wiki embeds expand, one level deep. Remote embeds are never fetched.
- A plain board task offers only linked-note links, matching the native
  read identity. A note/workspace payload offers source, file, Obsidian and
  linked-note links.
- The system opener for `t3code://new` drafts was not exercised. Draft
  consumption is verified with an injected opener; a real platform delivery
  remains a separate check.
- Restore joined prompts is the existing palette/context action and was not
  separately exercised in the PTY. Ordering and album recording are covered at
  the model and UI levels.
- The launcher trims leading and trailing whitespace from the composed prompt
  before sending, matching existing behavior. Interior order, blank-line
  separation and raw note bytes are preserved.
- The PTY ran on macOS ARM64 only. Linux PTY delivery, live provider sessions,
  accessibility/VoiceOver and native Swift parity were not part of this slice.
- Start revalidates immediately before launch, but the existing check-to-exec
  window remains: an external writer could change the source between the final
  read and the CLI process reading stdin.

## Independent verification

The real terminal payload test passed on Linux ARM64 and AMD64 with the stub
T3 CLI. Review reproduced an acknowledged draft handoff losing its join
consumption when another process saved a new join first. Consumption now
updates the latest workspace under its lock and leaves later joins pending.
A failed update reports the recovery state instead of overriding it with a
success message. The regression, full macOS Go race suite and vet passed.
