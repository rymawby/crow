import XCTest
@testable import CrowCore

final class KanbanTests: XCTestCase {
    func testTaskPayloadPreservesOriginalIndentationAndLineEndings() throws {
        let source = "## One\r\n- [ ] Task\r\n  detail\r\n\r\n  more\r\n- [ ] Other\r\n## Two\r\n"
        XCTAssertEqual(try KanbanEditor.taskMarkdown(markdown: source, itemID: 1), "- [ ] Task\r\n  detail\r\n\r\n  more\r\n")
        XCTAssertThrowsError(try KanbanEditor.taskMarkdown(markdown: source, itemID: 0))
    }
    func testEditAndRemovePreserveOtherCardsAndLinkedNoteReferences() throws {
        let source = "## Do\r\n- [ ] [[Linked]]\r\n  detail\r\n- [x] Other\r\n## Done\r\n"
        let edited = try KanbanEditor.editText(markdown: source, itemID: 1, text: "Renamed")
        XCTAssertEqual(edited, "## Do\r\n- [ ] Renamed\r\n  detail\r\n- [x] Other\r\n## Done\r\n")
        XCTAssertEqual(try KanbanEditor.remove(markdown: source, itemID: 1), "## Do\r\n- [x] Other\r\n## Done\r\n")
        XCTAssertThrowsError(try KanbanEditor.remove(markdown: source, itemID: 0))
        XCTAssertThrowsError(try KanbanEditor.editText(markdown: source, itemID: 1, text: "bad\n## injected"))
    }

    func testIgnoresFencedHeadingsAndNestedTasksStayInTheirCard() {
        let board = KanbanBoard(markdown: "## Do\n- [ ] Parent\n  - [ ] Child\n```\n## Not a column\n- [ ] Not a card\n```\n## Done\n- [X] Complete\n")
        XCTAssertEqual(board.columns.map(\.title), ["Do", "Done"])
        XCTAssertEqual(board.columns[0].cards.count, 1)
        XCTAssertEqual(board.columns[0].cards[0].details, ["- [ ] Child"])
        XCTAssertTrue(board.columns[1].cards[0].checked)
    }
    func testColumnsKeepDuplicateNamesAndNestedContent() {
        let board = KanbanBoard(markdown: "## Do\n- [ ] [[Popscreen Kanban]]\n  ![[Other#^card]]\n## Archive\n- [x] Done\n## Archive\n- [ ] Later\n")
        XCTAssertEqual(board.columns.map(\.title), ["Do", "Archive", "Archive"])
        XCTAssertEqual(board.columns[0].cards[0].details, ["![[Other#^card]]"])
        XCTAssertTrue(board.columns[1].cards[0].checked)
        XCTAssertNotEqual(board.columns[1].id, board.columns[2].id)
    }
}

final class WikiLinkTests: XCTestCase {
    func testWikiResolutionAndExcerpts() {
        let files = [URL(fileURLWithPath: "/vault/Root.md"), URL(fileURLWithPath: "/vault/work/Other.md"), URL(fileURLWithPath: "/vault/home/Other.md")]
        let refs = WikiReference.parse("![[work/Other#^task|A card]] and [[Other]]")
        XCTAssertEqual(refs.count, 2)
        XCTAssertTrue(refs[0].embedded)
        XCTAssertEqual(refs[0].label, "A card")
        XCTAssertEqual(WikiResolver.resolve(refs[0], from: files[0], candidates: files), .found(1))
        XCTAssertEqual(WikiResolver.resolve(refs[1], from: files[0], candidates: files), .ambiguous)
        XCTAssertEqual(WikiResolver.excerpt("^task", markdown: "## Do\n- [ ] Important ^task\n"), "- [ ] Important")
        XCTAssertEqual(WikiResolver.excerpt("Do", markdown: "## Do\n- [ ] Important\n## Done\n- [x] End"), "## Do\n- [ ] Important")
        XCTAssertNil(WikiResolver.excerpt("^missing", markdown: "text"))
    }
}

final class BoardKeyRouterTests: XCTestCase {
    func testPhysicalKeyCodesMapEvenWhenAnotherLayoutChangesTheCharacter() {
        XCTAssertEqual(BoardKeyRouter.direction(keyCode: 37, characters: "n"), "right")
        XCTAssertEqual(BoardKeyRouter.direction(keyCode: 4, characters: "d"), "left")
        XCTAssertEqual(BoardKeyRouter.direction(keyCode: 38, characters: "h"), "down")
        XCTAssertEqual(BoardKeyRouter.direction(keyCode: 40, characters: "t"), "up")
    }

    func testArrowKeysAndCharacterFallbacksStillWork() {
        XCTAssertEqual(BoardKeyRouter.direction(keyCode: 123, characters: nil), "left")
        XCTAssertEqual(BoardKeyRouter.direction(keyCode: 124, characters: nil), "right")
        XCTAssertEqual(BoardKeyRouter.direction(keyCode: 125, characters: nil), "down")
        XCTAssertEqual(BoardKeyRouter.direction(keyCode: 126, characters: nil), "up")
        XCTAssertEqual(BoardKeyRouter.direction(keyCode: 0, characters: "L"), "right")
        XCTAssertNil(BoardKeyRouter.direction(keyCode: 0, characters: "x"))
    }
}

final class KanbanCursorTests: XCTestCase {    func testMovementClampsAndSkipsEmptyColumns() {
        var cursor = KanbanCursor()
        cursor.move(horizontal: 0, vertical: 4, counts: [5, 0, 2])
        XCTAssertEqual(cursor.row, 4)
        cursor.move(horizontal: 1, vertical: 0, counts: [5, 0, 2])
        XCTAssertEqual(cursor.column, 2)
        XCTAssertEqual(cursor.row, 1)
        cursor.move(horizontal: 0, vertical: -9, counts: [5, 0, 2])
        XCTAssertEqual(cursor.row, 0)
    }
}

final class KanbanMoveTests: XCTestCase {
    func testMovePreservesContinuationsAndDuplicateHeadings() throws {
        let source = "---\nkanban-plugin: board\n---\n## Same\n- [ ] Alpha\n  detail\n\n## Same\n- [x] Beta\n\n%% footer %%\n"
        let b = KanbanBoard(markdown: source)
        let result = try KanbanEditor.move(markdown: source, itemID: b.columns[0].cards[0].id, destinationID: b.columns[1].id)
        XCTAssertEqual(result, "---\nkanban-plugin: board\n---\n## Same\n\n## Same\n- [ ] Alpha\n  detail\n- [x] Beta\n\n%% footer %%\n")
    }
    func testMoveFromLaterColumnInsertsBeforeExistingCards() throws {
        let source = "## Left\n- [ ] First\n- [ ] Second\n## Right\n- [ ] Moving\n  nested\n- [ ] Remains\n"
        let board = KanbanBoard(markdown: source)
        let updated = try KanbanEditor.move(markdown: source, itemID: board.columns[1].cards[0].id, destinationID: board.columns[0].id)
        XCTAssertEqual(updated, "## Left\n- [ ] Moving\n  nested\n- [ ] First\n- [ ] Second\n## Right\n- [ ] Remains\n")
        let result = KanbanBoard(markdown: updated)
        XCTAssertEqual(result.columns[0].cards.map(\.text), ["Moving", "First", "Second"])
    }
    func testRepeatedMoveKeepsSameCardAtTop() throws {
        let source = "## One\n- [ ] Moving\n- [ ] Other\n## Two\n- [ ] Existing\n## Three\n- [ ] Last\n"
        let initial = KanbanBoard(markdown: source)
        let once = try KanbanEditor.move(markdown: source, itemID: initial.columns[0].cards[0].id, destinationID: initial.columns[1].id)
        let intermediate = KanbanBoard(markdown: once)
        let twice = try KanbanEditor.move(markdown: once, itemID: intermediate.columns[1].cards[0].id, destinationID: intermediate.columns[2].id)
        let result = KanbanBoard(markdown: twice)
        XCTAssertEqual(result.columns.map { $0.cards.map(\.text) }, [["Other"], ["Existing"], ["Moving", "Last"]])
    }
    func testCRLFAndEmptyTarget() throws {
        let source = "## One\r\n- [ ] A\r\n  detail\r\n## Two\r\n"
        let b = KanbanBoard(markdown: source)
        let result = try KanbanEditor.move(markdown: source, itemID: b.columns[0].cards[0].id, destinationID: b.columns[1].id)
        XCTAssertEqual(result, "## One\r\n## Two\r\n- [ ] A\r\n  detail\r\n")
    }
    func testLastLineWithoutNewline() throws {
        let source = "## One\n## Two\n- [ ] Last"
        let b = KanbanBoard(markdown: source)
        XCTAssertEqual(try KanbanEditor.move(markdown: source, itemID: b.columns[1].cards[0].id, destinationID: b.columns[0].id), "## One\n- [ ] Last\n## Two")
    }
}

final class KanbanReorderTests: XCTestCase {
    func testReorderPreservesCardDetailsAndLineEndings() throws {
        let source = "## Queue\r\n- [ ] First\r\n  first detail\r\n- [ ] Second\r\n  second detail\r\n- [ ] Third\r\n"
        let board = KanbanBoard(markdown: source)
        let down = try KanbanEditor.move(markdown: source, itemID: board.columns[0].cards[0].id, destinationID: board.columns[0].id, vertical: 1)
        XCTAssertEqual(down, "## Queue\r\n- [ ] Second\r\n  second detail\r\n- [ ] First\r\n  first detail\r\n- [ ] Third\r\n")
        let updated = KanbanBoard(markdown: down)
        XCTAssertEqual(try KanbanEditor.move(markdown: down, itemID: updated.columns[0].cards[1].id, destinationID: updated.columns[0].id, vertical: -1), source)
        XCTAssertThrowsError(try KanbanEditor.move(markdown: source, itemID: board.columns[0].cards[0].id, destinationID: board.columns[0].id, vertical: -1))
    }
}

final class WorkspaceOrderTests: XCTestCase {
    func testDefaultBoardPersistsAndOlderWorkspaceStillLoads() throws {
        let old = try JSONDecoder().decode(Workspace.self, from: Data("{}".utf8))
        XCTAssertNil(old.defaultBoardID)
        var workspace = old; workspace.defaultBoardID = UUID()
        let restored = try JSONDecoder().decode(Workspace.self, from: JSONEncoder().encode(workspace))
        XCTAssertEqual(restored.defaultBoardID, workspace.defaultBoardID)
    }
    func testOpenBoardRefsDecodeDefaultsAndRoundTrip() throws {
        let old = try JSONDecoder().decode(Workspace.self, from: Data("{}".utf8))
        XCTAssertTrue(old.openBoards.isEmpty)
        XCTAssertNil(old.currentBoardPath)
        XCTAssertFalse(old.openBoardsInitialized)
        var workspace = old
        let ref = OpenBoardRef(path: "/tmp/Pandex.md", cardID: UUID(), title: "Pandex")
        workspace.openBoards = [ref]
        workspace.currentBoardPath = ref.path
        workspace.openBoardsInitialized = true
        let restored = try JSONDecoder().decode(Workspace.self, from: JSONEncoder().encode(workspace))
        XCTAssertEqual(restored.openBoards, [ref])
        XCTAssertEqual(restored.currentBoardPath, ref.path)
        XCTAssertTrue(restored.openBoardsInitialized)
    }
    func testRepositionPreservesOtherMembershipsAndOverrides() {
        let a = Membership(bookmark: Data(), path: "a", override: .work)
        let hidden = Membership(bookmark: Data(), path: "hidden", override: .triage)
        let b = Membership(bookmark: Data(), path: "b", override: .work)
        var workspace = Workspace(); workspace.files = [a, hidden, b]
        workspace.reposition(b.id, relativeTo: a.id, after: false)
        XCTAssertEqual(workspace.files.map(\.id), [b.id, a.id, hidden.id])
        workspace.placeAtTop(a.id, in: .triage, before: hidden.id)
        XCTAssertEqual(workspace.files.map(\.id), [b.id, a.id, hidden.id])
        XCTAssertEqual(workspace.files[1].override, .triage)
    }
}

final class VaultIndexTests: XCTestCase {
    func testIndexesOnlyMarkdownAndSkipsSymlinks() throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        let nested = root.appendingPathComponent("nested")
        try FileManager.default.createDirectory(at: nested, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        try Data("note".utf8).write(to: nested.appendingPathComponent("Note.md"))
        try Data("other".utf8).write(to: root.appendingPathComponent("ignore.txt"))
        try FileManager.default.createSymbolicLink(at: root.appendingPathComponent("link.md"), withDestinationURL: nested.appendingPathComponent("Note.md"))
        XCTAssertEqual(try VaultIndex.markdownFiles(in: root).map(\.lastPathComponent), ["Note.md"])
    }
}

final class MultipleVaultTests: XCTestCase {
    func testLegacyVaultMigratesAndRoundTrips() throws {
        let legacy = #"{"vaultBookmark":"AQID","vaultPath":"/tmp/old"}"#.data(using: .utf8)!
        let workspace = try JSONDecoder().decode(Workspace.self, from: legacy)
        XCTAssertEqual(workspace.vaults.map(\.path), ["/tmp/old"])
        let restored = try JSONDecoder().decode(Workspace.self, from: JSONEncoder().encode(workspace))
        XCTAssertEqual(restored.vaults.first?.bookmark, Data([1, 2, 3]))
    }
    func testPreparedIndexResolvesPathsAndVaultPrecedence() throws {
        let a = URL(fileURLWithPath: "/vault/a"), b = URL(fileURLWithPath: "/vault/b")
        let files = [a.appendingPathComponent("nested/Note.md"), b.appendingPathComponent("nested/Note.md"), b.appendingPathComponent("Other.md")]
        let index = WikiIndex(candidates: files, vaultRoots: [a, b])
        let fromA = a.appendingPathComponent("Board.md")
        XCTAssertEqual(index.resolve(try XCTUnwrap(WikiReference.parse("[[Note|Alias]]").first), from: fromA), .found(0))
        XCTAssertEqual(index.resolve(try XCTUnwrap(WikiReference.parse("[[nested/Note#Section]]").first), from: b.appendingPathComponent("Board.md")), .found(1))
        XCTAssertEqual(index.resolve(try XCTUnwrap(WikiReference.parse("[[Other]]").first), from: fromA), .found(2))
        XCTAssertEqual(index.resolve(try XCTUnwrap(WikiReference.parse("[[Missing]]").first), from: fromA), .missing)
    }
    func testOriginVaultWinsAndDuplicateNamesAreAmbiguous() throws {
        let reference = try XCTUnwrap(WikiReference.parse("[[Note]]").first)
        let root = URL(fileURLWithPath: "/tmp/vault-a")
        let other = URL(fileURLWithPath: "/tmp/vault-b")
        let current = root.appendingPathComponent("Board.md")
        let candidates = [other.appendingPathComponent("Note.md"), root.appendingPathComponent("Note.md")]
        XCTAssertEqual(WikiResolver.resolve(reference, from: current, candidates: candidates, vaultRoots: [root, other]), .found(1))
        XCTAssertEqual(WikiResolver.resolve(reference, from: current, candidates: candidates + [root.appendingPathComponent("nested/Note.md")], vaultRoots: [root, other]), .ambiguous)
    }
}
