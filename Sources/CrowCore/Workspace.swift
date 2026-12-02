import Foundation

public struct Membership: Codable, Identifiable, Sendable {
    public var id: UUID
    public var bookmark: Data
    public var path: String
    public var override: Workflow?
    public var largeFileApproved: Bool
    public init(id: UUID = UUID(), bookmark: Data, path: String, override: Workflow? = nil, largeFileApproved: Bool = false) {
        self.id = id; self.bookmark = bookmark; self.path = path; self.override = override; self.largeFileApproved = largeFileApproved
    }
    private enum CodingKeys: String, CodingKey { case id, bookmark, path, override, largeFileApproved }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(UUID.self, forKey: .id); bookmark = try c.decode(Data.self, forKey: .bookmark)
        path = try c.decode(String.self, forKey: .path); override = try c.decodeIfPresent(Workflow.self, forKey: .override)
        largeFileApproved = try c.decodeIfPresent(Bool.self, forKey: .largeFileApproved) ?? false
    }
}
public struct SavedFilter: Codable, Identifiable, Sendable {
    public var id = UUID()
    public var name: String
    public var text: String
    public var projects: [String] = []
    public var sources: [String] = []
    public var tags: [String] = []
    public var statuses: [Workflow] = []
    public var requireAllTags: Bool = false
    public var locked: Bool? = nil
    public var available: Bool? = nil
    public var parentView: String = "All work"
    public init(name: String, text: String) { self.name = name; self.text = text }
    private enum CodingKeys: String, CodingKey { case id, name, text, projects, sources, tags, statuses, requireAllTags, locked, available, parentView }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(UUID.self, forKey: .id); name = try c.decode(String.self, forKey: .name)
        text = try c.decodeIfPresent(String.self, forKey: .text) ?? ""
        projects = try c.decodeIfPresent([String].self, forKey: .projects) ?? []
        sources = try c.decodeIfPresent([String].self, forKey: .sources) ?? []
        tags = try c.decodeIfPresent([String].self, forKey: .tags) ?? []
        statuses = try c.decodeIfPresent([Workflow].self, forKey: .statuses) ?? []
        requireAllTags = try c.decodeIfPresent(Bool.self, forKey: .requireAllTags) ?? false
        locked = try c.decodeIfPresent(Bool.self, forKey: .locked)
        available = try c.decodeIfPresent(Bool.self, forKey: .available)
        parentView = try c.decodeIfPresent(String.self, forKey: .parentView) ?? "All work"
    }
    public func matches(projection: Projection?, filename: String, status: Workflow, isLocked: Bool, isAvailable: Bool) -> Bool {
        func contains(_ values: [String], _ value: String) -> Bool { values.isEmpty || values.contains { $0.caseInsensitiveCompare(value) == .orderedSame } }
        let content = "\(projection?.title ?? filename) \(projection?.preview ?? "")"
        guard text.isEmpty || content.localizedCaseInsensitiveContains(text),
              contains(projects, projection?.project ?? "No project"),
              contains(sources, projection?.source ?? "markdown"),
              statuses.isEmpty || statuses.contains(status),
              locked == nil || locked == isLocked,
              available == nil || available == isAvailable else { return false }
        let actual = Set((projection?.tags ?? []).map { $0.lowercased() })
        let requested = tags.map { $0.trimmingCharacters(in: CharacterSet(charactersIn: "# ")).lowercased() }
        return requested.isEmpty || (requireAllTags ? requested.allSatisfy(actual.contains) : requested.contains(where: actual.contains))
    }
}
public struct VaultSource: Codable, Identifiable, Sendable {
    public var id: UUID
    public var bookmark: Data
    public var path: String
    public init(id: UUID = UUID(), bookmark: Data, path: String) { self.id = id; self.bookmark = bookmark; self.path = path }
}
public struct OpenBoardRef: Codable, Identifiable, Equatable, Sendable {
    public var id: String { path }
    public var path: String
    public var cardID: UUID?
    public var title: String
    public init(path: String, cardID: UUID? = nil, title: String) {
        self.path = path; self.cardID = cardID; self.title = title
    }
    private enum CodingKeys: String, CodingKey { case path, cardID, title }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        path = try c.decode(String.self, forKey: .path)
        cardID = try c.decodeIfPresent(UUID.self, forKey: .cardID)
        title = try c.decodeIfPresent(String.self, forKey: .title) ?? URL(fileURLWithPath: path).deletingPathExtension().lastPathComponent
    }
}
public struct Workspace: Codable, Sendable {
    public var files: [Membership] = []
    public var filters: [SavedFilter] = []
    public var activeView: String = "All work"
    public var defaultBoardID: UUID?
    public var vaults: [VaultSource] = []
    public var vaultBookmark: Data?
    public var vaultPath: String?
    public var openBoards: [OpenBoardRef] = []
    public var currentBoardPath: String?
    public var openBoardsInitialized = false
    public init() {}
    private enum CodingKeys: String, CodingKey { case files, filters, activeView, defaultBoardID, vaultBookmark, vaultPath, vaults, openBoards, currentBoardPath, openBoardsInitialized }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        files = try c.decodeIfPresent([Membership].self, forKey: .files) ?? []
        filters = try c.decodeIfPresent([SavedFilter].self, forKey: .filters) ?? []
        activeView = try c.decodeIfPresent(String.self, forKey: .activeView) ?? "All work"
        defaultBoardID = try c.decodeIfPresent(UUID.self, forKey: .defaultBoardID)
        vaultBookmark = try c.decodeIfPresent(Data.self, forKey: .vaultBookmark)
        vaultPath = try c.decodeIfPresent(String.self, forKey: .vaultPath)
        vaults = try c.decodeIfPresent([VaultSource].self, forKey: .vaults) ?? []
        if vaults.isEmpty, let bookmark = vaultBookmark, let path = vaultPath { vaults = [VaultSource(bookmark: bookmark, path: path)] }
        vaultBookmark = nil; vaultPath = nil
        openBoards = try c.decodeIfPresent([OpenBoardRef].self, forKey: .openBoards) ?? []
        currentBoardPath = try c.decodeIfPresent(String.self, forKey: .currentBoardPath)
        openBoardsInitialized = try c.decodeIfPresent(Bool.self, forKey: .openBoardsInitialized) ?? false
        guard Set(files.map(\.id)).count == files.count, Set(filters.map(\.id)).count == filters.count else {
            throw DecodingError.dataCorruptedError(forKey: .files, in: c, debugDescription: "Workspace contains duplicate identifiers.")
        }
    }
    public mutating func reposition(_ id: UUID, relativeTo neighbor: UUID, after: Bool) {
        guard id != neighbor, let old = files.firstIndex(where: { $0.id == id }), files.contains(where: { $0.id == neighbor }) else { return }
        let item = files.remove(at: old)
        guard let target = files.firstIndex(where: { $0.id == neighbor }) else { files.insert(item, at: old); return }
        files.insert(item, at: target + (after ? 1 : 0))
    }
    public mutating func placeAtTop(_ id: UUID, in status: Workflow, before first: UUID?) {
        guard let index = files.firstIndex(where: { $0.id == id }) else { return }
        var item = files.remove(at: index); item.override = status
        let position = first.flatMap { target in files.firstIndex(where: { $0.id == target }) } ?? files.endIndex
        files.insert(item, at: position)
    }
    public mutating func place(_ id: UUID, in status: Workflow?) {
        guard let index = files.firstIndex(where: { $0.id == id }) else { return }
        var item = files.remove(at: index)
        item.override = status
        files.append(item)
    }
}
