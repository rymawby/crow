# Terminal wiki-link navigation evidence

Date: 2026-12-14

Related: [terminal Crow spec](../specs/2026-12-14-terminal-crow.md), [product spec](../../SPEC.md) §§14–15, [terminal parity audit](../TERMINAL-PARITY.md).

## Scope and result

The terminal now resolves an ambiguous wiki link by an explicit chooser instead of
requiring a hand-written path-qualified link. Choices are limited to the same
authorized candidates the resolver already uses, keep origin-vault precedence,
and are ordered by full path so the same ambiguity produces the same list. Each
choice shows a path relative to its most specific authorized vault, or the full
path when no vault encloses it.

Explicit heading and `^block` fragments now navigate after the target opens:

- A linked Markdown note scrolls to the heading or block line inside the focused
  note detail.
- A linked Obsidian board focuses the matching column for a heading, or the card
  whose block contains the heading/block marker.
- A link to the currently open board fragment, or a local `[[#Heading]]` link,
  changes focus without reopening or rewriting the source.

Back restores the previous view, workspace card selection, board card selection
and an open note/board-card detail together with its scroll position. Opening a
board no longer resets the workspace selection, so Escape also returns to the
same workspace card. Duplicate column headings keep their ordered identity.

No note or board was rewritten during navigation. The chooser and fragment
navigation only read authorized Markdown.

## Test-first red evidence (observed)

New UI behavior tests were written first. Before implementation:

```text
cd tui
go test ./internal/ui -run 'TestAmbiguousLinkChooser|TestHeadingAndBlockFragments|TestLinkedBoardFragments|TestBackRestores' -count=1
--- FAIL: TestAmbiguousLinkChooserOffersStableAuthorizedChoices
    link_navigation_test.go:37: Enter did not open an ambiguity chooser
--- FAIL: TestAmbiguousLinkChooserCancelsWithoutOpening
    link_navigation_test.go:85: escape closed the links list instead of cancelling the chooser: mode=1
--- FAIL: TestHeadingAndBlockFragmentsScrollTheFocusedNote
    link_navigation_test.go:111: heading navigation left the target note at the top
--- FAIL: TestLinkedBoardFragmentsFocusTheHeadingAndBlock
    link_navigation_test.go:153: heading fragment selection = {Col:0 Row:0}, want the Target column
--- FAIL: TestBackRestoresTheFocusedNoteAfterLinkNavigation
    link_navigation_test.go:196: screen=0 mode=0, want the focused source detail
--- FAIL: TestBackRestoresBoardFocusAfterLinkedBoardNavigation
    link_navigation_test.go:231: mode=0 detail=(*ui.detailState)(nil), want the source card detail
```

Implementation is in `internal/vaults` (candidate lists and `FragmentLine`),
`internal/markdown` (`LocateBoardFragment`), and `internal/ui` (chooser state,
fragment navigation, history restoration, rendering).

## Green verification (observed)

```text
cd tui
gofmt -l .                                  # no output
go vet ./...                                # pass
go test ./... -count=1                      # pass, every package
go test -race ./... -count=1                # pass, every package
GOOS=linux GOARCH=amd64 go build -o ... ./cmd/crow
GOOS=darwin GOARCH=arm64 go build -o ... ./cmd/crow
```

Focused behavior tests:

- `TestAmbiguousLinkChooserOffersStableAuthorizedChoices` (stable alpha/zeta
  order, unauthorized note excluded, first and second choices open, cancelling
  and reopening keeps order).
- `TestAmbiguousLinkChooserCancelsWithoutOpening`.
- `TestHeadingAndBlockFragmentsScrollTheFocusedNote` (heading and `^block`,
  message and visible content, source unchanged).
- `TestLocalNoteFragmentUsesTheFocusedNote` (local `[[#Heading]]` stays in the
  focused note and scrolls to the section).
- `TestLinkedBoardFragmentsFocusTheHeadingAndBlock` (column heading and block
  card).
- `TestBackRestoresTheFocusedNoteAfterLinkNavigation` (view, workspace
  selection, note detail and scroll).
- `TestBackRestoresBoardFocusAfterLinkedBoardNavigation` (source board, card
  selection and board-card detail).
- `internal/vaults`: `TestAmbiguousCandidatesKeepPrecedenceAndStableOrder`,
  `TestFragmentLineLocatesHeadingsAndBlocks`.
- `internal/markdown`: `TestLocateBoardFragmentFindsColumnsCardsAndBlocks`
  (columns, cards, nested headings, fenced headings/blocks ignored).

## Real PTY evidence (observed on macOS ARM64)

A stdlib Python `pty` harness built `/private/var/folders/.../crow-linknav` from
this tree and used disposable Markdown, board and workspace JSON files under a
temporary directory. It checked the redrawn frame after each key sequence:

```text
PASS ambiguity chooser
PASS ambiguity order
PASS ambiguity first choice
PASS narrow ambiguity chooser
PASS note heading fragment
PASS note block fragment
PASS board heading fragment
PASS board block fragment
PASS back restores source detail
```

The narrow run used 32×14 and still showed `alpha/Note.md` and `zeta/Note.md`
distinctly. The normal run used 120×30. The Back check opened a linked board from
a note detail, ran palette `Go Back`, and observed the source note detail again.

## Precise limitations

- Fragment navigation addresses headings by title and blocks by `^id` marker. A
  duplicate heading inside one board resolves to the first occurrence in source
  order; there is no separate fragment-ambiguity chooser.
- A heading or block inside a card focuses that card. It does not scroll inside
  the card body, because board cards are the terminal's focus unit.
- A fragment inside a board's fenced content is ignored. Note fragments use the
  same heading/block matching as the existing excerpt path. A missing fragment
  opens the target and reports that the fragment was not found; it never
  rewrites the target.
- The chooser is per activation. Crow does not persist a chosen path back into
  the authored wiki link, so the same ambiguity returns next time.
- A candidate outside every authorized vault uses its full path. At narrow
  widths a very long full path can be visually truncated, though the stable
  order and the selected path are unaffected.
- If an active board filter hides the fragment's card, the board opens at the
  matching column but the hidden card cannot be focused until the filter is
  cleared.
- Independent PTY checks at 40×14 passed on macOS ARM64 and Linux ARM64/AMD64.
  Each showed both authorized candidates, opened the second by number, and
  scrolled to the requested heading. The wider board-fragment PTY cases were
  exercised on macOS ARM64.
- The actual Obsidian plugin round trip was not exercised. Navigation reads the
  same Markdown shapes the existing parser and board tests use.

Independent review reproduced Back losing the source task after a board-to-note
link. The regression now passes with the original board-task detail and selection
restored. The full macOS race suite and vet passed after the fix.
