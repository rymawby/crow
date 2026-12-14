import Foundation

/// Manual T3 Code handoff choices. Starting is an explicit user action; the
/// draft path remains a separate, clearly labelled choice.
public enum T3HandoffMode: String, CaseIterable, Identifiable, Sendable {
    case startAndTrack
    case prepareDraft

    public var id: String { rawValue }
    public var key: String {
        switch self {
        case .startAndTrack: return "s"
        case .prepareDraft: return "d"
        }
    }
    public var label: String {
        switch self {
        case .startAndTrack: return "Start and track"
        case .prepareDraft: return "Prepare draft"
        }
    }
    public var detail: String {
        switch self {
        case .startAndTrack: return "Runs now with the T3 Code CLI and tracks it here"
        case .prepareDraft: return "Opens an unsent draft to review before sending"
        }
    }
}

/// Manual executions reuse the automation lifecycle for persistence, movement
/// guarding and T3 settlement polling, but are identified separately from
/// configured rules.
public enum ManualT3 {
    public static let ruleID = "manual.t3"
    public static let ruleName = "T3 Code"

    /// The automation key for one task in one board file. Item identities are
    /// line-based, so a key alone is not a durable task identity; callers pair
    /// it with the captured title and board revision.
    public static func boardKey(path: String, itemID: Int) -> String {
        "board:\(path)#\(itemID)"
    }

    /// Splits a board key at its final `#`, so a file name may itself contain
    /// `#` (including a trailing `#<digits>`) without shadowing another board.
    public static func boardLocation(of key: String) -> (path: String, itemID: Int)? {
        guard key.hasPrefix("board:") else { return nil }
        guard let hash = key.lastIndex(of: "#"), let itemID = Int(key[key.index(after: hash)...]) else { return nil }
        let path = String(key[key.startIndex..<hash].dropFirst("board:".count))
        guard !path.isEmpty else { return nil }
        return (path, itemID)
    }
}

/// A confirmed manual launch. `persisted` reports whether the tracking record
/// reached workspace JSON; a false value means the run is tracked only for the
/// current session and must not be described as durable.
public struct ManualT3Start: Equatable {
    public let run: AutomationRun
    public let persisted: Bool
    public init(run: AutomationRun, persisted: Bool) {
        self.run = run
        self.persisted = persisted
    }
}

public enum ManualT3StartError: Error, LocalizedError, Equatable {
    case duplicate
    case stale
    case invalidProject(String)
    case launch(String)

    public var errorDescription: String? {
        switch self {
        case .duplicate:
            return "A T3 Code run is already active for this card. Wait for it to settle or mark it complete before starting another."
        case .stale:
            return "The card changed or is unavailable. Reopen the command menu."
        case .invalidProject(let reason):
            return reason
        case .launch(let reason):
            return reason
        }
    }
}

/// Explains why a handoff mode cannot run yet, naming the configuration file
/// and environment override instead of hiding the choice.
public enum T3HandoffAvailability {
    public static func modeChoices(cliAvailable: Bool, projects: [T3Project], catalogPath: String) -> [LeaderChoice] {
        [
            LeaderChoice(
                id: T3HandoffMode.startAndTrack.id,
                key: T3HandoffMode.startAndTrack.key,
                label: T3HandoffMode.startAndTrack.label,
                detail: T3HandoffMode.startAndTrack.detail,
                unavailableReason: startReason(cliAvailable: cliAvailable, projects: projects, catalogPath: catalogPath)
            ),
            LeaderChoice(
                id: T3HandoffMode.prepareDraft.id,
                key: T3HandoffMode.prepareDraft.key,
                label: T3HandoffMode.prepareDraft.label,
                detail: T3HandoffMode.prepareDraft.detail,
                unavailableReason: draftReason(projects: projects, catalogPath: catalogPath)
            )
        ]
    }

    public static func startReason(cliAvailable: Bool, projects: [T3Project], catalogPath: String) -> String? {
        guard cliAvailable else { return T3CLI.installationGuidance }
        guard projects.contains(where: \.canStartWithCLI) else {
            return "No configured T3 Code project can be started from the command line. \(T3ProjectCatalog.configurationGuidance(path: catalogPath))"
        }
        return nil
    }

    public static func draftReason(projects: [T3Project], catalogPath: String) -> String? {
        guard projects.contains(where: \.canPrepareDraft) else {
            return "No configured T3 Code project has an owner/name repository for a draft. \(T3ProjectCatalog.configurationGuidance(path: catalogPath))"
        }
        return nil
    }
}

/// Pure settlement bookkeeping shared by the app's poller.
public enum AutomationTracking {
    /// Threads that were requested but produced no snapshot. They stay tracked
    /// and are identified as unknown until a later poll reaches them.
    public static func unknownThreadIDs(requested: [String], snapshots: [T3CLIThreadSnapshot]) -> [String] {
        let reached = Set(snapshots.map(\.threadID))
        return requested.filter { !reached.contains($0) }
    }
}
