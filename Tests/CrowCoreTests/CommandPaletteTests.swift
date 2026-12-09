import Foundation
import XCTest
@testable import CrowCore

final class PaletteRankingTests: XCTestCase {
    private func candidate(_ id: String, _ title: String, _ kind: PaletteKind = .command, enabled: Bool = true, detail: String? = nil, order: Int = 0) -> PaletteCandidate {
        PaletteCandidate(id: id, title: title, kind: kind, detail: detail, enabled: enabled, disabledReason: enabled ? nil : "Unavailable", sourceOrder: order)
    }

    func testExactPrefixSubstringAndFuzzyRanksInOrder() throws {
        let candidates = [
            candidate("fuzzy", "Crate Eater"),
            candidate("substring", "Recreate Board"),
            candidate("prefix", "Create New Board"),
            candidate("exact", "Create")
        ]
        let ranked = PaletteSearch.rank(candidates, query: "Create")
        XCTAssertEqual(ranked.map(\.id), ["exact", "prefix", "substring", "fuzzy"])
    }

    func testFuzzyAbbreviationMatchesInOrderAndLosesToStrongMatches() {
        let ranked = PaletteSearch.rank([
            candidate("fuzzy", "Create New Board"),
            candidate("strong", "CNBRD")
        ], query: "cNbRd")
        XCTAssertEqual(ranked.map(\.id), ["strong", "fuzzy"])
    }

    func testDiacriticsAndCaseAreIgnored() {
        XCTAssertEqual(PaletteSearch.rank([candidate("a", "Résumé Board")], query: "resume").map(\.id), ["a"])
    }

    func testAllQueryWordsMustAppearForWordRanking() {
        let ranked = PaletteSearch.rank([
            candidate("all", "Studio Operations Board"),
            candidate("some", "Studio Only")
        ], query: "studio board")
        XCTAssertEqual(ranked.map(\.id), ["all"])
    }

    func testTiesBreakByNameTypeThenSourceOrderAndKeepDuplicates() {
        let ranked = PaletteSearch.rank([
            candidate("board-b", "Work", .board, order: 2),
            candidate("board-a", "Work", .board, order: 1),
            candidate("column", "Work", .column, order: 0),
            candidate("view", "Work", .view, order: 0)
        ], query: "work")
        XCTAssertEqual(ranked.map(\.id), ["view", "board-a", "board-b", "column"])
    }
}

final class PaletteDetailTests: XCTestCase {
    private func candidate(_ id: String, _ title: String, _ kind: PaletteKind, _ detail: String?) -> PaletteCandidate {
        PaletteCandidate(id: id, title: title, kind: kind, detail: detail, enabled: true, disabledReason: nil, sourceOrder: 0)
    }

    func testDuplicateLabelsWithinATypeShowDetailOnEveryCollidingRow() {
        let items = PaletteSearch.rank([
            candidate("v1", "Work", .view, "Studio"),
            candidate("v2", "Work", .view, "Operations"),
            candidate("b1", "Work", .board, "Planning"),
            candidate("unique", "Planning", .board, "Studio")
        ], query: "")
        XCTAssertEqual(items.first { $0.id == "v1" }?.detail, "Studio")
        XCTAssertEqual(items.first { $0.id == "v2" }?.detail, "Operations")
        XCTAssertNil(items.first { $0.id == "b1" }?.detail)
        XCTAssertNil(items.first { $0.id == "unique" }?.detail)
    }

    func testColumnsWithDuplicateTitlesShowOriginalPositions() {
        let items = PaletteSearch.rank([
            candidate("c0", "Archive", .column, "Column 1"),
            candidate("c1", "Archive", .column, "Column 3")
        ], query: "archive")
        XCTAssertEqual(items.map(\.detail), ["Column 1", "Column 3"])
    }

    func testCollidingDetailIsDisambiguatedWithStableOrder() {
        let rows = PaletteSearch.distinguished([
            candidate("v1", "Work", .view, "Studio"),
            candidate("v2", "Work", .view, "Studio"),
            candidate("v3", "Work", .view, "Operations")
        ])
        XCTAssertEqual(rows.map(\.detail), ["Studio · 1", "Studio · 2", "Operations"])
        XCTAssertEqual(rows.map(\.id), ["v1", "v2", "v3"])
    }
}

final class PaletteSelectionTests: XCTestCase {
    private func item(_ id: String, _ enabled: Bool) -> PaletteItem {
        PaletteItem(id: id, title: id, kind: .command, detail: nil, enabled: enabled, disabledReason: enabled ? nil : "Unavailable", sourceOrder: 0, matchRank: 0)
    }

    func testFirstEnabledHighlightSkipsDisabledRows() {
        let items = [item("a", false), item("b", true), item("c", true)]
        XCTAssertEqual(PaletteSearch.firstEnabled(in: items), "b")
    }

    func testArrowSelectionWrapsAndIgnoresDisabledRows() {
        let items = [item("a", true), item("b", false), item("c", true)]
        XCTAssertEqual(PaletteSearch.nextEnabled(in: items, from: "a", direction: 1), "c")
        XCTAssertEqual(PaletteSearch.nextEnabled(in: items, from: "c", direction: 1), "a")
        XCTAssertEqual(PaletteSearch.nextEnabled(in: items, from: "a", direction: -1), "c")
        XCTAssertEqual(PaletteSearch.nextEnabled(in: items, from: nil, direction: 1), "a")
        XCTAssertEqual(PaletteSearch.nextEnabled(in: items, from: nil, direction: -1), "c")
    }

    func testNoEnabledRowsHaveNoSelection() {
        XCTAssertNil(PaletteSearch.firstEnabled(in: [item("a", false)]))
        XCTAssertNil(PaletteSearch.nextEnabled(in: [item("a", false)], from: nil, direction: 1))
    }
}

final class PaletteShortcutTests: XCTestCase {
    private func matches(_ keyCode: UInt16, _ characters: String?, command: Bool = true, shift: Bool = true, option: Bool = false, control: Bool = false) -> Bool {
        PaletteShortcut.matches(keyCode: keyCode, characters: characters,
                                hasCommand: command, hasShift: shift, hasOption: option, hasControl: control)
    }

    func testPhysicalPKeyTriggersWhenLayoutProducesAnotherCharacter() {
        // Remapped or non-Latin layouts can report a different character (or
        // none) for the same physical P key.
        XCTAssertTrue(matches(35, nil))
        XCTAssertTrue(matches(35, "π"))
        XCTAssertTrue(matches(35, "P"))
    }

    func testCharacterFallbackTriggersWhenThePhysicalKeyIsRemapped() {
        XCTAssertTrue(matches(40, "p"))
    }

    func testShiftWithCommandOrControlTriggers() {
        XCTAssertTrue(matches(35, "p", command: false, control: true))
        XCTAssertTrue(matches(35, "p", command: true, control: true))
        XCTAssertTrue(matches(35, nil, command: false, control: true))
    }

    func testShiftAndAPrimaryModifierAreRequired() {
        XCTAssertFalse(matches(35, "p", command: false, control: false))
        XCTAssertFalse(matches(35, "p", shift: false))
        XCTAssertFalse(matches(35, "p", option: true))
        XCTAssertFalse(matches(35, "p", option: true, control: true))
        XCTAssertFalse(matches(40, "k"))
    }
}

final class KanbanMarkerTests: XCTestCase {
    func testBoardAndLegacyBasicMarkersQualifyAtTopLevel() {
        XCTAssertTrue(KanbanMarker.isBoard(markdown: "---\nkanban-plugin: board\n---\n"))
        XCTAssertTrue(KanbanMarker.isBoard(markdown: "---\r\nkanban-plugin: basic\r\n---\r\n## Do\r\n"))
        XCTAssertTrue(KanbanMarker.isBoard(markdown: KanbanMarker.newBoardContents))
        XCTAssertTrue(KanbanMarker.isBoard(markdown: "---\nkanban-plugin: \"board\"\n---\n"))
        XCTAssertFalse(KanbanMarker.isBoard(markdown: "# Note\n## Do\n- [ ] Task\n"))
        XCTAssertFalse(KanbanMarker.isBoard(markdown: "---\nmetadata:\n  kanban-plugin: board\n---\n"))
        XCTAssertFalse(KanbanMarker.isBoard(markdown: "text\n---\nkanban-plugin: board\n---\n"))
        XCTAssertFalse(KanbanMarker.isBoard(markdown: "---\nkanban-plugin: other\n---\n"))
    }

    func testHostileComplexMappingKeyInFrontMatterDoesNotCrashDiscovery() {
        // Yams' dictionary construction force-unwraps scalar keys. A sequence or
        // mapping key in arbitrary note front matter makes Yams.load trap, which
        // took down board discovery (and the app) for the whole palette.
        XCTAssertFalse(KanbanMarker.isBoard(markdown: "---\n? [a, b]\n: value\n---\n"))
        XCTAssertTrue(KanbanMarker.isBoard(markdown: "---\n? [a, b]\n: value\nkanban-plugin: board\n---\n"))
        XCTAssertTrue(KanbanMarker.isBoard(markdown: "---\n? {a: b}\n: value\nkanban-plugin: basic\n---\n"))
    }

    func testNewBoardTemplateMatchesUpstreamAndHasZeroColumns() {
        XCTAssertEqual(KanbanMarker.newBoardContents, "---\n\nkanban-plugin: board\n\n---\n\n")
        XCTAssertTrue(KanbanBoard(markdown: KanbanMarker.newBoardContents).columns.isEmpty)
    }
}

final class KanbanAddColumnTests: XCTestCase {
    func testAppendsColumnAfterLastColumnAndBeforeSettingsBlock() throws {
        let source = "---\nkanban-plugin: board\n---\n## To Do\n- [ ] One\n\n%% kanban:settings\n```\n{}\n```\n%%\n"
        let result = try KanbanEditor.addColumn(markdown: source, title: "  Done  ")
        XCTAssertEqual(result, "---\nkanban-plugin: board\n---\n## To Do\n- [ ] One\n## Done\n\n%% kanban:settings\n```\n{}\n```\n%%\n")
        XCTAssertEqual(KanbanBoard(markdown: result).columns.map(\.title), ["To Do", "Done"])
    }

    func testAddsFirstColumnToZeroColumnBoardAndPreservesNewlineConvention() throws {
        let source = "---\r\n\r\nkanban-plugin: board\r\n\r\n---\r\n\r\n"
        let result = try KanbanEditor.addColumn(markdown: source, title: "Backlog")
        XCTAssertEqual(result, "---\r\n\r\nkanban-plugin: board\r\n\r\n---\r\n\r\n## Backlog\r\n")
        XCTAssertEqual(KanbanBoard(markdown: result).columns.map(\.title), ["Backlog"])
    }

    func testDuplicateNamesAreAppendedSeparately() throws {
        let source = "## Archive\n- [ ] A\n"
        let once = try KanbanEditor.addColumn(markdown: source, title: "Archive")
        let twice = try KanbanEditor.addColumn(markdown: once, title: "Archive")
        let board = KanbanBoard(markdown: twice)
        XCTAssertEqual(board.columns.map(\.title), ["Archive", "Archive", "Archive"])
        XCTAssertEqual(Set(board.columns.map(\.id)).count, 3)
    }

    func testRejectsEmptyAndMultilineNames() {
        XCTAssertThrowsError(try KanbanEditor.addColumn(markdown: "## One\n", title: "   "))
        XCTAssertThrowsError(try KanbanEditor.addColumn(markdown: "## One\n", title: "Two\n## Injected"))
    }

    func testAddsColumnWhenFileHasNoTrailingNewline() throws {
        let result = try KanbanEditor.addColumn(markdown: "## One\n- [ ] A", title: "Two")
        XCTAssertEqual(result, "## One\n- [ ] A\n## Two\n")
    }
}

final class KanbanFilterTests: XCTestCase {
    func testMatchesTitleAndIndentedMarkdownAndKeepsAllColumns() {
        let source = "## Do\n- [ ] Alpha\n  find me in details\n- [ ] Beta\n## Empty\n## Done\n- [x] Gamma\n"
        let filtered = KanbanBoard(markdown: source).filtered("FIND ME")
        XCTAssertEqual(filtered.columns.map(\.title), ["Do", "Empty", "Done"])
        XCTAssertEqual(filtered.columns.map { $0.cards.map(\.text) }, [["Alpha"], [], []])
        XCTAssertEqual(filtered.columns.map(\.id), KanbanBoard(markdown: source).columns.map(\.id))
    }

    func testClearingRestoresFullProjectionInSourceOrder() {
        let board = KanbanBoard(markdown: "## Do\n- [ ] B\n- [ ] A\n## Done\n")
        XCTAssertEqual(board.filtered("").columns.map { $0.cards.map(\.text) }, [["B", "A"], []])
    }

    func testLinkedDocumentsAreNotSearched() {
        let board = KanbanBoard(markdown: "## Do\n- [ ] [[Linked Note]]\n")
        XCTAssertTrue(board.filtered("Linked Note").columns[0].cards.isEmpty == false)
        XCTAssertTrue(board.filtered("content inside linked note").columns[0].cards.isEmpty)
    }
}

final class NavigationHistoryTests: XCTestCase {
    func testBackRetracesBoardsAndViewsWithoutRecording() {
        let a = UUID(), b = UUID()
        var history = NavigationHistory(initial: .board(a))
        history.record(.view("Work"))
        history.record(.board(b))
        XCTAssertEqual(history.back { _ in true }, .view("Work"))
        XCTAssertEqual(history.entries, [.board(a), .view("Work")])
        XCTAssertEqual(history.back { _ in true }, .board(a))
        XCTAssertNil(history.back { _ in true })
        XCTAssertEqual(history.entries, [.board(a)])
    }

    func testBackSkipsUnavailableDestinationsAndKeepsCurrentWhenExhausted() {
        let a = UUID(), b = UUID(), c = UUID()
        var history = NavigationHistory(initial: .board(a))
        history.record(.view("Deleted"))
        history.record(.board(b))
        history.record(.board(c))
        XCTAssertEqual(history.back { $0 != .view("Deleted") }, .board(b))
        XCTAssertEqual(history.entries, [.board(a), .board(b)])
        history.record(.board(c))
        XCTAssertEqual(history.back { _ in false }, nil)
        XCTAssertEqual(history.entries, [.board(a), .board(b), .board(c)])
    }

    func testRecordingTheCurrentDestinationAgainDoesNotGrowHistory() {
        var history = NavigationHistory(initial: .view("Work"))
        history.record(.view("Work"))
        XCTAssertEqual(history.entries, [.view("Work")])
    }
}

final class PaletteCatalogTests: XCTestCase {
    func testEmptyQueryListUsesApprovedOrderAndOmitsSearchOnlyCommands() {
        let commands = PaletteCatalog.commands(PaletteCommandContext(), emptyQueryOnly: true)
        XCTAssertEqual(commands.map(\.title), [
            "Create New Board…", "Add Markdown Files…", "Focus Filter", "Clear Filter Text",
            "Save Current Filter as a View…", "Add Column…", "Go Back to Previous Board"
        ])
        XCTAssertFalse(commands.contains { $0.title == "Open Existing Board" })
        XCTAssertFalse(commands.contains { $0.title == "Jump to Column" })
    }

    func testUnavailableCommandsCarrySpecificReasons() throws {
        let aggregate = PaletteCommandContext(activeBoard: false, filterText: "", canGoBack: false)
        XCTAssertNil(PaletteCatalog.availability(.focusFilter, context: aggregate))
        XCTAssertEqual(PaletteCatalog.availability(.clearFilter, context: aggregate), "Filter is already empty")
        XCTAssertEqual(PaletteCatalog.availability(.addColumn, context: aggregate), "Open a standalone board to add a column.")
        XCTAssertEqual(PaletteCatalog.availability(.goBack, context: aggregate), "There is nowhere to go back to.")
        XCTAssertNil(PaletteCatalog.availability(.saveFilterView, context: aggregate))

        let standalone = PaletteCommandContext(activeBoard: true, filterText: "", canGoBack: true, columnCount: 0)
        XCTAssertEqual(PaletteCatalog.availability(.saveFilterView, context: standalone), "The filter is empty.")
        XCTAssertEqual(PaletteCatalog.availability(.jumpToColumn, context: standalone), "Open a board with columns to jump to one.")
        let editing = PaletteCommandContext(activeBoard: true, filterText: "alpha", canGoBack: true, columnCount: 2, editing: true)
        XCTAssertEqual(PaletteCatalog.availability(.addColumn, context: editing), "Finish or discard the Markdown draft before adding a column.")
    }

    func testTopDisabledMatchYieldsFirstEnabledHighlight() {
        let context = PaletteCommandContext(filterText: "")
        let items = PaletteSearch.rank(PaletteCatalog.commands(context, emptyQueryOnly: false), query: "filter")
        XCTAssertEqual(items.first?.title, "Clear Filter Text")
        XCTAssertFalse(items.first?.enabled ?? true)
        XCTAssertEqual(PaletteSearch.firstEnabled(in: items).flatMap { id in items.first { $0.id == id }?.title }, "Focus Filter")
    }
}

final class WorkspacePaletteStateTests: XCTestCase {
    func testLegacyWorkspaceHasEmptyRecentsAndStandaloneViews() throws {
        let workspace = try JSONDecoder().decode(Workspace.self, from: Data("{}".utf8))
        XCTAssertTrue(workspace.recentBoards.isEmpty)
        XCTAssertTrue(workspace.standaloneViews.isEmpty)
    }

    func testRecentsDedupeByPathCapAtTwentyAndMoveReopenedBoardToTop() {
        var workspace = Workspace()
        for index in 0..<25 {
            workspace.recordRecentBoard(BoardReference(bookmark: Data([UInt8(index)]), path: "/tmp/board-\(index).md", name: "Board \(index)"), at: Date(timeIntervalSince1970: Double(index)))
        }
        XCTAssertEqual(workspace.recentBoards.count, 20)
        XCTAssertEqual(workspace.recentBoards.first?.name, "Board 24")
        let reopened = BoardReference(bookmark: Data([99]), path: "/tmp/board-3.md", name: "Renamed")
        workspace.recordRecentBoard(reopened, at: Date(timeIntervalSince1970: 100))
        XCTAssertEqual(workspace.recentBoards.count, 20)
        XCTAssertEqual(workspace.recentBoards.first?.name, "Renamed")
        XCTAssertEqual(workspace.recentBoards.filter { $0.reference.path == "/tmp/board-3.md" }.count, 1)
    }

    func testRecentStorageRoundTripsAndStandaloneViewsSurviveRemoval() throws {
        var workspace = Workspace()
        let reference = BoardReference(bookmark: Data([1, 2]), path: "/tmp/board.md", name: "Board")
        workspace.recordRecentBoard(reference)
        var view = StandaloneView(name: "My Filter", text: "alpha", board: reference)
        workspace.standaloneViews = [view]
        let restored = try JSONDecoder().decode(Workspace.self, from: JSONEncoder().encode(workspace))
        XCTAssertEqual(restored.recentBoards.first?.reference, reference)
        XCTAssertEqual(restored.standaloneViews.first?.board, reference)
        view.name = "Renamed"
        workspace.standaloneViews = [view]
        workspace.recentBoards = []
        XCTAssertEqual(workspace.standaloneViews.first?.name, "Renamed")
        XCTAssertEqual(workspace.standaloneViews.first?.board.path, "/tmp/board.md")
    }
}
