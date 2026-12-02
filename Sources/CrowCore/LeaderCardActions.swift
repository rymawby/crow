import Foundation

/// The editor target resolved from a captured Leader Key card context.
public enum LeaderEditTarget: Equatable {
    case note(UUID)
    case task(boardID: UUID, itemID: Int, text: String, revision: Data)
}

/// Failures that prevent a Leader Key card action from reaching its existing operation.
public enum LeaderActionError: Error, LocalizedError, Equatable {
    case stale
    case unavailable
    case locked(owner: String)
    case lockStateUnavailable(reason: String)

    public var errorDescription: String? {
        switch self {
        case .stale:
            return "The card changed. Reopen the command menu."
        case .unavailable:
            return "The source file is missing or inaccessible."
        case .locked(let owner):
            return "This file is locked by \(owner). Editing is unavailable."
        case .lockStateUnavailable(let reason):
            return "Lock state is unavailable. \(reason)"
        }
    }
}
