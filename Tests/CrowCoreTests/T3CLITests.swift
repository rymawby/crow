import XCTest
@testable import CrowCore
@testable import CrowApp

private final class FakeT3Runner: T3CLIRunning {
    var calls: [(args: [String], stdin: String?)] = []
    var result = T3CLIProcessResult(status: 0, output: Data("{\"threadId\":\"thread-1\",\"projectId\":\"project-1\",\"runId\":\"run-1\"}".utf8))
    func run(executable: URL, arguments: [String], stdin: Data?, timeout: TimeInterval) -> T3CLIProcessResult {
        calls.append((arguments, stdin.flatMap { String(data: $0, encoding: .utf8) }))
        return result
    }
}

final class T3CLITests: XCTestCase {
    func testDiscoversExplicitCLIAndBuildsStartArguments() {
        let explicit = URL(fileURLWithPath: "/bin/sh")
        XCTAssertEqual(T3CLI.discoverExecutable(environment: ["CROW_T3_CLI_PATH": explicit.path, "HOME": "/tmp/none"]), explicit)
        XCTAssertEqual(
            T3CLI.startArguments(project: "/tmp/project", message: "Build", title: "Build", provider: "codex", model: "gpt-6.1-terra"),
            ["thread", "start", "--json", "--title", "Build", "--provider", "codex", "--model", "gpt-6.1-terra", "/tmp/project", "-"]
        )
        XCTAssertEqual(
            T3CLI.startArguments(project: "p", message: "m", title: "t", provider: nil, model: "gpt"),
            ["thread", "start", "--json", "--title", "t", "p", "-"]
        )
        XCTAssertEqual(T3CLI.showArguments(threadID: "t1"), ["thread", "show", "--json", "--messages", "0", "t1"])
    }

    func testParsesStartAndShowJSON() throws {
        let start = try XCTUnwrap(T3CLI.parseStart(Data("{\"threadId\":\"thread-1\",\"projectId\":\"project-1\",\"runId\":\"run-1\"}".utf8)))
        XCTAssertEqual(start, T3CLIThreadStart(threadID: "thread-1", projectID: "project-1", runID: "run-1"))

        let running = try XCTUnwrap(T3CLI.parseShow(Data("""
        {"thread":{"threadId":"thread-1","projectId":"p","title":"Build","status":"running","activeRunId":"run-1","providerInstanceId":"codex","model":"gpt","link":"https://t3/threads/p/t1","pendingRequestCount":0,"pendingBackgroundTasks":[],"settled":false}}
        """.utf8)))
        XCTAssertFalse(running.isTerminal)
        XCTAssertEqual(running.provider, "codex")

        let completed = try XCTUnwrap(T3CLI.parseShow(Data("""
        {"thread":{"threadId":"thread-1","status":"completed","activeRunId":null,"pendingRequestCount":0,"pendingBackgroundTasks":[]}}
        """.utf8)))
        XCTAssertTrue(completed.isTerminal)
        XCTAssertTrue(completed.succeeded)

        let waiting = try XCTUnwrap(T3CLI.parseShow(Data("""
        {"thread":{"threadId":"thread-1","status":"waiting","activeRunId":null,"pendingRequestCount":1,"pendingBackgroundTasks":[]}}
        """.utf8)))
        XCTAssertFalse(waiting.isTerminal)
        XCTAssertTrue(waiting.isWaiting)
    }

    func testLauncherStartsRunWithCatalogPathAndProviderModel() {
        let runner = FakeT3Runner()
        let project = T3Project(id: "crow", title: "Crow", repository: "rymawby/crow", path: "/tmp/crow", provider: "codex", model: "gpt-6.1-terra")
        let launcher = CrowT3Launcher(projects: [project], runner: runner, executable: URL(fileURLWithPath: "/tmp/fake-t3"))
        let handoff = T3Handoff(prompt: "Build the card", project: "Crow", repository: nil, model: nil, ruleID: "build", cardKey: "workspace:1")
        guard case .startedRun(let started) = launcher.launch(handoff) else { return XCTFail("expected started run") }
        XCTAssertEqual(started.threadID, "thread-1")
        XCTAssertEqual(runner.calls.first?.stdin, "Build the card")
        XCTAssertTrue(runner.calls.first?.args.contains("--provider") == true)
        XCTAssertTrue(runner.calls.first?.args.contains("gpt-6.1-terra") == true)
        XCTAssertTrue(runner.calls.first?.args.contains("/tmp/crow") == true)
    }

    func testLauncherDropsModelWithoutProviderAndReportsRejection() {
        let runner = FakeT3Runner()
        let launcher = CrowT3Launcher(projects: [], runner: runner, executable: URL(fileURLWithPath: "/tmp/fake-t3"))
        let handoff = T3Handoff(prompt: "Build", project: "/tmp/direct", repository: nil, model: "unknown-model", ruleID: "build", cardKey: "workspace:1")
        guard case .startedRun = launcher.launch(handoff) else { return XCTFail("direct project path should start") }
        XCTAssertFalse(runner.calls.first?.args.contains("--model") == true)

        runner.result = T3CLIProcessResult(status: 2, error: Data("unknown project".utf8))
        guard case .failed(let message) = launcher.launch(handoff) else { return XCTFail("expected failure") }
        XCTAssertTrue(message.contains("unknown project"))
    }

    func testDispatcherHandlesCLIStartedRun() throws {
        final class Launcher: T3RunLaunching {
            func launch(_ handoff: T3Handoff) -> T3LaunchResult {
                .startedRun(T3CLIThreadStart(threadID: "thread-9", projectID: "project-9", runID: "run-9"))
            }
        }
        let rule = AutomationRule(id: "build", name: "Build", columnID: "workflow:work", event: .added, requiredInputs: ["project"], action: AutomationAction(kind: .t3, projectInput: "project", modelInput: "model", providerInput: "provider"), completion: .t3Tracked)
        let event = AutomationEvent(kind: .added, cardKey: "workspace:1", columnID: "workflow:work", columnName: "Work", title: "Build", frontMatter: ["project": "Crow", "provider": "codex", "model": "gpt"])
        let result = AutomationDispatcher.dispatch(event: event, rules: AutomationRuleSet(rules: [rule]), t3Launcher: Launcher())
        let run = try XCTUnwrap(result.runs.first)
        XCTAssertEqual(run.state, .started)
        XCTAssertEqual(run.threadID, "thread-9")
        XCTAssertEqual(run.project, "project-9")
        XCTAssertEqual(run.runID, "run-9")
        XCTAssertEqual(run.provider, "codex")
    }
}
