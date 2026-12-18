# 032. Identify automation columns by board and unique heading

Accepted 2026-12-18. Supersedes [ADR 020](020-duplicate-heading-automation-bindings.md) for automation rule identity.

A board heading's line changes whenever an earlier column gains or loses cards. A rule identifies a column by the board path and the exact heading name, with surrounding whitespace trimmed. A title must occur once on that board. Missing and duplicate titles require explicit correction. Different boards can use the same heading names independently.

New rules use `column: 'board:/path/to/Board.md'` together with `columnName: Backlog`. Existing numeric selectors with a recorded name continue to resolve by name. Nameless selectors require the user to record the intended heading. Crow keeps line IDs for revision-checked board edits and committed event data.
