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
protocol AgentProcessDriver: AnyObject {
    var isRunning: Bool { get }
    func start(launch: AgentProviderLaunch, profile: URL, environment: [String], directory: URL)
    func send(_ text: String)
    func terminate()
}

@MainActor
final class SwiftTermAgentProcessDriver: AgentProcessDriver {
    private let terminal: CrowAgentTerminalView

    init(terminal: CrowAgentTerminalView) { self.terminal = terminal }

    var isRunning: Bool { terminal.process?.running == true }

    func start(launch: AgentProviderLaunch, profile: URL, environment: [String], directory: URL) {
        terminal.startProcess(
            executable: "/usr/bin/sandbox-exec",
            args: ["-f", profile.path, launch.executable] + launch.arguments,
            environment: environment,
            currentDirectory: directory.path
        )
    }

    func send(_ text: String) { terminal.send(txt: text) }
    func terminate() { terminal.terminate() }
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
    private let driver: AgentProcessDriver

    @Published var record: AgentSessionRecord
    @Published var runActive = false
    @Published var submittedOnce = false
    @Published var statusText = "Ready"
    @Published var pendingReview: AgentReview?
    @Published var conflicts: [AgentEditConflict] = []
    @Published var canInsertJoinedPrompts = false
    @Published var insertionNotice: String?
    @Published var errorText: String?
    @Published var references: [JoinedFile] = []
    @Published private(set) var processState: AgentProcessState = .idle

    private(set) var lifecycle = AgentProcessLifecycle()
    var processGeneration: Int { lifecycle.generation }
    var readinessDelay: TimeInterval = 0.35

    weak var store: CrowStore?
    weak var manager: AgentSessionManager?

    var target: AgentTarget { AgentTarget(cardID: cardID, itemID: itemID) }
    var needsRecovery: Bool { processState.needsRecovery }
    var recoveryMessage: String? {
        switch processState {
        case .exited(let code):
            if let code, code != 0 {
                return "The provider exited with code \(code). Retry to resume this conversation or start a new session."
            }
            return "The provider session ended. Retry to resume this conversation or start a new session."
        case .failed(let reason):
            return "\(reason) Retry or start a new session."
        default:
            return nil
        }
    }

    var hasPendingJoinedPrompts: Bool {
        joinedStack.items.contains { !insertedJoinIDs.contains($0.id) }
    }

    private var pollTimer: Timer?
    private var prefillTimer: Timer?
    private var readinessTimer: Timer?
    private var conversationTimer: Timer?
    private var conversationScan: Set<String> = []
    private var baselineAtSend = ""
    private var mergeBase = ""
    private var seenStaging = ""
    private var lastChange = Date.distantPast
    private var runStarted = Date.distantPast
    private var insertedBatch: [UUID] = []
    private var insertedJoinIDs: Set<UUID> = []
    private var inputBuffer = ""
    private var isPasting = false
    private var didClose = false
    private var joinedStack: JoinStack
    private var stagedReferenceNames: [UUID: String]

    init(
        record: AgentSessionRecord,
        store: CrowStore,
        manager: AgentSessionManager,
        joins: JoinStack,
        supportRoot: URL? = nil,
        driver: AgentProcessDriver? = nil
    ) {
        self.recordID = record.id
        self.cardID = record.cardID
        self.itemID = record.boardItemID
        self.provider = record.provider
        self.record = record
        self.store = store
        self.manager = manager
        self.joinedStack = joins
        let support = supportRoot
            ?? ProcessInfo.processInfo.environment["CROW_AGENT_STAGING_PATH"].map { URL(fileURLWithPath: $0) }
            ?? FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0].appendingPathComponent("Crow/agent-sessions")
        self.root = support.appendingPathComponent(record.id.uuidString)
        self.workspace = root.appendingPathComponent("workspace")
        self.profileURL = root.appendingPathComponent("isolation.sb")
        self.driver = driver ?? SwiftTermAgentProcessDriver(terminal: terminal)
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
        readinessTimer?.invalidate()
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
    /// prompts are inserted only when the provider is ready and its input is
    /// empty; otherwise the explicit Insert joined prompts action remains
    /// available with the current reason.
    func updateJoins(_ stack: JoinStack) {
        joinedStack = stack
        var names: [UUID: String] = [:]
        for item in stack.items {
            guard let file = item.file else { continue }
            names[file.id] = Self.safeFileName(file.name, fallback: file.url.lastPathComponent)
        }
        stagedReferenceNames = names
        try? buildSandboxProfile()
        refreshInsertionAvailability()
        guard hasPendingJoinedPrompts, processState == .ready, inputBuffer.isEmpty, !runActive else { return }
        autoInsertPendingJoins()
    }

    private var targetTitle: String {
        store?.agentDisplayTitle(cardID: cardID, itemID: itemID) ?? ""
    }

    private func insertionPlan() -> AgentInsertionPlan {
        AgentInsertion.plan(
            joins: joinedStack,
            title: targetTitle,
            insertedIDs: insertedJoinIDs,
            state: processState
        )
    }

    private func refreshInsertionAvailability() {
        let plan = insertionPlan()
        canInsertJoinedPrompts = plan.isAvailable
        insertionNotice = hasPendingJoinedPrompts ? plan.unavailableReason : nil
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
        refreshInsertionAvailability()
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
        guard errorText == nil, !didClose, processState == .idle || processState.needsRecovery else { return }
        lifecycle.beginStart()
        processState = lifecycle.state
        let generation = lifecycle.generation
        resetProcessBookkeeping()
        refreshInsertionAvailability()
        let launch = AgentProviderCatalog.launch(
            for: record.provider,
            conversationID: record.conversationID,
            resume: record.conversationID != nil && providerCanResume
        )
        conversationScan = Self.codexSessionFiles()
        var env = ProcessInfo.processInfo.environment
        var path = env["PATH"] ?? ""
        for prefix in ["/opt/homebrew/bin", "/usr/local/bin"] where !path.split(separator: ":").map(String.init).contains(prefix) {
            path = path.isEmpty ? prefix : prefix + ":" + path
        }
        env["PATH"] = path
        env["TERM"] = "xterm-256color"
        let envList = env.map { "\($0.key)=\($0.value)" }
        statusText = "Starting \(record.provider.title)…"
        driver.start(launch: launch, profile: profileURL, environment: envList, directory: workspace)
        startPolling(generation: generation)
        startConversationDetection(generation: generation)
        scheduleReadiness(generation: generation)
    }

    private func resetProcessBookkeeping() {
        pollTimer?.invalidate()
        prefillTimer?.invalidate()
        readinessTimer?.invalidate()
        conversationTimer?.invalidate()
        insertedBatch = []
        insertedJoinIDs = []
        inputBuffer = ""
        isPasting = false
        canInsertJoinedPrompts = false
        insertionNotice = nil
        errorText = nil
        didClose = false
        runActive = false
        if record.status != .idle {
            record.status = .idle
            store?.workspace.updateAgentSession(record)
            store?.persist()
        }
    }

    private var providerCanResume: Bool { record.provider == .codex || record.provider == .opencode || record.provider == .claude }

    private func scheduleReadiness(generation: Int) {
        readinessTimer?.invalidate()
        readinessTimer = Timer.scheduledTimer(withTimeInterval: readinessDelay, repeats: false) { [weak self] _ in
            Task { @MainActor in self?.confirmReady(generation: generation) }
        }
    }

    func confirmReady(generation: Int) {
        guard generation == lifecycle.generation else { return }
        guard driver.isRunning else {
            failProcess(generation: generation, reason: "The \(record.provider.title) process stopped before it was ready.")
            return
        }
        guard lifecycle.markReady(generation: generation) else { return }
        processState = lifecycle.state
        statusText = "Ready"
        refreshInsertionAvailability()
        schedulePrefill(generation: generation)
    }

    private func schedulePrefill(generation: Int) {
        guard generation == lifecycle.generation, processState == .ready else { return }
        guard inputBuffer.isEmpty, case .insert(let text, let ids) = insertionPlan() else { return }
        prefillTimer = Timer.scheduledTimer(withTimeInterval: 1.6, repeats: false) { [weak self] _ in
            Task { @MainActor in
                _ = self?.deliver(text, ids: ids, generation: generation)
            }
        }
    }

    private func autoInsertPendingJoins() {
        guard case .insert(let text, let ids) = insertionPlan() else { return }
        _ = deliver(text, ids: ids, generation: lifecycle.generation)
    }

    func insertJoinedPrompts() {
        let plan = insertionPlan()
        switch plan {
        case .insert(let text, let ids):
            _ = deliver(text, ids: ids, generation: lifecycle.generation)
        case .unavailable(let reason):
            insertionNotice = reason
            canInsertJoinedPrompts = false
            statusText = reason
        }
    }

    @discardableResult
    private func deliver(_ text: String, ids: [UUID], generation: Int) -> Bool {
        guard generation == lifecycle.generation, processState == .ready, !runActive, driver.isRunning else {
            failProcess(generation: generation, reason: "The provider is not accepting composer input. Retry before inserting joined prompts.")
            return false
        }
        driver.send("\u{1B}[200~\(text)\u{1B}[201~")
        guard driver.isRunning else {
            failProcess(generation: generation, reason: "The provider stopped while joined prompts were being inserted.")
            return false
        }
        inputBuffer += text
        insertedBatch.append(contentsOf: ids)
        insertedJoinIDs.formUnion(ids)
        statusText = "Prompt ready — edit, then Send"
        refreshInsertionAvailability()
        return true
    }

    private func failProcess(generation: Int, reason: String) {
        guard lifecycle.fail(generation: generation, reason: reason) else { return }
        processState = lifecycle.state
        canInsertJoinedPrompts = false
        insertionNotice = reason
        errorText = reason
        statusText = "Provider unavailable"
        finishRun(message: "Provider unavailable")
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
        guard let store, let manager, !runActive, processState == .ready else { return }
        guard manager.beginRun(cardID: cardID, itemID: itemID) else {
            store.error = "A run is already active for this card."
            return
        }
        lifecycle.beginRun()
        processState = lifecycle.state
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
            startConversationDetection(generation: lifecycle.generation)
        }
        if !insertedBatch.isEmpty {
            let consumedIDs = insertedBatch
            store.workspace.consumeJoins(cardID: cardID, itemID: itemID, ids: consumedIDs)
            joinedStack.consume(consumedIDs)
            insertedJoinIDs.subtract(consumedIDs)
            insertedBatch = []
            store.persist()
        }
        inputBuffer = ""
        refreshInsertionAvailability()
        manager.refresh()
    }

    private func startPolling(generation: Int) {
        pollTimer?.invalidate()
        pollTimer = Timer.scheduledTimer(withTimeInterval: 0.45, repeats: true) { [weak self] _ in
            Task { @MainActor in
                guard let self, generation == self.lifecycle.generation else { return }
                self.pollStaging()
            }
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
        lifecycle.finishRun()
        processState = lifecycle.state
        record.status = .idle
        store?.workspace.updateAgentSession(record)
        store?.persist()
        if statusText == "Working…" || statusText == "" { statusText = message }
        refreshInsertionAvailability()
        manager?.finishRun(cardID: cardID, itemID: itemID)
    }

    func processEnded(_ exitCode: Int32?) {
        processEnded(exitCode, generation: lifecycle.generation)
    }

    /// A late callback from a terminated process is ignored because its
    /// generation no longer matches the current process.
    func processEnded(_ exitCode: Int32?, generation: Int) {
        guard lifecycle.end(generation: generation, code: exitCode) else { return }
        guard manager?.isCurrent(self) != false else { return }
        processState = lifecycle.state
        finishRun(message: exitCode == 0 ? "Session ended" : "Provider exited")
        canInsertJoinedPrompts = false
        insertionNotice = processState.unavailableReason
        switch processState {
        case .failed(let reason):
            statusText = "Provider unavailable"
            if !didClose { errorText = reason }
        case .exited(let code):
            statusText = code == 0 ? "Session ended" : "Provider exited"
            if let code, code != 0, !didClose {
                errorText = "The provider exited with code \(code). Retry to resume this conversation."
            }
        default:
            break
        }
    }

    func stop() {
        didClose = true
        lifecycle.stop()
        processState = lifecycle.state
        pollTimer?.invalidate(); prefillTimer?.invalidate(); readinessTimer?.invalidate(); conversationTimer?.invalidate()
        driver.terminate()
        if runActive {
            runActive = false
            record.status = .interrupted
            store?.workspace.updateAgentSession(record)
            store?.persist()
            manager?.finishRun(cardID: cardID, itemID: itemID)
        }
        canInsertJoinedPrompts = false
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

    private func startConversationDetection(generation: Int) {
        guard record.provider == .codex, record.conversationID == nil else { return }
        conversationTimer?.invalidate()
        var attempts = 0
        conversationTimer = Timer.scheduledTimer(withTimeInterval: 0.5, repeats: true) { [weak self] timer in
            Task { @MainActor in
                guard let self, generation == self.lifecycle.generation else { timer.invalidate(); return }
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

    private let capabilityOverride: [AgentProviderCapability]?
    var processDriverFactory: (() -> AgentProcessDriver)?
    var stagingRootOverride: URL?
    var readinessDelay: TimeInterval = 0.35

    init(capabilities: [AgentProviderCapability]? = nil) {
        self.capabilityOverride = capabilities
        self.capabilities = capabilities ?? AgentProviderCatalog.capabilities()
    }

    func attach(_ store: CrowStore) {
        guard self.store !== store else { return }
        self.store = store
        store.agentManager = self
        if capabilityOverride == nil {
            capabilities = AgentProviderCatalog.capabilities()
        }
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

    private var stagingRoot: URL {
        stagingRootOverride
            ?? ProcessInfo.processInfo.environment["CROW_AGENT_STAGING_PATH"].map { URL(fileURLWithPath: $0) }
            ?? FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0].appendingPathComponent("Crow/agent-sessions")
    }

    private func stagingWorkspace(recordID: UUID) -> URL {
        stagingRoot.appendingPathComponent(recordID.uuidString).appendingPathComponent("workspace")
    }

    func isCurrent(_ runtime: AgentTerminalRuntime) -> Bool {
        runtimes[runtime.recordID] === runtime
    }

    private func makeRuntime(record: AgentSessionRecord, cardID: UUID, itemID: Int?) -> AgentTerminalRuntime? {
        guard let store, store.beginAgentDraft(cardID: cardID, itemID: itemID) else { return nil }
        let runtime = AgentTerminalRuntime(
            record: record,
            store: store,
            manager: self,
            joins: store.workspace.joins(cardID: cardID, itemID: itemID),
            supportRoot: stagingRoot,
            driver: processDriverFactory?()
        )
        runtime.readinessDelay = readinessDelay
        runtimes[record.id] = runtime
        return runtime
    }

    private func stopRuntimes(cardID: UUID, itemID: Int?, keeping recordID: UUID? = nil) {
        let stale = runtimes.filter {
            $0.value.cardID == cardID && $0.value.itemID == itemID && $0.key != recordID
        }
        for (id, runtime) in stale {
            runtime.stop()
            runtimes.removeValue(forKey: id)
        }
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
        var record: AgentSessionRecord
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
                title: store.agentDisplayTitle(cardID: cardID, itemID: itemID)
            )
        }
        if let recordCapability = capabilities.first(where: { $0.provider == record.provider }), !recordCapability.isAvailable {
            store.error = recordCapability.unavailableReason
            return nil
        }
        if let runtime = runtimes[record.id] {
            switch AgentSessionReopener.decision(
                state: runtime.processState,
                provider: runtime.record.provider,
                conversationID: runtime.record.conversationID
            ) {
            case .reuseLiveProcess:
                runtime.updateJoins(store.workspace.joins(cardID: cardID, itemID: itemID))
                presentedSessionID = record.id
                return runtime
            case .resume, .startFresh:
                // Replace the exited process with exactly one fresh process.
                record = runtime.record
                runtime.stop()
                runtimes.removeValue(forKey: record.id)
            }
        }
        if record.provider == .codex, record.conversationID == nil {
            let cwd = stagingWorkspace(recordID: record.id)
            let root = (ProcessInfo.processInfo.environment["CODEX_HOME"].map { URL(fileURLWithPath: $0) } ?? FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent(".codex")).appendingPathComponent("sessions")
            if let existing = AgentTerminalRuntime.newestCodexSession(in: root, after: .distantPast, cwd: cwd) {
                record.conversationID = existing
                store.workspace.updateAgentSession(record)
                store.persist()
            }
        }
        stopRuntimes(cardID: cardID, itemID: itemID, keeping: record.id)
        if record.conversationID == nil { record.provider = selected }
        store.workspace.updateAgentSession(record)
        store.persist()
        guard let runtime = makeRuntime(record: record, cardID: cardID, itemID: itemID) else {
            store.error = "The card could not be prepared for an agent session."
            return nil
        }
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
        stopRuntimes(cardID: cardID, itemID: itemID)
        let conversation = provider == .opencode ? "ses_" + UUID().uuidString.replacingOccurrences(of: "-", with: "").lowercased() : nil
        let record = store.workspace.newAgentSession(cardID: cardID, provider: provider, conversationID: conversation)
        store.persist()
        guard let runtime = makeRuntime(record: record, cardID: cardID, itemID: itemID) else { return nil }
        presentedSessionID = record.id
        runtime.start()
        refresh()
        return runtime
    }

    @discardableResult
    func resume(record original: AgentSessionRecord) -> AgentTerminalRuntime? {
        guard let store else { return nil }
        guard !runs.isActive(cardID: original.cardID, itemID: original.boardItemID) else {
            store.error = "Stop the active run before reopening another conversation on this card."
            return nil
        }
        guard let capability = capabilities.first(where: { $0.provider == original.provider }), capability.isAvailable else {
            store.error = capabilities.first(where: { $0.provider == original.provider })?.unavailableReason ?? "That provider is unavailable."
            return nil
        }
        var record = original
        if let runtime = runtimes[record.id] {
            switch AgentSessionReopener.decision(
                state: runtime.processState,
                provider: runtime.record.provider,
                conversationID: runtime.record.conversationID
            ) {
            case .reuseLiveProcess:
                runtime.updateJoins(store.workspace.joins(cardID: record.cardID, itemID: record.boardItemID))
                store.workspace.setActiveAgentSession(cardID: record.cardID, itemID: record.boardItemID, id: record.id)
                store.persist()
                presentedSessionID = record.id
                return runtime
            case .resume, .startFresh:
                record = runtime.record
                runtime.stop()
                runtimes.removeValue(forKey: record.id)
            }
        }
        stopRuntimes(cardID: record.cardID, itemID: record.boardItemID, keeping: record.id)
        store.workspace.setActiveAgentSession(cardID: record.cardID, itemID: record.boardItemID, id: record.id)
        store.persist()
        guard let runtime = makeRuntime(record: record, cardID: record.cardID, itemID: record.boardItemID) else { return nil }
        presentedSessionID = record.id
        runtime.start()
        refresh()
        return runtime
    }

    /// Retry the same conversation after a spawn, resume or readiness failure.
    @discardableResult
    func retry(_ runtime: AgentTerminalRuntime) -> AgentTerminalRuntime? {
        guard isCurrent(runtime) else { return nil }
        var record = runtime.record
        let cardID = record.cardID
        let itemID = record.boardItemID
        runtime.stop()
        runtimes.removeValue(forKey: record.id)
        stopRuntimes(cardID: cardID, itemID: itemID, keeping: record.id)
        record.status = .idle
        guard let store else { return nil }
        store.workspace.updateAgentSession(record)
        store.persist()
        guard let replacement = makeRuntime(record: record, cardID: cardID, itemID: itemID) else { return nil }
        presentedSessionID = record.id
        replacement.start()
        refresh()
        return replacement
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
        guard let replacement = makeRuntime(record: record, cardID: record.cardID, itemID: record.boardItemID) else { return }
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
