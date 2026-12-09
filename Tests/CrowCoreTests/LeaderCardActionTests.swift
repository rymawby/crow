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

    @MainActor func testRevealUsesExactWorkspaceNoteAndLinkedBoardTask() async throws {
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
        let linkedCard = try XCTUnwrap(store.cards.first(where: { $0.url.lastPathComponent == "linked.md" }))
        let item = try XCTUnwrap(KanbanBoard(markdown: "## Do\n- [ ] Task [[linked]]\n").columns.first?.cards.first)
        let focus = try XCTUnwrap(store.leaderFocus(cardID: boardCard.id, itemID: item.id))
        guard case .note(let targetID) = focus else { return XCTFail("Expected the linked note, got \(focus)") }
        XCTAssertEqual(targetID, linkedCard.id)
        store.workspace.addJoinPrompt(cardID: linkedCard.id, name: "Linked prompt", text: "Fixture")
        store.workspace.addJoinPrompt(cardID: boardCard.id, itemID: item.id, name: "Unrelated task prompt", text: "Fixture")
        XCTAssertEqual(store.boardTaskJoins(board: boardCard, item: item).items.map(\.displayName), ["Linked prompt"])
        XCTAssertNil(store.leaderRevealDisabledReason(cardID: boardCard.id, itemID: item.id))
        let revealedLinked = try store.leaderSourceFile(cardID: targetID)
        store.revealInFinder(revealedLinked)
        XCTAssertEqual(revealed.count, 1)
        XCTAssertTrue(sameFile(revealed[0], linked))
        XCTAssertFalse(sameFile(revealed[0], boardURL), "A linked board card must reveal its linked note, not the board.")

        let plainBoard = root.appendingPathComponent("Plain.md")
        try Data("## Do\n- [ ] Plain task\n".utf8).write(to: plainBoard)
        await importFiles([plainBoard], into: store)
        let plainCard = try XCTUnwrap(store.cards.first(where: { $0.url.lastPathComponent == "Plain.md" }))
        let plainItem = try XCTUnwrap(KanbanBoard(markdown: "## Do\n- [ ] Plain task\n").columns.first?.cards.first)
        guard case .task = try XCTUnwrap(store.leaderFocus(cardID: plainCard.id, itemID: plainItem.id)) else {
            return XCTFail("Expected a plain task focus")
        }
        XCTAssertEqual(store.leaderRevealDisabledReason(cardID: plainCard.id, itemID: plainItem.id), "This card has no linked file to reveal.")
    }

    @MainActor func testVaultOnlyNoteLinkedFromTwoBoardsStaysANormalCardAfterAgentSaveAndRelaunch() async throws {
        let root = try fixtureRoot()
        let vault = root.appendingPathComponent("Vault")
        let kanban = vault.appendingPathComponent("kanban")
        try FileManager.default.createDirectory(at: kanban, withIntermediateDirectories: true)
        try FileManager.default.createDirectory(at: vault.appendingPathComponent(".obsidian"), withIntermediateDirectories: true)
        let note = vault.appendingPathComponent("Credit Card Categorisation.md")
        let firstBoard = kanban.appendingPathComponent("First Kanban.md")
        let secondBoard = kanban.appendingPathComponent("Second Kanban.md")
        let noteBytes = Data("# Spending Analysis\n\nA specification created outside Crow.\n".utf8)
        try noteBytes.write(to: note)
        try Data("## Doing\n- [ ] [[Credit Card Categorisation]]\n".utf8).write(to: firstBoard)
        try Data("## Do\n- [ ] [[Credit Card Categorisation]]\n".utf8).write(to: secondBoard)

        let store = store(at: root)
        await importFiles([firstBoard, secondBoard], into: store)
        let bookmark = try vault.bookmarkData(options: .withSecurityScope, includingResourceValuesForKeys: nil, relativeTo: nil)
        store.workspace.vaults = [VaultSource(bookmark: bookmark, path: vault.path)]
        store.restoreVault()
        await store.waitForVaultIndex()

        store.ensureVaultNote(note)
        for _ in 0..<100 where store.linkedCards[note] == nil {
            try await Task.sleep(nanoseconds: 20_000_000)
        }
        let linked = try XCTUnwrap(store.linkedCards[note])
        XCTAssertFalse(store.presentsLinkedCardAsBoard(linked), "A note with headings is not a Kanban board.")

        func assertLinkedNoteResolves(in store: CrowStore) throws {
            for boardURL in [firstBoard, secondBoard] {
                let boardCard = try XCTUnwrap(store.cards.first(where: { $0.url.lastPathComponent == boardURL.lastPathComponent }))
                let boardText = try String(contentsOf: boardURL, encoding: .utf8)
                let item = try XCTUnwrap(KanbanBoard(markdown: boardText).columns.first?.cards.first)
                let focus = try XCTUnwrap(store.leaderFocus(cardID: boardCard.id, itemID: item.id))
                guard case .note(let noteID) = focus else { return XCTFail("Expected the linked note, got \(focus)") }
                XCTAssertNotEqual(noteID, boardCard.id)
                let revision = try XCTUnwrap(store.card(id: noteID)?.snapshot?.revision)
                XCTAssertNil(store.leaderEditDisabledReason(cardID: boardCard.id, itemID: item.id))
                let target = try store.leaderEditTarget(cardID: noteID, expected: revision)
                guard case .note(let targetID) = target else { return XCTFail("Expected a note target, got \(target)") }
                XCTAssertEqual(targetID, noteID)
                XCTAssertTrue(sameFile(try store.leaderSourceFile(cardID: noteID), note))
            }
        }

        try assertLinkedNoteResolves(in: store)

        // An in-Crow Agent session writes through the linked note's authorized
        // bookmark; the note must remain a normal card afterwards.
        let agentText = "# Spending Analysis\n\nStatus: complete.\n\n## Purpose\n\nUpdated by an agent.\n"
        XCTAssertTrue(store.beginAgentDraft(cardID: linked.id))
        store.setAgentDraft(cardID: linked.id, text: agentText)
        XCTAssertTrue(store.saveAgentDraft(cardID: linked.id))
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), agentText)
        // The same in-session bookmark must still resolve after the agent's
        // atomic save; a stale bookmark here would produce the reported error.
        try assertLinkedNoteResolves(in: store)
        store.persist()

        let restored = self.store(at: root)
        await restored.waitForFileOperations()
        await restored.waitForVaultIndex()
        restored.ensureVaultNote(note)
        for _ in 0..<100 where restored.linkedCards[note] == nil {
            try await Task.sleep(nanoseconds: 20_000_000)
        }
        let restoredNote: Card = try XCTUnwrap(restored.linkedCards[note])
        XCTAssertFalse(restored.presentsLinkedCardAsBoard(restoredNote), "A relaunch must not turn the note into a board.")
        XCTAssertEqual(restoredNote.snapshot?.text, agentText)
        try assertLinkedNoteResolves(in: restored)

        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), agentText)
        XCTAssertEqual(try Data(contentsOf: firstBoard), Data("## Doing\n- [ ] [[Credit Card Categorisation]]\n".utf8))
        XCTAssertEqual(try Data(contentsOf: secondBoard), Data("## Do\n- [ ] [[Credit Card Categorisation]]\n".utf8))
    }

    @MainActor func testAtomicExternalReplacementKeepsLinkedNoteRevealableAndEditable() async throws {
        let root = try fixtureRoot()
        let vault = root.appendingPathComponent("Vault")
        try FileManager.default.createDirectory(at: vault.appendingPathComponent(".obsidian"), withIntermediateDirectories: true)
        let note = vault.appendingPathComponent("Spec.md")
        let board = vault.appendingPathComponent("Board.md")
        try Data("# Spec\n\nOriginal.\n".utf8).write(to: note)
        try Data("## Do\n- [ ] [[Spec]]\n".utf8).write(to: board)
        let store = self.store(at: root)
        await importFiles([board], into: store)
        let bookmark = try vault.bookmarkData(options: .withSecurityScope, includingResourceValuesForKeys: nil, relativeTo: nil)
        store.workspace.vaults = [VaultSource(bookmark: bookmark, path: vault.path)]
        store.restoreVault()
        await store.waitForVaultIndex()
        store.ensureVaultNote(note)
        for _ in 0..<100 where store.linkedCards[note] == nil {
            try await Task.sleep(nanoseconds: 20_000_000)
        }
        let card = try XCTUnwrap(store.linkedCards[note])
        let revision = try XCTUnwrap(card.snapshot?.revision)

        // An external atomic replace changes the file inode; the stored
        // bookmark is now stale. Opening must still resolve the authorized file.
        try Data("# Spec\n\nReplaced externally.\n".utf8).write(to: note, options: .atomic)
        XCTAssertTrue(sameFile(try store.leaderSourceFile(cardID: card.id), note))
        let target = try store.leaderEditTarget(cardID: card.id, expected: revision)
        guard case .note(let id) = target else { return XCTFail("Expected a note target, got \(target)") }
        XCTAssertEqual(id, card.id)
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), "# Spec\n\nReplaced externally.\n")
    }

    @MainActor func testFailedLinkedNoteReadCanBeRetriedAfterTheFileReturns() async throws {
        let root = try fixtureRoot()
        let vault = root.appendingPathComponent("Vault")
        try FileManager.default.createDirectory(at: vault.appendingPathComponent(".obsidian"), withIntermediateDirectories: true)
        let note = vault.appendingPathComponent("Returning Note.md")
        let board = vault.appendingPathComponent("Board.md")
        try Data("## Do\n- [ ] [[Returning Note]]\n".utf8).write(to: board)
        let store = self.store(at: root)
        await importFiles([board], into: store)
        let bookmark = try vault.bookmarkData(options: .withSecurityScope, includingResourceValuesForKeys: nil, relativeTo: nil)
        store.workspace.vaults = [VaultSource(bookmark: bookmark, path: vault.path)]
        store.restoreVault()
        await store.waitForVaultIndex()

        store.ensureVaultNote(note)
        for _ in 0..<100 where store.linkedCards[note] == nil {
            try await Task.sleep(nanoseconds: 20_000_000)
        }
        XCTAssertNil(try XCTUnwrap(store.linkedCards[note]).snapshot, "A missing file must not produce content.")

        try Data("# Returning Note\n\nRecovered.\n".utf8).write(to: note)
        store.ensureVaultNote(note)
        for _ in 0..<100 where store.linkedCards[note]?.snapshot == nil {
            try await Task.sleep(nanoseconds: 20_000_000)
        }
        XCTAssertEqual(try XCTUnwrap(store.linkedCards[note]).snapshot?.text, "# Returning Note\n\nRecovered.\n")
        let card = try XCTUnwrap(store.linkedCards[note])
        let target = try store.leaderEditTarget(cardID: card.id, expected: try XCTUnwrap(card.snapshot?.revision))
        guard case .note(let id) = target else { return XCTFail("Expected a note target, got \(target)") }
        XCTAssertEqual(id, card.id)
    }

    @MainActor func testLinkedPlainNotePresentsAsNormalCardWhileExplicitBoardTargetsRemain() async throws {
        let root = try fixtureRoot()
        let vault = root.appendingPathComponent("Vault")
        try FileManager.default.createDirectory(at: vault.appendingPathComponent(".obsidian"), withIntermediateDirectories: true)
        let task = vault.appendingPathComponent("Task.md")
        let board = vault.appendingPathComponent("Real Board.md")
        let spec = vault.appendingPathComponent("Credit Card Categorisation.md")
        let text = "## Doing\n- [ ] [[Credit Card Categorisation]] and [[Real Board]]\n"
        try Data(text.utf8).write(to: task)
        try Data("---\nkanban-plugin: board\n---\n\n## Backlog\n- [ ] Child task\n".utf8).write(to: board)
        try Data("# Spending Analysis\n\nA normal note with headings.\n\n## Purpose\n\nText.\n".utf8).write(to: spec)
        let store = store(at: root)
        await importFiles([task], into: store)
        let bookmark = try vault.bookmarkData(options: .withSecurityScope, includingResourceValuesForKeys: nil, relativeTo: nil)
        store.workspace.vaults = [VaultSource(bookmark: bookmark, path: vault.path)]
        store.restoreVault()
        await store.waitForVaultIndex()

        let taskCard = try XCTUnwrap(store.cards.first(where: { $0.url.lastPathComponent == "Task.md" }))
        let firstItem = try XCTUnwrap(KanbanBoard(markdown: text).columns.first?.cards.first)
        _ = store.leaderBoardTargets(cardID: taskCard.id, itemID: firstItem.id)
        for _ in 0..<100 where store.linkedCards.count < 2 {
            try await Task.sleep(nanoseconds: 20_000_000)
        }
        let targets = store.leaderBoardTargets(cardID: taskCard.id, itemID: firstItem.id)
        // Explicit "Open as Kanban board" keeps its heading-based contract.
        XCTAssertEqual(targets.map(\.title), ["Credit Card Categorisation", "Real Board"])

        // Activating either link opens a normal card; only the marker-bearing
        // file is a board.
        let plainMarkdown = "# Note\n\n## Section\n\nOnly headings.\n"
        let plainCard = Card(
            id: UUID(),
            url: spec,
            snapshot: try FileSnapshot(data: Data(plainMarkdown.utf8)),
            projection: DocumentParser.parse(plainMarkdown, filename: spec.lastPathComponent),
            error: nil
        )
        XCTAssertFalse(store.presentsLinkedCardAsBoard(plainCard))
        let boardMarkdown = "---\nkanban-plugin: board\n---\n\n## Backlog\n- [ ] Child task\n"
        let boardCard = Card(
            id: UUID(),
            url: board,
            snapshot: try FileSnapshot(data: Data(boardMarkdown.utf8)),
            projection: DocumentParser.parse(boardMarkdown, filename: board.lastPathComponent),
            error: nil
        )
        XCTAssertTrue(store.presentsLinkedCardAsBoard(boardCard))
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
            agentDisabledReason: nil,
            agentFocusedTask: true
        )
        XCTAssertNotNil(state.rows.first { $0.key == "j" }, "Join must be visible from an open board.")
        XCTAssertEqual(state.rows.first { $0.key == "A" }?.label, "Open agent session for card")
        XCTAssertNil(state.rows.first { $0.key == "A" }?.disabledReason)

        let unavailable = LeaderUIState(
            origin: .workspace(card.id, .triage, revision),
            destinations: LeaderDestinations(titles: Workflow.allCases.map(\.label), current: 0),
            agentDisabledReason: "The source file is locked."
        )
        XCTAssertNotNil(unavailable.rows.first { $0.key == "j" })
        XCTAssertEqual(unavailable.rows.first { $0.key == "A" }?.disabledReason, "The source file is locked.")
    }

    @MainActor func testAgentTaskDraftSavesBackToTheFocusedCard() async throws {
        let root = try fixtureRoot()
        let boardURL = root.appendingPathComponent("board.md")
        let original = "## Backlog\n- [ ] First card\n- [ ] Focused card\n  Detail line\n- [ ] Last card\n"
        try Data(original.utf8).write(to: boardURL)
        let store = store(at: root)
        await importFiles([boardURL], into: store)
        let card = try XCTUnwrap(store.cards.first)
        let item = try XCTUnwrap(KanbanBoard(markdown: original).columns.first?.cards[1])

        XCTAssertTrue(store.beginAgentDraft(cardID: card.id, itemID: item.id))
        let target = AgentTarget(cardID: card.id, itemID: item.id)
        let draft = try XCTUnwrap(store.agentDrafts[target])
        XCTAssertTrue(draft.text.contains("Focused card"))
        XCTAssertFalse(draft.text.contains("First card"), "A task draft must contain only the focused card.")

        store.setAgentDraft(cardID: card.id, itemID: item.id, text: "- [ ] Focused card updated\n  New detail\n")
        XCTAssertEqual(try String(contentsOf: boardURL, encoding: .utf8), original, "Editing a task draft must not write the board.")
        XCTAssertTrue(store.saveAgentDraft(cardID: card.id, itemID: item.id))

        let saved = try String(contentsOf: boardURL, encoding: .utf8)
        XCTAssertTrue(saved.contains("- [ ] Focused card updated\n  New detail\n"))
        XCTAssertTrue(saved.contains("- [ ] First card"))
        XCTAssertTrue(saved.contains("- [ ] Last card"))
        XCTAssertFalse(store.agentDrafts[target]?.dirty ?? true)
    }
}
