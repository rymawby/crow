# Feature: Bracketed paste in terminal text fields

Status: implemented and verified with Go behavior tests and a real PTY fixture

Date: 2026-12-15

Related: [terminal Crow](2026-12-14-terminal-crow.md), [command palette](2026-12-02-command-palette.md), and [automation split editor](2026-12-04-column-automations.md).

## Problem and outcome

Terminal emulators deliver pasted text as a bracketed-paste event (`tea.PasteMsg`) rather than synthetic key presses. Terminal Crow only handled key messages and screen refreshes, so pasting into the Agent prompt folder prompt—and other text fields—silently did nothing. The TUI should accept terminal paste in every editable text surface without submitting or executing it.

## Scope and constraints

- In scope: prompt fields (agent prompt folder, paths, titles, filter builders), command palette and board-jump query input, board filters, the split script editor, and paste into hosted terminal panes.
- Out of scope: clipboard read commands, external editor paste, changing saved data formats, changing destructive shortcuts, or adding new text-entry surfaces.
- Compatibility: key-by-key typing, cursor movement, Ctrl+U/Ctrl+W clearing, prompt submission and modal behavior remain unchanged. Single-line prompts/fliters flatten pasted newlines and controls via the existing display sanitizer; the script editor preserves newlines with CRLF/CR normalized to LF.
- Safety: paste never auto-submits a prompt, palette command, or agent/shell terminal input; destructive actions still require their normal explicit confirmation. Prompt and filter text remain control-character-sanitized before rendering or submission.

## Behavior and acceptance criteria

- Pasting a folder path into **Agent prompt folder** fills the active prompt at the cursor, flattens trailing/multiline newlines to spaces, and Enter successfully sets and persists the folder without needing to open an external editor.
- Prompt paste inserts at the caret, preserves surrounding text, advances the caret by the inserted rune count, and strips terminal escapes/controls.
- Pasting into the command palette or board-jump query updates the query and ranking immediately; pasting into a board filter inserts (or replaces the selected-all filter) as typing does.
- Pasting into the split script editor inserts multiline text at the caret, preserving code lines while normalizing CRLF/CR; it does not save, acknowledge or run the script.
- Pasting into a live hosted agent or script terminal uses bracketed paste/raw input without appending Return, so it never submits on the user's behalf.
- Empty paste does nothing. Pasting in non-text modes does nothing.

## Design and decisions

Route `tea.PasteMsg` through a central paste handler in `Model.Update`. Reuse existing mode state transitions and the display sanitizer rather than synthesizing key events, so paste is a single atomic insertion and multiline code is not misread as repeated Enter presses.

## Test plan

- Red tests first in `tui/internal/ui/paste_test.go`: prompt paste fills and submits the prompt folder; prompt cursor insertion and sanitization; palette query paste ranks results; board filter paste flattens text; script split editor paste preserves normalized code lines.
- Real PTY integration: open the prompt via palette, send bracketed-paste bytes (`ESC[200~ … ESC[201~`), submit, and verify the saved workspace prompt folder.
- Regression: full Go suite, `go vet`, race checks and cross-builds; rebuild `build/crow-terminal`.

## Evidence and remaining work

### Red evidence (observed 2026-12-15)

`TestPromptAcceptsBracketedPasteAndSubmitsTheFolder`, `TestPromptPasteInsertsAtTheCursorAndSanitizesControls`, and `TestPaletteFilterAndScriptEditorAcceptPaste` failed before implementation because `tea.PasteMsg` was ignored: prompt value and palette query stayed empty, the board filter stayed empty, and the script editor text was unchanged.

### Green evidence

- `cd tui && gofmt -l .`, `go vet ./...` passed; full `go test ./... -count=1` and race checks on affected packages passed; Linux AMD64 and macOS ARM64 cross-builds passed; `build/crow-terminal` rebuilt.
- `TestBracketedPasteIntoPromptInARealPTY` passed: the compiled binary opened the palette, ran **Set agent prompt folder…**, received bracketed-paste bytes for a temporary `Prompt Library` directory, rendered the pasted path, submitted with Enter, and persisted the canonical folder in workspace JSON.

### Limits

- Paste relies on terminal bracketed-paste support; legacy terminals that send raw keystrokes are handled as ordinary typing. The hosted agent terminal still waits for its readiness protocol before bracketed paste is accepted.
