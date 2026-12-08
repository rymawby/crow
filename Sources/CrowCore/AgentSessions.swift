import Foundation

// MARK: - Providers

public enum AgentProviderID: String, CaseIterable, Codable, Identifiable, Sendable {
    case codex, claude, opencode

    public var id: String { rawValue }
    public var title: String {
        switch self {
        case .codex: return "Codex"
        case .claude: return "Claude"
        case .opencode: return "OpenCode"
        }
    }
    public var executableName: String { rawValue }
}

public struct AgentProviderCapability: Equatable, Sendable {
    public let provider: AgentProviderID
    public let isAvailable: Bool
    public let unavailableReason: String?
    public let supportsEmbeddedTerminal: Bool
    public let supportsEditablePrefill: Bool
    public let supportsSubmitDetection: Bool
    public let supportsExactResume: Bool
    public let supportsIsolation: Bool
    public let verifiedOnThisMac: Bool

    public init(
        provider: AgentProviderID,
        isAvailable: Bool,
        unavailableReason: String? = nil,
        supportsEmbeddedTerminal: Bool = false,
        supportsEditablePrefill: Bool = false,
        supportsSubmitDetection: Bool = false,
        supportsExactResume: Bool = false,
        supportsIsolation: Bool = false,
        verifiedOnThisMac: Bool = false
    ) {
        self.provider = provider
        self.isAvailable = isAvailable
        self.unavailableReason = unavailableReason
        self.supportsEmbeddedTerminal = supportsEmbeddedTerminal
        self.supportsEditablePrefill = supportsEditablePrefill
        self.supportsSubmitDetection = supportsSubmitDetection
        self.supportsExactResume = supportsExactResume
        self.supportsIsolation = supportsIsolation
        self.verifiedOnThisMac = verifiedOnThisMac
    }
}

public struct AgentProviderLaunch: Equatable, Sendable {
    public let executable: String
    public let arguments: [String]
    public init(executable: String, arguments: [String]) {
        self.executable = executable
        self.arguments = arguments
    }
}

/// The shared provider contract is explicit so an adapter that has not met it
/// can be shown as unavailable rather than silently falling back.
public enum AgentProviderCatalog {
    public static func capability(
        for provider: AgentProviderID,
        executableExists: (String) -> Bool
    ) -> AgentProviderCapability {
        guard executableExists(provider.executableName) else {
            let name = provider == .claude ? "Claude Code" : provider.title
            return AgentProviderCapability(
                provider: provider,
                isAvailable: false,
                unavailableReason: "\(name) CLI is not installed."
            )
        }
        switch provider {
        case .codex, .opencode:
            return AgentProviderCapability(
                provider: provider,
                isAvailable: true,
                supportsEmbeddedTerminal: true,
                supportsEditablePrefill: true,
                supportsSubmitDetection: true,
                supportsExactResume: true,
                supportsIsolation: true,
                verifiedOnThisMac: true
            )
        case .claude:
            return AgentProviderCapability(
                provider: provider,
                isAvailable: false,
                unavailableReason: "The Claude Code adapter has not been verified on this Mac.",
                supportsEmbeddedTerminal: true,
                supportsEditablePrefill: true,
                supportsSubmitDetection: true,
                supportsExactResume: true,
                supportsIsolation: true,
                verifiedOnThisMac: false
            )
        }
    }

    public static func capabilities(executableExists: (String) -> Bool = defaultExecutableExists) -> [AgentProviderCapability] {
        AgentProviderID.allCases.map { capability(for: $0, executableExists: executableExists) }
    }

    public static func defaultExecutableExists(_ name: String) -> Bool {
        let environment = ProcessInfo.processInfo.environment
        let path = "/opt/homebrew/bin:/usr/local/bin:" + (environment["PATH"] ?? "/usr/bin:/bin:/usr/sbin:/sbin")
        var seen = Set<String>()
        for directory in path.split(separator: ":") where seen.insert(String(directory)).inserted {
            let candidate = URL(fileURLWithPath: String(directory)).appendingPathComponent(name)
            if FileManager.default.isExecutableFile(atPath: candidate.path) { return true }
        }
        return false
    }

    /// Arguments deliberately contain no prompt or submit flag. The prompt is
    /// pasted into the provider's terminal input and waits for the user.
    public static func launch(
        for provider: AgentProviderID,
        conversationID: String?,
        resume: Bool
    ) -> AgentProviderLaunch {
        switch provider {
        case .codex:
            let options = [
                "-c", "check_for_update_on_startup=false",
                "-c", "approval_policy=\"never\"",
                // Crow wraps the provider in its own sandbox. Codex's nested
                // Seatbelt sandbox cannot start inside that parent sandbox, so
                // the outer boundary is the enforced one.
                "--dangerously-bypass-approvals-and-sandbox"
            ]
            if resume, let conversationID {
                return AgentProviderLaunch(executable: "codex", arguments: ["resume", conversationID] + options)
            }
            return AgentProviderLaunch(executable: "codex", arguments: options)
        case .opencode:
            // `--standalone` keeps the server inside Crow's sandbox instead of
            // silently reusing an unsandboxed background service.
            let arguments = ["--session", conversationID ?? "", "--standalone", "--auto"]
            return AgentProviderLaunch(executable: "opencode", arguments: arguments)
        case .claude:
            if resume, let conversationID {
                return AgentProviderLaunch(executable: "claude", arguments: ["--resume", conversationID])
            }
            if let conversationID {
                return AgentProviderLaunch(executable: "claude", arguments: ["--session-id", conversationID])
            }
            return AgentProviderLaunch(executable: "claude", arguments: [])
        }
    }
}

// MARK: - Joined prompts and files

/// Identifies the focused card an agent session belongs to. A whole workspace
/// file uses `itemID == nil`; a Kanban card uses the board file plus its item.
public struct AgentTarget: Hashable, Codable, Sendable {
    public var cardID: UUID
    public var itemID: Int?
    public init(cardID: UUID, itemID: Int? = nil) {
        self.cardID = cardID
        self.itemID = itemID
    }
    public var key: String {
        if let itemID { return "\(cardID.uuidString)#\(itemID)" }
        return cardID.uuidString
    }
    public var isTask: Bool { itemID != nil }
}

public struct JoinedPrompt: Codable, Equatable, Identifiable, Sendable {
    public var id: UUID
    public var name: String
    public var text: String
    public init(id: UUID = UUID(), name: String, text: String) {
        self.id = id; self.name = name; self.text = text
    }
}

public struct JoinedFile: Codable, Equatable, Identifiable, Sendable {
    public var id: UUID
    public var name: String
    public var path: String
    public var bookmark: Data?
    public init(id: UUID = UUID(), name: String, path: String, bookmark: Data? = nil) {
        self.id = id; self.name = name; self.path = path; self.bookmark = bookmark
    }
    public var url: URL { URL(fileURLWithPath: path) }
}

public enum JoinItem: Codable, Equatable, Identifiable, Sendable {
    case prompt(JoinedPrompt)
    case file(JoinedFile)

    public var id: UUID {
        switch self {
        case .prompt(let value): return value.id
        case .file(let value): return value.id
        }
    }
    public var displayName: String {
        switch self {
        case .prompt(let value): return value.name
        case .file(let value): return value.name
        }
    }
    public var promptText: String? {
        if case .prompt(let value) = self { return value.text }
        return nil
    }
    public var file: JoinedFile? {
        if case .file(let value) = self { return value }
        return nil
    }
    public var isReadOnlyReference: Bool {
        if case .file = self { return true }
        return false
    }

    private enum CodingKeys: String, CodingKey { case kind, prompt, file }
    private enum Kind: String, Codable { case prompt, file }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        switch try container.decode(Kind.self, forKey: .kind) {
        case .prompt: self = .prompt(try container.decode(JoinedPrompt.self, forKey: .prompt))
        case .file: self = .file(try container.decode(JoinedFile.self, forKey: .file))
        }
    }
    public func encode(to encoder: Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        switch self {
        case .prompt(let value): try container.encode(Kind.prompt, forKey: .kind); try container.encode(value, forKey: .prompt)
        case .file(let value): try container.encode(Kind.file, forKey: .kind); try container.encode(value, forKey: .file)
        }
    }
}

public struct JoinStack: Codable, Equatable, Sendable {
    public var items: [JoinItem]
    public init(items: [JoinItem] = []) { self.items = items }

    @discardableResult
    public mutating func addPrompt(name: String, text: String, id: UUID = UUID()) -> UUID {
        items.append(.prompt(JoinedPrompt(id: id, name: name, text: text)))
        return id
    }

    @discardableResult
    public mutating func addFile(name: String, path: String, bookmark: Data? = nil, id: UUID = UUID()) -> UUID {
        items.append(.file(JoinedFile(id: id, name: name, path: path, bookmark: bookmark)))
        return id
    }

    public mutating func remove(_ id: UUID) { items.removeAll { $0.id == id } }
    public mutating func clear() { items.removeAll() }

    /// Removes only the joins included in a prepared batch. Later joins remain.
    public mutating func consume(_ ids: [UUID]) {
        let consumed = Set(ids)
        items.removeAll { consumed.contains($0.id) }
    }

    public func compose(ids: Set<UUID>? = nil) -> String {
        compose(ids: ids, title: nil)
    }

    /// Composes the selected joins in order. When a title is supplied the exact
    /// `{title}` token is expanded in each prompt at composition time; the stored
    /// join snapshot is never rewritten.
    public func compose(ids: Set<UUID>? = nil, title: String?) -> String {
        let selected = items.filter { ids?.contains($0.id) ?? true }
        return selected.map { item in
            switch item {
            case .prompt(let prompt):
                guard let title else { return prompt.text }
                return AgentPromptText.expandingTitle(prompt.text, title: title)
            case .file(let file):
                return "[\(file.name)](\(file.url.absoluteString))"
            }
        }.joined(separator: "\n\n")
    }
}

public enum AgentPromptText {
    /// Replaces the exact case-sensitive `{title}` token in one pass. Text
    /// inserted for the title is not rescanned, so a title containing the token
    /// stays literal. Whitespace, line breaks and unrelated braces are preserved.
    public static func expandingTitle(_ text: String, title: String) -> String {
        let token = "{title}"
        guard text.contains(token) else { return text }
        var output = ""
        var index = text.startIndex
        while index < text.endIndex {
            if text[index...].hasPrefix(token) {
                let before: Character? = index == text.startIndex ? nil : text[text.index(before: index)]
                let afterIndex = text.index(index, offsetBy: token.count)
                let after: Character? = afterIndex < text.endIndex ? text[afterIndex] : nil
                if before != "{" && after != "}" {
                    output += title
                    index = afterIndex
                    continue
                }
            }
            output.append(text[index])
            index = text.index(after: index)
        }
        return output
    }
}

// MARK: - Prompt catalog

public struct PromptTemplate: Identifiable, Equatable, Sendable {
    public var id: UUID
    public var name: String
    public var text: String
    public var key: String
    public init(id: UUID = UUID(), name: String, text: String, key: String = "") {
        self.id = id; self.name = name; self.text = text; self.key = key
    }
}

public enum PromptCatalog {
    public static let specName = "Write a spec"
    public static let specText = """
    Write or revise this Markdown as a complete feature specification. State the \
    problem and outcome, scope and constraints, observable acceptance criteria, \
    design decisions, test plan, and remaining evidence gaps. Keep every claim \
    tied to behaviour that can be verified.
    """

    public static func prompts(folder: URL?, fileManager: FileManager = .default) -> [PromptTemplate] {
        var result = [PromptTemplate(name: specName, text: specText, key: "s")]
        guard let folder else { return result }
        let urls = (try? fileManager.contentsOfDirectory(
            at: folder,
            includingPropertiesForKeys: [.isRegularFileKey, .isReadableKey],
            options: [.skipsHiddenFiles]
        )) ?? []
        let markdown = urls.filter { $0.pathExtension.lowercased() == "md" }.sorted {
            $0.lastPathComponent.localizedStandardCompare($1.lastPathComponent) == .orderedAscending
        }
        for (index, url) in markdown.enumerated() {
            guard let text = try? String(contentsOf: url, encoding: .utf8) else { continue }
            let key = String((index % 9) + 1)
            result.append(PromptTemplate(name: url.deletingPathExtension().lastPathComponent, text: text, key: key))
        }
        return result
    }
}

/// Numeric paging for custom prompts. The built-in prompt keeps `s` and the
/// first page shows it followed by eight custom rows; later pages show nine.
public struct PromptMenu: Equatable {
    public enum Result: Equatable {
        case prompt(UUID)
        case page
        case cancel
    }
    public let prompts: [PromptTemplate]
    public private(set) var page = 0

    public init(prompts: [PromptTemplate]) { self.prompts = prompts }

    public var visible: [PromptTemplate] {
        guard !prompts.isEmpty else { return [] }
        let builtIn = prompts[0].key == "s" ? [prompts[0]] : []
        let customStart = builtIn.isEmpty ? 0 : 1
        let start = page == 0 ? customStart : customStart + 8 + (page - 1) * 9
        let end = page == 0 ? min(prompts.count, customStart + 8) : min(prompts.count, start + 9)
        guard start < end else { return builtIn }
        return builtIn + Array(prompts[start..<end])
    }

    public var hasMorePages: Bool {
        let builtInCount = prompts.first?.key == "s" ? 1 : 0
        let firstPage = builtInCount + 8
        return prompts.count > firstPage + page * 9
    }

    @discardableResult
    public mutating func back() -> Bool {
        guard page > 0 else { return false }
        page -= 1
        return true
    }

    public mutating func select(_ key: String) -> Result {
        let key = key.lowercased()
        if key == "s", let spec = prompts.first(where: { $0.key == "s" }) { return .prompt(spec.id) }
        if key == "0" {
            guard hasMorePages else { return .cancel }
            page += 1
            return .page
        }
        let rows = visible
        if let number = Int(key), (1...9).contains(number) {
            let custom = rows.filter { $0.key != "s" }
            guard custom.indices.contains(number - 1) else { return .cancel }
            return .prompt(custom[number - 1].id)
        }
        let matches = rows.filter { $0.key != "s" && $0.name.prefix(1).lowercased() == key }
        guard let first = matches.first else { return .cancel }
        return .prompt(first.id)
    }
}

// MARK: - Prefill and T3 delivery

public enum AgentPrefillPlan: Equatable {
    case none
    case prefill(String, [UUID])
    case offerInsert(String, [UUID])

    /// A plan never submits. The user remains in control of the terminal input.
    public var submits: Bool { false }
    public var text: String? {
        switch self {
        case .none: return nil
        case .prefill(let text, _), .offerInsert(let text, _): return text
        }
    }
    public var joinIDs: [UUID] {
        switch self {
        case .none: return []
        case .prefill(_, let ids), .offerInsert(_, let ids): return ids
        }
    }
}

public enum AgentPrefill {
    public static func plan(
        joins: JoinStack,
        isNewSession: Bool,
        inputIsEmpty: Bool,
        title: String? = nil
    ) -> AgentPrefillPlan {
        guard !joins.items.isEmpty else { return .none }
        let text = joins.compose(title: title)
        guard !text.isEmpty else { return .none }
        let ids = joins.items.map(\.id)
        if inputIsEmpty { return .prefill(text, ids) }
        return .offerInsert(text, ids)
    }
}

/// Process-local readiness for a provider terminal. `.starting`, `.ready` and
/// `.running` describe a live process; `.exited` and `.failed` need recovery.
public enum AgentProcessState: Equatable, Sendable {
    case idle
    case starting
    case ready
    case running
    case exited(Int32?)
    case failed(String)

    public var isLive: Bool {
        switch self {
        case .starting, .ready, .running: return true
        case .idle, .exited, .failed: return false
        }
    }

    public var needsRecovery: Bool {
        switch self {
        case .exited, .failed: return true
        case .idle, .starting, .ready, .running: return false
        }
    }

    public var unavailableReason: String? {
        switch self {
        case .idle:
            return "The provider session is not running."
        case .starting:
            return "The provider is still starting. Try again when it is ready."
        case .ready:
            return nil
        case .running:
            return "The provider is working on a response. Wait for it to finish."
        case .exited(let code):
            if let code, code != 0 {
                return "The provider exited with code \(code). Reopen it before inserting joined prompts."
            }
            return "The provider session has exited. Reopen it before inserting joined prompts."
        case .failed(let reason):
            return "The provider could not start: \(reason)"
        }
    }
}

/// Generation-checked lifecycle so a terminated process cannot mark a newer
/// process ready, running or exited.
public struct AgentProcessLifecycle: Equatable, Sendable {
    public private(set) var state: AgentProcessState = .idle
    public private(set) var generation = 0

    public init() {}

    public mutating func beginStart() {
        generation += 1
        state = .starting
    }

    @discardableResult
    public mutating func markReady(generation: Int) -> Bool {
        guard generation == self.generation, state == .starting else { return false }
        state = .ready
        return true
    }

    public mutating func beginRun() {
        guard state == .ready else { return }
        state = .running
    }

    public mutating func finishRun() {
        guard state == .running else { return }
        state = .ready
    }

    @discardableResult
    public mutating func end(generation: Int, code: Int32?) -> Bool {
        guard generation == self.generation, state.isLive else { return false }
        if let code {
            state = .exited(code)
        } else {
            // A missing exit status usually means the spawn/exec itself failed.
            state = .failed("The provider process ended without an exit status.")
        }
        return true
    }

    @discardableResult
    public mutating func fail(generation: Int, reason: String) -> Bool {
        guard generation == self.generation, state.isLive else { return false }
        state = .failed(reason)
        return true
    }

    public mutating func stop() {
        generation += 1
        state = .idle
    }
}

public enum AgentInsertionPlan: Equatable, Sendable {
    case insert(text: String, ids: [UUID])
    case unavailable(String)

    public var text: String? {
        if case .insert(let text, _) = self { return text }
        return nil
    }

    public var ids: [UUID]? {
        if case .insert(_, let ids) = self { return ids }
        return nil
    }

    public var isAvailable: Bool {
        if case .insert = self { return true }
        return false
    }

    public var unavailableReason: String? {
        if case .unavailable(let reason) = self { return reason }
        return nil
    }
}

public enum AgentInsertion {
    /// Plans an editable, unsent insertion of every pending join. Joins whose
    /// IDs were already delivered in this process are skipped; explicitly joined
    /// duplicates have distinct IDs and therefore remain distinct.
    public static func plan(
        joins: JoinStack,
        title: String?,
        insertedIDs: Set<UUID>,
        state: AgentProcessState
    ) -> AgentInsertionPlan {
        if let reason = state.unavailableReason { return .unavailable(reason) }
        let pending = joins.items.filter { !insertedIDs.contains($0.id) }
        guard !pending.isEmpty else {
            return .unavailable("There are no pending joined prompts to insert.")
        }
        let text = JoinStack(items: pending).compose(title: title)
        guard !text.isEmpty else {
            return .unavailable("There are no pending joined prompts to insert.")
        }
        return .insert(text: text, ids: pending.map(\.id))
    }
}

public enum AgentReopenDecision: Equatable, Sendable {
    case reuseLiveProcess
    case resume(provider: AgentProviderID, conversationID: String)
    case startFresh(provider: AgentProviderID)
}

public enum AgentSessionReopener {
    /// A live process is always reused so closing and reopening the panel never
    /// starts a duplicate. An exited or failed process is replaced by a fresh
    /// process that resumes the recorded provider conversation when one exists.
    public static func decision(
        state: AgentProcessState,
        provider: AgentProviderID,
        conversationID: String?
    ) -> AgentReopenDecision {
        if state.isLive { return .reuseLiveProcess }
        if let conversationID, !conversationID.isEmpty {
            return .resume(provider: provider, conversationID: conversationID)
        }
        return .startFresh(provider: provider)
    }
}

public enum AgentHandoff {
    public static func t3Text(joins: JoinStack, payload: String, title: String? = nil) -> String {
        let prefix = joins.compose(title: title)
        guard !prefix.isEmpty else { return payload }
        return prefix + "\n\n" + payload
    }

    public static func t3Link(
        joins: JoinStack,
        payload: String,
        repository: String,
        title: String? = nil
    ) throws -> URL {
        try T3DraftLink.make(text: t3Text(joins: joins, payload: payload, title: title), repository: repository)
    }
}

// MARK: - Eligibility

public enum AgentEligibility {
    public static func unavailableReason(
        isWorkspaceCard: Bool,
        sourceAvailable: Bool,
        locked: Bool
    ) -> String? {
        if !isWorkspaceCard { return "Only workspace file cards can open an in-Crow session." }
        if !sourceAvailable { return "The source file is unavailable." }
        if locked { return "The source file is locked." }
        return nil
    }
}

// MARK: - Session history

public enum AgentEditMode: String, Codable, Sendable {
    case direct, review
}

public enum AgentSessionStatus: String, Codable, Sendable {
    case idle, running, interrupted, failed
}

public struct AgentSessionRecord: Codable, Identifiable, Equatable, Sendable {
    public var id: UUID
    public var cardID: UUID
    public var boardItemID: Int?
    public var provider: AgentProviderID
    public var conversationID: String?
    public var createdAt: Date
    public var updatedAt: Date
    public var title: String
    public var status: AgentSessionStatus
    public var editMode: AgentEditMode

    public init(
        id: UUID = UUID(),
        cardID: UUID,
        boardItemID: Int? = nil,
        provider: AgentProviderID,
        conversationID: String?,
        createdAt: Date = Date(),
        updatedAt: Date = Date(),
        title: String = "Agent session",
        status: AgentSessionStatus = .idle,
        editMode: AgentEditMode = .direct
    ) {
        self.id = id; self.cardID = cardID; self.boardItemID = boardItemID
        self.provider = provider; self.conversationID = conversationID
        self.createdAt = createdAt; self.updatedAt = updatedAt
        self.title = title; self.status = status; self.editMode = editMode
    }

    public var target: AgentTarget { AgentTarget(cardID: cardID, itemID: boardItemID) }

    private enum CodingKeys: String, CodingKey {
        case id, cardID, boardItemID, provider, conversationID, createdAt, updatedAt, title, status, editMode
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(UUID.self, forKey: .id)
        cardID = try c.decode(UUID.self, forKey: .cardID)
        boardItemID = try c.decodeIfPresent(Int.self, forKey: .boardItemID)
        provider = try c.decodeIfPresent(AgentProviderID.self, forKey: .provider) ?? .codex
        conversationID = try c.decodeIfPresent(String.self, forKey: .conversationID)
        createdAt = try c.decodeIfPresent(Date.self, forKey: .createdAt) ?? Date()
        updatedAt = try c.decodeIfPresent(Date.self, forKey: .updatedAt) ?? createdAt
        title = try c.decodeIfPresent(String.self, forKey: .title) ?? "Agent session"
        status = try c.decodeIfPresent(AgentSessionStatus.self, forKey: .status) ?? .idle
        editMode = try c.decodeIfPresent(AgentEditMode.self, forKey: .editMode) ?? .direct
    }
}

public struct T3RestoreEntry: Codable, Equatable, Sendable {
    public var items: [JoinItem]
    public var consumedAt: Date
    public init(items: [JoinItem], consumedAt: Date = Date()) {
        self.items = items; self.consumedAt = consumedAt
    }
}

public struct AgentRunRegistry: Equatable, Sendable {
    private var active: [String] = []
    public init() {}
    public var activeTargetKeys: [String] { active }
    public func isActive(cardID: UUID, itemID: Int? = nil) -> Bool { active.contains(AgentTarget(cardID: cardID, itemID: itemID).key) }
    public mutating func begin(cardID: UUID, itemID: Int? = nil) -> Bool {
        let key = AgentTarget(cardID: cardID, itemID: itemID).key
        guard !active.contains(key) else { return false }
        active.append(key)
        return true
    }
    public mutating func finish(cardID: UUID, itemID: Int? = nil) { active.removeAll { $0 == AgentTarget(cardID: cardID, itemID: itemID).key } }
    public mutating func stopAll() { active.removeAll() }
}

// MARK: - Edit merge

public struct AgentEditConflict: Equatable, Sendable {
    public var baseText: String
    public var proposedText: String
    public var reason: String
    public init(baseText: String, proposedText: String, reason: String) {
        self.baseText = baseText; self.proposedText = proposedText; self.reason = reason
    }
}

public struct AgentEditResult: Equatable, Sendable {
    public var text: String
    public var appliedCount: Int
    public var conflicts: [AgentEditConflict]
    public var undoText: String?
    public var changed: Bool { undoText != nil }
    public init(text: String, appliedCount: Int, conflicts: [AgentEditConflict], undoText: String?) {
        self.text = text; self.appliedCount = appliedCount; self.conflicts = conflicts; self.undoText = undoText
    }
}

public enum AgentEditMerger {
    private struct Hunk {
        var oldStart: Int
        var oldLines: [String]
        var newLines: [String]
        var before: [String]
        var after: [String]
    }
    private enum Operation {
        case equal(old: Int, new: Int)
        case delete(old: Int)
        case insert(new: Int)
    }

    public static func merge(base: String, proposed: String, current: String) -> AgentEditResult {
        let baseLines = base.components(separatedBy: "\n")
        let proposedLines = proposed.components(separatedBy: "\n")
        let currentLines = current.components(separatedBy: "\n")
        if base == proposed {
            return AgentEditResult(text: current, appliedCount: 0, conflicts: [], undoText: nil)
        }
        // Very large documents fall back to a whole-document replacement only
        // when there is no concurrent manual edit to preserve.
        if baseLines.count > 1_500 || proposedLines.count > 1_500 {
            if current == base {
                return AgentEditResult(text: proposed, appliedCount: 1, conflicts: [], undoText: current)
            }
            return AgentEditResult(
                text: current,
                appliedCount: 0,
                conflicts: [AgentEditConflict(baseText: base, proposedText: proposed, reason: "The response is too large to merge line by line.")],
                undoText: nil
            )
        }

        let operations = diff(baseLines, proposedLines)
        var hunks: [Hunk] = []
        var basePos = 0
        var index = 0
        while index < operations.count {
            switch operations[index] {
            case .equal: basePos += 1; index += 1; continue
            case .delete, .insert: break
            }
            let start = basePos
            var deleted: [String] = []
            var inserted: [String] = []
            var scan = index
            while scan < operations.count {
                switch operations[scan] {
                case .equal: break
                case .delete(let old): deleted.append(baseLines[old]); basePos += 1
                case .insert(let new): inserted.append(proposedLines[new])
                }
                scan += 1
                if scan < operations.count, case .equal = operations[scan] { break }
            }
            let before = Array(baseLines[max(0, start - 3)..<start])
            let afterStart = start + deleted.count
            let after = afterStart <= baseLines.count ? Array(baseLines[afterStart..<min(baseLines.count, afterStart + 3)]) : []
            hunks.append(Hunk(oldStart: start, oldLines: deleted, newLines: inserted, before: before, after: after))
            index = scan
        }

        var working = currentLines
        var applied = 0
        var conflicts: [AgentEditConflict] = []
        for hunk in hunks.reversed() {
            guard let location = locate(hunk, in: working, base: baseLines, currentEqualsBase: current == base) else {
                conflicts.append(AgentEditConflict(
                    baseText: hunk.oldLines.joined(separator: "\n"),
                    proposedText: hunk.newLines.joined(separator: "\n"),
                    reason: hunk.oldLines.isEmpty ? "The insertion point changed." : "The edited section changed."
                ))
                continue
            }
            guard location + hunk.oldLines.count <= working.count else {
                conflicts.append(AgentEditConflict(baseText: hunk.oldLines.joined(separator: "\n"), proposedText: hunk.newLines.joined(separator: "\n"), reason: "The edit overlaps a changed section."))
                continue
            }
            working.replaceSubrange(location..<(location + hunk.oldLines.count), with: hunk.newLines)
            applied += 1
        }
        conflicts.reverse()
        let result = working.joined(separator: "\n")
        return AgentEditResult(
            text: result,
            appliedCount: applied,
            conflicts: conflicts,
            undoText: applied > 0 ? current : nil
        )
    }

    private static func diff(_ base: [String], _ proposed: [String]) -> [Operation] {
        let n = base.count, m = proposed.count
        var table = [Int](repeating: 0, count: (n + 1) * (m + 1))
        func at(_ i: Int, _ j: Int) -> Int { table[i * (m + 1) + j] }
        func set(_ i: Int, _ j: Int, _ value: Int) { table[i * (m + 1) + j] = value }
        if n > 0 && m > 0 {
            for i in stride(from: n - 1, through: 0, by: -1) {
                for j in stride(from: m - 1, through: 0, by: -1) {
                    if base[i] == proposed[j] { set(i, j, at(i + 1, j + 1) + 1) }
                    else { set(i, j, max(at(i + 1, j), at(i, j + 1))) }
                }
            }
        }
        var operations: [Operation] = []
        var i = 0, j = 0
        while i < n || j < m {
            if i < n && j < m && base[i] == proposed[j] {
                operations.append(.equal(old: i, new: j)); i += 1; j += 1
            } else if j < m && (i == n || at(i, j + 1) >= at(i + 1, j)) {
                operations.append(.insert(new: j)); j += 1
            } else if i < n {
                operations.append(.delete(old: i)); i += 1
            } else {
                operations.append(.insert(new: j)); j += 1
            }
        }
        return operations
    }

    private static func locate(_ hunk: Hunk, in current: [String], base: [String], currentEqualsBase: Bool) -> Int? {
        if currentEqualsBase { return min(hunk.oldStart, current.count) }
        if hunk.oldLines.isEmpty {
            let before = Array(hunk.before.suffix(2))
            let after = Array(hunk.after.prefix(2))
            guard !before.isEmpty || !after.isEmpty else { return nil }
            var matches: [Int] = []
            for index in 0...max(0, current.count - (before.count + after.count)) where index + before.count + after.count <= current.count {
                if Array(current[index..<(index + before.count)]) == before,
                   Array(current[(index + before.count)..<(index + before.count + after.count)]) == after {
                    matches.append(index + before.count)
                }
            }
            return matches.count == 1 ? matches[0] : nil
        }
        var matches: [Int] = []
        if hunk.oldLines.count <= current.count {
            for index in 0...(current.count - hunk.oldLines.count) where Array(current[index..<(index + hunk.oldLines.count)]) == hunk.oldLines {
                matches.append(index)
            }
        }
        if matches.count == 1 { return matches[0] }
        guard matches.count > 1 else { return nil }
        let contextual = matches.filter { index in
            let before = Array(current[max(0, index - hunk.before.count)..<index])
            let afterStart = index + hunk.oldLines.count
            let after = afterStart <= current.count ? Array(current[afterStart..<min(current.count, afterStart + hunk.after.count)]) : []
            return before == hunk.before && after == hunk.after
        }
        return contextual.count == 1 ? contextual[0] : nil
    }
}

public struct AgentReview: Equatable {
    public let base: String
    public let proposed: String
    public private(set) var current: String
    public private(set) var result: AgentEditResult

    public init(base: String, proposed: String, current: String) {
        self.base = base; self.proposed = proposed; self.current = current
        self.result = AgentEditMerger.merge(base: base, proposed: proposed, current: current)
    }

    public var hasChanges: Bool { proposed != base }
    public var conflicts: [AgentEditConflict] { result.conflicts }
    /// Recompute at approval time so edits made while the review is open are
    /// preserved instead of being overwritten by the earlier proposal.
    public func resolvedResult(current: String) -> AgentEditResult {
        AgentEditMerger.merge(base: base, proposed: proposed, current: current)
    }
    public mutating func apply() { current = result.text }
    public mutating func reject() { current = base }
}

public struct AgentWriteTargets: Equatable, Sendable {
    public let selected: URL
    public let references: [URL]
    public init(selected: URL, references: [URL]) {
        self.selected = selected.standardizedFileURL
        self.references = references.map(\.standardizedFileURL)
    }
    public func canEdit(_ url: URL) -> Bool { url.standardizedFileURL == selected }
    public var readOnlyFiles: [URL] { references }
}
