import Foundation
import XCTest
@testable import CrowCore
@testable import CrowApp

final class CardCreationNamingTests: XCTestCase {
    func testTitlesRejectBlankAndPathSeparatorsButAllowOrdinaryNames() throws {
        XCTAssertThrowsError(try CardNaming.validateTitle("   "))
        XCTAssertThrowsError(try CardNaming.validateTitle("a/b"))
        XCTAssertThrowsError(try CardNaming.validateTitle("a\\b"))
        XCTAssertEqual(try CardNaming.validateTitle("  Plan notes  "), "Plan notes")
    }

    func testQuickCaptureDerivesSafeNameFromFirstLine() {
        XCTAssertEqual(CardNaming.safeFilename(from: "# Meeting notes\nBody"), "Meeting notes")
        XCTAssertEqual(CardNaming.safeFilename(from: "Plan: launch / review\nBody"), "Plan- launch - review")
        XCTAssertEqual(CardNaming.safeFilename(from: "   \nBody"), "Untitled")
    }

    func testCollisionUsesFirstAvailableNumericSuffixWithoutOverwriting() throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        try Data().write(to: root.appendingPathComponent("Meeting notes.md"))
        try Data().write(to: root.appendingPathComponent("Meeting notes 2.md"))
        XCTAssertEqual(CardNaming.availableName("Meeting notes", in: root), "Meeting notes 3")
        XCTAssertEqual(CardNaming.availableURL("Meeting notes", in: root).lastPathComponent, "Meeting notes 3.md")
    }
}

final class KanbanInsertTaskTests: XCTestCase {
    func testInsertUsesExactColumnIdentityAndTopPosition() throws {
        let source = "---\nkanban-plugin: board\n---\n## Same\n- [ ] Alpha\n  detail\n## Same\n- [ ] Beta\n"
        let board = KanbanBoard(markdown: source)
        let updated = try KanbanEditor.insertTask(markdown: source, columnID: board.columns[1].id, text: "New task\nA note about it")
        XCTAssertEqual(updated, "---\nkanban-plugin: board\n---\n## Same\n- [ ] Alpha\n  detail\n## Same\n- [ ] New task\n  A note about it\n- [ ] Beta\n")
        let parsed = KanbanBoard(markdown: updated)
        XCTAssertEqual(parsed.columns[0].cards.map(\.text), ["Alpha"])
        XCTAssertEqual(parsed.columns[1].cards.map(\.text), ["New task", "Beta"])
        XCTAssertEqual(parsed.columns[1].cards[0].details, ["A note about it"])
    }

    func testInsertWorksForEmptyColumnAndCRLF() throws {
        let source = "## One\r\n## Two\r\n- [ ] Existing\r\n"
        let board = KanbanBoard(markdown: source)
        let updated = try KanbanEditor.insertTask(markdown: source, columnID: board.columns[0].id, text: "First")
        XCTAssertEqual(updated, "## One\r\n- [ ] First\r\n## Two\r\n- [ ] Existing\r\n")
        XCTAssertThrowsError(try KanbanEditor.insertTask(markdown: source, columnID: 999, text: "First"))
    }

    func testInsertPreservesFinalLineWithoutNewline() throws {
        let source = "## Only"
        let board = KanbanBoard(markdown: source)
        XCTAssertEqual(try KanbanEditor.insertTask(markdown: source, columnID: board.columns[0].id, text: "Card"), "## Only\n- [ ] Card")
    }
}

final class WikiTargetCreationTests: XCTestCase {
    func testNestedMissingTargetCreatesEmptyFileAndReusesIt() throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let reference = try XCTUnwrap(WikiReference.parse("[[Projects/New note]]").first)
        let first = try WikiTargetCreation.create(reference: reference, root: root)
        XCTAssertTrue(first.created)
        XCTAssertEqual(first.url.path, root.appendingPathComponent("Projects/New note.md").path)
        XCTAssertEqual(try Data(contentsOf: first.url), Data())
        let second = try WikiTargetCreation.create(reference: reference, root: root)
        XCTAssertFalse(second.created)
        XCTAssertEqual(second.url, first.url)
    }

    func testAbsoluteAndEscapingTargetsAreRejected() throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        for text in ["[[/etc/passwd]]", "[[../Outside]]", "[[Projects/../../Outside]]"] {
            let reference = try XCTUnwrap(WikiReference.parse(text).first)
            XCTAssertThrowsError(try WikiTargetCreation.fileURL(for: reference, root: root))
        }
    }
}

final class NewCardLeaderTests: XCTestCase {
    func testNewGroupRegistersTextAndMarkdownFlows() throws {
        let group = try XCTUnwrap(LeaderUIState.registry.nodes.first { $0.key == "n" })
        XCTAssertEqual(group.label, "New")
        XCTAssertEqual(group.children?.map(\.key), ["t", "m"])
        XCTAssertEqual(group.children?.compactMap(\.actionID), ["new.text", "new.markdown"])
    }

    func testRootRowsKeepNewAvailableWithoutACardAndHideCardCommands() {
        let destinations = LeaderDestinations(titles: Workflow.allCases.map(\.label))
        let noCard = LeaderUIState(origin: .workspace(nil, .work, nil), destinations: destinations)
        XCTAssertEqual(noCard.rows.map(\.key), ["n"])
        let withCard = LeaderUIState(origin: .workspace(UUID(), .work, Data()), destinations: destinations)
        XCTAssertTrue(withCard.rows.contains { $0.key == "n" })
        XCTAssertTrue(withCard.rows.contains { $0.key == "e" })
        var newLevel = withCard
        newLevel.level = .new
        XCTAssertEqual(newLevel.rows.map(\.key), ["t", "m"])
        XCTAssertEqual(newLevel.breadcrumb, "Space › New")
    }
}

final class NewCardStoreTests: XCTestCase {
    private func temporaryRoot() throws -> URL {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        return root
    }

    @MainActor
    func testBoardTextCardInsertsAtTopAndWritesOnlyTheBoard() async throws {
        let root = try temporaryRoot()
        defer { try? FileManager.default.removeItem(at: root) }
        let boardURL = root.appendingPathComponent("Board.md")
        let original = KanbanMarker.newBoardContents + "## Backlog\n- [ ] Existing\n## Done\n"
        try Data(original.utf8).write(to: boardURL)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations()
        let openedBoard = await store.openBoard(url: boardURL)
        let boardID = try XCTUnwrap(openedBoard)
        let card = try XCTUnwrap(store.card(id: boardID))
        let board = KanbanBoard(markdown: try XCTUnwrap(card.snapshot).text)
        let outcome = try store.createTextCard(
            destination: .board(cardID: boardID, columnID: board.columns[0].id, expected: try XCTUnwrap(card.snapshot).revision),
            text: "New card"
        )
        XCTAssertNil(outcome.noteURL)
        XCTAssertFalse(outcome.hidden)
        XCTAssertEqual(store.card(id: boardID)?.snapshot?.text, KanbanMarker.newBoardContents + "## Backlog\n- [ ] New card\n- [ ] Existing\n## Done\n")
        XCTAssertEqual(outcome.itemID, KanbanBoard(markdown: try String(contentsOf: boardURL, encoding: .utf8)).columns[0].cards[0].id)
        XCTAssertEqual(try String(contentsOf: boardURL, encoding: .utf8), store.card(id: boardID)?.snapshot?.text)
    }

    @MainActor
    func testWorkspaceTextCardCreatesBackingNoteWithSuffixAndPlacesCardAtTop() async throws {
        let root = try temporaryRoot()
        let capture = root.appendingPathComponent("Capture")
        try FileManager.default.createDirectory(at: capture, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let existing = root.appendingPathComponent("Existing.md")
        try Data("---\nstatus: work\n---\n# Existing\n".utf8).write(to: existing)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations()
        try store.setCaptureFolder(capture)
        store.importFiles([existing]); await store.waitForFileOperations()
        let first = try store.createTextCard(destination: .workspace(.work), text: "Meeting notes\nKeep the authored body.")
        let note = try XCTUnwrap(first.noteURL)
        XCTAssertEqual(note.lastPathComponent, "Meeting notes.md")
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), "Meeting notes\nKeep the authored body.")
        XCTAssertEqual(store.status(try XCTUnwrap(store.card(id: first.cardID))), .work)
        XCTAssertEqual(store.cards.first?.id, first.cardID)
        let second = try store.createTextCard(destination: .workspace(.work), text: "Meeting notes")
        XCTAssertEqual(second.noteURL?.lastPathComponent, "Meeting notes 2.md")
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), "Meeting notes\nKeep the authored body.")
        XCTAssertEqual(store.cards.first?.id, second.cardID)
    }

    @MainActor
    func testMarkdownBoardCardCreatesVaultRootNoteAndOffersSuffixBeforeOverwriting() async throws {
        let root = try temporaryRoot()
        let vault = root.appendingPathComponent("Vault")
        try FileManager.default.createDirectory(at: vault.appendingPathComponent(".obsidian"), withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let boardURL = vault.appendingPathComponent("Board.md")
        let original = KanbanMarker.newBoardContents + "## Backlog\n"
        try Data(original.utf8).write(to: boardURL)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations()
        let openedBoard = await store.openBoard(url: boardURL)
        let boardID = try XCTUnwrap(openedBoard)
        let card = try XCTUnwrap(store.card(id: boardID))
        let board = KanbanBoard(markdown: try XCTUnwrap(card.snapshot).text)
        let destination = CardDestination.board(cardID: boardID, columnID: board.columns[0].id, expected: try XCTUnwrap(card.snapshot).revision)
        let outcome = try store.createMarkdownCard(destination: destination, title: "Plan")
        XCTAssertEqual(outcome.noteURL?.path, vault.appendingPathComponent("Plan.md").path)
        XCTAssertEqual(try Data(contentsOf: vault.appendingPathComponent("Plan.md")), Data())
        XCTAssertEqual(try String(contentsOf: boardURL, encoding: .utf8), KanbanMarker.newBoardContents + "## Backlog\n- [ ] [[Plan]]\n")
        XCTAssertTrue(store.editing == false)
        XCTAssertNil(store.focused)

        let updatedCard = try XCTUnwrap(store.card(id: boardID))
        let updatedBoard = KanbanBoard(markdown: try XCTUnwrap(updatedCard.snapshot).text)
        let collisionDestination = CardDestination.board(cardID: boardID, columnID: updatedBoard.columns[0].id, expected: try XCTUnwrap(updatedCard.snapshot).revision)
        XCTAssertThrowsError(try store.createMarkdownCard(destination: collisionDestination, title: "Plan")) { error in
            XCTAssertEqual(error as? CardCreationError, .requiresName(proposed: "Plan 2"))
        }
        XCTAssertEqual(try String(contentsOf: boardURL, encoding: .utf8), KanbanMarker.newBoardContents + "## Backlog\n- [ ] [[Plan]]\n")
        let second = try store.createMarkdownCard(destination: collisionDestination, title: "Plan", acceptProposedName: true)
        XCTAssertEqual(second.noteURL?.lastPathComponent, "Plan 2.md")
        XCTAssertEqual(try String(contentsOf: boardURL, encoding: .utf8), KanbanMarker.newBoardContents + "## Backlog\n- [ ] [[Plan 2]]\n- [ ] [[Plan]]\n")
        XCTAssertEqual(try Data(contentsOf: vault.appendingPathComponent("Plan.md")), Data())
    }

    @MainActor
    func testOpeningBoardConnectsItsOwningVaultForLinkDefaults() async throws {
        let root = try temporaryRoot()
        let vault = root.appendingPathComponent("Vault")
        try FileManager.default.createDirectory(at: vault.appendingPathComponent(".obsidian"), withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let boardURL = vault.appendingPathComponent("Board.md")
        try Data((KanbanMarker.newBoardContents + "## Backlog\n").utf8).write(to: boardURL)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations()
        _ = await store.openBoard(url: boardURL)
        await store.waitForVaultIndex()
        XCTAssertEqual(store.workspace.vaults.map { URL(fileURLWithPath: $0.path).resolvingSymlinksInPath().standardizedFileURL.path },
                       [vault.resolvingSymlinksInPath().standardizedFileURL.path])
    }

    @MainActor
    func testNewVaultNoteResolvesWithoutWaitingForAFullReindex() async throws {
        let root = try temporaryRoot()
        let vault = root.appendingPathComponent("Vault")
        try FileManager.default.createDirectory(at: vault.appendingPathComponent(".obsidian"), withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let boardURL = vault.appendingPathComponent("Board.md")
        try Data((KanbanMarker.newBoardContents + "## Backlog\n").utf8).write(to: boardURL)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations()
        let openedBoard = await store.openBoard(url: boardURL)
        let boardID = try XCTUnwrap(openedBoard)
        let card = try XCTUnwrap(store.card(id: boardID))
        let board = KanbanBoard(markdown: try XCTUnwrap(card.snapshot).text)
        let outcome = try store.createMarkdownCard(
            destination: .board(cardID: boardID, columnID: board.columns[0].id, expected: try XCTUnwrap(card.snapshot).revision),
            title: "Resolved note"
        )
        let reference = try XCTUnwrap(WikiReference.parse("[[Resolved note]]").first)
        guard case .found(let index) = store.resolveWiki(reference, source: boardURL, candidates: store.wikiCandidates) else {
            return XCTFail("The new note should resolve immediately")
        }
        XCTAssertEqual(store.wikiCandidates[index].resolvingSymlinksInPath().standardizedFileURL, outcome.noteURL?.resolvingSymlinksInPath().standardizedFileURL)
    }

    @MainActor
    func testWorkspaceMarkdownCardRegistersNewNoteAtTopOfColumn() async throws {
        let root = try temporaryRoot()
        let capture = root.appendingPathComponent("Capture")
        try FileManager.default.createDirectory(at: capture, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let existing = root.appendingPathComponent("Existing.md")
        try Data("---\nstatus: backlog\n---\n# Existing\n".utf8).write(to: existing)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations()
        try store.setCaptureFolder(capture)
        store.importFiles([existing]); await store.waitForFileOperations()
        let outcome = try store.createMarkdownCard(destination: .workspace(.backlog), title: "New note")
        XCTAssertEqual(outcome.noteURL?.lastPathComponent, "New note.md")
        XCTAssertEqual(store.status(try XCTUnwrap(store.card(id: outcome.cardID))), .backlog)
        XCTAssertEqual(store.cards.first?.id, outcome.cardID)
        XCTAssertNotNil(store.member(id: outcome.cardID))
        XCTAssertEqual(try Data(contentsOf: capture.appendingPathComponent("New note.md")), Data())
    }

    @MainActor
    func testSavingAndViewingCardWithMissingLinkPreservesItUntilExplicitActivation() async throws {
        let root = try temporaryRoot()
        let vault = root.appendingPathComponent("Vault")
        try FileManager.default.createDirectory(at: vault.appendingPathComponent(".obsidian"), withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let boardURL = vault.appendingPathComponent("Board.md")
        let original = KanbanMarker.newBoardContents + "## Do\n- [ ] [[Projects/New note]]\n"
        try Data(original.utf8).write(to: boardURL)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations()
        let openedBoard = await store.openBoard(url: boardURL)
        let boardID = try XCTUnwrap(openedBoard)
        let card = try XCTUnwrap(store.card(id: boardID))
        let itemID = KanbanBoard(markdown: try XCTUnwrap(card.snapshot).text).columns[0].cards[0].id
        XCTAssertEqual(try String(contentsOf: boardURL, encoding: .utf8), original)
        XCTAssertFalse(FileManager.default.fileExists(atPath: vault.appendingPathComponent("Projects/New note.md").path))

        let created = try store.createMissingWikiTarget(cardID: boardID, itemID: itemID)
        XCTAssertEqual(created.path, vault.appendingPathComponent("Projects/New note.md").path)
        XCTAssertEqual(try Data(contentsOf: created), Data())
        XCTAssertEqual(try String(contentsOf: boardURL, encoding: .utf8), original)
        XCTAssertEqual(try store.createMissingWikiTarget(cardID: boardID, itemID: itemID), created)
    }

    @MainActor
    func testRetryReusesSavedNoteAndDoesNotDuplicateBoardCard() async throws {
        let root = try temporaryRoot()
        let vault = root.appendingPathComponent("Vault")
        try FileManager.default.createDirectory(at: vault.appendingPathComponent(".obsidian"), withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let boardURL = vault.appendingPathComponent("Board.md")
        try Data((KanbanMarker.newBoardContents + "## Backlog\n").utf8).write(to: boardURL)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations()
        let openedBoard = await store.openBoard(url: boardURL)
        let boardID = try XCTUnwrap(openedBoard)
        let card = try XCTUnwrap(store.card(id: boardID))
        let board = KanbanBoard(markdown: try XCTUnwrap(card.snapshot).text)
        let stale = CardDestination.board(cardID: boardID, columnID: board.columns[0].id, expected: Data([0]))
        let savedNote = vault.appendingPathComponent("Plan.md")
        try Data().write(to: savedNote)
        XCTAssertThrowsError(try store.createMarkdownCard(destination: stale, title: "Plan", noteURL: savedNote)) { error in
            guard case .partiallySaved(_, let url) = error as? CardCreationError else { return XCTFail("expected partial failure") }
            XCTAssertEqual(url, savedNote)
        }
        XCTAssertEqual(try Data(contentsOf: savedNote), Data())
        let freshCard = try XCTUnwrap(store.card(id: boardID))
        let freshBoard = KanbanBoard(markdown: try XCTUnwrap(freshCard.snapshot).text)
        let retry = try store.createMarkdownCard(
            destination: .board(cardID: boardID, columnID: freshBoard.columns[0].id, expected: try XCTUnwrap(freshCard.snapshot).revision),
            title: "Plan",
            noteURL: savedNote
        )
        XCTAssertEqual(retry.noteURL, savedNote)
        XCTAssertEqual(try String(contentsOf: boardURL, encoding: .utf8), KanbanMarker.newBoardContents + "## Backlog\n- [ ] [[Plan]]\n")
    }

    @MainActor
    func testLockedBoardPreservesBytesAndDoesNotCreateNote() async throws {
        let root = try temporaryRoot()
        let vault = root.appendingPathComponent("Vault")
        try FileManager.default.createDirectory(at: vault.appendingPathComponent(".obsidian"), withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let boardURL = vault.appendingPathComponent("Board.md"), locks = root.appendingPathComponent("locks.json")
        let original = KanbanMarker.newBoardContents + "## Backlog\n"
        try Data(original.utf8).write(to: boardURL)
        try JSONEncoder().encode([FileLock(path: boardURL.path, owner: "fixture", updated: "now")]).write(to: locks)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: FixtureLockProvider(url: locks))
        await store.waitForFileOperations()
        let openedBoard = await store.openBoard(url: boardURL)
        let boardID = try XCTUnwrap(openedBoard)
        let card = try XCTUnwrap(store.card(id: boardID))
        let board = KanbanBoard(markdown: try XCTUnwrap(card.snapshot).text)
        XCTAssertThrowsError(try store.createMarkdownCard(
            destination: .board(cardID: boardID, columnID: board.columns[0].id, expected: try XCTUnwrap(card.snapshot).revision),
            title: "Plan"
        ))
        XCTAssertEqual(try String(contentsOf: boardURL, encoding: .utf8), original)
        XCTAssertFalse(FileManager.default.fileExists(atPath: vault.appendingPathComponent("Plan.md").path))
    }

    @MainActor
    func testFilteredOutNewCardIsReportedHiddenWhileBoardStillChanges() async throws {
        let root = try temporaryRoot()
        defer { try? FileManager.default.removeItem(at: root) }
        let boardURL = root.appendingPathComponent("Board.md")
        try Data((KanbanMarker.newBoardContents + "## Backlog\n").utf8).write(to: boardURL)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations()
        let openedBoard = await store.openBoard(url: boardURL)
        let boardID = try XCTUnwrap(openedBoard)
        store.setBoardFilter("nothing matches", for: boardURL)
        let card = try XCTUnwrap(store.card(id: boardID))
        let board = KanbanBoard(markdown: try XCTUnwrap(card.snapshot).text)
        let outcome = try store.createTextCard(
            destination: .board(cardID: boardID, columnID: board.columns[0].id, expected: try XCTUnwrap(card.snapshot).revision),
            text: "Visible card"
        )
        XCTAssertTrue(outcome.hidden)
        XCTAssertTrue(try String(contentsOf: boardURL, encoding: .utf8).contains("Visible card"))
        XCTAssertEqual(store.boardFilter(for: boardURL), "nothing matches")
    }
}
