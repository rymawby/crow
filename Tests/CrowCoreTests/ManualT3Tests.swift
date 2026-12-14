import Foundation
import XCTest
@testable import CrowApp
@testable import CrowCore

private final class RecordingT3Launcher: T3RunLaunching {
    var handoffs: [T3Handoff] = []
    var result: T3LaunchResult = .startedRun(
        T3CLIThreadStart(threadID: "thread-1", projectID: "project-1", runID: "run-1")
    )
    func launch(_ handoff: T3Handoff) -> T3LaunchResult {
        handoffs.append(handoff)
        return result
    }
}

final class ManualT3Tests: XCTestCase {
    private let catalogPath = "/tmp/crow-test/t3-projects.json"

    // MARK: - Availability and guidance

    func testHandoffModesAreDistinctAndExplainMissingCLINotHidden() {
        let project = T3Project(id: "crow", title: "Crow", repository: "owner/name", path: "/tmp/crow")

        let noCLI = T3HandoffAvailability.modeChoices(
            cliAvailable: false, projects: [project], catalogPath: catalogPath
        )
        XCTAssertEqual(noCLI.map(\.id), ["startAndTrack", "prepareDraft"])
        XCTAssertEqual(noCLI.map(\.label), ["Start and track", "Prepare draft"])
        XCTAssertNotEqual(noCLI[0].label, noCLI[1].label)
        let startReason = try! XCTUnwrap(noCLI[0].unavailableReason)
        XCTAssertTrue(startReason.contains("CROW_T3_CLI_PATH"), startReason)
        XCTAssertTrue(startReason.contains("~/.t3/bin/t3"), startReason)
        XCTAssertNil(noCLI[1].unavailableReason)

        let noProjects = T3HandoffAvailability.modeChoices(
            cliAvailable: true, projects: [], catalogPath: catalogPath
        )
        XCTAssertTrue(try! XCTUnwrap(noProjects[0].unavailableReason).contains(catalogPath))
        XCTAssertTrue(try! XCTUnwrap(noProjects[1].unavailableReason).contains(catalogPath))
    }

    func testCatalogGuidanceNamesThePathAndOverride() {
        let guidance = T3ProjectCatalog.configurationGuidance(path: catalogPath)
        XCTAssertTrue(guidance.contains(catalogPath), guidance)
        XCTAssertTrue(guidance.contains("CROW_T3_PROJECTS_PATH"), guidance)
        XCTAssertTrue(T3CLI.installationGuidance.contains("CROW_T3_CLI_PATH"))
    }

    func testStartProjectsAllowCLITargetsWithoutRepositoryAndDraftRequiresRepository() throws {
        let cliOnly = T3Project(id: "local-1", title: "Local", repository: nil, path: "/tmp/local", cliTarget: true)
        let draftOnly = T3Project(id: "remote", title: "Remote", repository: "owner/name", cliTarget: false)
        let projects = [cliOnly, draftOnly]

        XCTAssertEqual(LeaderPayload.projectChoices(projects, mode: .startAndTrack).map(\.label), ["Local"])
        XCTAssertEqual(LeaderPayload.projectChoices(projects, mode: .prepareDraft).map(\.label), ["Remote"])
    }

    func testCatalogDistinguishesARealCLITargetFromCrowsLocalIdentity() throws {
        let json = #"[{"title":"Path","path":"/tmp/project"},{"id":"real-id","title":"ID"},{"title":"Draft","repository":"owner/name"}]"#
        let projects = try XCTUnwrap(T3ProjectCatalog.decode(Data(json.utf8)))
        XCTAssertEqual(projects.map(\.canStartWithCLI), [true, true, false])
        XCTAssertEqual(projects.map(\.canPrepareDraft), [false, false, true])
        XCTAssertEqual(projects[2].id, "project-2")
    }

    // MARK: - Manual run model

    func testManualRunCarriesIdentityAndStatusLabels() {
        let project = T3Project(id: "crow", title: "Crow", repository: nil, path: "/tmp/crow", provider: "codex", model: "gpt")
        let start = T3CLIThreadStart(threadID: "thread-1", projectID: "project-1", runID: "run-1")
        var run = AutomationRun.manualT3(
            thread: start,
            cardKey: "workspace:ABC",
            columnID: "workflow:work",
            cardTitle: "Card",
            project: project
        )
        XCTAssertTrue(run.isManual)
        XCTAssertEqual(run.ruleID, ManualT3.ruleID)
        XCTAssertEqual(run.threadID, "thread-1")
        XCTAssertEqual(run.runID, "run-1")
        XCTAssertEqual(run.project, "project-1")
        XCTAssertEqual(run.provider, "codex")
        XCTAssertEqual(run.model, "gpt")
        XCTAssertTrue(run.blocksMovement)
        XCTAssertEqual(run.manualT3StatusText, "T3 in progress · status unknown")
        XCTAssertEqual(run.manualT3AccessibilityLabel, "T3 Code run in progress, status unknown")

        run.threadStatus = "running"
        XCTAssertEqual(run.manualT3StatusText, "T3 in progress · running")
        XCTAssertEqual(run.manualT3AccessibilityLabel, "T3 Code run in progress, status running")

        run.threadStatus = "UNKNOWN"
        XCTAssertEqual(run.manualT3StatusText, "T3 in progress · status unknown")

        run.state = .complete
        XCTAssertNil(run.manualT3StatusText)
        XCTAssertFalse(run.blocksMovement)
    }

    func testManualRunIsSeparateFromConfiguredRuleRuns() {
        let rule = AutomationRun(
            ruleID: "build", ruleName: "Build", cardKey: "workspace:ABC", columnID: "workflow:work",
            event: .added, state: .started, threadID: "thread-rule", completion: .t3Tracked
        )
        let manual = AutomationRun.manualT3(
            thread: T3CLIThreadStart(threadID: "thread-manual"),
            cardKey: "workspace:ABC", columnID: "workflow:work", cardTitle: nil,
            project: T3Project(id: "crow", title: "Crow", repository: nil)
        )
        XCTAssertFalse(rule.isManual)
        XCTAssertTrue(manual.isManual)
        XCTAssertNil(rule.manualT3StatusText)
    }

    func testUnknownSettlementDetectionKeepsUnreachableThreadsTracked() {
        let requested = ["thread-1", "thread-2", "thread-3"]
        let snapshot = T3CLIThreadSnapshot(threadID: "thread-2", status: "running", activeRunID: "run-2")
        XCTAssertEqual(
            AutomationTracking.unknownThreadIDs(requested: requested, snapshots: [snapshot]),
            ["thread-1", "thread-3"]
        )
    }

    func testBoardKeysSplitAtTheFinalLineIdSoHashInAFilenameIsNotMisread() {
        XCTAssertEqual(ManualT3.boardKey(path: "/vault/board.md", itemID: 4), "board:/vault/board.md#4")
        let plain = try! XCTUnwrap(ManualT3.boardLocation(of: "board:/vault/board.md#4"))
        XCTAssertEqual(plain.path, "/vault/board.md")
        XCTAssertEqual(plain.itemID, 4)
        let hashed = try! XCTUnwrap(ManualT3.boardLocation(of: "board:/vault/plan#2.md#7"))
        XCTAssertEqual(hashed.path, "/vault/plan#2.md")
        XCTAssertEqual(hashed.itemID, 7)
        let trailing = try! XCTUnwrap(ManualT3.boardLocation(of: "board:/vault/plan#2#9"))
        XCTAssertEqual(trailing.path, "/vault/plan#2")
        XCTAssertEqual(trailing.itemID, 9)
        XCTAssertNil(ManualT3.boardLocation(of: "workspace:ABC"))
        XCTAssertNil(ManualT3.boardLocation(of: "board:/vault/board.md#nope"))
        XCTAssertNil(ManualT3.boardLocation(of: "board:#4"))
    }

    // MARK: - Workspace tracking and persistence

    func testWorkspaceAttachesManualRunToTheExactCardAndTask() {
        var workspace = Workspace()
        let workspaceKey = "workspace:\(UUID().uuidString)"
        let boardKey = "board:/tmp/board.md#5"
        let otherKey = "board:/tmp/board.md#6"
        let workspaceRun = AutomationRun.manualT3(
            thread: T3CLIThreadStart(threadID: "thread-w"), cardKey: workspaceKey,
            columnID: "workflow:work", cardTitle: "Workspace card",
            project: T3Project(id: "crow", title: "Crow", repository: nil)
        )
        let boardRun = AutomationRun.manualT3(
            thread: T3CLIThreadStart(threadID: "thread-b"), cardKey: boardKey,
            columnID: "board:/tmp/board.md#2", cardTitle: "Task A",
            cardRevision: Data("board-revision-1".utf8),
            project: T3Project(id: "crow", title: "Crow", repository: nil)
        )
        workspace.appendAutomationRuns([workspaceRun, boardRun])

        XCTAssertEqual(workspace.attachedRuns(cardKey: workspaceKey, itemTitle: nil).map(\.threadID), ["thread-w"])
        XCTAssertEqual(workspace.attachedRuns(cardKey: boardKey, itemTitle: "Task A", cardRevision: Data("board-revision-1".utf8)).map(\.threadID), ["thread-b"])
        XCTAssertTrue(workspace.attachedRuns(cardKey: boardKey, itemTitle: "Task B", cardRevision: Data("board-revision-1".utf8)).isEmpty)
        // An identical title on a newer board revision is a different task.
        XCTAssertTrue(workspace.attachedRuns(cardKey: boardKey, itemTitle: "Task A", cardRevision: Data("board-revision-2".utf8)).isEmpty)
        XCTAssertTrue(workspace.attachedRuns(cardKey: boardKey, itemTitle: "Task A").isEmpty)
        XCTAssertTrue(workspace.attachedRuns(cardKey: otherKey, itemTitle: nil).isEmpty)
        XCTAssertTrue(workspace.hasActiveManualT3(cardKey: boardKey))
        XCTAssertFalse(workspace.hasActiveManualT3(cardKey: otherKey))
    }

    func testManualCompletionStopsOnlyManualTracking() {
        var workspace = Workspace()
        let key = "workspace:ABC"
        let manual = AutomationRun.manualT3(
            thread: T3CLIThreadStart(threadID: "thread-manual"), cardKey: key,
            columnID: "workflow:work", cardTitle: nil,
            project: T3Project(id: "crow", title: "Crow", repository: nil)
        )
        let rule = AutomationRun(
            ruleID: "build", ruleName: "Build", cardKey: key, columnID: "workflow:work",
            event: .added, state: .started, threadID: "thread-rule", completion: .t3Tracked
        )
        workspace.appendAutomationRuns([manual, rule])

        XCTAssertEqual(workspace.completeManualT3Runs(cardKey: key), 1)
        XCTAssertFalse(workspace.hasActiveManualT3(cardKey: key))
        XCTAssertTrue(workspace.automationRuns.contains { !$0.isManual && $0.isActive })
        XCTAssertTrue(workspace.automationRuns.contains { $0.threadID == "thread-manual" && $0.state == .complete })
        XCTAssertEqual(workspace.completeManualT3Runs(cardKey: key), 0)
    }

    func testSettlementClearsManualRunAndMovementGuard() {
        var workspace = Workspace()
        let key = "workspace:ABC"
        workspace.appendAutomationRuns([.manualT3(
            thread: T3CLIThreadStart(threadID: "thread-manual"), cardKey: key,
            columnID: "workflow:work", cardTitle: nil,
            project: T3Project(id: "crow", title: "Crow", repository: nil)
        )])
        workspace.settleTrackedAutomation(threadID: "thread-manual", status: "completed", link: "https://t3/thread")
        XCTAssertFalse(workspace.hasActiveManualT3(cardKey: key))
        XCTAssertEqual(workspace.automationRuns.first?.threadStatus, "completed")
        XCTAssertEqual(workspace.automationRuns.first?.threadLink, "https://t3/thread")
    }

    func testManualTrackingAndLegacyRunsSurviveWorkspaceReload() throws {
        var workspace = Workspace()
        workspace.appendAutomationRuns([.manualT3(
            thread: T3CLIThreadStart(threadID: "thread-manual", projectID: "p", runID: "r"),
            cardKey: "workspace:ABC", columnID: "workflow:work", cardTitle: "Card",
            project: T3Project(id: "crow", title: "Crow", repository: nil)
        ), .manualT3(
            thread: T3CLIThreadStart(threadID: "thread-board"),
            cardKey: "board:/tmp/board.md#3", columnID: "board:/tmp/board.md#1", cardTitle: "Task",
            cardRevision: Data("board-revision".utf8),
            project: T3Project(id: "crow", title: "Crow", repository: nil)
        )])
        let decoded = try JSONDecoder().decode(Workspace.self, from: JSONEncoder().encode(workspace))
        let restored = try XCTUnwrap(decoded.automationRuns.first { $0.threadID == "thread-manual" })
        XCTAssertTrue(restored.isManual)
        XCTAssertEqual(restored.threadID, "thread-manual")
        XCTAssertEqual(restored.cardTitle, "Card")
        XCTAssertNil(restored.cardRevision)
        XCTAssertEqual(
            decoded.automationRuns.first { $0.threadID == "thread-board" }?.cardRevision,
            Data("board-revision".utf8).base64EncodedString()
        )
        XCTAssertTrue(decoded.hasActiveManualT3(cardKey: "workspace:ABC"))

        // A workspace written before manual tracking existed has no new keys.
        var object = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(workspace)) as? [String: Any])
        var runs = try XCTUnwrap(object["automationRuns"] as? [[String: Any]])
        runs[0].removeValue(forKey: "manual")
        runs[0].removeValue(forKey: "cardTitle")
        object["automationRuns"] = runs
        let legacy = try JSONDecoder().decode(Workspace.self, from: JSONSerialization.data(withJSONObject: object))
        let legacyRun = try XCTUnwrap(legacy.automationRuns.first)
        XCTAssertFalse(legacyRun.isManual)
        XCTAssertNil(legacyRun.cardTitle)
        XCTAssertEqual(legacyRun.threadID, "thread-manual")
    }

    func testLeaderMenuExposesT3AndManualCompletionWithoutConfiguration() {
        let origin = LeaderUIState.Origin.workspace(UUID(), .triage, Data([1]))
        var state = LeaderUIState(origin: origin, destinations: LeaderDestinations(titles: ["Triage"]))
        state.level = .apps
        XCTAssertTrue(state.rows.contains { $0.key == "t" }, "T3 Code must stay visible without a configured project")

        state.choices = T3HandoffAvailability.modeChoices(cliAvailable: false, projects: [], catalogPath: catalogPath)
        state.modeChoices = state.choices
        state.level = .t3modes
        XCTAssertEqual(state.rows.map(\.label), ["Start and track", "Prepare draft"])
        XCTAssertTrue(state.rows.allSatisfy { $0.disabledReason != nil })

        state.level = .root
        XCTAssertFalse(state.rows.contains { $0.key == "c" })
        state.hasActiveManualT3 = true
        XCTAssertTrue(state.rows.contains { $0.key == "c" })
        // A detached run keeps manual completion reachable with an explanation.
        state.hasActiveManualT3 = false
        state.detachedManualT3Count = 2
        let completion = try! XCTUnwrap(state.rows.first { $0.key == "c" })
        XCTAssertEqual(completion.detail, "2 runs are no longer attached to tasks")
    }

    // MARK: - Store integration

    @MainActor
    func testManualStartRecordsConfirmedRunBlocksMovementAndSuppressesDuplicates() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let note = root.appendingPathComponent("fixture.md")
        let bytes = Data("---\nstatus: backlog\n---\n# Fixture\n\nBody text.\n".utf8)
        try bytes.write(to: note)
        let project = T3Project(id: "crow", title: "Crow", repository: nil, path: "/tmp/crow", cliTarget: true)
        let launcher = RecordingT3Launcher()
        let store = CrowStore(
            storage: root.appendingPathComponent("workspace.json"),
            lockProvider: UnlockedProvider(),
            t3Projects: [project],
            manualT3Launcher: launcher
        )
        await store.waitForFileOperations()
        store.importFiles([note])
        await store.waitForFileOperations()
        let card = try XCTUnwrap(store.cards.first)
        let revision = try XCTUnwrap(card.snapshot?.revision)

        let result = store.startManualT3(
            cardID: card.id, expected: revision, itemID: nil,
            payload: .text, link: nil, project: project
        )
        let started = try result.get()
        let run = started.run
        XCTAssertTrue(started.persisted)
        XCTAssertTrue(run.isManual)
        XCTAssertEqual(run.threadID, "thread-1")
        XCTAssertEqual(run.cardKey, "workspace:\(card.id.uuidString)")
        XCTAssertEqual(launcher.handoffs.count, 1)
        XCTAssertEqual(launcher.handoffs[0].project, "crow")
        XCTAssertTrue(launcher.handoffs[0].prompt.contains("# Fixture"), launcher.handoffs[0].prompt)
        XCTAssertTrue(store.hasActiveAutomation(cardID: card.id))
        XCTAssertEqual(store.activeManualT3Runs(cardID: card.id).map(\.threadID), ["thread-1"])

        // Relaunch restores the active manual run and its movement guard.
        let restored = CrowStore(
            storage: root.appendingPathComponent("workspace.json"),
            lockProvider: UnlockedProvider(),
            t3Projects: [project],
            manualT3Launcher: launcher
        )
        await restored.waitForFileOperations()
        XCTAssertTrue(restored.hasActiveAutomation(cardID: card.id))
        XCTAssertEqual(restored.activeManualT3Runs(cardID: card.id).map(\.threadID), ["thread-1"])

        XCTAssertFalse(store.moveWorkspaceCard(card.id, to: .work))
        XCTAssertTrue(try XCTUnwrap(store.error).contains("T3"), store.error ?? "nil")
        XCTAssertEqual(store.status(card), .backlog)

        let duplicate = store.startManualT3(
            cardID: card.id, expected: revision, itemID: nil,
            payload: .text, link: nil, project: project
        )
        XCTAssertNil(try? duplicate.get())
        XCTAssertEqual(launcher.handoffs.count, 1)
        XCTAssertEqual(store.error, ManualT3StartError.duplicate.localizedDescription)

        XCTAssertTrue(store.completeManualT3(cardID: card.id))
        XCTAssertFalse(store.hasActiveAutomation(cardID: card.id))
        XCTAssertTrue(store.moveWorkspaceCard(card.id, to: .work))
        XCTAssertEqual(try Data(contentsOf: note), bytes)
    }

    @MainActor
    func testManualStartUsesTheSupportedCLIProcessAndProviderDefaults() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let note = root.appendingPathComponent("fixture.md")
        try Data("# Fixture\n\nCLI process body.\n".utf8).write(to: note)
        let log = root.appendingPathComponent("calls.log")
        let cli = root.appendingPathComponent("t3")
        try Data("""
        #!/bin/sh
        printf 'ARGS: %s\\n' "$*" >> "\(log.path)"
        cat >> "\(log.path)"
        printf '\\n{"threadId":"thread-process","projectId":"project-process","runId":"run-process"}\\n'
        """.utf8).write(to: cli)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: cli.path)
        let project = T3Project(
            id: "native", title: "Native", repository: nil,
            path: root.appendingPathComponent("project").path,
            provider: "codex", model: "native-model", cliTarget: true
        )
        let store = CrowStore(
            storage: root.appendingPathComponent("workspace.json"),
            lockProvider: UnlockedProvider(),
            t3Projects: [project],
            manualT3Launcher: CrowT3Launcher(projects: [project], executable: cli)
        )
        await store.waitForFileOperations()
        store.importFiles([note])
        await store.waitForFileOperations()
        let card = try XCTUnwrap(store.cards.first)
        let revision = try XCTUnwrap(card.snapshot?.revision)

        let run = try store.startManualT3(
            cardID: card.id, expected: revision, itemID: nil,
            payload: .text, link: nil, project: project
        ).get().run
        XCTAssertEqual(run.threadID, "thread-process")
        XCTAssertEqual(run.runID, "run-process")
        XCTAssertEqual(run.threadStatus, nil)
        XCTAssertEqual(run.manualT3StatusText, "T3 in progress · status unknown")
        let calls = try String(contentsOf: log, encoding: .utf8)
        XCTAssertTrue(calls.contains("thread start --json --title"), calls)
        XCTAssertTrue(calls.contains("--provider codex --model native-model"), calls)
        XCTAssertTrue(calls.contains("CLI process body."), calls)
    }

    @MainActor
    func testManualStartRejectsStaleRevisionWithoutLaunchingOrWriting() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let note = root.appendingPathComponent("fixture.md")
        try Data("# Original\n".utf8).write(to: note)
        let project = T3Project(id: "crow", title: "Crow", repository: nil, path: "/tmp/crow", cliTarget: true)
        let launcher = RecordingT3Launcher()
        let store = CrowStore(
            storage: root.appendingPathComponent("workspace.json"),
            lockProvider: UnlockedProvider(),
            t3Projects: [project],
            manualT3Launcher: launcher
        )
        await store.waitForFileOperations()
        store.importFiles([note])
        await store.waitForFileOperations()
        let card = try XCTUnwrap(store.cards.first)
        let revision = try XCTUnwrap(card.snapshot?.revision)
        try Data("# External\n".utf8).write(to: note)

        let result = store.startManualT3(
            cardID: card.id, expected: revision, itemID: nil,
            payload: .text, link: nil, project: project
        )
        XCTAssertNil(try? result.get())
        XCTAssertEqual(launcher.handoffs.count, 0)
        XCTAssertTrue(store.workspace.automationRuns.isEmpty)
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), "# External\n")
    }

    @MainActor
    func testFailedLaunchDoesNotCreateAnIndicator() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let note = root.appendingPathComponent("fixture.md")
        try Data("# Fixture\n".utf8).write(to: note)
        let project = T3Project(id: "crow", title: "Crow", repository: nil, path: "/tmp/crow", cliTarget: true)
        let launcher = RecordingT3Launcher()
        launcher.result = .failed("T3 CLI could not start: missing")
        let store = CrowStore(
            storage: root.appendingPathComponent("workspace.json"),
            lockProvider: UnlockedProvider(),
            t3Projects: [project],
            manualT3Launcher: launcher
        )
        await store.waitForFileOperations()
        store.importFiles([note])
        await store.waitForFileOperations()
        let card = try XCTUnwrap(store.cards.first)
        let revision = try XCTUnwrap(card.snapshot?.revision)

        let result = store.startManualT3(
            cardID: card.id, expected: revision, itemID: nil,
            payload: .text, link: nil, project: project
        )
        XCTAssertNil(try? result.get())
        XCTAssertFalse(store.hasActiveAutomation(cardID: card.id))
        XCTAssertTrue(store.workspace.automationRuns.isEmpty)
        XCTAssertTrue(try XCTUnwrap(store.error).contains("T3"), store.error ?? "nil")
    }

    @MainActor
    func testPreparingADraftDoesNotStartTracking() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let note = root.appendingPathComponent("fixture.md")
        try Data("# Fixture\n".utf8).write(to: note)
        let project = T3Project(id: "crow", title: "Crow", repository: "owner/name", path: "/tmp/crow", cliTarget: true)
        let store = CrowStore(
            storage: root.appendingPathComponent("workspace.json"),
            lockProvider: UnlockedProvider(),
            t3Projects: [project]
        )
        await store.waitForFileOperations()
        store.importFiles([note])
        await store.waitForFileOperations()
        let card = try XCTUnwrap(store.cards.first)
        let revision = try XCTUnwrap(card.snapshot?.revision)

        _ = try store.prepareT3Draft(
            cardID: card.id, expected: revision, itemID: nil,
            payload: .text, link: nil, project: project
        )
        XCTAssertTrue(store.workspace.automationRuns.isEmpty)
        XCTAssertFalse(store.hasActiveAutomation(cardID: card.id))
    }

    @MainActor
    func testBoardManualTrackingKeepsDuplicateHeadingsSeparateAndDetachesAfterExternalEdit() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let boardURL = root.appendingPathComponent("board.md")
        let boardText = """
        ## Todo
        - [ ] Task A
        - [ ] Task B
        ## Todo
        - [ ] Task C
        """
        try Data(boardText.utf8).write(to: boardURL)
        let project = T3Project(id: "crow", title: "Crow", repository: nil, path: "/tmp/crow", cliTarget: true)
        let launcher = RecordingT3Launcher()
        let store = CrowStore(
            storage: root.appendingPathComponent("workspace.json"),
            lockProvider: UnlockedProvider(),
            t3Projects: [project],
            manualT3Launcher: launcher
        )
        await store.waitForFileOperations()
        store.importFiles([boardURL])
        await store.waitForFileOperations()
        let board = try XCTUnwrap(store.cards.first)
        let revision = try XCTUnwrap(board.snapshot?.revision)
        let parsed = KanbanBoard(markdown: try XCTUnwrap(board.snapshot?.text))
        let taskA = try XCTUnwrap(parsed.columns.flatMap(\.cards).first { $0.text == "Task A" })
        let taskB = try XCTUnwrap(parsed.columns.flatMap(\.cards).first { $0.text == "Task B" })

        let run = try store.startManualT3(
            cardID: board.id, expected: revision, itemID: taskA.id,
            payload: .text, link: nil, project: project
        ).get().run
        XCTAssertEqual(run.cardKey, "board:\(boardURL.resolvingSymlinksInPath().standardizedFileURL.path)#\(taskA.id)")
        XCTAssertEqual(run.cardTitle, "Task A")
        XCTAssertEqual(run.cardRevision, revision.base64EncodedString())
        XCTAssertEqual(store.activeManualT3Runs(cardID: board.id, itemID: taskA.id).map(\.threadID), ["thread-1"])
        XCTAssertTrue(store.activeManualT3Runs(cardID: board.id, itemID: taskB.id).isEmpty)
        XCTAssertFalse(store.moveKanbanItem(boardID: board.id, itemID: taskA.id, destinationID: parsed.columns[0].id, expected: revision, vertical: 1))

        // An external insertion shifts line-based task identities. The old id
        // now points at a different task and must not inherit the indicator.
        try Data(("## Extra\n- [ ] Task X\n\n" + boardText).utf8).write(to: boardURL, options: .atomic)
        store.refresh()
        await store.waitForFileOperations()
        XCTAssertTrue(store.activeManualT3Runs(cardID: board.id, itemID: taskA.id).isEmpty)
        XCTAssertFalse(store.hasActiveAutomation(cardID: board.id, itemID: taskA.id))
        XCTAssertTrue(store.workspace.automationRuns.contains { $0.threadID == "thread-1" && $0.isActive })
    }

    @MainActor
    func testDetachedBoardRunWithIdenticalTaskTextIsNeverMisattributedAndCanBeCleared() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let boardURL = root.appendingPathComponent("board.md")
        let boardText = """
        ## Todo
        - [ ] Task A
        - [ ] Task A
        ## Done
        """
        try Data(boardText.utf8).write(to: boardURL)
        let project = T3Project(id: "crow", title: "Crow", repository: nil, path: "/tmp/crow", cliTarget: true)
        let launcher = RecordingT3Launcher()
        let store = CrowStore(
            storage: root.appendingPathComponent("workspace.json"),
            lockProvider: UnlockedProvider(),
            t3Projects: [project],
            manualT3Launcher: launcher
        )
        await store.waitForFileOperations()
        store.importFiles([boardURL])
        await store.waitForFileOperations()
        let board = try XCTUnwrap(store.cards.first)
        let revision = try XCTUnwrap(board.snapshot?.revision)
        let tasks = KanbanBoard(markdown: try XCTUnwrap(board.snapshot?.text)).columns.flatMap(\.cards)
        XCTAssertEqual(tasks.map(\.text), ["Task A", "Task A"])
        let second = try XCTUnwrap(tasks.last)

        _ = try store.startManualT3(
            cardID: board.id, expected: revision, itemID: second.id,
            payload: .text, link: nil, project: project
        ).get()
        XCTAssertEqual(store.activeManualT3Runs(cardID: board.id, itemID: second.id).map(\.threadID), ["thread-1"])

        // An external insertion moves an identical "Task A" onto the recorded
        // line. The title still matches, so only the captured revision can tell
        // that this is a different task.
        try Data(("## Extra\n" + boardText).utf8).write(to: boardURL, options: .atomic)
        store.refresh()
        await store.waitForFileOperations()
        XCTAssertTrue(store.activeManualT3Runs(cardID: board.id, itemID: second.id).isEmpty)
        XCTAssertFalse(store.hasActiveAutomation(cardID: board.id, itemID: second.id))
        XCTAssertTrue(store.workspace.automationRuns.contains { $0.threadID == "thread-1" && $0.isActive })
        XCTAssertEqual(store.trackedManualT3Runs(cardID: board.id).map(\.threadID), ["thread-1"])
        XCTAssertEqual(store.detachedManualT3Runs(cardID: board.id).map(\.threadID), ["thread-1"])
        XCTAssertTrue(store.hasActiveManualT3(cardID: board.id))
        XCTAssertTrue(store.workspace.automationRuns.first?.cardRevision == revision.base64EncodedString())

        // A new run on the task that now occupies the old line attaches only to
        // that task; the detached run never moves onto it.
        launcher.result = .startedRun(T3CLIThreadStart(threadID: "thread-2", projectID: "p2", runID: "r2"))
        let refreshed = try XCTUnwrap(store.card(id: board.id)?.snapshot?.revision)
        _ = try store.startManualT3(
            cardID: board.id, expected: refreshed, itemID: second.id,
            payload: .text, link: nil, project: project
        ).get()
        XCTAssertEqual(store.activeManualT3Runs(cardID: board.id, itemID: second.id).map(\.threadID), ["thread-2"])
        XCTAssertEqual(Set(store.trackedManualT3Runs(cardID: board.id).map(\.threadID)), ["thread-1", "thread-2"])
        XCTAssertEqual(store.detachedManualT3Runs(cardID: board.id).map(\.threadID), ["thread-1"])

        XCTAssertTrue(store.completeManualT3(cardID: board.id))
        XCTAssertTrue(store.trackedManualT3Runs(cardID: board.id).isEmpty)
        XCTAssertTrue(store.detachedManualT3Runs(cardID: board.id).isEmpty)
        XCTAssertTrue(store.workspace.automationRuns.allSatisfy { $0.isManual == true ? $0.state == .complete : true })
        XCTAssertTrue(store.workspace.automationRuns.contains { $0.threadID == "thread-1" && $0.state == .complete })
        XCTAssertTrue(store.workspace.automationRuns.contains { $0.threadID == "thread-2" && $0.state == .complete })
    }

    @MainActor
    func testLinkedNoteTaskUsesNotePayloadButTracksTheOriginatingBoardTask() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let note = root.appendingPathComponent("Note.md")
        try Data("# Note\n\nNote body text.\n".utf8).write(to: note)
        let boardURL = root.appendingPathComponent("board.md")
        try Data("## Todo\n- [ ] [[Note]]\n## Done\n".utf8).write(to: boardURL)
        let project = T3Project(id: "crow", title: "Crow", repository: nil, path: "/tmp/crow", cliTarget: true)
        let launcher = RecordingT3Launcher()
        let store = CrowStore(
            storage: root.appendingPathComponent("workspace.json"),
            lockProvider: UnlockedProvider(),
            t3Projects: [project],
            manualT3Launcher: launcher
        )
        await store.waitForFileOperations()
        store.importFiles([note, boardURL])
        await store.waitForFileOperations()
        let board = try XCTUnwrap(store.cards.first { $0.url.lastPathComponent == "board.md" })
        let noteCard = try XCTUnwrap(store.cards.first { $0.url.lastPathComponent == "Note.md" })
        let revision = try XCTUnwrap(board.snapshot?.revision)
        let parsed = KanbanBoard(markdown: try XCTUnwrap(board.snapshot?.text))
        let task = try XCTUnwrap(parsed.columns.flatMap(\.cards).first { $0.text == "[[Note]]" })

        let targets = try XCTUnwrap(store.t3HandoffTargets(cardID: board.id, itemID: task.id))
        XCTAssertEqual(targets.payload.cardID, noteCard.id)
        XCTAssertNil(targets.payload.itemID)
        XCTAssertEqual(targets.trackingCardID, board.id)
        XCTAssertEqual(targets.trackingItemID, task.id)
        XCTAssertEqual(targets.trackingRevision, revision)

        let started = try store.startManualT3(
            cardID: targets.payload.cardID, expected: targets.payload.revision, itemID: targets.payload.itemID,
            trackingCardID: targets.trackingCardID, trackingItemID: targets.trackingItemID,
            trackingRevision: targets.trackingRevision,
            payload: .text, link: nil, project: project
        ).get()
        XCTAssertTrue(started.persisted)
        XCTAssertEqual(started.run.cardKey, "board:\(boardURL.resolvingSymlinksInPath().standardizedFileURL.path)#\(task.id)")
        XCTAssertEqual(started.run.cardTitle, "[[Note]]")
        XCTAssertTrue(try XCTUnwrap(launcher.handoffs.first).prompt.contains("Note body text."), launcher.handoffs.first?.prompt ?? "nil")

        XCTAssertEqual(store.activeManualT3Runs(cardID: board.id, itemID: task.id).map(\.threadID), ["thread-1"])
        XCTAssertTrue(store.activeManualT3Runs(cardID: noteCard.id).isEmpty)
        XCTAssertTrue(store.hasActiveAutomation(cardID: board.id, itemID: task.id))
        XCTAssertFalse(store.hasActiveAutomation(cardID: noteCard.id))
        XCTAssertFalse(store.moveKanbanItem(
            boardID: board.id, itemID: task.id, destinationID: parsed.columns[1].id,
            expected: revision, vertical: 0
        ))

        let duplicate = store.startManualT3(
            cardID: targets.payload.cardID, expected: targets.payload.revision, itemID: targets.payload.itemID,
            trackingCardID: targets.trackingCardID, trackingItemID: targets.trackingItemID,
            trackingRevision: targets.trackingRevision,
            payload: .text, link: nil, project: project
        )
        XCTAssertNil(try? duplicate.get())
        XCTAssertEqual(launcher.handoffs.count, 1)
        XCTAssertEqual(store.error, ManualT3StartError.duplicate.localizedDescription)

        XCTAssertTrue(store.completeManualT3(cardID: board.id, itemID: task.id))
        XCTAssertFalse(store.hasActiveAutomation(cardID: board.id, itemID: task.id))
        // With the guard cleared the same move is allowed, proving the run (not
        // a stale revision or lock) blocked it above.
        XCTAssertTrue(store.moveKanbanItem(
            boardID: board.id, itemID: task.id, destinationID: parsed.columns[1].id,
            expected: revision, vertical: 0
        ))
        XCTAssertEqual(try Data(contentsOf: note), Data("# Note\n\nNote body text.\n".utf8))
    }

    @MainActor
    func testLaunchConfirmedButUnsavedTrackingIsReportedAsSessionOnly() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let note = root.appendingPathComponent("fixture.md")
        try Data("# Fixture\n".utf8).write(to: note)
        let storage = root.appendingPathComponent("workspace.json")
        let project = T3Project(id: "crow", title: "Crow", repository: nil, path: "/tmp/crow", cliTarget: true)
        let launcher = RecordingT3Launcher()
        let store = CrowStore(
            storage: storage,
            lockProvider: UnlockedProvider(),
            t3Projects: [project],
            manualT3Launcher: launcher
        )
        await store.waitForFileOperations()
        store.importFiles([note])
        await store.waitForFileOperations()
        let card = try XCTUnwrap(store.cards.first)
        let revision = try XCTUnwrap(card.snapshot?.revision)

        // Force the workspace write to fail after the launch is confirmed.
        try FileManager.default.removeItem(at: storage)
        try FileManager.default.createDirectory(at: storage, withIntermediateDirectories: true)

        let run = try store.startManualT3(
            cardID: card.id, expected: revision, itemID: nil,
            payload: .text, link: nil, project: project
        ).get().run
        XCTAssertEqual(run.threadID, "thread-1")
        XCTAssertTrue(store.hasActiveAutomation(cardID: card.id))
        XCTAssertEqual(store.activeManualT3Runs(cardID: card.id).map(\.threadID), ["thread-1"])
        let failure = try XCTUnwrap(store.error)
        XCTAssertTrue(failure.contains("could not save the tracking record"), failure)
        XCTAssertTrue(failure.contains("session"), failure)
        XCTAssertNotNil(launcher.handoffs.first)
    }
}
