import XCTest
@testable import CrowApp
import CrowCore

private final class FrontMatterRecordingScripts: ScriptExecuting {
    var calls: [String] = []
    func run(scriptPath: String, interpreter: String?, eventJSON: Data, workingDirectory: String?) -> ScriptResult {
        calls.append(scriptPath)
        return ScriptResult(status: 0)
    }
}

final class LinkedNoteAutomationTests: XCTestCase {
    private func event(text: String = "Task [[Note]]", path: String = "/vault/Board.md") -> AutomationEvent {
        AutomationEvent(kind: .added, cardKey: "board:\(path)#1", columnID: "board:\(path)#0", columnName: "Backlog", title: "Task", sourcePath: path, cardText: text)
    }

    func testDecodesFrontMatterActionAndRejectsMissingPropertyOrValue() throws {
        let yaml = """
        version: 1
        rules:
          - id: project-crow
            name: Set Crow project
            column: 'board:/vault/Board.md#0'
            columnName: Backlog
            event: added
            action:
              type: frontmatter
              property: project
              value: Crow
        """
        let rules = try AutomationConfiguration.decode(yaml)
        let action = try XCTUnwrap(rules.rules.first?.action)
        XCTAssertEqual(action.kind, .frontMatter)
        XCTAssertEqual(action.property, "project")
        XCTAssertEqual(action.value, "Crow")
        XCTAssertThrowsError(try AutomationConfiguration.decode("""
        version: 1
        rules:
          - id: bad
            column: workflow:work
            action:
              type: frontmatter
              value: Crow
        """)) { error in
            guard case .invalidConfiguration = error as? AutomationError else { return XCTFail("expected invalid configuration, got \(error)") }
        }
        XCTAssertThrowsError(try AutomationConfiguration.decode("""
        version: 1
        rules:
          - id: bad
            column: workflow:work
            action:
              type: frontmatter
              property: project
        """))
    }

    func testDispatchRunsFrontMatterActionCompletesImmediatelyAndContinues() throws {
        let yaml = """
        version: 1
        rules:
          - id: project-crow
            name: Set Crow project
            column: 'board:/vault/Board.md#0'
            event: added
            order: 0
            action:
              type: frontmatter
              property: project
              value: Crow
          - id: after
            name: Script after
            column: 'board:/vault/Board.md#0'
            event: added
            order: 1
            action:
              type: script
              script: /scripts/after.sh
            completion: manual
        """
        let rules = try AutomationConfiguration.decode(yaml)
        var requests: [FrontMatterUpdateRequest] = []
        let scripts = FrontMatterRecordingScripts()
        let result = AutomationDispatcher.dispatch(
            event: event(),
            rules: rules,
            scriptExecutor: scripts,
            frontMatterUpdater: { request in
                requests.append(request)
                return FrontMatterUpdateResult(succeeded: true, changed: true, message: "Updated project in Note.md.", targetPath: "/vault/Note.md")
            }
        )
        XCTAssertEqual(requests.count, 1)
        XCTAssertEqual(requests.first?.property, "project")
        XCTAssertEqual(requests.first?.value, "Crow")
        XCTAssertEqual(requests.first?.sourcePath, "/vault/Board.md")
        XCTAssertEqual(requests.first?.cardText, "Task [[Note]]")
        XCTAssertEqual(result.runs.count, 2)
        let first = try XCTUnwrap(result.runs.first)
        XCTAssertEqual(first.state, .succeeded)
        XCTAssertNotNil(first.finishedAt)
        XCTAssertFalse(first.blocksMovement)
        XCTAssertEqual(first.message, "Updated project in Note.md.")
        XCTAssertEqual(scripts.calls, ["/scripts/after.sh"])

        let failed = AutomationDispatcher.dispatch(
            event: event(text: "No link"),
            rules: rules,
            scriptExecutor: scripts,
            frontMatterUpdater: { _ in
                FrontMatterUpdateResult(succeeded: false, message: "The card has no Markdown or wiki note link; nothing was written.")
            }
        )
        XCTAssertEqual(failed.runs.first?.state, .failed)
        XCTAssertEqual(failed.runs.first?.finishedAt, failed.runs.first?.startedAt)
        XCTAssertEqual(failed.runs.last?.state, .started)
        XCTAssertEqual(scripts.calls.count, 2)
    }

    func testFirstCardNoteLinkUsesDocumentOrderAndSupportsWikiAndMarkdown() throws {
        XCTAssertEqual(CardNoteLinkParser.first(in: "[[Note]] and [[Other]]"), .wiki(WikiReference(target: "Note", fragment: nil, label: "Note", embedded: false)))
        XCTAssertEqual(CardNoteLinkParser.first(in: "See [Note](Note.md#Heading) then [[Other]]"), .markdown(target: "Note.md#Heading"))
        XCTAssertEqual(CardNoteLinkParser.first(in: "[Diagram](diagram.png) and [[Note]]"), .markdown(target: "diagram.png"))
        XCTAssertEqual(CardNoteLinkParser.first(in: "`[[Code]]` then [[Real]]"), .wiki(WikiReference(target: "Real", fragment: nil, label: "Real", embedded: false)))
        XCTAssertNil(CardNoteLinkParser.first(in: "Plain task\n  no links"))
    }

    func testFrontMatterDocumentSetScalarBehavior() throws {
        let created = try FrontMatterDocument.setScalar("# Note\r\n\r\nBody\r\n", key: "project", value: "Crow")
        XCTAssertTrue(created.changed)
        XCTAssertEqual(created.text, "---\r\nproject: Crow\r\n---\r\n# Note\r\n\r\nBody\r\n")

        let original = "---\r\n# keep comment\r\ntitle: Keep\r\nproject: Old\r\ncustom:\r\n  nested: yes\r\n---\r\nBody\r\n"
        let replaced = try FrontMatterDocument.setScalar(original, key: "project", value: "Crow")
        XCTAssertTrue(replaced.changed)
        XCTAssertEqual(replaced.text, "---\r\n# keep comment\r\ntitle: Keep\r\nproject: Crow\r\ncustom:\r\n  nested: yes\r\n---\r\nBody\r\n")

        let same = try FrontMatterDocument.setScalar("---\nproject: Crow\n---\nBody\n", key: "project", value: "Crow")
        XCTAssertFalse(same.changed)

        let appended = try FrontMatterDocument.setScalar("---\ntitle: Keep\n---\nBody\n", key: "project", value: "Crow")
        XCTAssertEqual(appended.text, "---\ntitle: Keep\nproject: Crow\n---\nBody\n")

        for malformed in ["---\nproject: [\n---\nBody\n", "---\n- one\n---\nBody\n", "---\nproject: One\nproject: Two\n---\nBody\n", "---\nproject:\n  nested: One\n---\nBody\n", "---\nproject: Old\nBody\n"] {
            XCTAssertThrowsError(try FrontMatterDocument.setScalar(malformed, key: "project", value: "Crow"))
        }
    }

    // MARK: - CrowStore integration

    @MainActor
    private func fixture(boardText: String, noteText: String, extraNotes: [String: String] = [:], lockPath: String? = nil) async throws -> (root: URL, store: CrowStore, vault: URL, board: URL, note: URL) {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        let vault = root.appendingPathComponent("Vault")
        try FileManager.default.createDirectory(at: vault.appendingPathComponent(".obsidian"), withIntermediateDirectories: true)
        addTeardownBlock { try? FileManager.default.removeItem(at: root) }
        let board = vault.appendingPathComponent("Board.md")
        try Data(boardText.utf8).write(to: board)
        let note = vault.appendingPathComponent("Note.md")
        try Data(noteText.utf8).write(to: note)
        for (name, text) in extraNotes {
            let url = vault.appendingPathComponent(name)
            try FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
            try Data(text.utf8).write(to: url)
        }
        let provider: any LockProvider
        if let lockPath {
            let url = root.appendingPathComponent("locks.json")
            try JSONEncoder().encode([FileLock(path: lockPath, owner: "Fixture", updated: "now")]).write(to: url)
            provider = FixtureLockProvider(url: url)
        } else {
            provider = UnlockedProvider()
        }
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: provider)
        await store.waitForFileOperations()
        store.addVault(vault)
        await store.waitForVaultIndex()
        store.importFiles([board])
        await store.waitForFileOperations()
        return (root, store, vault, board, note)
    }

    @MainActor
    private func installRules(_ text: String, on store: CrowStore) {
        store.workspace.automationRulesText = text
        store.workspace.automationRulesRevision = AutomationConfiguration.revision(text)
        store.persist()
    }

    private func rule(boardPath: String, columnName: String = "Backlog", script: String? = nil) -> String {
        let boardText = (try? String(contentsOfFile: boardPath, encoding: .utf8)) ?? ""
        let column = KanbanBoard(markdown: boardText).columns.first(where: { $0.title == columnName })
        let id = column?.id ?? 0
        var rules = ""
        if let script {
            rules += """
              - id: first-script
                name: First script
                column: 'board:\(boardPath)#\(id)'
                columnName: \(columnName)
                event: added
                order: 0
                action:
                  type: script
                  script: \(script)
                completion: manual
            """
        }
        rules += """
          - id: project-crow
            name: Set Crow project
            column: 'board:\(boardPath)#\(id)'
            columnName: \(columnName)
            event: added
            order: 1
            action:
              type: frontmatter
              property: project
              value: Crow
        """
        return "version: 1\nrules:\n" + rules
    }

    @MainActor
    func testStoreCreationAndMoveCommitFrontMatterActionAndCompleteRun() async throws {
        let originalNote = "---\r\ntitle: Keep\r\n---\r\n# Note\r\n\r\nBody\r\n"
        let f = try await fixture(
            boardText: "---\nkanban-plugin: board\n---\n## Work\n- [ ] Task [[Note]]\n## Backlog\n",
            noteText: originalNote,
            extraNotes: ["Other.md": "# Other\n"]
        )
        let boardPath = f.board.resolvingSymlinksInPath().standardizedFileURL.path
        installRules(rule(boardPath: boardPath), on: f.store)
        let boardCard = try XCTUnwrap(f.store.cards.first(where: { $0.url.lastPathComponent == "Board.md" }))
        let snapshot = try XCTUnwrap(boardCard.snapshot)
        let parsed = KanbanBoard(markdown: snapshot.text)
        let backlog = try XCTUnwrap(parsed.columns.first(where: { $0.title == "Backlog" }))
        let created = try f.store.createTextCard(destination: .board(cardID: boardCard.id, columnID: backlog.id, expected: snapshot.revision), text: "New task [[Note]] and [[Other]]")
        XCTAssertNotNil(created.itemID)
        XCTAssertEqual(try String(contentsOf: f.vault.appendingPathComponent("Other.md"), encoding: .utf8), "# Other\n")
        XCTAssertFalse(f.store.hasActiveAutomation(cardID: boardCard.id, itemID: created.itemID))
        XCTAssertEqual(try String(contentsOf: f.note, encoding: .utf8), "---\r\ntitle: Keep\r\nproject: Crow\r\n---\r\n# Note\r\n\r\nBody\r\n")
        let firstRun = try XCTUnwrap(f.store.workspace.automationRuns.first(where: { $0.ruleID == "project-crow" }))
        XCTAssertEqual(firstRun.state, .succeeded, firstRun.message ?? "")
        XCTAssertNotNil(firstRun.finishedAt)
        XCTAssertFalse(firstRun.blocksMovement)
        let boardAfterCreate = try String(contentsOf: f.board, encoding: .utf8)
        XCTAssertTrue(boardAfterCreate.contains("New task [[Note]] and [[Other]]"))
        XCTAssertTrue(boardAfterCreate.contains("- [ ] Task [[Note]]"))

        let beforeMove = try XCTUnwrap(f.store.card(id: boardCard.id)?.snapshot)
        let board = KanbanBoard(markdown: beforeMove.text)
        let workItem = try XCTUnwrap(board.columns.first(where: { $0.title == "Work" })?.cards.first)
        XCTAssertTrue(f.store.moveKanbanItem(boardID: boardCard.id, itemID: workItem.id, destinationID: backlog.id, expected: beforeMove.revision))
        XCTAssertEqual(f.store.workspace.automationRuns.filter { $0.ruleID == "project-crow" && $0.event == .added }.count, 2)
        XCTAssertTrue(try String(contentsOf: f.board, encoding: .utf8).contains("## Backlog\n- [ ] Task [[Note]]\n"))
        XCTAssertEqual(try String(contentsOf: f.note, encoding: .utf8), "---\r\ntitle: Keep\r\nproject: Crow\r\n---\r\n# Note\r\n\r\nBody\r\n")
    }

    @MainActor
    func testStoreCreationFailureLeavesDataIntactAndDispatchesNothing() async throws {
        let f = try await fixture(
            boardText: "---\nkanban-plugin: board\n---\n## Backlog\n",
            noteText: "# Note\n"
        )
        let boardPath = f.board.resolvingSymlinksInPath().standardizedFileURL.path
        installRules(rule(boardPath: boardPath), on: f.store)
        let boardCard = try XCTUnwrap(f.store.cards.first(where: { $0.url.lastPathComponent == "Board.md" }))
        let snapshot = try XCTUnwrap(boardCard.snapshot)
        let backlog = try XCTUnwrap(KanbanBoard(markdown: snapshot.text).columns.first)
        XCTAssertThrowsError(try f.store.createTextCard(destination: .board(cardID: boardCard.id, columnID: backlog.id, expected: Data("stale".utf8)), text: "Failed [[Note]]"))
        XCTAssertEqual(try String(contentsOf: f.note, encoding: .utf8), "# Note\n")
        XCTAssertTrue(f.store.workspace.automationRuns.isEmpty)

    }

    @MainActor
    func testStoreLockedTargetFailsVisiblyWithoutWriting() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        let vault = root.appendingPathComponent("Vault")
        try FileManager.default.createDirectory(at: vault.appendingPathComponent(".obsidian"), withIntermediateDirectories: true)
        addTeardownBlock { try? FileManager.default.removeItem(at: root) }
        let board = vault.appendingPathComponent("Board.md")
        try Data("---\nkanban-plugin: board\n---\n## Backlog\n".utf8).write(to: board)
        let note = vault.appendingPathComponent("Note.md")
        try Data("# Note\n".utf8).write(to: note)
        let locks = root.appendingPathComponent("locks.json")
        try JSONEncoder().encode([FileLock(path: note.resolvingSymlinksInPath().standardizedFileURL.path, owner: "Fixture", updated: "now")]).write(to: locks)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: FixtureLockProvider(url: locks))
        await store.waitForFileOperations()
        store.addVault(vault); await store.waitForVaultIndex()
        store.importFiles([board]); await store.waitForFileOperations()
        let boardPath = board.resolvingSymlinksInPath().standardizedFileURL.path
        installRules(rule(boardPath: boardPath), on: store)
        let boardCard = try XCTUnwrap(store.cards.first(where: { $0.url.lastPathComponent == "Board.md" }))
        let snapshot = try XCTUnwrap(boardCard.snapshot)
        let backlog = try XCTUnwrap(KanbanBoard(markdown: snapshot.text).columns.first)
        let created = try store.createTextCard(destination: .board(cardID: boardCard.id, columnID: backlog.id, expected: snapshot.revision), text: "Task [[Note]]")
        XCTAssertNotNil(created.itemID)
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), "# Note\n")
        let run = try XCTUnwrap(store.workspace.automationRuns.first(where: { $0.ruleID == "project-crow" }))
        XCTAssertEqual(run.state, .failed, run.message ?? "")
        XCTAssertTrue(run.message?.lowercased().contains("locked") == true, run.message ?? "")
    }

    @MainActor
    func testStoreDirtyDraftBlocksUpdateAndLeavesDataIntact() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        let vault = root.appendingPathComponent("Vault")
        try FileManager.default.createDirectory(at: vault.appendingPathComponent(".obsidian"), withIntermediateDirectories: true)
        addTeardownBlock { try? FileManager.default.removeItem(at: root) }
        let board = vault.appendingPathComponent("Board.md")
        try Data("---\nkanban-plugin: board\n---\n## Backlog\n".utf8).write(to: board)
        let note = vault.appendingPathComponent("Note.md")
        try Data("# Note\n".utf8).write(to: note)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations()
        store.addVault(vault); await store.waitForVaultIndex()
        store.importFiles([board, note]); await store.waitForFileOperations()
        let boardPath = board.resolvingSymlinksInPath().standardizedFileURL.path
        installRules(rule(boardPath: boardPath), on: store)
        let boardCard = try XCTUnwrap(store.cards.first(where: { $0.url.lastPathComponent == "Board.md" }))
        let noteCard = try XCTUnwrap(store.cards.first(where: { $0.url.lastPathComponent == "Note.md" }))
        store.agentDrafts[AgentTarget(cardID: noteCard.id)] = CrowStore.AgentDraft(
            text: "# Note\n\nDirty\n", baseline: Data("# Note\n".utf8), baselineText: "# Note\n", conflict: nil, undoText: nil
        )
        let snapshot = try XCTUnwrap(boardCard.snapshot)
        let backlog = try XCTUnwrap(KanbanBoard(markdown: snapshot.text).columns.first)
        let created = try store.createTextCard(destination: .board(cardID: boardCard.id, columnID: backlog.id, expected: snapshot.revision), text: "Task [[Note]]")
        XCTAssertNotNil(created.itemID)
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), "# Note\n")
        let run = try XCTUnwrap(store.workspace.automationRuns.first(where: { $0.ruleID == "project-crow" }))
        XCTAssertEqual(run.state, .failed, run.message ?? "")
        XCTAssertTrue(run.message?.lowercased().contains("draft") == true, run.message ?? "")

        // The in-app editor draft on the linked note is a separate dirty-draft path.
        store.agentDrafts.removeAll()
        store.selected = noteCard.id
        store.focused = noteCard.id
        store.editing = true
        store.baselineText = "# Note\n"
        store.draft = "# Note\n\nUnsaved editor text\n"
        let editorResult = store.frontMatterUpdater()(FrontMatterUpdateRequest(
            sourcePath: boardPath, cardText: "Task [[Note]]", property: "project", value: "Crow"
        ))
        XCTAssertFalse(editorResult.succeeded)
        XCTAssertTrue(editorResult.message.lowercased().contains("draft"), editorResult.message)
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), "# Note\n")
    }

    @MainActor
    func testStoreFilingInboxCardIntoBoardUpdatesLinkedNote() async throws {
        let f = try await fixture(
            boardText: "---\nkanban-plugin: board\n---\n## Backlog\n",
            noteText: "# Note\n"
        )
        let boardPath = f.board.resolvingSymlinksInPath().standardizedFileURL.path
        installRules(rule(boardPath: boardPath), on: f.store)
        f.store.receiveIncomingURL(CrowCaptureURL.make(title: "Filed task", origin: "Alfred", body: "See [[Note]]", requestID: "filed-note-1"))
        let item = try XCTUnwrap(f.store.workspace.activeInbox.first)
        let boardCard = try XCTUnwrap(f.store.cards.first(where: { $0.url.lastPathComponent == "Board.md" }))
        let column = try XCTUnwrap(KanbanBoard(markdown: try XCTUnwrap(boardCard.snapshot).text).columns.first)
        f.store.fileInboxItem(item.id, toBoard: boardCard, column: column)
        XCTAssertTrue(try String(contentsOf: f.note, encoding: .utf8).contains("project: Crow"))
        XCTAssertEqual(f.store.workspace.filedInbox.first?.destinationIsBoard, true)
        XCTAssertEqual(f.store.workspace.automationRuns.filter { $0.ruleID == "project-crow" }.count, 1)
        XCTAssertFalse(f.store.workspace.automationRuns.contains { $0.blocksMovement })
    }

    @MainActor
    func testStoreFirstLinkResolutionRejectsAmbiguousOrMalformed() async throws {
        let f = try await fixture(
            boardText: "---\nkanban-plugin: board\n---\n## Backlog\n",
            noteText: "---\ntitle: [\n---\n# Note\n",
            extraNotes: ["Nested/Duplicate.md": "# D1\n", "Duplicate.md": "# D2\n"]
        )
        let boardPath = f.board.resolvingSymlinksInPath().standardizedFileURL.path
        installRules(rule(boardPath: boardPath), on: f.store)
        let boardCard = try XCTUnwrap(f.store.cards.first(where: { $0.url.lastPathComponent == "Board.md" }))
        let snapshot = try XCTUnwrap(boardCard.snapshot)
        let backlog = try XCTUnwrap(KanbanBoard(markdown: snapshot.text).columns.first)
        _ = try f.store.createTextCard(destination: .board(cardID: boardCard.id, columnID: backlog.id, expected: snapshot.revision), text: "Task [[Duplicate]]")
        XCTAssertEqual(try String(contentsOf: f.vault.appendingPathComponent("Duplicate.md"), encoding: .utf8), "# D2\n")
        XCTAssertEqual(try String(contentsOf: f.vault.appendingPathComponent("Nested/Duplicate.md"), encoding: .utf8), "# D1\n")
        let run = try XCTUnwrap(f.store.workspace.automationRuns.first(where: { $0.ruleID == "project-crow" }))
        XCTAssertEqual(run.state, .failed, run.message ?? "")
        XCTAssertTrue(run.message?.lowercased().contains("ambiguous") == true, run.message ?? "")

        let malformed = try await fixture(
            boardText: "---\nkanban-plugin: board\n---\n## Backlog\n",
            noteText: "---\ntitle: [\n---\n# Note\n"
        )
        let malformedBoardPath = malformed.board.resolvingSymlinksInPath().standardizedFileURL.path
        installRules(rule(boardPath: malformedBoardPath), on: malformed.store)
        let malformedCard = try XCTUnwrap(malformed.store.cards.first(where: { $0.url.lastPathComponent == "Board.md" }))
        let malformedSnapshot = try XCTUnwrap(malformedCard.snapshot)
        let malformedBacklog = try XCTUnwrap(KanbanBoard(markdown: malformedSnapshot.text).columns.first)
        _ = try malformed.store.createTextCard(destination: .board(cardID: malformedCard.id, columnID: malformedBacklog.id, expected: malformedSnapshot.revision), text: "Task [[Note]]")
        XCTAssertEqual(try String(contentsOf: malformed.note, encoding: .utf8), "---\ntitle: [\n---\n# Note\n")
        let malformedRun = try XCTUnwrap(malformed.store.workspace.automationRuns.first(where: { $0.ruleID == "project-crow" }))
        XCTAssertEqual(malformedRun.state, .failed)
    }
}
