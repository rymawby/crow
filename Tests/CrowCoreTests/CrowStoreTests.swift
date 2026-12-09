import Foundation
import XCTest
@testable import CrowApp
import CrowCore

final class CrowStoreTests: XCTestCase {
    @MainActor func testDraftPayloadRejectsChangedFileAndPreservesContents() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let note = root.appendingPathComponent("fixture.md")
        try Data("# Original\n".utf8).write(to: note)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations(); store.importFiles([note]); await store.waitForFileOperations()
        let card = try XCTUnwrap(store.cards.first), revision = try XCTUnwrap(card.snapshot?.revision)
        XCTAssertEqual(try store.leaderText(cardID: card.id, expected: revision, itemID: nil), "# Original\n")
        try Data("# External\n".utf8).write(to: note)
        XCTAssertThrowsError(try store.leaderText(cardID: card.id, expected: revision, itemID: nil))
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), "# External\n")
    }
    @MainActor func testLeaderMoveKeepsFilteredViewAndSourceBytes() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let urls = (0...1).map { root.appendingPathComponent("\($0).md") }
        let bytes = Data("---\nstatus: backlog\n---\n# Fixture\n".utf8)
        for url in urls { try bytes.write(to: url) }
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations(); store.importFiles(urls); await store.waitForFileOperations()
        store.switchView("Backlog")
        let id = try XCTUnwrap(store.selected)
        XCTAssertTrue(store.moveWorkspaceCard(id, to: .work))
        XCTAssertEqual(store.view, "Backlog")
        XCTAssertNotEqual(store.selected, id)
        XCTAssertEqual(store.status(try XCTUnwrap(store.cards.first(where: { $0.id == id }))), .work)
        for url in urls { XCTAssertEqual(try Data(contentsOf: url), bytes) }
    }
    @MainActor func testLeaderReadOffersResolvedLinkedNotesAndOwningBoardLabel() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let note = root.appendingPathComponent("fixture.md")
        let other = root.appendingPathComponent("other.md")
        let board = root.appendingPathComponent("board.md")
        try Data("# Fixture\nSee [[Other]].\n".utf8).write(to: note)
        try Data("# Other\n".utf8).write(to: other)
        try Data("## Do\n- [ ] Task [[Other]]\n".utf8).write(to: board)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations(); store.importFiles([note, other, board]); await store.waitForFileOperations()
        let card = try XCTUnwrap(store.cards.first(where: { $0.url.lastPathComponent == "fixture.md" }))
        let read = try store.leaderRead(cardID: card.id, expected: try XCTUnwrap(card.snapshot?.revision))
        XCTAssertEqual(read.fileLabel, "Source file")
        XCTAssertEqual(read.links.map(\.label), ["Source file", "Other"])
        XCTAssertEqual(read.links.map(\.key), ["1", "2"])
        let boardCard = try XCTUnwrap(store.cards.first(where: { $0.url.lastPathComponent == "board.md" }))
        let boardRead = try store.leaderRead(cardID: boardCard.id, expected: try XCTUnwrap(boardCard.snapshot?.revision), itemID: 1)
        XCTAssertEqual(boardRead.fileLabel, "Card")
        XCTAssertFalse(boardRead.links.contains { $0.label == "Card" })
        XCTAssertTrue(boardRead.links.contains { $0.label == "Other" })
    }
    @MainActor func testOpenBoardRefsPersistAndResolveWorkspaceCard() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let board = root.appendingPathComponent("Board.md")
        try Data("## Backlog\n- [ ] Task\n".utf8).write(to: board)
        let storage = root.appendingPathComponent("workspace.json")
        let store = CrowStore(storage: storage, lockProvider: UnlockedProvider())
        await store.waitForFileOperations(); store.importFiles([board]); await store.waitForFileOperations()
        let card = try XCTUnwrap(store.cards.first)
        store.registerOpenBoard(cardID: card.id)
        XCTAssertEqual(store.workspace.openBoards.map(\.path), [board.resolvingSymlinksInPath().standardizedFileURL.path])
        XCTAssertEqual(store.workspace.currentBoardPath, store.workspace.openBoards.first?.path)
        let restored = CrowStore(storage: storage, lockProvider: UnlockedProvider())
        await restored.waitForFileOperations()
        let ref = try XCTUnwrap(restored.workspace.openBoards.first)
        XCTAssertEqual(restored.resolveBoardRef(ref), restored.cards.first?.id)
        restored.closeOpenBoard(path: ref.path)
        XCTAssertTrue(restored.workspace.openBoards.isEmpty)
        XCTAssertNil(restored.workspace.currentBoardPath)
    }
    @MainActor func testOpenBoardRefsPersistAndResolveVaultBoard() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        let vault = root.appendingPathComponent("Vault")
        try FileManager.default.createDirectory(at: vault.appendingPathComponent(".obsidian"), withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let board = vault.appendingPathComponent("Board.md")
        try Data("## Backlog\n- [ ] Task\n".utf8).write(to: board)
        let storage = root.appendingPathComponent("workspace.json")
        let store = CrowStore(storage: storage, lockProvider: UnlockedProvider())
        let bookmark = try vault.bookmarkData(options: .withSecurityScope, includingResourceValuesForKeys: nil, relativeTo: nil)
        store.workspace.vaults = [VaultSource(bookmark: bookmark, path: vault.path)]
        store.restoreVault(); await store.waitForVaultIndex()
        store.ensureVaultNote(board)
        for _ in 0..<100 where store.linkedCards.isEmpty { try await Task.sleep(nanoseconds: 20_000_000) }
        let card = try XCTUnwrap(store.linkedCards.values.first(where: { $0.url.lastPathComponent == "Board.md" }))
        store.registerOpenBoard(cardID: card.id)
        XCTAssertNil(store.workspace.openBoards.first?.cardID)
        let restored = CrowStore(storage: storage, lockProvider: UnlockedProvider())
        restored.workspace.vaults = [VaultSource(bookmark: bookmark, path: vault.path)]
        restored.restoreVault(); await restored.waitForVaultIndex()
        let ref = try XCTUnwrap(restored.workspace.openBoards.first)
        XCTAssertNil(restored.resolveBoardRef(ref))
        restored.ensureVaultNote(URL(fileURLWithPath: ref.path))
        for _ in 0..<100 where restored.resolveBoardRef(ref) == nil { try await Task.sleep(nanoseconds: 20_000_000) }
        XCTAssertNotNil(restored.resolveBoardRef(ref))
    }
    @MainActor func testLeaderBoardTargetsFindsLinkedBoardsFromBoardTask() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let parent = root.appendingPathComponent("parent.md")
        let child = root.appendingPathComponent("Child Board.md")
        let plain = root.appendingPathComponent("Plain Note.md")
        let linkNote = root.appendingPathComponent("link-note.md")
        try Data("## Do\n- [ ] [[Child Board]]\n- [ ] [[Plain Note]]\n".utf8).write(to: parent)
        try Data("## Backlog\n- [ ] Child task\n".utf8).write(to: child)
        try Data("# Plain Note\n".utf8).write(to: plain)
        try Data("# Link note\n[[Child Board]]\n".utf8).write(to: linkNote)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations(); store.importFiles([parent, child, plain, linkNote]); await store.waitForFileOperations()
        let parentCard = try XCTUnwrap(store.cards.first(where: { $0.url.lastPathComponent == "parent.md" }))
        let childCard = try XCTUnwrap(store.cards.first(where: { $0.url.lastPathComponent == "Child Board.md" }))
        let linkCard = try XCTUnwrap(store.cards.first(where: { $0.url.lastPathComponent == "link-note.md" }))

        let linked = store.leaderBoardTargets(cardID: parentCard.id, itemID: 1)
        XCTAssertEqual(linked.map(\.title), ["Child Board"])
        XCTAssertEqual(linked.first?.cardID, childCard.id)
        XCTAssertTrue(store.leaderBoardTargets(cardID: parentCard.id, itemID: 2).isEmpty)

        let own = store.leaderBoardTargets(cardID: childCard.id, itemID: nil)
        XCTAssertEqual(own.map(\.cardID), [childCard.id])
        let linkedFromNote = store.leaderBoardTargets(cardID: linkCard.id, itemID: nil)
        XCTAssertEqual(linkedFromNote.map(\.cardID), [childCard.id])
    }
    @MainActor func testLeaderBoardTargetsLoadsLinkedVaultBoard() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        let vault = root.appendingPathComponent("Vault")
        try FileManager.default.createDirectory(at: vault.appendingPathComponent(".obsidian"), withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let parent = vault.appendingPathComponent("Parent.md")
        let child = vault.appendingPathComponent("Child Board.md")
        try Data("## Do\n- [ ] [[Child Board]]\n".utf8).write(to: parent)
        try Data("## Backlog\n- [ ] Child task\n".utf8).write(to: child)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations(); store.importFiles([parent]); await store.waitForFileOperations()
        let bookmark = try vault.bookmarkData(options: .withSecurityScope, includingResourceValuesForKeys: nil, relativeTo: nil)
        store.workspace.vaults = [VaultSource(bookmark: bookmark, path: vault.path)]
        store.restoreVault()
        await store.waitForVaultIndex()
        let parentCard = try XCTUnwrap(store.cards.first(where: { $0.url.lastPathComponent == "Parent.md" }))
        _ = store.leaderBoardTargets(cardID: parentCard.id, itemID: 1)
        for _ in 0..<100 where store.linkedCards.isEmpty {
            try await Task.sleep(nanoseconds: 20_000_000)
        }
        let targets = store.leaderBoardTargets(cardID: parentCard.id, itemID: 1)
        XCTAssertEqual(targets.map(\.title), ["Child Board"])
    }
    @MainActor func testObsidianAppURLUsesOwningVaultAndNestedPath() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        let vault = root.appendingPathComponent("My Vault")
        let notes = vault.appendingPathComponent("Notes")
        try FileManager.default.createDirectory(at: vault.appendingPathComponent(".obsidian"), withIntermediateDirectories: true)
        try FileManager.default.createDirectory(at: notes, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let note = notes.appendingPathComponent("Alpha.md")
        let outside = root.appendingPathComponent("Outside.md")
        try Data("# Alpha\n".utf8).write(to: note)
        try Data("# Outside\n".utf8).write(to: outside)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations(); store.importFiles([note, outside]); await store.waitForFileOperations()
        let card = try XCTUnwrap(store.cards.first(where: { $0.url.lastPathComponent == "Alpha.md" }))
        let url = try XCTUnwrap(store.obsidianAppURL(cardID: card.id))
        let components = try XCTUnwrap(URLComponents(url: url, resolvingAgainstBaseURL: false))
        XCTAssertEqual(components.scheme, "obsidian")
        XCTAssertEqual(components.host, "open")
        XCTAssertEqual(components.queryItems?.first { $0.name == "vault" }?.value, "My Vault")
        XCTAssertEqual(components.queryItems?.first { $0.name == "file" }?.value, "Notes/Alpha")
        let outsideCard = try XCTUnwrap(store.cards.first(where: { $0.url.lastPathComponent == "Outside.md" }))
        XCTAssertNil(store.obsidianAppURL(cardID: outsideCard.id))
    }
    @MainActor func testMultipleVaultsAndIndividualFileSurviveRestartWithoutModifyingNotes() async throws {
        let base = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        let a = base.appendingPathComponent("A"), b = base.appendingPathComponent("B")
        try FileManager.default.createDirectory(at: a, withIntermediateDirectories: true)
        try FileManager.default.createDirectory(at: b, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: base) }
        let first = a.appendingPathComponent("Note.md"), second = b.appendingPathComponent("Note.md"), standalone = base.appendingPathComponent("Standalone.md")
        for url in [first, second, standalone] { try "## Fixture\n- [ ] Task\n".write(to: url, atomically: true, encoding: .utf8) }
        let location = base.appendingPathComponent("workspace.json")
        let store = CrowStore(storage: location, lockProvider: UnlockedProvider())
        await store.waitForFileOperations()
        store.addVault(a); store.addVault(b); store.importFiles([standalone])
        await store.waitForFileOperations(); await store.waitForVaultIndex()
        XCTAssertEqual(store.workspace.vaults.count, 2)
        XCTAssertEqual(store.workspace.files.count, 1)
        XCTAssertEqual(Set(store.vaultURLs.map(\.lastPathComponent)), ["Note.md"])
        XCTAssertEqual(store.vaultURLs.count, 2)
        let indexedFirst = try XCTUnwrap(store.vaultURLs.first(where: { $0.path.contains("/A/") }))
        store.ensureVaultNote(indexedFirst)
        for _ in 0..<100 where store.linkedCards[indexedFirst] == nil { try await Task.sleep(nanoseconds: 10_000_000) }
        let linked = try XCTUnwrap(store.linkedCards[indexedFirst])
        XCTAssertEqual(linked.snapshot?.text, "## Fixture\n- [ ] Task\n")
        XCTAssertEqual(store.workspace.files.count, 1)
        let restored = CrowStore(storage: location, lockProvider: UnlockedProvider())
        await restored.waitForFileOperations(); await restored.waitForVaultIndex()
        XCTAssertEqual(restored.workspace.vaults.count, 2)
        XCTAssertEqual(restored.workspace.files.count, 1)
        XCTAssertEqual(restored.vaultURLs.count, 2)
        restored.removeVault(restored.workspace.vaults[0].id); await restored.waitForVaultIndex()
        XCTAssertEqual(restored.workspace.vaults.count, 1)
        XCTAssertEqual(restored.workspace.files.count, 1)
        for url in [first, second, standalone] { XCTAssertEqual(try String(contentsOf: url, encoding: .utf8), "## Fixture\n- [ ] Task\n") }
    }
    private final class ReadGate: @unchecked Sendable {
        let lock = NSLock()
        let resume = DispatchSemaphore(value: 0)
        var count = 0
        func next() -> Int { lock.lock(); defer { lock.unlock() }; count += 1; return count }
    }
    private final class ReadPolicy: @unchecked Sendable {
        private let lock = NSLock()
        private var blocked = true
        func allow() { lock.lock(); defer { lock.unlock() }; blocked = false }
        func shouldBlock() -> Bool { lock.lock(); defer { lock.unlock() }; return blocked }
    }
    @MainActor func testBoardMoveProtectsExternalEditsAndLocks() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let note = root.appendingPathComponent("board.md"), locks = root.appendingPathComponent("locks.json")
        let original = "## One\n- [ ] Item\n## Two\n"
        try Data(original.utf8).write(to: note); try Data("[]".utf8).write(to: locks)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: FixtureLockProvider(url: locks))
        await store.waitForFileOperations(); store.importFiles([note]); await store.waitForFileOperations()
        let card = try XCTUnwrap(store.cards.first), snapshot = try XCTUnwrap(card.snapshot)
        let board = KanbanBoard(markdown: original)
        try Data("external edit".utf8).write(to: note, options: .atomic)
        XCTAssertFalse(store.moveKanbanItem(boardID: card.id, itemID: board.columns[0].cards[0].id, destinationID: board.columns[1].id, expected: snapshot.revision))
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), "external edit")
        await store.waitForFileOperations()
        try Data(original.utf8).write(to: note, options: .atomic); store.refresh(); await store.waitForFileOperations()
        let refreshed = try XCTUnwrap(store.cards.first?.snapshot)
        try JSONEncoder().encode([FileLock(path: note.path, owner: "fixture", updated: "now")]).write(to: locks)
        XCTAssertFalse(store.moveKanbanItem(boardID: card.id, itemID: board.columns[0].cards[0].id, destinationID: board.columns[1].id, expected: refreshed.revision))
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), original)
    }
    @MainActor func testWorkspaceKeyboardMovesPersistWithoutEditingNotes() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let urls = (1...3).map { root.appendingPathComponent("\($0).md") }
        let bytes = Data("---\nstatus: backlog\n---\n# Fixture\n".utf8)
        for url in urls { try bytes.write(to: url) }
        let location = root.appendingPathComponent("workspace.json")
        let store = CrowStore(storage: location, lockProvider: UnlockedProvider())
        await store.waitForFileOperations(); store.importFiles(urls); await store.waitForFileOperations()
        let original = store.cards.map(\.id)
        store.selected = original[1]
        XCTAssertTrue(store.moveWorkspaceSelection("moveUp"))
        XCTAssertEqual(store.cards.map(\.id), [original[1], original[0], original[2]])
        XCTAssertTrue(store.moveWorkspaceSelection("moveRight"))
        XCTAssertEqual(store.status(try XCTUnwrap(store.cards.first(where: { $0.id == original[1] }))), .work)
        let restored = CrowStore(storage: location, lockProvider: UnlockedProvider()); await restored.waitForFileOperations()
        XCTAssertEqual(restored.workspace.files.map(\.id), store.workspace.files.map(\.id))
        XCTAssertEqual(restored.status(try XCTUnwrap(restored.cards.first(where: { $0.id == original[1] }))), .work)
        for url in urls { XCTAssertEqual(try Data(contentsOf: url), bytes) }
    }
    @MainActor func testImportKeepsDistinctFilesAndReportsUnsupportedSelection() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        let a = root.appendingPathComponent("a"), b = root.appendingPathComponent("b")
        try FileManager.default.createDirectory(at: a, withIntermediateDirectories: true)
        try FileManager.default.createDirectory(at: b, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let first = a.appendingPathComponent("same.md"), second = b.appendingPathComponent("same.md")
        let alias = root.appendingPathComponent("alias.md"), invalid = root.appendingPathComponent("bad.txt")
        let bytes = Data("# Fixture\nBody\n".utf8)
        try bytes.write(to: first); try bytes.write(to: second); try bytes.write(to: invalid)
        try FileManager.default.createSymbolicLink(at: alias, withDestinationURL: first)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations()
        store.importFiles([first, second, alias, invalid])
        await store.waitForFileOperations()
        XCTAssertEqual(store.workspace.files.count, 2)
        XCTAssertEqual(store.cards.count, 2)
        XCTAssertEqual(store.importFailures.count, 1)
        XCTAssertEqual(try Data(contentsOf: first), bytes)
        XCTAssertEqual(try Data(contentsOf: second), bytes)
        store.importFiles([first])
        await store.waitForFileOperations()
        XCTAssertEqual(store.workspace.files.count, 2)
    }

    @MainActor func testCorruptWorkspaceIsNotOverwrittenByImport() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let state = root.appendingPathComponent("workspace.json"), note = root.appendingPathComponent("note.md")
        let corrupt = Data("not json".utf8)
        try corrupt.write(to: state); try Data("# note".utf8).write(to: note)
        let store = CrowStore(storage: state, lockProvider: UnlockedProvider())
        await store.waitForFileOperations()
        XCTAssertNotNil(store.workspaceError)
        store.importFiles([note])
        await store.waitForFileOperations()
        XCTAssertEqual(try Data(contentsOf: state), corrupt)
        XCTAssertTrue(store.workspace.files.isEmpty)
    }
    @MainActor func testDirtyDraftSurvivesExternalEditAndSaveIsBlocked() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let note = root.appendingPathComponent("note.md")
        try Data("# Original\n".utf8).write(to: note)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations(); store.importFiles([note]); await store.waitForFileOperations()
        let card = try XCTUnwrap(store.cards.first)
        store.open(card); store.beginEdit(); store.draft = "# Draft\n"
        try Data("# External\n".utf8).write(to: note, options: .atomic)
        XCTAssertFalse(store.save())
        XCTAssertEqual(store.draft, "# Draft\n")
        XCTAssertEqual(store.conflict?.text, "# External\n")
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), "# External\n")
    }
    @MainActor func testFixtureLockBlocksDirtySaveAndReleaseRechecksDisk() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let note = root.appendingPathComponent("note.md"), locks = root.appendingPathComponent("locks.json")
        try Data("# Original\n".utf8).write(to: note); try Data("[]".utf8).write(to: locks)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: FixtureLockProvider(url: locks))
        await store.waitForFileOperations(); store.importFiles([note]); await store.waitForFileOperations()
        let card = try XCTUnwrap(store.cards.first)
        store.open(card); store.beginEdit(); store.draft = "# Draft\n"
        let fixture = [FileLock(path: note.path, owner: "Fixture", updated: "now")]
        try JSONEncoder().encode(fixture).write(to: locks)
        XCTAssertFalse(store.save())
        XCTAssertEqual(store.draft, "# Draft\n")
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), "# Original\n")
        try Data("# External\n".utf8).write(to: note, options: .atomic)
        try Data("[]".utf8).write(to: locks)
        store.poll(); await store.waitForFileOperations()
        XCTAssertFalse(store.save())
        XCTAssertEqual(store.conflict?.text, "# External\n")
        XCTAssertEqual(store.draft, "# Draft\n")
    }
    @MainActor func testUnavailableLockProviderBlocksSaveAndPreservesDraft() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let note = root.appendingPathComponent("note.md"), locks = root.appendingPathComponent("locks.json")
        try Data("# Original\n".utf8).write(to: note); try Data("[]".utf8).write(to: locks)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: FixtureLockProvider(url: locks))
        await store.waitForFileOperations(); store.importFiles([note]); await store.waitForFileOperations()
        store.open(try XCTUnwrap(store.cards.first)); store.beginEdit(); store.draft = "# Draft\n"
        try Data("invalid json".utf8).write(to: locks)
        XCTAssertFalse(store.save())
        XCTAssertNotNil(store.lockProviderError)
        XCTAssertEqual(store.draft, "# Draft\n")
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), "# Original\n")
    }
    @MainActor func testCancellingBatchRetainsLoadedCardsAndLeavesFilesUntouched() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let bytes = Data("# Fixture\n".utf8)
        let files = try (0..<20).map { index -> URL in
            let url = root.appendingPathComponent("\(index).md"); try bytes.write(to: url); return url
        }
        let entered = expectation(description: "Tenth read reached")
        let gate = ReadGate()
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider()) { url in
            if gate.next() == 10 { entered.fulfill(); gate.resume.wait() }
            return try FileRepository.read(url)
        }
        await store.waitForFileOperations(); store.importFiles(files)
        await fulfillment(of: [entered], timeout: 5)
        store.cancelReads(); gate.resume.signal(); await store.waitForFileOperations()
        XCTAssertEqual(store.workspace.files.count, 20)
        XCTAssertEqual(store.cards.filter { $0.snapshot != nil }.count, 10)
        XCTAssertEqual(store.cards.filter { $0.error?.contains("cancelled") == true }.count, 10)
        for file in files { XCTAssertEqual(try Data(contentsOf: file), bytes) }
    }
    @MainActor func testPartialReadFailureKeepsOtherCardsAndRetryRecovers() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let good = root.appendingPathComponent("good.md"), denied = root.appendingPathComponent("denied.md")
        try Data("# Good".utf8).write(to: good); try Data("# Denied".utf8).write(to: denied)
        let policy = ReadPolicy()
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider()) { url in
            if url.lastPathComponent == "denied.md" && policy.shouldBlock() { throw CocoaError(.fileReadNoPermission) }
            return try FileRepository.read(url)
        }
        await store.waitForFileOperations(); store.importFiles([good, denied]); await store.waitForFileOperations()
        XCTAssertEqual(store.cards.filter { $0.snapshot != nil }.count, 1)
        XCTAssertNotNil(store.cards.first { $0.url.lastPathComponent == "denied.md" }?.error)
        policy.allow(); store.refresh(); await store.waitForFileOperations()
        XCTAssertEqual(store.cards.filter { $0.snapshot != nil }.count, 2)
    }
    @MainActor func testDeletedTargetDoesNotGetRecreatedByDirtySave() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let note = root.appendingPathComponent("note.md")
        try Data("# Original\n".utf8).write(to: note)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations(); store.importFiles([note]); await store.waitForFileOperations()
        store.open(try XCTUnwrap(store.cards.first)); store.beginEdit(); store.draft = "# Draft\n"
        try FileManager.default.removeItem(at: note)
        store.refresh(); await store.waitForFileOperations()
        XCTAssertFalse(store.save())
        XCTAssertFalse(FileManager.default.fileExists(atPath: note.path))
        XCTAssertEqual(store.draft, "# Draft\n")
    }
    @MainActor func testViewSelectionAndPlacementSurviveSwitchesAndRelaunch() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let backlog = root.appendingPathComponent("backlog.md"), triage = root.appendingPathComponent("triage.md")
        let original = Data("---\nstatus: backlog\n---\n# Backlog\n".utf8)
        try original.write(to: backlog); try Data("# Triage\n".utf8).write(to: triage)
        let state = root.appendingPathComponent("workspace.json")
        let store = CrowStore(storage: state, lockProvider: UnlockedProvider())
        await store.waitForFileOperations(); store.importFiles([backlog, triage]); await store.waitForFileOperations()
        let a = try XCTUnwrap(store.cards.first { $0.url.lastPathComponent == "backlog.md" })
        let b = try XCTUnwrap(store.cards.first { $0.url.lastPathComponent == "triage.md" })
        store.selected = a.id; store.switchView("Triage"); XCTAssertEqual(store.selected, b.id)
        store.switchView("All work"); XCTAssertEqual(store.selected, a.id)
        store.move(a.id, to: .work); await store.waitForFileOperations(); store.switchView("Work")
        let restored = CrowStore(storage: state, lockProvider: UnlockedProvider())
        await restored.waitForFileOperations()
        XCTAssertEqual(restored.view, "Work")
        XCTAssertEqual(restored.status(try XCTUnwrap(restored.cards.first { $0.id == a.id })), .work)
        XCTAssertEqual(try Data(contentsOf: backlog), original)
    }
    @MainActor func testExternalBoardOpenRecordsRecentsAndPreservesMembership() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let first = root.appendingPathComponent("First.md"), second = root.appendingPathComponent("Second.md")
        let board = KanbanMarker.newBoardContents + "## Do\n- [ ] Alpha\n"
        try Data(board.utf8).write(to: first); try Data(board.utf8).write(to: second)
        let state = root.appendingPathComponent("workspace.json")
        let store = CrowStore(storage: state, lockProvider: UnlockedProvider())
        await store.waitForFileOperations()
        let firstID = await store.openBoard(url: first)
        XCTAssertNotNil(firstID)
        XCTAssertTrue(store.workspace.files.isEmpty)
        XCTAssertEqual(store.workspace.recentBoards.map(\.path), [first.path])
        XCTAssertEqual(store.allCards.count, 1)
        XCTAssertEqual(store.boardFilter(for: first), "")
        store.setBoardFilter("alpha", for: first)
        XCTAssertEqual(store.boardFilter(for: first), "alpha")
        store.setBoardFilter("beta", for: first)
        _ = await store.openBoard(url: second)
        _ = await store.openBoard(url: first)
        XCTAssertEqual(store.workspace.recentBoards.map(\.path), [first.path, second.path])
        let beforeExternal = store.card(id: try XCTUnwrap(firstID))?.snapshot?.text
        XCTAssertEqual(beforeExternal, board)
        try Data((board + "## Later\n- [ ] New task\n").utf8).write(to: first, options: .atomic)
        let reopened = await store.openBoard(url: first)
        XCTAssertEqual(reopened, firstID)
        XCTAssertTrue(store.card(id: try XCTUnwrap(firstID))?.snapshot?.text.contains("New task") == true)
        XCTAssertEqual(store.workspace.recentBoards.map(\.path), [first.path, second.path])
        let restored = CrowStore(storage: state, lockProvider: UnlockedProvider())
        await restored.waitForFileOperations()
        XCTAssertEqual(restored.workspace.recentBoards.map(\.path), [first.path, second.path])
        XCTAssertEqual(restored.boardFilter(for: first), "")
        let recentID = try XCTUnwrap(restored.workspace.recentBoards.first { $0.path == second.path }?.id)
        restored.removeRecentBoard(recentID)
        XCTAssertEqual(restored.workspace.recentBoards.map(\.path), [first.path])
        XCTAssertTrue(FileManager.default.fileExists(atPath: second.path))
    }

    @MainActor func testBoardDiscoverySpansVaultsMembersAndRecentsAndDeduplicates() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        let vault = root.appendingPathComponent("Vault"), nested = vault.appendingPathComponent("Nested")
        try FileManager.default.createDirectory(at: nested, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let vaultBoard = vault.appendingPathComponent("VaultBoard.md")
        let nestedBoard = nested.appendingPathComponent("NestedBoard.md")
        let unmarked = vault.appendingPathComponent("NotABoard.md")
        let member = root.appendingPathComponent("MemberBoard.md")
        let recent = root.appendingPathComponent("RecentBoard.md")
        let marked = KanbanMarker.newBoardContents
        try Data(marked.utf8).write(to: vaultBoard)
        try Data((KanbanMarker.newBoardContents + "## Do\n").utf8).write(to: nestedBoard)
        try Data("# Note\n## Do\n- [ ] Task\n".utf8).write(to: unmarked)
        try Data(marked.utf8).write(to: member)
        try Data(marked.utf8).write(to: recent)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations()
        store.addVault(vault); await store.waitForVaultIndex()
        store.importFiles([member, vaultBoard]); await store.waitForFileOperations()
        _ = await store.openBoard(url: recent)
        await store.discoverBoards()
        let names = Set(store.discoveredBoards.map(\.name))
        XCTAssertTrue(names.contains("VaultBoard"))
        XCTAssertTrue(names.contains("NestedBoard"))
        XCTAssertTrue(names.contains("MemberBoard"))
        XCTAssertTrue(names.contains("RecentBoard"))
        XCTAssertFalse(names.contains("NotABoard"))
        XCTAssertEqual(store.discoveredBoards.filter { $0.url.standardizedFileURL == vaultBoard.standardizedFileURL }.count, 1)
        XCTAssertTrue(store.discoveredBoards.contains { $0.url.standardizedFileURL == recent.standardizedFileURL })
    }

    @MainActor func testBoardDiscoverySkipsHostileFrontMatterWithoutLosingValidBoards() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        let vault = root.appendingPathComponent("Vault")
        try FileManager.default.createDirectory(at: vault, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let hostile = vault.appendingPathComponent("Hostile.md")
        let board = vault.appendingPathComponent("Valid Board.md")
        try Data("---\n? [a, b]\n: value\n---\n# Hostile front matter\n".utf8).write(to: hostile)
        try Data(KanbanMarker.newBoardContents.utf8).write(to: board)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations()
        store.addVault(vault); await store.waitForVaultIndex()
        await store.discoverBoards()
        XCTAssertEqual(store.discoveredBoards.map(\.url.lastPathComponent), ["Valid Board.md"])
        XCTAssertEqual(try String(contentsOf: hostile, encoding: .utf8), "---\n? [a, b]\n: value\n---\n# Hostile front matter\n")
    }

    @MainActor func testAddColumnUsesRevisionAndLockChecksAndPreservesSourceOnFailure() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let boardURL = root.appendingPathComponent("Board.md"), locks = root.appendingPathComponent("locks.json")
        let original = "---\nkanban-plugin: board\n---\n## One\n- [ ] A\n"
        try Data(original.utf8).write(to: boardURL); try Data("[]".utf8).write(to: locks)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: FixtureLockProvider(url: locks))
        await store.waitForFileOperations()
        let loadedBoardID = await store.openBoard(url: boardURL)
        let boardID = try XCTUnwrap(loadedBoardID)
        let card = try XCTUnwrap(store.card(id: boardID))
        let expected = try XCTUnwrap(card.snapshot).revision
        try Data("external\n".utf8).write(to: boardURL, options: .atomic)
        XCTAssertFalse(store.addColumn(boardID: boardID, title: "Two", expected: expected))
        XCTAssertEqual(try String(contentsOf: boardURL, encoding: .utf8), "external\n")
        try Data(original.utf8).write(to: boardURL, options: .atomic)
        store.reloadLinked(try XCTUnwrap(store.card(id: boardID)))
        XCTAssertTrue(store.addColumn(boardID: boardID, title: "Two", expected: try XCTUnwrap(store.card(id: boardID)?.snapshot).revision))
        XCTAssertEqual(try String(contentsOf: boardURL, encoding: .utf8), "---\nkanban-plugin: board\n---\n## One\n- [ ] A\n## Two\n")
        XCTAssertTrue(store.addColumn(boardID: boardID, title: "Two", expected: try XCTUnwrap(store.card(id: boardID)?.snapshot).revision))
        XCTAssertEqual(KanbanBoard(markdown: try String(contentsOf: boardURL, encoding: .utf8)).columns.map(\.title), ["One", "Two", "Two"])
        try JSONEncoder().encode([FileLock(path: boardURL.path, owner: "fixture", updated: "now")]).write(to: locks)
        let before = try String(contentsOf: boardURL, encoding: .utf8)
        XCTAssertFalse(store.addColumn(boardID: boardID, title: "Three", expected: try XCTUnwrap(store.card(id: boardID)?.snapshot).revision))
        XCTAssertEqual(try String(contentsOf: boardURL, encoding: .utf8), before)
    }

    @MainActor func testCreateBoardWritesTemplateAndRequiresFreshDecisionAfterExternalChange() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let target = root.appendingPathComponent("New Board.md")
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations()
        try store.createBoard(at: target, contents: KanbanMarker.newBoardContents, replacing: nil)
        XCTAssertEqual(try String(contentsOf: target, encoding: .utf8), KanbanMarker.newBoardContents)
        XCTAssertThrowsError(try store.createBoard(at: target, contents: "replacement", replacing: nil))
        XCTAssertEqual(try String(contentsOf: target, encoding: .utf8), KanbanMarker.newBoardContents)
        let atConfirmation = try FileRepository.read(target)
        try Data("newer external contents\n".utf8).write(to: target, options: .atomic)
        XCTAssertThrowsError(try store.createBoard(at: target, contents: "replacement", replacing: atConfirmation.revision))
        XCTAssertEqual(try String(contentsOf: target, encoding: .utf8), "newer external contents\n")
        let current = try FileRepository.read(target)
        try store.createBoard(at: target, contents: "replacement", replacing: current.revision)
        XCTAssertEqual(try String(contentsOf: target, encoding: .utf8), "replacement")
    }

    @MainActor func testStandaloneViewAppliesSavedTextWithoutWritingTheBoard() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let boardURL = root.appendingPathComponent("Board.md")
        let bytes = Data((KanbanMarker.newBoardContents + "## Do\n- [ ] Alpha\n- [ ] Beta\n").utf8)
        try bytes.write(to: boardURL)
        let state = root.appendingPathComponent("workspace.json")
        let store = CrowStore(storage: state, lockProvider: UnlockedProvider())
        await store.waitForFileOperations()
        let loadedBoardID = await store.openBoard(url: boardURL)
        let boardID = try XCTUnwrap(loadedBoardID)
        let card = try XCTUnwrap(store.card(id: boardID))
        let reference = store.boardReference(for: card)
        let view = StandaloneView(name: "Alpha only", text: "alpha", board: reference)
        store.workspace.standaloneViews = [view]
        store.persist()
        store.setBoardFilter("beta", for: boardURL)
        let opened = await store.openStandaloneView(view)
        XCTAssertEqual(opened, boardID)
        XCTAssertEqual(store.boardFilter(for: boardURL), "alpha")
        XCTAssertEqual(try Data(contentsOf: boardURL), bytes)
        let restored = CrowStore(storage: state, lockProvider: UnlockedProvider())
        await restored.waitForFileOperations()
        XCTAssertEqual(restored.workspace.standaloneViews.map(\.name), ["Alpha only"])
        XCTAssertEqual(restored.workspace.standaloneViews.first?.text, "alpha")
    }

    @MainActor func testUnmarkedFileCannotBeOpenedAsBoard() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let note = root.appendingPathComponent("Note.md")
        try Data("# Note\n## Do\n- [ ] Task\n".utf8).write(to: note)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations()
        let id = await store.openBoard(url: note)
        XCTAssertNil(id)
        XCTAssertTrue(store.workspace.recentBoards.isEmpty)
        XCTAssertNotNil(store.error)
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), "# Note\n## Do\n- [ ] Task\n")
    }

    @MainActor func testFiveHundredFilesStaySeparateAndKeepTheirWorkflowProjection() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let statuses = Workflow.allCases
        let files = try (0..<500).map { index -> URL in
            let file = root.appendingPathComponent("fixture-\(index).md")
            let body = "---\nstatus: \(statuses[index % statuses.count].rawValue)\ntags: [load]\n---\n# Fixture \(index)\nTemporary data.\n"
            try Data(body.utf8).write(to: file); return file
        }
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations(); store.importFiles(files); await store.waitForFileOperations()
        XCTAssertEqual(store.cards.count, 500)
        for status in statuses { XCTAssertEqual(store.cards.filter { store.status($0) == status }.count, 100) }
        store.importFiles([files[0]]); await store.waitForFileOperations()
        XCTAssertEqual(store.workspace.files.count, 500)
        XCTAssertEqual(try String(contentsOf: files[0], encoding: .utf8), "---\nstatus: triage\ntags: [load]\n---\n# Fixture 0\nTemporary data.\n")
    }
}
