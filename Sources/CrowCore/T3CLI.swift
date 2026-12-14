import Foundation

/// The supported T3 Code CLI (`t3 thread start/show`) is the run-start and
/// settlement boundary used by Crow. T3 Code's deep links only open drafts.
public struct T3CLIThreadStart: Equatable, Sendable {
    public var threadID: String
    public var projectID: String?
    public var runID: String?
    public init(threadID: String, projectID: String? = nil, runID: String? = nil) {
        self.threadID = threadID; self.projectID = projectID; self.runID = runID
    }
}

public struct T3CLIThreadSnapshot: Equatable, Sendable {
    public var threadID: String
    public var projectID: String?
    public var title: String?
    public var status: String
    public var link: String?
    public var provider: String?
    public var model: String?
    public var activeRunID: String?
    public var pendingRequestCount: Int
    public var pendingBackgroundTaskCount: Int
    public var settled: Bool
    public init(threadID: String, projectID: String? = nil, title: String? = nil, status: String, link: String? = nil, provider: String? = nil, model: String? = nil, activeRunID: String? = nil, pendingRequestCount: Int = 0, pendingBackgroundTaskCount: Int = 0, settled: Bool = false) {
        self.threadID = threadID; self.projectID = projectID; self.title = title
        self.status = status; self.link = link; self.provider = provider; self.model = model
        self.activeRunID = activeRunID; self.pendingRequestCount = pendingRequestCount
        self.pendingBackgroundTaskCount = pendingBackgroundTaskCount; self.settled = settled
    }

    public var isTerminal: Bool {
        let terminal = ["idle", "completed", "interrupted", "failed", "cancelled", "rolled_back"]
        return activeRunID == nil && pendingRequestCount == 0 && pendingBackgroundTaskCount == 0 && terminal.contains(status)
    }
    public var succeeded: Bool { status == "completed" }
    public var isWaiting: Bool { status == "waiting" || pendingRequestCount > 0 }
}

public enum T3CLIError: Error, LocalizedError, Equatable {
    case executableNotFound
    case launchFailed(String)
    case rejected(String)
    case malformedOutput(String)
    case timedOut

    public var errorDescription: String? {
        switch self {
        case .executableNotFound: return "The supported T3 Code CLI was not found. Install or open T3 Code, or set CROW_T3_CLI_PATH."
        case .launchFailed(let reason): return "T3 CLI could not start: \(reason)"
        case .rejected(let reason): return "T3 rejected the handoff: \(reason)"
        case .malformedOutput(let reason): return "T3 CLI returned unreadable output: \(reason)"
        case .timedOut: return "T3 CLI did not respond in time."
        }
    }
}

public struct T3CLIProcessResult: Equatable, Sendable {
    public var status: Int32
    public var output: Data
    public var error: Data
    public var timedOut: Bool
    public init(status: Int32, output: Data = Data(), error: Data = Data(), timedOut: Bool = false) {
        self.status = status; self.output = output; self.error = error; self.timedOut = timedOut
    }
    public var errorText: String {
        String(data: error, encoding: .utf8)?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    }
}

public protocol T3CLIRunning: AnyObject {
    func run(executable: URL, arguments: [String], stdin: Data?, timeout: TimeInterval) -> T3CLIProcessResult
}

public final class ProcessT3CLIRunner: T3CLIRunning {
    public init() {}
    public func run(executable: URL, arguments: [String], stdin: Data?, timeout: TimeInterval) -> T3CLIProcessResult {
        let process = Process()
        process.executableURL = executable
        process.arguments = arguments
        let input = Pipe(), output = Pipe(), error = Pipe()
        process.standardInput = input
        process.standardOutput = output
        process.standardError = error
        let done = DispatchSemaphore(value: 0)
        process.terminationHandler = { _ in done.signal() }
        do {
            try process.run()
            if let stdin {
                input.fileHandleForWriting.write(stdin)
            }
            try? input.fileHandleForWriting.close()
            if done.wait(timeout: .now() + timeout) == .timedOut {
                process.terminate()
                _ = done.wait(timeout: .now() + 2)
                return T3CLIProcessResult(status: -1, output: output.fileHandleForReading.readDataToEndOfFile(), error: error.fileHandleForReading.readDataToEndOfFile(), timedOut: true)
            }
            return T3CLIProcessResult(status: process.terminationStatus, output: output.fileHandleForReading.readDataToEndOfFile(), error: error.fileHandleForReading.readDataToEndOfFile())
        } catch {
            return T3CLIProcessResult(status: -1, error: Data(error.localizedDescription.utf8))
        }
    }
}

public enum T3CLI {
    /// Shown when start and track is chosen without a usable CLI.
    public static let installationGuidance = "The T3 Code CLI was not found. Install or open T3 Code, or set CROW_T3_CLI_PATH to the t3 executable (default ~/.t3/bin/t3)."

    public static func discoverExecutable(environment: [String: String] = ProcessInfo.processInfo.environment) -> URL? {
        var candidates: [String] = []
        if let explicit = environment["CROW_T3_CLI_PATH"], !explicit.isEmpty { candidates.append(explicit) }
        let home = environment["HOME"] ?? NSHomeDirectory()
        candidates.append((home as NSString).appendingPathComponent(".t3/bin/t3"))
        candidates.append("/opt/homebrew/bin/t3")
        candidates.append("/usr/local/bin/t3")
        return candidates.first { FileManager.default.isExecutableFile(atPath: $0) }.map { URL(fileURLWithPath: $0) }
    }

    public static func startArguments(project: String, message: String, title: String, provider: String?, model: String?) -> [String] {
        var args = ["thread", "start", "--json", "--title", title]
        if let provider, let model, !provider.isEmpty, !model.isEmpty {
            args += ["--provider", provider, "--model", model]
        }
        args += [project, "-"]
        return args
    }

    public static func showArguments(threadID: String) -> [String] {
        ["thread", "show", "--json", "--messages", "0", threadID]
    }

    public static func parseStart(_ data: Data) -> T3CLIThreadStart? {
        guard let object = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              let threadID = object["threadId"] as? String, !threadID.isEmpty else { return nil }
        return T3CLIThreadStart(
            threadID: threadID,
            projectID: object["projectId"] as? String,
            runID: object["runId"] as? String
        )
    }

    public static func parseShow(_ data: Data) -> T3CLIThreadSnapshot? {
        guard let object = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              let thread = object["thread"] as? [String: Any],
              let threadID = thread["threadId"] as? String,
              let status = thread["status"] as? String else { return nil }
        let pendingBackground = (thread["pendingBackgroundTasks"] as? [Any])?.count ?? 0
        return T3CLIThreadSnapshot(
            threadID: threadID,
            projectID: thread["projectId"] as? String,
            title: thread["title"] as? String,
            status: status,
            link: thread["link"] as? String,
            provider: thread["providerInstanceId"] as? String,
            model: thread["model"] as? String,
            activeRunID: thread["activeRunId"] as? String,
            pendingRequestCount: thread["pendingRequestCount"] as? Int ?? 0,
            pendingBackgroundTaskCount: pendingBackground,
            settled: thread["settled"] as? Bool ?? false
        )
    }

    public static func start(executable: URL, project: String, message: String, title: String, provider: String?, model: String?, runner: T3CLIRunning, timeout: TimeInterval = 30) -> Result<T3CLIThreadStart, T3CLIError> {
        let result = runner.run(
            executable: executable,
            arguments: startArguments(project: project, message: message, title: title, provider: provider, model: model),
            stdin: Data(message.utf8),
            timeout: timeout
        )
        if result.timedOut { return .failure(.timedOut) }
        guard result.status == 0 else {
            let reason = result.errorText.isEmpty ? "exit status \(result.status)" : result.errorText
            return .failure(.rejected(reason))
        }
        guard let parsed = parseStart(result.output) else { return .failure(.malformedOutput("missing threadId")) }
        return .success(parsed)
    }

    public static func show(executable: URL, threadID: String, runner: T3CLIRunning, timeout: TimeInterval = 20) -> Result<T3CLIThreadSnapshot, T3CLIError> {
        let result = runner.run(executable: executable, arguments: showArguments(threadID: threadID), stdin: nil, timeout: timeout)
        if result.timedOut { return .failure(.timedOut) }
        guard result.status == 0 else {
            let reason = result.errorText.isEmpty ? "exit status \(result.status)" : result.errorText
            return .failure(.rejected(reason))
        }
        guard let parsed = parseShow(result.output) else { return .failure(.malformedOutput("missing thread state")) }
        return .success(parsed)
    }
}
