import SwiftUI
import AppKit
import CrowCore
import UniformTypeIdentifiers
import Combine
import Darwin

enum CrowResources {
    static var bundle: Bundle {
        #if SWIFT_PACKAGE
        return .module
        #else
        return .main
        #endif
    }
}

struct Card: Identifiable, Sendable {
    let id: UUID
    var url: URL
    var snapshot: FileSnapshot?
    var projection: Projection?
    var error: String?
}
struct ImportFailure: Identifiable, Sendable {
    let id = UUID()
    let url: URL
    let reason: String
}

enum CardDestination: Equatable {
    case workspace(Workflow)
    case board(cardID: UUID, columnID: Int, expected: Data)
}

struct CardCreationOutcome: Equatable {
    let cardID: UUID
    let itemID: Int?
    let noteURL: URL?
    let hidden: Bool
}

enum NewCardKind { case text, markdown }

struct NewCardRequest: Identifiable {
    let id = UUID()
    let kind: NewCardKind
    let destination: CardDestination
    let label: String
}

@MainActor final class CrowStore: ObservableObject {
    @Published var workspace = Workspace() {
        didSet { memberships = Dictionary(uniqueKeysWithValues: workspace.files.map { ($0.id, $0) }) }
    }
    private var memberships: [UUID: Membership] = [:]
    @Published var cards: [Card] = [] { didSet { if oldValue.map(\.url) != cards.map(\.url) { invalidateWikiCache() } } }
    @Published var linkedCards: [URL: Card] = [:]
    @Published var vaultURLs: [URL] = [] { didSet { invalidateWikiCache() } }
    @Published var vaultIndexing = false
    @Published var vaultError: String?
    private var linkedMemberships: [UUID: Membership] = [:]
    private var vaultTask: Task<Void, Never>?
    private var vaultGeneration = 0
    private var vaultReads: Set<URL> = []
    var allCards: [Card] { cards + Array(linkedCards.values) }
    func card(id: UUID) -> Card? { cards.first(where: { $0.id == id }) ?? linkedCards.values.first(where: { $0.id == id }) }
    func member(id: UUID) -> Membership? { memberships[id] ?? linkedMemberships[id] }
    @Published var view = "All work"
    @Published var selected: UUID?
    @Published var navigationRequest = 0
    @Published var focused: UUID?
    @Published var editing = false
    @Published var draft = ""
    @Published var baseline: Data?
    @Published var baselineText = ""
    @Published var conflict: FileSnapshot?
    struct AgentDraft {
        var text: String
        var baseline: Data
        var baselineText: String
        var conflict: FileSnapshot?
        var undoText: String?
        var dirty: Bool { !FileRepository.equivalentEditorText(text, baselineText) }
    }
    @Published var agentDrafts: [AgentTarget: AgentDraft] = [:]
    @Published var error: String?
    @Published var workspaceError: String?
    @Published var search = ""
    @Published var boardFilters: [String: String] = [:]
    @Published var discoveredBoards: [DiscoveredBoard] = []
    @Published var boardDiscoveryInProgress = false
    @Published var boardDiscoveryDone = 0
    @Published var boardDiscoveryTotal = 0
    private var boardDiscoveryQueued = false
    @Published var loading = false
    @Published var importFailures: [ImportFailure] = []
    @Published var showingMove = false
    @Published var fixtureLocks: [FileLock] = []
    @Published var lockProviderError: String?
    @Published var pendingCapture: PendingCapture?
    @Published var automationPendingChanges: [AutomationPendingChange] = []
    @Published var automationNotice: String?
    var deferredCaptureURLs: [URL] = []
    var automationTrackingTask: Task<Void, Never>?
    private let lockProvider: any LockProvider
    private let readFile: @Sendable (URL) throws -> FileSnapshot
    let t3Projects: [T3Project]
    private let manualT3Launcher: T3RunLaunching?
    private var selectionByView: [String: UUID] = [:]
    var scrollPositions: [String: CGPoint] = [:]
    var cardMidpoints: [UUID: CGFloat] = [:]
    private var refreshGeneration = 0
    private var refreshTask: Task<Void, Never>?
    private var importTask: Task<Void, Never>?
    private var readsPaused = false
    private var pendingLocks: [FileLock]?
    weak var agentManager: AgentSessionManager?
    let storage: URL
    let captureStagingRoot: URL
    let captureAttachmentsRoot: URL
    init(storage override: URL? = nil, lockProvider suppliedProvider: (any LockProvider)? = nil, readFile: @escaping @Sendable (URL) throws -> FileSnapshot = { try FileRepository.read($0) }, t3Projects: [T3Project]? = nil, manualT3Launcher: T3RunLaunching? = nil) {
        self.readFile = readFile
        self.t3Projects = t3Projects ?? T3ProjectCatalog.load()
        self.manualT3Launcher = manualT3Launcher
        if let override { storage = override }
        else if let path = ProcessInfo.processInfo.environment["CROW_WORKSPACE_PATH"] { storage = URL(fileURLWithPath: path) }
        else { storage = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0].appendingPathComponent("Crow/workspace.json") }
        let captureRoot = storage.deletingLastPathComponent()
        captureStagingRoot = ProcessInfo.processInfo.environment["CROW_CAPTURE_STAGING_PATH"].map { URL(fileURLWithPath: $0) }
            ?? captureRoot.appendingPathComponent("Capture Staging", isDirectory: true)
        captureAttachmentsRoot = ProcessInfo.processInfo.environment["CROW_CAPTURE_ATTACHMENTS_PATH"].map { URL(fileURLWithPath: $0) }
            ?? captureRoot.appendingPathComponent("Capture Attachments", isDirectory: true)
        if let suppliedProvider { lockProvider = suppliedProvider }
        else if let path = ProcessInfo.processInfo.environment["CROW_LOCK_FIXTURE"] { lockProvider = FixtureLockProvider(url: URL(fileURLWithPath: path)) }
        else { lockProvider = UnlockedProvider() }
        if FileManager.default.fileExists(atPath: storage.path) {
            do {
                let saved = try JSONDecoder().decode(Workspace.self, from: Data(contentsOf: storage))
                workspace = saved
                if ["All work", "Backlog", "Triage", "Work", "Inbox"].contains(saved.activeView) || saved.filters.contains(where: { $0.id.uuidString == saved.activeView }) { view = saved.activeView }
            } catch { workspaceError = error.localizedDescription }
        }
        memberships = Dictionary(uniqueKeysWithValues: workspace.files.map { ($0.id, $0) })
        do { fixtureLocks = try lockProvider.locks() }
        catch { lockProviderError = error.localizedDescription }
        refresh()
        if workspace.vaults.isEmpty, let id = workspace.defaultBoardID, let member = memberships[id] { connectContainingVault(for: URL(fileURLWithPath: member.path)) }
        restoreVault()
    }
    /// Writes workspace JSON and reports whether the record is durable. A caller
    /// that has already changed the world (for example a confirmed T3 launch)
    /// must surface `false` instead of implying the change was saved.
    @discardableResult
    func persist() -> Bool {
        guard workspaceError == nil else { return false }
        do {
            try FileManager.default.createDirectory(at: storage.deletingLastPathComponent(), withIntermediateDirectories: true)
            try JSONEncoder().encode(workspace).write(to: storage, options: .atomic)
            return true
        } catch { self.error = error.localizedDescription; return false }
    }
    func retryWorkspace() {
        do {
            let loaded = try JSONDecoder().decode(Workspace.self, from: Data(contentsOf: storage))
            workspace = loaded; workspaceError = nil
            view = ["All work", "Backlog", "Triage", "Work", "Inbox"].contains(loaded.activeView) || loaded.filters.contains(where: { $0.id.uuidString == loaded.activeView }) ? loaded.activeView : "All work"
            refresh()
        } catch { workspaceError = error.localizedDescription }
    }
    func backUpAndResetWorkspace() {
        do {
            let backup = storage.deletingLastPathComponent().appendingPathComponent("workspace-backup-\(UUID().uuidString).json")
            try FileManager.default.copyItem(at: storage, to: backup)
            workspace = Workspace(); view = "All work"; workspaceError = nil; persist(); refresh()
        } catch { self.error = "Could not back up the workspace: \(error.localizedDescription)" }
    }
    func url(for item: Membership) -> URL {
        var stale = false
        return (try? URL(resolvingBookmarkData: item.bookmark, options: [.withSecurityScope, .withoutUI], relativeTo: nil, bookmarkDataIsStale: &stale)) ?? URL(fileURLWithPath: item.path)
    }
    func refresh(background: Bool = false) {
        readsPaused = false
        refreshTask?.cancel()
        refreshGeneration += 1
        let generation = refreshGeneration
        let entries = workspace.files
        let cached = Dictionary(uniqueKeysWithValues: cards.map { ($0.id, $0) })
        let reader = readFile
        if !background { loading = true }
        refreshTask = Task.detached {
            var loaded: [Card] = []
            var renewals: [(UUID, Data, String)] = []
            for item in entries {
                if Task.isCancelled { break }
                var stale = false
                let resolved = try? URL(resolvingBookmarkData: item.bookmark, options: [.withSecurityScope, .withoutUI], relativeTo: nil, bookmarkDataIsStale: &stale)
                let url = resolved ?? URL(fileURLWithPath: item.path)
                let access = url.startAccessingSecurityScopedResource()
                defer { if access { url.stopAccessingSecurityScopedResource() } }
                let card: Card
                do {
                    guard resolved != nil else { throw FileError.bookmarkUnavailable }
                    let size = try url.resourceValues(forKeys: [.fileSizeKey]).fileSize ?? 0
                    if size > 5_000_000 && !item.largeFileApproved { throw FileError.largeFile }
                    let snapshot = try reader(url)
                    if (stale || item.path != url.path), let updated = try? url.bookmarkData(options: .withSecurityScope, includingResourceValuesForKeys: nil, relativeTo: nil) {
                        renewals.append((item.id, updated, url.path))
                    }
                    let prior = cached[item.id]
                    let projection = prior?.snapshot?.revision == snapshot.revision && prior?.url.lastPathComponent == url.lastPathComponent
                        ? prior?.projection : DocumentParser.parse(snapshot.text, filename: url.lastPathComponent)
                    card = Card(id: item.id, url: url, snapshot: snapshot, projection: projection, error: nil)
                } catch { card = Card(id: item.id, url: url, snapshot: nil, projection: nil, error: error.localizedDescription) }
                loaded.append(card)
                if loaded.count % 20 == 0 && cached.count < entries.count {
                    let batch = loaded
                    await MainActor.run {
                        guard generation == self.refreshGeneration else { return }
                        let ids = Set(batch.map(\.id)); let entryIDs = Set(entries.map(\.id))
                        self.cards = batch + self.cards.filter { !ids.contains($0.id) && entryIDs.contains($0.id) }
                    }
                }
            }
            let cancelled = Task.isCancelled
            if cancelled {
                let readIDs = Set(loaded.map(\.id))
                loaded += entries.filter { !readIDs.contains($0.id) }.map { Card(id: $0.id, url: URL(fileURLWithPath: $0.path), snapshot: nil, projection: nil, error: "Loading cancelled. Retry to load this file.") }
            }
            let result = loaded
            let bookmarkUpdates = renewals
            await MainActor.run {
                guard generation == self.refreshGeneration else { return }
                let previous = Dictionary(uniqueKeysWithValues: self.cards.map { ($0.id, $0) })
                let refreshed = result.map { card in
                    guard card.snapshot == nil, let old = previous[card.id] else { return card }
                    var retained = card; retained.projection = old.projection; return retained
                }
                let changed = self.cards.count != refreshed.count || zip(self.cards, refreshed).contains { old, new in
                    old.id != new.id || old.url != new.url || old.snapshot?.revision != new.snapshot?.revision || old.error != new.error || old.projection != new.projection
                }
                for card in refreshed {
                    if let old = previous[card.id], (old.error == nil) != (card.error == nil) {
                        self.announce("\(card.projection?.title ?? card.url.lastPathComponent): \(card.error == nil ? "file available" : "file unavailable")")
                    }
                }
                if changed { self.cards = refreshed }
                if !bookmarkUpdates.isEmpty {
                    var updatedWorkspace = self.workspace
                    for (id, bookmark, path) in bookmarkUpdates {
                        guard let index = updatedWorkspace.files.firstIndex(where: { $0.id == id }),
                              entries.first(where: { $0.id == id })?.bookmark == updatedWorkspace.files[index].bookmark else { continue }
                        updatedWorkspace.files[index].bookmark = bookmark; updatedWorkspace.files[index].path = path
                    }
                    self.workspace = updatedWorkspace; self.persist()
                }
                if self.selected == nil { self.selected = self.cards.first(where: { self.visible($0) })?.id }
                if self.editing, self.dirty, let current = result.first(where: { $0.id == self.focused })?.snapshot, current.revision != self.baseline {
                    if self.conflict?.revision != current.revision { self.announce("The file changed externally. Your draft is preserved.") }
                    self.conflict = current
                }
                if !cancelled, self.pendingLocks != nil, let current = try? self.lockProvider.locks() {
                    if current == self.pendingLocks {
                        if self.fixtureLocks != current { self.announce("File lock state changed.") }
                        self.fixtureLocks = current; self.pendingLocks = nil
                    }
                    else {
                        self.pendingLocks = current
                        for lock in current where !self.fixtureLocks.contains(where: { $0.path == lock.path }) { self.fixtureLocks.append(lock) }
                    }
                }
                self.loading = false
            }
        }
    }
    func cancelReads() { readsPaused = true; refreshTask?.cancel(); importTask?.cancel() }
    func waitForFileOperations() async { await importTask?.value; await refreshTask?.value }
    func announce(_ message: String) { NSAccessibility.post(element: NSApplication.shared, notification: .announcementRequested, userInfo: [.announcement: message, .priority: NSAccessibilityPriorityLevel.medium.rawValue]) }
    func lock(for card: Card) -> FileLock? { fixtureLocks.first { URL(fileURLWithPath: $0.path).standardizedFileURL == card.url.standardizedFileURL } }
    func poll() {
        // A provider failure must never silently release a previously observed lock.
        do {
            let locks = try lockProvider.locks(); lockProviderError = nil
            pendingLocks = locks
            for lock in locks where !fixtureLocks.contains(where: { $0.path == lock.path }) { fixtureLocks.append(lock); announce("File locked by \(lock.owner).") }
        } catch { lockProviderError = error.localizedDescription }
        if !loading && !readsPaused { refresh(background: true) }
    }
    func add() {
        guard !loading, workspaceError == nil else { return }
        let panel = NSOpenPanel(); panel.allowsMultipleSelection = true; panel.canChooseDirectories = false
        panel.allowedContentTypes = [.item]
        guard panel.runModal() == .OK else { return }
        importFiles(panel.urls)
    }
    private var wikiIndex: WikiIndex?
    private var wikiCandidateCache: [URL]?
    private var wikiResolutionCache: [String: WikiResolution] = [:]
    func invalidateWikiCache() { wikiCandidateCache = nil; wikiIndex = nil; wikiResolutionCache.removeAll() }
    var wikiCandidates: [URL] {
        if let cached = wikiCandidateCache { return cached }
        var seen = Set<URL>()
        let candidates = (cards.map(\.url) + vaultURLs).map { $0.resolvingSymlinksInPath().standardizedFileURL }.filter { seen.insert($0).inserted }
        wikiCandidateCache = candidates
        return candidates
    }
    func resolveWiki(_ ref: WikiReference, source: URL, candidates: [URL]) -> WikiResolution {
        let key = source.standardizedFileURL.path + "\u{0}" + ref.target
        if let cached = wikiResolutionCache[key] { return cached }
        if wikiIndex == nil { wikiIndex = WikiIndex(candidates: candidates, vaultRoots: workspace.vaults.map { URL(fileURLWithPath: $0.path) }) }
        let result = wikiIndex!.resolve(ref, from: source)
        wikiResolutionCache[key] = result
        return result
    }
    func connectContainingVault(for file: URL) {
        guard workspace.vaults.isEmpty else { return }
        var directory = file.deletingLastPathComponent().standardizedFileURL
        while directory.path != "/" {
            if FileManager.default.fileExists(atPath: directory.appendingPathComponent(".obsidian").path),
               let bookmark = try? directory.bookmarkData(options: .withSecurityScope, includingResourceValuesForKeys: nil, relativeTo: nil) {
                workspace.vaults.append(VaultSource(bookmark: bookmark, path: directory.path)); persist(); return
            }
            directory.deleteLastPathComponent()
        }
    }
    func chooseVault() {
        let panel = NSOpenPanel(); panel.canChooseDirectories = true; panel.canChooseFiles = false
        panel.allowsMultipleSelection = false; panel.prompt = "Use Vault"
        guard panel.runModal() == .OK, let url = panel.url else { return }
        addVault(url)
    }
    func addVault(_ url: URL) {
        do {
            let path = url.resolvingSymlinksInPath().standardizedFileURL.path
            guard !workspace.vaults.contains(where: { URL(fileURLWithPath: $0.path).resolvingSymlinksInPath().standardizedFileURL.path == path }) else { return }
            let bookmark = try url.bookmarkData(options: .withSecurityScope, includingResourceValuesForKeys: nil, relativeTo: nil)
            workspace.vaults.append(VaultSource(bookmark: bookmark, path: path)); persist(); restoreVault()
        } catch { self.error = "Could not access vault: \(error.localizedDescription)" }
    }
    func removeVault(_ id: UUID) {
        guard !editing || !dirty else { error = "Save or discard your draft before removing a vault."; return }
        workspace.vaults.removeAll { $0.id == id }
        linkedCards = [:]; linkedMemberships = [:]
        persist(); restoreVault()
    }
    func restoreVault() {
        invalidateWikiCache()
        vaultGeneration += 1
        let generation = vaultGeneration
        vaultURLs = []; vaultReads = []; vaultError = nil
        let vaults = workspace.vaults
        guard !vaults.isEmpty else { vaultIndexing = false; return }
        vaultIndexing = true
        vaultTask?.cancel()
        vaultTask = Task.detached { [weak self] in
            do {
                var paths: [URL] = []
                var failures: [String] = []
                for vault in vaults {
                    do {
                    var stale = false
                    let root = try URL(resolvingBookmarkData: vault.bookmark, options: [.withSecurityScope, .withoutUI], relativeTo: nil, bookmarkDataIsStale: &stale)
                    let access = root.startAccessingSecurityScopedResource()
                    do { paths += try VaultIndex.markdownFiles(in: root) } catch { if access { root.stopAccessingSecurityScopedResource() }; throw error }
                    if access { root.stopAccessingSecurityScopedResource() }
                    } catch { failures.append("\(vault.path): \(error.localizedDescription)") }
                }
                let indexedPaths = paths
                let issue = failures.isEmpty ? nil : failures.joined(separator: "; ")
                await MainActor.run { guard let self, self.vaultGeneration == generation else { return }; self.vaultURLs = indexedPaths; self.vaultError = issue; self.vaultIndexing = false }
            } catch {
                await MainActor.run { guard let self, self.vaultGeneration == generation else { return }; self.vaultError = error.localizedDescription; self.vaultIndexing = false }
            }
        }
    }
    func waitForVaultIndex() async { await vaultTask?.value }
    func ensureVaultNote(_ url: URL) {
        let url = url.standardizedFileURL
        // A previous failed read leaves an error card; retry it when the note
        // becomes readable instead of treating the link as permanently gone.
        let alreadyLoaded = linkedCards[url]?.snapshot != nil
        guard !alreadyLoaded, !vaultReads.contains(url), let vault = workspace.vaults.filter({ url.path.hasPrefix(URL(fileURLWithPath: $0.path).standardizedFileURL.path + "/") }).max(by: { $0.path.count < $1.path.count }) else { return }
        let bookmark = vault.bookmark
        vaultReads.insert(url)
        let generation = vaultGeneration
        Task.detached { [weak self] in
            do {
                var stale = false
                let root = try URL(resolvingBookmarkData: bookmark, options: [.withSecurityScope, .withoutUI], relativeTo: nil, bookmarkDataIsStale: &stale)
                let access = root.startAccessingSecurityScopedResource(); defer { if access { root.stopAccessingSecurityScopedResource() } }
                let snapshot = try FileRepository.read(url)
                let fileBookmark = try url.bookmarkData(options: .withSecurityScope, includingResourceValuesForKeys: nil, relativeTo: nil)
                let item = Membership(bookmark: fileBookmark, path: url.path)
                let card = Card(id: item.id, url: url, snapshot: snapshot, projection: DocumentParser.parse(snapshot.text, filename: url.lastPathComponent), error: nil)
                await MainActor.run {
                    guard let self else { return }
                    self.vaultReads.remove(url)
                    guard self.vaultGeneration == generation else { return }
                    self.linkedMemberships[item.id] = item
                    self.linkedCards[url] = card
                }
            } catch {
                let card = Card(id: UUID(), url: url, snapshot: nil, projection: nil, error: error.localizedDescription)
                await MainActor.run {
                    guard let self else { return }
                    self.vaultReads.remove(url)
                    guard self.vaultGeneration == generation else { return }
                    self.linkedCards[url] = card
                }
            }
        }
    }
    func chooseDefaultBoard() {
        guard !loading, workspaceError == nil else { return }
        let panel = NSOpenPanel(); panel.allowsMultipleSelection = false; panel.canChooseDirectories = false
        panel.allowedContentTypes = [UTType(filenameExtension: "md") ?? .plainText]
        guard panel.runModal() == .OK, let url = panel.url else { return }
        importFiles([url])
        Task { @MainActor in
            await waitForFileOperations()
            guard let card = cards.first(where: { FileRepository.sameFile($0.url, url) }), card.snapshot != nil else { return }
            workspace.defaultBoardID = card.id; connectContainingVault(for: card.url); persist(); restoreVault()
        }
    }
    func importFiles(_ selectedURLs: [URL]) {
        guard !loading, workspaceError == nil else { return }
        let selectedPaths = Set(selectedURLs.map { $0.standardizedFileURL.path })
        importFailures.removeAll { selectedPaths.contains($0.url.standardizedFileURL.path) }
        let existingURLs = workspace.files.map { ($0.id, self.url(for: $0).resolvingSymlinksInPath().standardizedFileURL) }
        loading = true
        importTask = Task.detached {
        var paths: [String: UUID] = [:]
        var identities: [NSObject: UUID] = [:]
        for (id, url) in existingURLs {
            paths[url.path] = id
            if let identity = (try? url.resourceValues(forKeys: [.fileResourceIdentifierKey]).fileResourceIdentifier) as? NSObject { identities[identity] = id }
        }
        var additions: [Membership] = []
        var errors: [ImportFailure] = []
        var duplicateID: UUID?
        for original in selectedURLs {
            if Task.isCancelled { break }
            let url = original.resolvingSymlinksInPath().standardizedFileURL
            guard url.pathExtension.lowercased() == "md" else {
                errors.append(ImportFailure(url: original, reason: "Only Markdown .md files can be added.")); continue
            }
            guard (try? url.resourceValues(forKeys: [.isRegularFileKey]).isRegularFile) == true else {
                errors.append(ImportFailure(url: original, reason: "This is not an accessible regular file.")); continue
            }
            let identity = try? url.resourceValues(forKeys: [.fileResourceIdentifierKey]).fileResourceIdentifier as? NSObject
            if let existing = paths[url.path] ?? identity.flatMap({ identities[$0] }) {
                duplicateID = existing
                continue
            }
            let size = (try? url.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? 0
            if size > 5_000_000 {
                let approved = await MainActor.run {
                    let alert = NSAlert(); alert.messageText = "Load large file?"; alert.informativeText = "\(url.lastPathComponent) is larger than 5 MB."
                    alert.addButton(withTitle: "Skip file"); alert.addButton(withTitle: "Load file")
                    return alert.runModal() == .alertSecondButtonReturn
                }
                if !approved { continue }
            }
            do {
                let bookmark = try url.bookmarkData(options: .withSecurityScope, includingResourceValuesForKeys: nil, relativeTo: nil)
                let item = Membership(bookmark: bookmark, path: url.path, largeFileApproved: size > 5_000_000)
                additions.append(item); paths[url.path] = item.id; if let identity { identities[identity] = item.id }
            } catch { errors.append(ImportFailure(url: original, reason: error.localizedDescription)) }
        }
        let imported = additions, failures = errors, duplicate = duplicateID
        await MainActor.run {
            self.workspace.files.append(contentsOf: imported)
            if let last = imported.last, self.focused == nil { self.selected = last.id }
            else if let duplicate, self.focused == nil {
                if let card = self.cards.first(where: { $0.id == duplicate }), !self.visible(card) { self.search = ""; self.switchView("All work") }
                self.selected = duplicate; self.navigationRequest += 1
            }
            self.importFailures.append(contentsOf: failures)
            self.persist(); self.refresh()
        }
        }
    }
    func status(_ card: Card) -> Workflow { memberships[card.id]?.override ?? card.projection?.workflow ?? .triage }

    // MARK: - Standalone boards

    func boardFilter(for url: URL) -> String {
        boardFilters[url.resolvingSymlinksInPath().standardizedFileURL.path] ?? ""
    }
    func setBoardFilter(_ text: String, for url: URL) {
        boardFilters[url.resolvingSymlinksInPath().standardizedFileURL.path] = text
    }
    func removeRecentBoard(_ id: UUID) {
        workspace.removeRecentBoard(id: id); persist()
    }
    func boardReference(for card: Card) -> BoardReference {
        let member = member(id: card.id)
        let bookmark = member?.bookmark ?? (try? card.url.bookmarkData(options: .withSecurityScope, includingResourceValuesForKeys: nil, relativeTo: nil)) ?? Data()
        return BoardReference(bookmark: bookmark, path: card.url.resolvingSymlinksInPath().standardizedFileURL.path, name: card.projection?.title ?? card.url.lastPathComponent)
    }
    /// Records a successful standalone board opening, keeping the shared recent
    /// list up to date without touching aggregate membership.
    func recordBoardVisit(_ card: Card) {
        workspace.recordRecentBoard(boardReference(for: card)); persist()
    }
    func connectOwningVaultIfNeeded(for url: URL) {
        guard workspace.vaults.isEmpty else { return }
        connectContainingVault(for: url)
        if !workspace.vaults.isEmpty { restoreVault() }
    }
    /// Loads a board that may not be a workspace member. Returns nil (and
    /// surfaces a readable error) when the file is unavailable or unmarked.
    @discardableResult func openBoard(url original: URL) async -> UUID? {
        let url = original.resolvingSymlinksInPath().standardizedFileURL
        if let existing = allCards.first(where: { FileRepository.sameFile($0.url, url) }) {
            guard let snapshot = existing.snapshot, KanbanMarker.isBoard(markdown: snapshot.text) else {
                error = "That file does not contain the Obsidian Kanban marker."; return nil
            }
            // External linked boards are refreshed on open so Recents and the
            // palette do not resurrect a stale projection. Workspace members
            // refresh through the main workspace pipeline.
            if memberships[existing.id] == nil && !(editing && focused == existing.id && dirty) {
                let access = existing.url.startAccessingSecurityScopedResource()
                defer { if access { existing.url.stopAccessingSecurityScopedResource() } }
                do {
                    let refreshed = try FileRepository.read(existing.url)
                    guard KanbanMarker.isBoard(markdown: refreshed.text) else { throw BoardWriteError.notABoard }
                    updateSnapshot(refreshed, for: existing)
                } catch {
                    self.error = (error as? LocalizedError)?.errorDescription ?? error.localizedDescription
                    return nil
                }
            }
            connectOwningVaultIfNeeded(for: existing.url)
            recordBoardVisit(linkedCards[existing.url.standardizedFileURL] ?? existing)
            return existing.id
        }
        let access = url.startAccessingSecurityScopedResource()
        defer { if access { url.stopAccessingSecurityScopedResource() } }
        do {
            let snapshot = try FileRepository.read(url)
            guard KanbanMarker.isBoard(markdown: snapshot.text) else { throw BoardWriteError.notABoard }
            let bookmark = try url.bookmarkData(options: .withSecurityScope, includingResourceValuesForKeys: nil, relativeTo: nil)
            let item = Membership(bookmark: bookmark, path: url.path)
            let card = Card(id: item.id, url: url, snapshot: snapshot, projection: DocumentParser.parse(snapshot.text, filename: url.lastPathComponent), error: nil)
            linkedMemberships[item.id] = item
            linkedCards[url] = card
            connectOwningVaultIfNeeded(for: url)
            recordBoardVisit(card)
            return card.id
        } catch {
            self.error = (error as? LocalizedError)?.errorDescription ?? error.localizedDescription
            return nil
        }
    }
    /// Creates an Obsidian Kanban file, or replaces an existing one only when
    /// the caller confirmed that exact revision.
    func createBoard(at url: URL, contents: String = KanbanMarker.newBoardContents, replacing expected: Data?) throws {
        let target = url.standardizedFileURL
        if FileManager.default.fileExists(atPath: target.path) {
            guard let expected else { throw BoardWriteError.destinationExists }
            do { _ = try FileRepository.save(contents, to: target, expected: expected) }
            catch FileError.changed { throw BoardWriteError.changed }
        } else {
            let access = target.deletingLastPathComponent().startAccessingSecurityScopedResource()
            defer { if access { target.deletingLastPathComponent().stopAccessingSecurityScopedResource() } }
            let descriptor = Darwin.open(target.path, O_WRONLY | O_CREAT | O_EXCL, S_IRUSR | S_IWUSR | S_IRGRP | S_IROTH)
            if descriptor < 0 {
                if errno == EEXIST { throw BoardWriteError.destinationExists }
                throw POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO)
            }
            let handle = FileHandle(fileDescriptor: descriptor, closeOnDealloc: true)
            do {
                try handle.write(contentsOf: Data(contents.utf8))
                try handle.synchronize()
                try handle.close()
            } catch {
                try? handle.close()
                try? FileManager.default.removeItem(at: target)
                throw error
            }
        }
        discoveredBoards.removeAll { $0.url.standardizedFileURL == target }
    }
    @discardableResult func addColumn(boardID: UUID, title: String, expected: Data) -> Bool {
        guard !editing, let source = card(id: boardID), let snapshot = source.snapshot,
              snapshot.revision == expected, let member = member(id: boardID) else {
            error = "The board changed. Reload it before adding a column."; if let card = card(id: boardID) { reloadLinked(card) }; return false
        }
        do {
            let locks = try lockProvider.locks()
            lockProviderError = nil
            for lock in locks where !fixtureLocks.contains(where: { $0.path == lock.path }) { fixtureLocks.append(lock) }
            guard lock(for: source) == nil else { error = "This board is locked. The column was not added."; return false }
            let updated = try KanbanEditor.addColumn(markdown: snapshot.text, title: title)
            var stale = false
            let target = try URL(resolvingBookmarkData: member.bookmark, options: [.withSecurityScope, .withoutUI], relativeTo: nil, bookmarkDataIsStale: &stale)
            guard target.standardizedFileURL == source.url.standardizedFileURL else { throw FileError.bookmarkUnavailable }
            let access = target.startAccessingSecurityScopedResource(); defer { if access { target.stopAccessingSecurityScopedResource() } }
            let saved = try FileRepository.save(updated, to: target, expected: expected)
            updateSnapshot(saved, for: source)
            return true
        } catch FileError.changed {
            error = "The board changed on disk. The column was not added; Crow will reload it."
            reloadLinked(source); return false
        } catch {
            self.error = "The column was not added: \(error.localizedDescription)"
            return false
        }
    }
    // MARK: - New Card creation

    func captureFolderURL() -> URL? {
        guard let bookmark = workspace.captureFolderBookmark else {
            return workspace.captureFolderPath.map { URL(fileURLWithPath: $0) }
        }
        var stale = false
        return try? URL(resolvingBookmarkData: bookmark, options: [.withSecurityScope, .withoutUI], relativeTo: nil, bookmarkDataIsStale: &stale)
    }

    func setCaptureFolder(_ url: URL) throws {
        workspace.captureFolderBookmark = try url.bookmarkData(options: .withSecurityScope, includingResourceValuesForKeys: nil, relativeTo: nil)
        workspace.captureFolderPath = url.resolvingSymlinksInPath().standardizedFileURL.path
        persist()
    }

    func noteDirectory(for destination: CardDestination) throws -> URL {
        switch destination {
        case .workspace:
            guard let folder = captureFolderURL(), usableCaptureFolder(folder) else { throw CardCreationError.requiresCaptureFolder }
            return folder
        case .board(let cardID, _, _):
            guard let card = card(id: cardID) else { throw CardCreationError.noCreationRoot }
            if let vault = enclosingObsidianVault(for: card.url) { return vault }
            let connected = workspace.vaults.compactMap { vault -> URL? in
                let root = URL(fileURLWithPath: vault.path).resolvingSymlinksInPath().standardizedFileURL
                return card.url.resolvingSymlinksInPath().standardizedFileURL.path.hasPrefix(root.path + "/") ? root : nil
            }.max { $0.path.count < $1.path.count }
            if let connected { return connected }
            guard let folder = captureFolderURL(), usableCaptureFolder(folder) else { throw CardCreationError.requiresCaptureFolder }
            return folder
        }
    }

    private func usableCaptureFolder(_ url: URL) -> Bool {
        var isDirectory: ObjCBool = false
        return FileManager.default.fileExists(atPath: url.path, isDirectory: &isDirectory)
            && isDirectory.boolValue
            && FileManager.default.isWritableFile(atPath: url.path)
    }

    func creationRoot(for card: Card) -> URL? {
        if let vault = enclosingObsidianVault(for: card.url) { return vault }
        let source = card.url.resolvingSymlinksInPath().standardizedFileURL.path
        if let connected = workspace.vaults.compactMap({ vault -> URL? in
            let root = URL(fileURLWithPath: vault.path).resolvingSymlinksInPath().standardizedFileURL
            return source.hasPrefix(root.path + "/") ? root : nil
        }).max(by: { $0.path.count < $1.path.count }) { return connected }
        return captureFolderURL()
    }

    func refreshLocksForWrite() throws {
        do {
            let locks = try lockProvider.locks()
            lockProviderError = nil
            for lock in locks where !fixtureLocks.contains(where: { $0.path == lock.path }) {
                fixtureLocks.append(lock)
            }
        } catch {
            lockProviderError = error.localizedDescription
            throw CardCreationError.rejected("Lock state is unavailable. Nothing was written.")
        }
    }

    private func saveBoardText(_ text: String, cardID: UUID, expected: Data) throws -> FileSnapshot {
        guard let source = card(id: cardID), let member = member(id: cardID) else {
            throw CardCreationError.rejected("The board is unavailable.")
        }
        var stale = false
        guard let target = try? URL(resolvingBookmarkData: member.bookmark, options: [.withSecurityScope, .withoutUI], relativeTo: nil, bookmarkDataIsStale: &stale),
              target.resolvingSymlinksInPath().standardizedFileURL == source.url.resolvingSymlinksInPath().standardizedFileURL else {
            throw CardCreationError.rejected("The board reference changed. Reload it before creating a card.")
        }
        let access = target.startAccessingSecurityScopedResource()
        defer { if access { target.stopAccessingSecurityScopedResource() } }
        return try FileRepository.save(text, to: target, expected: expected)
    }

    func createNoteIfNeeded(_ url: URL, text: String, root: URL) throws -> Bool {
        let access = root.startAccessingSecurityScopedResource()
        defer { if access { root.stopAccessingSecurityScopedResource() } }
        return try FileRepository.create(text: text, at: url)
    }

    /// A just-created note should resolve immediately, without waiting for the
    /// next full vault reindex, when it lives inside an authorized vault.
    private func registerCreatedNoteInCandidates(_ url: URL) {
        let standardized = url.resolvingSymlinksInPath().standardizedFileURL
        let inVault = workspace.vaults.contains { vault in
            let root = URL(fileURLWithPath: vault.path).resolvingSymlinksInPath().standardizedFileURL
            return standardized.path.hasPrefix(root.path + "/")
        } || enclosingObsidianVault(for: standardized) != nil
        guard inVault, !vaultURLs.contains(where: { $0.resolvingSymlinksInPath().standardizedFileURL == standardized }) else { return }
        vaultURLs.append(standardized)
    }

    func createUniqueNote(base: String, in directory: URL, text: String) throws -> URL {
        for _ in 0..<100 {
            let name = CardNaming.availableName(base, in: directory)
            let url = directory.appendingPathComponent(name + ".md")
            if try createNoteIfNeeded(url, text: text, root: directory) { return url }
        }
        throw CardCreationError.rejected("A free file name could not be found in that folder.")
    }

    func registerWorkspaceNote(_ noteURL: URL, status: Workflow) throws -> CardCreationOutcome {
        let standardized = noteURL.resolvingSymlinksInPath().standardizedFileURL
        registerCreatedNoteInCandidates(standardized)
        if let existing = workspace.files.first(where: { url(for: $0).resolvingSymlinksInPath().standardizedFileURL == standardized }),
           let card = card(id: existing.id) {
            let hidden = !visible(card)
            if !hidden { selected = card.id; navigationRequest += 1 }
            return CardCreationOutcome(cardID: existing.id, itemID: nil, noteURL: standardized, hidden: hidden)
        }
        do {
            let bookmark = try standardized.bookmarkData(options: .withSecurityScope, includingResourceValuesForKeys: nil, relativeTo: nil)
            let item = Membership(bookmark: bookmark, path: standardized.path, override: status)
            let first = cards.first(where: { self.status($0) == status })?.id
            workspace.files.append(item)
            workspace.placeAtTop(item.id, in: status, before: first)
            let snapshot = try FileRepository.read(standardized)
            let card = Card(id: item.id, url: standardized, snapshot: snapshot, projection: DocumentParser.parse(snapshot.text, filename: standardized.lastPathComponent), error: nil)
            cards.append(card)
            let order = Dictionary(uniqueKeysWithValues: workspace.files.enumerated().map { ($0.element.id, $0.offset) })
            cards.sort { (order[$0.id] ?? Int.max) < (order[$1.id] ?? Int.max) }
            persist()
            refresh()
            let hidden = !visible(card)
            if !hidden { selected = card.id; navigationRequest += 1 }
            return CardCreationOutcome(cardID: item.id, itemID: nil, noteURL: standardized, hidden: hidden)
        } catch {
            throw CardCreationError.partiallySaved(message: "The note was saved but the card could not be registered.", noteURL: standardized)
        }
    }

    func hiddenOnBoard(cardID: UUID, item: KanbanBoard.Item) -> Bool {
        guard let card = card(id: cardID) else { return false }
        let filter = boardFilter(for: card.url).trimmingCharacters(in: .whitespacesAndNewlines)
        guard !filter.isEmpty else { return false }
        return !([item.text] + item.details).joined(separator: "\n").localizedCaseInsensitiveContains(filter)
    }

    func createTextCard(destination: CardDestination, text: String, noteURL: URL? = nil, dispatchAutomation: Bool = true) throws -> CardCreationOutcome {
        guard !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { throw CardCreationError.emptyText }
        switch destination {
        case .board(let cardID, let columnID, let expected):
            guard !editing, let source = card(id: cardID), let snapshot = source.snapshot, member(id: cardID) != nil else {
                throw CardCreationError.rejected("The board is unavailable.")
            }
            guard snapshot.revision == expected else {
                reloadLinked(source)
                throw CardCreationError.rejected("The board changed on disk. Crow reloaded it; try again.")
            }
            try refreshLocksForWrite()
            guard lock(for: source) == nil else {
                throw CardCreationError.rejected("This board is locked. The card was not created.")
            }
            let updated = try KanbanEditor.insertTask(markdown: snapshot.text, columnID: columnID, text: text)
            do {
                let saved = try saveBoardText(updated, cardID: cardID, expected: expected)
                updateSnapshot(saved, for: source)
                refresh()
                let board = KanbanBoard(markdown: saved.text)
                guard let column = board.columns.first(where: { $0.id == columnID }), let item = column.cards.first else {
                    throw CardCreationError.rejected("The new card could not be read back from the board.")
                }
                let outcome = CardCreationOutcome(cardID: cardID, itemID: item.id, noteURL: nil, hidden: hiddenOnBoard(cardID: cardID, item: item))
                if dispatchAutomation { dispatchCreatedCardAutomation(destination: destination, outcome: outcome) }
                return outcome
            } catch let error as CardCreationError {
                throw error
            } catch {
                reloadLinked(source)
                throw CardCreationError.rejected("The card was not created: \(error.localizedDescription)")
            }
        case .workspace(let status):
            guard let folder = captureFolderURL() else { throw CardCreationError.requiresCaptureFolder }
            let url: URL
            if let noteURL {
                if !FileManager.default.fileExists(atPath: noteURL.path) {
                    _ = try createNoteIfNeeded(noteURL, text: text, root: folder)
                }
                url = noteURL
            } else {
                url = try createUniqueNote(base: CardNaming.safeFilename(from: text), in: folder, text: text)
            }
            do {
                let outcome = try registerWorkspaceNote(url, status: status)
                if dispatchAutomation { dispatchCreatedCardAutomation(destination: destination, outcome: outcome) }
                return outcome
            } catch let error as CardCreationError {
                if case .partiallySaved = error { throw error }
                throw CardCreationError.partiallySaved(message: error.localizedDescription, noteURL: url)
            }
        }
    }

    func createMarkdownCard(destination: CardDestination, title: String, acceptProposedName: Bool = false, noteURL: URL? = nil) throws -> CardCreationOutcome {
        let title = try CardNaming.validateTitle(title)
        switch destination {
        case .board(let cardID, let columnID, let expected):
            guard !editing, let source = card(id: cardID), let snapshot = source.snapshot, member(id: cardID) != nil else {
                throw CardCreationError.rejected("The board is unavailable.")
            }
            try refreshLocksForWrite()
            guard lock(for: source) == nil else {
                throw CardCreationError.rejected("This board is locked. The card was not created.")
            }
            let directory = try noteDirectory(for: destination)
            var target = noteURL
            if target == nil {
                let available = CardNaming.availableName(title, in: directory)
                if !acceptProposedName, available != title {
                    throw CardCreationError.requiresName(proposed: available)
                }
                target = try createUniqueNote(base: acceptProposedName ? available : title, in: directory, text: "")
            } else if !FileManager.default.fileExists(atPath: target!.path) {
                _ = try createNoteIfNeeded(target!, text: "", root: directory)
            }
            let note = try unwrapCreatedNote(target)
            registerCreatedNoteInCandidates(note)
            let noteName = note.deletingPathExtension().lastPathComponent
            let updated = try KanbanEditor.insertTask(markdown: snapshot.text, columnID: columnID, text: "[[\(noteName)]]")
            do {
                let saved = try saveBoardText(updated, cardID: cardID, expected: expected)
                updateSnapshot(saved, for: source)
                refresh()
                let board = KanbanBoard(markdown: saved.text)
                guard let column = board.columns.first(where: { $0.id == columnID }), let item = column.cards.first else {
                    throw CardCreationError.partiallySaved(message: "The board was updated but the new card could not be read back.", noteURL: note)
                }
                let outcome = CardCreationOutcome(cardID: cardID, itemID: item.id, noteURL: note, hidden: hiddenOnBoard(cardID: cardID, item: item))
                dispatchCreatedCardAutomation(destination: destination, outcome: outcome)
                return outcome
            } catch let error as CardCreationError {
                throw error
            } catch {
                reloadLinked(source)
                throw CardCreationError.partiallySaved(message: "The board could not be updated: \(error.localizedDescription)", noteURL: note)
            }
        case .workspace(let status):
            let directory = try noteDirectory(for: destination)
            var target = noteURL
            if target == nil {
                let available = CardNaming.availableName(title, in: directory)
                if !acceptProposedName, available != title {
                    throw CardCreationError.requiresName(proposed: available)
                }
                target = try createUniqueNote(base: acceptProposedName ? available : title, in: directory, text: "")
            } else if !FileManager.default.fileExists(atPath: target!.path) {
                _ = try createNoteIfNeeded(target!, text: "", root: directory)
            }
            let note = try unwrapCreatedNote(target)
            let outcome = try registerWorkspaceNote(note, status: status)
            dispatchCreatedCardAutomation(destination: destination, outcome: outcome)
            return outcome
        }
    }

    private func unwrapCreatedNote(_ url: URL?) throws -> URL {
        guard let url else { throw CardCreationError.rejected("The note could not be created.") }
        return url
    }

    func canCreateWikiTarget(sourceCardID: UUID) -> Bool {
        guard let source = card(id: sourceCardID) else { return false }
        return creationRoot(for: source) != nil
    }

    /// Resolve one explicit link activation. Missing, safe targets are created
    /// on demand; ambiguous links never guess.
    func createWikiTarget(reference: WikiReference, sourceCardID: UUID) throws -> URL {
        guard let source = card(id: sourceCardID), let root = creationRoot(for: source) else {
            throw CardCreationError.noCreationRoot
        }
        switch resolveWiki(reference, source: source.url, candidates: wikiCandidates) {
        case .found(let index):
            return wikiCandidates[index]
        case .ambiguous:
            throw CardCreationError.rejected("That link is ambiguous; use a path before opening it.")
        case .missing:
            let created = try WikiTargetCreation.create(reference: reference, root: root)
            invalidateWikiCache()
            registerCreatedNoteInCandidates(created.url)
            if created.created { ensureVaultNote(created.url) }
            return created.url
        }
    }

    func createMissingWikiTarget(cardID: UUID, itemID: Int? = nil) throws -> URL {
        guard let source = card(id: cardID), let snapshot = source.snapshot else {
            throw CardCreationError.rejected("The card is unavailable.")
        }
        let text: String
        if let itemID {
            text = try KanbanEditor.taskMarkdown(markdown: snapshot.text, itemID: itemID)
        } else {
            text = snapshot.text
        }
        for reference in WikiReference.parse(text) where !reference.embedded {
            return try createWikiTarget(reference: reference, sourceCardID: cardID)
        }
        throw CardCreationError.rejected("This card has no linked note to open.")
    }

    /// Applies a named standalone filter and opens the associated board.
    @discardableResult func openStandaloneView(_ view: StandaloneView) async -> UUID? {
        guard FileManager.default.fileExists(atPath: view.board.path) else {
            error = "The board for \(view.name) is unavailable. Locate it from the sidebar."
            return nil
        }
        guard let id = await openBoard(url: view.board.url) else { return nil }
        setBoardFilter(view.text, for: view.board.url)
        return id
    }
    /// Indexes marker-bearing boards across vaults, individual members and
    /// recent boards. Reads happen off the main actor and results arrive
    /// incrementally so command search stays responsive.
    func discoverBoards() async {
        guard !boardDiscoveryInProgress else { boardDiscoveryQueued = true; return }
        boardDiscoveryInProgress = true; boardDiscoveryDone = 0
        var sources: [(URL, Data?)] = []
        var seen = Set<String>()
        func append(_ url: URL, bookmark: Data?) {
            let path = url.resolvingSymlinksInPath().standardizedFileURL.path
            guard seen.insert(path).inserted else { return }
            sources.append((URL(fileURLWithPath: path), bookmark))
        }
        for url in vaultURLs {
            let owning = workspace.vaults.filter { url.path.hasPrefix(URL(fileURLWithPath: $0.path).standardizedFileURL.path + "/") }.max { $0.path.count < $1.path.count }
            append(url, bookmark: owning?.bookmark)
        }
        for item in workspace.files { append(url(for: item), bookmark: item.bookmark) }
        for recent in workspace.recentBoards { append(recent.reference.url, bookmark: recent.reference.bookmark) }
        for card in allCards { append(card.url, bookmark: member(id: card.id)?.bookmark) }
        boardDiscoveryTotal = sources.count
        var found: [DiscoveredBoard] = []
        for (url, bookmark) in sources {
            defer { boardDiscoveryDone += 1 }
            let root = bookmark.flatMap { (data: Data) -> URL? in
                var stale = false
                return try? URL(resolvingBookmarkData: data, options: [.withSecurityScope, .withoutUI], relativeTo: nil, bookmarkDataIsStale: &stale)
            }
            let snapshot = await Task.detached { () -> FileSnapshot? in
                let access = root?.startAccessingSecurityScopedResource() ?? false
                defer { if access { root?.stopAccessingSecurityScopedResource() } }
                return try? FileRepository.read(url)
            }.value
            guard let snapshot, KanbanMarker.isBoard(markdown: snapshot.text) else { continue }
            let projection = DocumentParser.parse(snapshot.text, filename: url.lastPathComponent)
            let name = projection.title.isEmpty ? url.deletingPathExtension().lastPathComponent : projection.title
            let vaultRoot = workspace.vaults.map { URL(fileURLWithPath: $0.path).standardizedFileURL }.filter { url.path.hasPrefix($0.path + "/") }.max { $0.path.count < $1.path.count }
            let parent = url.deletingLastPathComponent()
            let detail: String
            if let vaultRoot {
                let relative = parent.path.replacingOccurrences(of: vaultRoot.path, with: "").trimmingCharacters(in: CharacterSet(charactersIn: "/"))
                detail = relative.isEmpty ? vaultRoot.lastPathComponent : relative
            } else {
                detail = parent.path
            }
            found.append(DiscoveredBoard(url: url, name: name, detail: detail))
            if found.count % 10 == 0 {
                discoveredBoards = found.sorted { $0.url.path.localizedStandardCompare($1.url.path) == .orderedAscending }
            }
        }
        discoveredBoards = found.sorted { $0.url.path.localizedStandardCompare($1.url.path) == .orderedAscending }
        boardDiscoveryInProgress = false
        if boardDiscoveryQueued {
            boardDiscoveryQueued = false
            await discoverBoards()
        }
    }

    func visible(_ card: Card) -> Bool {
        if view == "Inbox" { return false }
        if let filter = workspace.filters.first(where: { $0.id.uuidString == view }) { return filter.matches(projection: card.projection, filename: card.url.lastPathComponent, status: status(card), isLocked: lock(for: card) != nil, isAvailable: card.snapshot != nil) && (search.isEmpty || matches(card, search)) }
        if let status = Workflow(rawValue: view.lowercased()), self.status(card) != status { return false }
        return search.isEmpty || matches(card, search)
    }
    func matches(_ card: Card, _ text: String) -> Bool { text.isEmpty || "\(card.projection?.title ?? card.url.lastPathComponent) \(card.projection?.preview ?? "")".localizedCaseInsensitiveContains(text) }
    func move(_ id: UUID, to status: Workflow?) {
        guard memberships[id] != nil else { return }
        guard !hasActiveAutomation(cardID: id) else {
            error = "This card has a T3 or automation task in progress. Mark it complete before moving the card."
            return
        }
        let old = memberships[id]?.override ?? cards.first(where: { $0.id == id })?.projection?.workflow ?? .triage
        workspace.place(id, in: status); reconcileSelection(); persist(); refresh()
        if let status { dispatchWorkspaceMoveAutomation(cardID: id, from: old, to: status) }
    }
    struct LeaderRead {
        let text: String
        let sourceURL: URL?
        let fileURL: URL?
        let obsidianURL: URL?
        let fileLabel: String
        let noteLinks: [LeaderChoice]
        var links: [LeaderChoice] {
            LeaderPayload.links(sourceURL: sourceURL, fileURL: fileURL, obsidianURL: obsidianURL, fileLabel: fileLabel, linkedNotes: noteLinks)
        }
    }
    /// The logical card under the Leader cursor: a whole workspace file or a
    /// Kanban card. A Kanban card whose text resolves to a wiki-linked note is
    /// treated as that note; otherwise it stays a task and uses its own text.
    enum LeaderFocus {
        case note(cardID: UUID)
        case task(boardID: UUID, itemID: Int)
    }
    func leaderFocus(cardID: UUID, itemID: Int?) -> LeaderFocus? {
        guard let card = card(id: cardID), let snapshot = card.snapshot else { return nil }
        guard let itemID else { return .note(cardID: cardID) }
        let board = KanbanBoard(markdown: snapshot.text)
        guard let item = board.columns.lazy.flatMap({ $0.cards }).first(where: { $0.id == itemID }) else { return nil }
        if let target = linkedTaskNote(board: card, item: item, loadIfNeeded: true) {
            return .note(cardID: target.id)
        }
        return .task(boardID: cardID, itemID: itemID)
    }

    func boardTaskJoins(board: Card, item: KanbanBoard.Item) -> JoinStack {
        if let target = linkedTaskNote(board: board, item: item, loadIfNeeded: false) {
            return workspace.joins(cardID: target.id)
        }
        return workspace.joins(cardID: board.id, itemID: item.id)
    }

    private func linkedTaskNote(board: Card, item: KanbanBoard.Item, loadIfNeeded: Bool) -> Card? {
        let text = ([item.text] + item.details).joined(separator: "\n")
        for reference in WikiReference.parse(text) where !reference.embedded {
            let candidates = wikiCandidates
            guard case .found(let index) = resolveWiki(reference, source: board.url, candidates: candidates) else { continue }
            let url = candidates[index].resolvingSymlinksInPath().standardizedFileURL
            if let target = cards.first(where: { $0.url.resolvingSymlinksInPath().standardizedFileURL == url }) ?? linkedCards[url] {
                return target
            }
            if loadIfNeeded, let target = loadFocusedLinkedCard(url: url) {
                return target
            }
        }
        return nil
    }

    /// Activating a reference opens the target as a normal card unless it is an
    /// Obsidian Kanban board. Level-two headings alone are not a board;
    /// explicit board opening remains available through the card actions.
    func presentsLinkedCardAsBoard(_ card: Card) -> Bool {
        guard let snapshot = card.snapshot else { return false }
        return KanbanMarker.isBoard(markdown: snapshot.text)
    }

    /// Load a vault-linked note on demand so a Kanban card that is only
    /// `[[File]]` resolves to that file without waiting for the vault task.
    func loadFocusedLinkedCard(url: URL) -> Card? {
        let url = url.standardizedFileURL
        if let existing = linkedCards[url] { return existing }
        guard let vault = workspace.vaults.filter({
            url.path.hasPrefix(URL(fileURLWithPath: $0.path).standardizedFileURL.path + "/")
        }).max(by: { $0.path.count < $1.path.count }) else { return nil }
        var stale = false
        guard let root = try? URL(resolvingBookmarkData: vault.bookmark, options: [.withSecurityScope, .withoutUI], relativeTo: nil, bookmarkDataIsStale: &stale), !stale else { return nil }
        let access = root.startAccessingSecurityScopedResource()
        defer { if access { root.stopAccessingSecurityScopedResource() } }
        guard let snapshot = try? FileRepository.read(url),
              let bookmark = try? url.bookmarkData(options: .withSecurityScope, includingResourceValuesForKeys: nil, relativeTo: nil) else { return nil }
        let membership = Membership(bookmark: bookmark, path: url.path)
        let card = Card(id: membership.id, url: url, snapshot: snapshot, projection: DocumentParser.parse(snapshot.text, filename: url.lastPathComponent), error: nil)
        linkedMemberships[membership.id] = membership
        linkedCards[url] = card
        return card
    }
    struct LeaderBoardTarget: Identifiable, Equatable {
        let cardID: UUID
        let url: URL
        let title: String
        var id: UUID { cardID }
    }
    func leaderBoardTargets(cardID: UUID, itemID: Int?) -> [LeaderBoardTarget] {
        guard let card = card(id: cardID), let snapshot = card.snapshot else { return [] }
        let sourceURL = card.url.resolvingSymlinksInPath().standardizedFileURL
        func loadedCard(url: URL, id: UUID?) -> Card? {
            if let id, let found = cards.first(where: { $0.id == id }) ?? linkedCards.values.first(where: { $0.id == id }) { return found }
            return cards.first(where: { $0.url.resolvingSymlinksInPath().standardizedFileURL == url }) ?? linkedCards[url]
        }
        func boardTarget(url: URL, title: String?, id: UUID?) -> LeaderBoardTarget? {
            guard let target = loadedCard(url: url, id: id), let targetSnapshot = target.snapshot,
                  KanbanBoardCommand.unavailableReason(markdown: targetSnapshot.text, alreadyOpen: false) == nil else { return nil }
            let label = title ?? target.projection?.title ?? url.deletingPathExtension().lastPathComponent
            return LeaderBoardTarget(cardID: target.id, url: url, title: label)
        }
        var targets: [LeaderBoardTarget] = []
        var seen = Set<URL>()
        if itemID == nil, let selfTarget = boardTarget(url: sourceURL, title: card.projection?.title, id: card.id) {
            // A workspace card that is itself a board is the direct target.
            return [selfTarget]
        }
        let text: String
        if let itemID {
            let board = KanbanBoard(markdown: snapshot.text)
            guard let item = board.columns.flatMap(\.cards).first(where: { $0.id == itemID }) else { return targets }
            text = ([item.text] + item.details).joined(separator: "\n")
        } else {
            text = snapshot.text
        }
        for reference in WikiReference.parse(text) {
            switch resolveWiki(reference, source: card.url, candidates: wikiCandidates) {
            case .found(let index):
                let url = wikiCandidates[index].resolvingSymlinksInPath().standardizedFileURL
                guard url != sourceURL, seen.insert(url).inserted else { continue }
                if let target = boardTarget(url: url, title: reference.label.isEmpty ? nil : reference.label, id: nil) {
                    targets.append(target)
                } else if !cards.contains(where: { $0.url.resolvingSymlinksInPath().standardizedFileURL == url }), linkedCards[url] == nil {
                    ensureVaultNote(url)
                }
            case .ambiguous, .missing:
                continue
            }
        }
        return targets
    }
    func linkedNoteLinks(text: String, source: URL) -> [LeaderChoice] {
        var seen = Set<URL>()
        var notes: [LeaderChoice] = []
        let sourceURL = source.resolvingSymlinksInPath().standardizedFileURL
        for reference in WikiReference.parse(text) where !reference.embedded {
            switch resolveWiki(reference, source: source, candidates: wikiCandidates) {
            case .found(let index):
                let url = wikiCandidates[index].resolvingSymlinksInPath().standardizedFileURL
                guard url != sourceURL, seen.insert(url).inserted else { continue }
                let label = reference.label.isEmpty ? url.deletingPathExtension().lastPathComponent : reference.label
                let value = (obsidianURL(for: url) ?? url).absoluteString
                notes.append(LeaderChoice(id: "note-\(url.path)", key: "", label: label, detail: url.path, value: value))
            case .ambiguous, .missing:
                continue
            }
        }
        return notes
    }
    func leaderRead(cardID: UUID, expected: Data, itemID: Int? = nil) throws -> LeaderRead {
        guard let source = card(id: cardID), let snapshot = source.snapshot, snapshot.revision == expected, let membership = member(id: cardID) else { throw FileError.changed }
        var stale = false
        let target = try URL(resolvingBookmarkData: membership.bookmark, options: [.withSecurityScope, .withoutUI], relativeTo: nil, bookmarkDataIsStale: &stale)
        guard !stale, target.standardizedFileURL == source.url.standardizedFileURL else { throw FileError.bookmarkUnavailable }
        let access = target.startAccessingSecurityScopedResource(); defer { if access { target.stopAccessingSecurityScopedResource() } }
        let current = try FileRepository.read(target)
        guard current.revision == expected else { throw FileError.changed }
        let text = try itemID.map { try KanbanEditor.taskMarkdown(markdown: current.text, itemID: $0) } ?? current.text
        let isTask = itemID != nil
        return LeaderRead(
            text: text,
            sourceURL: isTask ? nil : source.projection?.sourceURL,
            fileURL: isTask ? nil : target,
            obsidianURL: isTask ? nil : obsidianURL(for: target),
            fileLabel: isTask ? "Card" : "Source file",
            noteLinks: linkedNoteLinks(text: text, source: target)
        )
    }
    func leaderText(cardID: UUID, expected: Data, itemID: Int? = nil) throws -> String {
        try leaderRead(cardID: cardID, expected: expected, itemID: itemID).text
    }
    var revealInFinder: (URL) -> Void = { NSWorkspace.shared.activateFileViewerSelecting([$0]) }

    /// Re-read the development lock provider before an edit so a lock acquired
    /// while the menu was open blocks the editor. Observed locks are retained,
    /// matching the conservative behaviour of `poll()` and `save()`.
    @discardableResult func refreshLocks() -> Bool {
        do {
            let locks = try lockProvider.locks()
            lockProviderError = nil
            for lock in locks where !fixtureLocks.contains(where: { $0.path == lock.path }) {
                fixtureLocks.append(lock)
            }
            return true
        } catch {
            lockProviderError = error.localizedDescription
            return false
        }
    }

    /// An atomic replacement (including Crow's own save) can stale a linked
    /// note's bookmark. Renew it in place while keeping the membership identity.
    @discardableResult
    private func renewBookmark(for target: URL, cardID: UUID) -> Bool {
        let access = target.startAccessingSecurityScopedResource()
        defer { if access { target.stopAccessingSecurityScopedResource() } }
        guard let bookmark = try? target.bookmarkData(options: .withSecurityScope, includingResourceValuesForKeys: nil, relativeTo: nil) else { return false }
        if let index = workspace.files.firstIndex(where: { $0.id == cardID }) {
            guard workspace.files[index].bookmark != bookmark || workspace.files[index].path != target.path else { return true }
            workspace.files[index].bookmark = bookmark
            workspace.files[index].path = target.path
            persist()
            return true
        }
        guard var membership = linkedMemberships[cardID] else { return false }
        membership.bookmark = bookmark
        membership.path = target.path
        linkedMemberships[cardID] = membership
        return true
    }

    private func resolvedSourceURL(cardID: UUID) throws -> URL {
        guard let source = card(id: cardID), let membership = member(id: cardID) else { throw LeaderActionError.unavailable }
        var stale = false
        guard let target = try? URL(
            resolvingBookmarkData: membership.bookmark,
            options: [.withSecurityScope, .withoutUI],
            relativeTo: nil,
            bookmarkDataIsStale: &stale
        ), target.standardizedFileURL == source.url.standardizedFileURL else {
            throw LeaderActionError.unavailable
        }
        if stale { renewBookmark(for: target, cardID: cardID) }
        return target
    }

    /// Resolve the captured card to the editor it should open. Reads only the
    /// in-memory projection; the existing editor and save path keep their own
    /// disk, revision and lock checks.
    func leaderEditTarget(cardID: UUID, expected: Data, itemID: Int? = nil) throws -> LeaderEditTarget {
        guard let card = card(id: cardID), let snapshot = card.snapshot, snapshot.revision == expected else {
            throw LeaderActionError.stale
        }
        guard refreshLocks() else {
            throw LeaderActionError.lockStateUnavailable(reason: lockProviderError ?? "The development lock provider is unavailable.")
        }
        if let lock = lock(for: card) { throw LeaderActionError.locked(owner: lock.owner) }
        _ = try leaderSourceFile(cardID: cardID)
        guard let itemID else { return .note(cardID) }
        let board = KanbanBoard(markdown: snapshot.text)
        guard let item = board.columns.lazy.flatMap({ $0.cards }).first(where: { $0.id == itemID }) else {
            throw LeaderActionError.stale
        }
        return .task(boardID: cardID, itemID: itemID, text: item.text, revision: snapshot.revision)
    }

    /// Resolve the exact file Finder should select. A board task reveals its
    /// owning board file; a linked note is never substituted.
    func leaderSourceFile(cardID: UUID) throws -> URL {
        let target = try resolvedSourceURL(cardID: cardID)
        let access = target.startAccessingSecurityScopedResource()
        defer { if access { target.stopAccessingSecurityScopedResource() } }
        var isDirectory: ObjCBool = false
        guard FileManager.default.fileExists(atPath: target.path, isDirectory: &isDirectory),
              !isDirectory.boolValue,
              FileManager.default.isReadableFile(atPath: target.path) else {
            throw LeaderActionError.unavailable
        }
        return target
    }

    /// Cheap in-memory availability for the popup. Dispatch performs the full
    /// authority, lock and revision recheck.
    func leaderEditDisabledReason(cardID: UUID, itemID: Int?) -> String? {
        if let focus = leaderFocus(cardID: cardID, itemID: itemID), case .note(let id) = focus, id != cardID {
            return leaderEditDisabledReason(cardID: id, itemID: nil)
        }
        guard let card = card(id: cardID), let snapshot = card.snapshot else { return "The source file is unavailable." }
        if let error = lockProviderError { return "Lock state is unavailable: \(error)" }
        if let lock = lock(for: card) { return "Locked by \(lock.owner)." }
        if let itemID {
            let board = KanbanBoard(markdown: snapshot.text)
            guard board.columns.contains(where: { $0.cards.contains(where: { $0.id == itemID }) }) else {
                return "This card is no longer in the board."
            }
        }
        guard member(id: cardID) != nil else { return "The source file reference is unavailable." }
        return nil
    }

    func leaderRevealDisabledReason(cardID: UUID, itemID: Int? = nil) -> String? {
        guard let focus = leaderFocus(cardID: cardID, itemID: itemID) else { return "This card is no longer in the board." }
        switch focus {
        case .task:
            return "This card has no linked file to reveal."
        case .note(let id):
            guard card(id: id)?.snapshot != nil else { return "The source file is unavailable." }
            guard member(id: id) != nil else { return "The source file reference is unavailable." }
            return nil
        }
    }

    func agentTaskTitle(cardID: UUID, itemID: Int) -> String? {
        guard let text = taskText(cardID: cardID, itemID: itemID) else { return nil }
        let first = text.split(separator: "\n").first.map(String.init) ?? text
        let trimmed = first.trimmingCharacters(in: .whitespacesAndNewlines)
        let stripped = trimmed.replacingOccurrences(of: #"^[-*+]\s*\[[ xX]\]\s*"#, with: "", options: .regularExpression)
        return stripped.isEmpty ? "Board card" : stripped
    }

    /// The title Crow shows for an agent target. A task resolved to a linked
    /// note uses that note's title; a plain task uses its own displayed title.
    func agentDisplayTitle(cardID: UUID, itemID: Int? = nil) -> String {
        if let itemID {
            if let focus = leaderFocus(cardID: cardID, itemID: itemID), case .note(let noteID) = focus {
                return agentDisplayTitle(cardID: noteID, itemID: nil)
            }
            return agentTaskTitle(cardID: cardID, itemID: itemID) ?? "Board card"
        }
        guard let card = card(id: cardID) else { return "Agent session" }
        return card.projection?.title ?? card.url.deletingPathExtension().lastPathComponent
    }
    func leaderRenderedText(_ read: LeaderRead, cardID: UUID) -> String {
        guard let card = card(id: cardID) else { return read.text }
        return LeaderText.rendered(read.text) { target in
            guard let ref = WikiReference.parse("![[\(target)]]").first else { return nil }
            switch resolveWiki(ref, source: card.url, candidates: wikiCandidates) {
            case .found(let index):
                let url = wikiCandidates[index]
                let targetCard = cards.first(where: { $0.url.resolvingSymlinksInPath().standardizedFileURL == url }) ?? linkedCards[url]
                if let snapshot = targetCard?.snapshot { return WikiResolver.excerpt(ref.fragment, markdown: snapshot.text) }
                ensureVaultNote(url)
                return nil
            case .ambiguous, .missing:
                return nil
            }
        }
    }
    func agentReferenceURLs(cardID: UUID) -> [URL] {
        workspace.joins(cardID: cardID).items.compactMap { item -> URL? in
            guard let file = item.file else { return nil }
            if let bookmark = file.bookmark {
                var stale = false
                if let resolved = try? URL(resolvingBookmarkData: bookmark, options: [.withSecurityScope, .withoutUI], relativeTo: nil, bookmarkDataIsStale: &stale), !stale {
                    return resolved
                }
            }
            return file.url
        }
    }

    func promptFolderURL() -> URL? {
        guard let bookmark = workspace.promptFolderBookmark else {
            return workspace.promptFolderPath.map { URL(fileURLWithPath: $0) }
        }
        var stale = false
        return try? URL(resolvingBookmarkData: bookmark, options: [.withSecurityScope, .withoutUI], relativeTo: nil, bookmarkDataIsStale: &stale)
    }

    func choosePromptFolder() {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.prompt = "Use Prompt Folder"
        guard panel.runModal() == .OK, let url = panel.url else { return }
        do {
            workspace.promptFolderBookmark = try url.bookmarkData(options: .withSecurityScope, includingResourceValuesForKeys: nil, relativeTo: nil)
            workspace.promptFolderPath = url.path
            persist()
        } catch { self.error = "The prompt folder could not be saved: \(error.localizedDescription)" }
    }

    func clearPromptFolder() {
        workspace.promptFolderBookmark = nil
        workspace.promptFolderPath = nil
        persist()
    }

    func enclosingObsidianVault(for file: URL) -> URL? {
        var directory = file.deletingLastPathComponent().resolvingSymlinksInPath().standardizedFileURL
        while directory.path != "/" {
            if FileManager.default.fileExists(atPath: directory.appendingPathComponent(".obsidian").path) { return directory }
            directory.deleteLastPathComponent()
        }
        return nil
    }
    func obsidianURL(for file: URL) -> URL? {
        let path = file.resolvingSymlinksInPath().standardizedFileURL.path
        let roots = workspace.vaults.compactMap { vault -> (String, URL)? in
            let url = URL(fileURLWithPath: vault.path).resolvingSymlinksInPath().standardizedFileURL
            return path.hasPrefix(url.path + "/") ? (url.path, url) : nil
        }
        let connected = roots.max(by: { $0.0.count < $1.0.count })?.1
        let root = enclosingObsidianVault(for: file) ?? connected
        guard let root else { return nil }
        let relative = String(path.dropFirst(root.path.count + 1))
        let note = (relative as NSString).deletingPathExtension
        var components = URLComponents()
        components.scheme = "obsidian"
        components.host = "open"
        components.queryItems = [
            URLQueryItem(name: "vault", value: root.lastPathComponent),
            URLQueryItem(name: "file", value: note)
        ]
        return components.url
    }
    func obsidianAppURL(cardID: UUID) -> URL? {
        guard let card = card(id: cardID) else { return nil }
        return obsidianURL(for: card.url)
    }
    func resolveBoardRef(_ ref: OpenBoardRef) -> UUID? {
        if let id = ref.cardID, let card = card(id: id), card.url.resolvingSymlinksInPath().standardizedFileURL.path == ref.path {
            return id
        }
        if let card = cards.first(where: { $0.url.resolvingSymlinksInPath().standardizedFileURL.path == ref.path }) {
            return card.id
        }
        if let card = linkedCards.values.first(where: { $0.url.resolvingSymlinksInPath().standardizedFileURL.path == ref.path }) {
            return card.id
        }
        return nil
    }
    func registerOpenBoard(cardID: UUID) {
        guard let card = card(id: cardID) else { return }
        let path = card.url.resolvingSymlinksInPath().standardizedFileURL.path
        let title = card.projection?.title ?? card.url.deletingPathExtension().lastPathComponent
        let workspaceID = cards.contains(where: { $0.id == cardID }) ? cardID : nil
        if let index = workspace.openBoards.firstIndex(where: { $0.path == path }) {
            workspace.openBoards[index].cardID = workspaceID
            workspace.openBoards[index].title = title
        } else {
            workspace.openBoards.append(OpenBoardRef(path: path, cardID: workspaceID, title: title))
        }
        workspace.currentBoardPath = path
        persist()
    }
    func setCurrentBoardPath(_ path: String?) {
        guard workspace.currentBoardPath != path else { return }
        workspace.currentBoardPath = path
        persist()
    }
    func closeOpenBoard(path: String) {
        workspace.openBoards.removeAll { $0.path == path }
        if workspace.currentBoardPath == path {
            workspace.currentBoardPath = workspace.openBoards.last?.path
        }
        persist()
    }
    struct PreparedT3Draft {
        let url: URL
        let includedJoinIDs: [UUID]
    }

    func prepareT3Draft(cardID: UUID, expected: Data, itemID: Int?, payload: T3PayloadKind, link: URL?, project: T3Project) throws -> PreparedT3Draft {
        guard T3DraftLink.isValidRepository(project.repository) else { throw T3DraftLink.LinkError.invalidRepository }
        let read = try leaderRead(cardID: cardID, expected: expected, itemID: itemID)
        let payloadText = try t3PayloadText(read, payload: payload, link: link, cardID: cardID)
        let joins = workspace.joins(cardID: cardID, itemID: itemID)
        let text = AgentHandoff.t3Text(
            joins: joins,
            payload: payloadText,
            title: agentDisplayTitle(cardID: cardID, itemID: itemID)
        )
        return PreparedT3Draft(
            url: try T3DraftLink.make(text: text, repository: project.repository),
            includedJoinIDs: joins.items.map(\.id)
        )
    }

    private func t3PayloadText(_ read: LeaderRead, payload: T3PayloadKind, link: URL?, cardID: UUID) throws -> String {
        switch payload {
        case .text: return read.text
        case .renderedText: return leaderRenderedText(read, cardID: cardID)
        case .link:
            guard let link else { throw T3DraftLink.LinkError.empty }
            return link.absoluteString
        case .file: throw T3DraftLink.LinkError.empty
        }
    }

    var t3CatalogPath: String {
        ProcessInfo.processInfo.environment["CROW_T3_PROJECTS_PATH"] ?? T3ProjectCatalog.defaultPath.path
    }
    var t3CLIAvailable: Bool { T3CLI.discoverExecutable() != nil }

    /// The stable automation key for a workspace card or an opened board task.
    func automationCardKey(cardID: UUID, itemID: Int? = nil) -> String? {
        guard let card = card(id: cardID) else { return nil }
        if let itemID {
            return "board:\(card.url.resolvingSymlinksInPath().standardizedFileURL.path)#\(itemID)"
        }
        return "workspace:\(cardID.uuidString)"
    }

    func boardItem(cardID: UUID, itemID: Int) -> KanbanBoard.Item? {
        guard let card = card(id: cardID), let snapshot = card.snapshot else { return nil }
        return KanbanBoard(markdown: snapshot.text).columns.lazy.flatMap(\.cards).first { $0.id == itemID }
    }

    struct T3HandoffTarget {
        let cardID: UUID
        let itemID: Int?
        let revision: Data
    }
    /// Splits the logical focus from the tracking identity. The payload is read
    /// from the focus (a board task that links a note reads the note), while
    /// tracking stays on the originating board task so its indicator, duplicate
    /// guard, completion and movement guard belong to that task.
    struct T3HandoffTargets {
        let payload: T3HandoffTarget
        let trackingCardID: UUID
        let trackingItemID: Int?
        let trackingRevision: Data?
    }
    func t3HandoffTargets(cardID: UUID, itemID: Int?) -> T3HandoffTargets? {
        guard let focus = leaderFocus(cardID: cardID, itemID: itemID) else { return nil }
        let payload: T3HandoffTarget
        switch focus {
        case .note(let id):
            guard let revision = card(id: id)?.snapshot?.revision else { return nil }
            payload = T3HandoffTarget(cardID: id, itemID: nil, revision: revision)
        case .task(let boardID, let taskID):
            guard let revision = card(id: boardID)?.snapshot?.revision else { return nil }
            payload = T3HandoffTarget(cardID: boardID, itemID: taskID, revision: revision)
        }
        if let itemID, let revision = card(id: cardID)?.snapshot?.revision {
            return T3HandoffTargets(
                payload: payload, trackingCardID: cardID, trackingItemID: itemID, trackingRevision: revision
            )
        }
        return T3HandoffTargets(
            payload: payload, trackingCardID: payload.cardID, trackingItemID: nil, trackingRevision: nil
        )
    }

    /// Starts an explicit, user-initiated T3 run through the supported CLI. A
    /// run is recorded only after T3 confirms a thread identity; failed or
    /// uncertain launches never create an indicator and are never retried here.
    /// `trackingCardID`/`trackingItemID` identify where the run attaches, which
    /// can differ from the payload card when a board task links a note.
    func startManualT3(
        cardID: UUID,
        expected: Data,
        itemID: Int?,
        trackingCardID: UUID? = nil,
        trackingItemID: Int? = nil,
        trackingRevision: Data? = nil,
        payload: T3PayloadKind,
        link: URL?,
        project: T3Project
    ) -> Result<ManualT3Start, ManualT3StartError> {
        guard project.canStartWithCLI else {
            let message = "\(project.title) cannot be started from the command line. \(T3ProjectCatalog.configurationGuidance(path: t3CatalogPath))"
            error = message
            announce(message)
            return .failure(.invalidProject(message))
        }
        let trackingCard = trackingCardID ?? cardID
        let trackingItem = trackingItemID ?? itemID
        guard let key = automationCardKey(cardID: trackingCard, itemID: trackingItem) else {
            error = ManualT3StartError.stale.localizedDescription
            return .failure(.stale)
        }
        let trackingTitle: String?
        let trackingFingerprint: Data?
        let columnID: String
        if let trackingItem {
            guard let board = card(id: trackingCard), let snapshot = board.snapshot else {
                error = ManualT3StartError.stale.localizedDescription
                return .failure(.stale)
            }
            if let trackingRevision, trackingRevision != snapshot.revision {
                error = ManualT3StartError.stale.localizedDescription
                return .failure(.stale)
            }
            let parsed = KanbanBoard(markdown: snapshot.text)
            guard let item = parsed.columns.lazy.flatMap(\.cards).first(where: { $0.id == trackingItem }) else {
                error = ManualT3StartError.stale.localizedDescription
                return .failure(.stale)
            }
            let column = parsed.columns.first { $0.cards.contains(where: { $0.id == trackingItem }) }
            trackingTitle = item.text
            trackingFingerprint = snapshot.revision
            columnID = ManualT3.boardKey(
                path: board.url.resolvingSymlinksInPath().standardizedFileURL.path,
                itemID: column?.id ?? trackingItem
            )
        } else if let card = card(id: trackingCard) {
            trackingTitle = nil
            trackingFingerprint = nil
            columnID = "workflow:\(status(card).rawValue)"
        } else {
            error = ManualT3StartError.stale.localizedDescription
            return .failure(.stale)
        }
        guard workspace.attachedRuns(cardKey: key, itemTitle: trackingTitle, cardRevision: trackingFingerprint)
            .filter(\.isManual).isEmpty else {
            let message = ManualT3StartError.duplicate.localizedDescription
            error = message
            announce(message)
            return .failure(.duplicate)
        }
        do {
            if let trackingItem, let trackingRevision {
                _ = try leaderRead(cardID: trackingCard, expected: trackingRevision, itemID: trackingItem)
            }
            let read = try leaderRead(cardID: cardID, expected: expected, itemID: itemID)
            let payloadText = try t3PayloadText(read, payload: payload, link: link, cardID: cardID)
            let joins = workspace.joins(cardID: cardID, itemID: itemID)
            let text = AgentHandoff.t3Text(
                joins: joins,
                payload: payloadText,
                title: agentDisplayTitle(cardID: cardID, itemID: itemID)
            )
            let cardTitle = trackingTitle ?? agentDisplayTitle(cardID: cardID, itemID: itemID)
            let handoff = T3Handoff(
                prompt: text,
                project: project.id,
                repository: project.repository,
                model: nil,
                ruleID: ManualT3.ruleID,
                cardKey: key,
                provider: nil
            )
            let launcher = manualT3Launcher ?? CrowT3Launcher(projects: t3Projects)
            let started: T3CLIThreadStart
            switch launcher.launch(handoff) {
            case .started(let threadID):
                started = T3CLIThreadStart(threadID: threadID)
            case .startedRun(let thread):
                started = thread
            case .failed(let reason):
                error = "T3 Code could not start the run: \(reason)"
                announce(error ?? reason)
                return .failure(.launch(reason))
            case .draftOpened(_, let reason):
                error = "T3 Code prepared a draft instead of starting a run: \(reason)"
                announce(error ?? reason)
                return .failure(.launch(reason))
            }
            let run = AutomationRun.manualT3(
                thread: started,
                cardKey: key,
                columnID: columnID,
                cardTitle: cardTitle,
                cardRevision: trackingFingerprint,
                project: project
            )
            workspace.appendAutomationRuns([run])
            if !joins.items.isEmpty {
                let consumed = workspace.consumeJoins(cardID: cardID, itemID: itemID, ids: joins.items.map(\.id))
                workspace.recordT3Restore(cardID: cardID, itemID: itemID, items: consumed)
            }
            let persisted = persist()
            if persisted {
                automationNotice = "Started T3 Code in \(project.title). Tracking this card until the run settles."
                announce(automationNotice ?? "Started T3 Code.")
            } else {
                // The run exists in T3 and stays tracked in memory, but the
                // record is not durable. Never claim otherwise.
                let reason = error ?? "The workspace could not be saved."
                automationNotice = nil
                let message = "T3 Code started in \(project.title), but Crow could not save the tracking record. Tracking is kept for this session only and will be lost if Crow quits. \(reason)"
                error = message
                announce(message)
            }
            return .success(ManualT3Start(run: run, persisted: persisted))
        } catch {
            if case FileError.changed = error {
                self.error = ManualT3StartError.stale.localizedDescription
                announce(self.error ?? "The card changed.")
                return .failure(.stale)
            }
            let message = (error as? LocalizedError)?.errorDescription ?? error.localizedDescription
            self.error = "T3 Code could not start the run: \(message)"
            announce(self.error ?? message)
            return .failure(.launch(message))
        }
    }

    /// Stops tracking the card's manual T3 run without touching the T3 process.
    /// With an item id only that task's run is cleared. Without one, every
    /// manual run on the card is cleared, including board runs detached by an
    /// external edit, so an unlinked run can always be found and removed.
    @discardableResult
    func completeManualT3(cardID: UUID, itemID: Int? = nil) -> Bool {
        guard let card = card(id: cardID) else { return false }
        let workspaceKey = "workspace:\(cardID.uuidString)"
        let boardPath = card.url.resolvingSymlinksInPath().standardizedFileURL.path
        let itemKey = itemID.flatMap { automationCardKey(cardID: cardID, itemID: $0) }
        let count = workspace.completeManualT3Runs { run in
            if let itemKey { return run.cardKey == itemKey }
            return run.cardKey == workspaceKey || ManualT3.boardLocation(of: run.cardKey)?.path == boardPath
        }
        guard count > 0 else { return false }
        persist()
        automationNotice = "Stopped tracking the T3 Code run. It continues in T3."
        announce(automationNotice ?? "Stopped tracking the T3 Code run.")
        return true
    }
    @discardableResult func moveWorkspaceCard(_ id: UUID, to destination: Workflow) -> Bool {
        guard workspaceError == nil, selected == id, let card = cards.first(where: { $0.id == id }), visible(card), status(card) != destination else { return false }
        guard !hasActiveAutomation(cardID: id) else { error = "This card has a T3 or automation task in progress. Mark it complete before moving the card."; return false }
        let old = status(card)
        let first = cards.first(where: { status($0) == destination && $0.id != id })?.id
        workspace.placeAtTop(id, in: destination, before: first)
        let order = Dictionary(uniqueKeysWithValues: workspace.files.enumerated().map { ($0.element.id, $0.offset) })
        cards.sort { (order[$0.id] ?? Int.max) < (order[$1.id] ?? Int.max) }
        reconcileSelection()
        if selected == id { navigationRequest += 1 } else { announce("Moved to \(destination.label).") }
        persist()
        dispatchWorkspaceMoveAutomation(cardID: id, from: old, to: destination)
        return true
    }
    @discardableResult func moveKanbanItem(boardID: UUID, itemID: Int, destinationID: Int, expected: Data, vertical: Int = 0) -> Bool {
        guard !editing, let source = card(id: boardID), let snapshot = source.snapshot,
              snapshot.revision == expected, let member = member(id: boardID) else { error = "The board changed. Reload it before moving a card."; refresh(); return false }
        guard !hasActiveAutomation(cardID: boardID, itemID: itemID) else { error = "This card has a T3 or automation task in progress. Mark it complete before moving the card."; return false }
        let sourceBoard = KanbanBoard(markdown: snapshot.text)
        let oldColumn = sourceBoard.columns.first { $0.cards.contains(where: { $0.id == itemID }) }
        let boardPath = source.url.resolvingSymlinksInPath().standardizedFileURL.path
        do {
            let locks = try lockProvider.locks()
            lockProviderError = nil
            for lock in locks where !fixtureLocks.contains(where: { $0.path == lock.path }) { fixtureLocks.append(lock) }
            guard lock(for: source) == nil else { error = "This board is locked. The card was not moved."; return false }
            let updated = try KanbanEditor.move(markdown: snapshot.text, itemID: itemID, destinationID: destinationID, vertical: vertical)
            var stale = false
            let target = try URL(resolvingBookmarkData: member.bookmark, options: [.withSecurityScope, .withoutUI], relativeTo: nil, bookmarkDataIsStale: &stale)
            guard target.standardizedFileURL == source.url.standardizedFileURL else { throw FileError.bookmarkUnavailable }
            let access = target.startAccessingSecurityScopedResource(); defer { if access { target.stopAccessingSecurityScopedResource() } }
            let saved = try FileRepository.save(updated, to: target, expected: expected)
            updateSnapshot(saved, for: source)
            refresh()
            let afterBoard = KanbanBoard(markdown: saved.text)
            var movedColumn: KanbanBoard.Column?
            var newItemID = itemID
            if let sourceIndex = sourceBoard.columns.firstIndex(where: { $0.id == oldColumn?.id }),
               let destinationIndex = sourceBoard.columns.firstIndex(where: { $0.id == destinationID }),
               destinationIndex < afterBoard.columns.count {
                let column = afterBoard.columns[destinationIndex]
                movedColumn = column
                if sourceIndex != destinationIndex {
                    newItemID = column.cards.first?.id ?? itemID
                } else if let oldCardIndex = oldColumn?.cards.firstIndex(where: { $0.id == itemID }) {
                    let newIndex = vertical < 0 ? max(0, oldCardIndex - 1) : (vertical > 0 ? min(column.cards.count - 1, oldCardIndex + 1) : oldCardIndex)
                    newItemID = column.cards.indices.contains(newIndex) ? column.cards[newIndex].id : itemID
                }
            }
            if let oldColumn { dispatchDestinationAutomation(cardID: boardID, itemID: newItemID, columnID: "board:\(boardPath)#\(oldColumn.id)", columnName: oldColumn.title, kind: .removed) }
            if let movedColumn {
                let oldDestinationID = sourceBoard.columns.first(where: { $0.id == destinationID })?.id
                let previous = oldDestinationID != nil && oldDestinationID != movedColumn.id ? "board:\(boardPath)#\(oldDestinationID!)" : nil
                let sameTitle = afterBoard.columns.filter { $0.title == movedColumn.title }
                let occurrence = (sameTitle.firstIndex(where: { $0.id == movedColumn.id }) ?? 0) + 1
                dispatchDestinationAutomation(cardID: boardID, itemID: newItemID, columnID: "board:\(boardPath)#\(movedColumn.id)", columnName: movedColumn.title, kind: .added, previousColumnID: previous, columnOccurrence: occurrence, columnOccurrences: sameTitle.count)
            }
            return true
        } catch FileError.changed {
            error = "The board changed on disk. The card was not moved; Crow will reload it."
            reloadLinked(source); refresh(); return false
        } catch {
            self.error = "The card was not moved: \(error.localizedDescription)"
            return false
        }
    }
    @discardableResult func removeKanbanItem(boardID: UUID, itemID: Int, expected: Data) -> Bool {
        guard !editing, let source = card(id: boardID), let snapshot = source.snapshot,
              snapshot.revision == expected, let member = member(id: boardID) else { error = "The board changed. Reload it before removing a card."; refresh(); return false }
        do {
            let locks = try lockProvider.locks()
            lockProviderError = nil
            for lock in locks where !fixtureLocks.contains(where: { $0.path == lock.path }) { fixtureLocks.append(lock) }
            guard lock(for: source) == nil else { error = "This board is locked. The card was not removed."; return false }
            let updated = try KanbanEditor.remove(markdown: snapshot.text, itemID: itemID)
            var stale = false
            let target = try URL(resolvingBookmarkData: member.bookmark, options: [.withSecurityScope, .withoutUI], relativeTo: nil, bookmarkDataIsStale: &stale)
            guard target.standardizedFileURL == source.url.standardizedFileURL else { throw FileError.bookmarkUnavailable }
            let access = target.startAccessingSecurityScopedResource(); defer { if access { target.stopAccessingSecurityScopedResource() } }
            let saved = try FileRepository.save(updated, to: target, expected: expected)
            updateSnapshot(saved, for: source)
            refresh()
            return true
        } catch FileError.changed {
            error = "The board changed on disk. The card was not removed; Crow will reload it."
            reloadLinked(source); refresh(); return false
        } catch {
            self.error = "The card was not removed: \(error.localizedDescription)"
            return false
        }
    }
    @discardableResult func editKanbanItem(boardID: UUID, itemID: Int, text: String, expected: Data) -> Bool {
        guard !editing, let source = card(id: boardID), let snapshot = source.snapshot,
              snapshot.revision == expected, let member = member(id: boardID) else { error = "The board changed. Reload it before editing a card."; refresh(); return false }
        do {
            let locks = try lockProvider.locks()
            lockProviderError = nil
            for lock in locks where !fixtureLocks.contains(where: { $0.path == lock.path }) { fixtureLocks.append(lock) }
            guard lock(for: source) == nil else { error = "This board is locked. The card was not edited."; return false }
            let updated = try KanbanEditor.editText(markdown: snapshot.text, itemID: itemID, text: text)
            var stale = false
            let target = try URL(resolvingBookmarkData: member.bookmark, options: [.withSecurityScope, .withoutUI], relativeTo: nil, bookmarkDataIsStale: &stale)
            guard target.standardizedFileURL == source.url.standardizedFileURL else { throw FileError.bookmarkUnavailable }
            let access = target.startAccessingSecurityScopedResource(); defer { if access { target.stopAccessingSecurityScopedResource() } }
            let saved = try FileRepository.save(updated, to: target, expected: expected)
            updateSnapshot(saved, for: source)
            refresh()
            return true
        } catch FileError.changed {
            error = "The board changed on disk. The card was not edited; Crow will reload it."
            reloadLinked(source); refresh(); return false
        } catch {
            self.error = "The card was not edited: \(error.localizedDescription)"
            return false
        }
    }
    func updateSnapshot(_ snapshot: FileSnapshot, for card: Card) {
        if let index = cards.firstIndex(where: { $0.id == card.id }) {
            cards[index].snapshot = snapshot
            cards[index].projection = DocumentParser.parse(snapshot.text, filename: card.url.lastPathComponent)
        } else if var linked = linkedCards[card.url.standardizedFileURL] {
            linked.snapshot = snapshot
            linked.projection = DocumentParser.parse(snapshot.text, filename: card.url.lastPathComponent)
            linkedCards[card.url.standardizedFileURL] = linked
        }
    }
    func reloadLinked(_ card: Card) {
        guard linkedCards[card.url.standardizedFileURL] != nil else { return }
        let access = card.url.startAccessingSecurityScopedResource(); defer { if access { card.url.stopAccessingSecurityScopedResource() } }
        if let snapshot = try? FileRepository.read(card.url) { updateSnapshot(snapshot, for: card) }
    }
    @discardableResult func moveWorkspaceSelection(_ direction: String) -> Bool {
        guard let id = selected, let card = cards.first(where: { $0.id == id }), workspaceError == nil else { return false }
        guard !hasActiveAutomation(cardID: id) else { error = "This card has a T3 or automation task in progress. Mark it complete before moving the card."; return false }
        let current = status(card)
        var newStatus: Workflow?
        if direction == "moveUp" || direction == "moveDown" {
            let visible = cards.filter { status($0) == current && self.visible($0) }
            guard let row = visible.firstIndex(where: { $0.id == id }) else { return false }
            let neighbor = row + (direction == "moveUp" ? -1 : 1)
            guard visible.indices.contains(neighbor) else { return false }
            workspace.reposition(id, relativeTo: visible[neighbor].id, after: direction == "moveDown")
        } else {
            let statuses = Workflow.allCases
            guard let index = statuses.firstIndex(of: current) else { return false }
            let targetIndex = index + (direction == "moveLeft" ? -1 : 1)
            guard statuses.indices.contains(targetIndex) else { return false }
            let target = statuses[targetIndex]
            let first = cards.first(where: { status($0) == target && $0.id != id })?.id
            workspace.placeAtTop(id, in: target, before: first)
            newStatus = target
            if Workflow(rawValue: view.lowercased()) != nil { view = target.label; workspace.activeView = view }
        }
        let order = Dictionary(uniqueKeysWithValues: workspace.files.enumerated().map { ($0.element.id, $0.offset) })
        cards.sort { (order[$0.id] ?? Int.max) < (order[$1.id] ?? Int.max) }
        if let moved = cards.first(where: { $0.id == id }), !visible(moved) { search = ""; view = "All work"; workspace.activeView = view }
        selected = id; persist()
        if let newStatus { dispatchWorkspaceMoveAutomation(cardID: id, from: current, to: newStatus) }
        return true
    }
    func promptMoveSelected() {
        if selected != nil { showingMove = true }
    }
    func open(_ card: Card) { if focused == card.id { return }; if focused != nil && !close() { return }; selected = card.id; focused = card.id; editing = false }
    func beginEdit() { guard lockProviderError == nil, let card = allCards.first(where: { $0.id == focused }), lock(for: card) == nil, let snapshot = card.snapshot else { return }; draft = snapshot.text; baselineText = snapshot.text; baseline = snapshot.revision; conflict = nil; editing = true }
    var dirty: Bool { editing && !FileRepository.equivalentEditorText(draft, baselineText) }
    var hasDirtyAgentDrafts: Bool { agentDrafts.values.contains { $0.dirty } }
    func saveCurrentDraft() {
        if agentManager?.presentedSessionID != nil { _ = agentManager?.savePresented(); return }
        if let cardID = focused ?? selected, agentDrafts[AgentTarget(cardID: cardID)]?.dirty == true {
            _ = saveAgentDraft(cardID: cardID)
            return
        }
        if let cardID = focused ?? selected,
           let target = agentDrafts.keys.first(where: { $0.cardID == cardID && agentDrafts[$0]?.dirty == true }) {
            _ = saveAgentDraft(cardID: target.cardID, itemID: target.itemID)
            return
        }
        _ = save()
    }
    @discardableResult func close() -> Bool {
        let dirtyAgentTargets = agentDrafts.filter { $0.value.dirty }.map(\.key)
        if dirty || !dirtyAgentTargets.isEmpty {
            let alert = NSAlert(); alert.messageText = "Save changes to this draft?"; alert.informativeText = "Your changes have not been saved to the Markdown file."
            alert.addButton(withTitle: "Keep editing"); alert.addButton(withTitle: "Discard draft"); alert.addButton(withTitle: "Save changes")
            switch alert.runModal() {
            case .alertSecondButtonReturn: break
            case .alertThirdButtonReturn:
                if dirty, !save() { return false }
                for target in dirtyAgentTargets where !saveAgentDraft(cardID: target.cardID, itemID: target.itemID) { return false }
            default: return false
            }
        }
        focused = nil; editing = false; conflict = nil
        return true
    }
    @discardableResult func save() -> Bool {
        guard let card = allCards.first(where: { $0.id == focused }), let baseline else { return false }
        guard conflict == nil else { return false }
        guard card.snapshot != nil, let member = member(id: card.id) else { error = "The file is unavailable. Your draft is preserved; locate or retry the file before saving."; return false }
        var stale = false
        guard let target = try? URL(resolvingBookmarkData: member.bookmark, options: [.withSecurityScope, .withoutUI], relativeTo: nil, bookmarkDataIsStale: &stale), target.standardizedFileURL == card.url.standardizedFileURL else {
            error = "The file reference changed. Retry to refresh its location before saving."; return false
        }
        do { let current = try lockProvider.locks(); lockProviderError = nil; for lock in current where !fixtureLocks.contains(where: { $0.path == lock.path }) { fixtureLocks.append(lock) } }
        catch { lockProviderError = error.localizedDescription; self.error = "Lock state is unavailable. Your draft is preserved."; return false }
        guard lock(for: card) == nil else { error = "This file is locked by \(lock(for: card)?.owner ?? "another system"). Your draft is preserved."; return false }
        let access = target.startAccessingSecurityScopedResource(); defer { if access { target.stopAccessingSecurityScopedResource() } }
        do { let saved = try FileRepository.save(FileRepository.preservingLineEndings(draft, baseline: baselineText), to: target, expected: baseline); renewBookmark(for: target, cardID: card.id); updateSnapshot(saved, for: card); editing = false; refresh(); return true }
        catch FileError.changed {
            do { conflict = try FileRepository.read(card.url) }
            catch { self.error = error.localizedDescription }
            return false
        }
        catch { self.error = error.localizedDescription; return false }
    }
    // MARK: - Agent drafts (separate from the normal focused editor)

    func agentDisabledReason(cardID: UUID, itemID: Int? = nil) -> String? {
        guard let card = card(id: cardID), card.snapshot != nil else { return "The source file is unavailable." }
        if let error = lockProviderError { return "Lock state is unavailable: \(error)" }
        if let itemID {
            let board = KanbanBoard(markdown: card.snapshot?.text ?? "")
            guard board.columns.contains(where: { $0.cards.contains(where: { $0.id == itemID }) }) else {
                return "This card is no longer in the board."
            }
        }
        return AgentEligibility.unavailableReason(
            isWorkspaceCard: member(id: cardID) != nil,
            sourceAvailable: true,
            locked: lock(for: card) != nil
        )
    }

    func t3RestoreJoinAlbum(cardID: UUID, itemID: Int? = nil) {
        if workspace.restoreT3Joins(cardID: cardID, itemID: itemID) {
            persist()
            announce("Restored joined prompts and files.")
        }
    }

    private func taskText(cardID: UUID, itemID: Int) -> String? {
        guard let card = card(id: cardID), let snapshot = card.snapshot else { return nil }
        return try? KanbanEditor.taskMarkdown(markdown: snapshot.text, itemID: itemID)
    }

    @discardableResult
    func beginAgentDraft(cardID: UUID, itemID: Int? = nil) -> Bool {
        let target = AgentTarget(cardID: cardID, itemID: itemID)
        if agentDrafts[target] != nil { return true }
        guard let card = card(id: cardID), let snapshot = card.snapshot else { return false }
        let text: String
        if let itemID {
            guard let task = taskText(cardID: cardID, itemID: itemID) else { return false }
            text = task
        } else {
            text = snapshot.text
        }
        agentDrafts[target] = AgentDraft(text: text, baseline: snapshot.revision, baselineText: text, conflict: nil, undoText: nil)
        return true
    }

    func setAgentDraft(cardID: UUID, itemID: Int? = nil, text: String) {
        let target = AgentTarget(cardID: cardID, itemID: itemID)
        guard var draft = agentDrafts[target] else { return }
        draft.text = text
        agentDrafts[target] = draft
    }

    /// Applies only the non-conflicting parts of an agent response. The first
    /// write in a batch records one undo snapshot for the whole batch.
    func applyAgentDraft(cardID: UUID, itemID: Int? = nil, text: String) {
        let target = AgentTarget(cardID: cardID, itemID: itemID)
        guard var draft = agentDrafts[target] else { return }
        if draft.undoText == nil, draft.text != text { draft.undoText = draft.text }
        draft.text = text
        agentDrafts[target] = draft
    }

    func undoAgentDraft(cardID: UUID, itemID: Int? = nil) {
        let target = AgentTarget(cardID: cardID, itemID: itemID)
        guard var draft = agentDrafts[target], let undo = draft.undoText else { return }
        draft.text = undo
        draft.undoText = nil
        agentDrafts[target] = draft
    }

    @discardableResult
    func saveAgentDraft(cardID: UUID, itemID: Int? = nil) -> Bool {
        let target = AgentTarget(cardID: cardID, itemID: itemID)
        guard var draft = agentDrafts[target], draft.conflict == nil,
              let card = card(id: cardID), let member = member(id: cardID) else { return false }
        guard card.snapshot != nil else { error = "The file is unavailable. Your draft is preserved."; return false }
        do { let current = try lockProvider.locks(); lockProviderError = nil; for lock in current where !fixtureLocks.contains(where: { $0.path == lock.path }) { fixtureLocks.append(lock) } }
        catch { lockProviderError = error.localizedDescription; self.error = "Lock state is unavailable. Your draft is preserved."; return false }
        guard lock(for: card) == nil else { error = "This file is locked by \(lock(for: card)?.owner ?? "another system"). Your draft is preserved."; return false }
        var stale = false
        guard let file = try? URL(resolvingBookmarkData: member.bookmark, options: [.withSecurityScope, .withoutUI], relativeTo: nil, bookmarkDataIsStale: &stale),
              file.standardizedFileURL == card.url.standardizedFileURL else {
            error = "The file reference changed. Retry to refresh its location before saving."; return false
        }
        let access = file.startAccessingSecurityScopedResource(); defer { if access { file.stopAccessingSecurityScopedResource() } }
        do {
            let current = try FileRepository.read(file)
            guard current.revision == draft.baseline else { throw FileError.changed }
            let updated: String
            if let itemID {
                updated = try KanbanEditor.replaceTask(markdown: current.text, itemID: itemID, text: draft.text)
            } else {
                updated = FileRepository.preservingLineEndings(draft.text, baseline: draft.baselineText)
            }
            let saved = try FileRepository.save(updated, to: file, expected: current.revision)
            renewBookmark(for: file, cardID: card.id)
            updateSnapshot(saved, for: card)
            draft.baseline = saved.revision
            if let itemID {
                draft.baselineText = (try? KanbanEditor.taskMarkdown(markdown: saved.text, itemID: itemID)) ?? draft.text
            } else {
                draft.baselineText = saved.text
            }
            draft.conflict = nil
            draft.undoText = nil
            agentDrafts[target] = draft
            refresh()
            return true
        } catch FileError.changed {
            do { draft.conflict = try FileRepository.read(card.url); agentDrafts[target] = draft }
            catch { self.error = error.localizedDescription }
            return false
        } catch {
            self.error = error.localizedDescription
            return false
        }
    }

    func reloadAgentDiskVersion(cardID: UUID, itemID: Int? = nil) {
        let target = AgentTarget(cardID: cardID, itemID: itemID)
        guard var draft = agentDrafts[target], let card = card(id: cardID), let snapshot = card.snapshot else { return }
        if let itemID, let task = try? KanbanEditor.taskMarkdown(markdown: snapshot.text, itemID: itemID) {
            draft.text = task
            draft.baselineText = task
        } else if itemID == nil {
            draft.text = snapshot.text
            draft.baselineText = snapshot.text
        } else {
            return
        }
        draft.baseline = snapshot.revision
        draft.conflict = nil
        draft.undoText = nil
        agentDrafts[target] = draft
    }

    func reloadDiskVersion() {
        guard let card = allCards.first(where: { $0.id == focused }) else { return }
        let alert = NSAlert(); alert.messageText = "Discard your draft?"; alert.informativeText = "Reloading replaces the draft with the current disk version."
        alert.addButton(withTitle: "Keep editing"); alert.addButton(withTitle: "Discard and reload")
        guard alert.runModal() == .alertSecondButtonReturn else { return }
        let access = card.url.startAccessingSecurityScopedResource(); defer { if access { card.url.stopAccessingSecurityScopedResource() } }
        do { let snapshot = try FileRepository.read(card.url); draft = snapshot.text; baselineText = snapshot.text; baseline = snapshot.revision; conflict = nil; updateSnapshot(snapshot, for: card); refresh() }
        catch { self.error = error.localizedDescription }
    }
    func acceptComparedRevision(_ compared: FileSnapshot) {
        let alert = NSAlert(); alert.messageText = "Use the compared disk version as the new baseline?"
        alert.informativeText = "First reconcile your draft with the compared disk version. Saving will check the file again."
        alert.addButton(withTitle: "Keep editing"); alert.addButton(withTitle: "I reconciled the draft")
        guard alert.runModal() == .alertSecondButtonReturn else { return }
        baseline = compared.revision; baselineText = compared.text; self.conflict = nil
    }
    func navigate(horizontal: Int, vertical: Int) {
        let columns = Workflow.allCases.filter { view == "All work" || workspace.filters.contains(where: { $0.id.uuidString == view }) || $0.rawValue == view.lowercased() }
        let visibleCards = cards.filter { visible($0) }
        guard !visibleCards.isEmpty else { selected = nil; return }
        guard let current = visibleCards.first(where: { $0.id == selected }), let column = columns.firstIndex(of: status(current)) else { selected = visibleCards.first?.id; navigationRequest += 1; return }
        let currentList = visibleCards.filter { status($0) == status(current) }
        let row = currentList.firstIndex(where: { $0.id == current.id }) ?? 0
        var destination = max(0, min(columns.count - 1, column + horizontal))
        var list = visibleCards.filter { status($0) == columns[destination] }
        while list.isEmpty && horizontal != 0 {
            let next = destination + horizontal
            guard columns.indices.contains(next) else { return }
            destination = next; list = visibleCards.filter { status($0) == columns[destination] }
        }
        guard !list.isEmpty else { return }
        if horizontal != 0, let currentY = cardMidpoints[current.id] {
            let positioned = list.compactMap { card -> (UUID, CGFloat)? in cardMidpoints[card.id].map { (card.id, $0) } }
            selected = positioned.min(by: { abs($0.1 - currentY) < abs($1.1 - currentY) })?.0 ?? list[min(row, list.count - 1)].id
        } else { selected = list[max(0, min(list.count - 1, row + vertical))].id }
        navigationRequest += 1
    }
    func switchView(_ newView: String) {
        guard focused == nil || close() else { return }
        if let selected { selectionByView[view] = selected }
        view = newView
        workspace.activeView = newView; persist()
        if let saved = selectionByView[newView], let card = cards.first(where: { $0.id == saved }), visible(card) { selected = saved }
        else { selected = cards.first(where: { visible($0) })?.id }
    }
    func reconcileSelection() {
        if let selected, let card = cards.first(where: { $0.id == selected }), visible(card) { return }
        let hadSelection = selected != nil
        let previousIndex = selected.flatMap { id in cards.firstIndex(where: { $0.id == id }) } ?? 0
        selected = cards.enumerated().filter { visible($0.element) }.min { abs($0.offset - previousIndex) < abs($1.offset - previousIndex) }?.element.id
        if selected != nil { announce("Selection changed to a matching card.") }
        else if hadSelection { announce("No matching cards.") }
    }
    func remove(_ id: UUID) {
        if focused == id && !close() { return }
        agentManager?.removeCard(id)
        agentDrafts = agentDrafts.filter { $0.key.cardID != id }
        workspace.removeAgentState(cardID: id)
        if let card = cards.first(where: { $0.id == id }) {
            let path = card.url.resolvingSymlinksInPath().standardizedFileURL.path
            workspace.openBoards.removeAll { $0.path == path }
            if workspace.currentBoardPath == path { workspace.currentBoardPath = nil }
        }
        if workspace.defaultBoardID == id { workspace.defaultBoardID = nil }
        workspace.files.removeAll { $0.id == id }
        cards.removeAll { $0.id == id }
        if selected == id { selected = nil; reconcileSelection() }
        persist(); refresh()
    }
    func locate(_ id: UUID) {
        let panel = NSOpenPanel(); panel.allowedContentTypes = [UTType(filenameExtension: "md") ?? .plainText]; panel.allowsMultipleSelection = false
        guard panel.runModal() == .OK, let url = panel.url?.resolvingSymlinksInPath(), let index = workspace.files.firstIndex(where: { $0.id == id }) else { return }
        if workspace.files.contains(where: { item in
            guard item.id != id else { return false }
            return FileRepository.sameFile(self.url(for: item), url)
        }) { error = "That file is already on this board."; return }
        do { workspace.files[index].bookmark = try url.bookmarkData(options: .withSecurityScope, includingResourceValuesForKeys: nil, relativeTo: nil); workspace.files[index].path = url.path; workspace.files[index].largeFileApproved = false; persist(); refresh() }
        catch { self.error = error.localizedDescription }
    }
    func approveLargeFile(_ id: UUID) {
        guard let index = workspace.files.firstIndex(where: { $0.id == id }) else { return }
        let alert = NSAlert(); alert.messageText = "Load large file?"; alert.informativeText = "This file is larger than 5 MB and may take longer to load."
        alert.addButton(withTitle: "Cancel"); alert.addButton(withTitle: "Load file")
        guard alert.runModal() == .alertSecondButtonReturn else { return }
        workspace.files[index].largeFileApproved = true; persist(); refresh()
    }
}

final class AppDelegate: NSObject, NSApplicationDelegate {
    var store: CrowStore?
    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        guard let store else { return .terminateNow }
        if let manager = store.agentManager, manager.hasActiveRuns {
            let alert = NSAlert()
            alert.messageText = "Agent runs are still active"
            alert.informativeText = "Stay to keep the runs going, or stop them and quit. Completed conversation history is kept."
            alert.addButton(withTitle: "Stay")
            alert.addButton(withTitle: "Stop runs and quit")
            guard alert.runModal() == .alertSecondButtonReturn else { return .terminateCancel }
            manager.stopAll()
        }
        return store.close() ? .terminateNow : .terminateCancel
    }
}

@main struct CrowApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var appDelegate
    @StateObject private var store = CrowStore()
    var body: some Scene {
        WindowGroup { ContentView().environmentObject(store).frame(minWidth: 700, minHeight: 480).frame(idealWidth: 1280, idealHeight: 800).onAppear { appDelegate.store = store } }
            .commands {
                CommandGroup(replacing: .newItem) {
                    Button("New Card") { NotificationCenter.default.post(name: .crowNewCard, object: nil) }
                        .keyboardShortcut("n")
                    Button("Add Markdown files…") { store.add() }
                        .keyboardShortcut("o")
                }
                CommandGroup(after: .newItem) {
                    Button("Command Palette…") { NotificationCenter.default.post(name: .crowPalette, object: nil) }
                        .keyboardShortcut("p", modifiers: [.command, .shift])
                }
                CommandGroup(replacing: .saveItem) { Button("Save changes") { store.saveCurrentDraft() }.keyboardShortcut("s").disabled(!store.editing && !store.hasDirtyAgentDrafts) }
                CommandMenu("Card") {
                    Button("Open selected") { if let card = store.cards.first(where: { $0.id == store.selected }) { store.open(card) } }.keyboardShortcut(.return, modifiers: [])
                    Button("Move selected…") { store.promptMoveSelected() }.keyboardShortcut("m", modifiers: [.command, .shift]).disabled(store.selected == nil || store.focused != nil)
                    Button("Move selected right") { NotificationCenter.default.post(name: .crowMoveRight, object: nil) }.keyboardShortcut("l", modifiers: [.command]).disabled(store.focused != nil)
                    Menu("Move selected to…") { ForEach(Workflow.allCases) { status in Button(status.label) { if let id = store.selected { store.move(id, to: status) } } }; Button("Use file status") { if let id = store.selected { store.move(id, to: nil) } } }
                    Button("Remove selected from board") { if let id = store.selected { store.remove(id) } }
                }
                CommandMenu("Linkage") {
                    Button("Open Inbox") { store.switchView("Inbox") }.keyboardShortcut("i", modifiers: [.command, .shift])
                    Button("Import Linkage History…") { store.importLinkageHistory() }
                }
                CommandMenu("Inbox") {
                    Button("Open Inbox") { store.switchView("Inbox") }
                    Menu("File first active capture to…") {
                        ForEach(Workflow.allCases) { status in
                            Button(status.label) {
                                if let item = store.workspace.activeInbox.first { store.fileInboxItem(item.id, to: status) }
                            }
                        }
                    }
                    .disabled(store.workspace.activeInbox.isEmpty)
                    Button("Mark first in-progress task complete") {
                        if let run = store.workspace.automationRuns.first(where: { $0.isActive && $0.cardKey.hasPrefix("inbox:") }) { store.markAutomationRunComplete(run.id) }
                    }
                    .disabled(!store.workspace.automationRuns.contains { $0.isActive && $0.cardKey.hasPrefix("inbox:") })
                    Divider()
                    Button("Refresh automation changes") { store.refreshAutomationChanges() }
                    Button("Acknowledge changed automation configuration") { store.acknowledgeAutomationChanges() }
                        .disabled(store.automationPendingChanges.isEmpty)
                }
            }
        Settings {
            AgentSettingsView().environmentObject(store)
        }
    }
}

struct AgentSettingsView: View {
    @EnvironmentObject var store: CrowStore
    var body: some View {
        Form {
            AutomationSettingsSection()
            Section("Agent providers") {
                Picker("Default provider", selection: Binding(
                    get: { store.workspace.defaultAgentProvider },
                    set: { store.workspace.defaultAgentProvider = $0; store.persist() }
                )) {
                    ForEach(AgentProviderID.allCases) { provider in Text(provider.title).tag(provider) }
                }
                ForEach(AgentProviderCatalog.capabilities(), id: \.provider) { capability in
                    HStack(alignment: .top) {
                        Text(capability.provider.title)
                        Spacer()
                        if capability.isAvailable {
                            Text("Available").foregroundColor(.secondary)
                        } else {
                            Text(capability.unavailableReason ?? "Unavailable").foregroundColor(.orange)
                        }
                    }
                }
            }
            Section("Prompt folder") {
                Text(store.workspace.promptFolderPath ?? "Using the built-in Write a spec prompt only")
                    .font(.caption).foregroundColor(.secondary)
                HStack {
                    Button("Choose folder…") { store.choosePromptFolder() }
                    Button("Clear") { store.clearPromptFolder() }.disabled(store.workspace.promptFolderPath == nil)
                }
            }
        }
        .padding(20)
        .frame(width: 520)
    }
}

struct ContentView: View {
    @EnvironmentObject var store: CrowStore
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.accessibilityReduceTransparency) private var reduceTransparency
    @Environment(\.colorSchemeContrast) private var contrast
    @FocusState private var searchFocused: Bool
    @FocusState private var boardFocused: Bool
    @FocusState private var cardFocus: UUID?
    @FocusState private var editorFocused: Bool
    @State private var rootBoard: UUID?
    @State private var navigationHistory = NavigationHistory()
    @State private var boardHistory: [UUID] = []
    @State private var selectedBoardItem: KanbanBoard.Item?
    @State private var editBoardItem: KanbanBoard.Item?
    @State private var boardItemDraft = ""
    @State private var boardItemRevision: Data?
    @State private var visibleBoardColumn = 0
    @State private var kanbanCursor = KanbanCursor()
    @State private var activeBoardColumn: Int?
    @State private var kanbanSelectionValid = true
    @State private var cursorRequest = 0
    @State private var moveScrollRequest = 0
    @State private var columnScrollRequest = 0
    @FocusState private var focusedColumnHeader: Int?
    @FocusState private var boardFilterFocused: Bool
    @State private var columnFrames: [Int: CGRect] = [:]
    @State private var kanbanViewportWidth: CGFloat = 0
    @State private var kanbanCardFrames: [KanbanVisualCard.Key: CGRect] = [:]
    @State private var kanbanFlight: KanbanFlight?
    @State private var workspaceFlight: WorkspaceFlight?
    @State private var workspaceCardFrames: [UUID: CGRect] = [:]
    @State private var workspaceColumnFrames: [Workflow: CGRect] = [:]
    @State private var workspaceViewportWidth: CGFloat = 0
    @State private var workspaceMoveRequest = 0
    @StateObject private var workspaceGeometry = WorkspaceGeometryCache()
    @StateObject private var kanbanCache = KanbanPresentationCache()
    @Namespace private var kanbanMotion
    @State private var draggedBoardItem: (board: UUID, item: Int, revision: Data)?
    @State private var filterName = ""
    @State private var showingFilter = false
    @State private var filterProjects = ""
    @State private var filterSources = ""
    @State private var filterTags = ""
    @State private var filterStatuses = ""
    @State private var filterAllTags = false
    @State private var filterLock = "Any"
    @State private var filterAvailability = "Any"
    @State private var paletteOpen = false
    @State private var paletteQuery = ""
    @State private var paletteHighlight: String?
    @State private var paletteScope = PaletteScope.all
    @State private var paletteOriginResponder: NSResponder?
    @State private var paletteOriginWasEditor = false
    @FocusState private var paletteFocused: Bool
    @StateObject private var agentManager = AgentSessionManager()
    @State private var leader: LeaderUIState? = nil
    @FocusState private var boardItemFocused: Bool
    @State private var showingAddColumn = false
    @State private var addColumnName = ""
    @State private var addColumnError: String?
    @State private var addColumnBoardID: UUID?
    @State private var newCardRequest: NewCardRequest?
    @State private var newCardKind: NewCardKind = .text
    @State private var newCardText = ""
    @State private var newCardTitle = ""
    @State private var newCardError: String?
    @State private var newCardDestination: CardDestination?
    @State private var newCardNoteURL: URL?
    @State private var newCardProposedName: String?
    @State private var pendingNewCardAfterAddColumn: NewCardKind?
    @State private var showingColumnChooser = false
    @State private var pendingColumnChooserKind: NewCardKind?
    @State private var chooserColumns: [KanbanBoard.Column] = []
    @State private var newCardPreviousSelection: UUID?
    @State private var newCardPreviousCursor = KanbanCursor()
    @State private var newCardPreviousSelectionValid = true
    @State private var newCardPreviousActiveColumn: Int?
    private let refreshTimer = Timer.publish(every: 3, on: .main, in: .common).autoconnect()
    var initialNavigationHistory: NavigationHistory {
        NavigationHistory(initial: rootBoard.map { .board($0) } ?? .view(store.view))
    }
    var errorPresented: Binding<Bool> {
        Binding(get: { store.error != nil }, set: { if !$0 { store.error = nil } })
    }
    var rootContent: some View {
        ZStack {
            let agentOpen = agentManager.presentedSessionID != nil
            HStack(spacing: 0) { sidebar; if let id = rootBoard, let card = store.card(id: id), let snapshot = card.snapshot { kanbanBoard(card, snapshot.text) } else if store.view == "Inbox" { InboxView(openBoard: nil) } else { main } }
                .blur(radius: store.focused == nil && !agentOpen ? 0 : 5)
                .disabled(store.focused != nil || paletteOpen || agentOpen)
                .accessibilityHidden(store.focused != nil || paletteOpen || agentOpen)
                .focusable(rootBoard == nil).focused($boardFocused)
            if let id = store.focused, let card = store.card(id: id) {
                detail(card).transition(reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: 0.97)))
            }
            if let sid = agentManager.presentedSessionID, let runtime = agentManager.runtime(sessionID: sid) {
                GeometryReader { geometry in
                    let size = AgentPanelLayout(available: geometry.size).panelSize
                    AgentSessionPanel(runtime: runtime, store: store, manager: agentManager)
                        .frame(width: size.width, height: size.height)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                }
                .zIndex(3)
                .transition(reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: 0.98)))
            }
            if paletteOpen {
                Color.black.opacity(0.32).ignoresSafeArea().onTapGesture { closePalette(restoreFocus: true) }
                palettePanel.transition(reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: 0.98))).zIndex(2)
                PaletteKeyboard(onMove: { movePaletteHighlight($0) }, onActivate: { activatePaletteHighlight() }, onCancel: { closePalette(restoreFocus: true) })
                    .frame(width: 0, height: 0)
            }
            if let state = leader {
                GeometryReader { geometry in
                    leaderPopup(state)
                        .frame(width: min(320, max(220, geometry.size.width - 32)))
                        .frame(maxHeight: min(440, max(180, geometry.size.height - 32)))
                        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottomTrailing)
                        .padding(16)
                }
            }
        }
    }

    var body: some View {
        interactionContent
        .alert("Crow", isPresented: errorPresented) { Button("OK") { store.error = nil } } message: { Text(store.error ?? "") }
        .sheet(isPresented: $store.showingMove) {
            VStack(alignment: .leading, spacing: 16) {
                Text("Move card to…").font(.title2)
                Text("This changes the board placement, not the Markdown file's status.")
                moveButton("Triage    T", status: .triage, key: "t")
                moveButton("Backlog    B", status: .backlog, key: "b")
                moveButton("Work    W", status: .work, key: "w")
                moveButton("Done    D", status: .done, key: "d")
                moveButton("Archive    A", status: .archive, key: "a")
                Button("Use file status    F") { if let id = store.selected { store.move(id, to: nil) }; store.showingMove = false }.keyboardShortcut("f", modifiers: [])
                Button("Cancel") { store.showingMove = false }.keyboardShortcut(.cancelAction)
            }.padding(24).frame(width: 400)
        }
        .sheet(isPresented: $showingFilter) { filterSheet }
        .sheet(isPresented: $showingAddColumn, onDismiss: addColumnDismissed) {
            addColumnSheet
        }
        .sheet(item: $newCardRequest, onDismiss: {
            newCardDestination = nil
            newCardNoteURL = nil
            restoreBoardFocus()
        }) { request in
            newCardComposer(request)
        }
        .sheet(isPresented: $showingColumnChooser, onDismiss: {
            pendingColumnChooserKind = nil
            restoreBoardFocus()
        }) {
            columnChooserSheet
        }
        .sheet(item: $store.pendingCapture) { pending in
            CaptureComposerView(pending: pending)
        }
    }

    var interactionContent: some View {
        observedContent
        .onReceive(NotificationCenter.default.publisher(for: .crowWorkspaceMove)) { notification in
            guard rootBoard == nil, let direction = notification.object as? String else { return }
            moveWorkspaceCard(direction)
        }
        .onReceive(NotificationCenter.default.publisher(for: .crowSearch)) { _ in searchFocused = true }
        .onReceive(NotificationCenter.default.publisher(for: .crowPalette)) { _ in togglePalette() }
        .onReceive(NotificationCenter.default.publisher(for: .crowNewCard)) { _ in startNewCard(.text) }
        .onReceive(NotificationCenter.default.publisher(for: .crowMoveRight)) { _ in
            let responder = NSApp.keyWindow?.firstResponder
            guard !(responder is NSTextView) && !(responder is NSTextField) else { return }
            if rootBoard != nil { NotificationCenter.default.post(name: .crowKanbanKey, object: "moveRight") }
            else { moveWorkspaceCard("moveRight") }
        }
        .onReceive(NotificationCenter.default.publisher(for: .crowLeader)) { notification in
            guard let key = notification.object as? String else { return }
            handleLeader(key)
        }
        .onReceive(NotificationCenter.default.publisher(for: .crowAgentClose)) { _ in
            guard agentManager.presentedSessionID != nil else { return }
            agentManager.closePanel()
        }
    }

    var observedContent: some View {
        lifecycleContent
        .onChange(of: store.workspace.defaultBoardID) { id in if let id { openBoard(id) } }
        .onChange(of: agentManager.presentedSessionID) { id in if id == nil { restoreBoardFocus() } }
        .onReceive(refreshTimer) { _ in store.poll(); store.refreshAutomationChanges(); store.refreshAutomationThreads() }
        .handlesExternalEvents(preferring: ["*"], allowing: ["*"])
        .onOpenURL { url in store.receiveIncomingURL(url) }
        .onChange(of: store.view) { newView in
            leader = nil
            showWorkspace()
            kanbanSelectionValid = true
            navigationHistory.record(.view(newView))
        }
        .onReceive(NotificationCenter.default.publisher(for: NSWindow.didResignKeyNotification)) { _ in leader = nil }
        .onChange(of: rootBoard) { _ in
            leader = nil
            kanbanFlight = nil; kanbanCursor = KanbanCursor(); activeBoardColumn = nil; kanbanSelectionValid = true; cursorRequest += 1
        }
        .onChange(of: reduceMotion) { if $0 { kanbanFlight = nil } }
        .onChange(of: store.search) { _ in store.reconcileSelection() }
        .onChange(of: paletteQuery) { _ in refreshPaletteHighlight(force: true) }
        .onChange(of: paletteScope) { _ in refreshPaletteHighlight(force: true) }
        .onChange(of: paletteRevision) { _ in refreshPaletteHighlight() }
        .onChange(of: store.vaultIndexing) { indexing in
            if paletteOpen && !indexing { Task { await store.discoverBoards() } }
        }
        .onChange(of: store.linkedCards.count) { _ in refreshLeaderBoards() }
        .onChange(of: store.focused) { id in
            if id == nil {
                store.processDeferredCaptures()
                DispatchQueue.main.async {
                    searchFocused = false
                    if rootBoard == nil { boardFocused = true; cardFocus = store.selected }
                    DispatchQueue.main.asyncAfter(deadline: .now() + 0.05) {
                        if store.focused == nil && !searchFocused { NSApp.keyWindow?.makeFirstResponder(nil) }
                    }
                }
            }
        }
        .onChange(of: store.editing) { editing in
            if !editing { store.processDeferredCaptures() }
        }
    }

    var lifecycleContent: some View {
        styledContent
        .task {
            store.agentManager = agentManager
            agentManager.attach(store)
            await store.waitForFileOperations()
            store.establishAutomationBaseline()
            store.refreshAutomationChanges()
            restoreOpenBoards()
            if navigationHistory.entries.isEmpty {
                navigationHistory = initialNavigationHistory
            }
        }
        .onAppear {
            if navigationHistory.entries.isEmpty {
                navigationHistory = initialNavigationHistory
            }
        }
        .onChange(of: focusedColumnHeader) { value in
            if let value { activeBoardColumn = value }
        }
    }

    var styledContent: some View {
        rootContent
        .background(CrowTheme.Palette.deepWater)
        .foregroundColor(CrowTheme.Palette.paper)
        .preferredColorScheme(.dark)
        .animation(store.focused == nil ? CrowTheme.Motion.dismiss(reduceMotion: reduceMotion) : CrowTheme.Motion.expand(reduceMotion: reduceMotion), value: store.focused)
        .background(BoardKeyboard(store: store, rootBoardOpen: rootBoard != nil, paletteOpen: paletteOpen, agentOpen: agentManager.presentedSessionID != nil, leaderOpen: Binding(get: { leader != nil }, set: { if !$0 { leader = nil } })))
        .background(WindowCloseProtection(store: store))
    }

    func addColumnDismissed() {
        if pendingNewCardAfterAddColumn != nil { pendingNewCardAfterAddColumn = nil }
        restoreBoardFocus()
    }

    var addColumnSheet: some View {
        VStack(alignment: .leading, spacing: 16) {
            Text("Add Column…").font(.title2)
            TextField("Column name", text: $addColumnName)
            if let addColumnError { Text(addColumnError).font(.caption).foregroundColor(CrowTheme.Palette.amber) }
            HStack {
                Button("Cancel") { pendingNewCardAfterAddColumn = nil; showingAddColumn = false; addColumnError = nil }
                    .keyboardShortcut(.cancelAction)
                Spacer()
                Button("Add Column") { commitAddColumn() }
                    .keyboardShortcut(.defaultAction)
                    .disabled(addColumnName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
        }
        .padding(24)
        .frame(width: 380)
    }

    var columnChooserSheet: some View {
        VStack(alignment: .leading, spacing: 16) {
            Text("Choose a column").font(.title2)
            Text("No column is active and the current filter hides every card. Choose a destination from the full board.")
                .foregroundColor(CrowTheme.Palette.secondary)
            ForEach(chooserColumns) { column in
                Button(column.title) { chooseNewCardColumn(column) }
            }
            Button("Cancel") { showingColumnChooser = false; pendingColumnChooserKind = nil }
                .keyboardShortcut(.cancelAction)
        }
        .padding(24)
        .frame(width: 420)
    }
    var sidebar: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack { Image(nsImage: NSImage(contentsOf: CrowResources.bundle.url(forResource: "CrowMark", withExtension: "png")!)!).resizable().renderingMode(.template).scaledToFit().frame(width: 24, height: 24); Text("Crow").font(.title2.bold()) }.padding(.bottom, 20)
            sidebarButton("Inbox", id: "Inbox")
            ForEach(["All work", "Backlog", "Triage", "Work"], id: \.self) { name in sidebarButton(name, id: name) }
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 8) {
                    Text("Recent Boards").font(.caption).foregroundColor(CrowTheme.Palette.secondary).padding(.top, 12)
                    if store.workspace.recentBoards.isEmpty { Text("Boards you open appear here.").font(.caption).foregroundColor(CrowTheme.Palette.secondary) }
                    ForEach(store.workspace.recentBoards) { recent in
                        let available = FileManager.default.fileExists(atPath: recent.path)
                        Button { openRecentBoard(recent) } label: {
                            VStack(alignment: .leading, spacing: 1) {
                                Text(recent.name).lineLimit(1)
                                if !available { Text("Unavailable · Locate from the context menu").font(.caption2).foregroundColor(CrowTheme.Palette.amber).lineLimit(2) }
                            }.frame(maxWidth: .infinity, alignment: .leading).padding(7).contentShape(Rectangle())
                        }.buttonStyle(.plain).accessibilityIdentifier("recentBoard").contextMenu {
                            if !available { Button("Locate…") { locateRecentBoard(recent) } }
                            Button("Remove from Recents") { store.removeRecentBoard(recent.id) }
                        }
                    }
                    Text("Saved views").font(.caption).foregroundColor(CrowTheme.Palette.secondary).padding(.top, 12)
                    ForEach(store.workspace.filters) { filter in sidebarButton(filter.name, id: filter.id.uuidString).contextMenu {
                        Button("Rename…") { renameFilter(filter) }
                        Button("Remove filter") { store.workspace.filters.removeAll { $0.id == filter.id }; if store.view == filter.id.uuidString { store.switchView("All work") }; store.persist() }
                    } }
                    Text("Board views").font(.caption).foregroundColor(CrowTheme.Palette.secondary).padding(.top, 12)
                    if store.workspace.standaloneViews.isEmpty { Text("Save a board filter as a view from the palette.").font(.caption).foregroundColor(CrowTheme.Palette.secondary) }
                    ForEach(store.workspace.standaloneViews) { view in
                        let available = FileManager.default.fileExists(atPath: view.board.path)
                        Button { openStandaloneViewDestination(view) } label: {
                            VStack(alignment: .leading, spacing: 1) {
                                Text(view.name).lineLimit(1)
                                Text(available ? view.board.name : "Board unavailable").font(.caption2).foregroundColor(available ? CrowTheme.Palette.secondary : CrowTheme.Palette.amber).lineLimit(1)
                            }.frame(maxWidth: .infinity, alignment: .leading).padding(7).contentShape(Rectangle())
                        }.buttonStyle(.plain).accessibilityIdentifier("standaloneView").contextMenu {
                            Button("Rename…") { renameStandaloneView(view) }
                            Button("Remove view") { removeStandaloneView(view) }
                            if !available { Button("Locate board…") { locateStandaloneViewBoard(view) } }
                        }
                    }
                    if !store.workspace.openBoards.isEmpty {
                        Divider().padding(.vertical, 6)
                        Text("Open boards").font(.caption).foregroundColor(CrowTheme.Palette.secondary)
                        ForEach(store.workspace.openBoards) { ref in openBoardRow(ref) }
                    }
                }.frame(maxWidth: .infinity, alignment: .leading)
            }.frame(maxHeight: .infinity, alignment: .top)
            Text("Local Markdown").font(.caption).foregroundColor(CrowTheme.Palette.secondary)
        }.padding(16).frame(width: CrowTheme.Layout.sidebarWidth).frame(maxHeight: .infinity, alignment: .top).background(.black.opacity(0.17))
    }
    var filterSheet: some View {
        VStack(alignment: .leading, spacing: 16) {
            Text("Save filter").font(.title2)
            TextField("Name", text: $filterName)
            TextField("Title or preview", text: $store.search)
            TextField("Projects, comma separated (or No project)", text: $filterProjects)
            TextField("Sources, comma separated", text: $filterSources)
            TextField("Tags, comma separated", text: $filterTags)
            Toggle("Has all tags (otherwise has any)", isOn: $filterAllTags)
            TextField("Statuses: triage, backlog, work, done, archive", text: $filterStatuses)
            Picker("Lock", selection: $filterLock) { Text("Any").tag("Any"); Text("Locked").tag("Locked"); Text("Unlocked").tag("Unlocked") }
            Picker("File", selection: $filterAvailability) { Text("Any").tag("Any"); Text("Available").tag("Available"); Text("Unavailable").tag("Unavailable") }
            HStack { Button("Cancel") { showingFilter = false }; Spacer(); Button("Save") { saveFilterFromSheet() }.disabled(filterName.isEmpty || filterStatusesInvalid) }
        }.padding(24).frame(width: 360)
    }
    @ViewBuilder func openBoardRow(_ ref: OpenBoardRef) -> some View {
        let card = store.resolveBoardRef(ref).flatMap { store.card(id: $0) }
        let title = card?.projection?.title ?? ref.title
        HStack(spacing: 4) {
            Button { openBoardRef(ref) } label: {
                HStack(spacing: 6) {
                    Image(systemName: "rectangle.split.3x1").font(.caption2)
                    Text(title).lineLimit(1)
                    Spacer(minLength: 0)
                }.padding(6).background(store.workspace.currentBoardPath == ref.path ? Color.white.opacity(0.13) : Color.clear, in: RoundedRectangle(cornerRadius: 6))
                .contentShape(Rectangle())
            }.buttonStyle(.plain).help(title)
            Button { closeBoard(ref) } label: {
                Image(systemName: "xmark").font(.system(size: 9, weight: .semibold)).padding(4)
            }.buttonStyle(.plain)
            .help("Close \(title)")
            .accessibilityLabel("Close \(title) board")
        }.font(.caption)
    }
    func commaValues(_ value: String) -> [String] { value.split(separator: ",").map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty } }
    var filterStatusesInvalid: Bool { commaValues(filterStatuses).contains { Workflow(rawValue: $0.lowercased()) == nil } }
    func saveFilterFromSheet() {
        var filter = SavedFilter(name: filterName, text: store.search)
        filter.parentView = store.workspace.filters.first(where: { $0.id.uuidString == store.view })?.parentView ?? store.view
        filter.projects = commaValues(filterProjects); filter.sources = commaValues(filterSources); filter.tags = commaValues(filterTags)
        filter.statuses = commaValues(filterStatuses).compactMap { Workflow(rawValue: $0.lowercased()) }
        filter.requireAllTags = filterAllTags
        filter.locked = filterLock == "Any" ? nil : filterLock == "Locked"
        filter.available = filterAvailability == "Any" ? nil : filterAvailability == "Available"
        store.workspace.filters.append(filter); store.persist(); store.search = ""; store.switchView(filter.id.uuidString); showingFilter = false
    }
    func moveButton(_ label: String, status: Workflow, key: KeyEquivalent) -> some View {
        Button(label) { if let id = store.selected { store.move(id, to: status) }; store.showingMove = false }.keyboardShortcut(key, modifiers: [])
    }
    func renameFilter(_ filter: SavedFilter) {
        let alert = NSAlert(); alert.messageText = "Rename filter"; let field = NSTextField(string: filter.name); field.frame.size.width = 240; alert.accessoryView = field
        alert.window.initialFirstResponder = field
        alert.addButton(withTitle: "Rename"); alert.addButton(withTitle: "Cancel")
        guard alert.runModal() == .alertFirstButtonReturn, !field.stringValue.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty, let index = store.workspace.filters.firstIndex(where: { $0.id == filter.id }) else { return }
        store.workspace.filters[index].name = field.stringValue; store.persist()
    }
    func sidebarButton(_ name: String, id: String) -> some View {
        Button { _ = navigateToView(id) } label: { HStack { Text(name); Spacer() }.padding(9).background(store.view == id && rootBoard == nil ? Color.white.opacity(0.13) : Color.clear, in: RoundedRectangle(cornerRadius: 8)) }.buttonStyle(.plain)
    }

    // MARK: - Navigation

    var activeBoardCard: Card? {
        guard let id = rootBoard, let card = store.card(id: id), card.snapshot != nil else { return nil }
        return card
    }
    var activeFilterText: String {
        if let card = activeBoardCard { return store.boardFilter(for: card.url) }
        return store.search
    }
    var activeBoardColumns: [KanbanBoard.Column] {
        if let card = activeBoardCard, let snapshot = card.snapshot { return KanbanBoard(markdown: snapshot.text).columns }
        return []
    }
    var aggregateColumns: [Workflow] {
        Workflow.allCases.filter { store.view == "All work" || store.workspace.filters.contains(where: { $0.id.uuidString == store.view }) || $0.rawValue == store.view.lowercased() }
    }
    var canGoBack: Bool {
        var copy = navigationHistory
        return copy.back(where: destinationAvailable) != nil
    }
    func destinationAvailable(_ destination: CrowDestination) -> Bool {
        switch destination {
        case .board(let id):
            guard let card = store.card(id: id) else { return false }
            return FileManager.default.fileExists(atPath: card.url.path)
        case .view(let id):
            if ["All work", "Backlog", "Triage", "Work", "Inbox"].contains(id) { return true }
            if store.workspace.filters.contains(where: { $0.id.uuidString == id }) { return true }
            if id.hasPrefix("standalone:"), let view = standaloneView(id: id) {
                return FileManager.default.fileExists(atPath: view.board.path)
            }
            return false
        }
    }
    func standaloneView(id: String) -> StandaloneView? {
        guard id.hasPrefix("standalone:") else { return nil }
        let raw = String(id.dropFirst("standalone:".count))
        return store.workspace.standaloneViews.first { $0.id.uuidString == raw }
    }
    func navigateToView(_ id: String, record: Bool = true) -> Bool {
        if store.focused != nil && !store.close() {
            if store.editing { DispatchQueue.main.async { editorFocused = true } }
            return false
        }
        withAnimation(CrowTheme.Motion.expand(reduceMotion: reduceMotion)) {
            store.switchView(id)
            showWorkspace()
        }
        if record { navigationHistory.record(.view(id)) }
        return true
    }
    @discardableResult func navigateToBoard(_ id: UUID, record: Bool = true, as destination: CrowDestination? = nil) -> Bool {
        guard let card = store.card(id: id), card.snapshot != nil else {
            store.error = "That board is unavailable."; restoreBoardFocus(); return false
        }
        if store.focused != nil && !store.close() {
            if store.editing { DispatchQueue.main.async { editorFocused = true } }
            return false
        }
        withAnimation(CrowTheme.Motion.expand(reduceMotion: reduceMotion)) {
            openBoard(id, resetHistory: record, destination: destination)
        }
        _ = card
        return true
    }
    func applyDestination(_ destination: CrowDestination) {
        switch destination {
        case .board(let id): _ = navigateToBoard(id, record: false)
        case .view(let id):
            if id.hasPrefix("standalone:"), let view = standaloneView(id: id) {
                openStandaloneViewDestination(view, record: false)
            } else {
                _ = navigateToView(id, record: false)
            }
        }
    }
    @discardableResult func goBack() -> Bool {
        guard canGoBack else {
            store.announce("There is nowhere to go back to."); return false
        }
        guard store.focused == nil || store.close() else {
            if store.editing { DispatchQueue.main.async { editorFocused = true } }
            return false
        }
        guard let target = navigationHistory.back(where: destinationAvailable) else {
            store.announce("There is nowhere to go back to."); return false
        }
        applyDestination(target)
        return true
    }
    func openRecentBoard(_ recent: RecentBoard) {
        guard FileManager.default.fileExists(atPath: recent.path) else {
            store.error = "\(recent.name) is unavailable. Use Locate… in Recent Boards to find it."
            return
        }
        guard store.focused == nil || store.close() else {
            if store.editing { DispatchQueue.main.async { editorFocused = true } }
            return
        }
        Task { @MainActor in
            guard let id = await store.openBoard(url: recent.reference.url) else { restoreBoardFocus(); return }
            _ = navigateToBoard(id)
        }
    }
    func openDiscoveredBoard(_ board: DiscoveredBoard) {
        guard store.focused == nil || store.close() else {
            if store.editing { DispatchQueue.main.async { editorFocused = true } }
            return
        }
        Task { @MainActor in
            guard let id = await store.openBoard(url: board.url) else { restoreBoardFocus(); return }
            _ = navigateToBoard(id)
        }
    }
    func openStandaloneViewDestination(_ view: StandaloneView, record: Bool = true) {
        guard FileManager.default.fileExists(atPath: view.board.path) else {
            store.error = "The board for \(view.name) is unavailable. Locate it from the sidebar."
            return
        }
        if store.focused != nil && !store.close() {
            if store.editing { DispatchQueue.main.async { editorFocused = true } }
            return
        }
        Task { @MainActor in
            guard let id = await store.openStandaloneView(view) else { restoreBoardFocus(); return }
            _ = navigateToBoard(id, record: record, as: .view("standalone:\(view.id.uuidString)"))
            if let snapshot = store.card(id: id)?.snapshot {
                let board = KanbanBoard(markdown: snapshot.text)
                reconcileBoardSelection(board: board, display: board.filtered(view.text))
            }
        }
    }

    // MARK: - Palette

    var paletteCommandContext: PaletteCommandContext {
        PaletteCommandContext(activeBoard: activeBoardCard != nil, filterText: activeFilterText, loading: store.loading, workspaceError: store.workspaceError, canGoBack: canGoBack, columnCount: activeBoardCard == nil ? aggregateColumns.count : activeBoardColumns.count, editing: store.editing)
    }
    var paletteCandidates: [PaletteCandidate] {
        let queryEmpty = paletteQuery.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        var candidates: [PaletteCandidate] = []
        var order = 0
        func append(_ candidate: PaletteCandidate) { candidates.append(candidate); order += 1 }
        switch paletteScope {
        case .columns:
            if let card = activeBoardCard, let snapshot = card.snapshot {
                for (index, column) in KanbanBoard(markdown: snapshot.text).columns.enumerated() {
                    append(PaletteCandidate(id: "column:\(card.id.uuidString):\(column.id)", title: column.title, kind: .column, detail: "Column \(index + 1)", sourceOrder: order))
                }
            } else {
                for (index, status) in aggregateColumns.enumerated() {
                    append(PaletteCandidate(id: "column:workflow:\(status.rawValue)", title: status.label, kind: .column, detail: "Column \(index + 1)", sourceOrder: order))
                }
            }
        case .boards:
            appendBoards(to: &candidates, order: &order, recents: store.workspace.recentBoards, includeDiscovered: true)
        case .all:
            if queryEmpty {
                for candidate in PaletteCatalog.commands(paletteCommandContext, emptyQueryOnly: true, startingOrder: order).filter(\.enabled) { append(candidate) }
                appendBoards(to: &candidates, order: &order, recents: Array(store.workspace.recentBoards.prefix(5)), includeDiscovered: false)
            } else {
                for candidate in PaletteCatalog.commands(paletteCommandContext, emptyQueryOnly: false, startingOrder: order) { append(candidate) }
                appendBoards(to: &candidates, order: &order, recents: store.workspace.recentBoards, includeDiscovered: true)
                let builtIns = ["All work", "Backlog", "Triage", "Work"]
                for name in builtIns {
                    append(PaletteCandidate(id: "view:\(name)", title: name, kind: .view, detail: "Sidebar", sourceOrder: order))
                }
                for filter in store.workspace.filters {
                    append(PaletteCandidate(id: "view:\(filter.id.uuidString)", title: filter.name, kind: .view, detail: filter.parentView, sourceOrder: order))
                }
                for view in store.workspace.standaloneViews {
                    let available = FileManager.default.fileExists(atPath: view.board.path)
                    append(PaletteCandidate(id: "view:standalone:\(view.id.uuidString)", title: view.name, kind: .view, detail: view.board.name, enabled: available, disabledReason: available ? nil : "Board unavailable. Locate it from the sidebar.", sourceOrder: order))
                }
                if let card = activeBoardCard, let snapshot = card.snapshot {
                    for (index, column) in KanbanBoard(markdown: snapshot.text).columns.enumerated() {
                        append(PaletteCandidate(id: "column:\(card.id.uuidString):\(column.id)", title: column.title, kind: .column, detail: "Column \(index + 1)", sourceOrder: order))
                    }
                } else {
                    for (index, status) in aggregateColumns.enumerated() {
                        append(PaletteCandidate(id: "column:workflow:\(status.rawValue)", title: status.label, kind: .column, detail: "Column \(index + 1)", sourceOrder: order))
                    }
                }
            }
        }
        return PaletteSearch.distinguished(candidates)
    }
    func appendBoards(to candidates: inout [PaletteCandidate], order: inout Int, recents: [RecentBoard], includeDiscovered: Bool) {
        var seenPaths = Set<String>()
        if includeDiscovered {
            for board in store.discoveredBoards {
                let path = board.url.resolvingSymlinksInPath().standardizedFileURL.path
                guard seenPaths.insert(path).inserted else { continue }
                candidates.append(PaletteCandidate(id: "board:\(path)", title: board.name, kind: .board, detail: board.detail, sourceOrder: order)); order += 1
            }
        }
        for recent in recents {
            let path = URL(fileURLWithPath: recent.path).standardizedFileURL.path
            guard seenPaths.insert(path).inserted else { continue }
            let available = FileManager.default.fileExists(atPath: recent.path)
            let detail = URL(fileURLWithPath: recent.path).deletingLastPathComponent().path
            candidates.append(PaletteCandidate(id: "board:\(path)", title: recent.name, kind: .board, detail: detail, enabled: available, disabledReason: available ? nil : "File unavailable. Use Locate… in Recent Boards.", sourceOrder: order)); order += 1
        }
    }
    var paletteItems: [PaletteItem] { PaletteSearch.rank(paletteCandidates, query: paletteQuery) }
    var paletteListHeight: CGFloat { min(max(CGFloat(paletteItems.count) * 56 + 12, 56), 380) }
    var paletteRevision: String { paletteItems.map { "\($0.id)|\($0.enabled)|\($0.title)|\($0.detail ?? "")" }.joined(separator: "\u{1F}") }
    var highlightedPaletteItem: PaletteItem? { paletteHighlight.flatMap { id in paletteItems.first { $0.id == id } } }
    func togglePalette() { paletteOpen ? closePalette(restoreFocus: true) : openPalette() }
    func openPalette() {
        guard !paletteOpen else { return }
        NotificationCenter.default.post(name: .crowDismissLeaderKey, object: nil)
        paletteOriginResponder = NSApp.keyWindow?.firstResponder
        paletteOriginWasEditor = editorFocused
        paletteQuery = ""; paletteScope = .all; paletteHighlight = nil; paletteOpen = true
        DispatchQueue.main.async {
            paletteFocused = true
            refreshPaletteHighlight(force: true)
        }
        if !store.boardDiscoveryInProgress {
            Task { await store.discoverBoards() }
        }
    }
    func closePalette(restoreFocus: Bool) {
        guard paletteOpen else { return }
        paletteOpen = false; paletteQuery = ""; paletteHighlight = nil; paletteScope = .all
        guard restoreFocus else { paletteOriginResponder = nil; return }
        let responder = paletteOriginResponder
        let wasEditor = paletteOriginWasEditor
        paletteOriginResponder = nil
        DispatchQueue.main.async {
            if let responder, responder is NSTextView || responder is NSTextField,
               let window = NSApp.keyWindow, window.makeFirstResponder(responder) {
                if wasEditor { editorFocused = true }
                return
            }
            if wasEditor, store.editing { editorFocused = true; return }
            restoreBoardFocus()
        }
    }
    func refreshPaletteHighlight(force: Bool = false, items: [PaletteItem]? = nil) {
        guard paletteOpen else { return }
        let list = items ?? paletteItems
        if force { paletteHighlight = PaletteSearch.firstEnabled(in: list); return }
        guard let current = paletteHighlight else { return }
        if list.contains(where: { $0.id == current && $0.enabled }) { return }
        paletteHighlight = PaletteSearch.firstEnabled(in: list)
    }
    func movePaletteHighlight(_ direction: Int) {
        paletteHighlight = PaletteSearch.nextEnabled(in: paletteItems, from: paletteHighlight, direction: direction)
    }
    func activatePaletteHighlight() {
        guard let id = paletteHighlight else { return }
        activatePaletteItem(id)
    }
    func activatePaletteItem(_ id: String) {
        guard let item = paletteItems.first(where: { $0.id == id }) else {
            store.announce("That result is no longer available. Choose again."); paletteHighlight = nil; return
        }
        guard item.enabled else { store.announce(item.disabledReason ?? "That result is unavailable."); return }
        if id.hasPrefix("command:") {
            guard let command = PaletteCommand(rawValue: String(id.dropFirst("command:".count))) else { return }
            runPaletteCommand(command)
        } else if id.hasPrefix("board:") {
            let path = String(id.dropFirst("board:".count))
            guard FileManager.default.fileExists(atPath: path) else {
                store.announce("That board is no longer available. Choose another result.")
                paletteHighlight = nil; Task { await store.discoverBoards() }; return
            }
            closePalette(restoreFocus: false)
            Task { @MainActor in
                guard store.focused == nil || store.close() else {
                    if store.editing { editorFocused = true }
                    restoreBoardFocus(); return
                }
                guard let boardID = await store.openBoard(url: URL(fileURLWithPath: path)) else { restoreBoardFocus(); return }
                _ = navigateToBoard(boardID)
            }
        } else if id.hasPrefix("view:standalone:") {
            let raw = String(id.dropFirst("view:standalone:".count))
            guard let view = store.workspace.standaloneViews.first(where: { $0.id.uuidString == raw }) else {
                store.announce("That saved view was removed. Choose again."); paletteHighlight = nil; return
            }
            guard FileManager.default.fileExists(atPath: view.board.path) else {
                store.announce("The board for that view is unavailable. Locate it from the sidebar."); paletteHighlight = nil; return
            }
            closePalette(restoreFocus: false)
            openStandaloneViewDestination(view)
        } else if id.hasPrefix("view:") {
            let viewID = String(id.dropFirst("view:".count))
            closePalette(restoreFocus: false)
            _ = navigateToView(viewID)
        } else if id.hasPrefix("column:") {
            let payload = String(id.dropFirst("column:".count))
            guard columnTargetAvailable(payload) else {
                store.announce("That column is no longer available. Choose again."); paletteHighlight = nil; return
            }
            closePalette(restoreFocus: false)
            jumpToColumn(payload)
        }
    }
    func columnTargetAvailable(_ payload: String) -> Bool {
        if let status = payload.split(separator: ":").last.flatMap({ Workflow(rawValue: String($0)) }) {
            return aggregateColumns.contains(status)
        }
        let parts = payload.split(separator: ":")
        guard parts.count == 2, let columnID = Int(parts[1]), let card = activeBoardCard, let snapshot = card.snapshot else { return false }
        return KanbanBoard(markdown: snapshot.text).columns.contains { $0.id == columnID }
    }
    func runPaletteCommand(_ command: PaletteCommand) {
        switch command {
        case .createBoard:
            closePalette(restoreFocus: false); createNewBoard()
        case .openExistingBoard:
            paletteScope = .boards; paletteQuery = ""; refreshPaletteHighlight(force: true)
            if !store.boardDiscoveryInProgress { Task { await store.discoverBoards() } }
        case .addMarkdownFiles:
            closePalette(restoreFocus: false); store.add(); restoreBoardFocus()
        case .focusFilter:
            focusActiveFilter()
        case .clearFilter:
            clearActiveFilter(); closePalette(restoreFocus: true)
        case .saveFilterView:
            closePalette(restoreFocus: false); saveCurrentFilterAsView()
        case .addColumn:
            closePalette(restoreFocus: false); beginAddColumn()
        case .jumpToColumn:
            paletteScope = .columns; paletteQuery = ""; refreshPaletteHighlight(force: true)
        case .goBack:
            closePalette(restoreFocus: false); _ = goBack()
        }
    }
    func focusActiveFilter() {
        if store.focused != nil && !store.close() {
            if store.editing { DispatchQueue.main.async { editorFocused = true } }
            restoreBoardFocus(); return
        }
        closePalette(restoreFocus: false)
        if activeBoardCard != nil { boardFilterFocused = true } else { searchFocused = true }
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.05) { NSApp.sendAction(#selector(NSText.selectAll(_:)), to: nil, from: nil) }
    }
    func clearActiveFilter() {
        if let card = activeBoardCard { store.setBoardFilter("", for: card.url) }
        else { store.search = ""; store.reconcileSelection() }
    }
    func saveCurrentFilterAsView() {
        if let card = activeBoardCard {
            let text = store.boardFilter(for: card.url)
            guard !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
                store.error = "Type a board filter before saving it as a view."; return
            }
            guard let name = promptForName(title: "Save Filter as a View", message: "The saved view stays in Crow's local workspace data and does not change the board file.", initial: "") else { restoreBoardFocus(); return }
            store.workspace.standaloneViews.append(StandaloneView(name: name, text: text, board: store.boardReference(for: card)))
            store.persist(); store.announce("Saved view \(name).")
        } else {
            showingFilter = true
        }
    }
    func promptForName(title: String, message: String, initial: String) -> String? {
        let alert = NSAlert(); alert.messageText = title; alert.informativeText = message
        let field = NSTextField(string: initial); field.frame.size.width = 260; alert.accessoryView = field
        alert.window.initialFirstResponder = field
        alert.addButton(withTitle: "Save"); alert.addButton(withTitle: "Cancel")
        guard alert.runModal() == .alertFirstButtonReturn else { return nil }
        let name = field.stringValue.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty else { store.error = "Enter a name for the view."; return nil }
        return name
    }
    func renameStandaloneView(_ view: StandaloneView) {
        guard let name = promptForName(title: "Rename view", message: "", initial: view.name), let index = store.workspace.standaloneViews.firstIndex(where: { $0.id == view.id }) else { return }
        store.workspace.standaloneViews[index].name = name; store.persist()
    }
    func removeStandaloneView(_ view: StandaloneView) {
        store.workspace.standaloneViews.removeAll { $0.id == view.id }; store.persist()
    }
    func locateStandaloneViewBoard(_ view: StandaloneView) {
        guard let reference = chooseBoardReference() else { return }
        guard let index = store.workspace.standaloneViews.firstIndex(where: { $0.id == view.id }) else { return }
        store.workspace.standaloneViews[index].board = reference; store.persist(); Task { await store.discoverBoards() }
    }
    func locateRecentBoard(_ recent: RecentBoard) {
        guard let chosen = chooseBoardReference() else { return }
        guard let index = store.workspace.recentBoards.firstIndex(where: { $0.id == recent.id }) else { return }
        var reference = chosen; reference.id = recent.id
        store.workspace.recentBoards[index].reference = reference
        for viewIndex in store.workspace.standaloneViews.indices where store.workspace.standaloneViews[viewIndex].board.path == recent.path {
            store.workspace.standaloneViews[viewIndex].board = reference
        }
        store.persist(); Task { await store.discoverBoards() }
    }
    func chooseBoardReference() -> BoardReference? {
        let panel = NSOpenPanel(); panel.allowedContentTypes = [UTType(filenameExtension: "md") ?? .plainText]; panel.allowsMultipleSelection = false
        panel.canChooseDirectories = false; panel.prompt = "Locate Board"
        guard panel.runModal() == .OK, let url = panel.url?.resolvingSymlinksInPath() else { return nil }
        do {
            let snapshot = try FileRepository.read(url)
            guard KanbanMarker.isBoard(markdown: snapshot.text) else { throw BoardWriteError.notABoard }
            let projection = DocumentParser.parse(snapshot.text, filename: url.lastPathComponent)
            let bookmark = try url.bookmarkData(options: .withSecurityScope, includingResourceValuesForKeys: nil, relativeTo: nil)
            return BoardReference(bookmark: bookmark, path: url.standardizedFileURL.path, name: projection.title)
        } catch {
            store.error = (error as? LocalizedError)?.errorDescription ?? error.localizedDescription
            return nil
        }
    }
    func createNewBoard() {
        let panel = NSSavePanel(); panel.allowedContentTypes = [UTType(filenameExtension: "md") ?? .plainText]
        panel.canCreateDirectories = true; panel.nameFieldStringValue = "Untitled Kanban.md"; panel.prompt = "Create"
        guard panel.runModal() == .OK, let url = panel.url?.standardizedFileURL else { restoreBoardFocus(); return }
        var expected: Data?
        if FileManager.default.fileExists(atPath: url.path) {
            do { expected = try FileRepository.read(url).revision }
            catch { store.error = error.localizedDescription; restoreBoardFocus(); return }
        }
        do { try store.createBoard(at: url, contents: KanbanMarker.newBoardContents, replacing: expected) }
        catch {
            store.error = (error as? LocalizedError)?.errorDescription ?? error.localizedDescription
            restoreBoardFocus(); return
        }
        Task { @MainActor in
            guard let id = await store.openBoard(url: url) else { restoreBoardFocus(); return }
            _ = navigateToBoard(id)
        }
    }
    func startNewCard(_ kind: NewCardKind) {
        guard newCardRequest == nil, !showingAddColumn, !showingColumnChooser,
              store.focused == nil, leader == nil, store.workspaceError == nil,
              NSApp.keyWindow?.attachedSheet == nil else { return }
        newCardError = nil
        if rootBoard == nil {
            let columns = Workflow.allCases.filter { store.view == "All work" || store.workspace.filters.contains(where: { $0.id.uuidString == store.view }) || $0.rawValue == store.view.lowercased() }
            guard !columns.isEmpty else { return }
            let active: Workflow
            if let id = store.selected, let card = store.cards.first(where: { $0.id == id }), store.visible(card), columns.contains(store.status(card)) {
                active = store.status(card)
            } else {
                active = columns[0]
            }
            openNewCard(kind, destination: .workspace(active), label: active.label)
            return
        }
        guard let id = rootBoard, let card = store.card(id: id), let snapshot = card.snapshot else { return }
        let board = KanbanBoard(markdown: snapshot.text)
        if board.columns.isEmpty {
            pendingNewCardAfterAddColumn = kind
            beginAddColumn()
            return
        }
        let filter = store.boardFilter(for: card.url)
        let display = board.filtered(filter)
        let hasVisibleCards = display.columns.contains { !$0.cards.isEmpty }
        if !hasVisibleCards, !filter.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
           !kanbanSelectionValid, activeBoardColumn == nil {
            chooserColumns = board.columns
            pendingColumnChooserKind = kind
            showingColumnChooser = true
            return
        }
        let index: Int
        if let active = activeBoardColumn, display.columns.indices.contains(active) {
            index = active
        } else if kanbanSelectionValid, display.columns.indices.contains(kanbanCursor.column) {
            index = kanbanCursor.column
        } else if let firstVisible = display.columns.firstIndex(where: { !$0.cards.isEmpty }) {
            index = firstVisible
        } else {
            index = 0
        }
        let column = board.columns[index]
        activeBoardColumn = index
        openNewCard(kind, destination: .board(cardID: id, columnID: column.id, expected: snapshot.revision), label: column.title)
    }

    func chooseNewCardColumn(_ column: KanbanBoard.Column) {
        guard let kind = pendingColumnChooserKind, let id = rootBoard,
              let snapshot = store.card(id: id)?.snapshot else {
            showingColumnChooser = false; pendingColumnChooserKind = nil; return
        }
        showingColumnChooser = false
        pendingColumnChooserKind = nil
        openNewCard(kind, destination: .board(cardID: id, columnID: column.id, expected: snapshot.revision), label: column.title)
    }

    func openNewCard(_ kind: NewCardKind, destination: CardDestination, label: String) {
        newCardPreviousSelection = store.selected
        newCardPreviousCursor = kanbanCursor
        newCardPreviousSelectionValid = kanbanSelectionValid
        newCardPreviousActiveColumn = activeBoardColumn
        newCardKind = kind
        newCardText = ""
        newCardTitle = ""
        newCardError = nil
        newCardNoteURL = nil
        newCardProposedName = nil
        newCardDestination = destination
        newCardRequest = NewCardRequest(kind: kind, destination: destination, label: label)
    }

    var newCardNotePreview: String? {
        guard newCardKind == .markdown, let destination = newCardDestination else { return nil }
        guard let folder = try? store.noteDirectory(for: destination) else {
            return "A capture folder will be requested when you create the card."
        }
        let trimmed = newCardTitle.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return "Choose a title to see the file name." }
        let valid = (try? CardNaming.validateTitle(trimmed)) ?? trimmed
        let name = CardNaming.availableName(valid, in: folder)
        return "Creates \(name).md in \(folder.path)"
    }

    @ViewBuilder func newCardComposer(_ request: NewCardRequest) -> some View {
        NewCardComposer(
            kind: request.kind,
            destination: request.label.isEmpty ? "Current column" : request.label,
            text: $newCardText,
            title: $newCardTitle,
            error: newCardError,
            notePreview: newCardNotePreview,
            onCancel: { newCardRequest = nil },
            onCreate: { commitNewCard() }
        )
    }

    func chooseCaptureFolderForCreation() -> Bool {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.allowsMultipleSelection = false
        panel.prompt = "Use Capture Folder"
        guard panel.runModal() == .OK, let url = panel.url else { return false }
        do { try store.setCaptureFolder(url); return true }
        catch { newCardError = "The capture folder could not be saved: \(error.localizedDescription)"; return false }
    }

    func commitNewCard() {
        guard let destination = newCardDestination else { return }
        do {
            let outcome: CardCreationOutcome
            if newCardKind == .text {
                guard !newCardText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
                    newCardError = CardCreationError.emptyText.localizedDescription; return
                }
                outcome = try store.createTextCard(destination: destination, text: newCardText, noteURL: newCardNoteURL)
            } else {
                let acceptingProposal = newCardProposedName == newCardTitle
                outcome = try store.createMarkdownCard(destination: destination, title: newCardTitle, acceptProposedName: acceptingProposal, noteURL: newCardNoteURL)
            }
            finishNewCard(outcome)
        } catch CardCreationError.requiresCaptureFolder {
            if chooseCaptureFolderForCreation() { commitNewCard() }
            else { newCardError = "Choose a capture folder to save this card. Your draft is preserved." }
        } catch CardCreationError.requiresName(let proposed) {
            newCardProposedName = proposed
            newCardTitle = proposed
            newCardError = "“\(proposed)” is available. Create again to use it, or revise the title."
        } catch CardCreationError.partiallySaved(let message, let noteURL) {
            newCardNoteURL = noteURL
            newCardError = "\(message) The note is saved at \(noteURL.path). Retry to add the card."
        } catch {
            newCardError = (error as? LocalizedError)?.errorDescription ?? error.localizedDescription
        }
    }

    func finishNewCard(_ outcome: CardCreationOutcome) {
        let destination = newCardDestination
        newCardRequest = nil
        newCardError = nil
        newCardNoteURL = nil
        newCardProposedName = nil
        if case .board(let boardID, let columnID, _) = destination {
            if outcome.hidden {
                kanbanCursor = newCardPreviousCursor
                kanbanSelectionValid = newCardPreviousSelectionValid
                activeBoardColumn = newCardPreviousActiveColumn
                store.announce("Card created · Hidden by filter")
            } else if let snapshot = store.card(id: boardID)?.snapshot,
                      let column = KanbanBoard(markdown: snapshot.text).columns.firstIndex(where: { $0.id == columnID }) {
                kanbanCursor.select(column: column, row: 0)
                kanbanSelectionValid = true
                activeBoardColumn = column
                visibleBoardColumn = column
                cursorRequest += 1
                store.announce("Card created.")
            }
        } else {
            if outcome.hidden {
                store.selected = newCardPreviousSelection
                store.announce("Card created · Hidden by filter")
            } else {
                store.announce("Card created.")
            }
        }
        restoreBoardFocus()
    }

    func beginAddColumn() {
        guard let card = activeBoardCard else {
            store.error = "Open a standalone Obsidian board to add a column."; restoreBoardFocus(); return
        }
        addColumnBoardID = card.id; addColumnName = ""; addColumnError = nil; showingAddColumn = true
    }
    func commitAddColumn() {
        guard let id = addColumnBoardID, let card = store.card(id: id), let snapshot = card.snapshot else {
            addColumnError = "That board is unavailable."; return
        }
        let name = addColumnName.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty, !name.contains("\n"), !name.contains("\r") else {
            addColumnError = "Enter a single-line column name."; return
        }
        guard store.addColumn(boardID: id, title: name, expected: snapshot.revision) else {
            addColumnError = store.error ?? "The column could not be added."; store.error = nil; return
        }
        showingAddColumn = false; addColumnError = nil
        let updated = KanbanBoard(markdown: store.card(id: id)?.snapshot?.text ?? "")
        let index = max(0, updated.columns.count - 1)
        visibleBoardColumn = index
        kanbanCursor.select(column: index, row: 0)
        activeBoardColumn = index
        kanbanSelectionValid = false
        columnScrollRequest += 1
        if let kind = pendingNewCardAfterAddColumn {
            pendingNewCardAfterAddColumn = nil
            if let column = updated.columns.last, let revision = store.card(id: id)?.snapshot?.revision {
                openNewCard(kind, destination: .board(cardID: id, columnID: column.id, expected: revision), label: column.title)
            }
        }
    }
    func jumpToColumn(_ payload: String) {
        if let status = payload.split(separator: ":").last.flatMap({ Workflow(rawValue: String($0)) }) {
            if let card = store.cards.first(where: { store.status($0) == status && store.visible($0) }) {
                store.selected = card.id; store.navigationRequest += 1
            } else { store.announce("No visible cards in \(status.label).") }
            return
        }
        let parts = payload.split(separator: ":")
        guard parts.count == 2, let columnID = Int(parts[1]), let card = activeBoardCard, let snapshot = card.snapshot else { return }
        let display = KanbanBoard(markdown: snapshot.text).filtered(store.boardFilter(for: card.url))
        guard let index = display.columns.firstIndex(where: { $0.id == columnID }) else {
            store.announce("That column is no longer available."); return
        }
        if !display.columns[index].cards.isEmpty {
            kanbanCursor.select(column: index, row: 0)
            kanbanSelectionValid = true
            cursorRequest += 1
        } else {
            kanbanSelectionValid = false
            DispatchQueue.main.async { focusedColumnHeader = index }
        }
        visibleBoardColumn = index; columnScrollRequest += 1
    }
    var palettePanel: some View {
        VStack(spacing: 0) {
            HStack(spacing: 10) {
                Image(systemName: "magnifyingglass").foregroundColor(CrowTheme.Palette.secondary)
                TextField("Search commands, boards and views", text: $paletteQuery)
                    .textFieldStyle(.plain).font(.title3).focused($paletteFocused)
                    .onSubmit { activatePaletteHighlight() }
                if store.boardDiscoveryInProgress {
                    ProgressView().controlSize(.small)
                    Text("\(store.boardDiscoveryDone)/\(store.boardDiscoveryTotal)").font(.caption).foregroundColor(CrowTheme.Palette.secondary)
                }
            }.padding(CrowTheme.Space.large)
            Divider().overlay(Color.white.opacity(0.12))
            ScrollViewReader { proxy in
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 2) {
                        ForEach(Array(paletteItems.enumerated()), id: \.element.id) { index, item in
                            if paletteScope == .all, paletteQuery.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty, item.kind == .board, index == 0 || paletteItems[index - 1].kind != .board {
                                Text("Recent Boards").font(.caption).foregroundColor(CrowTheme.Palette.secondary)
                                    .padding(.horizontal, 10).padding(.top, 8).padding(.bottom, 2)
                            }
                            paletteRow(item).id(item.id)
                        }
                    }.padding(6)
                }
                .frame(height: paletteListHeight)
                .onChange(of: paletteHighlight) { id in
                    guard let id else { return }
                    if reduceMotion { proxy.scrollTo(id, anchor: .center) }
                    else { withAnimation(.easeOut(duration: 0.12)) { proxy.scrollTo(id, anchor: .center) } }
                }
            }
            if paletteItems.isEmpty && !paletteQuery.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !store.boardDiscoveryInProgress {
                Text("No results").font(.subheadline).foregroundColor(CrowTheme.Palette.secondary)
                    .frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, CrowTheme.Space.large).padding(.vertical, 12)
            } else if paletteItems.isEmpty && paletteScope != .all && !store.boardDiscoveryInProgress {
                Text(paletteScope == .boards ? "No standalone boards found in authorized sources." : "No columns on the active board.")
                    .font(.subheadline).foregroundColor(CrowTheme.Palette.secondary)
                    .frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, CrowTheme.Space.large).padding(.vertical, 12)
            }
            Divider().overlay(Color.white.opacity(0.12))
            HStack {
                if let item = highlightedPaletteItem, !item.enabled { Text(item.disabledReason ?? "Unavailable").font(.caption).foregroundColor(CrowTheme.Palette.amber) }
                else if store.boardDiscoveryInProgress { Text("Indexing boards…").font(.caption).foregroundColor(CrowTheme.Palette.secondary) }
                else { Text("Commands, boards, views and columns").font(.caption).foregroundColor(CrowTheme.Palette.secondary) }
                Spacer()
                Text("↑↓ Navigate · Return Open · Esc Close").font(.caption).foregroundColor(CrowTheme.Palette.secondary)
            }.padding(.horizontal, CrowTheme.Space.large).padding(.vertical, 10)
        }
        .frame(width: 620)
        .background(CrowTheme.Palette.deepWater.opacity(reduceTransparency ? 1 : 0.98), in: RoundedRectangle(cornerRadius: CrowTheme.Radius.window))
        .overlay(RoundedRectangle(cornerRadius: CrowTheme.Radius.window).strokeBorder(CrowTheme.Palette.seafoam.opacity(0.35), lineWidth: 1))
        .shadow(color: .black.opacity(0.45), radius: 28, y: 12)
        .environment(\.colorScheme, .dark)
        .accessibilityElement(children: .contain)
        .onAppear { paletteFocused = true }
    }
    func paletteRow(_ item: PaletteItem) -> some View {
        let highlighted = paletteHighlight == item.id
        return Button { activatePaletteItem(item.id) } label: {
            HStack(alignment: .top, spacing: 12) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(item.title).font(.system(size: 13, weight: highlighted ? .semibold : .regular)).lineLimit(2)
                    if let detail = item.detail, !detail.isEmpty { Text(detail).font(.caption).foregroundColor(CrowTheme.Palette.secondary).lineLimit(1) }
                    if !item.enabled, let reason = item.disabledReason { Text(reason).font(.caption).foregroundColor(CrowTheme.Palette.amber).lineLimit(2) }
                }.frame(maxWidth: .infinity, alignment: .leading)
                Text(item.kind.label).font(.caption).foregroundColor(item.kind == .command ? CrowTheme.Palette.violet : CrowTheme.Palette.secondary)
            }
            .padding(.horizontal, 10).padding(.vertical, 7)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(highlighted ? Color.white.opacity(0.14) : Color.clear, in: RoundedRectangle(cornerRadius: CrowTheme.Radius.control))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(!item.enabled)
        .opacity(item.enabled ? 1 : 0.7)
        .accessibilityLabel("\(item.title), \(item.kind.label)")
        .accessibilityValue(item.enabled ? (highlighted ? "Highlighted" : "") : (item.disabledReason ?? "Unavailable"))
        .accessibilityAddTraits(highlighted ? .isSelected : [])
    }

    func reconcileBoardSelection(board: KanbanBoard, display: KanbanBoard) {
        guard board.columns.indices.contains(kanbanCursor.column),
              board.columns[kanbanCursor.column].cards.indices.contains(kanbanCursor.row) else {
            kanbanSelectionValid = false; return
        }
        let id = board.columns[kanbanCursor.column].cards[kanbanCursor.row].id
        for (columnIndex, column) in display.columns.enumerated() {
            if let row = column.cards.firstIndex(where: { $0.id == id }) {
                kanbanCursor.select(column: columnIndex, row: row)
                kanbanSelectionValid = true
                return
            }
        }
        kanbanSelectionValid = false
    }

    var main: some View {
        VStack(alignment: .leading, spacing: 16) {
            if let reason = store.workspaceError {
                VStack(alignment: .leading, spacing: 8) {
                    Text("Workspace could not be loaded: \(reason)")
                    HStack { Button("Retry") { store.retryWorkspace() }; Button("Back up and start a new workspace") { store.backUpAndResetWorkspace() } }
                }.foregroundColor(CrowTheme.Palette.amber)
            }
            if let reason = store.lockProviderError { Text("Development lock provider unavailable: \(reason). Editing is blocked.").foregroundColor(CrowTheme.Palette.amber) }
            if !store.importFailures.isEmpty {
                ScrollView { LazyVStack(alignment: .leading, spacing: 4) {
                    ForEach(store.importFailures) { failure in
                        HStack { Text("\(failure.url.lastPathComponent): \(failure.reason)"); Spacer(); Button("Retry") { store.importFiles([failure.url]) }.disabled(store.loading); Button("Dismiss") { store.importFailures.removeAll { $0.id == failure.id } } }
                    }
                } }.frame(maxHeight: 120).font(.caption).foregroundColor(CrowTheme.Palette.amber)
            }
            HStack { Text(store.workspace.filters.first(where: { $0.id.uuidString == store.view })?.name ?? store.view).font(CrowTheme.TypeScale.viewTitle); Spacer(); if store.loading { ProgressView().controlSize(.small); Button("Cancel loading") { store.cancelReads() } }; if let filter = store.workspace.filters.first(where: { $0.id.uuidString == store.view }) { Button("Clear view filter") { clearFilter(filter) } }; Button("Add files…") { store.add() }.disabled(store.workspaceError != nil); Menu("Vaults") { Button("Add vault…") { store.chooseVault() }; Button("Refresh vaults") { store.restoreVault() }; ForEach(store.workspace.vaults) { vault in Button("Remove \(URL(fileURLWithPath: vault.path).lastPathComponent)") { store.removeVault(vault.id) } } }; Button("Save filter…") { showingFilter = true }.disabled(store.workspaceError != nil) }
            HStack { Image(systemName: "magnifyingglass"); TextField("Filter title or preview", text: $store.search).textFieldStyle(.plain).focused($searchFocused).onExitCommand { searchFocused = false; boardFocused = true }; if !store.search.isEmpty { Button("Clear") { store.search = "" } } }.padding(8).background(.white.opacity(0.08), in: RoundedRectangle(cornerRadius: 8))
            if !store.cards.isEmpty && !store.cards.contains(where: { store.visible($0) }) {
                HStack { Text("No matching cards"); Button("Clear filters") {
                    store.search = ""
                    if let filter = store.workspace.filters.first(where: { $0.id.uuidString == store.view }) { clearFilter(filter) }
                } }.foregroundColor(CrowTheme.Palette.secondary)
            }
            if store.workspaceError != nil { Spacer() }
            else if store.cards.isEmpty && !store.loading {
                Spacer(); VStack(spacing: 12) { Text("Your workspace is empty").font(.title2); Text("Choose an existing Kanban Markdown file as your default board, or add individual Markdown files. Files stay in their current locations.").foregroundColor(CrowTheme.Palette.secondary); Button("Choose default Kanban board…") { store.chooseDefaultBoard() }.disabled(store.workspaceError != nil || store.loading); Button("Add Markdown files…") { store.add() }.disabled(store.workspaceError != nil) }.frame(maxWidth: .infinity); Spacer()
            } else {
                let columns = Workflow.allCases.filter { store.view == "All work" || store.workspace.filters.contains(where: { $0.id.uuidString == store.view }) || $0.rawValue == store.view.lowercased() }
                ScrollViewReader { proxy in
                    VStack(alignment: .leading) {
                        ScrollView(.horizontal, showsIndicators: false) { HStack { ForEach(columns) { status in
                            Button("\(status.label) \(store.cards.filter { store.status($0) == status && store.visible($0) }.count)") {
                                if let first = store.cards.first(where: { store.status($0) == status && store.visible($0) }) { store.selected = first.id }
                                if reduceMotion { proxy.scrollTo(status.id, anchor: .leading) }
                                else { withAnimation(CrowTheme.Motion.expand(reduceMotion: false)) { proxy.scrollTo(status.id, anchor: .leading) } }
                            }.tint(store.cards.first(where: { $0.id == store.selected }).map { store.status($0) == status } == true ? CrowTheme.Palette.seafoam : CrowTheme.Palette.secondary)
                        } } }
                        ScrollView(.horizontal) { HStack(alignment: .top, spacing: CrowTheme.Layout.columnGap) { ForEach(columns) { status in
                            column(status).background(GeometryReader { frame in Color.clear.preference(key: WorkspaceColumnFrames.self, value: [status: frame.frame(in: .named("workspaceViewport"))]) }).id(status.id)
                        } }.padding(.bottom, 8).background(ScrollPositionKeeper(store: store, key: "\(store.view)-horizontal").id("\(store.view)-horizontal")) }
                        .coordinateSpace(name: "workspaceViewport")
                        .background(GeometryReader { geo in Color.clear.onAppear { workspaceViewportWidth = geo.size.width }.onChange(of: geo.size.width) { workspaceViewportWidth = $0 } })
                        .onPreferenceChange(WorkspaceColumnFrames.self) { frames in
                            workspaceGeometry.columns = frames
                            if workspaceFlight == nil, workspaceColumnFrames != frames { workspaceColumnFrames = frames }
                        }
                        .onPreferenceChange(WorkspaceCardFrames.self) { frames in
                            workspaceGeometry.cards = frames
                            if workspaceFlight == nil, workspaceCardFrames != frames { workspaceCardFrames = frames }
                        }
                        .overlay(alignment: .topLeading) {
                            if let flight = workspaceFlight {
                                WorkspaceFlightLayer(flight: flight, onComplete: { if workspaceFlight?.token == flight.token { workspaceFlight = nil; workspaceCardFrames = workspaceGeometry.cards; workspaceColumnFrames = workspaceGeometry.columns } })
                                    .id(flight.token)
                            }
                        }
                    }.onChange(of: workspaceMoveRequest) { request in
                        guard let id = store.selected, let card = store.cards.first(where: { $0.id == id }), let frame = workspaceColumnFrames[store.status(card)], (frame.minX < 0 || frame.maxX > workspaceViewportWidth) else { return }
                        let anchor: UnitPoint = frame.minX < 0 ? .leading : .trailing
                        if reduceMotion { proxy.scrollTo(store.status(card).id, anchor: anchor) }
                        else { DispatchQueue.main.asyncAfter(deadline: .now() + 0.06) { if request == workspaceMoveRequest { withAnimation(.easeOut(duration: 0.24)) { proxy.scrollTo(store.status(card).id, anchor: anchor) } } } }
                    }.coordinateSpace(name: "crowBoard").onPreferenceChange(CardMidpointKey.self) { store.cardMidpoints = $0 }.onChange(of: store.navigationRequest) { _ in if let card = store.cards.first(where: { $0.id == store.selected }) {
                        if let frame = workspaceColumnFrames[store.status(card)], frame.minX >= 0, frame.maxX <= workspaceViewportWidth { return }
                        let anchor: UnitPoint = (workspaceColumnFrames[store.status(card)]?.minX ?? 0) < 0 ? .leading : .trailing
                        if reduceMotion { proxy.scrollTo(store.status(card).id, anchor: anchor) }
                        else { withAnimation(CrowTheme.Motion.expand(reduceMotion: false)) { proxy.scrollTo(store.status(card).id, anchor: anchor) } }
                    } }
                }
            }
            HStack { Text("Each card is one local file · Moving a card does not change its Markdown status"); Spacer(); Text("Space Commands · ⌘O Add files") }.font(.caption).foregroundColor(CrowTheme.Palette.secondary)
        }.padding(24).frame(maxWidth: .infinity, maxHeight: .infinity).background(LinearGradient(colors: [CrowTheme.Palette.deepWater, Color(red: 0.16, green: 0.29, blue: 0.35)], startPoint: .bottomLeading, endPoint: .topTrailing))
    }
    func leaderBoardContext() -> (origin: LeaderUIState.Origin, destinations: LeaderDestinations)? {
        if let id = rootBoard, let card = store.card(id: id), let snapshot = card.snapshot {
            let board = KanbanBoard(markdown: snapshot.text)
            let column = activeBoardColumn.flatMap { board.columns.indices.contains($0) ? $0 : nil }
                ?? (board.columns.indices.contains(kanbanCursor.column) ? kanbanCursor.column : 0)
            let cursorIsActive = activeBoardColumn == nil || activeBoardColumn == kanbanCursor.column
            let item = cursorIsActive && board.columns.indices.contains(kanbanCursor.column) && board.columns[kanbanCursor.column].cards.indices.contains(kanbanCursor.row)
                ? board.columns[kanbanCursor.column].cards[kanbanCursor.row].id : nil
            return (.board(id, item, snapshot.revision), LeaderDestinations(titles: board.columns.map(\.title), current: column))
        }
        if rootBoard == nil {
            let columns = Workflow.allCases.filter { store.view == "All work" || store.workspace.filters.contains(where: { $0.id.uuidString == store.view }) || $0.rawValue == store.view.lowercased() }
            guard let fallback = columns.first else { return nil }
            if let id = store.selected, let card = store.card(id: id), let snapshot = card.snapshot, store.visible(card) {
                let status = store.status(card)
                let index = Workflow.allCases.firstIndex(of: status) ?? 0
                return (.workspace(id, status, snapshot.revision), LeaderDestinations(titles: Workflow.allCases.map(\.label), current: index))
            }
            let index = Workflow.allCases.firstIndex(of: fallback) ?? 0
            return (.workspace(nil, fallback, nil), LeaderDestinations(titles: Workflow.allCases.map(\.label), current: index))
        }
        return nil
    }
    func leaderOriginValid(_ state: LeaderUIState) -> Bool {
        switch state.origin {
        case .workspace(let id, let status, let revision):
            guard rootBoard == nil else { return false }
            guard let id else { return true }
            guard store.selected == id, let card = store.card(id: id), card.snapshot?.revision == revision, store.status(card) == status, store.visible(card) else { return false }
            return true
        case .board(let id, let item, let revision):
            guard rootBoard == id, let card = store.card(id: id), let snapshot = card.snapshot, snapshot.revision == revision else { return false }
            guard let item else { return true }
            let board = KanbanBoard(markdown: snapshot.text)
            guard board.columns.indices.contains(kanbanCursor.column), board.columns[kanbanCursor.column].cards.indices.contains(kanbanCursor.row) else { return false }
            return board.columns[kanbanCursor.column].cards[kanbanCursor.row].id == item
        }
    }
    func closeLeader(restoreFocus: Bool = true) {
        leader = nil
        if restoreFocus { restoreBoardFocus() }
    }
    func restoreBoardFocus() {
        DispatchQueue.main.async {
            searchFocused = false
            if let view = BoardFocusView.latest {
                view.window?.makeFirstResponder(view)
            } else {
                NSApp.keyWindow?.makeFirstResponder(nil)
            }
            if rootBoard == nil {
                boardFocused = true
                cardFocus = store.selected
            } else {
                focusedColumnHeader = kanbanCursor.column
            }
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.08) {
                guard leader == nil, let view = BoardFocusView.latest else { return }
                view.window?.makeFirstResponder(view)
            }
        }
    }
    func openBoard(_ id: UUID, resetHistory: Bool = true, destination: CrowDestination? = nil) {
        guard let card = store.card(id: id) else { return }
        store.connectOwningVaultIfNeeded(for: card.url)
        store.registerOpenBoard(cardID: id)
        if resetHistory, rootBoard != id { boardHistory = [] }
        rootBoard = id
        visibleBoardColumn = 0
        kanbanCursor = KanbanCursor()
        activeBoardColumn = nil
        cursorRequest += 1
        if resetHistory {
            store.recordBoardVisit(card)
            navigationHistory.record(destination ?? .board(id))
        }
    }
    func openBoardRef(_ ref: OpenBoardRef) {
        if let id = store.resolveBoardRef(ref) {
            openBoard(id)
            return
        }
        guard FileManager.default.fileExists(atPath: ref.path) else {
            store.error = "The board file is missing: \(ref.path)"
            return
        }
        store.ensureVaultNote(URL(fileURLWithPath: ref.path))
        Task { @MainActor in
            for _ in 0..<100 {
                if let id = store.resolveBoardRef(ref) {
                    openBoard(id)
                    return
                }
                try? await Task.sleep(nanoseconds: 50_000_000)
            }
            store.error = "The board could not be loaded: \(ref.title)"
        }
    }
    func closeBoard(_ ref: OpenBoardRef) {
        let wasCurrent = store.workspace.currentBoardPath == ref.path
        store.closeOpenBoard(path: ref.path)
        boardHistory.removeAll { id in
            store.card(id: id)?.url.resolvingSymlinksInPath().standardizedFileURL.path == ref.path
        }
        if wasCurrent {
            rootBoard = nil
            visibleBoardColumn = 0
            kanbanCursor = KanbanCursor()
            activeBoardColumn = nil
            cursorRequest += 1
            if let next = store.workspace.openBoards.last {
                openBoardRef(next)
            }
        }
        store.announce("Closed \(ref.title).")
    }
    func showWorkspace() {
        rootBoard = nil
        boardHistory = []
        store.setCurrentBoardPath(nil)
    }
    func restoreOpenBoards() {
        if !store.workspace.openBoardsInitialized {
            store.workspace.openBoardsInitialized = true
            if store.workspace.openBoards.isEmpty,
               let defaultID = store.workspace.defaultBoardID,
               let card = store.card(id: defaultID) {
                let path = card.url.resolvingSymlinksInPath().standardizedFileURL.path
                let title = card.projection?.title ?? card.url.deletingPathExtension().lastPathComponent
                store.workspace.openBoards = [OpenBoardRef(path: path, cardID: defaultID, title: title)]
                store.workspace.currentBoardPath = path
            }
            store.persist()
        }
        var seen = Set<String>()
        store.workspace.openBoards = store.workspace.openBoards.filter { seen.insert($0.path).inserted }
        for ref in store.workspace.openBoards where store.resolveBoardRef(ref) == nil {
            if FileManager.default.fileExists(atPath: ref.path) {
                store.ensureVaultNote(URL(fileURLWithPath: ref.path))
            }
        }
        if let current = store.workspace.currentBoardPath,
           let ref = store.workspace.openBoards.first(where: { $0.path == current }) {
            openBoardRef(ref)
        } else {
            rootBoard = nil
            store.setCurrentBoardPath(nil)
        }
        store.persist()
    }
    func leaderRead(_ state: LeaderUIState) -> CrowStore.LeaderRead? {
        do {
            guard let cardID = state.cardID, let focus = store.leaderFocus(cardID: cardID, itemID: state.itemID) else {
                throw LeaderActionError.unavailable
            }
            switch focus {
            case .note(let id):
                guard let revision = store.card(id: id)?.snapshot?.revision else { throw LeaderActionError.unavailable }
                return try store.leaderRead(cardID: id, expected: revision)
            case .task(let boardID, let itemID):
                guard let revision = store.card(id: boardID)?.snapshot?.revision else { throw LeaderActionError.unavailable }
                return try store.leaderRead(cardID: boardID, expected: revision, itemID: itemID)
            }
        } catch {
            store.error = "The card changed or is unavailable. Reopen the command menu."
            closeLeader()
            return nil
        }
    }
    func handleLeader(_ key: String) {
        if key == "start" || key == "start-A" {
            guard store.focused == nil, leader == nil, store.workspaceError == nil, NSApp.keyWindow?.attachedSheet == nil else { return }
            guard let context = leaderBoardContext() else { return }
            let cardID: UUID?
            let itemID: Int?
            switch context.origin {
            case .workspace(let id, _, _): cardID = id; itemID = nil
            case .board(let id, let item, _): cardID = id; itemID = item
            }
            let boardTargets = cardID.map { store.leaderBoardTargets(cardID: $0, itemID: itemID) } ?? []
            let focus = cardID.flatMap { store.leaderFocus(cardID: $0, itemID: itemID) }
            let hasObsidian = focus
                .flatMap { focus -> UUID? in
                    if case .note(let id) = focus { return id }
                    return nil
                }
                .flatMap { store.obsidianAppURL(cardID: $0) }
                .map { NSWorkspace.shared.urlForApplication(toOpen: $0) != nil } ?? false
            let agentDisabledReason: String?
            switch focus {
            case .note(let id)?: agentDisabledReason = store.agentDisabledReason(cardID: id)
            case .task(let boardID, let itemID)?: agentDisabledReason = store.agentDisabledReason(cardID: boardID, itemID: itemID)
            case nil: agentDisabledReason = "The card is unavailable."
            }
            leader = LeaderUIState(
                origin: context.origin,
                destinations: context.destinations,
                boardTargets: boardTargets,
                hasObsidian: hasObsidian,
                hasActiveManualT3: cardID.map { store.hasActiveManualT3(cardID: $0, itemID: itemID) } ?? false,
                detachedManualT3Count: cardID.map { store.detachedManualT3Runs(cardID: $0).count } ?? 0,
                editDisabledReason: cardID.flatMap { store.leaderEditDisabledReason(cardID: $0, itemID: itemID) },
                revealDisabledReason: cardID.flatMap { store.leaderRevealDisabledReason(cardID: $0, itemID: itemID) },
                agentDisabledReason: agentDisabledReason,
                agentFocusedTask: focus.map { if case .task = $0 { return true }; return false } ?? false
            )
            store.announce("Commands. \(leader?.rows.map(\.label).joined(separator: ", ") ?? "").")
            if key == "start-A" { handleLeader("A") }
            return
        }
        guard var state = leader else { return }
        if key == "escape" || key == "space" { closeLeader(); return }
        if key == "outside" { closeLeader(restoreFocus: false); return }
        if key == "back" {
            switch state.level {
            case .root:
                closeLeader()
            case .new:
                state.level = .root; state.highlight = 0; leader = state
            case .apps:
                state.level = .root; state.highlight = 0; leader = state
            case .t3modes:
                state.level = .apps; state.highlight = 0; leader = state
            case .payloads:
                state.level = .t3modes; state.highlight = 0; leader = state
            case .links:
                state.level = .payloads; state.highlight = 0; leader = state
            case .projects:
                if var menu = state.projectMenu, menu.back() {
                    state.projectMenu = menu; state.highlight = 0; leader = state
                } else if state.selectedLink == nil {
                    state.level = .payloads; state.highlight = 0; leader = state
                } else {
                    state.level = .links; state.highlight = 0; leader = state
                }
            case .boards:
                if var menu = state.boardMenu, menu.back() {
                    state.boardMenu = menu; state.highlight = 0; leader = state
                } else {
                    state.level = .root; state.highlight = 0; leader = state
                }
            case .move:
                if state.destinations.back() { state.highlight = 0; leader = state }
                else { state.level = .root; state.highlight = 0; leader = state }
            case .join:
                state.level = .root; state.highlight = 0; leader = state
            case .prompts:
                if var menu = state.promptMenu, menu.back() {
                    state.promptMenu = menu; state.highlight = 0; leader = state
                } else {
                    state.level = .join; state.highlight = 0; leader = state
                }
            case .automations:
                state.level = .root; state.highlight = 0; leader = state
            }
            return
        }
        if key == "up" || key == "down" {
            let count = state.rows.count
            if count > 0 { state.highlight = (state.highlight + (key == "up" ? count - 1 : 1)) % count; leader = state }
            return
        }
        if key == "return" {
            guard let row = state.rows.indices.contains(state.highlight) ? state.rows[state.highlight] : nil else { return }
            if let reason = row.disabledReason { store.announce(reason); return }
            handleLeader(row.key)
            return
        }
        switch state.level {
        case .root:
            guard let visible = state.rows.first(where: { $0.key == key }) ?? state.rows.first(where: { $0.key == key.lowercased() }),
                  let node = LeaderUIState.registry.nodes.first(where: { $0.key == visible.key }) else { closeLeader(); return }
            if let reason = visible.disabledReason { store.announce(reason); return }
            switch node {
            case .action("A", _, _):
                performLeaderAgent(state)
                return
            case .action("e", _, _):
                performLeaderEdit(state)
                return
            case .action("r", _, _):
                performLeaderReveal(state)
                return
            case .group("n", _, _): state.level = .new
            case .group("j", _, _): state.level = .join
            case .group("m", _, _): state.level = .move
            case .group("a", _, _): state.level = .apps
            case .action("k", _, _):
                guard !state.boardTargets.isEmpty else { closeLeader(); return }
                if state.boardTargets.count == 1 {
                    let target = state.boardTargets[0]
                    closeLeader()
                    openBoardTarget(target)
                } else {
                    state.boardMenu = LeaderDestinations(titles: state.boardTargets.map(\.title))
                    state.level = .boards
                    state.highlight = 0
                    leader = state
                    store.announce("Kanban boards")
                }
                return
            case .action("u", _, _):
                guard let cardID = state.cardID else { closeLeader(); return }
                let choices = store.automationRerunChoices(cardID: cardID, itemID: state.itemID)
                guard !choices.isEmpty else {
                    closeLeader()
                    store.announce("No configured automation is available for this card’s current column.")
                    return
                }
                state.automationChoices = choices
                state.level = .automations
                state.highlight = 0
                leader = state
                store.announce("Rerun automation. \(choices.map(\.ruleName).joined(separator: ", "))")
                return
            case .action("c", _, _):
                guard let cardID = state.cardID else { closeLeader(); return }
                let focusedRun = state.itemID != nil && store.hasActiveManualT3(cardID: cardID, itemID: state.itemID)
                guard focusedRun || !store.trackedManualT3Runs(cardID: cardID).isEmpty else { closeLeader(); return }
                closeLeader(restoreFocus: false)
                // A focused task clears its own run; otherwise clear every
                // manual run on the card, including detached board runs.
                _ = focusedRun
                    ? store.completeManualT3(cardID: cardID, itemID: state.itemID)
                    : store.completeManualT3(cardID: cardID)
                restoreBoardFocus()
                return
            default: closeLeader(); return
            }
            state.highlight = 0
            leader = state
            store.announce(node.label)
        case .new:
            guard let row = state.rows.first(where: { $0.key == key.lowercased() }) else { closeLeader(); return }
            guard leaderOriginValid(state) else {
                closeLeader(restoreFocus: false)
                store.error = "The board changed. Reopen the New commands."
                restoreBoardFocus()
                return
            }
            let kind: NewCardKind = row.key == "m" ? .markdown : .text
            closeLeader(restoreFocus: false)
            startNewCard(kind)
        case .join:
            guard let row = state.rows.first(where: { $0.key == key.lowercased() }) else { closeLeader(); return }
            if row.key == "p" {
                state.prompts = PromptCatalog.prompts(folder: store.promptFolderURL())
                state.promptMenu = PromptMenu(prompts: state.prompts)
                state.level = .prompts
                state.highlight = 0
                leader = state
                store.announce("Prompts")
            } else if row.key == "f" {
                closeLeader(restoreFocus: false)
                joinFile(target: leaderJoinTarget(state))
                restoreBoardFocus()
            } else {
                closeLeader()
            }
        case .prompts:
            guard var menu = state.promptMenu else { closeLeader(); return }
            switch menu.select(key) {
            case .page:
                state.promptMenu = menu; state.highlight = 0; leader = state
            case .cancel:
                closeLeader()
            case .prompt(let id):
                guard let prompt = state.prompts.first(where: { $0.id == id }), let target = leaderJoinTarget(state) else { closeLeader(); return }
                closeLeader(restoreFocus: false)
                store.workspace.addJoinPrompt(cardID: target.cardID, itemID: target.itemID, name: prompt.name, text: prompt.text)
                store.persist()
                store.announce("Joined \(prompt.name).")
                restoreBoardFocus()
            }
        case .automations:
            guard let row = state.rows.first(where: { $0.key == key.lowercased() }) else { closeLeader(); return }
            guard let index = Int(row.key), state.automationChoices.indices.contains(index - 1) else { closeLeader(); return }
            let choice = state.automationChoices[index - 1]
            if let reason = choice.disabledReason { store.announce(reason); return }
            guard let cardID = state.cardID else { closeLeader(); return }
            closeLeader(restoreFocus: false)
            store.rerunAutomation(cardID: cardID, itemID: state.itemID, ruleID: choice.id)
            restoreBoardFocus()
        case .apps:
            guard let row = state.rows.first(where: { $0.key == key.lowercased() }) else { closeLeader(); return }
            if row.key == "o" {
                guard let id = state.cardID, let url = store.obsidianAppURL(cardID: id) else {
                    closeLeader()
                    store.error = "This card is not inside an Obsidian vault Crow can open."
                    return
                }
                closeLeader()
                guard NSWorkspace.shared.urlForApplication(toOpen: url) != nil else {
                    store.error = "Obsidian is not installed or cannot handle this note."
                    return
                }
                if NSWorkspace.shared.open(url) {
                    store.announce("Opened in Obsidian.")
                } else {
                    store.error = "Obsidian could not open this note."
                }
                return
            }
            if row.key == "e" {
                closeLeader()
                if let id = state.cardID, let card = store.card(id: id) { NSWorkspace.shared.open(card.url) }
                return
            }
            guard row.key == "t" else { closeLeader(); return }
            state.choices = T3HandoffAvailability.modeChoices(
                cliAvailable: store.t3CLIAvailable,
                projects: store.t3Projects,
                catalogPath: store.t3CatalogPath
            )
            state.modeChoices = state.choices
            state.level = .t3modes
            state.highlight = 0
            leader = state
            store.announce("T3 Code. Start and track, or prepare a draft.")
        case .t3modes:
            guard let choice = state.modeChoices.first(where: { $0.key == key.lowercased() }) else { closeLeader(); return }
            guard choice.isAvailable, let mode = T3HandoffMode(rawValue: choice.id) else {
                store.announce(choice.unavailableReason ?? "Unavailable.")
                return
            }
            state.handoffMode = mode
            guard let read = leaderRead(state) else { return }
            state.payloadChoices = LeaderPayload.choices(hasText: !read.text.isEmpty, hasRenderedText: !read.text.isEmpty, links: read.links)
            guard !state.payloadChoices.isEmpty else {
                store.announce("No T3 payload is available for this card.")
                return
            }
            state.level = .payloads
            state.highlight = 0
            leader = state
            store.announce("T3 Code payloads")
        case .payloads:
            guard let choice = state.payloadChoices.first(where: { $0.key == key.lowercased() }) else { closeLeader(); return }
            guard choice.isAvailable else { store.announce(choice.unavailableReason ?? "Unavailable."); return }
            guard let kind = T3PayloadKind(rawValue: choice.id) else { closeLeader(); return }
            if kind == .link {
                guard let read = leaderRead(state) else { return }
                guard !read.links.isEmpty else { store.announce("No resolvable link exists for this card."); return }
                state.choices = read.links
                state.level = .links
                state.highlight = 0
                leader = state
                store.announce("Links")
                return
            }
            state.payloadKind = kind
            openProjectMenu(&state)
        case .links:
            guard let choice = state.choices.first(where: { $0.key == key.lowercased() }) else { closeLeader(); return }
            guard let value = choice.value, let url = URL(string: value) else { closeLeader(); return }
            state.selectedLink = LeaderChoice(id: choice.id, key: choice.key, label: choice.label, detail: choice.detail, value: url.absoluteString)
            state.payloadKind = .link
            openProjectMenu(&state)
        case .projects:
            guard var menu = state.projectMenu else { closeLeader(); return }
            switch menu.select(key) {
            case .page, .shortlist:
                state.projectMenu = menu; state.highlight = 0; leader = state
            case .cancel:
                closeLeader()
            case .destination(let index):
                state.projectMenu = menu
                guard state.projects.indices.contains(index) else { closeLeader(); return }
                let project = state.projects[index]
                switch state.handoffMode {
                case .startAndTrack?:
                    guard project.canStartWithCLI else {
                        store.announce("\(project.title) cannot be started from the command line.")
                        return
                    }
                    dispatchT3Start(state, project: project)
                case .prepareDraft?:
                    guard project.canPrepareDraft else {
                        store.announce("\(project.title) cannot be targeted by a T3 prompt link.")
                        return
                    }
                    dispatchT3Draft(state, project: project)
                case nil:
                    closeLeader()
                }
            }
        case .boards:
            guard var menu = state.boardMenu else { closeLeader(); return }
            switch menu.select(key) {
            case .page, .shortlist:
                state.boardMenu = menu; state.highlight = 0; leader = state
            case .cancel:
                closeLeader()
            case .destination(let index):
                guard state.boardTargets.indices.contains(index) else { closeLeader(); return }
                let target = state.boardTargets[index]
                closeLeader()
                openBoardTarget(target)
            }
        case .move:
            switch state.destinations.select(key) {
            case .page, .shortlist:
                state.highlight = 0; leader = state
            case .cancel:
                closeLeader()
            case .destination(let index):
                closeLeader(restoreFocus: false)
                performLeaderMove(state, index: index)
            }
        }
    }
    /// Reveal only requires the captured card/board to still be current. The
    /// resolved file identity is rechecked separately by `leaderSourceFile`.
    func leaderTargetValid(_ state: LeaderUIState) -> Bool {
        switch state.origin {
        case .workspace(let id, _, _):
            guard let id else { return false }
            return rootBoard == nil && store.selected == id && store.card(id: id) != nil
        case .board(let id, _, _):
            return rootBoard == id && store.card(id: id) != nil
        }
    }
    func performLeaderEdit(_ state: LeaderUIState) {
        guard leaderTargetValid(state), let cardID = state.cardID,
              let focus = store.leaderFocus(cardID: cardID, itemID: state.itemID) else {
            closeLeader(restoreFocus: false)
            store.error = LeaderActionError.stale.localizedDescription
            restoreBoardFocus()
            return
        }
        do {
            let target: LeaderEditTarget
            switch focus {
            case .note(let id):
                guard let revision = store.card(id: id)?.snapshot?.revision else { throw LeaderActionError.stale }
                target = try store.leaderEditTarget(cardID: id, expected: revision, itemID: nil)
            case .task(let boardID, let itemID):
                guard let revision = store.card(id: boardID)?.snapshot?.revision else { throw LeaderActionError.stale }
                target = try store.leaderEditTarget(cardID: boardID, expected: revision, itemID: itemID)
            }
            switch target {
            case .note(let id):
                guard let card = store.card(id: id) else { throw LeaderActionError.unavailable }
                closeLeader(restoreFocus: false)
                store.open(card)
                store.beginEdit()
                guard store.editing else {
                    store.error = "The card could not be opened for editing."
                    restoreBoardFocus()
                    return
                }
                store.announce("Editing \(card.url.lastPathComponent).")
            case .task(let boardID, let itemID, _, let taskRevision):
                guard let boardCard = store.card(id: boardID), let snapshot = boardCard.snapshot,
                      snapshot.revision == taskRevision else { throw LeaderActionError.stale }
                let board = KanbanBoard(markdown: snapshot.text)
                guard let item = board.columns.lazy.flatMap({ $0.cards }).first(where: { $0.id == itemID }) else {
                    throw LeaderActionError.stale
                }
                closeLeader(restoreFocus: false)
                boardItemDraft = item.text
                boardItemRevision = taskRevision
                editBoardItem = item
            }
        } catch {
            closeLeader(restoreFocus: false)
            store.error = (error as? LocalizedError)?.errorDescription ?? error.localizedDescription
            restoreBoardFocus()
        }
    }
    func performLeaderAgent(_ state: LeaderUIState) {
        guard let cardID = state.cardID, leaderTargetValid(state),
              let focus = store.leaderFocus(cardID: cardID, itemID: state.itemID) else {
            closeLeader(restoreFocus: false)
            store.error = "The focused card is unavailable."
            restoreBoardFocus()
            return
        }
        let reason: String?
        switch focus {
        case .note(let id): reason = store.agentDisabledReason(cardID: id)
        case .task(let boardID, let itemID): reason = store.agentDisabledReason(cardID: boardID, itemID: itemID)
        }
        if let reason {
            closeLeader(restoreFocus: false)
            store.error = reason
            restoreBoardFocus()
            return
        }
        closeLeader(restoreFocus: false)
        let opened: AgentTerminalRuntime?
        switch focus {
        case .note(let id): opened = agentManager.openSession(cardID: id)
        case .task(let boardID, let itemID): opened = agentManager.openSession(cardID: boardID, itemID: itemID)
        }
        if opened == nil { restoreBoardFocus() }
    }

    func leaderJoinTarget(_ state: LeaderUIState) -> AgentTarget? {
        guard let cardID = state.cardID, let focus = store.leaderFocus(cardID: cardID, itemID: state.itemID) else { return nil }
        switch focus {
        case .note(let id): return AgentTarget(cardID: id)
        case .task(let boardID, let itemID): return AgentTarget(cardID: boardID, itemID: itemID)
        }
    }

    func joinURL(_ url: URL, target: AgentTarget) {
        let bookmark = try? url.bookmarkData(options: .withSecurityScope, includingResourceValuesForKeys: nil, relativeTo: nil)
        store.workspace.addJoinFile(
            cardID: target.cardID,
            itemID: target.itemID,
            name: url.deletingPathExtension().lastPathComponent,
            path: url.path,
            bookmark: bookmark
        )
        store.persist()
        store.announce("Joined \(url.lastPathComponent) as a read-only reference.")
    }

    func joinFile(target: AgentTarget?) {
        guard let target else { return }
        if let itemID = target.itemID, let card = store.card(id: target.cardID), let snapshot = card.snapshot,
           let text = try? KanbanEditor.taskMarkdown(markdown: snapshot.text, itemID: itemID) {
            let references = WikiReference.parse(text).filter { !$0.embedded }
            if references.count == 1,
               case .missing = store.resolveWiki(references[0], source: card.url, candidates: store.wikiCandidates),
               let url = try? store.createWikiTarget(reference: references[0], sourceCardID: card.id) {
                joinURL(url, target: target)
                return
            }
        }
        let panel = NSOpenPanel()
        panel.allowsMultipleSelection = false
        panel.canChooseDirectories = false
        panel.allowedContentTypes = [UTType(filenameExtension: "md") ?? .plainText]
        panel.prompt = "Join File"
        guard panel.runModal() == .OK, let url = panel.url else { return }
        joinURL(url, target: target)
    }

    func performLeaderReveal(_ state: LeaderUIState) {
        guard let cardID = state.cardID, leaderTargetValid(state) else {
            closeLeader(restoreFocus: false)
            store.error = LeaderActionError.stale.localizedDescription
            restoreBoardFocus()
            return
        }
        do {
            guard let focus = store.leaderFocus(cardID: cardID, itemID: state.itemID) else { throw LeaderActionError.unavailable }
            let url: URL
            switch focus {
            case .note(let id): url = try store.leaderSourceFile(cardID: id)
            case .task: throw LeaderActionError.unavailable
            }
            closeLeader(restoreFocus: false)
            store.revealInFinder(url)
            store.announce("Revealed \(url.lastPathComponent) in Finder.")
        } catch {
            closeLeader(restoreFocus: false)
            store.error = (error as? LocalizedError)?.errorDescription ?? error.localizedDescription
            restoreBoardFocus()
        }
    }
    func openProjectMenu(_ state: inout LeaderUIState) {
        let mode = state.handoffMode ?? .prepareDraft
        let projects = store.t3Projects.filter { mode == .startAndTrack ? $0.canStartWithCLI : $0.canPrepareDraft }
        guard !projects.isEmpty else {
            let reason = mode == .startAndTrack
                ? T3HandoffAvailability.startReason(cliAvailable: store.t3CLIAvailable, projects: store.t3Projects, catalogPath: store.t3CatalogPath)
                : T3HandoffAvailability.draftReason(projects: store.t3Projects, catalogPath: store.t3CatalogPath)
            store.announce(reason ?? "No T3 Code project is configured.")
            return
        }
        state.projects = projects
        state.projectMenu = LeaderDestinations(titles: projects.map(\.title))
        state.level = .projects
        state.highlight = 0
        leader = state
        store.announce("Projects")
    }

    func dispatchT3Start(_ state: LeaderUIState, project: T3Project) {
        guard leaderOriginValid(state) else {
            closeLeader()
            store.error = "The card changed. Reopen the command menu."
            return
        }
        guard let payload = state.payloadKind, let cardID = state.cardID,
              let targets = store.t3HandoffTargets(cardID: cardID, itemID: state.itemID) else { closeLeader(); return }
        let link = state.selectedLink.flatMap { $0.value.flatMap(URL.init(string:)) }
        closeLeader()
        switch store.startManualT3(
            cardID: targets.payload.cardID, expected: targets.payload.revision, itemID: targets.payload.itemID,
            trackingCardID: targets.trackingCardID, trackingItemID: targets.trackingItemID,
            trackingRevision: targets.trackingRevision,
            payload: payload, link: link, project: project
        ) {
        case .success(let started) where started.persisted:
            store.announce("Started T3 Code in \(project.title). Tracking run \(started.run.threadID ?? "").")
        case .success:
            // The store already reported that tracking could not be saved.
            break
        case .failure:
            break // The store has already surfaced an actionable error.
        }
    }
    func dispatchT3Draft(_ state: LeaderUIState, project: T3Project) {
        guard leaderOriginValid(state) else {
            closeLeader()
            store.error = "The card changed. Reopen the command menu."
            return
        }
        guard let payload = state.payloadKind, let cardID = state.cardID,
              let targets = store.t3HandoffTargets(cardID: cardID, itemID: state.itemID) else { closeLeader(); return }
        let link = state.selectedLink.flatMap { $0.value.flatMap(URL.init(string:)) }
        closeLeader()
        do {
            let prepared = try store.prepareT3Draft(
                cardID: targets.payload.cardID, expected: targets.payload.revision,
                itemID: targets.payload.itemID, payload: payload, link: link, project: project
            )
            guard NSWorkspace.shared.urlForApplication(toOpen: prepared.url) != nil else {
                store.error = "T3 Code is not installed or does not handle draft links on this Mac."
                return
            }
            guard NSWorkspace.shared.open(prepared.url) else {
                store.error = "T3 Code could not open the draft link. The project or payload may be unavailable."
                return
            }
            if !prepared.includedJoinIDs.isEmpty {
                let consumed = store.workspace.consumeJoins(cardID: targets.payload.cardID, itemID: targets.payload.itemID, ids: prepared.includedJoinIDs)
                store.workspace.recordT3Restore(cardID: targets.payload.cardID, itemID: targets.payload.itemID, items: consumed)
                store.persist()
            }
            store.announce("T3 draft prepared in \(project.title). Review it before sending.")
        } catch T3DraftLink.LinkError.tooLong {
            store.error = "That handoff is too long for a T3 prompt link (8,000 UTF-16 units). Go back and choose a smaller payload; all joined prompts are preserved."
        } catch T3DraftLink.LinkError.invalidRepository {
            store.error = "\(project.title) does not expose a repository that a T3 prompt link can target."
        } catch {
            store.error = "The T3 draft could not be prepared: \(error.localizedDescription)"
        }
    }
    func openBoardTarget(_ target: CrowStore.LeaderBoardTarget) {
        openBoard(target.cardID)
        store.announce("Opened \(target.title).")
    }
    func refreshLeaderBoards() {
        guard var state = leader, state.level == .root, let cardID = state.cardID else { return }
        let targets = store.leaderBoardTargets(cardID: cardID, itemID: state.itemID)
        if targets != state.boardTargets {
            state.boardTargets = targets
            leader = state
        }
    }
    func performLeaderMove(_ state: LeaderUIState, index: Int) {
        guard leaderOriginValid(state) else {
            store.error = "The card changed. Reopen the command menu."
            restoreBoardFocus()
            return
        }
        switch state.origin {
        case .workspace(let optionalID, _, let optionalRevision):
            guard let id = optionalID, let revision = optionalRevision, Workflow.allCases.indices.contains(index) else { restoreBoardFocus(); return }
            guard (try? store.leaderRead(cardID: id, expected: revision)) != nil else {
                store.error = "The card changed or is unavailable. Reopen the command menu."
                restoreBoardFocus()
                return
            }
            if !store.moveWorkspaceCard(id, to: Workflow.allCases[index]) {
                store.announce("The card could not be moved to \(Workflow.allCases[index].label).")
            } else {
                workspaceMoveRequest += 1
            }
        case .board(let id, let optionalItem, let revision):
            guard let item = optionalItem, let card = store.card(id: id), let snapshot = card.snapshot else { restoreBoardFocus(); return }
            let board = KanbanBoard(markdown: snapshot.text)
            guard board.columns.indices.contains(index) else { restoreBoardFocus(); return }
            _ = moveBoardItem(card: card, board: board, itemID: item, destinationID: board.columns[index].id, revision: revision)
        }
        restoreBoardFocus()
    }
    @ViewBuilder func leaderPopup(_ state: LeaderUIState) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 6) {
                Text(state.breadcrumb).font(.headline).foregroundColor(CrowTheme.Palette.paper)
                Spacer(minLength: 8)
                Text("Space").font(.system(size: 10, weight: .semibold, design: .monospaced)).foregroundColor(CrowTheme.Palette.secondary)
            }
            .accessibilityElement(children: .combine)
            .accessibilityAddTraits(.isHeader)
            ScrollViewReader { proxy in
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 2) {
                        ForEach(Array(state.rows.enumerated()), id: \.element.id) { index, row in
                            leaderRow(row, highlighted: index == state.highlight).id(row.id)
                        }
                    }
                }
                .frame(maxHeight: state.scrollHeight)
                .onChange(of: state.highlight) { _ in
                    guard state.rows.indices.contains(state.highlight) else { return }
                    withAnimation(.easeOut(duration: 0.1)) { proxy.scrollTo(state.rows[state.highlight].id, anchor: .center) }
                }
            }
            Divider().overlay(CrowTheme.Palette.secondary.opacity(0.25))
            HStack(spacing: 12) {
                Text("Esc Close").foregroundColor(CrowTheme.Palette.secondary)
                Text("⌫ Back").foregroundColor(CrowTheme.Palette.secondary)
                Spacer(minLength: 0)
                Text("↑↓ Select  Return Run").foregroundColor(CrowTheme.Palette.secondary)
            }.font(.caption2)
        }
        .padding(14)
        .background(CrowTheme.Palette.deepWater, in: RoundedRectangle(cornerRadius: CrowTheme.Radius.control + 4))
        .overlay(RoundedRectangle(cornerRadius: CrowTheme.Radius.control + 4).strokeBorder(.white.opacity(contrast == .increased ? 0.7 : 0.28), lineWidth: contrast == .increased ? 2 : 1))
        .background(LeaderClickMonitor())
        .accessibilityElement(children: .contain)
    }
    @ViewBuilder func leaderRow(_ row: LeaderRow, highlighted: Bool) -> some View {
        Button {
            handleLeader(row.key)
        } label: {
            HStack(alignment: .top, spacing: 10) {
                Text(row.key == "A" ? "⇧A" : row.key.lowercased())
                    .font(.system(size: 11, weight: .semibold, design: .monospaced))
                    .foregroundColor(row.disabledReason == nil ? CrowTheme.Palette.deepWater : CrowTheme.Palette.secondary)
                    .frame(minWidth: 24)
                    .padding(.vertical, 3)
                    .background(row.disabledReason == nil ? CrowTheme.Palette.seafoam : Color.white.opacity(0.1), in: RoundedRectangle(cornerRadius: 5))
                VStack(alignment: .leading, spacing: 1) {
                    Text(row.label).foregroundColor(row.disabledReason == nil ? CrowTheme.Palette.paper : CrowTheme.Palette.secondary)
                    if let detail = row.detail, !detail.isEmpty, row.disabledReason == nil {
                        Text(detail).font(.caption2).foregroundColor(CrowTheme.Palette.secondary).lineLimit(1)
                    }
                    if let reason = row.disabledReason {
                        Text(reason).font(.caption2).foregroundColor(CrowTheme.Palette.amber).fixedSize(horizontal: false, vertical: true)
                    }
                }
                Spacer(minLength: 0)
                if row.isBranch { Text("›").foregroundColor(CrowTheme.Palette.secondary) }
            }
            .padding(.horizontal, 8)
            .padding(.vertical, 6)
            .background(highlighted ? CrowTheme.Palette.seafoam.opacity(0.18) : .clear, in: RoundedRectangle(cornerRadius: 7))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(row.disabledReason == nil ? row.label : "\(row.label), unavailable. \(row.disabledReason ?? "")")
        .accessibilityHint(row.disabledReason != nil ? "Unavailable" : (row.isBranch ? "Opens a submenu" : "Runs this command"))
    }
    func moveWorkspaceCard(_ direction: String) {
        guard let id = store.selected, let card = store.cards.first(where: { $0.id == id }), let start = workspaceCardFrames[id] else {
            if reduceMotion { _ = store.moveWorkspaceSelection(direction) } else { withAnimation(.easeOut(duration: 0.28)) { _ = store.moveWorkspaceSelection(direction) } }; return
        }
        let statuses = Workflow.allCases
        guard let current = statuses.firstIndex(of: store.status(card)) else { return }
        let horizontal = direction == "moveLeft" ? -1 : direction == "moveRight" ? 1 : 0
        let targetIndex = current + horizontal
        guard statuses.indices.contains(targetIndex) else { return }
        let destination = statuses[targetIndex]
        var target: CGPoint?
        if horizontal == 0 {
            let list = store.cards.filter { store.status($0) == destination && store.visible($0) }
            if let row = list.firstIndex(where: { $0.id == id }) {
                let other = row + (direction == "moveUp" ? -1 : 1)
                if list.indices.contains(other), let frame = workspaceCardFrames[list[other].id] {
                    target = CGPoint(x: frame.midX, y: direction == "moveUp" ? frame.minY + start.height / 2 : frame.maxY - start.height / 2)
                }
            }
        } else if let frame = workspaceColumnFrames[destination] {
            let shift = frame.minX < 0 ? frame.minX : max(0, frame.maxX - workspaceViewportWidth)
            target = CGPoint(x: frame.minX - shift + start.width / 2, y: frame.minY + 28 + start.height / 2)
        } else if horizontal != 0, Workflow(rawValue: store.view.lowercased()) != nil {
            target = CGPoint(x: start.midX, y: (workspaceColumnFrames[store.status(card)]?.minY ?? start.minY - 28) + 28 + start.height / 2)
        }
        let flight = (!reduceMotion && target != nil) ? WorkspaceFlight(card: card, frame: start, target: target!) : nil
        if let flight { workspaceFlight = flight }
        var changed = false
        if reduceMotion { changed = store.moveWorkspaceSelection(direction) }
        else { withAnimation(.easeOut(duration: 0.28)) { changed = store.moveWorkspaceSelection(direction) } }
        guard changed else { workspaceFlight = nil; return }
        workspaceMoveRequest += 1
    }
    func clearFilter(_ filter: SavedFilter) {
        store.search = ""
        store.switchView(["All work", "Backlog", "Triage", "Work"].contains(filter.parentView) ? filter.parentView : "All work")
    }
    func column(_ status: Workflow) -> some View {
        let cards = store.cards.filter { store.status($0) == status && store.visible($0) }
        return VStack(alignment: .leading, spacing: 12) {
            HStack { Text(status.label).fontWeight(.semibold); Text("\(cards.count)").foregroundColor(CrowTheme.Palette.secondary); Spacer() }.font(.subheadline)
            ScrollViewReader { proxy in ScrollView { LazyVStack(spacing: 12) { ForEach(cards) { card in cardView(card).id(card.id) }; if cards.isEmpty { Text("No cards in \(status.label)").foregroundColor(CrowTheme.Palette.secondary).padding() } }.background(ScrollPositionKeeper(store: store, key: "\(store.view)-\(status.rawValue)").id("\(store.view)-\(status.rawValue)")) }.onChange(of: store.navigationRequest) { _ in if let id = store.selected, cards.contains(where: { $0.id == id }) { proxy.scrollTo(id) } }
            .onChange(of: workspaceMoveRequest) { request in
                guard let id = store.selected, cards.contains(where: { $0.id == id }) else { return }
                if reduceMotion { proxy.scrollTo(id) }
                else { DispatchQueue.main.asyncAfter(deadline: .now() + 0.06) { if request == workspaceMoveRequest { withAnimation(.easeOut(duration: 0.24)) { proxy.scrollTo(id) } } } }
            } }
        }.frame(width: CrowTheme.Layout.columnWidth)
    }
    func cardView(_ card: Card) -> some View {
        Button { store.open(card) } label: {
            VStack(alignment: .leading, spacing: 10) {
                HStack {
                    if card.projection?.source.lowercased() == "slack", let url = CrowResources.bundle.url(forResource: "Slack", withExtension: "svg"), let icon = NSImage(contentsOf: url) {
                        Image(nsImage: icon).resizable().frame(width: 12, height: 12).accessibilityHidden(true); Text("Slack")
                    } else { Label(card.projection?.source.capitalized ?? "Unavailable", systemImage: sourceSymbol(card.projection?.source)) }
                    Spacer(); Text(card.projection?.project ?? "")
                }.font(.caption).foregroundColor(CrowTheme.Palette.secondary)
                Text(card.projection?.title ?? card.url.deletingPathExtension().lastPathComponent).font(CrowTheme.TypeScale.cardTitle).lineLimit(3).frame(maxWidth: .infinity, alignment: .leading)
                if let p = card.projection, !p.preview.isEmpty { Text(p.preview).font(.subheadline).foregroundColor(CrowTheme.Palette.secondary).lineLimit(3) }
                if let p = card.projection, !p.tags.isEmpty { Text(p.tags.map { "#" + $0 }.joined(separator: "  ")).font(.caption).foregroundColor(CrowTheme.Palette.seafoam) }
                let joined = store.workspace.joins(cardID: card.id)
                if !joined.items.isEmpty { JoinedRowView(stack: joined) }
                if agentManager.isRunning(cardID: card.id) { Text("Agent working").font(.caption).foregroundColor(CrowTheme.Palette.seafoam) }
                if store.agentDrafts.contains(where: { $0.key.cardID == card.id && $0.value.dirty }) { Text("Agent edit · unsaved").font(.caption).foregroundColor(CrowTheme.Palette.amber) }
                if store.workspace.t3Restore(cardID: card.id) != nil { Text("T3 handoff restorable").font(.caption).foregroundColor(CrowTheme.Palette.secondary) }
                if let run = store.activeManualT3Runs(cardID: card.id).first
                    ?? store.trackedManualT3Runs(cardID: card.id).first,
                   let status = run.manualT3StatusText {
                    Text(status)
                        .font(.caption)
                        .foregroundColor(CrowTheme.Palette.seafoam)
                        .accessibilityLabel(run.manualT3AccessibilityLabel)
                }
                if let error = card.error { Text(error).font(.caption).foregroundColor(CrowTheme.Palette.amber) }
                if let lock = store.lock(for: card) { Text("Locked · \(lock.owner)").font(.caption).foregroundColor(CrowTheme.Palette.amber) }
                if let warnings = card.projection?.warnings, !warnings.isEmpty { Text("Metadata warning").font(.caption).foregroundColor(CrowTheme.Palette.amber).help(warnings.joined(separator: "\n")) }
                Text("\(card.url.lastPathComponent) · \(card.url.deletingLastPathComponent().lastPathComponent)").font(.caption).foregroundColor(CrowTheme.Palette.secondary).lineLimit(2)
            }.modifier(CrowCardSurface())
        }.buttonStyle(.plain).focused($cardFocus, equals: card.id)
        .matchedGeometryEffect(id: card.id, in: kanbanMotion)
        .opacity(workspaceFlight?.card.id == card.id ? 0 : 1)
        .background(GeometryReader { geometry in Color.clear.preference(key: WorkspaceCardFrames.self, value: [card.id: geometry.frame(in: .named("workspaceViewport"))]) })
        .background(GeometryReader { geometry in Color.clear.preference(key: CardMidpointKey.self, value: [card.id: geometry.frame(in: .named("crowBoard")).midY]) })
        .accessibilityAddTraits(store.selected == card.id ? .isSelected : [])
        .overlay(RoundedRectangle(cornerRadius: CrowTheme.Radius.card).strokeBorder(store.selected == card.id ? Color.white : Color.clear, lineWidth: 2))
        .contextMenu {
            if card.snapshot != nil { Button("Open as Kanban board") { _ = navigateToBoard(card.id) } }
            Menu("Move to…") { ForEach(Workflow.allCases) { status in Button(status.label) { store.move(card.id, to: status) } }; Button("Use file status") { store.move(card.id, to: nil) } }
            if store.workspace.t3Restore(cardID: card.id) != nil { Button("Restore joined prompts") { store.t3RestoreJoinAlbum(cardID: card.id) } }
            let trackedRuns = store.trackedManualT3Runs(cardID: card.id)
            if !trackedRuns.isEmpty {
                Button(trackedRuns.count == 1 ? "Mark T3 Code run complete" : "Stop tracking \(trackedRuns.count) T3 Code runs") {
                    store.completeManualT3(cardID: card.id)
                }
            }
            Button("Locate…") { store.locate(card.id) }; Button("Retry") { store.refresh() }; if card.error == FileError.largeFile.localizedDescription { Button("Load large file…") { store.approveLargeFile(card.id) } }; Button("Remove from board") { store.remove(card.id) }
        }
    }
    func kanbanBoard(_ card: Card, _ text: String) -> some View {
        let presentation = kanbanCache.project(text: text, revision: card.snapshot!.revision)
        let board = presentation.board
        let filter = store.boardFilter(for: card.url)
        let displayBoard = board.filtered(filter)
        let visualCards = KanbanVisualCard.makeColumns(displayBoard)
        return VStack(alignment: .leading, spacing: 16) {
            HStack {
                Button(canGoBack ? "‹ Back" : "‹ All work") { if canGoBack { _ = goBack() } else { _ = navigateToView("All work") } }
                Text(card.projection?.title ?? card.url.lastPathComponent).font(.title2).lineLimit(1)
                Spacer()
                if !board.columns.isEmpty { Button("Add Column…") { beginAddColumn() } }
                Button("Read / edit Markdown") { store.open(card) }; Menu("Vaults") {
                    Button("Add vault…") { store.chooseVault() }
                    Button("Refresh vaults") { store.restoreVault() }
                    ForEach(store.workspace.vaults) { vault in
                        Button("Remove \(URL(fileURLWithPath: vault.path).lastPathComponent)") { store.removeVault(vault.id) }
                    }
                }
            }
            HStack(spacing: 8) {
                Image(systemName: "magnifyingglass").foregroundColor(CrowTheme.Palette.secondary)
                TextField("Filter tasks", text: Binding(
                    get: { store.boardFilter(for: card.url) },
                    set: { value in
                        store.setBoardFilter(value, for: card.url)
                        reconcileBoardSelection(board: board, display: board.filtered(value))
                    }
                )).textFieldStyle(.plain).focused($boardFilterFocused)
                .onExitCommand { boardFilterFocused = false }
                if !filter.isEmpty { Button("Clear") { store.setBoardFilter("", for: card.url); reconcileBoardSelection(board: board, display: board) } }
            }.padding(8).background(.white.opacity(0.08), in: RoundedRectangle(cornerRadius: 8))
            let detachedRuns = store.detachedManualT3Runs(cardID: card.id)
            if !detachedRuns.isEmpty {
                HStack(spacing: 8) {
                    Image(systemName: "exclamationmark.triangle").accessibilityHidden(true)
                    Text(detachedRuns.count == 1
                         ? "1 T3 Code run is no longer attached to a task"
                         : "\(detachedRuns.count) T3 Code runs are no longer attached to tasks")
                        .accessibilityLabel(detachedRuns.count == 1
                            ? "1 T3 Code run is no longer attached to a task. It is still tracked."
                            : "\(detachedRuns.count) T3 Code runs are no longer attached to tasks. They are still tracked.")
                    Spacer()
                    Button("Stop tracking") {
                        let ids = Set(detachedRuns.map(\.id))
                        store.workspace.completeManualT3Runs { ids.contains($0.id) }
                        store.persist()
                        store.announce("Stopped tracking detached T3 Code runs. They continue in T3.")
                    }
                        .accessibilityLabel("Stop tracking T3 Code runs that are no longer attached")
                }
                .font(.caption)
                .foregroundColor(CrowTheme.Palette.amber)
                .padding(8)
                .background(.white.opacity(0.08), in: RoundedRectangle(cornerRadius: 8))
            }
            if board.columns.isEmpty {
                VStack(spacing: 12) {
                    Text("This board has no columns yet.").font(.title3)
                    Text("Add a column to start placing tasks in \(card.url.lastPathComponent).").foregroundColor(CrowTheme.Palette.secondary)
                    Button("Add Column…") { beginAddColumn() }
                }.frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
            GeometryReader { geometry in
                ScrollViewReader { proxy in
                    VStack(alignment: .leading, spacing: 8) {
                        HStack {
                            Button("Previous column") { visibleBoardColumn = min(board.columns.count - 1, max(0, visibleBoardColumn - 1)); proxy.scrollTo(visibleBoardColumn, anchor: .leading) }.disabled(board.columns.isEmpty || visibleBoardColumn <= 0)
                            Button("Next column") { visibleBoardColumn = min(board.columns.count - 1, visibleBoardColumn + 1); proxy.scrollTo(visibleBoardColumn, anchor: .leading) }.disabled(board.columns.isEmpty || visibleBoardColumn >= board.columns.count - 1)
                            Text("Space Commands · Scroll horizontally for more columns; scroll within a column for more cards.").font(.caption).foregroundColor(CrowTheme.Palette.secondary)
                        }
                        ScrollView(.horizontal, showsIndicators: true) {
                            HStack(alignment: .top, spacing: 16) {
                                ForEach(Array(displayBoard.columns.enumerated()), id: \.offset) { columnIndex, column in
                                    VStack(alignment: .leading, spacing: 8) {
                                        HStack { Text(column.title).font(.headline); Spacer(); Text("\(column.cards.count)") }
                                            .contentShape(Rectangle())
                                            .focusable().focused($focusedColumnHeader, equals: columnIndex)
                                            .simultaneousGesture(TapGesture().onEnded {
                                                activeBoardColumn = columnIndex
                                                kanbanSelectionValid = false
                                                focusedColumnHeader = columnIndex
                                            })
                                            .accessibilityLabel("\(column.title) column")
                                        ScrollViewReader { verticalProxy in
                                        ScrollView(.vertical, showsIndicators: true) {
                                            LazyVStack(alignment: .leading, spacing: 8) {
                                                ForEach(visualCards[columnIndex]) { visual in
                                                    let item = visual.item
                                                    VStack(alignment: .leading, spacing: 6) {
                                                        if WikiReference.parse(item.text).isEmpty && item.details.allSatisfy({ WikiReference.parse($0).isEmpty }) {
                                                            Button { if let c = displayBoard.columns.firstIndex(where: { $0.id == column.id }), let r = column.cards.firstIndex(where: { $0.id == item.id }) { kanbanCursor.select(column: c, row: r); kanbanSelectionValid = true }; selectedBoardItem = item } label: {
                                                                VStack(alignment: .leading, spacing: 6) {
                                                                    HStack(alignment: .top) { Text(item.checked ? "✓" : "○"); Text(displayMarkdownLine(item.text)); Spacer(minLength: 0) }
                                                                    ForEach(Array(item.details.enumerated()), id: \.offset) { _, detail in Text(displayMarkdownLine(detail)).font(.caption) }
                                                                }.frame(maxWidth: .infinity, alignment: .leading).contentShape(Rectangle())
                                                            }.buttonStyle(.plain).accessibilityLabel(item.text)
                                                            .onDrag { draggedBoardItem = (card.id, item.id, card.snapshot!.revision); return NSItemProvider(object: "Crow Kanban card" as NSString) }
                                                        } else {
                                                            HStack(alignment: .top) { Text(item.checked ? "✓" : "○"); wikiLine(item.text, source: card) }
                                                            ForEach(Array(item.details.enumerated()), id: \.offset) { _, detail in wikiLine(detail, source: card).font(.caption) }
                                                            Button("Open card") { if let c = displayBoard.columns.firstIndex(where: { $0.id == column.id }), let r = column.cards.firstIndex(where: { $0.id == item.id }) { kanbanCursor.select(column: c, row: r); kanbanSelectionValid = true }; selectedBoardItem = item }.font(.caption)
                                                        }
                                                        if let run = store.activeManualT3Runs(cardID: card.id, item: item).first, let status = run.manualT3StatusText {
                                                            HStack(spacing: 6) {
                                                                Text(status)
                                                                    .font(.caption)
                                                                    .foregroundColor(CrowTheme.Palette.seafoam)
                                                                    .accessibilityLabel(run.manualT3AccessibilityLabel)
                                                                Button("Mark complete") { store.completeManualT3(cardID: card.id, itemID: item.id) }
                                                                    .font(.caption)
                                                                    .buttonStyle(.borderless)
                                                            }
                                                        }
                                                        JoinedRowView(stack: store.boardTaskJoins(board: card, item: item), availableWidth: CrowTheme.Layout.columnWidth - CrowTheme.Space.medium * 4)
                                                    }
                                                    .frame(maxWidth: .infinity, alignment: .leading).padding(12)
                                                    .background(.white.opacity(0.09), in: RoundedRectangle(cornerRadius: 12))
                                                    .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder(kanbanSelectionValid && displayBoard.columns.indices.contains(kanbanCursor.column) && displayBoard.columns[kanbanCursor.column].cards.indices.contains(kanbanCursor.row) && displayBoard.columns[kanbanCursor.column].cards[kanbanCursor.row].id == item.id ? Color.white : .clear, lineWidth: 2))
                                                    .onDrag { draggedBoardItem = (card.id, item.id, card.snapshot!.revision); return NSItemProvider(object: "Crow Kanban card" as NSString) }
                                                    .matchedGeometryEffect(id: visual.id, in: kanbanMotion)
                                                    .opacity(kanbanFlight?.key == visual.id ? 0 : 1)
                                                    .background(GeometryReader { frame in Color.clear.preference(key: KanbanCardFrames.self, value: [visual.id: frame.frame(in: .named("kanbanViewport"))]) })
                                                    .id(visual.id)
                                                }
                                            }.frame(maxWidth: .infinity, minHeight: max(100, geometry.size.height - 100), alignment: .top)
                                            .background(ColumnHorizontalScrollRouter())
                                            .onDrop(of: [UTType.text], isTargeted: nil) { _ in
                                                guard let drag = draggedBoardItem, drag.board == card.id else { return false }
                                                draggedBoardItem = nil
                                                return moveBoardItem(card: card, board: board, itemID: drag.item, destinationID: column.id, revision: drag.revision)
                                            }
                                        }.frame(maxHeight: .infinity)
                                        .onChange(of: cursorRequest) { _ in
                                            guard kanbanSelectionValid, displayBoard.columns.indices.contains(kanbanCursor.column), displayBoard.columns[kanbanCursor.column].id == column.id, column.cards.indices.contains(kanbanCursor.row), visualCards.indices.contains(columnIndex), visualCards[columnIndex].indices.contains(kanbanCursor.row) else { return }
                                            verticalProxy.scrollTo(visualCards[columnIndex][kanbanCursor.row].id, anchor: .center)
                                        }
                                        .onChange(of: moveScrollRequest) { _ in
                                            guard kanbanSelectionValid, kanbanCursor.column == columnIndex, visualCards.indices.contains(columnIndex), visualCards[columnIndex].indices.contains(kanbanCursor.row) else { return }
                                            let target = visualCards[columnIndex][kanbanCursor.row].id
                                            if let frame = kanbanCardFrames[target], let bounds = columnFrames[columnIndex], frame.midX >= bounds.minX, frame.midX <= bounds.maxX, frame.minY >= bounds.minY + 30, frame.maxY <= bounds.maxY - 12 { return }
                                            if reduceMotion { verticalProxy.scrollTo(target, anchor: .top) }
                                            else {
                                                let request = moveScrollRequest
                                                DispatchQueue.main.asyncAfter(deadline: .now() + 0.06) {
                                                    guard request == moveScrollRequest, kanbanCursor.column == columnIndex else { return }
                                                    withAnimation(.easeOut(duration: 0.24)) { verticalProxy.scrollTo(target, anchor: .top) }
                                                }
                                            }
                                        }
                                        }
                                    }.padding(12).frame(width: 264, height: max(100, geometry.size.height - 40), alignment: .top)
                                        .background(.white.opacity(0.05), in: RoundedRectangle(cornerRadius: 12))
                                        .onDrop(of: [UTType.text], isTargeted: nil) { _ in
                                            guard let drag = draggedBoardItem, drag.board == card.id else { return false }
                                            draggedBoardItem = nil
                                            return moveBoardItem(card: card, board: board, itemID: drag.item, destinationID: column.id, revision: drag.revision)
                                        }
                                        .background(GeometryReader { frame in Color.clear.preference(key: KanbanColumnFrames.self, value: [columnIndex: frame.frame(in: .named("kanbanViewport"))]) })
                                        .id(columnIndex)
                                }
                            }.frame(height: max(100, geometry.size.height - 40), alignment: .top)
                        }
                        .coordinateSpace(name: "kanbanViewport")
                        .onAppear { kanbanViewportWidth = geometry.size.width }
                        .onChange(of: geometry.size.width) { kanbanViewportWidth = $0 }
                        .onPreferenceChange(KanbanColumnFrames.self) { columnFrames = $0 }
                        .onPreferenceChange(KanbanCardFrames.self) { frames in
                            kanbanCache.latestFrames = frames
                            if kanbanFlight == nil, kanbanCardFrames != frames { kanbanCardFrames = frames }
                        }
                        .overlay(alignment: .topLeading) {
                            if let flight = kanbanFlight {
                                KanbanFlightLayer(flight: flight, onComplete: { if kanbanFlight?.token == flight.token { kanbanFlight = nil; kanbanCardFrames = kanbanCache.latestFrames } }) {
                                    VStack(alignment: .leading, spacing: 6) {
                                        HStack(alignment: .top) { Text(flight.item.checked ? "✓" : "○"); wikiLine(flight.item.text, source: card); Spacer(minLength: 0) }
                                        ForEach(Array(flight.item.details.enumerated()), id: \.offset) { _, line in wikiLine(line, source: card).font(.caption) }
                                    }
                                }.id(flight.token)
                            }
                        }
                    }
                    .onChange(of: moveScrollRequest) { request in
                        let destination = kanbanCursor.column
                        guard let frame = columnFrames[destination], (frame.minX < 0 || frame.maxX > geometry.size.width) else { return }
                        let anchor: UnitPoint = frame.minX < 0 ? .leading : .trailing
                        if reduceMotion { proxy.scrollTo(destination, anchor: anchor) }
                        else {
                            DispatchQueue.main.asyncAfter(deadline: .now() + 0.06) {
                                guard request == moveScrollRequest, kanbanCursor.column == destination else { return }
                                withAnimation(.easeOut(duration: 0.24)) { proxy.scrollTo(destination, anchor: anchor) }
                            }
                        }
                    }
                    .onChange(of: columnScrollRequest) { _ in
                        guard displayBoard.columns.indices.contains(visibleBoardColumn) else { return }
                        let target = visibleBoardColumn
                        if reduceMotion { proxy.scrollTo(target, anchor: .trailing) }
                        else {
                            DispatchQueue.main.asyncAfter(deadline: .now() + 0.06) {
                                withAnimation(.easeOut(duration: 0.24)) { proxy.scrollTo(target, anchor: .trailing) }
                            }
                        }
                    }
                    .onReceive(NotificationCenter.default.publisher(for: .crowKanbanKey)) { notification in
                        guard let key = notification.object as? String, !board.columns.isEmpty else { return }
                        if key == "moveUp" || key == "moveDown" {
                            let direction = key == "moveUp" ? -1 : 1
                            guard kanbanSelectionValid, displayBoard.columns.indices.contains(kanbanCursor.column), displayBoard.columns[kanbanCursor.column].cards.indices.contains(kanbanCursor.row), displayBoard.columns[kanbanCursor.column].cards.indices.contains(kanbanCursor.row + direction), let snapshot = card.snapshot else { return }
                            let item = displayBoard.columns[kanbanCursor.column].cards[kanbanCursor.row]
                            _ = moveBoardItem(card: card, board: board, itemID: item.id, destinationID: displayBoard.columns[kanbanCursor.column].id, revision: snapshot.revision, vertical: direction)
                            return
                        }
                        if key == "moveLeft" || key == "moveRight" {
                            let destination = kanbanCursor.column + (key == "moveLeft" ? -1 : 1)
                            guard kanbanSelectionValid, displayBoard.columns.indices.contains(kanbanCursor.column), displayBoard.columns.indices.contains(destination), displayBoard.columns[kanbanCursor.column].cards.indices.contains(kanbanCursor.row), let snapshot = card.snapshot else { return }
                            let item = displayBoard.columns[kanbanCursor.column].cards[kanbanCursor.row]
                            _ = moveBoardItem(card: card, board: board, itemID: item.id, destinationID: displayBoard.columns[destination].id, revision: snapshot.revision)
                            return
                        }
                        if key == "open" || key == "delete" {
                            guard kanbanSelectionValid, displayBoard.columns.indices.contains(kanbanCursor.column), displayBoard.columns[kanbanCursor.column].cards.indices.contains(kanbanCursor.row), let snapshot = card.snapshot else { return }
                            let item = displayBoard.columns[kanbanCursor.column].cards[kanbanCursor.row]
                            if key == "delete" {
                                if store.removeKanbanItem(boardID: card.id, itemID: item.id, expected: snapshot.revision) {
                                    kanbanCursor.select(column: kanbanCursor.column, row: max(0, min(kanbanCursor.row, displayBoard.columns[kanbanCursor.column].cards.count - 2)))
                                    activeBoardColumn = kanbanCursor.column
                                }
                            } else if let ref = WikiReference.parse(item.text).first {
                                switch store.resolveWiki(ref, source: card.url, candidates: store.wikiCandidates) {
                                case .found(let index):
                                    openLinkedURL(store.wikiCandidates[index], edit: true)
                                case .missing:
                                    do {
                                        let url = try store.createWikiTarget(reference: ref, sourceCardID: card.id)
                                        openLinkedURL(url, edit: true)
                                    } catch {
                                        store.error = (error as? LocalizedError)?.errorDescription ?? error.localizedDescription
                                    }
                                case .ambiguous:
                                    selectedBoardItem = item
                                }
                            } else { boardItemDraft = item.text; boardItemRevision = snapshot.revision; editBoardItem = item }
                            return
                        }
                        let dx = key == "left" ? -1 : key == "right" ? 1 : 0
                        let dy = key == "up" ? -1 : key == "down" ? 1 : 0
                        let counts = displayBoard.columns.map { $0.cards.count }
                        kanbanCursor.move(horizontal: dx, vertical: dy, counts: counts)
                        kanbanSelectionValid = counts.contains { $0 > 0 }
                        activeBoardColumn = kanbanCursor.column
                        visibleBoardColumn = kanbanCursor.column
                        if let frame = columnFrames[kanbanCursor.column], frame.minX < 0 || frame.maxX > geometry.size.width {
                            let anchor: UnitPoint = frame.minX < 0 ? .leading : .trailing
                            if reduceMotion { proxy.scrollTo(kanbanCursor.column, anchor: anchor) }
                            else { withAnimation(.easeOut(duration: 0.24)) { proxy.scrollTo(kanbanCursor.column, anchor: anchor) } }
                        }
                        cursorRequest += 1
                    }
                }
            }
            }
        }.padding(24).frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .sheet(item: $editBoardItem) { item in
            VStack(alignment: .leading, spacing: 16) {
                Text("Edit card").font(.title2)
                TextField("Card text", text: $boardItemDraft).focused($boardItemFocused)
                HStack {
                    Button("Cancel") { editBoardItem = nil }.keyboardShortcut(.cancelAction)
                    Spacer()
                    Button("Save") {
                        if let revision = boardItemRevision, store.editKanbanItem(boardID: card.id, itemID: item.id, text: boardItemDraft, expected: revision) { editBoardItem = nil }
                    }.keyboardShortcut(.defaultAction)
                }
            }.padding(24).frame(minWidth: 420).onAppear { boardItemFocused = true }
        }
        .sheet(item: $selectedBoardItem) { item in
            VStack(alignment: .leading, spacing: 16) {
                HStack { Text("Kanban card").font(.title2); Spacer(); Button("Close") { selectedBoardItem = nil }.keyboardShortcut(.escape, modifiers: []) }
                HStack(alignment: .top) { Text(item.checked ? "✓" : "○"); wikiLine(item.text, source: card) }
                ScrollView { VStack(alignment: .leading, spacing: 8) { ForEach(Array(item.details.enumerated()), id: \.offset) { _, line in wikiLine(line, source: card) } }.frame(maxWidth: .infinity, alignment: .leading) }
                Text("This card belongs to \(card.url.lastPathComponent).").font(.caption).foregroundColor(CrowTheme.Palette.secondary)
                Button("Edit board Markdown") { selectedBoardItem = nil; DispatchQueue.main.async { store.open(card); store.beginEdit() } }
            }.padding(24).frame(minWidth: 480, minHeight: 300)
        }
    }
    @discardableResult func moveBoardItem(card: Card, board: KanbanBoard, itemID: Int, destinationID: Int, revision: Data, vertical: Int = 0) -> Bool {
        guard let destination = board.columns.firstIndex(where: { $0.id == destinationID }),
              let source = board.columns.firstIndex(where: { $0.cards.contains(where: { $0.id == itemID }) }), (source != destination || vertical != 0), let sourceRow = board.columns[source].cards.firstIndex(where: { $0.id == itemID }) else { return false }
        let visual = kanbanCache.project(text: card.snapshot!.text, revision: revision).cards[source].first { $0.item.id == itemID }
        let sourceFrame = visual.flatMap { kanbanCardFrames[$0.id] }
        let destinationFrame = columnFrames[destination]
        let visibleFlight: KanbanFlight? = {
            guard !reduceMotion, let visual, let start = sourceFrame, let end = destinationFrame,
                  !start.isEmpty, !end.isEmpty, start.maxX > 0, start.minX < kanbanViewportWidth else { return nil }
            let followOffset = end.minX < 0 ? end.minX : max(0, end.maxX - kanbanViewportWidth)
            let neighborFrame = vertical == 0 ? nil : kanbanCardFrames[kanbanCache.project(text: card.snapshot!.text, revision: revision).cards[source][sourceRow + vertical].id]
            let targetY = neighborFrame.map { vertical > 0 ? $0.maxY - start.height / 2 : $0.minY + start.height / 2 } ?? (end.minY + 37 + start.height / 2)
            return KanbanFlight(key: visual.id, item: visual.item, frame: start, target: CGPoint(x: end.minX - followOffset + 12 + start.width / 2, y: targetY))
        }()
        if let flight = visibleFlight { kanbanFlight = flight }
        var moved = false
        if reduceMotion { moved = store.moveKanbanItem(boardID: card.id, itemID: itemID, destinationID: destinationID, expected: revision, vertical: vertical) }
        else { withAnimation(.easeOut(duration: 0.28)) { moved = store.moveKanbanItem(boardID: card.id, itemID: itemID, destinationID: destinationID, expected: revision, vertical: vertical) } }
        guard moved else { kanbanFlight = nil; return false }
        kanbanCursor.select(column: destination, row: vertical == 0 ? 0 : sourceRow + vertical)
        activeBoardColumn = destination
        visibleBoardColumn = destination; moveScrollRequest += 1
        return true
    }
    func displayMarkdownLine(_ line: String) -> String {
        var value = line
        if value.hasPrefix("#") { value = String(value.drop(while: { $0 == "#" })).trimmingCharacters(in: .whitespaces) }
        if value.hasPrefix("- [ ] ") { value = "○ " + value.dropFirst(6) }
        else if value.lowercased().hasPrefix("- [x] ") { value = "✓ " + value.dropFirst(6) }
        if let range = value.range(of: #"\s+\^[A-Za-z0-9-]+$"#, options: .regularExpression) { value.removeSubrange(range) }
        return value
    }
    func openLinkedURL(_ url: URL, edit: Bool = false) {
        store.ensureVaultNote(url)
        func present(_ target: Card) {
            if !edit, store.presentsLinkedCardAsBoard(target) {
                if rootBoard != target.id { selectedBoardItem = nil; _ = navigateToBoard(target.id) }
            } else {
                selectedBoardItem = nil
                store.open(target)
                if edit { store.beginEdit() }
            }
        }
        if let target = store.cards.first(where: { $0.url.resolvingSymlinksInPath().standardizedFileURL == url.resolvingSymlinksInPath().standardizedFileURL }) ?? store.linkedCards[url] {
            present(target)
            return
        }
        Task { @MainActor in
            for _ in 0..<100 {
                try? await Task.sleep(nanoseconds: 50_000_000)
                if let target = store.linkedCards[url] {
                    if target.snapshot != nil { present(target) }
                    else { store.error = target.error ?? "Unable to read linked note." }
                    return
                }
            }
            store.error = "The linked note could not be loaded."
        }
    }

    @ViewBuilder func wikiLine(_ line: String, source: Card) -> some View {
        let refs = WikiReference.parse(line)
        if refs.isEmpty {
            Text(displayMarkdownLine(line)).foregroundColor(CrowTheme.Palette.paper).textSelection(.enabled)
        } else {
            VStack(alignment: .leading, spacing: 6) {
                let remaining = line.replacingOccurrences(of: #"!?\[\[[^\]\n]+\]\]"#, with: "", options: .regularExpression).trimmingCharacters(in: .whitespaces)
                if !remaining.isEmpty { Text(remaining).foregroundColor(CrowTheme.Palette.secondary) }
                ForEach(Array(refs.enumerated()), id: \.offset) { _, ref in
                    let candidates = store.wikiCandidates
                    switch store.resolveWiki(ref, source: source.url, candidates: candidates) {
                    case .found(let index):
                        let url = candidates[index]
                        if let target = store.cards.first(where: { $0.url.resolvingSymlinksInPath().standardizedFileURL == url }) ?? store.linkedCards[url] {
                        if ref.embedded {
                            if let snapshot = target.snapshot, let excerpt = WikiResolver.excerpt(ref.fragment, markdown: snapshot.text) {
                                VStack(alignment: .leading, spacing: 5) {
                                    ForEach(Array(excerpt.components(separatedBy: .newlines).enumerated()), id: \.offset) { _, line in
                                        let trimmed = line.trimmingCharacters(in: .whitespaces)
                                        if !trimmed.isEmpty {
                                            Text(displayMarkdownLine(trimmed)).font(trimmed.hasPrefix("#") ? .headline : .caption)
                                        }
                                    }
                                }.textSelection(.enabled).padding(8).frame(maxWidth: .infinity, alignment: .leading).background(.white.opacity(0.08), in: RoundedRectangle(cornerRadius: 6))
                            } else { Text("Embedded content unavailable: \(ref.label)").foregroundColor(CrowTheme.Palette.secondary) }
                        }
                        if !ref.embedded { Button(ref.label.isEmpty ? target.url.lastPathComponent : ref.label) {
                            if store.presentsLinkedCardAsBoard(target) {
                                if rootBoard != target.id { selectedBoardItem = nil; _ = navigateToBoard(target.id) }
                            } else { selectedBoardItem = nil; store.open(target) }
                        }.buttonStyle(.link).help("Open \(target.url.lastPathComponent)") }
                        } else {
                            Text("Loading \(ref.label)…").foregroundColor(CrowTheme.Palette.secondary).task(id: url) { store.ensureVaultNote(url) }
                        }
                    case .missing:
                        if store.canCreateWikiTarget(sourceCardID: source.id) {
                            HStack {
                                Text("\(ref.label) — missing").foregroundColor(CrowTheme.Palette.secondary)
                                Button("Create and open") {
                                    do {
                                        let url = try store.createWikiTarget(reference: ref, sourceCardID: source.id)
                                        openLinkedURL(url)
                                    } catch {
                                        store.error = (error as? LocalizedError)?.errorDescription ?? error.localizedDescription
                                    }
                                }
                            }
                        } else if store.vaultIndexing { Text("Searching vault…").foregroundColor(CrowTheme.Palette.secondary) }
                        else if let error = store.vaultError { HStack { Text("Vault unavailable: \(error)"); Button("Choose vault…") { store.chooseVault() } } }
                        else if store.workspace.vaults.isEmpty { HStack { Text("Choose your Obsidian vault to resolve \(ref.label)"); Button("Choose vault…") { store.chooseVault() } } }
                        else { Text("\(ref.label) — file not found in vault").foregroundColor(CrowTheme.Palette.secondary) }
                    case .ambiguous: Text("\(ref.label) — ambiguous link; use a path").foregroundColor(CrowTheme.Palette.secondary)
                    }
                }
            }
        }
    }
    func detail(_ card: Card) -> some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack { Text(card.projection?.title ?? card.url.lastPathComponent).font(CrowTheme.TypeScale.focusedTitle); Spacer(); Button("Close") { store.close() }.keyboardShortcut(.escape, modifiers: []) }
            Text("\(card.projection?.source.capitalized ?? "Markdown") · \(card.projection?.project ?? "No project") · \(card.url.path)").font(.caption).foregroundColor(CrowTheme.Palette.focusSecondary).textSelection(.enabled)
            if let reason = store.lockProviderError { Text("Development lock provider unavailable: \(reason). Editing and saving are blocked.").foregroundColor(CrowTheme.Palette.focusInk) }
            if let lock = store.lock(for: card) { Text("Locked by \(lock.owner) · \(lock.updated) · \(card.url.path) (development fixture)").foregroundColor(CrowTheme.Palette.focusInk) }
            if let p = card.projection, !p.tags.isEmpty { Text(p.tags.map { "#" + $0 }.joined(separator: "  ")).foregroundColor(CrowTheme.Palette.focusSecondary) }
            if store.editing {
                HStack { Text("Editing Markdown"); if store.dirty { Text("• Unsaved") }; Spacer(); Button("Save changes") { store.save() }.disabled(store.conflict != nil || store.lock(for: card) != nil || store.lockProviderError != nil) }
                if let conflict = store.conflict {
                    VStack(alignment: .leading) {
                        Text("Changed externally — your draft is preserved.").fontWeight(.semibold)
                        HStack { Button("Compare versions") { comparedSnapshot = conflict; showingComparison = true }; Button("Reload disk version…") { store.reloadDiskVersion() }; Button("Keep editing draft") { showingComparison = false } }
                    }.padding(10).background(CrowTheme.Palette.amber.opacity(0.35), in: RoundedRectangle(cornerRadius: 8))
                    .sheet(isPresented: $showingComparison) { if let compared = comparedSnapshot { VStack { HStack { comparison("Your draft", store.draft); comparison("Disk version", compared.text) }; HStack { Button("Close") { showingComparison = false }; Spacer(); Button("I reconciled the draft…") { showingComparison = false; store.acceptComparedRevision(compared) } } }.padding().frame(minWidth: 700, minHeight: 400) } }
                }
                TextEditor(text: $store.draft).font(.system(.body, design: .monospaced)).focused($editorFocused).onAppear { DispatchQueue.main.async { editorFocused = true } }
            }
            else {
                ScrollView {
                    if let snapshot = card.snapshot, !snapshot.text.isEmpty {
                        Text(snapshot.text).font(.system(.body, design: .monospaced)).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading)
                    } else { Text(card.error ?? "This file is empty.").frame(maxWidth: .infinity, alignment: .leading) }
                }
                HStack {
                    if card.snapshot == nil { Button("Locate…") { store.locate(card.id) }; Button("Retry") { store.refresh() }; if card.error == FileError.largeFile.localizedDescription { Button("Load large file…") { store.approveLargeFile(card.id) } }; Button("Remove from board") { store.focused = nil; store.remove(card.id) } }
                    else { Button("Open as Kanban board") { if store.close() { _ = navigateToBoard(card.id) } }; if store.workspace.files.contains(where: { $0.id == card.id }) { Button(store.workspace.defaultBoardID == card.id ? "Clear default board" : "Set as default board") { if store.workspace.defaultBoardID == card.id { store.workspace.defaultBoardID = nil; store.persist() } else if store.close() { store.workspace.defaultBoardID = card.id; store.connectContainingVault(for: card.url); store.persist(); store.restoreVault(); _ = navigateToBoard(card.id) } } }; Button("Edit Markdown") { store.beginEdit() }.disabled(store.lock(for: card) != nil || store.lockProviderError != nil); Button("Reveal in Finder") { NSWorkspace.shared.activateFileViewerSelecting([card.url]) }; Button("Open in default editor") { NSWorkspace.shared.open(card.url) }.disabled(store.lock(for: card) != nil || store.lockProviderError != nil); if store.workspace.t3Restore(cardID: card.id) != nil { Button("Restore joined prompts") { store.t3RestoreJoinAlbum(cardID: card.id) } }; if let url = card.projection?.sourceURL { Link("Open source", destination: url) } }
                }
            }
        }.padding(24).frame(maxWidth: 760, maxHeight: 650).foregroundColor(CrowTheme.Palette.focusInk).background(CrowTheme.Palette.focusSurface, in: RoundedRectangle(cornerRadius: CrowTheme.Radius.focusedCard)).shadow(radius: 30).padding(32).environment(\.colorScheme, .light).accessibilityElement(children: .contain)
    }
    @State private var showingComparison = false
    @State private var comparedSnapshot: FileSnapshot?
    func comparison(_ title: String, _ text: String) -> some View {
        VStack(alignment: .leading) { Text(title).font(.headline); ScrollView { Text(text).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading) } }.frame(maxWidth: .infinity, maxHeight: .infinity)
    }
    func sourceSymbol(_ source: String?) -> String {
        switch source?.lowercased() { case "slack": return "number"; case "email": return "envelope"; case "web": return "globe"; default: return "doc.text" }
    }
}

/// Forward horizontal gestures that land on a vertical column to its outer board.
struct ColumnHorizontalScrollRouter: NSViewRepresentable {
    func makeNSView(context: Context) -> Probe { Probe() }
    func updateNSView(_ view: Probe, context: Context) { DispatchQueue.main.async { view.install() } }
    static func dismantleNSView(_ view: Probe, coordinator: ()) { view.uninstall() }
    final class Probe: NSView {
        private var monitor: Any?
        override func viewDidMoveToWindow() { super.viewDidMoveToWindow(); if window == nil { uninstall() } else { install() } }
        func uninstall() { if let monitor { NSEvent.removeMonitor(monitor); self.monitor = nil } }
        func install() {
            guard monitor == nil, window != nil else { return }
            monitor = NSEvent.addLocalMonitorForEvents(matching: .scrollWheel) { [weak self] event in
                guard let self, let column = self.enclosingScrollView, event.window === column.window,
                      abs(event.scrollingDeltaX) > abs(event.scrollingDeltaY), event.scrollingDeltaX != 0,
                      column.bounds.contains(column.convert(event.locationInWindow, from: nil)) else { return event }
                var ancestor = column.superview
                while let view = ancestor, !(view is NSScrollView) { ancestor = view.superview }
                guard let board = ancestor as? NSScrollView, let document = board.documentView,
                      board.contentView.bounds.width < document.bounds.width,
                      board.bounds.contains(board.convert(event.locationInWindow, from: nil)) else { return event }
                let clip = board.contentView
                let maxX = max(0, document.bounds.width - clip.bounds.width)
                let x = min(max(clip.bounds.origin.x - event.scrollingDeltaX, 0), maxX)
                clip.scroll(to: NSPoint(x: x, y: clip.bounds.origin.y))
                board.reflectScrolledClipView(clip)
                return nil
            }
        }
    }
}

struct LeaderClickMonitor: NSViewRepresentable {
    func makeNSView(context: Context) -> NSView {
        let view = NSView()
        context.coordinator.monitor = NSEvent.addLocalMonitorForEvents(matching: [.leftMouseDown, .rightMouseDown, .otherMouseDown]) { [weak view] event in
            guard let view, let window = view.window, event.window === window else { return event }
            if !view.bounds.contains(view.convert(event.locationInWindow, from: nil)) {
                NotificationCenter.default.post(name: .crowLeader, object: "outside")
            }
            return event
        }
        return view
    }
    func updateNSView(_ nsView: NSView, context: Context) {}
    func makeCoordinator() -> Coordinator { Coordinator() }
    static func dismantleNSView(_ nsView: NSView, coordinator: Coordinator) { if let monitor = coordinator.monitor { NSEvent.removeMonitor(monitor) } }
    final class Coordinator { var monitor: Any? }
}

struct LeaderRow: Identifiable {
    let id: String
    let key: String
    let label: String
    let detail: String?
    let disabledReason: String?
    let isBranch: Bool
}

struct LeaderUIState {
    static let appNodes: [LeaderNode] = [
        .action("t", "T3 Code", "apps.t3"),
        .action("o", "Obsidian", "apps.obsidian"),
        .action("e", "Open in default editor", "apps.editor")
    ]
    static let registry = try! LeaderRegistry(nodes: [
        .group("n", "New", [
            .action("t", "New text card", "new.text"),
            .action("m", "New Markdown card…", "new.markdown")
        ]),
        .action("e", "Edit selected card…", "card.edit"),
        .action("r", "Reveal source in Finder", "card.reveal"),
        .group("m", "Move", []),
        .group("a", "Apps", appNodes),
        .group("j", "Join", [
            .group("p", "Prompts", []),
            .action("f", "Join files…", "join.files")
        ]),
        .action("A", "Open agent session", "agent.open"),
        .action("k", "Open as Kanban board", "openBoard"),
        .action("u", "Rerun automation…", "automation.rerun"),
        .action("c", "Mark T3 Code complete", "t3.complete")
    ])
    enum Origin {
        case workspace(UUID?, Workflow, Data?)
        case board(UUID, Int?, Data)
    }
    enum Level: Equatable { case root, new, move, apps, t3modes, payloads, links, projects, boards, join, prompts, automations }
    let origin: Origin
    var destinations: LeaderDestinations
    var level: Level = .root
    var highlight = 0
    var choices: [LeaderChoice] = []
    var modeChoices: [LeaderChoice] = []
    var payloadChoices: [LeaderChoice] = []
    var selectedLink: LeaderChoice?
    var handoffMode: T3HandoffMode?
    var payloadKind: T3PayloadKind?
    var projectMenu: LeaderDestinations?
    var projects: [T3Project] = []
    var boardTargets: [CrowStore.LeaderBoardTarget] = []
    var boardMenu: LeaderDestinations?
    var prompts: [PromptTemplate] = []
    var promptMenu: PromptMenu?
    var automationChoices: [AutomationRerunChoice] = []
    var hasObsidian = false
    var hasActiveManualT3 = false
    var detachedManualT3Count = 0
    var editDisabledReason: String?
    var revealDisabledReason: String?
    var agentDisabledReason: String?
    var agentFocusedTask = false

    var cardID: UUID? {
        switch origin {
        case .workspace(let id, _, _): return id
        case .board(let id, _, _): return id
        }
    }
    var itemID: Int? {
        if case .board(_, let item, _) = origin { return item }
        return nil
    }
    var hasCardFocus: Bool {
        switch origin {
        case .workspace(let id, _, _): return id != nil
        case .board(_, let item, _): return item != nil
        }
    }
    var revision: Data? {
        switch origin {
        case .workspace(_, _, let revision): return revision
        case .board(_, _, let revision): return revision
        }
    }
    var breadcrumb: String {
        switch level {
        case .root: return "Commands"
        case .new: return "Space › New"
        case .move: return "Space › Move"
        case .apps: return "Space › Apps"
        case .t3modes: return "Space › T3 Code"
        case .payloads: return "Space › T3 Code › \(handoffMode?.label ?? "Payload")"
        case .links: return "Space › T3 Code › Link"
        case .projects: return "Space › T3 Code › \(handoffMode?.label ?? "Project") › Project"
        case .boards: return "Space › Kanban boards"
        case .join: return "Space › Join"
        case .prompts: return "Space › Join › Prompts"
        case .automations: return "Space › Automations"
        }
    }
    var scrollHeight: CGFloat { min(CGFloat(max(1, rows.count)) * 54, 320) }
    var rows: [LeaderRow] {
        switch level {
        case .root:
            return Self.registry.nodes.compactMap { node in
                if !hasCardFocus, node.key != "n" { return nil }
                if node.key == "k", boardTargets.isEmpty { return nil }
                if node.key == "c", !hasActiveManualT3, detachedManualT3Count == 0 { return nil }
                let disabledReason: String?
                switch node.key {
                case "e": disabledReason = editDisabledReason
                case "r": disabledReason = revealDisabledReason
                case "A": disabledReason = agentDisabledReason
                default: disabledReason = nil
                }
                let label = node.key == "A" && agentFocusedTask ? "Open agent session for card" : node.label
                let detail: String?
                switch node.key {
                case "A" where agentFocusedTask: detail = "Edits this card's text"
                case "c" where !hasActiveManualT3 && detachedManualT3Count > 0:
                    detail = detachedManualT3Count == 1
                        ? "1 run is no longer attached to a task"
                        : "\(detachedManualT3Count) runs are no longer attached to tasks"
                default: detail = nil
                }
                return LeaderRow(id: "root-\(node.key)", key: node.key, label: label, detail: detail, disabledReason: disabledReason, isBranch: node.children != nil)
            }
        case .new:
            return [
                LeaderRow(id: "new-text", key: "t", label: "New text card", detail: "Start typing immediately", disabledReason: nil, isBranch: false),
                LeaderRow(id: "new-markdown", key: "m", label: "New Markdown card…", detail: "Create and reference a note", disabledReason: nil, isBranch: false)
            ]
        case .join:
            return [
                LeaderRow(id: "join-prompts", key: "p", label: "Prompts", detail: "Write a spec or a custom prompt", disabledReason: nil, isBranch: true),
                LeaderRow(id: "join-file", key: "f", label: "Join file…", detail: "Read-only reference", disabledReason: nil, isBranch: false)
            ]
        case .automations:
            return automationChoices.enumerated().prefix(9).map { index, choice in
                LeaderRow(id: "automation-\(choice.id)", key: "\(index + 1)", label: choice.ruleName, detail: choice.columnName, disabledReason: choice.disabledReason, isBranch: false)
            }
        case .prompts:
            guard let menu = promptMenu else { return [] }
            var rows = menu.visible.map { prompt in
                LeaderRow(id: "prompt-\(prompt.id)", key: prompt.key == "s" ? "s" : numericKey(prompt, in: menu), label: prompt.name, detail: prompt.key == "s" ? "Built-in prompt" : "Custom prompt", disabledReason: nil, isBranch: false)
            }
            if menu.hasMorePages {
                rows.append(LeaderRow(id: "prompt-more", key: "0", label: "More prompts", detail: nil, disabledReason: nil, isBranch: true))
            }
            return rows
        case .apps:
            return Self.appNodes.filter { node in
                switch node.key {
                case "o": return hasObsidian
                default: return true
                }
            }.map { node in
                LeaderRow(id: "apps-\(node.key)", key: node.key, label: node.label, detail: nil, disabledReason: nil, isBranch: node.key == "t")
            }
        case .t3modes:
            return modeChoices.map { choice in
                LeaderRow(id: "t3mode-\(choice.id)", key: choice.key, label: choice.label, detail: choice.detail, disabledReason: choice.unavailableReason, isBranch: false)
            }
        case .move:
            var rows = destinations.visible.map { index in
                LeaderRow(
                    id: "move-\(index)",
                    key: destinations.pageShortcut(index),
                    label: "\(destinations.originalNumber(index))  \(destinations.titles[index])",
                    detail: "press \(destinations.titles[index].prefix(1).lowercased())",
                    disabledReason: nil,
                    isBranch: false
                )
            }
            if destinations.hasMorePages {
                rows.append(LeaderRow(id: "move-more", key: "0", label: "More columns", detail: nil, disabledReason: nil, isBranch: true))
            }
            return rows
        case .payloads:
            return payloadChoices.filter(\.isAvailable).map { choice in
                LeaderRow(id: "\(choice.id)-\(choice.key)", key: choice.key, label: choice.label, detail: choice.detail, disabledReason: nil, isBranch: choice.id == "link")
            }
        case .links:
            return choices.map { choice in
                LeaderRow(id: "\(choice.id)-\(choice.key)", key: choice.key, label: choice.label, detail: choice.detail, disabledReason: nil, isBranch: false)
            }
        case .projects:
            guard let menu = projectMenu else { return [] }
            let projectChoices = LeaderPayload.projectChoices(projects, mode: handoffMode)
            var rows = menu.visible.map { index in
                let choice = projectChoices[index]
                return LeaderRow(id: "project-\(choice.id)", key: menu.pageShortcut(index), label: "\(menu.originalNumber(index))  \(choice.label)", detail: choice.detail, disabledReason: nil, isBranch: false)
            }
            if menu.hasMorePages {
                rows.append(LeaderRow(id: "project-more", key: "0", label: "More projects", detail: nil, disabledReason: nil, isBranch: true))
            }
            return rows
        case .boards:
            guard let menu = boardMenu else { return [] }
            var rows = menu.visible.map { index in
                let target = boardTargets[index]
                return LeaderRow(id: "board-\(target.cardID)", key: menu.pageShortcut(index), label: "\(menu.originalNumber(index))  \(target.title)", detail: "Kanban board", disabledReason: nil, isBranch: false)
            }
            if menu.hasMorePages {
                rows.append(LeaderRow(id: "board-more", key: "0", label: "More boards", detail: nil, disabledReason: nil, isBranch: true))
            }
            return rows
        }
    }

    private func numericKey(_ prompt: PromptTemplate, in menu: PromptMenu) -> String {
        let custom = menu.visible.filter { $0.key != "s" }
        guard let index = custom.firstIndex(where: { $0.id == prompt.id }) else { return prompt.key }
        return String(index + 1)
    }
}

struct NewCardComposer: View {
    let kind: NewCardKind
    let destination: String
    @Binding var text: String
    @Binding var title: String
    let error: String?
    let notePreview: String?
    let onCancel: () -> Void
    let onCreate: () -> Void
    @FocusState private var fieldFocused: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text(kind == .text ? "New text card" : "New Markdown card")
                .font(.title2)
            Text("Column: \(destination.isEmpty ? "Current column" : destination)")
                .font(.caption).fontWeight(.semibold)
                .foregroundColor(CrowTheme.Palette.paper)
                .padding(.horizontal, 8).padding(.vertical, 4)
                .background(.white.opacity(0.12), in: RoundedRectangle(cornerRadius: 6))
                .fixedSize(horizontal: false, vertical: true)
            if kind == .text {
                TextEditor(text: $text)
                    .font(.body)
                    .frame(minHeight: 132)
                    .focused($fieldFocused)
                    .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(.white.opacity(0.18)))
            } else {
                TextField("Note title", text: $title)
                    .textFieldStyle(.roundedBorder)
                    .focused($fieldFocused)
                    .onSubmit(onCreate)
                if let notePreview {
                    Text(notePreview).font(.caption).foregroundColor(CrowTheme.Palette.secondary)
                }
            }
            if let error {
                Text(error).font(.caption).foregroundColor(CrowTheme.Palette.amber).fixedSize(horizontal: false, vertical: true)
            }
            Text(kind == .text ? "Return creates · Shift-Return adds a line · Esc cancels" : "Return creates · Esc cancels")
                .font(.caption2).foregroundColor(CrowTheme.Palette.secondary)
            HStack {
                Button("Cancel", action: onCancel).keyboardShortcut(.cancelAction)
                Spacer()
                Button("Create Card", action: onCreate)
                    .keyboardShortcut(.defaultAction)
                    .disabled(kind == .text ? text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty : title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
        }
        .padding(24)
        .frame(minWidth: 480)
        .background(ComposerKeyboard(onCommit: onCreate, onCancel: onCancel))
        .onAppear {
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.05) { fieldFocused = true }
        }
    }
}

/// Routes Return and Escape while the composer is open, leaving Shift-Return
/// to insert a newline in the multi-line text editor.
struct ComposerKeyboard: NSViewRepresentable {
    let onCommit: () -> Void
    let onCancel: () -> Void
    func makeNSView(context: Context) -> NSView {
        let view = NSView()
        view.setFrameSize(.zero)
        let coordinator = context.coordinator
        coordinator.monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak coordinator] event in
            guard coordinator != nil else { return event }
            if let editor = NSApp.keyWindow?.firstResponder as? NSTextView, editor.hasMarkedText() { return event }
            guard event.modifierFlags.intersection([.command, .control, .option]).isEmpty else { return event }
            if event.keyCode == 53 {
                onCancel()
                return nil
            }
            guard event.keyCode == 36 || event.keyCode == 76 else { return event }
            if let editor = NSApp.keyWindow?.firstResponder as? NSTextView, !editor.isFieldEditor {
                if event.modifierFlags.contains(.shift) { return event }
                onCommit()
                return nil
            }
            return event
        }
        return view
    }
    func updateNSView(_ nsView: NSView, context: Context) {}
    func makeCoordinator() -> Coordinator { Coordinator() }
    static func dismantleNSView(_ nsView: NSView, coordinator: Coordinator) {
        if let monitor = coordinator.monitor { NSEvent.removeMonitor(monitor) }
    }
    final class Coordinator { var monitor: Any? }
}

@MainActor final class BoardFocusView: NSView {
    static weak var latest: BoardFocusView?
    override var acceptsFirstResponder: Bool { true }
    override func becomeFirstResponder() -> Bool { true }
}

struct BoardKeyboard: NSViewRepresentable {
    let store: CrowStore
    let rootBoardOpen: Bool
    let paletteOpen: Bool
    let agentOpen: Bool
    @Binding var leaderOpen: Bool
    func makeNSView(context: Context) -> NSView {
        let view = BoardFocusView(); let coordinator = context.coordinator
        BoardFocusView.latest = view
        coordinator.isLeaderOpen = { leaderOpen }
        coordinator.begin = NotificationCenter.default.addObserver(forName: NSMenu.didBeginTrackingNotification, object: nil, queue: .main) { [weak coordinator] _ in MainActor.assumeIsolated { coordinator?.menuDepth += 1 } }
        coordinator.end = NotificationCenter.default.addObserver(forName: NSMenu.didEndTrackingNotification, object: nil, queue: .main) { [weak coordinator] _ in MainActor.assumeIsolated { if let coordinator { coordinator.menuDepth = max(0, coordinator.menuDepth - 1) } } }
        coordinator.monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak coordinator] event in
            guard coordinator?.menuDepth == 0 else { return event }
            guard let window = NSApplication.shared.keyWindow, !(window is NSPanel),
                  window.attachedSheet == nil, window.sheetParent == nil,
                  event.window == nil || event.window === window else { return event }
            let shortcutFlags = event.modifierFlags
            if PaletteShortcut.matches(keyCode: event.keyCode,
                                       characters: event.charactersIgnoringModifiers,
                                       hasCommand: shortcutFlags.contains(.command),
                                       hasShift: shortcutFlags.contains(.shift),
                                       hasOption: shortcutFlags.contains(.option),
                                       hasControl: shortcutFlags.contains(.control)) {
                NotificationCenter.default.post(name: .crowPalette, object: nil); return nil
            }
            if coordinator?.paletteOpen == true { return event }
            if coordinator?.agentOpen == true {
                if event.keyCode == 53,
                   event.modifierFlags.intersection([.command, .control, .option]).isEmpty {
                    let responder = NSApp.keyWindow?.firstResponder
                    let kind: AgentPanelResponder
                    if responder is CrowAgentTerminalView { kind = .terminal }
                    else if responder is NSTextView || responder is NSTextField { kind = .textInput }
                    else { kind = .background }
                    if AgentPanelEscape.action(for: kind) == .dismiss {
                        NotificationCenter.default.post(name: .crowAgentClose, object: nil)
                        return nil
                    }
                }
                return event
            }
            if coordinator?.isLeaderOpen() != true, store.focused == nil,
               event.modifierFlags.intersection(.deviceIndependentFlagsMask) == .command,
               event.charactersIgnoringModifiers?.lowercased() == "n" {
                NotificationCenter.default.post(name: .crowNewCard, object: nil)
                return nil
            }
            if event.modifierFlags.contains(.command), event.charactersIgnoringModifiers?.lowercased() == "w", store.dirty {
                if store.close() { window.standardWindowButton(.closeButton)?.isEnabled = true; window.performClose(nil) }
                return nil
            }
            let textResponder = NSApp.keyWindow?.firstResponder is NSTextView || NSApp.keyWindow?.firstResponder is NSTextField
            let keys = event.modifierFlags.intersection([.command, .control, .option, .shift])
            let letter = event.charactersIgnoringModifiers?.lowercased()
            if !textResponder, store.focused == nil, coordinator?.rootBoardOpen == false,
               keys == .shift, letter == "a", !event.isARepeat {
                NotificationCenter.default.post(name: .crowLeader, object: "start-A")
                return nil
            }
            if coordinator?.isLeaderOpen() == true {
                if textResponder { NotificationCenter.default.post(name: .crowLeader, object: "escape"); return event }
                if !keys.intersection([.command, .control, .option]).isEmpty {
                    // Dismiss the menu, then let the chord continue through normal
                    // macOS and Crow routing below instead of consuming it here.
                    NotificationCenter.default.post(name: .crowLeader, object: "escape")
                } else {
                    if event.isARepeat { return nil }
                    let key: String
                    switch event.keyCode { case 53: key = "escape"; case 51, 117: key = "back"; case 49: key = "space"; case 126: key = "up"; case 125: key = "down"; case 36, 76: key = "return"; default: key = event.characters ?? "" }
                    NotificationCenter.default.post(name: .crowLeader, object: key); return nil
                }
            }
            if !textResponder, keys.isEmpty, event.keyCode == 49, !event.isARepeat, store.focused == nil {
                NotificationCenter.default.post(name: .crowLeader, object: "start"); return nil
            }
            let boardMove = keys == .command && (["h", "j", "k", "l"].contains(letter ?? "") || [123, 124, 125, 126].contains(Int(event.keyCode)))
            if textResponder && !(store.focused == nil && store.search.isEmpty && boardMove) { return event }
            if store.focused != nil, !store.editing, event.charactersIgnoringModifiers?.lowercased() == "e", event.modifierFlags.intersection(.deviceIndependentFlagsMask).isEmpty { store.beginEdit(); return nil }
            if store.focused == nil, coordinator?.rootBoardOpen == true {
                let modifiers = event.modifierFlags.intersection([.command, .control, .option, .shift])
                if modifiers == .command {
                    if event.keyCode == 51 { NotificationCenter.default.post(name: .crowKanbanKey, object: "delete"); return nil }
                    if let direction = BoardKeyRouter.direction(keyCode: event.keyCode, characters: event.charactersIgnoringModifiers) {
                        NotificationCenter.default.post(name: .crowKanbanKey, object: "move\(direction.capitalized)"); return nil
                    }
                    return event
                }
                guard modifiers.isEmpty else { return event }
                if let direction = BoardKeyRouter.direction(keyCode: event.keyCode, characters: event.charactersIgnoringModifiers) {
                    NotificationCenter.default.post(name: .crowKanbanKey, object: direction); return nil
                }
                if event.keyCode == 36 { NotificationCenter.default.post(name: .crowKanbanKey, object: "open"); return nil }
                return event
            }
            guard store.focused == nil else { return event }
            let modifiers = event.modifierFlags.intersection([.command, .control, .option, .shift])
            if modifiers == .command {
                if let direction = BoardKeyRouter.direction(keyCode: event.keyCode, characters: event.charactersIgnoringModifiers) {
                    NotificationCenter.default.post(name: .crowWorkspaceMove, object: "move\(direction.capitalized)"); return nil
                }
                return event
            }
            if !modifiers.isEmpty { return event }
            if event.charactersIgnoringModifiers == "/" { NotificationCenter.default.post(name: .crowSearch, object: nil); return nil }
            if let direction = BoardKeyRouter.direction(keyCode: event.keyCode, characters: event.charactersIgnoringModifiers) {
                switch direction {
                case "left": store.navigate(horizontal: -1, vertical: 0)
                case "right": store.navigate(horizontal: 1, vertical: 0)
                case "down": store.navigate(horizontal: 0, vertical: 1)
                default: store.navigate(horizontal: 0, vertical: -1)
                }
                return nil
            }
            switch event.keyCode {
            case 36: if let card = store.cards.first(where: { $0.id == store.selected }) { store.open(card) }
            case 14: if let card = store.cards.first(where: { $0.id == store.selected }) { store.open(card); store.beginEdit() }
            default: return event
            }
            return nil
        }; return view
    }
    func updateNSView(_ nsView: NSView, context: Context) {
        context.coordinator.rootBoardOpen = rootBoardOpen
        context.coordinator.paletteOpen = paletteOpen
        context.coordinator.agentOpen = agentOpen
        context.coordinator.isLeaderOpen = { leaderOpen }
    }
    func makeCoordinator() -> Coordinator { Coordinator() }
    static func dismantleNSView(_ nsView: NSView, coordinator: Coordinator) {
        if let monitor = coordinator.monitor { NSEvent.removeMonitor(monitor) }
        if let begin = coordinator.begin { NotificationCenter.default.removeObserver(begin) }
        if let end = coordinator.end { NotificationCenter.default.removeObserver(end) }
    }
    @MainActor final class Coordinator { var rootBoardOpen = false; var paletteOpen = false; var agentOpen = false; var isLeaderOpen: () -> Bool = { false }; var monitor: Any?; var begin: NSObjectProtocol?; var end: NSObjectProtocol?; var menuDepth = 0 }
}

extension Notification.Name {
    static let crowWorkspaceMove = Notification.Name("CrowWorkspaceMove")
    static let crowKanbanKey = Notification.Name("CrowKanbanKey")
    static let crowSearch = Notification.Name("CrowSearch")
    static let crowPalette = Notification.Name("CrowPalette")
    static let crowNewCard = Notification.Name("CrowNewCard")
    static let crowDismissLeaderKey = Notification.Name("CrowDismissLeaderKey")
    static let crowMoveRight = Notification.Name("CrowMoveRight")
    static let crowLeader = Notification.Name("CrowLeader")
    static let crowAgentClose = Notification.Name("CrowAgentClose")
}

private enum PaletteScope { case all, boards, columns }

/// Owns arrow, Return and Escape while the palette is open without taking text
/// focus away from the query field.
struct PaletteKeyboard: NSViewRepresentable {
    let onMove: (Int) -> Void
    let onActivate: () -> Void
    let onCancel: () -> Void
    func makeNSView(context: Context) -> NSView {
        let view = NSView()
        view.setFrameSize(.zero)
        let coordinator = context.coordinator
        coordinator.monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak coordinator] event in
            guard coordinator != nil else { return event }
            if let editor = NSApp.keyWindow?.firstResponder as? NSTextView, editor.hasMarkedText() { return event }
            guard event.modifierFlags.intersection([.command, .control, .option, .shift]).isEmpty else { return event }
            switch event.keyCode {
            case 125: onMove(1); return nil
            case 126: onMove(-1); return nil
            case 36, 76: onActivate(); return nil
            case 53: onCancel(); return nil
            default: return event
            }
        }
        return view
    }
    func updateNSView(_ nsView: NSView, context: Context) {}
    func makeCoordinator() -> Coordinator { Coordinator() }
    static func dismantleNSView(_ nsView: NSView, coordinator: Coordinator) {
        if let monitor = coordinator.monitor { NSEvent.removeMonitor(monitor) }
    }
    final class Coordinator { var monitor: Any? }
}

private struct KanbanVisualCard: Identifiable {
    struct Key: Hashable { let text: String; let checked: Bool; let details: [String]; let occurrence: Int }
    let id: Key
    let item: KanbanBoard.Item
    static func makeColumns(_ board: KanbanBoard) -> [[KanbanVisualCard]] {
        struct Content: Hashable { let text: String; let checked: Bool; let details: [String] }
        var counts: [Content: Int] = [:]
        return board.columns.map { column in column.cards.map { item in
            let content = Content(text: item.text, checked: item.checked, details: item.details)
            let occurrence = counts[content, default: 0]; counts[content] = occurrence + 1
            return KanbanVisualCard(id: Key(text: item.text, checked: item.checked, details: item.details, occurrence: occurrence), item: item)
        } }
    }
}
private struct KanbanFlight {
    let token = UUID()
    let key: KanbanVisualCard.Key
    let item: KanbanBoard.Item
    let frame: CGRect
    let target: CGPoint
}
private struct KanbanCardFrames: PreferenceKey {
    static let defaultValue: [KanbanVisualCard.Key: CGRect] = [:]
    static func reduce(value: inout [KanbanVisualCard.Key: CGRect], nextValue: () -> [KanbanVisualCard.Key: CGRect]) { value.merge(nextValue(), uniquingKeysWith: { _, new in new }) }
}
@MainActor private final class WorkspaceGeometryCache: ObservableObject {
    var cards: [UUID: CGRect] = [:]
    var columns: [Workflow: CGRect] = [:]
}
private struct WorkspaceFlight {
    let token = UUID()
    let card: Card
    let frame: CGRect
    let target: CGPoint
}
private struct WorkspaceFlightLayer: View {
    let flight: WorkspaceFlight
    let onComplete: () -> Void
    @State private var position: CGPoint?
    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack { Text(flight.card.projection?.source.capitalized ?? "Markdown"); Spacer(); Text(flight.card.projection?.project ?? "") }.font(.caption).foregroundColor(CrowTheme.Palette.secondary)
            Text(flight.card.projection?.title ?? flight.card.url.lastPathComponent).font(CrowTheme.TypeScale.cardTitle).lineLimit(3)
            if let p = flight.card.projection, !p.preview.isEmpty { Text(p.preview).font(.subheadline).foregroundColor(CrowTheme.Palette.secondary).lineLimit(3) }
            if let p = flight.card.projection, !p.tags.isEmpty { Text(p.tags.map { "#" + $0 }.joined(separator: "  ")).font(.caption).foregroundColor(CrowTheme.Palette.seafoam) }
            Text("\(flight.card.url.lastPathComponent) · \(flight.card.url.deletingLastPathComponent().lastPathComponent)").font(.caption).foregroundColor(CrowTheme.Palette.secondary).lineLimit(2)
        }.modifier(CrowCardSurface()).frame(width: flight.frame.width, height: flight.frame.height)
            .overlay(RoundedRectangle(cornerRadius: CrowTheme.Radius.card).strokeBorder(Color.white, lineWidth: 2))
            .shadow(color: .black.opacity(0.24), radius: 12, y: 6)
            .position(position ?? CGPoint(x: flight.frame.midX, y: flight.frame.midY)).allowsHitTesting(false).accessibilityHidden(true)
            .onAppear { DispatchQueue.main.asyncAfter(deadline: .now() + 0.016) { withAnimation(.easeOut(duration: 0.28)) { position = flight.target } }; DispatchQueue.main.asyncAfter(deadline: .now() + 0.31) { onComplete() } }
    }
}
private struct WorkspaceCardFrames: PreferenceKey {
    static let defaultValue: [UUID: CGRect] = [:]
    static func reduce(value: inout [UUID: CGRect], nextValue: () -> [UUID: CGRect]) { value.merge(nextValue(), uniquingKeysWith: { _, new in new }) }
}
private struct WorkspaceColumnFrames: PreferenceKey {
    static let defaultValue: [Workflow: CGRect] = [:]
    static func reduce(value: inout [Workflow: CGRect], nextValue: () -> [Workflow: CGRect]) { value.merge(nextValue(), uniquingKeysWith: { _, new in new }) }
}
private struct KanbanFlightLayer<Content: View>: View {
    let flight: KanbanFlight
    let onComplete: () -> Void
    @ViewBuilder let content: () -> Content
    @State private var position: CGPoint?
    var body: some View {
        content().padding(12).frame(width: flight.frame.width, height: flight.frame.height, alignment: .topLeading)
            .background(CrowTheme.Palette.slateGlass, in: RoundedRectangle(cornerRadius: 12))
            .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder(Color.white, lineWidth: 2))
            .shadow(color: .black.opacity(0.24), radius: 12, y: 6)
            .position(position ?? CGPoint(x: flight.frame.midX, y: flight.frame.midY))
            .allowsHitTesting(false).accessibilityHidden(true)
            .onAppear {
                DispatchQueue.main.asyncAfter(deadline: .now() + 0.016) { withAnimation(.easeOut(duration: 0.28)) { position = flight.target } }
                DispatchQueue.main.asyncAfter(deadline: .now() + 0.31) { onComplete() }
            }
    }
}
@MainActor private final class KanbanPresentationCache: ObservableObject {
    var latestFrames: [KanbanVisualCard.Key: CGRect] = [:]
    private var cachedRevision: Data?
    private var cachedBoard = KanbanBoard(markdown: "")
    private var cachedCards: [[KanbanVisualCard]] = []
    func project(text: String, revision: Data) -> (board: KanbanBoard, cards: [[KanbanVisualCard]]) {
        if cachedRevision != revision { cachedRevision = revision; cachedBoard = KanbanBoard(markdown: text); cachedCards = KanbanVisualCard.makeColumns(cachedBoard) }
        return (cachedBoard, cachedCards)
    }
}
private struct KanbanColumnFrames: PreferenceKey {
    static let defaultValue: [Int: CGRect] = [:]
    static func reduce(value: inout [Int: CGRect], nextValue: () -> [Int: CGRect]) { value.merge(nextValue(), uniquingKeysWith: { _, new in new }) }
}

struct CardMidpointKey: PreferenceKey {
    static let defaultValue: [UUID: CGFloat] = [:]
    static func reduce(value: inout [UUID: CGFloat], nextValue: () -> [UUID: CGFloat]) { value.merge(nextValue(), uniquingKeysWith: { _, new in new }) }
}

struct ScrollPositionKeeper: NSViewRepresentable {
    let store: CrowStore
    let key: String
    func makeNSView(context: Context) -> ScrollProbe { let view = ScrollProbe(); view.store = store; view.key = key; return view }
    func updateNSView(_ view: ScrollProbe, context: Context) { DispatchQueue.main.async { view.install() } }
    static func dismantleNSView(_ view: ScrollProbe, coordinator: ()) { view.uninstall() }
    final class ScrollProbe: NSView {
        weak var store: CrowStore?
        var key = ""
        private var observer: NSObjectProtocol?
        override func viewDidMoveToWindow() { super.viewDidMoveToWindow(); DispatchQueue.main.async { [weak self] in self?.install() } }
        override func viewDidMoveToSuperview() { super.viewDidMoveToSuperview(); DispatchQueue.main.async { [weak self] in self?.install() } }
        func install() {
            guard observer == nil, let clip = enclosingScrollView?.contentView else { return }
            clip.postsBoundsChangedNotifications = true
            if let position = store?.scrollPositions[key] { clip.scroll(to: position); enclosingScrollView?.reflectScrolledClipView(clip) }
            observer = NotificationCenter.default.addObserver(forName: NSView.boundsDidChangeNotification, object: clip, queue: .main) { [weak self, weak clip] _ in
                Task { @MainActor in guard let self, let clip else { return }; self.store?.scrollPositions[self.key] = clip.bounds.origin }
            }
        }
        func uninstall() { if let observer { NotificationCenter.default.removeObserver(observer); self.observer = nil } }
    }
}

// Keep the system close control and File > Close behind the same draft decision.
struct WindowCloseProtection: NSViewRepresentable {
    let store: CrowStore
    func makeCoordinator() -> Coordinator { Coordinator(store: store) }
    func makeNSView(context: Context) -> Probe { let view = Probe(); view.coordinator = context.coordinator; return view }
    func updateNSView(_ view: Probe, context: Context) { view.install() }
    static func dismantleNSView(_ view: Probe, coordinator: Coordinator) {
        if let window = coordinator.window, window.delegate === coordinator { window.delegate = coordinator.original }
    }
    final class Probe: NSView {
        weak var coordinator: Coordinator?
        override func viewDidMoveToWindow() { super.viewDidMoveToWindow(); install() }
        func install() {
            DispatchQueue.main.async { [weak self] in
                guard let self, let window = self.window, let coordinator = self.coordinator, window.delegate !== coordinator else { return }
                coordinator.original = window.delegate; coordinator.window = window; window.delegate = coordinator
            }
        }
    }
    final class Coordinator: NSObject, NSWindowDelegate {
        weak var store: CrowStore?
        weak var window: NSWindow?
        weak var original: (any NSWindowDelegate)?
        var awaitingDecision = false
        var approvedClose = false
        init(store: CrowStore) { self.store = store }
        func windowShouldClose(_ sender: NSWindow) -> Bool {
            if approvedClose { approvedClose = false; return original?.windowShouldClose?(sender) ?? true }
            guard let store else { return original?.windowShouldClose?(sender) ?? true }
            guard store.dirty || store.hasDirtyAgentDrafts else { _ = store.close(); return original?.windowShouldClose?(sender) ?? true }
            guard !awaitingDecision else { return false }
            awaitingDecision = true
            DispatchQueue.main.async { [weak self, weak sender] in
                guard let self else { return }
                self.awaitingDecision = false
                guard let sender, store.close() else { return }
                self.approvedClose = true; sender.performClose(nil)
            }
            return false
        }
        override func responds(to selector: Selector!) -> Bool { super.responds(to: selector) || (original?.responds(to: selector) ?? false) }
        override func forwardingTarget(for selector: Selector!) -> Any? { original?.responds(to: selector) == true ? original : super.forwardingTarget(for: selector) }
    }
}
