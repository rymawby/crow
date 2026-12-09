import XCTest
@testable import CrowCore

private final class RecordingScripts: ScriptExecuting {
    var calls: [String] = []
    var statuses: [String: Int32] = [:]
    var events: [String: AutomationEvent] = [:]
    func run(scriptPath: String, interpreter: String?, eventJSON: Data, workingDirectory: String?) -> ScriptResult {
        calls.append(scriptPath)
        return ScriptResult(status: statuses[scriptPath] ?? 0, error: statuses[scriptPath].map { "failed \($0)" } ?? "")
    }
}

private final class RecordingT3: T3RunLaunching {
    var launches: [T3Handoff] = []
    var result: T3LaunchResult = .started(threadID: "thread-1")
    func launch(_ handoff: T3Handoff) -> T3LaunchResult {
        launches.append(handoff)
        return result
    }
}

final class AutomationTests: XCTestCase {
    private let yaml = """
    version: 1
    rules:
      - id: shell-one
        name: Shell one
        column: workflow:work
        event: added
        order: 0
        match:
          - field: project
            op: present
        action:
          type: script
          script: /scripts/one.sh
        completion: manual
      - id: shell-two
        name: Shell two
        column: workflow:work
        event: added
        order: 1
        action:
          type: script
          script: /scripts/two.sh
        completion: manual
      - id: build
        name: Build
        column: workflow:work
        event: added
        order: 2
        required:
          - project
        action:
          type: t3
          projectInput: project
          modelInput: model
        completion: t3Tracked
    """

    private func event(kind: AutomationEventKind = .added, column: String = "workflow:work", frontMatter: [String: String] = ["project": "Crow", "model": "fast"]) -> AutomationEvent {
        AutomationEvent(kind: kind, cardKey: "card-1", columnID: column, columnName: "Work", title: "Build it", origin: "Alfred", tags: ["spec"], frontMatter: frontMatter)
    }

    func testDecodesVersionedYAMLAndOrdersRules() throws {
        let rules = try AutomationConfiguration.decode(yaml)
        XCTAssertEqual(rules.version, 1)
        XCTAssertEqual(rules.orderedRules().map(\.id), ["shell-one", "shell-two", "build"])
        XCTAssertEqual(rules.rules.last?.completion, .t3Tracked)
        XCTAssertThrowsError(try AutomationConfiguration.decode("version: 2\nrules: []")) { error in
            XCTAssertEqual(error as? AutomationError, .unsupportedVersion(2))
        }
    }

    func testComplexYAMLMappingKeysAreRejectedInsteadOfCrashing() {
        let hostile = "version: 1\n? [a, b]\n: value\nrules: []\n"
        XCTAssertThrowsError(try AutomationConfiguration.decode(hostile)) { error in
            guard case .invalidConfiguration = error as? AutomationError else {
                return XCTFail("Expected an invalid-configuration error, got \(error)")
            }
        }
    }

    func testMatchingUsesPresenceEqualityContainmentAndAND() throws {
        let rule = AutomationRule(id: "r", name: "R", columnID: "workflow:work", event: .added, matches: [
            AutomationMatch(field: "project", op: .equals, value: "crow"),
            AutomationMatch(field: "tags", op: .contains, value: "spec"),
            AutomationMatch(field: "origin", op: .present)
        ], action: AutomationAction(kind: .script, script: "/x"))
        XCTAssertTrue(event().matches(rule))
        XCTAssertFalse(event(frontMatter: ["project": "Other", "model": "fast"]).matches(rule))
        XCTAssertFalse(AutomationEvent(kind: .added, cardKey: "c", columnID: "workflow:work", columnName: "Work", title: "t").matches(rule))
    }

    func testDispatchesInOrderWaitsForScriptsAndContinuesToT3() throws {
        let rules = try AutomationConfiguration.decode(yaml)
        let scripts = RecordingScripts()
        scripts.statuses["/scripts/one.sh"] = 2
        let t3 = RecordingT3()
        let result = AutomationDispatcher.dispatch(event: event(), rules: rules, scriptExecutor: scripts, t3Launcher: t3)
        XCTAssertEqual(scripts.calls, ["/scripts/one.sh", "/scripts/two.sh"])
        XCTAssertEqual(t3.launches.count, 1)
        XCTAssertEqual(result.runs.map(\.ruleID), ["shell-one", "shell-two", "build"])
        XCTAssertEqual(result.runs[0].state, .failed)
        XCTAssertEqual(result.runs[1].state, .started)
        XCTAssertEqual(result.runs[2].state, .started)
        XCTAssertEqual(result.runs[2].threadID, "thread-1")
        XCTAssertEqual(t3.launches.first?.project, "Crow")
        XCTAssertEqual(t3.launches.first?.model, "fast")
    }

    func testDraftOnlyT3LaunchIsReportedAsNotStartedAndNextRuleStillRuns() throws {
        let rules = try AutomationConfiguration.decode(yaml)
        let scripts = RecordingScripts()
        let t3 = RecordingT3()
        t3.result = .draftOpened(url: URL(string: "t3code://new?prompt=x")!, reason: "T3 opened a draft; the run was not started.")
        let result = AutomationDispatcher.dispatch(event: event(), rules: rules, scriptExecutor: scripts, t3Launcher: t3)
        XCTAssertEqual(result.runs.last?.state, .failed)
        XCTAssertEqual(result.runs.last?.threadID, nil)
        XCTAssertTrue(result.runs.last?.message?.contains("not started") == true)
        XCTAssertEqual(scripts.calls.count, 2)
    }

    func testMissingRequiredInputFailsActionWithoutDispatch() throws {
        let rules = try AutomationConfiguration.decode(yaml)
        let scripts = RecordingScripts()
        let t3 = RecordingT3()
        let result = AutomationDispatcher.dispatch(event: event(frontMatter: [:]), rules: rules, scriptExecutor: scripts, t3Launcher: t3)
        let build = try XCTUnwrap(result.runs.first(where: { $0.ruleID == "build" }))
        XCTAssertEqual(build.state, .failed)
        XCTAssertTrue(build.message?.contains("project") == true)
        XCTAssertTrue(t3.launches.isEmpty)
    }

    func testExternalRuleAndScriptChangesPauseUntilAcknowledgedAndSkippedEventsDoNotReplay() throws {
        let rules = try AutomationConfiguration.decode(yaml)
        let changedRules = yaml.replacingOccurrences(of: "Shell one", with: "Shell one edited")
        let ruleChanges = AutomationExternalChanges.detect(
            acknowledgedRulesText: yaml,
            acknowledgedRulesRevision: AutomationConfiguration.revision(yaml),
            diskRulesText: changedRules,
            acknowledgedScripts: ["/scripts/one.sh": "old"],
            diskScripts: ["/scripts/one.sh": "new"],
            acknowledgedRuleSet: rules
        )
        XCTAssertEqual(ruleChanges.count, 2)
        XCTAssertTrue(ruleChanges.contains { $0.kind == .rules && $0.isValid })
        let scriptChange = try XCTUnwrap(ruleChanges.first { $0.kind == .script("/scripts/one.sh") })
        XCTAssertEqual(scriptChange.affectedRuleIDs, ["shell-one"])

        let scripts = RecordingScripts()
        let t3 = RecordingT3()
        let skipped = AutomationDispatcher.dispatch(event: event(), rules: rules, pendingChanges: ruleChanges, scriptExecutor: scripts, t3Launcher: t3)
        XCTAssertEqual(skipped.runs.first?.state, .skipped)
        XCTAssertTrue(skipped.runs.first?.message?.contains("Skipped") == true)
        XCTAssertTrue(scripts.calls.isEmpty)

        let resumed = AutomationDispatcher.dispatch(event: event(), rules: rules, scriptExecutor: scripts, t3Launcher: t3)
        XCTAssertEqual(scripts.calls, ["/scripts/one.sh", "/scripts/two.sh"])
        XCTAssertEqual(resumed.runs.count, 3)
    }

    func testInvalidExternalRulesAreNotExecutable() throws {
        let rules = try AutomationConfiguration.decode(yaml)
        let changes = AutomationExternalChanges.detect(
            acknowledgedRulesText: yaml,
            acknowledgedRulesRevision: AutomationConfiguration.revision(yaml),
            diskRulesText: "version: 1\nrules: [",
            acknowledgedScripts: [:], diskScripts: [:], acknowledgedRuleSet: rules
        )
        XCTAssertEqual(changes.count, 1)
        XCTAssertFalse(changes[0].isValid)
        XCTAssertEqual(changes[0].affectedRuleIDs, ["shell-one", "shell-two", "build"])
    }

    func testActiveRuleSuppressesDuplicateAndCompletedTaskAllowsImmediateRerun() throws {
        let rules = try AutomationConfiguration.decode(yaml)
        let t3 = RecordingT3()
        let first = AutomationDispatcher.dispatch(event: event(), rules: rules, scriptExecutor: RecordingScripts(), t3Launcher: t3)
        let active = try XCTUnwrap(first.runs.first(where: { $0.ruleID == "build" }))
        var workspace = Workspace(); workspace.appendAutomationRuns(first.runs)
        XCTAssertTrue(workspace.hasActiveAutomation(cardKey: "card-1"))

        let duplicate = AutomationDispatcher.dispatch(event: event(), rules: rules, activeRuns: workspace.automationRuns, scriptExecutor: RecordingScripts(), t3Launcher: t3, ruleIDs: ["build"])
        XCTAssertTrue(duplicate.runs.isEmpty)
        XCTAssertEqual(t3.launches.count, 1)

        workspace.completeAutomationRun(active.id)
        for run in workspace.automationRuns where run.isActive { workspace.completeAutomationRun(run.id) }
        XCTAssertFalse(workspace.hasActiveAutomation(cardKey: "card-1"))
        let rerun = AutomationDispatcher.dispatch(event: event(), rules: rules, activeRuns: workspace.automationRuns, scriptExecutor: RecordingScripts(), t3Launcher: t3, ruleIDs: ["build"])
        XCTAssertEqual(rerun.runs.count, 1)
        XCTAssertEqual(rerun.runs.first?.state, .started)
        XCTAssertEqual(t3.launches.count, 2)
    }

    func testTrackedThreadSettlementClearsMovementRestriction() {
        var workspace = Workspace()
        workspace.appendAutomationRuns([AutomationRun(ruleID: "build", ruleName: "Build", cardKey: "card-1", columnID: "workflow:work", event: .added, state: .started, threadID: "t1", completion: .t3Tracked)])
        workspace.settleTrackedAutomation(threadID: "t1", status: "completed", link: "https://t3/threads/p/t1")
        XCTAssertFalse(workspace.hasActiveAutomation(cardKey: "card-1"))
        XCTAssertEqual(workspace.automationRuns.first?.threadStatus, "completed")
        XCTAssertEqual(workspace.automationRuns.first?.threadLink, "https://t3/threads/p/t1")
    }

    func testNonMatchingAndDisabledRulesDispatchNothing() throws {
        let rules = try AutomationConfiguration.decode(yaml)
        let scripts = RecordingScripts()
        let result = AutomationDispatcher.dispatch(event: event(kind: .edited), rules: rules, scriptExecutor: scripts)
        XCTAssertTrue(result.runs.isEmpty)
        XCTAssertTrue(scripts.calls.isEmpty)
        let otherColumn = AutomationDispatcher.dispatch(event: event(column: "workflow:backlog"), rules: rules, scriptExecutor: scripts)
        XCTAssertTrue(otherColumn.runs.isEmpty)
    }
}
