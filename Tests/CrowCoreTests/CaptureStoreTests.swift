import XCTest
@testable import CrowApp
import CrowCore

@MainActor
final class CaptureStoreTests: XCTestCase {
    private func root() throws -> URL {
        let url = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
        addTeardownBlock { try? FileManager.default.removeItem(at: url) }
        return url
    }

    private func makeStore(_ root: URL) async -> CrowStore {
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations()
        return store
    }

    func testURLDeliveryPersistsExactlyOneCaptureAcrossRetriesAndRelaunch() async throws {
        let root = try root()
        let store = await makeStore(root)
        let url = CrowCaptureURL.make(title: "Follow up", origin: "Alfred", requestID: "alfred-001")
        store.receiveIncomingURL(url)
        XCTAssertEqual(store.workspace.activeInbox.count, 1)
        store.receiveIncomingURL(url)
        XCTAssertEqual(store.workspace.activeInbox.count, 1)

        let restored = await makeStore(root)
        XCTAssertEqual(restored.workspace.activeInbox.count, 1)
        restored.receiveIncomingURL(url)
        XCTAssertEqual(restored.workspace.activeInbox.count, 1)
        XCTAssertEqual(restored.workspace.activeInbox.first?.origin, "Alfred")
    }

    func testMissingTitleOpensComposerAndCancellationLeavesInboxEmpty() async throws {
        let root = try root()
        let store = await makeStore(root)
        store.receiveIncomingURL(CrowCaptureURL.make(origin: "Alfred"))
        let pending = try XCTUnwrap(store.pendingCapture)
        XCTAssertTrue(pending.title.isEmpty)
        store.cancelPendingCapture()
        XCTAssertNil(store.pendingCapture)
        XCTAssertTrue(store.workspace.activeInbox.isEmpty)
    }

    func testMissingTitleIsDeferredBehindAnActiveEditWithoutDismissingIt() async throws {
        let root = try root()
        let store = await makeStore(root)
        store.editing = true
        let url = CrowCaptureURL.make(origin: "Alfred", requestID: "defer-1")
        store.receiveIncomingURL(url)
        XCTAssertNil(store.pendingCapture)
        XCTAssertEqual(store.deferredCaptureURLs.count, 1)
        XCTAssertTrue(store.workspace.activeInbox.isEmpty)
        store.editing = false
        store.processDeferredCaptures()
        XCTAssertNotNil(store.pendingCapture)
    }

    func testNewMarkdownRequestCreatesOneEmptyBackingNote() async throws {
        let root = try root()
        let captureFolder = root.appendingPathComponent("Captures")
        try FileManager.default.createDirectory(at: captureFolder, withIntermediateDirectories: true)
        let store = await makeStore(root)
        try store.setCaptureFolder(captureFolder)
        let url = CrowCaptureURL.make(title: "New note", newMarkdown: true, requestID: "note-1")
        store.receiveIncomingURL(url)
        let item = try XCTUnwrap(store.workspace.activeInbox.first)
        let note = try XCTUnwrap(item.notePath)
        XCTAssertTrue(FileManager.default.fileExists(atPath: note))
        XCTAssertEqual(try String(contentsOfFile: note, encoding: .utf8), "")
        store.receiveIncomingURL(url)
        let notes = try FileManager.default.contentsOfDirectory(atPath: captureFolder.path).filter { $0.hasSuffix(".md") }
        XCTAssertEqual(notes.count, 1)
    }

    func testFilingWorkspaceCaptureRegistersMemberAndPreservesInboxMetadata() async throws {
        let root = try root()
        let captureFolder = root.appendingPathComponent("Captures")
        try FileManager.default.createDirectory(at: captureFolder, withIntermediateDirectories: true)
        let store = await makeStore(root)
        try store.setCaptureFolder(captureFolder)
        let link = LinkageURL.makeOpenURL(id: UUID())
        store.workspace.linkageEntries = [LinkageEntry(id: UUID(), reference: LinkageReference(pluginID: "url", payload: ["url": "https://example.test", "title": "Example"]), lastCopiedAt: Date())]
        store.receiveIncomingURL(CrowCaptureURL.make(title: "Filed card", origin: "Agent", link: link, requestID: "file-1"))
        let item = try XCTUnwrap(store.workspace.activeInbox.first)
        store.fileInboxItem(item.id, to: .backlog)
        XCTAssertTrue(store.workspace.activeInbox.isEmpty)
        let filed = try XCTUnwrap(store.workspace.filedInbox.first)
        XCTAssertEqual(filed.origin, "Agent")
        XCTAssertEqual(filed.destinationLabel, "Backlog")
        XCTAssertEqual(store.workspace.files.count, 1)
        let note = try XCTUnwrap(store.workspace.files.first)
        let text = try String(contentsOfFile: note.path, encoding: .utf8)
        XCTAssertTrue(text.contains("Filed card"))
        XCTAssertTrue(text.contains(link.absoluteString))
        XCTAssertTrue(text.contains("Agent"))
        let card = try XCTUnwrap(store.cards.first)
        XCTAssertEqual(store.status(card), .backlog)
    }

    func testFilingObsidianCaptureUsesTaskInsertionAndPreservesUnrelatedMarkdown() async throws {
        let root = try root()
        let captureFolder = root.appendingPathComponent("Captures")
        try FileManager.default.createDirectory(at: captureFolder, withIntermediateDirectories: true)
        let board = root.appendingPathComponent("Board.md")
        let original = "## Backlog\n- [ ] Existing\n\n## Done\n- [x] Finished\n"
        try Data(original.utf8).write(to: board)
        let store = await makeStore(root)
        try store.setCaptureFolder(captureFolder)
        store.importFiles([board]); await store.waitForFileOperations()
        let boardCard = try XCTUnwrap(store.cards.first(where: { $0.url.lastPathComponent == "Board.md" }))
        let column = try XCTUnwrap(KanbanBoard(markdown: original).columns.first)
        store.receiveIncomingURL(CrowCaptureURL.make(title: "Board capture", origin: "Alfred", requestID: "board-1"))
        let item = try XCTUnwrap(store.workspace.activeInbox.first)
        store.fileInboxItem(item.id, toBoard: boardCard, column: column)
        let saved = try String(contentsOf: board, encoding: .utf8)
        XCTAssertTrue(saved.contains("Board capture"))
        XCTAssertTrue(saved.contains("- [ ] Existing"))
        XCTAssertTrue(saved.contains("## Done\n- [x] Finished"))
        XCTAssertTrue(store.workspace.filedInbox.first?.destinationIsBoard == true)
    }

    func testInboxScriptRunsAfterCommitAndExternalScriptEditSkippedUntilAcknowledged() async throws {
        let root = try root()
        let scripts = root.appendingPathComponent("Scripts")
        try FileManager.default.createDirectory(at: scripts, withIntermediateDirectories: true)
        let output = root.appendingPathComponent("events.txt")
        let script = scripts.appendingPathComponent("capture.sh")
        try writeScript(script, output: output)
        let rulesText = """
        version: 1
        rules:
          - id: inbox-copy
            name: Inbox copy
            column: inbox
            event: added
            action:
              type: script
              script: \(script.path)
            completion: manual
        """
        try rulesText.write(to: scripts.appendingPathComponent("rules.yaml"), atomically: true, encoding: .utf8)

        let store = await makeStore(root)
        store.workspace.automationRulesText = rulesText
        store.workspace.automationRulesRevision = AutomationConfiguration.revision(rulesText)
        store.workspace.automationScriptFolderPath = scripts.path
        store.persist()
        store.establishAutomationBaseline()
        store.receiveIncomingURL(CrowCaptureURL.make(title: "First capture", requestID: "auto-1"))
        XCTAssertEqual(store.workspace.automationRuns.filter { $0.ruleID == "inbox-copy" }.count, 1)
        XCTAssertEqual(store.workspace.automationRuns.first(where: { $0.ruleID == "inbox-copy" })?.state, .started)
        let firstOutput = try String(contentsOf: output, encoding: .utf8)
        XCTAssertTrue(firstOutput.contains("First capture"))

        try writeScript(script, output: output, marker: "changed")
        store.refreshAutomationChanges()
        XCTAssertTrue(store.automationPendingChanges.contains { $0.kind == .script(AutomationExternalChanges.canonicalPath(script.path)) })
        let before = try String(contentsOf: output, encoding: .utf8)
        store.receiveIncomingURL(CrowCaptureURL.make(title: "Skipped capture", requestID: "auto-2"))
        XCTAssertEqual(try String(contentsOf: output, encoding: .utf8), before)
        XCTAssertTrue(store.workspace.automationRuns.contains { $0.ruleID == "inbox-copy" && $0.state == .skipped })

        store.acknowledgeAutomationChanges()
        XCTAssertTrue(store.automationPendingChanges.isEmpty)
        store.receiveIncomingURL(CrowCaptureURL.make(title: "After ack", requestID: "auto-3"))
        let after = try String(contentsOf: output, encoding: .utf8)
        XCTAssertTrue(after.contains("After ack"))
    }

    func testRerunUsesCurrentRuleAndScriptAfterCompletion() async throws {
        let root = try root()
        let captureFolder = root.appendingPathComponent("Captures")
        let scripts = root.appendingPathComponent("Scripts")
        try FileManager.default.createDirectory(at: captureFolder, withIntermediateDirectories: true)
        try FileManager.default.createDirectory(at: scripts, withIntermediateDirectories: true)
        let output = root.appendingPathComponent("build-events.txt")
        let first = scripts.appendingPathComponent("first.sh")
        let second = scripts.appendingPathComponent("second.sh")
        try writeScript(first, output: output, marker: "first")
        try writeScript(second, output: output, marker: "second")
        let rulesText = """
        version: 1
        rules:
          - id: backlog-copy
            name: Backlog copy
            column: workflow:backlog
            event: added
            action:
              type: script
              script: \(first.path)
            completion: manual
        """
        try rulesText.write(to: scripts.appendingPathComponent("rules.yaml"), atomically: true, encoding: .utf8)

        let store = await makeStore(root)
        try store.setCaptureFolder(captureFolder)
        store.workspace.automationRulesText = rulesText
        store.workspace.automationRulesRevision = AutomationConfiguration.revision(rulesText)
        store.workspace.automationScriptFolderPath = scripts.path
        store.persist()
        store.establishAutomationBaseline()
        store.receiveIncomingURL(CrowCaptureURL.make(title: "Build me", requestID: "rerun-1"))
        let item = try XCTUnwrap(store.workspace.activeInbox.first)
        store.fileInboxItem(item.id, to: .backlog)
        let run = try XCTUnwrap(store.workspace.automationRuns.first(where: { $0.ruleID == "backlog-copy" }))
        XCTAssertTrue(FileManager.default.fileExists(atPath: output.path))
        let cardID = try XCTUnwrap(store.workspace.files.first?.id)
        let activeChoices = store.automationRerunChoices(cardID: cardID)
        XCTAssertEqual(activeChoices.map(\.id), ["backlog-copy"])
        XCTAssertEqual(activeChoices.first?.disabledReason, "An execution is already active.")
        store.markAutomationRunComplete(run.id)
        XCTAssertFalse(store.hasActiveAutomation(cardID: cardID))
        XCTAssertNil(store.automationRerunChoices(cardID: cardID).first?.disabledReason)

        let changedRules = rulesText.replacingOccurrences(of: first.path, with: second.path)
        try changedRules.write(to: scripts.appendingPathComponent("rules.yaml"), atomically: true, encoding: .utf8)
        store.refreshAutomationChanges()
        store.acknowledgeAutomationChanges()
        store.rerunAutomation(cardID: cardID, itemID: nil, ruleID: "backlog-copy")
        let text = try String(contentsOf: output, encoding: .utf8)
        XCTAssertTrue(text.contains("second"))
    }

    func testSuccessfulFilingEmitsInboxRemovedOnlyAfterDestinationWrite() async throws {
        let root = try root()
        let captureFolder = root.appendingPathComponent("Captures")
        let scripts = root.appendingPathComponent("Scripts")
        try FileManager.default.createDirectory(at: captureFolder, withIntermediateDirectories: true)
        try FileManager.default.createDirectory(at: scripts, withIntermediateDirectories: true)
        let output = root.appendingPathComponent("removed.txt")
        let script = scripts.appendingPathComponent("removed.sh")
        try writeScript(script, output: output)
        let rulesText = """
        version: 1
        rules:
          - id: inbox-removed
            name: Inbox removed
            column: inbox
            event: removed
            action:
              type: script
              script: \(script.path)
            completion: manual
        """
        try rulesText.write(to: scripts.appendingPathComponent("rules.yaml"), atomically: true, encoding: .utf8)
        let store = await makeStore(root)
        try store.setCaptureFolder(captureFolder)
        store.workspace.automationRulesText = rulesText
        store.workspace.automationRulesRevision = AutomationConfiguration.revision(rulesText)
        store.workspace.automationScriptFolderPath = scripts.path
        store.persist()
        store.establishAutomationBaseline()
        store.receiveIncomingURL(CrowCaptureURL.make(title: "Removed event", requestID: "removed-1"))
        XCTAssertFalse(FileManager.default.fileExists(atPath: output.path))
        let item = try XCTUnwrap(store.workspace.activeInbox.first)
        store.fileInboxItem(item.id, to: .done)
        let run = try XCTUnwrap(store.workspace.automationRuns.first { $0.ruleID == "inbox-removed" })
        XCTAssertEqual(run.event, .removed)
        XCTAssertEqual(run.state, .started)
        XCTAssertTrue(try String(contentsOf: output, encoding: .utf8).contains("Removed event"))
    }

    private func writeScript(_ url: URL, output: URL, marker: String = "base") throws {
        let text = """
        #!/bin/sh
        printf '\(marker) ' >> '\(output.path)'
        cat >> '\(output.path)'
        printf '\\n' >> '\(output.path)'
        """
        try text.write(to: url, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: url.path)
    }
}
