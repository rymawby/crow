# Board discovery YAML crash and Command Palette hotkey reliability

Status: fixed 9 December 2026. Core, store and release-build checks are green.
Final native palette coverage passed the selected open/navigate and
cancel-restore tests; an earlier four-test run passed three, with the remaining
failure in fixture import rather than a palette assertion. Alternate-layout and
swapped-modifier paths are covered by behavior tests.

## Reported symptoms

- The app trapped on the main thread while opening the Command Palette. The
  supplied stack was `Yams Dictionary.private_construct_mapping`
  (`Constructor.swift:435`) through `load(yaml:)` →
  `KanbanMarker.pluginValue` → `CrowStore.discoverBoards` →
  `ContentView.openPalette`.
- `⌘⇧P` sometimes did not open the palette.

## Diagnosis

### Unsafe YAML construction

`KanbanMarker.pluginValue` used `Yams.load` and cast the constructed value to
`[String: Any]`. Yams constructs dictionaries by force-unwrapping every mapping
key as a string (`String.construct(from: key)!`). A sequence or mapping key in
any note's front matter—for example:

```yaml
---
? [a, b]
: value
---
```

is valid YAML but not a string key, so Yams traps instead of throwing. Because
`discoverBoards` inspects every indexed vault note, one such note crashed the
whole app. The same construction is reachable from `AutomationConfiguration` for
an externally edited automation file.

This was confirmed with a filtered test before the fix:

```text
Yams/Constructor.swift:435: Fatal error: Unexpectedly found nil while unwrapping an Optional value
error: ... exited with unexpected signal code 5
```

### Character-only palette shortcut

`BoardKeyboard` recognized `⌘⇧P` only through
`event.charactersIgnoringModifiers == "p"`. That works for the standard layout
and was green in the existing native palette tests, but remapped, non-Latin or
alternative keyboard layouts can produce another character (or none) for the
same physical key. Crow already routes board navigation keys by physical key code
for this reason (`BoardKeyRouter`); the palette shortcut had no such fallback.
The native menu item remains the standard-layout path, but it has the same
character-based matching limitation.

### This machine swaps Command and Control

The reported "works with the other Control key" was reproduced in the local
system configuration, not in Crow:

- Karabiner-Elements is running its selected profile.
- `~/.config/karabiner/karabiner.json` (read only) contains these global
  `simple_modifications`:

  ```json
  "from": { "key_code": "left_command" }, "to": [{ "key_code": "left_control" }]
  "from": { "key_code": "left_control" },  "to": [{ "key_code": "left_command" }]
  "from": { "key_code": "right_command" }, "to": [{ "key_code": "left_control" }]
  ```

- There is no macOS global modifier remapping
  (`com.apple.keyboard.modifiermapping` domain is absent), and `hidutil` reports
  no `UserKeyMapping` entries.
- Consequently the physical left Control key emits Command (so `⌘⇧P` works),
  while the physical right Control key still emits Control (so it did not).
  Left Command and right Command emit Control. The profile applies to every
  keyboard, which matches the report that multiple keyboards behave the same.

The same session also has a native UI-test fixture-import failure:
`testCommandPaletteCancelRestoresEditorCaretAndDraft` failed at
`CrowUITests.swift:70` because the Open panel was still present, not at a
palette assertion. The panel path uses `⌘⇧G`, so the modifier remap is a plausible
contributor, but the same test passed in an earlier run. It is recorded as
environment flakiness and a blocked native check rather than as proof of a
palette regression.

## Fix

- `KanbanMarker.pluginValue` now uses `Yams.compose` and inspects the top-level
  mapping node for a scalar `kanban-plugin` key. Complex keys are ignored rather
  than constructed. This keeps the marker contract (`board`, legacy `basic`)
  unchanged and never writes to the note.
- `AutomationConfiguration.decode` checks the composed tree for non-scalar keys
  and reports `invalidConfiguration` instead of reaching the trapping constructor.
- New `PaletteShortcut.matches` recognizes `⌘⇧P` either from physical key code 35
  or from the produced `p` character. Shift is required and Option still
  disqualifies the chord. Command or Control is accepted as the primary modifier
  so a macOS/Karabiner Command/Control swap does not make one physical key fail;
  both flags together are also accepted. `BoardKeyboard` uses it, so native
  layouts, remapped physical keys and swapped modifier flags all reach the
  existing `CrowPalette` notification and menu item path.
- This makes Shift+Control+P an intentional compatibility alias in addition to
  Shift+Command+P. No other Control chord is consumed.

## Evidence

Fixture-only work; no real notes or the user's workspace were modified.

Red (observed before the fixes):

- `KanbanMarkerTests.testHostileComplexMappingKeyInFrontMatterDoesNotCrashDiscovery`
  trapped with signal 5 at `Yams/Constructor.swift:435`.
- `AutomationTests.testComplexYAMLMappingKeysAreRejectedInsteadOfCrashing`
  trapped at the same line.
- `PaletteShortcutTests` did not compile because no physical-key matcher existed.
- After the first implementation, the new Command/Control-swap assertions failed
  (`XCTAssertTrue failed` for the three Control cases) until the alias was added.

Green:

- `swift test`: 263 tests, 0 failures (includes the YAML marker, automation,
  store-discovery and four palette-shortcut behavior tests).
- `CrowStoreTests.testBoardDiscoverySkipsHostileFrontMatterWithoutLosingValidBoards`
  discovers the valid marker board in a vault containing the hostile note,
  leaves both files byte-identical, and finishes without a trap.
- An earlier native run of the open/navigate, cancel-restore and
  `⌘⇧K`-must-not-open tests passed 3/3 before the shortcut change.
- A later four-test run (open/navigate, cancel-restore, `⌘⇧K`, dirty-draft guard)
  passed 3/4. The failure was fixture import at `CrowUITests.swift:70` with the
  Open panel still present, not a palette assertion.
- Final build native rerun of `testCommandPaletteOpensAndRunsViewCommand` and
  `testCommandPaletteCancelRestoresEditorCaretAndDraft`: 2 tests passed,
  0 failures.
- `scripts/build-app.sh` produced the release `build/Crow.app` from the final
  sources.

## Remaining limitations

- A native run with a switched non-Latin layout, or manually pressing the
  physical right Control key under the Karabiner swap, was not performed. The
  physical-key and Control-alias branches are covered by `PaletteShortcutTests`;
  the standard-layout native palette tests exercise the same monitor path.
- Shift+Control+P is now an intentional alias, not only Shift+Command+P. This is
  useful under modifier remapping but means an unrelated Control-based chord with
  P and Shift would also open the palette.
- The hostile-note crash path is covered at the marker and store-discovery levels.
  No UI automation was added to import a hostile note and open the palette, because
  the crash occurs before any UI-specific behavior and the store test covers the
  exact discovery call.
- `KanbanMarker` still does not treat a `kanban-plugin` merged through a YAML
  anchor as a top-level marker. Direct top-level markers, including quoted values
  and both `board`/`basic`, remain supported.
