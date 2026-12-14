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
    public var captureFolderPath: String?
    public var captureFolderBookmark: Data?
    public var inboxItems: [InboxItem] = []
    public var inboxRequests: [String: InboxRequestRecord] = [:]
    /// Staged hand-off token to committed Inbox item. Token lookup stays after
    /// filing or removal so a redelivered staged URL never duplicates a card.
    public var stagedCaptureTokens: [String: UUID] = [:]
    public var linkageEntries: [LinkageEntry] = []
    public var linkageActionHotkey: LinkageHotkey?
    public var linkageHistoryHotkey: LinkageHotkey?
    public var linkageLaunchAtLogin: Bool?
    /// Acknowledged plaintext automation configuration. External edits become
    /// pending until their exact revision is acknowledged.
    public var automationRulesText: String?
    public var automationRulesRevision: String?
    public var automationScriptFolderPath: String?
    public var automationScriptFolderBookmark: Data?
    public var automationScriptRevisions: [String: String] = [:]
    public var automationRuns: [AutomationRun] = []
    public init() {}
    private enum CodingKeys: String, CodingKey { case files, filters, activeView, defaultBoardID, vaultBookmark, vaultPath, vaults, recentBoards, standaloneViews, openBoards, currentBoardPath, openBoardsInitialized, joinsByCard, agentSessionsByCard, activeAgentSessionByCard, t3RestoresByCard, defaultAgentProvider, promptFolderPath, promptFolderBookmark, captureFolderPath, captureFolderBookmark, inboxItems, inboxRequests, stagedCaptureTokens, linkageEntries, linkageActionHotkey, linkageHistoryHotkey, linkageLaunchAtLogin, automationRulesText, automationRulesRevision, automationScriptFolderPath, automationScriptFolderBookmark, automationScriptRevisions, automationRuns }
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
        captureFolderPath = try c.decodeIfPresent(String.self, forKey: .captureFolderPath)
        captureFolderBookmark = try c.decodeIfPresent(Data.self, forKey: .captureFolderBookmark)
        inboxItems = try c.decodeIfPresent([InboxItem].self, forKey: .inboxItems) ?? []
        inboxRequests = try c.decodeIfPresent([String: InboxRequestRecord].self, forKey: .inboxRequests) ?? [:]
        stagedCaptureTokens = try c.decodeIfPresent([String: UUID].self, forKey: .stagedCaptureTokens) ?? [:]
        linkageEntries = try c.decodeIfPresent([LinkageEntry].self, forKey: .linkageEntries) ?? []
        linkageActionHotkey = try c.decodeIfPresent(LinkageHotkey.self, forKey: .linkageActionHotkey)
        linkageHistoryHotkey = try c.decodeIfPresent(LinkageHotkey.self, forKey: .linkageHistoryHotkey)
        linkageLaunchAtLogin = try c.decodeIfPresent(Bool.self, forKey: .linkageLaunchAtLogin)
        automationRulesText = try c.decodeIfPresent(String.self, forKey: .automationRulesText)
        automationRulesRevision = try c.decodeIfPresent(String.self, forKey: .automationRulesRevision)
        automationScriptFolderPath = try c.decodeIfPresent(String.self, forKey: .automationScriptFolderPath)
        automationScriptFolderBookmark = try c.decodeIfPresent(Data.self, forKey: .automationScriptFolderBookmark)
        automationScriptRevisions = try c.decodeIfPresent([String: String].self, forKey: .automationScriptRevisions) ?? [:]
        automationRuns = try c.decodeIfPresent([AutomationRun].self, forKey: .automationRuns) ?? []
        guard Set(files.map(\.id)).count == files.count,
              Set(filters.map(\.id)).count == filters.count,
              Set(recentBoards.map(\.id)).count == recentBoards.count,
              Set(standaloneViews.map(\.id)).count == standaloneViews.count,
              Set(inboxItems.map(\.id)).count == inboxItems.count else {            throw DecodingError.dataCorruptedError(forKey: .files, in: c, debugDescription: "Workspace contains duplicate identifiers.")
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

    private func targetKey(cardID: UUID, itemID: Int?) -> String { AgentTarget(cardID: cardID, itemID: itemID).key }

    public func joins(cardID: UUID, itemID: Int? = nil) -> JoinStack {
        joinsByCard[targetKey(cardID: cardID, itemID: itemID)] ?? JoinStack()
    }

    @discardableResult
    public mutating func addJoinPrompt(cardID: UUID, itemID: Int? = nil, name: String, text: String, id: UUID = UUID()) -> UUID {
        var stack = joins(cardID: cardID, itemID: itemID)
        let joinID = stack.addPrompt(name: name, text: text, id: id)
        joinsByCard[targetKey(cardID: cardID, itemID: itemID)] = stack
        return joinID
    }

    @discardableResult
    public mutating func addJoinFile(cardID: UUID, itemID: Int? = nil, name: String, path: String, bookmark: Data? = nil, id: UUID = UUID()) -> UUID {
        var stack = joins(cardID: cardID, itemID: itemID)
        let joinID = stack.addFile(name: name, path: path, bookmark: bookmark, id: id)
        joinsByCard[targetKey(cardID: cardID, itemID: itemID)] = stack
        return joinID
    }

    public mutating func removeJoin(cardID: UUID, itemID: Int? = nil, id: UUID) {
        var stack = joins(cardID: cardID, itemID: itemID)
        stack.remove(id)
        joinsByCard[targetKey(cardID: cardID, itemID: itemID)] = stack
    }

    public mutating func clearJoins(cardID: UUID, itemID: Int? = nil) {
        joinsByCard[targetKey(cardID: cardID, itemID: itemID)] = JoinStack()
    }

    @discardableResult
    public mutating func consumeJoins(cardID: UUID, itemID: Int? = nil, ids: [UUID]) -> [JoinItem] {
        var stack = joins(cardID: cardID, itemID: itemID)
        let consumed = Set(ids)
        let included = stack.items.filter { consumed.contains($0.id) }
        stack.consume(ids)
        joinsByCard[targetKey(cardID: cardID, itemID: itemID)] = stack
        return included
    }

    public func t3Restore(cardID: UUID, itemID: Int? = nil) -> T3RestoreEntry? {
        t3RestoresByCard[targetKey(cardID: cardID, itemID: itemID)]
    }

    public mutating func recordT3Restore(cardID: UUID, itemID: Int? = nil, items: [JoinItem], at date: Date = Date()) {
        guard !items.isEmpty else { t3RestoresByCard.removeValue(forKey: targetKey(cardID: cardID, itemID: itemID)); return }
        t3RestoresByCard[targetKey(cardID: cardID, itemID: itemID)] = T3RestoreEntry(items: items, consumedAt: date)
    }

    @discardableResult
    public mutating func restoreT3Joins(cardID: UUID, itemID: Int? = nil) -> Bool {
        guard let restore = t3RestoresByCard.removeValue(forKey: targetKey(cardID: cardID, itemID: itemID)) else { return false }
        var stack = joins(cardID: cardID, itemID: itemID)
        stack.items = restore.items + stack.items
        joinsByCard[targetKey(cardID: cardID, itemID: itemID)] = stack
        return true
    }

    public func agentSessions(cardID: UUID, itemID: Int? = nil) -> [AgentSessionRecord] {
        Array((agentSessionsByCard[targetKey(cardID: cardID, itemID: itemID)] ?? []).reversed())
    }

    public func agentSession(id: UUID) -> AgentSessionRecord? {
        agentSessionsByCard.values.lazy.flatMap { $0 }.first { $0.id == id }
    }

    public func activeAgentSession(cardID: UUID, itemID: Int? = nil) -> AgentSessionRecord? {
        guard let id = activeAgentSessionByCard[targetKey(cardID: cardID, itemID: itemID)] else { return nil }
        return agentSession(id: id)
    }

    @discardableResult
    public mutating func newAgentSession(
        cardID: UUID,
        itemID: Int? = nil,
        provider: AgentProviderID,
        conversationID: String?,
        title: String = "Agent session",
        editMode: AgentEditMode = .direct,
        at date: Date = Date()
    ) -> AgentSessionRecord {
        let record = AgentSessionRecord(
            cardID: cardID,
            boardItemID: itemID,
            provider: provider,
            conversationID: conversationID,
            createdAt: date,
            updatedAt: date,
            title: title,
            status: .idle,
            editMode: editMode
        )
        let key = targetKey(cardID: cardID, itemID: itemID)
        agentSessionsByCard[key, default: []].append(record)
        activeAgentSessionByCard[key] = record.id
        return record
    }

    public mutating func updateAgentSession(_ record: AgentSessionRecord) {
        let key = targetKey(cardID: record.cardID, itemID: record.boardItemID)
        var records = agentSessionsByCard[key] ?? []
        guard let index = records.firstIndex(where: { $0.id == record.id }) else { return }
        records[index] = record
        agentSessionsByCard[key] = records
    }

    public mutating func setActiveAgentSession(cardID: UUID, itemID: Int? = nil, id: UUID?) {
        let key = targetKey(cardID: cardID, itemID: itemID)
        if let id { activeAgentSessionByCard[key] = id }
        else { activeAgentSessionByCard.removeValue(forKey: key) }
    }

    public mutating func setActiveAgentSession(cardID: UUID, itemID: Int? = nil, sessionID: UUID?) {
        setActiveAgentSession(cardID: cardID, itemID: itemID, id: sessionID)
    }

    public mutating func setAgentEditMode(sessionID: UUID, mode: AgentEditMode, at date: Date = Date()) {
        guard var record = agentSession(id: sessionID) else { return }
        record.editMode = mode
        record.updatedAt = date
        updateAgentSession(record)
    }

    public mutating func removeAgentState(cardID: UUID) {
        let whole = targetKey(cardID: cardID, itemID: nil)
        let prefix = whole + "#"
        func matches(_ key: String) -> Bool { key == whole || key.hasPrefix(prefix) }
        joinsByCard = joinsByCard.filter { !matches($0.key) }
        agentSessionsByCard = agentSessionsByCard.filter { !matches($0.key) }
        activeAgentSessionByCard = activeAgentSessionByCard.filter { !matches($0.key) }
        t3RestoresByCard = t3RestoresByCard.filter { !matches($0.key) }
    }
}
