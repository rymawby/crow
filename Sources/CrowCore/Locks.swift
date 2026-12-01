import Foundation

public struct FileLock: Codable, Equatable {
    public let path: String
    public let owner: String
    public let updated: String
    public init(path: String, owner: String, updated: String) { self.path = path; self.owner = owner; self.updated = updated }
}

public protocol LockProvider {
    func locks() throws -> [FileLock]
}

public struct UnlockedProvider: LockProvider {
    public init() {}
    public func locks() throws -> [FileLock] { [] }
}

/// Opt-in development provider. This is not a live integration or lease protocol.
public struct FixtureLockProvider: LockProvider {
    public let url: URL
    public init(url: URL) { self.url = url }
    public func locks() throws -> [FileLock] { try JSONDecoder().decode([FileLock].self, from: Data(contentsOf: url)) }
}
