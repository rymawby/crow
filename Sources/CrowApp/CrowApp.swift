import SwiftUI
import AppKit
import CrowCore
import UniformTypeIdentifiers
import Combine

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
    @Published var error: String?
    @Published var workspaceError: String?
    @Published var search = ""
    @Published var loading = false
    @Published var importFailures: [ImportFailure] = []
    @Published var showingMove = false
    @Published var fixtureLocks: [FileLock] = []
    @Published var lockProviderError: String?
    private let lockProvider: any LockProvider
    private let readFile: @Sendable (URL) throws -> FileSnapshot
    private var selectionByView: [String: UUID] = [:]
    var scrollPositions: [String: CGPoint] = [:]
    var cardMidpoints: [UUID: CGFloat] = [:]
    private var refreshGeneration = 0
    private var refreshTask: Task<Void, Never>?
    private var importTask: Task<Void, Never>?
    private var readsPaused = false
    private var pendingLocks: [FileLock]?
    private let storage: URL
    init(storage override: URL? = nil, lockProvider suppliedProvider: (any LockProvider)? = nil, readFile: @escaping @Sendable (URL) throws -> FileSnapshot = { try FileRepository.read($0) }) {
        self.readFile = readFile
        if let override { storage = override }
        else if let path = ProcessInfo.processInfo.environment["CROW_WORKSPACE_PATH"] { storage = URL(fileURLWithPath: path) }
        else { storage = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0].appendingPathComponent("Crow/workspace.json") }
        if let suppliedProvider { lockProvider = suppliedProvider }
        else if let path = ProcessInfo.processInfo.environment["CROW_LOCK_FIXTURE"] { lockProvider = FixtureLockProvider(url: URL(fileURLWithPath: path)) }
        else { lockProvider = UnlockedProvider() }
        if FileManager.default.fileExists(atPath: storage.path) {
            do {
                let saved = try JSONDecoder().decode(Workspace.self, from: Data(contentsOf: storage))
                workspace = saved
                if ["All work", "Backlog", "Triage", "Work"].contains(saved.activeView) || saved.filters.contains(where: { $0.id.uuidString == saved.activeView }) { view = saved.activeView }
            } catch { workspaceError = error.localizedDescription }
        }
        memberships = Dictionary(uniqueKeysWithValues: workspace.files.map { ($0.id, $0) })
        do { fixtureLocks = try lockProvider.locks() }
        catch { lockProviderError = error.localizedDescription }
        refresh()
        if workspace.vaults.isEmpty, let id = workspace.defaultBoardID, let member = memberships[id] { connectContainingVault(for: URL(fileURLWithPath: member.path)) }
        restoreVault()
    }
    func persist() {
        guard workspaceError == nil else { return }
        do {
            try FileManager.default.createDirectory(at: storage.deletingLastPathComponent(), withIntermediateDirectories: true)
            try JSONEncoder().encode(workspace).write(to: storage, options: .atomic)
        } catch { self.error = error.localizedDescription }
    }
    func retryWorkspace() {
        do {
            let loaded = try JSONDecoder().decode(Workspace.self, from: Data(contentsOf: storage))
            workspace = loaded; workspaceError = nil
            view = ["All work", "Backlog", "Triage", "Work"].contains(loaded.activeView) || loaded.filters.contains(where: { $0.id.uuidString == loaded.activeView }) ? loaded.activeView : "All work"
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
        guard linkedCards[url] == nil, !vaultReads.contains(url), let vault = workspace.vaults.filter({ url.path.hasPrefix(URL(fileURLWithPath: $0.path).standardizedFileURL.path + "/") }).max(by: { $0.path.count < $1.path.count }) else { return }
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
                await MainActor.run { guard let self, self.vaultGeneration == generation else { return }; self.vaultReads.remove(url); self.linkedMemberships[item.id] = item; self.linkedCards[url] = card }
            } catch {
                let card = Card(id: UUID(), url: url, snapshot: nil, projection: nil, error: error.localizedDescription)
                await MainActor.run { guard let self, self.vaultGeneration == generation else { return }; self.vaultReads.remove(url); self.linkedCards[url] = card }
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
    func visible(_ card: Card) -> Bool {
        if let filter = workspace.filters.first(where: { $0.id.uuidString == view }) { return filter.matches(projection: card.projection, filename: card.url.lastPathComponent, status: status(card), isLocked: lock(for: card) != nil, isAvailable: card.snapshot != nil) && (search.isEmpty || matches(card, search)) }
        if let status = Workflow(rawValue: view.lowercased()), self.status(card) != status { return false }
        return search.isEmpty || matches(card, search)
    }
    func matches(_ card: Card, _ text: String) -> Bool { text.isEmpty || "\(card.projection?.title ?? card.url.lastPathComponent) \(card.projection?.preview ?? "")".localizedCaseInsensitiveContains(text) }
    func move(_ id: UUID, to status: Workflow?) {
        guard memberships[id] != nil else { return }
        workspace.place(id, in: status); reconcileSelection(); persist(); refresh()
    }
    @discardableResult func moveKanbanItem(boardID: UUID, itemID: Int, destinationID: Int, expected: Data, vertical: Int = 0) -> Bool {
        guard !editing, let source = card(id: boardID), let snapshot = source.snapshot,
              snapshot.revision == expected, let member = member(id: boardID) else { error = "The board changed. Reload it before moving a card."; refresh(); return false }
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
        let current = status(card)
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
            if Workflow(rawValue: view.lowercased()) != nil { view = target.label; workspace.activeView = view }
        }
        let order = Dictionary(uniqueKeysWithValues: workspace.files.enumerated().map { ($0.element.id, $0.offset) })
        cards.sort { (order[$0.id] ?? Int.max) < (order[$1.id] ?? Int.max) }
        if let moved = cards.first(where: { $0.id == id }), !visible(moved) { search = ""; view = "All work"; workspace.activeView = view }
        selected = id; persist(); return true
    }
    func promptMoveSelected() {
        if selected != nil { showingMove = true }
    }
    func open(_ card: Card) { if focused == card.id { return }; if focused != nil && !close() { return }; selected = card.id; focused = card.id; editing = false }
    func beginEdit() { guard lockProviderError == nil, let card = allCards.first(where: { $0.id == focused }), lock(for: card) == nil, let snapshot = card.snapshot else { return }; draft = snapshot.text; baselineText = snapshot.text; baseline = snapshot.revision; conflict = nil; editing = true }
    var dirty: Bool { editing && !FileRepository.equivalentEditorText(draft, baselineText) }
    @discardableResult func close() -> Bool {
        if dirty {
            let alert = NSAlert(); alert.messageText = "Save changes to this draft?"; alert.informativeText = "Your changes have not been saved to the Markdown file."
            alert.addButton(withTitle: "Keep editing"); alert.addButton(withTitle: "Discard draft"); alert.addButton(withTitle: "Save changes")
            switch alert.runModal() { case .alertSecondButtonReturn: break; case .alertThirdButtonReturn: if !save() { return false }; default: return false }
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
        do { let saved = try FileRepository.save(FileRepository.preservingLineEndings(draft, baseline: baselineText), to: target, expected: baseline); updateSnapshot(saved, for: card); editing = false; refresh(); return true }
        catch FileError.changed {
            do { conflict = try FileRepository.read(card.url) }
            catch { self.error = error.localizedDescription }
            return false
        }
        catch { self.error = error.localizedDescription; return false }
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
    func remove(_ id: UUID) { if focused == id && !close() { return }; if workspace.defaultBoardID == id { workspace.defaultBoardID = nil }; workspace.files.removeAll { $0.id == id }; cards.removeAll { $0.id == id }; if selected == id { selected = nil; reconcileSelection() }; persist(); refresh() }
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
        return store.close() ? .terminateNow : .terminateCancel
    }
}

@main struct CrowApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var appDelegate
    @StateObject private var store = CrowStore()
    var body: some Scene {
        WindowGroup { ContentView().environmentObject(store).frame(minWidth: 700, minHeight: 480).frame(idealWidth: 1280, idealHeight: 800).onAppear { appDelegate.store = store } }
            .commands {
                CommandGroup(replacing: .newItem) { Button("Add Markdown files…") { store.add() }.keyboardShortcut("o") }
                CommandGroup(replacing: .saveItem) { Button("Save changes") { store.save() }.keyboardShortcut("s").disabled(!store.editing) }
                CommandMenu("Card") {
                    Button("Open selected") { if let card = store.cards.first(where: { $0.id == store.selected }) { store.open(card) } }.keyboardShortcut(.return, modifiers: [])
                    Button("Move selected…") { store.promptMoveSelected() }.keyboardShortcut("m", modifiers: [.command, .shift]).disabled(store.selected == nil || store.focused != nil)
                    Menu("Move selected to…") { ForEach(Workflow.allCases) { status in Button(status.label) { if let id = store.selected { store.move(id, to: status) } } }; Button("Use file status") { if let id = store.selected { store.move(id, to: nil) } } }
                    Button("Remove selected from board") { if let id = store.selected { store.remove(id) } }
                }
            }
    }
}

struct ContentView: View {
    @EnvironmentObject var store: CrowStore
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @FocusState private var searchFocused: Bool
    @FocusState private var boardFocused: Bool
    @FocusState private var cardFocus: UUID?
    @FocusState private var editorFocused: Bool
    @State private var rootBoard: UUID?
    @State private var boardHistory: [UUID] = []
    @State private var selectedBoardItem: KanbanBoard.Item?
    @State private var editBoardItem: KanbanBoard.Item?
    @State private var boardItemDraft = ""
    @State private var boardItemRevision: Data?
    @State private var visibleBoardColumn = 0
    @State private var kanbanCursor = KanbanCursor()
    @State private var cursorRequest = 0
    @State private var moveScrollRequest = 0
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
    @State private var showingCommands = false
    @State private var commandQuery = ""
    @State private var pendingCommand: (() -> Void)?
    @FocusState private var commandFocused: Bool
    private let refreshTimer = Timer.publish(every: 3, on: .main, in: .common).autoconnect()
    var body: some View {
        ZStack {
            HStack(spacing: 0) { sidebar; if let id = rootBoard, let card = store.card(id: id), let snapshot = card.snapshot { kanbanBoard(card, snapshot.text) } else { main } }
                .blur(radius: store.focused == nil ? 0 : 5)
                .disabled(store.focused != nil)
                .accessibilityHidden(store.focused != nil)
                .focusable(rootBoard == nil).focused($boardFocused)
            if let id = store.focused, let card = store.card(id: id) {
                detail(card).transition(reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: 0.97)))
            }
        }
        .background(CrowTheme.Palette.deepWater)
        .foregroundColor(CrowTheme.Palette.paper)
        .preferredColorScheme(.dark)
        .animation(store.focused == nil ? CrowTheme.Motion.dismiss(reduceMotion: reduceMotion) : CrowTheme.Motion.expand(reduceMotion: reduceMotion), value: store.focused)
        .background(BoardKeyboard(store: store, rootBoardOpen: rootBoard != nil))
        .background(WindowCloseProtection(store: store))
        .onAppear { if let id = store.workspace.defaultBoardID { rootBoard = id } }
        .onChange(of: store.workspace.defaultBoardID) { id in if let id { rootBoard = id; boardHistory = [] } }
        .onReceive(refreshTimer) { _ in store.poll() }
        .onChange(of: store.view) { _ in rootBoard = nil; boardHistory = [] }
        .onChange(of: rootBoard) { _ in kanbanFlight = nil; kanbanCursor = KanbanCursor(); cursorRequest += 1 }
        .onChange(of: reduceMotion) { if $0 { kanbanFlight = nil } }
        .onChange(of: store.search) { _ in store.reconcileSelection() }
        .onChange(of: store.focused) { id in
            if id == nil {
                DispatchQueue.main.async {
                    searchFocused = false
                    if rootBoard == nil { boardFocused = true; cardFocus = store.selected }
                    DispatchQueue.main.asyncAfter(deadline: .now() + 0.05) {
                        if store.focused == nil && !searchFocused { NSApp.keyWindow?.makeFirstResponder(nil) }
                    }
                }
            }
        }
        .onReceive(NotificationCenter.default.publisher(for: .crowWorkspaceMove)) { notification in
            guard rootBoard == nil, let direction = notification.object as? String else { return }
            moveWorkspaceCard(direction)
        }
        .onReceive(NotificationCenter.default.publisher(for: .crowSearch)) { _ in searchFocused = true }
        .onReceive(NotificationCenter.default.publisher(for: .crowCommands)) { _ in commandQuery = ""; showingCommands = true }
        .alert("Crow", isPresented: Binding(get: { store.error != nil }, set: { if !$0 { store.error = nil } })) { Button("OK") { store.error = nil } } message: { Text(store.error ?? "") }
        .sheet(isPresented: $showingCommands, onDismiss: {
            let action = pendingCommand; pendingCommand = nil; action?()
        }) {
            VStack(alignment: .leading, spacing: 12) {
                Text("Search cards and commands").font(.title2)
                TextField("Search", text: $commandQuery).focused($commandFocused)
                ScrollView {
                  LazyVStack(alignment: .leading, spacing: 10) {
                    Text("Commands").font(.caption).foregroundColor(.secondary)
                        commandButton("Add Markdown files…") { store.add() }
                        commandButton("All work") { store.switchView("All work") }
                        commandButton("Backlog") { store.switchView("Backlog") }
                        commandButton("Triage") { store.switchView("Triage") }
                        commandButton("Work") { store.switchView("Work") }
                        commandButton("Save filter…") { showingFilter = true }
                        if store.selected != nil { commandButton("Move selected card…") { store.promptMoveSelected() } }
                    Text("Cards").font(.caption).foregroundColor(.secondary)
                        ForEach(store.cards.filter { card in
                            commandQuery.isEmpty || (card.projection?.title ?? card.url.lastPathComponent).localizedCaseInsensitiveContains(commandQuery) || (card.projection?.preview ?? "").localizedCaseInsensitiveContains(commandQuery)
                        }) { card in
                            Button { pendingCommand = { store.open(card) }; showingCommands = false } label: {
                                VStack(alignment: .leading) { Text(card.projection?.title ?? card.url.lastPathComponent); Text(card.url.path).font(.caption).foregroundColor(.secondary).lineLimit(1) }.frame(maxWidth: .infinity, alignment: .leading).contentShape(Rectangle())
                            }.buttonStyle(.plain)
                        }
                  }.frame(maxWidth: .infinity, alignment: .leading)
                }
                Button("Cancel") { showingCommands = false }.keyboardShortcut(.cancelAction)
            }.padding(20).frame(width: 520, height: 460).onAppear { commandFocused = true }
        }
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
        .sheet(isPresented: $showingFilter) {
            VStack(alignment: .leading, spacing: 16) {
                Text("Save filter").font(.title2); TextField("Name", text: $filterName); TextField("Title or preview", text: $store.search)
                TextField("Projects, comma separated (or No project)", text: $filterProjects)
                TextField("Sources, comma separated", text: $filterSources)
                TextField("Tags, comma separated", text: $filterTags)
                Toggle("Has all tags (otherwise has any)", isOn: $filterAllTags)
                TextField("Statuses: triage, backlog, work, done, archive", text: $filterStatuses)
                Picker("Lock", selection: $filterLock) { Text("Any").tag("Any"); Text("Locked").tag("Locked"); Text("Unlocked").tag("Unlocked") }
                Picker("File", selection: $filterAvailability) { Text("Any").tag("Any"); Text("Available").tag("Available"); Text("Unavailable").tag("Unavailable") }
                HStack { Button("Cancel") { showingFilter = false }; Spacer(); Button("Save") {
                    var filter = SavedFilter(name: filterName, text: store.search)
                    filter.parentView = store.workspace.filters.first(where: { $0.id.uuidString == store.view })?.parentView ?? store.view
                    filter.projects = commaValues(filterProjects); filter.sources = commaValues(filterSources); filter.tags = commaValues(filterTags)
                    filter.statuses = commaValues(filterStatuses).compactMap { Workflow(rawValue: $0.lowercased()) }
                    filter.requireAllTags = filterAllTags; filter.locked = filterLock == "Any" ? nil : filterLock == "Locked"
                    filter.available = filterAvailability == "Any" ? nil : filterAvailability == "Available"
                    store.workspace.filters.append(filter); store.persist(); store.search = ""; store.switchView(filter.id.uuidString); showingFilter = false
                }.disabled(filterName.isEmpty || commaValues(filterStatuses).contains { Workflow(rawValue: $0.lowercased()) == nil }) }
            }.padding(24).frame(width: 360)
        }
    }
    @ViewBuilder func commandButton(_ title: String, action: @escaping () -> Void) -> some View {
        if commandQuery.isEmpty || title.localizedCaseInsensitiveContains(commandQuery) {
            Button(title) { pendingCommand = action; showingCommands = false }
        }
    }
    var sidebar: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack { Image(nsImage: NSImage(contentsOf: CrowResources.bundle.url(forResource: "CrowMark", withExtension: "png")!)!).resizable().renderingMode(.template).scaledToFit().frame(width: 24, height: 24); Text("Crow").font(.title2.bold()) }.padding(.bottom, 20)
            ForEach(["All work", "Backlog", "Triage", "Work"], id: \.self) { name in sidebarButton(name, id: name) }
            Text("Saved views").font(.caption).foregroundColor(CrowTheme.Palette.secondary).padding(.top, 20)
            ScrollView { LazyVStack(spacing: 8) { ForEach(store.workspace.filters) { filter in sidebarButton(filter.name, id: filter.id.uuidString).contextMenu {
                Button("Rename…") { renameFilter(filter) }
                Button("Remove filter") { store.workspace.filters.removeAll { $0.id == filter.id }; if store.view == filter.id.uuidString { store.switchView("All work") }; store.persist() }
            } } } }.frame(maxHeight: .infinity, alignment: .top)
            Spacer(); Text("Local Markdown").font(.caption).foregroundColor(CrowTheme.Palette.secondary)
        }.padding(16).frame(width: CrowTheme.Layout.sidebarWidth).frame(maxHeight: .infinity, alignment: .top).background(.black.opacity(0.17))
    }
    func commaValues(_ value: String) -> [String] { value.split(separator: ",").map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty } }
    func moveButton(_ label: String, status: Workflow, key: KeyEquivalent) -> some View {
        Button(label) { if let id = store.selected { store.move(id, to: status) }; store.showingMove = false }.keyboardShortcut(key, modifiers: [])
    }
    func renameFilter(_ filter: SavedFilter) {
        let alert = NSAlert(); alert.messageText = "Rename filter"; let field = NSTextField(string: filter.name); field.frame.size.width = 240; alert.accessoryView = field
        alert.addButton(withTitle: "Rename"); alert.addButton(withTitle: "Cancel")
        guard alert.runModal() == .alertFirstButtonReturn, !field.stringValue.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty, let index = store.workspace.filters.firstIndex(where: { $0.id == filter.id }) else { return }
        store.workspace.filters[index].name = field.stringValue; store.persist()
    }
    func sidebarButton(_ name: String, id: String) -> some View {
        Button { withAnimation(CrowTheme.Motion.expand(reduceMotion: reduceMotion)) { store.switchView(id); rootBoard = nil; boardHistory = [] } } label: { HStack { Text(name); Spacer() }.padding(9).background(store.view == id ? Color.white.opacity(0.13) : Color.clear, in: RoundedRectangle(cornerRadius: 8)) }.buttonStyle(.plain)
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
            HStack { Text("Each card is one local file · Moving a card does not change its Markdown status"); Spacer(); Text("⌘O Add files") }.font(.caption).foregroundColor(CrowTheme.Palette.secondary)
        }.padding(24).frame(maxWidth: .infinity, maxHeight: .infinity).background(LinearGradient(colors: [CrowTheme.Palette.deepWater, Color(red: 0.16, green: 0.29, blue: 0.35)], startPoint: .bottomLeading, endPoint: .topTrailing))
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
            if card.snapshot != nil { Button("Open as Kanban board") { boardHistory = []; rootBoard = card.id } }
            Menu("Move to…") { ForEach(Workflow.allCases) { status in Button(status.label) { store.move(card.id, to: status) } }; Button("Use file status") { store.move(card.id, to: nil) } }
            Button("Locate…") { store.locate(card.id) }; Button("Retry") { store.refresh() }; if card.error == FileError.largeFile.localizedDescription { Button("Load large file…") { store.approveLargeFile(card.id) } }; Button("Remove from board") { store.remove(card.id) }
        }
    }
    func kanbanBoard(_ card: Card, _ text: String) -> some View {
        let presentation = kanbanCache.project(text: text, revision: card.snapshot!.revision)
        let board = presentation.board
        let visualCards = presentation.cards
        return VStack(alignment: .leading, spacing: 16) {
            HStack {
                Button(boardHistory.isEmpty ? "‹ All work" : "‹ Back") { if let previous = boardHistory.popLast() { rootBoard = previous } else { rootBoard = nil }; visibleBoardColumn = 0 }
                Text(card.projection?.title ?? card.url.lastPathComponent).font(.title2).lineLimit(1)
                Spacer()
                Button("Read / edit Markdown") { store.open(card) }; Menu("Vaults") {
                    Button("Add vault…") { store.chooseVault() }
                    Button("Refresh vaults") { store.restoreVault() }
                    ForEach(store.workspace.vaults) { vault in
                        Button("Remove \(URL(fileURLWithPath: vault.path).lastPathComponent)") { store.removeVault(vault.id) }
                    }
                }
            }
            if board.columns.isEmpty { Text("No Kanban columns found. Expected level-two headings and task items.") }
            GeometryReader { geometry in
                ScrollViewReader { proxy in
                    VStack(alignment: .leading, spacing: 8) {
                        HStack {
                            Button("Previous column") { visibleBoardColumn = min(board.columns.count - 1, max(0, visibleBoardColumn - 1)); proxy.scrollTo(visibleBoardColumn, anchor: .leading) }.disabled(board.columns.isEmpty || visibleBoardColumn <= 0)
                            Button("Next column") { visibleBoardColumn = min(board.columns.count - 1, visibleBoardColumn + 1); proxy.scrollTo(visibleBoardColumn, anchor: .leading) }.disabled(board.columns.isEmpty || visibleBoardColumn >= board.columns.count - 1)
                            Text("Scroll horizontally for more columns; scroll within a column for more cards.").font(.caption).foregroundColor(CrowTheme.Palette.secondary)
                        }
                        ScrollView(.horizontal, showsIndicators: true) {
                            HStack(alignment: .top, spacing: 16) {
                                ForEach(Array(board.columns.enumerated()), id: \.offset) { columnIndex, column in
                                    VStack(alignment: .leading, spacing: 8) {
                                        HStack { Text(column.title).font(.headline); Spacer(); Text("\(column.cards.count)") }
                                        ScrollViewReader { verticalProxy in
                                        ScrollView(.vertical, showsIndicators: true) {
                                            LazyVStack(alignment: .leading, spacing: 8) {
                                                ForEach(visualCards[columnIndex]) { visual in
                                                    let item = visual.item
                                                    VStack(alignment: .leading, spacing: 6) {
                                                        if WikiReference.parse(item.text).isEmpty && item.details.allSatisfy({ WikiReference.parse($0).isEmpty }) {
                                                            Button { if let c = board.columns.firstIndex(where: { $0.id == column.id }), let r = column.cards.firstIndex(where: { $0.id == item.id }) { kanbanCursor.select(column: c, row: r) }; selectedBoardItem = item } label: {
                                                                VStack(alignment: .leading, spacing: 6) {
                                                                    HStack(alignment: .top) { Text(item.checked ? "✓" : "○"); Text(displayMarkdownLine(item.text)); Spacer(minLength: 0) }
                                                                    ForEach(Array(item.details.enumerated()), id: \.offset) { _, detail in Text(displayMarkdownLine(detail)).font(.caption) }
                                                                }.frame(maxWidth: .infinity, alignment: .leading).contentShape(Rectangle())
                                                            }.buttonStyle(.plain).accessibilityLabel(item.text)
                                                            .onDrag { draggedBoardItem = (card.id, item.id, card.snapshot!.revision); return NSItemProvider(object: "Crow Kanban card" as NSString) }
                                                        } else {
                                                            HStack(alignment: .top) { Text(item.checked ? "✓" : "○"); wikiLine(item.text, source: card) }
                                                            ForEach(Array(item.details.enumerated()), id: \.offset) { _, detail in wikiLine(detail, source: card).font(.caption) }
                                                            Button("Open card") { if let c = board.columns.firstIndex(where: { $0.id == column.id }), let r = column.cards.firstIndex(where: { $0.id == item.id }) { kanbanCursor.select(column: c, row: r) }; selectedBoardItem = item }.font(.caption)
                                                        }
                                                    }
                                                    .frame(maxWidth: .infinity, alignment: .leading).padding(12)
                                                    .background(.white.opacity(0.09), in: RoundedRectangle(cornerRadius: 12))
                                                    .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder(board.columns.indices.contains(kanbanCursor.column) && board.columns[kanbanCursor.column].cards.indices.contains(kanbanCursor.row) && board.columns[kanbanCursor.column].cards[kanbanCursor.row].id == item.id ? Color.white : .clear, lineWidth: 2))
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
                                            guard board.columns.indices.contains(kanbanCursor.column), board.columns[kanbanCursor.column].id == column.id, column.cards.indices.contains(kanbanCursor.row) else { return }
                                            verticalProxy.scrollTo(visualCards[columnIndex][kanbanCursor.row].id, anchor: .center)
                                        }
                                        .onChange(of: moveScrollRequest) { _ in
                                            guard kanbanCursor.column == columnIndex, visualCards[columnIndex].indices.contains(kanbanCursor.row) else { return }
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
                    .onReceive(NotificationCenter.default.publisher(for: .crowKanbanKey)) { notification in
                        guard let key = notification.object as? String, !board.columns.isEmpty else { return }
                        if key == "moveUp" || key == "moveDown" {
                            let direction = key == "moveUp" ? -1 : 1
                            guard board.columns.indices.contains(kanbanCursor.column), board.columns[kanbanCursor.column].cards.indices.contains(kanbanCursor.row), board.columns[kanbanCursor.column].cards.indices.contains(kanbanCursor.row + direction), let snapshot = card.snapshot else { return }
                            let item = board.columns[kanbanCursor.column].cards[kanbanCursor.row]
                            _ = moveBoardItem(card: card, board: board, itemID: item.id, destinationID: board.columns[kanbanCursor.column].id, revision: snapshot.revision, vertical: direction)
                            return
                        }
                        if key == "moveLeft" || key == "moveRight" {
                            let destination = kanbanCursor.column + (key == "moveLeft" ? -1 : 1)
                            guard board.columns.indices.contains(kanbanCursor.column), board.columns.indices.contains(destination), board.columns[kanbanCursor.column].cards.indices.contains(kanbanCursor.row), let snapshot = card.snapshot else { return }
                            let item = board.columns[kanbanCursor.column].cards[kanbanCursor.row]
                            _ = moveBoardItem(card: card, board: board, itemID: item.id, destinationID: board.columns[destination].id, revision: snapshot.revision)
                            return
                        }
                        if key == "open" || key == "delete" {
                            guard board.columns.indices.contains(kanbanCursor.column), board.columns[kanbanCursor.column].cards.indices.contains(kanbanCursor.row), let snapshot = card.snapshot else { return }
                            let item = board.columns[kanbanCursor.column].cards[kanbanCursor.row]
                            if key == "delete" {
                                if store.removeKanbanItem(boardID: card.id, itemID: item.id, expected: snapshot.revision) { kanbanCursor.select(column: kanbanCursor.column, row: max(0, min(kanbanCursor.row, board.columns[kanbanCursor.column].cards.count - 2))) }
                            } else if let ref = WikiReference.parse(item.text).first, case .found(let index) = store.resolveWiki(ref, source: card.url, candidates: store.wikiCandidates) {
                                let url = store.wikiCandidates[index]
                                store.ensureVaultNote(url)
                                if let target = store.cards.first(where: { $0.url.resolvingSymlinksInPath().standardizedFileURL == url }) ?? store.linkedCards[url] { store.open(target); store.beginEdit() }
                                else {
                                    Task { @MainActor in
                                        for _ in 0..<100 {
                                            try? await Task.sleep(nanoseconds: 50_000_000)
                                            if let target = store.linkedCards[url] {
                                                if target.snapshot != nil { store.open(target); store.beginEdit() }
                                                else { store.error = target.error ?? "Unable to read linked note." }
                                                return
                                            }
                                        }
                                        store.error = "The linked note could not be loaded."
                                    }
                                }
                            } else if !WikiReference.parse(item.text).isEmpty { selectedBoardItem = item }
                            else { boardItemDraft = item.text; boardItemRevision = snapshot.revision; editBoardItem = item }
                            return
                        }
                        let dx = key == "left" ? -1 : key == "right" ? 1 : 0
                        let dy = key == "up" ? -1 : key == "down" ? 1 : 0
                        kanbanCursor.move(horizontal: dx, vertical: dy, counts: board.columns.map { $0.cards.count })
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
        }.padding(24).frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .sheet(item: $editBoardItem) { item in
            VStack(alignment: .leading, spacing: 16) {
                Text("Edit card").font(.title2)
                TextField("Card text", text: $boardItemDraft)
                HStack {
                    Button("Cancel") { editBoardItem = nil }.keyboardShortcut(.cancelAction)
                    Spacer()
                    Button("Save") {
                        if let revision = boardItemRevision, store.editKanbanItem(boardID: card.id, itemID: item.id, text: boardItemDraft, expected: revision) { editBoardItem = nil }
                    }.keyboardShortcut(.defaultAction)
                }
            }.padding(24).frame(minWidth: 420)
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
                            if let snapshot = target.snapshot, !KanbanBoard(markdown: snapshot.text).columns.isEmpty {
                                if rootBoard != target.id { selectedBoardItem = nil; if let current = rootBoard { boardHistory.append(current) }; rootBoard = target.id; visibleBoardColumn = 0 }
                            } else { selectedBoardItem = nil; store.open(target) }
                        }.buttonStyle(.link).help("Open \(target.url.lastPathComponent)") }
                        } else {
                            Text("Loading \(ref.label)…").foregroundColor(CrowTheme.Palette.secondary).task(id: url) { store.ensureVaultNote(url) }
                        }
                    case .missing:
                        if store.vaultIndexing { Text("Searching vault…").foregroundColor(CrowTheme.Palette.secondary) }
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
                    else { Button("Open as Kanban board") { if store.close() { boardHistory = []; rootBoard = card.id } }; if store.workspace.files.contains(where: { $0.id == card.id }) { Button(store.workspace.defaultBoardID == card.id ? "Clear default board" : "Set as default board") { if store.workspace.defaultBoardID == card.id { store.workspace.defaultBoardID = nil; store.persist() } else if store.close() { store.workspace.defaultBoardID = card.id; store.connectContainingVault(for: card.url); store.persist(); store.restoreVault(); rootBoard = card.id } } }; Button("Edit Markdown") { store.beginEdit() }.disabled(store.lock(for: card) != nil || store.lockProviderError != nil); Button("Reveal in Finder") { NSWorkspace.shared.activateFileViewerSelecting([card.url]) }; Button("Open in default editor") { NSWorkspace.shared.open(card.url) }.disabled(store.lock(for: card) != nil || store.lockProviderError != nil); if let url = card.projection?.sourceURL { Link("Open source", destination: url) } }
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

struct BoardKeyboard: NSViewRepresentable {
    let store: CrowStore
    let rootBoardOpen: Bool
    func makeNSView(context: Context) -> NSView {
        let view = NSView(); let coordinator = context.coordinator
        coordinator.begin = NotificationCenter.default.addObserver(forName: NSMenu.didBeginTrackingNotification, object: nil, queue: .main) { [weak coordinator] _ in MainActor.assumeIsolated { coordinator?.menuDepth += 1 } }
        coordinator.end = NotificationCenter.default.addObserver(forName: NSMenu.didEndTrackingNotification, object: nil, queue: .main) { [weak coordinator] _ in MainActor.assumeIsolated { if let coordinator { coordinator.menuDepth = max(0, coordinator.menuDepth - 1) } } }
        coordinator.monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak coordinator] event in
            guard coordinator?.menuDepth == 0 else { return event }
            guard let window = NSApplication.shared.keyWindow, !(window is NSPanel),
                  window.attachedSheet == nil, window.sheetParent == nil,
                  event.window == nil || event.window === window else { return event }
            if event.modifierFlags.contains(.command), event.charactersIgnoringModifiers?.lowercased() == "w", store.dirty {
                if store.close() { window.standardWindowButton(.closeButton)?.isEnabled = true; window.performClose(nil) }
                return nil
            }
            if event.modifierFlags.intersection([.command, .shift, .option, .control]) == [.command, .shift], event.charactersIgnoringModifiers?.lowercased() == "k", store.focused == nil { NotificationCenter.default.post(name: .crowCommands, object: nil); return nil }
            let textResponder = NSApp.keyWindow?.firstResponder is NSTextView || NSApp.keyWindow?.firstResponder is NSTextField
            let keys = event.modifierFlags.intersection([.command, .control, .option, .shift])
            let letter = event.charactersIgnoringModifiers?.lowercased()
            let boardMove = keys == .command && (["h", "j", "k", "l"].contains(letter ?? "") || [123, 124, 125, 126].contains(Int(event.keyCode)))
            if textResponder && !(store.focused == nil && store.search.isEmpty && boardMove) { return event }
            if store.focused != nil, !store.editing, event.charactersIgnoringModifiers?.lowercased() == "e", event.modifierFlags.intersection(.deviceIndependentFlagsMask).isEmpty { store.beginEdit(); return nil }
            if store.focused == nil, coordinator?.rootBoardOpen == true {
                let modifiers = event.modifierFlags.intersection([.command, .control, .option, .shift])
                if modifiers == .command {
                    if event.keyCode == 51 { NotificationCenter.default.post(name: .crowKanbanKey, object: "delete"); return nil }
                    let chars = event.charactersIgnoringModifiers?.lowercased()
                    if event.keyCode == 126 || chars == "k" { NotificationCenter.default.post(name: .crowKanbanKey, object: "moveUp"); return nil }
                    if event.keyCode == 125 || chars == "j" { NotificationCenter.default.post(name: .crowKanbanKey, object: "moveDown"); return nil }
                    if event.keyCode == 123 || chars == "h" { NotificationCenter.default.post(name: .crowKanbanKey, object: "moveLeft"); return nil }
                    if event.keyCode == 124 || chars == "l" { NotificationCenter.default.post(name: .crowKanbanKey, object: "moveRight"); return nil }
                    return event
                }
                guard modifiers.isEmpty else { return event }
                let key: String?
                switch event.keyCode { case 123: key = "left"; case 124: key = "right"; case 125: key = "down"; case 126: key = "up"; case 36: key = "open"; default:
                    switch event.charactersIgnoringModifiers?.lowercased() { case "h": key = "left"; case "j": key = "down"; case "k": key = "up"; case "l": key = "right"; default: key = nil }
                }
                if let key { NotificationCenter.default.post(name: .crowKanbanKey, object: key); return nil }
                return event
            }
            guard store.focused == nil else { return event }
            let modifiers = event.modifierFlags.intersection([.command, .control, .option, .shift])
            if modifiers == .command {
                let chars = event.charactersIgnoringModifiers?.lowercased()
                let direction: String?
                if event.keyCode == 126 || chars == "k" { direction = "moveUp" }
                else if event.keyCode == 125 || chars == "j" { direction = "moveDown" }
                else if event.keyCode == 123 || chars == "h" { direction = "moveLeft" }
                else if event.keyCode == 124 || chars == "l" { direction = "moveRight" }
                else { direction = nil }
                if let direction { NotificationCenter.default.post(name: .crowWorkspaceMove, object: direction); return nil }
                return event
            }
            if !modifiers.isEmpty { return event }
            if event.charactersIgnoringModifiers == "/" { NotificationCenter.default.post(name: .crowSearch, object: nil); return nil }
            switch event.keyCode {
            case 123: store.navigate(horizontal: -1, vertical: 0)
            case 124: store.navigate(horizontal: 1, vertical: 0)
            case 125: store.navigate(horizontal: 0, vertical: 1)
            case 126: store.navigate(horizontal: 0, vertical: -1)
            case 36: if let card = store.cards.first(where: { $0.id == store.selected }) { store.open(card) }
            case 14: if let card = store.cards.first(where: { $0.id == store.selected }) { store.open(card); store.beginEdit() }
            default: return event
            }
            return nil
        }; return view
    }
    func updateNSView(_ nsView: NSView, context: Context) { context.coordinator.rootBoardOpen = rootBoardOpen }
    func makeCoordinator() -> Coordinator { Coordinator() }
    static func dismantleNSView(_ nsView: NSView, coordinator: Coordinator) {
        if let monitor = coordinator.monitor { NSEvent.removeMonitor(monitor) }
        if let begin = coordinator.begin { NotificationCenter.default.removeObserver(begin) }
        if let end = coordinator.end { NotificationCenter.default.removeObserver(end) }
    }
    @MainActor final class Coordinator { var rootBoardOpen = false; var monitor: Any?; var begin: NSObjectProtocol?; var end: NSObjectProtocol?; var menuDepth = 0 }
}

extension Notification.Name { static let crowWorkspaceMove = Notification.Name("CrowWorkspaceMove"); static let crowKanbanKey = Notification.Name("CrowKanbanKey"); static let crowSearch = Notification.Name("CrowSearch"); static let crowCommands = Notification.Name("CrowCommands") }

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
            guard store.dirty else { _ = store.close(); return original?.windowShouldClose?(sender) ?? true }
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
