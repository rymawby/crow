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
/// A recoverable reference to one standalone Obsidian Kanban file.
public struct BoardReference: Codable, Identifiable, Sendable, Equatable {
    public var id: UUID
    public var bookmark: Data
    public var path: String
    public var name: String
    public init(id: UUID = UUID(), bookmark: Data, path: String, name: String) {
        self.id = id; self.bookmark = bookmark; self.path = path; self.name = name
    }
    public var url: URL { URL(fileURLWithPath: path) }
}
public struct RecentBoard: Codable, Identifiable, Sendable, Equatable {
    public var reference: BoardReference
    public var lastOpened: Date
    public var id: UUID { reference.id }
    public var name: String { reference.name }
    public var path: String { reference.path }
    public init(reference: BoardReference, lastOpened: Date = Date()) {
        self.reference = reference; self.lastOpened = lastOpened
    }
}
/// A named, reusable text filter saved locally for a standalone board.
public struct StandaloneView: Codable, Identifiable, Sendable, Equatable {
    public var id: UUID
    public var name: String
    public var text: String
    public var board: BoardReference
    public init(id: UUID = UUID(), name: String, text: String, board: BoardReference) {
        self.id = id; self.name = name; self.text = text; self.board = board
    }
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
    public var recentBoards: [RecentBoard] = []
    public var standaloneViews: [StandaloneView] = []
    public var vaultBookmark: Data?
    public var vaultPath: String?
    public var openBoards: [OpenBoardRef] = []
    public var currentBoardPath: String?
    public var openBoardsInitialized = false
    public var joinsByCard: [String: JoinStack] = [:]
    public var agentSessionsByCard: [String: [AgentSessionRecord]] = [:]
    public var activeAgentSessionByCard: [String: UUID] = [:]
    public var t3RestoresByCard: [String: T3RestoreEntry] = [:]
    public var defaultAgentProvider: AgentProviderID = .codex
    public var promptFolderPath: String?
    public var promptFolderBookmark: Data?
    public init() {}
    private enum CodingKeys: String, CodingKey { case files, filters, activeView, defaultBoardID, vaultBookmark, vaultPath, vaults, recentBoards, standaloneViews, openBoards, currentBoardPath, openBoardsInitialized, joinsByCard, agentSessionsByCard, activeAgentSessionByCard, t3RestoresByCard, defaultAgentProvider, promptFolderPath, promptFolderBookmark }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        files = try c.decodeIfPresent([Membership].self, forKey: .files) ?? []
        filters = try c.decodeIfPresent([SavedFilter].self, forKey: .filters) ?? []
        activeView = try c.decodeIfPresent(String.self, forKey: .activeView) ?? "All work"
        defaultBoardID = try c.decodeIfPresent(UUID.self, forKey: .defaultBoardID)
        vaultBookmark = try c.decodeIfPresent(Data.self, forKey: .vaultBookmark)
        vaultPath = try c.decodeIfPresent(String.self, forKey: .vaultPath)
        vaults = try c.decodeIfPresent([VaultSource].self, forKey: .vaults) ?? []
        recentBoards = try c.decodeIfPresent([RecentBoard].self, forKey: .recentBoards) ?? []
        standaloneViews = try c.decodeIfPresent([StandaloneView].self, forKey: .standaloneViews) ?? []
        recentBoards.sort { $0.lastOpened > $1.lastOpened }
        if recentBoards.count > 20 { recentBoards = Array(recentBoards.prefix(20)) }
        if vaults.isEmpty, let bookmark = vaultBookmark, let path = vaultPath { vaults = [VaultSource(bookmark: bookmark, path: path)] }
        vaultBookmark = nil; vaultPath = nil
        openBoards = try c.decodeIfPresent([OpenBoardRef].self, forKey: .openBoards) ?? []
        currentBoardPath = try c.decodeIfPresent(String.self, forKey: .currentBoardPath)
        openBoardsInitialized = try c.decodeIfPresent(Bool.self, forKey: .openBoardsInitialized) ?? false
        joinsByCard = try c.decodeIfPresent([String: JoinStack].self, forKey: .joinsByCard) ?? [:]
        agentSessionsByCard = try c.decodeIfPresent([String: [AgentSessionRecord]].self, forKey: .agentSessionsByCard) ?? [:]
        activeAgentSessionByCard = try c.decodeIfPresent([String: UUID].self, forKey: .activeAgentSessionByCard) ?? [:]
        t3RestoresByCard = try c.decodeIfPresent([String: T3RestoreEntry].self, forKey: .t3RestoresByCard) ?? [:]
        defaultAgentProvider = try c.decodeIfPresent(AgentProviderID.self, forKey: .defaultAgentProvider) ?? .codex
        promptFolderPath = try c.decodeIfPresent(String.self, forKey: .promptFolderPath)
        promptFolderBookmark = try c.decodeIfPresent(Data.self, forKey: .promptFolderBookmark)
        guard Set(files.map(\.id)).count == files.count,
              Set(filters.map(\.id)).count == filters.count,
              Set(recentBoards.map(\.id)).count == recentBoards.count,
              Set(standaloneViews.map(\.id)).count == standaloneViews.count else {            throw DecodingError.dataCorruptedError(forKey: .files, in: c, debugDescription: "Workspace contains duplicate identifiers.")
        }
    }
    /// Records a successfully opened board, deduplicating by resolved path and
    /// retaining at most twenty entries.
    public mutating func recordRecentBoard(_ board: BoardReference, at date: Date = Date()) {
        let path = board.url.resolvingSymlinksInPath().standardizedFileURL.path
        if let index = recentBoards.firstIndex(where: { $0.reference.url.resolvingSymlinksInPath().standardizedFileURL.path == path }) {
            var reference = board
            reference.id = recentBoards[index].reference.id
            recentBoards[index] = RecentBoard(reference: reference, lastOpened: date)
        } else {
            recentBoards.append(RecentBoard(reference: board, lastOpened: date))
        }
        recentBoards.sort { $0.lastOpened > $1.lastOpened }
        if recentBoards.count > 20 { recentBoards = Array(recentBoards.prefix(20)) }
    }
    public mutating func removeRecentBoard(id: UUID) {
        recentBoards.removeAll { $0.id == id }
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

    // MARK: - Joined prompts, files and agent sessions

    private func agentKey(_ cardID: UUID) -> String { cardID.uuidString }

    public func joins(cardID: UUID) -> JoinStack {
        joinsByCard[agentKey(cardID)] ?? JoinStack()
    }

    @discardableResult
    public mutating func addJoinPrompt(cardID: UUID, name: String, text: String, id: UUID = UUID()) -> UUID {
        var stack = joins(cardID: cardID)
        let joinID = stack.addPrompt(name: name, text: text, id: id)
        joinsByCard[agentKey(cardID)] = stack
        return joinID
    }

    @discardableResult
    public mutating func addJoinFile(cardID: UUID, name: String, path: String, bookmark: Data? = nil, id: UUID = UUID()) -> UUID {
        var stack = joins(cardID: cardID)
        let joinID = stack.addFile(name: name, path: path, bookmark: bookmark, id: id)
        joinsByCard[agentKey(cardID)] = stack
        return joinID
    }

    public mutating func removeJoin(cardID: UUID, id: UUID) {
        var stack = joins(cardID: cardID)
        stack.remove(id)
        joinsByCard[agentKey(cardID)] = stack
    }

    public mutating func clearJoins(cardID: UUID) {
        joinsByCard[agentKey(cardID)] = JoinStack()
    }

    @discardableResult
    public mutating func consumeJoins(cardID: UUID, ids: [UUID]) -> [JoinItem] {
        var stack = joins(cardID: cardID)
        let consumed = Set(ids)
        let included = stack.items.filter { consumed.contains($0.id) }
        stack.consume(ids)
        joinsByCard[agentKey(cardID)] = stack
        return included
    }

    public func t3Restore(cardID: UUID) -> T3RestoreEntry? {
        t3RestoresByCard[agentKey(cardID)]
    }

    public mutating func recordT3Restore(cardID: UUID, items: [JoinItem], at date: Date = Date()) {
        guard !items.isEmpty else { t3RestoresByCard.removeValue(forKey: agentKey(cardID)); return }
        t3RestoresByCard[agentKey(cardID)] = T3RestoreEntry(items: items, consumedAt: date)
    }

    @discardableResult
    public mutating func restoreT3Joins(cardID: UUID) -> Bool {
        guard let restore = t3RestoresByCard.removeValue(forKey: agentKey(cardID)) else { return false }
        var stack = joins(cardID: cardID)
        stack.items = restore.items + stack.items
        joinsByCard[agentKey(cardID)] = stack
        return true
    }

    public func agentSessions(cardID: UUID) -> [AgentSessionRecord] {
        Array((agentSessionsByCard[agentKey(cardID)] ?? []).reversed())
    }

    public func agentSession(id: UUID) -> AgentSessionRecord? {
        agentSessionsByCard.values.lazy.flatMap { $0 }.first { $0.id == id }
    }

    public func activeAgentSession(cardID: UUID) -> AgentSessionRecord? {
        guard let id = activeAgentSessionByCard[agentKey(cardID)] else { return nil }
        return agentSession(id: id)
    }

    @discardableResult
    public mutating func newAgentSession(
        cardID: UUID,
        provider: AgentProviderID,
        conversationID: String?,
        title: String = "Agent session",
        editMode: AgentEditMode = .direct,
        at date: Date = Date()
    ) -> AgentSessionRecord {
        let record = AgentSessionRecord(
            cardID: cardID,
            provider: provider,
            conversationID: conversationID,
            createdAt: date,
            updatedAt: date,
            title: title,
            status: .idle,
            editMode: editMode
        )
        agentSessionsByCard[agentKey(cardID), default: []].append(record)
        activeAgentSessionByCard[agentKey(cardID)] = record.id
        return record
    }

    public mutating func updateAgentSession(_ record: AgentSessionRecord) {
        let key = agentKey(record.cardID)
        var records = agentSessionsByCard[key] ?? []
        guard let index = records.firstIndex(where: { $0.id == record.id }) else { return }
        records[index] = record
        agentSessionsByCard[key] = records
    }

    public mutating func setActiveAgentSession(cardID: UUID, id: UUID?) {
        if let id { activeAgentSessionByCard[agentKey(cardID)] = id }
        else { activeAgentSessionByCard.removeValue(forKey: agentKey(cardID)) }
    }

    public mutating func setActiveAgentSession(cardID: UUID, sessionID: UUID?) {
        setActiveAgentSession(cardID: cardID, id: sessionID)
    }

    public mutating func setAgentEditMode(sessionID: UUID, mode: AgentEditMode, at date: Date = Date()) {
        guard var record = agentSession(id: sessionID) else { return }
        record.editMode = mode
        record.updatedAt = date
        updateAgentSession(record)
    }

    public mutating func removeAgentState(cardID: UUID) {
        let key = agentKey(cardID)
        joinsByCard.removeValue(forKey: key)
        agentSessionsByCard.removeValue(forKey: key)
        activeAgentSessionByCard.removeValue(forKey: key)
        t3RestoresByCard.removeValue(forKey: key)
    }
}
