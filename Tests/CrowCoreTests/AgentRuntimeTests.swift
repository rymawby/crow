import Foundation
import XCTest
@testable import CrowCore
@testable import CrowApp

@MainActor
final class FakeAgentProcessDriver: AgentProcessDriver {
    struct Start {
        let launch: AgentProviderLaunch
        let profile: URL
        let directory: URL
    }

    var acceptsBracketedPaste = true
    var isRunning = false
    var startSucceeds = true
    private(set) var starts: [Start] = []
    private(set) var sends: [String] = []
    private(set) var terminations = 0

    func start(launch: AgentProviderLaunch, profile: URL, environment: [String], directory: URL) {
        starts.append(Start(launch: launch, profile: profile, directory: directory))
        isRunning = startSucceeds
    }

    func send(_ text: String) {
        guard isRunning else { return }
        sends.append(text)
    }

    func terminate() {
        terminations += 1
        isRunning = false
    }
}

@MainActor
final class AgentRuntimeTests: XCTestCase {
    private func temporaryRoot() throws -> URL {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent("CrowAgentRuntime-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        return root
    }

    private func makeStore(root: URL, noteText: String = "# Credit Card Categorisation\n\nBody\n") async throws -> (CrowStore, Card, URL) {
        let note = root.appendingPathComponent("credit-card.md")
        try Data(noteText.utf8).write(to: note)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations()
        store.importFiles([note])
        await store.waitForFileOperations()
        let card = try XCTUnwrap(store.cards.first(where: { $0.url.lastPathComponent == note.lastPathComponent }))
        return (store, card, note)
    }

    private func availableCodexManager() -> AgentSessionManager {
        AgentSessionManager(capabilities: [
            AgentProviderCapability(
                provider: .codex,
                isAvailable: true,
                supportsEmbeddedTerminal: true,
                supportsEditablePrefill: true,
                supportsSubmitDetection: true,
                supportsExactResume: true,
                supportsIsolation: true,
                verifiedOnThisMac: true
            )
        ])
    }

    func testAgentDisplayTitleUsesPlainTaskTextOrResolvedLinkedNoteTitle() async throws {
        let root = try temporaryRoot()
        defer { try? FileManager.default.removeItem(at: root) }
        let note = root.appendingPathComponent("Other.md")
        try Data("# Linked note title\n".utf8).write(to: note)
        let board = root.appendingPathComponent("Board.md")
        let markdown = "## Backlog\n- [ ] Plain task\n- [ ] Task [[Other]]\n"
        try Data(markdown.utf8).write(to: board)
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations()
        store.importFiles([board, note])
        await store.waitForFileOperations()
        let boardCard = try XCTUnwrap(store.cards.first(where: { $0.url.lastPathComponent == "Board.md" }))
        let items = KanbanBoard(markdown: markdown).columns.flatMap(\.cards)
        let plain = try XCTUnwrap(items.first(where: { $0.text.contains("Plain task") }))
        let linked = try XCTUnwrap(items.first(where: { $0.text.contains("[[Other]]") }))

        XCTAssertEqual(store.agentDisplayTitle(cardID: boardCard.id, itemID: plain.id), "Plain task")
        XCTAssertEqual(store.agentDisplayTitle(cardID: boardCard.id, itemID: linked.id), "Linked note title")
    }

    func testPrepareT3DraftExpandsTheTargetTitleInJoinedPrompts() async throws {
        let root = try temporaryRoot()
        defer { try? FileManager.default.removeItem(at: root) }
        let (store, card, _) = try await makeStore(root: root)
        store.workspace.addJoinPrompt(
            cardID: card.id,
            name: "Spec",
            text: "You are an expert spec writer. I want to create a spec for a new feature: {title}. Continue."
        )
        store.persist()
        let project = T3Project(id: "fixture", title: "Fixture", repository: "rymawby/crow")
        let revision = try XCTUnwrap(card.snapshot?.revision)
        let prepared = try store.prepareT3Draft(
            cardID: card.id,
            expected: revision,
            itemID: nil,
            payload: .text,
            link: nil,
            project: project
        )
        let prompt = prepared.url.absoluteString.removingPercentEncoding ?? ""
        XCTAssertTrue(prompt.contains("feature: Credit Card Categorisation. Continue."))
        XCTAssertFalse(prompt.contains("{title}"))
    }

    func testClosingAndReopeningALivePanelKeepsOneProcessAndTheSameRuntime() async throws {
        let root = try temporaryRoot()
        defer { try? FileManager.default.removeItem(at: root) }
        let (store, card, _) = try await makeStore(root: root)
        let manager = availableCodexManager()
        let driver = FakeAgentProcessDriver()
        manager.processDriverFactory = { driver }
        manager.stagingRootOverride = root.appendingPathComponent("staging")
        manager.attach(store)

        let first = try XCTUnwrap(manager.openSession(cardID: card.id))
        XCTAssertEqual(driver.starts.count, 1)

        manager.closePanel()
        XCTAssertNil(manager.presentedSessionID)
        XCTAssertFalse(driver.terminations > 0, "Closing the panel must not terminate a live provider")

        for _ in 0..<3 {
            let reopened = try XCTUnwrap(manager.openSession(cardID: card.id))
            XCTAssertTrue(first === reopened)
        }
        XCTAssertEqual(driver.starts.count, 1)
        XCTAssertEqual(first.processState, .starting)
    }

    func testReopeningAfterExitStartsOneFreshProcessResumingTheRecordedConversation() async throws {
        let root = try temporaryRoot()
        defer { try? FileManager.default.removeItem(at: root) }
        let (store, card, _) = try await makeStore(root: root)
        let record = store.workspace.newAgentSession(cardID: card.id, provider: .codex, conversationID: "conv-123")
        store.persist()
        let manager = availableCodexManager()
        let driver = FakeAgentProcessDriver()
        manager.processDriverFactory = { driver }
        manager.stagingRootOverride = root.appendingPathComponent("staging")
        manager.attach(store)

        let first = try XCTUnwrap(manager.openSession(cardID: card.id))
        XCTAssertEqual(driver.starts.count, 1)
        XCTAssertTrue(driver.starts[0].launch.arguments.contains("resume"))
        XCTAssertTrue(driver.starts[0].launch.arguments.contains("conv-123"))

        first.processEnded(1)
        XCTAssertTrue(first.needsRecovery)
        XCTAssertEqual(first.processState, .exited(1))

        manager.closePanel()
        let reopened = try XCTUnwrap(manager.openSession(cardID: card.id))
        XCTAssertFalse(first === reopened)
        XCTAssertEqual(driver.starts.count, 2)
        XCTAssertTrue(driver.starts[1].launch.arguments.contains("resume"))
        XCTAssertTrue(driver.starts[1].launch.arguments.contains("conv-123"))
        XCTAssertEqual(store.workspace.activeAgentSession(cardID: card.id)?.id, record.id)
    }

    func testCodexRolloutMatchesCanonicalStagingDirectoryOnly() throws {
        let root = try temporaryRoot()
        defer { try? FileManager.default.removeItem(at: root) }
        let cwd = root.appendingPathComponent("staging")
        try FileManager.default.createDirectory(at: cwd, withIntermediateDirectories: true)
        let alias = root.appendingPathComponent("alias")
        try FileManager.default.createSymbolicLink(at: alias, withDestinationURL: cwd)
        let sessions = root.appendingPathComponent("sessions")
        try FileManager.default.createDirectory(at: sessions, withIntermediateDirectories: true)
        for (id, path) in [("correct", alias.path), ("wrong", cwd.path + "-other")] {
            let event: [String: Any] = ["type": "session_meta", "payload": ["id": id, "cwd": path]]
            try JSONSerialization.data(withJSONObject: event).write(to: sessions.appendingPathComponent(id + ".jsonl"))
        }
        XCTAssertEqual(AgentTerminalRuntime.newestCodexSession(in: sessions, after: .distantPast, cwd: cwd), "correct")
    }

    func testRunningProcessWithoutPasteModeDoesNotAcceptJoinedPrompts() async throws {
        let root = try temporaryRoot()
        defer { try? FileManager.default.removeItem(at: root) }
        let (store, card, _) = try await makeStore(root: root)
        store.workspace.addJoinPrompt(cardID: card.id, name: "Spec", text: "Fixture")
        let manager = availableCodexManager()
        let driver = FakeAgentProcessDriver()
        driver.acceptsBracketedPaste = false
        manager.processDriverFactory = { driver }
        manager.stagingRootOverride = root.appendingPathComponent("staging")
        manager.readinessDelay = 0.01
        manager.attach(store)

        let runtime = try XCTUnwrap(manager.openSession(cardID: card.id))
        runtime.confirmReady(generation: runtime.processGeneration)
        XCTAssertFalse(runtime.canInsertJoinedPrompts)
        runtime.insertJoinedPrompts()
        XCTAssertTrue(driver.sends.isEmpty)
        XCTAssertEqual(store.workspace.joins(cardID: card.id).items.count, 1)

        driver.acceptsBracketedPaste = true
        runtime.confirmReady(generation: runtime.processGeneration)
        XCTAssertTrue(runtime.canInsertJoinedPrompts)
        runtime.insertJoinedPrompts()
        XCTAssertEqual(driver.sends.count, 1)
    }

    func testReadinessFailureIsActionableAndRetryStartsExactlyOneReplacement() async throws {
        let root = try temporaryRoot()
        defer { try? FileManager.default.removeItem(at: root) }
        let (store, card, _) = try await makeStore(root: root)
        let manager = availableCodexManager()
        let driver = FakeAgentProcessDriver()
        driver.startSucceeds = false
        manager.processDriverFactory = { driver }
        manager.stagingRootOverride = root.appendingPathComponent("staging")
        manager.readinessDelay = 0.01
        manager.attach(store)

        let failed = try XCTUnwrap(manager.openSession(cardID: card.id))
        try await Task.sleep(nanoseconds: 120_000_000)
        XCTAssertTrue(failed.needsRecovery)
        XCTAssertTrue(failed.processState.unavailableReason?.contains("process stopped") == true)
        XCTAssertNotNil(failed.recoveryMessage)

        driver.startSucceeds = true
        let retried = try XCTUnwrap(manager.retry(failed))
        XCTAssertFalse(failed === retried)
        XCTAssertEqual(driver.starts.count, 2)
        XCTAssertTrue(manager.isCurrent(retried))
        XCTAssertFalse(manager.isCurrent(failed))
    }

    func testReopeningAConversationThatNeverStartedRemotelyStartsACleanProcess() async throws {
        let root = try temporaryRoot()
        defer { try? FileManager.default.removeItem(at: root) }
        let (store, card, _) = try await makeStore(root: root)
        let manager = availableCodexManager()
        let driver = FakeAgentProcessDriver()
        manager.processDriverFactory = { driver }
        manager.stagingRootOverride = root.appendingPathComponent("staging")
        manager.attach(store)

        let first = try XCTUnwrap(manager.openSession(cardID: card.id))
        XCTAssertEqual(driver.starts.count, 1)
        XCTAssertFalse(driver.starts[0].launch.arguments.contains("resume"))

        first.processEnded(0)
        manager.closePanel()
        _ = try XCTUnwrap(manager.openSession(cardID: card.id))
        XCTAssertEqual(driver.starts.count, 2)
        XCTAssertFalse(driver.starts[1].launch.arguments.contains("resume"))
    }

    func testLateExitFromAReplacedProcessCannotMarkTheCurrentProcessExited() async throws {
        let root = try temporaryRoot()
        defer { try? FileManager.default.removeItem(at: root) }
        let (store, card, _) = try await makeStore(root: root)
        let record = store.workspace.newAgentSession(cardID: card.id, provider: .codex, conversationID: "conv-late")
        store.persist()
        let manager = availableCodexManager()
        let driver = FakeAgentProcessDriver()
        manager.processDriverFactory = { driver }
        manager.stagingRootOverride = root.appendingPathComponent("staging")
        manager.attach(store)

        let first = try XCTUnwrap(manager.openSession(cardID: card.id))
        first.processEnded(1)
        let second = try XCTUnwrap(manager.openSession(cardID: card.id))
        XCTAssertFalse(first === second)
        let generation = second.processGeneration
        first.processEnded(1, generation: generation)
        XCTAssertEqual(first.processState, .idle, "The replaced runtime is stopped")
        XCTAssertEqual(second.processState, .starting, "The current process stays live")
    }

    func testInsertionWaitsForReadinessExpandsTitleAndSkipsAlreadyInsertedJoins() async throws {
        let root = try temporaryRoot()
        defer { try? FileManager.default.removeItem(at: root) }
        let (store, card, _) = try await makeStore(root: root)
        let firstJoin = store.workspace.addJoinPrompt(
            cardID: card.id,
            name: "Spec",
            text: "You are an expert spec writer. I want to create a spec for a new feature: {title}. Write the rest."
        )
        store.persist()
        let manager = availableCodexManager()
        let driver = FakeAgentProcessDriver()
        manager.processDriverFactory = { driver }
        manager.stagingRootOverride = root.appendingPathComponent("staging")
        manager.readinessDelay = 0.01
        manager.attach(store)

        let runtime = try XCTUnwrap(manager.openSession(cardID: card.id))
        XCTAssertEqual(runtime.processState, .starting)
        XCTAssertFalse(runtime.canInsertJoinedPrompts)
        XCTAssertNotNil(runtime.insertionNotice)
        runtime.insertJoinedPrompts()
        XCTAssertTrue(driver.sends.isEmpty)
        XCTAssertEqual(store.workspace.joins(cardID: card.id).items.map(\.id), [firstJoin])

        try await Task.sleep(nanoseconds: 120_000_000)
        XCTAssertEqual(runtime.processState, .ready)
        XCTAssertTrue(runtime.canInsertJoinedPrompts)

        runtime.insertJoinedPrompts()
        XCTAssertEqual(driver.sends.count, 1)
        XCTAssertTrue(driver.sends[0].contains("feature: Credit Card Categorisation."))
        runtime.insertJoinedPrompts()
        XCTAssertEqual(driver.sends.count, 1, "A repeated click must not repeat the same joins")
        try await Task.sleep(nanoseconds: 1_700_000_000)
        XCTAssertEqual(driver.sends.count, 1, "The startup prefill must skip a batch inserted manually")


        let secondJoin = store.workspace.addJoinPrompt(cardID: card.id, name: "Later", text: "Then do {title} again.")
        store.persist()
        runtime.updateJoins(store.workspace.joins(cardID: card.id))
        runtime.insertJoinedPrompts()
        XCTAssertEqual(driver.sends.count, 2)
        XCTAssertTrue(driver.sends[1].contains("Then do Credit Card Categorisation again."))
        XCTAssertFalse(driver.sends[1].contains("feature: Credit Card Categorisation."))
        XCTAssertEqual(store.workspace.joins(cardID: card.id).items.map(\.id), [firstJoin, secondJoin])
    }

    func testSubmitConsumesOnlyTheInsertedJoinsAndClearsTheirPendingState() async throws {
        let root = try temporaryRoot()
        defer { try? FileManager.default.removeItem(at: root) }
        let (store, card, _) = try await makeStore(root: root)
        let insertedID = store.workspace.addJoinPrompt(cardID: card.id, name: "First", text: "First {title}")
        store.persist()
        let manager = availableCodexManager()
        let driver = FakeAgentProcessDriver()
        manager.processDriverFactory = { driver }
        manager.stagingRootOverride = root.appendingPathComponent("staging")
        manager.readinessDelay = 0.01
        manager.attach(store)

        let runtime = try XCTUnwrap(manager.openSession(cardID: card.id))
        try await Task.sleep(nanoseconds: 120_000_000)
        runtime.insertJoinedPrompts()
        XCTAssertEqual(driver.sends.count, 1)

        let laterID = store.workspace.addJoinPrompt(cardID: card.id, name: "Later", text: "Later {title}")
        store.persist()
        runtime.updateJoins(store.workspace.joins(cardID: card.id))
        // The inserted batch is in the composer, so the later join waits for an explicit click.
        XCTAssertTrue(runtime.hasPendingJoinedPrompts)

        runtime.observeInput([0x0D])
        XCTAssertEqual(store.workspace.joins(cardID: card.id).items.map(\.id), [laterID])
        XCTAssertTrue(runtime.hasPendingJoinedPrompts, "The later join is still pending")
        XCTAssertFalse(runtime.canInsertJoinedPrompts, "Insertion waits for the run to finish")
        runtime.finishRun(message: "Done")
        runtime.insertJoinedPrompts()
        XCTAssertEqual(driver.sends.count, 2)
        XCTAssertTrue(driver.sends[1].contains("Later Credit Card Categorisation"))
        XCTAssertEqual(store.workspace.joins(cardID: card.id).items.map(\.id), [laterID])
        XCTAssertNotEqual(insertedID, laterID)
    }

    func testInsertionPreservesExistingComposerTextAndKeepsJoinsOnDeliveryFailure() async throws {
        let root = try temporaryRoot()
        defer { try? FileManager.default.removeItem(at: root) }
        let (store, card, _) = try await makeStore(root: root)
        let joinID = store.workspace.addJoinPrompt(cardID: card.id, name: "Spec", text: "New text: {title}.")
        store.persist()
        let manager = availableCodexManager()
        let driver = FakeAgentProcessDriver()
        manager.processDriverFactory = { driver }
        manager.stagingRootOverride = root.appendingPathComponent("staging")
        manager.readinessDelay = 0.01
        manager.attach(store)

        let runtime = try XCTUnwrap(manager.openSession(cardID: card.id))
        try await Task.sleep(nanoseconds: 120_000_000)
        runtime.observeInput(Array("Existing composer text ".utf8))
        runtime.insertJoinedPrompts()
        XCTAssertEqual(driver.sends.count, 1)
        XCTAssertFalse(driver.sends[0].contains("\u{15}"), "Insertion must never clear the composer")
        XCTAssertEqual(store.workspace.joins(cardID: card.id).items.map(\.id), [joinID])

        driver.isRunning = false
        let newerID = store.workspace.addJoinPrompt(cardID: card.id, name: "Newer", text: "Deliver me")
        store.persist()
        runtime.updateJoins(store.workspace.joins(cardID: card.id))
        runtime.insertJoinedPrompts()
        XCTAssertEqual(store.workspace.joins(cardID: card.id).items.map(\.id), [joinID, newerID])
        XCTAssertTrue(runtime.needsRecovery)
    }
}
