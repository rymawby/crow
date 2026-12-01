# Native implementation contract

## Window and board

Use the system title bar, traffic lights and toolbar rather than painting fake window controls. Reference chrome provides proportions only. Start with an approximately 1280×800 window; preserve fixed 264pt columns and horizontal overflow. Sidebar is 184pt. Each column owns its vertical scroll position; toolbar, column heading, navigator and shortcut footer remain fixed. Long-column sample content is intentionally repetitive to demonstrate overflow.

The navigator lists all columns with counts and disambiguates repeated Archive headings by occurrence. Add, rename, reorder and remove act on a specific section ID. A populated removal requires a destination for its cards or retaining the checklist entries in Markdown; preview the result and make Cancel the default. Do not delete entries by deleting their heading range wholesale.

## Card identity and targets

Card title is strongest, summary second, origin/project third. Use glyph plus text for origin, project name at upper trailing edge, tags below content and file location last. Do not use color as the only identity signal. For Slack capture include the recognizable source icon alongside “Slack”; retain its original URL as an actual link in native detail. URLs and long filenames wrap. Empty content remains empty; placeholder summaries must not be persisted.

A card target is either a board checklist range or a separate note/section reference. Do not model every card as a file. Retain raw wiki-link syntax, aliases, embedded section references, tags, checked status, duplicate headings, separators and front matter. File access needs sandbox-scoped bookmarks and coordinated writes. Resolve card IDs against parsed section occurrence and content on refresh; line offsets alone cannot survive arbitrary external edits. Ambiguous reconciliation asks the user to select the correct entry rather than writing by guess.

## Focus, editing and handoff

Enter opens selected card above its stable, blurred board. Restore focus to that same card on Escape. Native edit must name the exact target, show dirty state, and guard close/navigation with Keep editing / Discard draft / Save. The prototype's editor is only a visual draft.

Observe disk changes and compare a revision identifier before writing; use file coordination and atomic replacement to avoid lost updates. Preserve the in-memory draft and disk version on conflict. Present line-level comparison, reload and merge/keep-draft paths. External changes do not imply a lock. Disable save until a conflict is reconciled.

A cooperative agent lease identifies owner, target, acquisition and last-update time. A lease locks the underlying target file, including all inline entries sharing that file. Locked detail stays readable with edit/combine unavailable and explanatory text. Do not release an active agent's lock merely because its timestamp appears stale. On owner release, reread and reconcile before restoring editing; announce without moving focus. Advisory leases cannot prevent unrelated editors from writing, so conflict detection remains required.

Combine first chooses a second item or destination (card, app, skill or folder), then previews inputs, result and targets. Require explicit confirmation before writing. Preserve originals until the result is safely stored; avoid treating app/skill/folder selection as permission to execute arbitrary external actions.

## Keyboard and motion

Arrows move among cards; horizontal movement uses nearest vertical card position. Command + arrows move between columns. Enter focuses; E edits unlocked content; / opens filter; Command + K opens commands; Command + S saves a resolved dirty draft; Escape dismisses the top layer. Standard editing keys keep their normal meanings inside text controls. Column menus expose equivalent keyboard operations.

Opening expands from originating card in 180ms; closing returns in 140ms. Input stays interruptible. Reduce Motion removes scaling/translation, using immediate transition or 80ms opacity fade. The reference animation is illustrative, not a precise native animation implementation.

## Accessibility and material

Use native controls and semantic labels, logical focus order, modal focus containment and accessibility announcements for file/lock transitions. Give the logo a label only when it serves as a meaningful standalone control; it is decorative next to the Crow wordmark. Icons need accessible action names. Keep a clearly visible keyboard focus ring. Count and source labels must be read by VoiceOver.

Use dark ink on the light focused panel, including its project and tag labels; the export uses focusSecondary on project and tag labels. Use focusInk/focusSecondary tokens. Increase Contrast strengthens neutral borders and secondary text. Reduce Transparency replaces glass with the opaque slate surface. The approved appearance is dark Prism; light appearance is not specified. Verify contrast after actual material compositing on multiple desktop wallpapers.

## Native acceptance scenarios

- Navigate beyond the initial columns and return without losing per-column vertical position.
- Open a long-titled card, edit its named target, cancel with a dirty draft, and recover focus.
- Open an empty column and add an inline entry without altering adjacent Markdown sections.
- Reorder/rename one of two Archive sections without affecting the other.
- Modify an open note in another editor; retain both versions and prevent overwrite.
- Hand an inline card to an agent; all cards sharing its target become read-only and recover after release.
- Use VoiceOver and keyboard only; repeat with reduced motion/transparency and increased contrast.
