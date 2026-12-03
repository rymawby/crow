import Foundation
import XCTest
@testable import CrowApp
import CrowCore

final class LeaderCardActionTests: XCTestCase {
    private func fixtureRoot() throws -> URL {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        addTeardownBlock { try? FileManager.default.removeItem(at: root) }
        return root
    }

    @MainActor private func store(at root: URL, locks: URL? = nil) -> CrowStore {
        CrowStore(
            storage: root.appendingPathComponent("workspace.json"),
            lockProvider: locks.map { FixtureLockProvider(url: $0) } ?? UnlockedProvider()
        )
    }

    @MainActor private func importFiles(_ urls: [URL], into store: CrowStore) async {
        await store.waitForFileOperations()
        store.importFiles(urls)
        await store.waitForFileOperations()
    }

    private func sameFile(_ first: URL, _ second: URL) -> Bool {
        first.resolvingSymlinksInPath().standardizedFileURL == second.resolvingSymlinksInPath().standardizedFileURL
    }

    // MARK: - Command map

    func testLeaderRegistryBindsEditAndRevealAtRoot() throws {
        let edit = LeaderUIState.registry.nodes.first { $0.key == "e" }
        XCTAssertEqual(edit?.label, "Edit selected card…")
        XCTAssertEqual(edit?.actionID, "card.edit")

        let reveal = LeaderUIState.registry.nodes.first { $0.key == "r" }
        XCTAssertEqual(reveal?.label, "Reveal source in Finder")
        XCTAssertEqual(reveal?.actionID, "card.reveal")

        var editSession = LeaderSession(registry: LeaderUIState.registry, origin: "card")
        XCTAssertEqual(editSession.input("e", currentOrigin: "card"), .action("card.edit"))
        XCTAssertEqual(editSession.input("e", currentOrigin: "card"), .closed)

        var revealSession = LeaderSession(registry: LeaderUIState.registry, origin: "card")
        XCTAssertEqual(revealSession.input("r", currentOrigin: "card"), .action("card.reveal"))
    }

    // MARK: - Edit target resolution

    @MainActor func testEditTargetForWorkspaceCardIsItsNoteAndLeavesBytesUnchanged() async throws {
        let root = try fixtureRoot()
        let note = root.appendingPathComponent("note.md")
        let bytes = Data("# Note\nBody.\n".utf8)
        try bytes.write(to: note)
        let store = store(at: root)
        await importFiles([note], into: store)
        let card = try XCTUnwrap(store.cards.first)
        let revision = try XCTUnwrap(card.snapshot?.revision)

        let target = try store.leaderEditTarget(cardID: card.id, expected: revision)
        guard case .note(let id) = target else { return XCTFail("Expected a workspace note target, got \(target)") }
        XCTAssertEqual(id, card.id)
        XCTAssertEqual(try Data(contentsOf: note), bytes)
    }

    @MainActor func testEditTargetForBoardTaskIsTheOwningTaskOnly() async throws {
        let root = try fixtureRoot()
        let boardURL = root.appendingPathComponent("Board.md")
        let text = "## Do\n- [ ] First task\n- [ ] Second task\n  Indented detail\n## Later\n- [ ] Third task\n"
        let bytes = Data(text.utf8)
        try bytes.write(to: boardURL)
        let store = store(at: root)
        await importFiles([boardURL], into: store)
        let card = try XCTUnwrap(store.cards.first)
        let revision = try XCTUnwrap(card.snapshot?.revision)
        let board = KanbanBoard(markdown: text)
        let item = board.columns[0].cards[1]

        let target = try store.leaderEditTarget(cardID: card.id, expected: revision, itemID: item.id)
        guard case .task(let boardID, let itemID, let taskText, let taskRevision) = target else {
            return XCTFail("Expected a board task target, got \(target)")
        }
        XCTAssertEqual(boardID, card.id)
        XCTAssertEqual(itemID, item.id)
        XCTAssertEqual(taskText, "Second task")
        XCTAssertEqual(taskRevision, revision)
        XCTAssertEqual(try Data(contentsOf: boardURL), bytes)
    }

    @MainActor func testEditTargetRejectsUnavailableSource() async throws {
        let root = try fixtureRoot()
        let note = root.appendingPathComponent("note.md")
        try Data("# Note\n".utf8).write(to: note)
        let store = store(at: root)
        await importFiles([note], into: store)
        let card = try XCTUnwrap(store.cards.first)
        let revision = try XCTUnwrap(card.snapshot?.revision)

        try FileManager.default.removeItem(at: note)
        XCTAssertThrowsError(try store.leaderEditTarget(cardID: card.id, expected: revision)) {
            XCTAssertEqual($0 as? LeaderActionError, .unavailable)
        }
    }

    @MainActor func testEditTargetRejectsStaleRevisionAndVanishedTask() async throws {
        let root = try fixtureRoot()
        let boardURL = root.appendingPathComponent("Board.md")
        let original = "## Do\n- [ ] First task\n- [ ] Second task\n"
        try Data(original.utf8).write(to: boardURL)
        let store = store(at: root)
        await importFiles([boardURL], into: store)
        let card = try XCTUnwrap(store.cards.first)
        let revision = try XCTUnwrap(card.snapshot?.revision)
        let second = KanbanBoard(markdown: original).columns[0].cards[1]

        XCTAssertThrowsError(try store.leaderEditTarget(cardID: card.id, expected: Data("stale".utf8), itemID: second.id)) {
            XCTAssertEqual($0 as? LeaderActionError, .stale)
        }

        try Data("## Do\n- [ ] Only task\n".utf8).write(to: boardURL)
        store.refresh()
        await store.waitForFileOperations()
        let refreshed = try XCTUnwrap(store.cards.first)
        let refreshedRevision = try XCTUnwrap(refreshed.snapshot?.revision)
        XCTAssertThrowsError(try store.leaderEditTarget(cardID: card.id, expected: refreshedRevision, itemID: second.id)) {
            XCTAssertEqual($0 as? LeaderActionError, .stale)
        }
        XCTAssertEqual(try String(contentsOf: boardURL, encoding: .utf8), "## Do\n- [ ] Only task\n")
    }

    @MainActor func testNewlyAcquiredLockBlocksEditButNotReveal() async throws {
        let root = try fixtureRoot()
        let note = root.appendingPathComponent("note.md")
        try Data("# Note\nBody.\n".utf8).write(to: note)
        let locks = root.appendingPathComponent("locks.json")
        try JSONEncoder().encode([FileLock]()).write(to: locks)
        let store = store(at: root, locks: locks)
        await importFiles([note], into: store)
        let card = try XCTUnwrap(store.cards.first)
        let revision = try XCTUnwrap(card.snapshot?.revision)

        XCTAssertEqual(store.leaderEditDisabledReason(cardID: card.id, itemID: nil), nil)
        try JSONEncoder().encode([
            FileLock(path: note.resolvingSymlinksInPath().standardizedFileURL.path, owner: "Agent", updated: "2026-12-02T10:00:00Z")
        ]).write(to: locks)

        XCTAssertThrowsError(try store.leaderEditTarget(cardID: card.id, expected: revision)) {
            XCTAssertEqual($0 as? LeaderActionError, .locked(owner: "Agent"))
        }
        XCTAssertNil(store.leaderRevealDisabledReason(cardID: card.id))
        XCTAssertTrue(sameFile(try store.leaderSourceFile(cardID: card.id), note))
    }

    @MainActor func testBoardTaskEditAvailabilityReportsLockedBoard() async throws {
        let root = try fixtureRoot()
        let boardURL = root.appendingPathComponent("Board.md")
        try Data("## Do\n- [ ] Task\n".utf8).write(to: boardURL)
        let locks = root.appendingPathComponent("locks.json")
        try JSONEncoder().encode([
            FileLock(path: boardURL.resolvingSymlinksInPath().standardizedFileURL.path, owner: "Agent", updated: "2026-12-02T10:00:00Z")
        ]).write(to: locks)
        let store = store(at: root, locks: locks)
        await importFiles([boardURL], into: store)
        let card = try XCTUnwrap(store.cards.first)
        let item = try XCTUnwrap(KanbanBoard(markdown: "## Do\n- [ ] Task\n").columns.first?.cards.first)

        XCTAssertEqual(store.leaderEditDisabledReason(cardID: card.id, itemID: item.id), "Locked by Agent.")
        XCTAssertNil(store.leaderRevealDisabledReason(cardID: card.id))
    }

    // MARK: - Reveal target resolution

    @MainActor func testRevealUsesExactWorkspaceNoteAndOwningBoardFile() async throws {
        let root = try fixtureRoot()
        let note = root.appendingPathComponent("note.md")
        let linked = root.appendingPathComponent("linked.md")
        let boardURL = root.appendingPathComponent("Board.md")
        try Data("# Note\n[[linked]]\n".utf8).write(to: note)
        try Data("# Linked\n".utf8).write(to: linked)
        try Data("## Do\n- [ ] Task [[linked]]\n".utf8).write(to: boardURL)
        let store = store(at: root)
        await importFiles([note, linked, boardURL], into: store)

        var revealed: [URL] = []
        store.revealInFinder = { revealed.append($0) }

        let noteCard = try XCTUnwrap(store.cards.first(where: { $0.url.lastPathComponent == "note.md" }))
        let revealedNote = try store.leaderSourceFile(cardID: noteCard.id)
        store.revealInFinder(revealedNote)
        XCTAssertTrue(sameFile(revealedNote, note))
        XCTAssertEqual(revealed.count, 1)
        XCTAssertTrue(sameFile(revealed[0], note))

        revealed.removeAll()
        let boardCard = try XCTUnwrap(store.cards.first(where: { $0.url.lastPathComponent == "Board.md" }))
        let item = try XCTUnwrap(KanbanBoard(markdown: "## Do\n- [ ] Task [[linked]]\n").columns.first?.cards.first)
        _ = try store.leaderEditTarget(cardID: boardCard.id, expected: try XCTUnwrap(boardCard.snapshot?.revision), itemID: item.id)
        let revealedBoard = try store.leaderSourceFile(cardID: boardCard.id)
        store.revealInFinder(revealedBoard)
        XCTAssertTrue(sameFile(revealedBoard, boardURL))
        XCTAssertEqual(revealed.count, 1)
        XCTAssertTrue(sameFile(revealed[0], boardURL))
        XCTAssertFalse(sameFile(revealed[0], linked), "A board task must reveal its owning board, not a linked note.")
    }

    @MainActor func testRevealReportsUnavailableSourceWithoutInvokingFinder() async throws {
        let root = try fixtureRoot()
        let note = root.appendingPathComponent("note.md")
        try Data("# Note\n".utf8).write(to: note)
        let store = store(at: root)
        await importFiles([note], into: store)
        let card = try XCTUnwrap(store.cards.first)
        var revealed: [URL] = []
        store.revealInFinder = { revealed.append($0) }

        try FileManager.default.removeItem(at: note)
        XCTAssertThrowsError(try store.leaderSourceFile(cardID: card.id)) {
            XCTAssertEqual($0 as? LeaderActionError, .unavailable)
        }
        XCTAssertTrue(revealed.isEmpty)
    }

    @MainActor func testRevealStillWorksAfterExternalContentChange() async throws {
        let root = try fixtureRoot()
        let boardURL = root.appendingPathComponent("Board.md")
        let original = "## Do\n- [ ] Task\n"
        try Data(original.utf8).write(to: boardURL)
        let store = store(at: root)
        await importFiles([boardURL], into: store)
        let card = try XCTUnwrap(store.cards.first)
        let oldRevision = try XCTUnwrap(card.snapshot?.revision)

        try Data("## Do\n- [ ] Edited externally\n".utf8).write(to: boardURL)
        store.refresh()
        await store.waitForFileOperations()
        XCTAssertThrowsError(try store.leaderEditTarget(cardID: card.id, expected: oldRevision)) {
            XCTAssertEqual($0 as? LeaderActionError, .stale)
        }
        XCTAssertTrue(sameFile(try store.leaderSourceFile(cardID: card.id), boardURL))
    }

    // MARK: - Popup rows

    @MainActor func testLeaderRowsExposeDisabledReasonsWithoutHidingReveal() async throws {
        let root = try fixtureRoot()
        let note = root.appendingPathComponent("note.md")
        try Data("# Note\n".utf8).write(to: note)
        let store = store(at: root)
        await importFiles([note], into: store)
        let card = try XCTUnwrap(store.cards.first)
        let revision = try XCTUnwrap(card.snapshot?.revision)

        let locked = LeaderUIState(
            origin: .workspace(card.id, .triage, revision),
            destinations: LeaderDestinations(titles: Workflow.allCases.map(\.label), current: 0),
            editDisabledReason: "Locked by Agent.",
            revealDisabledReason: nil
        )
        XCTAssertEqual(locked.rows.first { $0.key == "e" }?.disabledReason, "Locked by Agent.")
        XCTAssertNil(locked.rows.first { $0.key == "r" }?.disabledReason)

        let unavailable = LeaderUIState(
            origin: .workspace(card.id, .triage, revision),
            destinations: LeaderDestinations(titles: Workflow.allCases.map(\.label), current: 0),
            editDisabledReason: nil,
            revealDisabledReason: "The source file is unavailable."
        )
        XCTAssertNil(unavailable.rows.first { $0.key == "e" }?.disabledReason)
        XCTAssertEqual(unavailable.rows.first { $0.key == "r" }?.disabledReason, "The source file is unavailable.")
    }

    @MainActor func testBoardFileExposesJoinAndAgentRows() async throws {
        let root = try fixtureRoot()
        let board = root.appendingPathComponent("board.md")
        try Data("---\n\nkanban-plugin: board\n\n---\n\n## Backlog\n- [ ] Task\n".utf8).write(to: board)
        let store = store(at: root)
        await importFiles([board], into: store)
        let card = try XCTUnwrap(store.cards.first)
        let revision = try XCTUnwrap(card.snapshot?.revision)

        XCTAssertNil(store.agentDisabledReason(cardID: card.id))

        let state = LeaderUIState(
            origin: .board(card.id, 0, revision),
            destinations: LeaderDestinations(titles: ["Backlog"], current: 0),
            agentDisabledReason: nil
        )
        XCTAssertNotNil(state.rows.first { $0.key == "j" }, "Join must be visible from an open board.")
        XCTAssertEqual(state.rows.first { $0.key == "A" }?.label, "Open agent session for board file")
        XCTAssertNil(state.rows.first { $0.key == "A" }?.disabledReason)

        let unavailable = LeaderUIState(
            origin: .workspace(card.id, .triage, revision),
            destinations: LeaderDestinations(titles: Workflow.allCases.map(\.label), current: 0),
            agentDisabledReason: "The source file is locked."
        )
        XCTAssertNotNil(unavailable.rows.first { $0.key == "j" })
        XCTAssertEqual(unavailable.rows.first { $0.key == "A" }?.disabledReason, "The source file is locked.")
    }
}
