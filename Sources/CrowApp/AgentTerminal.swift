import AppKit
import SwiftUI
import SwiftTerm
import CrowCore

/// A terminal view that reports only user keystrokes to its runtime. Pasted
/// prefill uses SwiftTerm's direct send path, so it never looks like a submit.
final class CrowAgentTerminalView: LocalProcessTerminalView {
    weak var runtime: AgentTerminalRuntime?

    override func send(source: TerminalView, data: ArraySlice<UInt8>) {
        runtime?.observeInput(Array(data))
        super.send(source: source, data: data)
    }

    override func processTerminated(_ source: LocalProcess, exitCode: Int32?) {
        super.processTerminated(source, exitCode: exitCode)
        runtime?.processEnded(exitCode)
    }
}

@MainActor
final class AgentTerminalRuntime: ObservableObject {
    let recordID: UUID
    let cardID: UUID
    let itemID: Int?
    let provider: AgentProviderID
    let root: URL
    let workspace: URL
    let profileURL: URL
    let terminal = CrowAgentTerminalView(frame: .zero)

    @Published var record: AgentSessionRecord
    @Published var runActive = false
    @Published var submittedOnce = false
    @Published var statusText = "Ready"
    @Published var pendingReview: AgentReview?
    @Published var conflicts: [AgentEditConflict] = []
    @Published var canInsertJoinedPrompts = false
    @Published var errorText: String?
    @Published var references: [JoinedFile] = []

    weak var store: CrowStore?
    weak var manager: AgentSessionManager?

    var target: AgentTarget { AgentTarget(cardID: cardID, itemID: itemID) }

    private var pollTimer: Timer?
    private var prefillTimer: Timer?
    private var conversationTimer: Timer?
    private var conversationScan: Set<String> = []
    private var baselineAtSend = ""
    private var mergeBase = ""
    private var seenStaging = ""
    private var lastChange = Date.distantPast
    private var runStarted = Date.distantPast
    private var insertedBatch: [UUID] = []
    private var inputBuffer = ""
    private var isPasting = false
    private var didClose = false
    private var joinedStack: JoinStack
    private var stagedReferenceNames: [UUID: String]

    init(record: AgentSessionRecord, store: CrowStore, manager: AgentSessionManager, joins: JoinStack) {
        self.recordID = record.id
        self.cardID = record.cardID
        self.itemID = record.boardItemID
        self.provider = record.provider
        self.record = record
        self.store = store
        self.manager = manager
        self.joinedStack = joins
        let support = ProcessInfo.processInfo.environment["CROW_AGENT_STAGING_PATH"].map { URL(fileURLWithPath: $0) }
            ?? FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0].appendingPathComponent("Crow/agent-sessions")
        self.root = support.appendingPathComponent(record.id.uuidString)
        self.workspace = root.appendingPathComponent("workspace")
        self.profileURL = root.appendingPathComponent("isolation.sb")
        var names: [UUID: String] = [:]
        for item in joins.items {
            guard let file = item.file else { continue }
            names[file.id] = Self.safeFileName(file.name, fallback: file.url.lastPathComponent)
        }
        self.stagedReferenceNames = names
        terminal.runtime = self
        prepareStaging()
    }

    deinit {
        pollTimer?.invalidate()
        prefillTimer?.invalidate()
        conversationTimer?.invalidate()
    }

    private static func safeFileName(_ name: String, fallback: String) -> String {
        let cleaned = name.replacingOccurrences(of: "/", with: "-").trimmingCharacters(in: .whitespacesAndNewlines)
        return cleaned.isEmpty ? fallback : cleaned
    }

    private func prepareStaging() {
        do {
            try FileManager.default.createDirectory(at: workspace.appendingPathComponent("references"), withIntermediateDirectories: true)
            guard let store, let draft = store.agentDrafts[target] else { throw FileError.bookmarkUnavailable }
            try draft.text.write(to: workspace.appendingPathComponent("draft.md"), atomically: true, encoding: .utf8)
            try "# Crow agent session\n\nEdit only `draft.md`. Everything in `references/` is read-only context. Do not write outside this directory.\n"
                .write(to: workspace.appendingPathComponent("AGENTS.md"), atomically: true, encoding: .utf8)
            try buildSandboxProfile()
        } catch {
            errorText = "The agent workspace could not be prepared: \(error.localizedDescription)"
            statusText = "Unavailable"
        }
    }

    private func buildSandboxProfile() throws {
        guard let store, let card = store.card(id: cardID) else { throw FileError.bookmarkUnavailable }
        let original = card.url.resolvingSymlinksInPath().standardizedFileURL.path
        let references = (joinedStack.items.compactMap(\.file) + self.references).map { $0.url.resolvingSymlinksInPath().standardizedFileURL.path }
        let home = FileManager.default.homeDirectoryForCurrentUser.path
        func escape(_ value: String) -> String { value.replacingOccurrences(of: "\"", with: "\\\"") }
        var rules: [String] = [
            "(version 1)",
            "(allow default)",
            "(deny file-read* (literal \"\(escape(original))\"))",
            "(deny file-write* (literal \"\(escape(original))\"))"
        ]
        for reference in references {
            rules.append("(deny file-write* (literal \"\(escape(reference))\"))")
        }
        // The provider may write its own session data, but not arbitrary files
        // outside this session's staging workspace.
        rules.append("(deny file-write*)")
        rules.append("(allow file-write* (subpath \"\(escape(workspace.path))\"))")
        for writable in [
            "\(home)/.codex", "\(home)/.local/share/opencode", "\(home)/.local/state/opencode",
            "\(home)/.cache/opencode", "\(home)/.config/opencode",
            "\(home)/Library/Application Support/opencode", "\(home)/Library/Caches",
            "\(home)/Library/Logs", NSTemporaryDirectory(), "/private/tmp", "/dev"
        ] {
            rules.append("(allow file-write* (subpath \"\(escape(writable))\"))")
        }
        try rules.joined(separator: "\n").write(to: profileURL, atomically: true, encoding: .utf8)

        // Stage read-only references for the provider, never the originals.
        let referencesDirectory = workspace.appendingPathComponent("references")
        for file in joinedStack.items.compactMap(\.file) + self.references {
            guard let stagedName = stagedReferenceNames[file.id] else { continue }
            let target = referencesDirectory.appendingPathComponent(stagedName)
            let access = file.url.startAccessingSecurityScopedResource()
            defer { if access { file.url.stopAccessingSecurityScopedResource() } }
            if let data = try? Data(contentsOf: file.url) {
                try? data.write(to: target, options: .atomic)
            }
        }
    }

    /// Re-read the card's joins when the panel is reopened. Newly joined
    /// prompts are inserted only when the provider input is empty; otherwise
    /// the explicit Insert joined prompts action remains available.
    func updateJoins(_ stack: JoinStack) {
        joinedStack = stack
        var names: [UUID: String] = [:]
        for item in stack.items {
            guard let file = item.file else { continue }
            names[file.id] = Self.safeFileName(file.name, fallback: file.url.lastPathComponent)
        }
        stagedReferenceNames = names
        try? buildSandboxProfile()
        if stack.items.isEmpty { return }
        if inputBuffer.isEmpty, !runActive {
            insertJoinedPrompts()
        } else {
            canInsertJoinedPrompts = true
        }
    }

    var prefillText: String {
        var blocks = joinedStack.items.map { item in
            switch item {
            case .prompt(let prompt):
                return prompt.text
            case .file(let file):
                let name = stagedReferenceNames[file.id] ?? file.name
                let url = workspace.appendingPathComponent("references").appendingPathComponent(name)
                return "[\(file.name)](\(url.absoluteString))"
            }
        }
        blocks += references.map { file -> String in
            let name = stagedReferenceNames[file.id] ?? file.name
            let url = workspace.appendingPathComponent("references").appendingPathComponent(name)
            return "[\(file.name)](\(url.absoluteString))"
        }
        return blocks.joined(separator: "\n\n")
    }

    func addReference(_ file: JoinedFile) {
        references.append(file)
        let name = Self.safeFileName(file.name, fallback: file.url.lastPathComponent)
        stagedReferenceNames[file.id] = name
        let target = workspace.appendingPathComponent("references").appendingPathComponent(name)
        let access = file.url.startAccessingSecurityScopedResource()
        defer { if access { file.url.stopAccessingSecurityScopedResource() } }
        if let data = try? Data(contentsOf: file.url) { try? data.write(to: target, options: .atomic) }
        try? buildSandboxProfile()
        canInsertJoinedPrompts = true
        refreshSoon()
    }

    func removeReference(_ id: UUID) {
        references.removeAll { $0.id == id }
        try? buildSandboxProfile()
        refreshSoon()
    }

    func buildSandboxProfileForCurrentReferences() {
        try? buildSandboxProfile()
    }

    private func refreshSoon() {
        DispatchQueue.main.async { [weak self] in self?.objectWillChange.send() }
    }

    func start() {
        guard errorText == nil else { return }
        let launch = AgentProviderCatalog.launch(
            for: record.provider,
            conversationID: record.conversationID,
            resume: record.conversationID != nil && providerCanResume
        )
        conversationScan = Self.codexSessionFiles()
        let environment = ProcessInfo.processInfo.environment
        var path = environment["PATH"] ?? ""
        for prefix in ["/opt/homebrew/bin", "/usr/local/bin"] where !path.split(separator: ":").map(String.init).contains(prefix) {
            path = path.isEmpty ? prefix : prefix + ":" + path
        }
        var env = environment
        env["PATH"] = path
        env["TERM"] = "xterm-256color"
        let envList = env.map { "\($0.key)=\($0.value)" }
        terminal.startProcess(
            executable: "/usr/bin/sandbox-exec",
            args: ["-f", profileURL.path, launch.executable] + launch.arguments,
            environment: envList,
            currentDirectory: workspace.path
        )
        statusText = launch.executable
        startPolling()
        startConversationDetection()
        schedulePrefill()
    }

    private var providerCanResume: Bool { record.provider == .codex || record.provider == .opencode || record.provider == .claude }

    private func schedulePrefill() {
        let plan = AgentPrefill.plan(joins: joinedStack, isNewSession: record.conversationID == nil, inputIsEmpty: inputBuffer.isEmpty)
        switch plan {
        case .prefill(let text, let ids):
            prefillTimer = Timer.scheduledTimer(withTimeInterval: 1.6, repeats: false) { [weak self] _ in
                Task { @MainActor in self?.insert(text: text, ids: ids) }
            }
        case .offerInsert:
            canInsertJoinedPrompts = true
        case .none:
            break
        }
    }

    func insertJoinedPrompts() {
        let plan = AgentPrefill.plan(joins: joinedStack, isNewSession: false, inputIsEmpty: inputBuffer.isEmpty)
        guard case .prefill(let text, let ids) = plan else { return }
        insert(text: text, ids: ids)
    }

    private func insert(text: String, ids: [UUID]) {
        guard runActive == false else { return }
        terminal.send(txt: "\u{1B}[200~\(text)\u{1B}[201~")
        inputBuffer += text
        insertedBatch.append(contentsOf: ids)
        canInsertJoinedPrompts = false
        statusText = "Prompt ready — edit, then Send"
    }

    func observeInput(_ bytes: [UInt8]) {
        var index = 0
        while index < bytes.count {
            let byte = bytes[index]
            if byte == 0x1B && index + 1 < bytes.count && bytes[index + 1] == 0x5B { // CSI sequence
                var end = index + 2
                while end < bytes.count, !(0x40...0x7E).contains(bytes[end]) { end += 1 }
                if end < bytes.count, bytes[end] == 0x7E, bytes[(index + 2)..<end].starts(with: Array("200".utf8)) { isPasting = true }
                if end < bytes.count, bytes[end] == 0x7E, bytes[(index + 2)..<end].starts(with: Array("201".utf8)) { isPasting = false }
                index = min(bytes.count, end + 1)
                continue
            }
            if isPasting { index += 1; continue }
            switch byte {
            case 0x0D, 0x0A:
                if !inputBuffer.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { submit() }
            case 0x7F, 0x08:
                if !inputBuffer.isEmpty { inputBuffer.removeLast() }
            case 0x20...0x7E:
                if let scalar = String(bytes: [byte], encoding: .utf8) { inputBuffer.append(scalar) }
            default:
                break
            }
            index += 1
        }
    }

    private func submit() {
        guard let store, let manager else { return }
        guard manager.beginRun(cardID: cardID, itemID: itemID) else {
            store.error = "A run is already active for this card."
            return
        }
        baselineAtSend = store.agentDrafts[target]?.text ?? ""
        mergeBase = baselineAtSend
        seenStaging = baselineAtSend
        lastChange = Date()
        runStarted = Date()
        runActive = true
        statusText = "Working…"
        record.status = .running
        store.workspace.updateAgentSession(record)
        store.persist()
        try? baselineAtSend.write(to: workspace.appendingPathComponent("draft.md"), atomically: true, encoding: .utf8)
        if record.provider == .codex, record.conversationID == nil {
            startConversationDetection()
        }
        if !insertedBatch.isEmpty {
            store.workspace.consumeJoins(cardID: cardID, itemID: itemID, ids: insertedBatch)
            insertedBatch = []
            store.persist()
        }
        inputBuffer = ""
        manager.refresh()
    }

    private func startPolling() {
        pollTimer?.invalidate()
        pollTimer = Timer.scheduledTimer(withTimeInterval: 0.45, repeats: true) { [weak self] _ in
            Task { @MainActor in self?.pollStaging() }
        }
    }

    private func pollStaging() {
        guard runActive, let store else { return }
        let draftURL = workspace.appendingPathComponent("draft.md")
        guard let text = try? String(contentsOf: draftURL, encoding: .utf8) else { return }
        if text != seenStaging {
            seenStaging = text
            lastChange = Date()
            apply(proposed: text, store: store)
        }
        let now = Date()
        if now.timeIntervalSince(lastChange) > 3.0, now.timeIntervalSince(runStarted) > 2.0 {
            if text != baselineAtSend { finishRun(message: pendingReview == nil ? "Result applied" : "Review ready") }
            else if now.timeIntervalSince(runStarted) > 40 { finishRun(message: "No file changes") }
        }
    }

    private func apply(proposed: String, store: CrowStore) {
        guard var draft = store.agentDrafts[target] else { return }
        if record.editMode == .review {
            pendingReview = AgentReview(base: mergeBase, proposed: proposed, current: draft.text)
            conflicts = pendingReview?.conflicts ?? []
            statusText = "Review changes"
            return
        }
        let result = AgentEditMerger.merge(base: mergeBase, proposed: proposed, current: draft.text)
        if result.appliedCount > 0 {
            store.applyAgentDraft(cardID: cardID, itemID: itemID, text: result.text)
            draft = store.agentDrafts[target] ?? draft
        }
        conflicts = result.conflicts
        mergeBase = proposed
        statusText = result.conflicts.isEmpty ? "Applied to Crow draft" : "Conflict — review"
        if !result.conflicts.isEmpty {
            store.announce("An agent edit conflicts with your current draft.")
        }
    }

    func applyReview() {
        guard let review = pendingReview, let store else { return }
        let result = review.resolvedResult(current: store.agentDrafts[target]?.text ?? "")
        store.applyAgentDraft(cardID: cardID, itemID: itemID, text: result.text)
        conflicts = result.conflicts
        mergeBase = review.proposed
        pendingReview = nil
        statusText = review.conflicts.isEmpty ? "Applied to Crow draft" : "Conflict — review"
    }

    func rejectReview() {
        pendingReview = nil
        conflicts = []
        statusText = "Changes rejected"
    }

    func undoAgentEdit() {
        guard let store else { return }
        store.undoAgentDraft(cardID: cardID, itemID: itemID)
    }

    @discardableResult
    func save() -> Bool {
        guard let store else { return false }
        if store.saveAgentDraft(cardID: cardID, itemID: itemID) {
            statusText = "Saved"
            return true
        }
        if let error = store.error { errorText = error }
        return false
    }

    func finishRun(message: String) {
        guard runActive else { return }
        runActive = false
        record.status = .idle
        store?.workspace.updateAgentSession(record)
        store?.persist()
        if statusText == "Working…" || statusText == "" { statusText = message }
        manager?.finishRun(cardID: cardID, itemID: itemID)
    }

    func processEnded(_ exitCode: Int32?) {
        finishRun(message: exitCode == 0 ? "Session ended" : "Provider exited")
        if exitCode != 0, !didClose { errorText = "The provider exited with code \(exitCode ?? -1)." }
    }

    func stop() {
        didClose = true
        pollTimer?.invalidate(); prefillTimer?.invalidate(); conversationTimer?.invalidate()
        terminal.terminate()
        if runActive {
            runActive = false
            record.status = .interrupted
            store?.workspace.updateAgentSession(record)
            store?.persist()
            manager?.finishRun(cardID: cardID, itemID: itemID)
        }
        statusText = "Stopped"
    }

    // MARK: Codex conversation identity

    private static func codexSessionFiles() -> Set<String> {
        let home = ProcessInfo.processInfo.environment["CODEX_HOME"].map { URL(fileURLWithPath: $0) }
            ?? FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent(".codex")
        let root = home.appendingPathComponent("sessions")
        guard let enumerator = FileManager.default.enumerator(at: root, includingPropertiesForKeys: [.isRegularFileKey, .contentModificationDateKey]) else { return [] }
        var files = Set<String>()
        for case let url as URL in enumerator where url.pathExtension == "jsonl" { files.insert(url.path) }
        return files
    }

    static func newestCodexSession(in root: URL, after start: Date, cwd: URL) -> String? {
        guard let enumerator = FileManager.default.enumerator(at: root, includingPropertiesForKeys: [.contentModificationDateKey]) else { return nil }
        var found: (Date, String)?
        for case let url as URL in enumerator where url.pathExtension == "jsonl" {
            guard let values = try? url.resourceValues(forKeys: [.contentModificationDateKey]),
                  let date = values.contentModificationDate, date >= start else { continue }
            guard let handle = FileHandle(forReadingAtPath: url.path),
                  let data = try? handle.read(upToCount: 16_384),
                  let text = String(data: data, encoding: .utf8),
                  text.contains(cwd.path),
                  let range = text.range(of: "\"id\":\"") else { continue }
            let tail = text[range.upperBound...]
            guard let end = tail.firstIndex(of: "\"") else { continue }
            let id = String(tail[..<end])
            if found == nil || date > found!.0 { found = (date, id) }
        }
        return found?.1
    }

    private func startConversationDetection() {
        guard record.provider == .codex, record.conversationID == nil else { return }
        conversationTimer?.invalidate()
        var attempts = 0
        conversationTimer = Timer.scheduledTimer(withTimeInterval: 0.5, repeats: true) { [weak self] timer in
            Task { @MainActor in
                guard let self else { timer.invalidate(); return }
                attempts += 1
                self.detectCodexConversation()
                if self.record.conversationID != nil || attempts > 140 { timer.invalidate() }
            }
        }
    }


    private func detectCodexConversation() {
        let files = Self.codexSessionFiles().subtracting(conversationScan)
        let candidates = files.compactMap { path -> (String, Date)? in
            guard let handle = FileHandle(forReadingAtPath: path) else { return nil }
            defer { try? handle.close() }
            let data = handle.readData(ofLength: 16_384)
            guard let line = String(data: data, encoding: .utf8)?.split(separator: "\n").first,
                  let json = try? JSONSerialization.jsonObject(with: Data(line.utf8)) as? [String: Any],
                  let payload = json["payload"] as? [String: Any],
                  (payload["cwd"] as? String) == workspace.path,
                  let id = (payload["id"] as? String) ?? (payload["session_id"] as? String) else { return nil }
            let date = (try? FileManager.default.attributesOfItem(atPath: path)[.modificationDate] as? Date) ?? Date.distantPast
            return (id, date)
        }
        guard let (id, _) = candidates.max(by: { $0.1 < $1.1 }) else { return }
        record.conversationID = id
        store?.workspace.updateAgentSession(record)
        store?.persist()
    }
}

@MainActor
final class AgentSessionManager: ObservableObject {
    @Published private(set) var revision = 0
    @Published var presentedSessionID: UUID?
    @Published private(set) var capabilities: [AgentProviderCapability] = []
    private(set) var runtimes: [UUID: AgentTerminalRuntime] = [:]
    private var runs = AgentRunRegistry()
    private weak var store: CrowStore?

    init() {
        capabilities = AgentProviderCatalog.capabilities()
    }

    func attach(_ store: CrowStore) {
        guard self.store !== store else { return }
        self.store = store
        store.agentManager = self
        capabilities = AgentProviderCatalog.capabilities()
        var changed = false
        for key in store.workspace.agentSessionsByCard.keys {
            guard var sessions = store.workspace.agentSessionsByCard[key] else { continue }
            for index in sessions.indices where sessions[index].status == .running {
                sessions[index].status = .interrupted
                changed = true
            }
            store.workspace.agentSessionsByCard[key] = sessions
        }
        if changed { store.persist() }
    }

    var availableProviders: [AgentProviderCapability] { capabilities.filter(\.isAvailable) }
    var runningCount: Int { runs.activeTargetKeys.count }
    var hasActiveRuns: Bool { !runs.activeTargetKeys.isEmpty }
    func isRunning(cardID: UUID) -> Bool {
        runtimes.values.contains { $0.cardID == cardID && $0.runActive }
    }

    func refresh() { revision += 1 }

    private func stagingWorkspace(recordID: UUID) -> URL {
        let support = ProcessInfo.processInfo.environment["CROW_AGENT_STAGING_PATH"].map { URL(fileURLWithPath: $0) }
            ?? FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0].appendingPathComponent("Crow/agent-sessions")
        return support.appendingPathComponent(recordID.uuidString).appendingPathComponent("workspace")
    }

    func runtime(cardID: UUID, itemID: Int? = nil) -> AgentTerminalRuntime? {
        guard let store else { return nil }
        guard let record = store.workspace.activeAgentSession(cardID: cardID, itemID: itemID) else { return nil }
        return runtimes[record.id]
    }

    func runtime(sessionID: UUID) -> AgentTerminalRuntime? { runtimes[sessionID] }

    @discardableResult
    func openSession(cardID: UUID, itemID: Int? = nil, provider: AgentProviderID? = nil) -> AgentTerminalRuntime? {
        guard let store else { return nil }
        if let reason = store.agentDisabledReason(cardID: cardID) {
            store.error = reason
            return nil
        }
        let selected = provider ?? store.workspace.defaultAgentProvider
        guard capabilities.first(where: { $0.provider == selected })?.isAvailable == true else {
            let reason = capabilities.first(where: { $0.provider == selected })?.unavailableReason ?? "That provider is unavailable."
            store.error = reason
            return nil
        }
        let record: AgentSessionRecord
        if let active = store.workspace.activeAgentSession(cardID: cardID, itemID: itemID) {
            record = active
        } else if let existing = store.workspace.agentSessions(cardID: cardID, itemID: itemID).first {
            record = existing
            store.workspace.setActiveAgentSession(cardID: cardID, itemID: itemID, id: existing.id)
        } else {
            record = store.workspace.newAgentSession(
                cardID: cardID,
                itemID: itemID,
                provider: selected,
                conversationID: selected == .opencode ? "ses_" + UUID().uuidString.replacingOccurrences(of: "-", with: "").lowercased() : nil,
                title: itemID.flatMap { store.agentTaskTitle(cardID: cardID, itemID: $0) } ?? "Agent session"
            )
        }
        if let recordCapability = capabilities.first(where: { $0.provider == record.provider }), !recordCapability.isAvailable {
            store.error = recordCapability.unavailableReason
            return nil
        }
        var resumedRecord = record
        if resumedRecord.provider == .codex, resumedRecord.conversationID == nil {
            let cwd = stagingWorkspace(recordID: resumedRecord.id)
            let root = (ProcessInfo.processInfo.environment["CODEX_HOME"].map { URL(fileURLWithPath: $0) } ?? FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent(".codex")).appendingPathComponent("sessions")
            if let existing = AgentTerminalRuntime.newestCodexSession(in: root, after: .distantPast, cwd: cwd) {
                resumedRecord.conversationID = existing
                store.workspace.updateAgentSession(resumedRecord)
                store.persist()
            }
        }
        if let runtime = runtimes[record.id] {
            runtime.updateJoins(store.workspace.joins(cardID: cardID, itemID: itemID))
            presentedSessionID = record.id
            return runtime
        }
        guard store.beginAgentDraft(cardID: cardID, itemID: itemID) else {
            store.error = "The card could not be prepared for an agent session."
            return nil
        }
        var adjusted = resumedRecord
        if adjusted.conversationID == nil { adjusted.provider = selected }
        let runtime = AgentTerminalRuntime(record: adjusted, store: store, manager: self, joins: store.workspace.joins(cardID: cardID, itemID: itemID))
        runtimes[record.id] = runtime
        store.workspace.updateAgentSession(adjusted)
        store.persist()
        presentedSessionID = record.id
        runtime.start()
        refresh()
        return runtime
    }

    @discardableResult
    func newSession(cardID: UUID, itemID: Int? = nil, provider: AgentProviderID) -> AgentTerminalRuntime? {
        guard let store else { return nil }
        guard !runs.isActive(cardID: cardID, itemID: itemID) else {
            store.error = "Stop the active run before starting a new conversation on this card."
            return nil
        }
        guard let capability = capabilities.first(where: { $0.provider == provider }), capability.isAvailable else {
            store.error = capabilities.first(where: { $0.provider == provider })?.unavailableReason ?? "That provider is unavailable."
            return nil
        }
        guard store.beginAgentDraft(cardID: cardID, itemID: itemID) else { return nil }
        let conversation = provider == .opencode ? "ses_" + UUID().uuidString.replacingOccurrences(of: "-", with: "").lowercased() : nil
        let record = store.workspace.newAgentSession(cardID: cardID, provider: provider, conversationID: conversation)
        store.persist()
        let runtime = AgentTerminalRuntime(record: record, store: store, manager: self, joins: store.workspace.joins(cardID: cardID, itemID: itemID))
        runtimes[record.id] = runtime
        presentedSessionID = record.id
        runtime.start()
        refresh()
        return runtime
    }

    @discardableResult
    func resume(record: AgentSessionRecord) -> AgentTerminalRuntime? {
        guard let store else { return nil }
        guard !runs.isActive(cardID: record.cardID, itemID: record.boardItemID) else {
            store.error = "Stop the active run before reopening another conversation on this card."
            return nil
        }
        guard let capability = capabilities.first(where: { $0.provider == record.provider }), capability.isAvailable else {
            store.error = capabilities.first(where: { $0.provider == record.provider })?.unavailableReason ?? "That provider is unavailable."
            return nil
        }
        if let runtime = runtimes[record.id] {
            runtime.updateJoins(store.workspace.joins(cardID: record.cardID, itemID: record.boardItemID))
            store.workspace.setActiveAgentSession(cardID: record.cardID, itemID: record.boardItemID, id: record.id)
            store.persist()
            presentedSessionID = record.id
            return runtime
        }
        guard store.beginAgentDraft(cardID: record.cardID, itemID: record.boardItemID) else { return nil }
        let runtime = AgentTerminalRuntime(record: record, store: store, manager: self, joins: store.workspace.joins(cardID: record.cardID, itemID: record.boardItemID))
        runtimes[record.id] = runtime
        store.workspace.setActiveAgentSession(cardID: record.cardID, itemID: record.boardItemID, id: record.id)
        store.persist()
        presentedSessionID = record.id
        runtime.start()
        refresh()
        return runtime
    }

    func closePanel() { presentedSessionID = nil; refresh() }

    @discardableResult
    func savePresented() -> Bool {
        guard let id = presentedSessionID, let runtime = runtimes[id] else { return false }
        return runtime.save()
    }

    func switchProvider(_ provider: AgentProviderID, runtime: AgentTerminalRuntime) {
        guard !runtime.runActive, !runtime.submittedOnce else {
            store?.error = "The provider can be switched only before the first message is sent."
            return
        }
        guard let capability = capabilities.first(where: { $0.provider == provider }), capability.isAvailable else {
            store?.error = capabilities.first(where: { $0.provider == provider })?.unavailableReason ?? "That provider is unavailable."
            return
        }
        runtime.stop()
        runtimes.removeValue(forKey: runtime.recordID)
        var record = runtime.record
        record.provider = provider
        record.conversationID = provider == .opencode ? "ses_" + UUID().uuidString.replacingOccurrences(of: "-", with: "").lowercased() : nil
        store?.workspace.updateAgentSession(record)
        store?.persist()
        let replacement = AgentTerminalRuntime(record: record, store: store!, manager: self, joins: store?.workspace.joins(cardID: record.cardID, itemID: record.boardItemID) ?? JoinStack())
        runtimes[record.id] = replacement
        presentedSessionID = record.id
        replacement.start()
        refresh()
    }

    func addReference(to runtime: AgentTerminalRuntime) {
        let panel = NSOpenPanel()
        panel.allowsMultipleSelection = false
        panel.canChooseDirectories = false
        panel.allowedContentTypes = [.init(filenameExtension: "md") ?? .plainText]
        panel.prompt = "Add Reference"
        guard panel.runModal() == .OK, let url = panel.url else { return }
        let reference = JoinedFile(name: url.deletingPathExtension().lastPathComponent, path: url.path)
        runtime.addReference(reference)
        refresh()
    }

    func removeReference(_ id: UUID, from runtime: AgentTerminalRuntime) {
        runtime.removeReference(id)
        refresh()
    }

    func beginRun(cardID: UUID, itemID: Int? = nil) -> Bool {
        let began = runs.begin(cardID: cardID, itemID: itemID)
        if began { refresh() }
        return began
    }

    func finishRun(cardID: UUID, itemID: Int? = nil) {
        runs.finish(cardID: cardID, itemID: itemID)
        refresh()
    }

    func stopAll() {
        for runtime in runtimes.values { runtime.stop() }
        runs.stopAll()
        refresh()
    }

    func removeCard(_ cardID: UUID) {
        let targets = runtimes.values.filter { $0.cardID == cardID }
        for runtime in targets {
            runtime.stop()
            runtimes.removeValue(forKey: runtime.recordID)
        }
        for itemID in Set(targets.compactMap(\.itemID)) { runs.finish(cardID: cardID, itemID: itemID) }
        runs.finish(cardID: cardID)
        if let presentedSessionID, !runtimes.keys.contains(presentedSessionID) { self.presentedSessionID = nil }
        refresh()
    }

    func sessionHistory(cardID: UUID, itemID: Int? = nil) -> [AgentSessionRecord] {
        store?.workspace.agentSessions(cardID: cardID, itemID: itemID) ?? []
    }

    func setEditMode(_ mode: AgentEditMode, runtime: AgentTerminalRuntime) {
        var record = runtime.record
        record.editMode = mode
        runtime.record = record
        store?.workspace.updateAgentSession(record)
        store?.persist()
        refresh()
    }
}

struct AgentTerminalRepresentable: NSViewRepresentable {
    let terminal: CrowAgentTerminalView
    func makeNSView(context: Context) -> CrowAgentTerminalView { terminal }
    func updateNSView(_ nsView: CrowAgentTerminalView, context: Context) {}
}
