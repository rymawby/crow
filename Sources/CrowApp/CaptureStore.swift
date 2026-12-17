import SwiftUI
import AppKit
import CrowCore

struct PendingCapture: Identifiable {
    let id = UUID()
    var request: AddCardRequest
    var title: String
    var message: String?
    var requiresFolder: Bool
}

struct AutomationRerunChoice: Identifiable, Equatable {
    let id: String
    let ruleName: String
    let columnName: String
    let event: AutomationEventKind
    let disabledReason: String?
}

/// Starts and tracks runs through T3 Code's supported CLI (`t3 thread
/// start/show`). T3 Code's URL scheme only opens a draft, so Crow does not use
/// it for automation launches.
final class CrowT3Launcher: T3RunLaunching {
    private let projects: [T3Project]
    private let runner: T3CLIRunning
    private let executable: URL?

    init(projects: [T3Project], runner: T3CLIRunning = ProcessT3CLIRunner(), executable: URL? = T3CLI.discoverExecutable()) {
        self.projects = projects
        self.runner = runner
        self.executable = executable
    }

    func launch(_ handoff: T3Handoff) -> T3LaunchResult {
        guard let executable else { return .failed(T3CLIError.executableNotFound.errorDescription ?? "T3 CLI not found.") }
        let project = resolveProject(handoff.project)
        let target = project?.path ?? project?.id ?? handoff.project
        guard let target, !target.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            return .failed("No T3 project is configured for “\(handoff.project ?? "this card")”. Bind the card’s project field or configure a fallback with a T3 path or project id.")
        }
        var provider = handoff.provider ?? project?.provider
        var model = handoff.model ?? project?.model
        if model == nil || model?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == true {
            model = nil
            provider = provider?.isEmpty == true ? nil : provider
        }
        if model != nil && (provider == nil || provider?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == true) {
            // T3 accepts a model only with a provider instance. Falling back to
            // the project default is the contract's behavior when an explicit
            // model cannot be addressed.
            model = nil
            provider = nil
        }
        let prompt = handoff.prompt.trimmingCharacters(in: .whitespacesAndNewlines)
        let message = prompt.isEmpty ? "Build this card." : prompt
        let title = message.components(separatedBy: .newlines).first?.trimmingCharacters(in: .whitespacesAndNewlines) ?? "Crow build"
        switch T3CLI.start(executable: executable, project: target, message: message, title: title, provider: provider, model: model, runner: runner) {
        case .success(let started):
            return .startedRun(started)
        case .failure(let error):
            return .failed(error.errorDescription ?? "T3 could not start the run.")
        }
    }

    private func resolveProject(_ value: String?) -> T3Project? {
        guard let value, !value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return nil }
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        return projects.first { $0.id.caseInsensitiveCompare(trimmed) == .orderedSame }
            ?? projects.first { $0.title.caseInsensitiveCompare(trimmed) == .orderedSame }
            ?? projects.first { $0.repository?.caseInsensitiveCompare(trimmed) == .orderedSame }
            ?? projects.first { $0.path?.caseInsensitiveCompare(trimmed) == .orderedSame }
    }
}

extension CrowStore {
    // MARK: - URL delivery

    func receiveIncomingURL(_ url: URL) {
        switch url.scheme?.lowercased() {
        case "crow":
            if ProcessInfo.processInfo.environment["CROW_DISABLE_CAPTURE_URL"] == "1" {
                automationNotice = "This Crow instance ignores capture URLs (CROW_DISABLE_CAPTURE_URL=1)."
                return
            }
            receiveCaptureURL(url)
        case "linkage":
            openLinkageURL(url)
        default:
            error = "Crow does not handle \(url.scheme ?? "that") URLs."
        }
    }

    private func receiveCaptureURL(_ url: URL) {
        switch CrowCaptureURL.parse(url, history: workspace.linkageEntries) {
        case .blocked(let reason), .malformed(let reason):
            error = reason
        case .staged(let token):
            if let existing = workspace.existingStagedCapture(token: token) {
                CaptureStaging.remove(token: token, root: captureStagingRoot)
                automationNotice = existing.message ?? "That capture already exists."
                announce(existing.message ?? "That capture already exists.")
                return
            }
            do {
                let resolved = try CaptureStaging.load(token: token, root: captureStagingRoot, history: workspace.linkageEntries)
                deliverCapture(resolved.request, staged: resolved, url: url)
            } catch {
                let message = (error as? LocalizedError)?.errorDescription ?? error.localizedDescription
                self.error = message
                announce(message)
            }
        case .request(let request):
            deliverCapture(request, staged: nil, url: url)
        }
    }

    private func deliverCapture(_ request: AddCardRequest, staged: ResolvedStagedCapture?, url: URL) {
        if let existing = workspace.existingCapture(for: request) {
            removeStaging(for: request)
            let message = existing.message ?? "That capture already exists."
            automationNotice = message
            announce(message)
            return
        }
        let needsInteraction = request.effectiveTitle == nil || (request.newMarkdown && captureFolderURL() == nil)
        if needsInteraction, editing || focused != nil || pendingCapture != nil {
            deferredCaptureURLs.append(url)
            automationNotice = "A capture is waiting for the current edit or sheet to finish."
            announce("A Crow capture is waiting to be completed.")
            return
        }
        guard let title = request.effectiveTitle else {
            let reason = request.link?.problem ?? "Enter a title for this Inbox capture."
            pendingCapture = PendingCapture(request: request, title: "", message: reason, requiresFolder: request.newMarkdown && captureFolderURL() == nil)
            return
        }
        completeCapture(request, title: title, staged: staged)
    }

    /// Processes captures deferred behind an editor or sheet. Complete silent
    /// captures are never deferred.
    func processDeferredCaptures() {
        guard !deferredCaptureURLs.isEmpty, !editing, focused == nil, pendingCapture == nil else { return }
        let urls = deferredCaptureURLs
        deferredCaptureURLs.removeAll()
        for url in urls { receiveCaptureURL(url) }
    }

    /// Commits one capture. The Inbox row, durable attachment copies and its
    /// request association are saved in one workspace write; a failed write
    /// rolls both back. Staged files are copied before commit so a missing or
    /// unreadable item fails the whole capture explicitly.
    func completeCapture(_ request: AddCardRequest, title: String, staged suppliedStaged: ResolvedStagedCapture? = nil) {
        var staged = suppliedStaged
        var request = request
        if request.stagedToken != nil, staged == nil {
            do {
                let reloaded = try CaptureStaging.load(token: request.stagedToken ?? "", root: captureStagingRoot, history: workspace.linkageEntries)
                staged = reloaded
                request = reloaded.request
            } catch {
                let message = (error as? LocalizedError)?.errorDescription ?? error.localizedDescription
                self.error = message
                pendingCapture = nil
                announce(message)
                return
            }
        }
        let trimmed = title.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            pendingCapture = PendingCapture(request: request, title: title, message: "Enter a title before creating the card.", requiresFolder: false)
            return
        }
        if let existing = workspace.existingCapture(for: request) {
            removeStaging(for: request)
            automationNotice = existing.message ?? "That capture already exists."
            pendingCapture = nil
            return
        }
        var noteURL: URL?
        var noteBookmark: Data?
        if request.newMarkdown {
            guard let folder = captureFolderURL() else {
                pendingCapture = PendingCapture(request: request, title: title, message: InboxError.requiresCaptureFolder.errorDescription, requiresFolder: true)
                return
            }
            do {
                let note = try createUniqueNote(base: CardNaming.safeFilename(from: trimmed), in: folder, text: "")
                noteURL = note
                noteBookmark = try? note.bookmarkData(options: .withSecurityScope, includingResourceValuesForKeys: nil, relativeTo: nil)
            } catch {
                self.error = "The new Markdown note could not be created: \(error.localizedDescription)"
                return
            }
        }
        var attachments: [InboxAttachment] = []
        var attachmentBatchID: UUID?
        if let staged, !staged.files.isEmpty {
            let batchID = UUID()
            do {
                attachments = try CaptureAttachmentImporter(root: captureAttachmentsRoot).importAttachments(staged.files, batchID: batchID)
                attachmentBatchID = batchID
            } catch {
                self.error = (error as? LocalizedError)?.errorDescription ?? error.localizedDescription
                return
            }
        }
        let before = workspace
        let started = workspace.beginCapture(request)
        guard started.created, started.state == .reserved else {
            workspace = before
            if let attachmentBatchID { CaptureAttachmentImporter(root: captureAttachmentsRoot).remove(batchID: attachmentBatchID) }
            if !started.created { removeStaging(for: request) }
            automationNotice = started.message ?? "That capture already exists."
            pendingCapture = nil
            return
        }
        let item = workspace.commitCapture(request, title: trimmed, notePath: noteURL?.path, noteBookmark: noteBookmark, reference: request.link, attachments: attachments)
        do {
            try writeWorkspace()
        } catch {
            workspace = before
            if let attachmentBatchID { CaptureAttachmentImporter(root: captureAttachmentsRoot).remove(batchID: attachmentBatchID) }
            self.error = "Inbox could not be saved: \(error.localizedDescription)"
            return
        }
        removeStaging(for: request)
        pendingCapture = nil
        automationNotice = "Captured to Inbox · \(trimmed)"
        announce("Captured to Inbox: \(trimmed)")
        dispatchInboxAutomation(item)
        processDeferredCaptures()
    }

    func cancelPendingCapture() {
        if let pendingCapture {
            workspace.cancelCapture(pendingCapture.request)
            removeStaging(for: pendingCapture.request)
            persist()
        }
        pendingCapture = nil
        processDeferredCaptures()
    }

    private func removeStaging(for request: AddCardRequest) {
        if let token = request.stagedToken { CaptureStaging.remove(token: token, root: captureStagingRoot) }
    }

    func chooseCaptureFolderForPending() {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true; panel.canChooseFiles = false; panel.canCreateDirectories = true
        panel.prompt = "Use Folder"
        guard panel.runModal() == .OK, let url = panel.url else { return }
        do {
            try setCaptureFolder(url)
            if let pending = pendingCapture {
                pendingCapture = nil
                completeCapture(pending.request, title: pending.title)
            }
        } catch { self.error = error.localizedDescription }
    }

    private func writeWorkspace() throws {
        guard workspaceError == nil else { throw InboxError.failure(workspaceError ?? "Workspace unavailable") }
        try FileManager.default.createDirectory(at: storage.deletingLastPathComponent(), withIntermediateDirectories: true)
        try JSONEncoder().encode(workspace).write(to: storage, options: .atomic)
    }

    // MARK: - Inbox filing

    func fileInboxItem(_ id: UUID, to status: Workflow) {
        guard let item = workspace.inboxItems.first(where: { $0.id == id && !$0.isFiled }) else { return }
        guard let folder = captureFolderURL() else {
            error = InboxError.requiresCaptureFolder.errorDescription; return
        }
        let noteText = inboxBackingText(item)
        do {
            let noteURL: URL
            if let existing = existingInboxNoteURL(item) {
                noteURL = existing
                try materializeCaptureContent(item, at: noteURL)
            } else {
                noteURL = try createUniqueNote(base: CardNaming.safeFilename(from: item.title), in: folder, text: noteText)
            }
            let outcome = try registerWorkspaceNote(noteURL, status: status)
            workspace.markInboxFiled(item.id, destinationLabel: status.label, isBoard: false, path: outcome.noteURL?.path, cardID: outcome.cardID, itemID: nil, notePath: noteURL.path)
            try writeWorkspace()
            dispatchInboxRemoved(item)
            dispatchDestinationAutomation(cardID: outcome.cardID, itemID: nil, columnID: "workflow:\(status.rawValue)", columnName: status.label, kind: .added)
            automationNotice = "Filed “\(item.title)” in \(status.label)."
        } catch {
            // The active Inbox entry is intentionally left in place.
            self.error = "Could not file “\(item.title)”: \(error.localizedDescription)"
        }
    }

    func fileInboxItem(_ id: UUID, toBoard boardCard: Card, column: KanbanBoard.Column) {
        guard let item = workspace.inboxItems.first(where: { $0.id == id && !$0.isFiled }),
              let snapshot = boardCard.snapshot else { return }
        do {
            let taskText: String
            if let existing = existingInboxNoteURL(item) {
                try materializeCaptureContent(item, at: existing)
                let name = existing.deletingPathExtension().lastPathComponent
                taskText = "[[\(name)]]"
            } else {
                taskText = inboxBackingText(item)
            }
            let outcome = try createTextCard(destination: .board(cardID: boardCard.id, columnID: column.id, expected: snapshot.revision), text: taskText, dispatchAutomation: false)
            let boardPath = boardCard.url.resolvingSymlinksInPath().standardizedFileURL.path
            let savedColumn = card(id: boardCard.id)?.snapshot.map { KanbanBoard(markdown: $0.text) }?.columns.first { $0.cards.contains(where: { $0.id == outcome.itemID }) }
            workspace.markInboxFiled(item.id, destinationLabel: "\(boardCard.projection?.title ?? boardCard.url.lastPathComponent) · \(column.title)", isBoard: true, path: boardPath, cardID: boardCard.id, itemID: outcome.itemID)
            try writeWorkspace()
            dispatchInboxRemoved(item)
            dispatchDestinationAutomation(cardID: boardCard.id, itemID: outcome.itemID, columnID: "board:\(boardPath)#\(savedColumn?.id ?? column.id)", columnName: savedColumn?.title ?? column.title, kind: .added)
            automationNotice = "Filed “\(item.title)” in \(column.title)."
        } catch {
            self.error = "Could not file “\(item.title)”: \(error.localizedDescription)"
        }
    }

    private func existingInboxNoteURL(_ item: InboxItem) -> URL? {
        if let bookmark = item.noteBookmark {
            var stale = false
            if let url = try? URL(resolvingBookmarkData: bookmark, options: [.withSecurityScope, .withoutUI], relativeTo: nil, bookmarkDataIsStale: &stale),
               FileManager.default.fileExists(atPath: url.path) { return url }
        }
        guard let path = item.notePath, FileManager.default.fileExists(atPath: path) else { return nil }
        return URL(fileURLWithPath: path)
    }

    /// A note created by `newMarkdown` is intentionally empty at capture time.
    /// At filing, fill only a still-empty note; never overwrite later edits.
    private func materializeCaptureContent(_ item: InboxItem, at url: URL) throws {
        guard item.body != nil || item.sourceURL != nil || item.rawLink != nil || !item.attachments.isEmpty else { return }
        let access = url.deletingLastPathComponent().startAccessingSecurityScopedResource()
        defer { if access { url.deletingLastPathComponent().stopAccessingSecurityScopedResource() } }
        let snapshot = try FileRepository.read(url)
        guard snapshot.text.isEmpty else { return }
        _ = try FileRepository.save(inboxBackingText(item), to: url, expected: snapshot.revision)
    }

    private func inboxBackingText(_ item: InboxItem) -> String {
        var lines = ["# \(item.title)"]
        if let body = item.body, !body.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            lines.append("")
            lines.append(body)
        }
        if let link = item.sourceURL ?? item.rawLink {
            lines.append("")
            let label = item.sourceURL == nil ? item.title : (URL(string: link)?.host ?? item.title)
            lines.append("[\(label)](\(link))")
        }
        if !item.attachments.isEmpty {
            lines.append("")
            lines.append("## Attachments")
            for attachment in item.attachments {
                let fileURL = URL(fileURLWithPath: attachment.path).absoluteString
                let escaped = attachment.name.replacingOccurrences(of: "]", with: "\\]")
                lines.append(attachment.isImage ? "![\(escaped)](<\(fileURL)>)" : "- [\(escaped)](<\(fileURL)>)")
            }
        }
        if let origin = item.origin {
            lines.append("")
            lines.append("Origin: \(origin)")
        }
        return lines.joined(separator: "\n") + "\n"
    }

    // MARK: - Linkage

    func importLinkageHistory() {
        let path = ProcessInfo.processInfo.environment["CROW_LINKAGE_PLIST"]
        let snapshot = LinkageMigration.load(fromPlistAt: path.map { URL(fileURLWithPath: $0) })
        let before = workspace.linkageEntries.count
        workspace.linkageEntries = LinkageMigration.merge(snapshot.entries, into: workspace.linkageEntries)
        if let hotkey = snapshot.actionHotkey { workspace.linkageActionHotkey = hotkey }
        if let hotkey = snapshot.historyHotkey { workspace.linkageHistoryHotkey = hotkey }
        if let launch = snapshot.launchAtLogin { workspace.linkageLaunchAtLogin = launch }
        let added = workspace.linkageEntries.count - before
        persist()
        automationNotice = snapshot.problem ?? "Imported \(snapshot.entries.count) Linkage entries (\(max(0, added)) new)."
        announce(automationNotice ?? "Linkage import finished.")
    }

    func openLinkageURL(_ url: URL) {
        let resolved: LinkageOpenReference
        do { resolved = try LinkageURL.resolve(url, history: workspace.linkageEntries) }
        catch { self.error = (error as? LocalizedError)?.errorDescription ?? error.localizedDescription; return }
        openLinkageReference(resolved)
    }

    func openLinkageReference(_ resolved: LinkageOpenReference) {
        guard resolved.available else {
            error = resolved.problem ?? "That Linkage reference is unavailable."
            return
        }
        let target: URL?
        switch resolved.reference.pluginID {
        case "finder":
            target = LinkageURL.resolvedFilePath(for: resolved.reference).map { URL(fileURLWithPath: $0) }
        case "url", "outlook", "obsidian":
            target = resolved.reference.payload["url"].flatMap(URL.init(string:))
        default:
            target = resolved.reference.payload["url"].flatMap(URL.init(string:))
        }
        guard let target else { error = "That Linkage reference has no openable target."; return }
        if resolved.reference.pluginID == "finder", !FileManager.default.fileExists(atPath: target.path) {
            error = "The linked file could not be found: \(target.path)"; return
        }
        NSWorkspace.shared.open(target)
    }

    func openInboxLink(_ item: InboxItem) {
        guard let url = item.linkURL else { return }
        openLinkageURL(url)
    }

    func openInboxSourceURL(_ item: InboxItem) {
        guard let url = item.sourceURLValue else { return }
        NSWorkspace.shared.open(url)
    }

    func openInboxAttachment(_ attachment: InboxAttachment) {
        guard FileManager.default.fileExists(atPath: attachment.path) else {
            error = "“\(attachment.name)” is no longer available in Crow's attachment store."
            return
        }
        NSWorkspace.shared.open(attachment.url)
    }

    func revealInboxAttachment(_ attachment: InboxAttachment) {
        guard FileManager.default.fileExists(atPath: attachment.path) else {
            error = "“\(attachment.name)” is no longer available in Crow's attachment store."
            return
        }
        NSWorkspace.shared.activateFileViewerSelecting([attachment.url])
    }

    // MARK: - Automation configuration

    var automationRulesURL: URL? {
        guard let folder = workspace.automationScriptFolderPath else { return nil }
        return URL(fileURLWithPath: folder).appendingPathComponent("rules.yaml")
    }

    func automationScriptFolderURL() -> URL? {
        if let bookmark = workspace.automationScriptFolderBookmark {
            var stale = false
            if let url = try? URL(resolvingBookmarkData: bookmark, options: [.withSecurityScope, .withoutUI], relativeTo: nil, bookmarkDataIsStale: &stale) { return url }
        }
        return workspace.automationScriptFolderPath.map { URL(fileURLWithPath: $0) }
    }

    func chooseAutomationScriptFolder() {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true; panel.canChooseFiles = false; panel.canCreateDirectories = true
        panel.prompt = "Use Folder"
        guard panel.runModal() == .OK, let url = panel.url else { return }
        do {
            workspace.automationScriptFolderPath = url.resolvingSymlinksInPath().standardizedFileURL.path
            workspace.automationScriptFolderBookmark = try url.bookmarkData(options: .withSecurityScope, includingResourceValuesForKeys: nil, relativeTo: nil)
            let rulesURL = url.appendingPathComponent("rules.yaml")
            if !FileManager.default.fileExists(atPath: rulesURL.path) {
                let template = workspace.automationRulesText ?? Self.automationTemplate
                try template.write(to: rulesURL, atomically: true, encoding: .utf8)
            }
            if let text = try? String(contentsOf: rulesURL, encoding: .utf8) {
                workspace.automationRulesText = text
                workspace.automationRulesRevision = AutomationConfiguration.revision(text)
            }
            establishAutomationScriptBaseline(in: url)
            try writeWorkspace()
            refreshAutomationChanges()
        } catch { self.error = "The automation folder could not be used: \(error.localizedDescription)" }
    }

    func establishAutomationBaseline() {
        if let folder = automationScriptFolderURL() {
            if workspace.automationRulesRevision == nil, let rulesURL = automationRulesURL,
               let text = try? String(contentsOf: rulesURL, encoding: .utf8) {
                workspace.automationRulesText = text
                workspace.automationRulesRevision = AutomationConfiguration.revision(text)
            }
            if workspace.automationScriptRevisions.isEmpty { establishAutomationScriptBaseline(in: folder) }
        }
        persist()
    }

    private func establishAutomationScriptBaseline(in folder: URL) {
        guard let files = try? FileManager.default.contentsOfDirectory(at: folder, includingPropertiesForKeys: nil) else { return }
        for file in files where file.lastPathComponent != "rules.yaml" && !file.hasDirectoryPath {
            guard let data = try? Data(contentsOf: file) else { continue }
            workspace.automationScriptRevisions[file.path] = AutomationConfiguration.revision(String(decoding: data, as: UTF8.self))
        }
    }

    func currentAutomationRuleSet() -> AutomationRuleSet? {
        guard let text = workspace.automationRulesText else { return nil }
        return try? AutomationConfiguration.decode(text)
    }

    func refreshAutomationChanges() {
        guard let rulesURL = automationRulesURL,
              let diskRules = try? String(contentsOf: rulesURL, encoding: .utf8) else {
            automationPendingChanges = []
            return
        }
        var diskScripts: [String: String] = [:]
        if let folder = automationScriptFolderURL(), let files = try? FileManager.default.contentsOfDirectory(at: folder, includingPropertiesForKeys: nil) {
            for file in files where file.lastPathComponent != "rules.yaml" && !file.hasDirectoryPath {
                if let data = try? Data(contentsOf: file) {
                    diskScripts[file.path] = AutomationConfiguration.revision(String(decoding: data, as: UTF8.self))
                }
            }
        }
        automationPendingChanges = AutomationExternalChanges.detect(
            acknowledgedRulesText: workspace.automationRulesText,
            acknowledgedRulesRevision: workspace.automationRulesRevision,
            diskRulesText: diskRules,
            acknowledgedScripts: workspace.automationScriptRevisions,
            diskScripts: diskScripts,
            acknowledgedRuleSet: currentAutomationRuleSet()
        )
    }

    func acknowledgeAutomationChanges() {
        guard let rulesURL = automationRulesURL,
              let diskRules = try? String(contentsOf: rulesURL, encoding: .utf8) else {
            automationPendingChanges = []; return
        }
        guard automationPendingChanges.allSatisfy(\.isValid) else {
            error = "The externally edited automation rules are invalid. Fix the file, then acknowledge again."
            return
        }
        workspace.automationRulesText = diskRules
        workspace.automationRulesRevision = AutomationConfiguration.revision(diskRules)
        if let folder = automationScriptFolderURL(), let files = try? FileManager.default.contentsOfDirectory(at: folder, includingPropertiesForKeys: nil) {
            for file in files where file.lastPathComponent != "rules.yaml" && !file.hasDirectoryPath {
                if let data = try? Data(contentsOf: file) {
                    workspace.automationScriptRevisions[file.path] = AutomationConfiguration.revision(String(decoding: data, as: UTF8.self))
                }
            }
        }
        persist()
        automationPendingChanges = []
        automationNotice = "Acknowledged the changed automation configuration."
    }

    func openAutomationRulesFile() {
        if let url = automationRulesURL { NSWorkspace.shared.open(url) }
    }

    func openAutomationScript(_ path: String) {
        NSWorkspace.shared.open(URL(fileURLWithPath: path))
    }

    func automationRulesForCurrentCard() -> AutomationRuleSet? { currentAutomationRuleSet() }

    // MARK: - Dispatch

    private func dispatchInboxAutomation(_ item: InboxItem) {
        guard let rules = currentAutomationRuleSet() else { return }
        refreshAutomationChanges()
        let event = AutomationEvent(
            kind: .added,
            cardKey: "inbox:\(item.id.uuidString)",
            columnID: "inbox",
            columnName: "Inbox",
            title: item.title,
            origin: item.origin,
            tags: [],
            linkPlugin: item.reference?.pluginID,
            linkType: item.reference?.pluginID,
            frontMatter: [:]
        )
        let result = AutomationDispatcher.dispatch(
            event: event, rules: rules, pendingChanges: automationPendingChanges,
            activeRuns: workspace.automationRuns,
            t3Launcher: CrowT3Launcher(projects: t3Projects),
            frontMatterUpdater: frontMatterUpdater(),
            workingDirectory: workspace.automationScriptFolderPath
        )
        guard !result.runs.isEmpty else {
            announce("Captured to Inbox · No automation matched.")
            return
        }
        workspace.appendAutomationRuns(result.runs)
        persist()
        let started = result.runs.filter(\.isActive).count
        let skipped = result.runs.filter { $0.state == .skipped }.count
        let failed = result.runs.filter { $0.state == .failed }.count
        automationNotice = "Inbox automation: \(started) started, \(skipped) skipped, \(failed) failed."
        announce(automationNotice ?? "Inbox automation finished.")
    }

    /// A successful filing makes the Inbox Removed event eligible. A failed
    /// destination write never calls this.
    private func dispatchInboxRemoved(_ item: InboxItem) {
        guard let rules = currentAutomationRuleSet() else { return }
        refreshAutomationChanges()
        let event = AutomationEvent(
            kind: .removed,
            cardKey: "inbox:\(item.id.uuidString)",
            columnID: "inbox",
            columnName: "Inbox",
            title: item.title,
            origin: item.origin,
            tags: [],
            linkPlugin: item.reference?.pluginID,
            linkType: item.reference?.pluginID,
            frontMatter: [:]
        )
        let result = AutomationDispatcher.dispatch(
            event: event, rules: rules, pendingChanges: automationPendingChanges,
            activeRuns: workspace.automationRuns,
            t3Launcher: CrowT3Launcher(projects: t3Projects),
            frontMatterUpdater: frontMatterUpdater(),
            workingDirectory: workspace.automationScriptFolderPath
        )
        guard !result.runs.isEmpty else { return }
        workspace.appendAutomationRuns(result.runs)
        persist()
    }

    func automationEvent(cardID: UUID, itemID: Int? = nil, columnID: String, columnName: String, kind: AutomationEventKind, previousColumnID: String? = nil, columnOccurrence: Int = 0, columnOccurrences: Int = 0) -> AutomationEvent? {
        if let itemID, let card = card(id: cardID), let snapshot = card.snapshot {
            let board = KanbanBoard(markdown: snapshot.text)
            guard let item = board.columns.flatMap(\.cards).first(where: { $0.id == itemID }) else { return nil }
            let text = ([item.text] + item.details).joined(separator: "\n")
            let boardPath = card.url.resolvingSymlinksInPath().standardizedFileURL.path
            return AutomationEvent(kind: kind, cardKey: "board:\(boardPath)#\(itemID)", columnID: columnID, columnName: columnName, title: LeaderText.rendered(text), origin: nil, tags: [], linkPlugin: nil, linkType: nil, frontMatter: [:], sourcePath: boardPath, cardText: text, previousColumnID: previousColumnID, columnOccurrence: columnOccurrence, columnOccurrences: columnOccurrences)
        }
        guard let card = card(id: cardID) else { return nil }
        let projection = card.projection
        let front = card.snapshot.map { DocumentParser.frontMatter($0.text) } ?? [:]
        return AutomationEvent(kind: kind, cardKey: "workspace:\(cardID.uuidString)", columnID: columnID, columnName: columnName, title: projection?.title ?? card.url.lastPathComponent, origin: nil, tags: projection?.tags ?? [], linkPlugin: nil, linkType: nil, frontMatter: front)
    }

    func dispatchDestinationAutomation(cardID: UUID, itemID: Int?, columnID: String, columnName: String, kind: AutomationEventKind, previousColumnID: String? = nil, columnOccurrence: Int = 0, columnOccurrences: Int = 0) {
        guard let rules = currentAutomationRuleSet(), let event = automationEvent(cardID: cardID, itemID: itemID, columnID: columnID, columnName: columnName, kind: kind, previousColumnID: previousColumnID, columnOccurrence: columnOccurrence, columnOccurrences: columnOccurrences) else { return }
        refreshAutomationChanges()
        let result = AutomationDispatcher.dispatch(
            event: event, rules: rules, pendingChanges: automationPendingChanges,
            activeRuns: workspace.automationRuns,
            t3Launcher: CrowT3Launcher(projects: t3Projects),
            frontMatterUpdater: frontMatterUpdater(),
            workingDirectory: workspace.automationScriptFolderPath
        )
        guard !result.runs.isEmpty else { return }
        workspace.appendAutomationRuns(result.runs)
        persist()
        automationNotice = "Automation: \(result.runs.filter(\.isActive).count) started, \(result.runs.filter { $0.state == .skipped }.count) skipped, \(result.runs.filter { $0.state == .failed }.count) failed."
    }

    func dispatchWorkspaceMoveAutomation(cardID: UUID, from old: Workflow, to new: Workflow) {
        guard old != new else { return }
        dispatchDestinationAutomation(cardID: cardID, itemID: nil, columnID: "workflow:\(old.rawValue)", columnName: old.label, kind: .removed)
        dispatchDestinationAutomation(cardID: cardID, itemID: nil, columnID: "workflow:\(new.rawValue)", columnName: new.label, kind: .added)
    }

    func markAutomationRunComplete(_ id: UUID) {
        workspace.completeAutomationRun(id)
        persist()
        automationNotice = "Automation task marked complete."
    }

    /// Polls the supported T3 CLI for tracked threads. A terminal status with
    /// no active run clears movement restriction automatically; waiting or
    /// running threads stay tracked. A thread the CLI cannot reach stays
    /// tracked and is reported as unknown rather than silently clearing.
    func refreshAutomationThreads() {
        guard automationTrackingTask == nil else { return }
        let ids = Array(Set(workspace.automationRuns.filter { $0.state == .started }.compactMap(\.threadID)))
        guard !ids.isEmpty else { return }
        guard let executable = T3CLI.discoverExecutable() else {
            // Tracked threads stay active; without a CLI they are unreachable.
            if markUnknownTrackedThreads(ids) { persist() }
            return
        }
        automationTrackingTask = Task { [weak self] in
            let snapshots = await Task.detached(priority: .utility) { () -> [T3CLIThreadSnapshot] in
                let runner = ProcessT3CLIRunner()
                var values: [T3CLIThreadSnapshot] = []
                for id in ids {
                    if case .success(let snapshot) = T3CLI.show(executable: executable, threadID: id, runner: runner) {
                        values.append(snapshot)
                    }
                }
                return values
            }.value
            guard let self else { return }
            self.automationTrackingTask = nil
            let unknown = AutomationTracking.unknownThreadIDs(requested: ids, snapshots: snapshots)
            var settled = false
            for snapshot in snapshots {
                if snapshot.isTerminal {
                    self.workspace.settleTrackedAutomation(threadID: snapshot.threadID, status: snapshot.status, link: snapshot.link)
                    settled = true
                } else {
                    self.workspace.updateTrackedAutomation(threadID: snapshot.threadID, status: snapshot.status, link: snapshot.link)
                }
            }
            let markedUnknown = self.markUnknownTrackedThreads(unknown)
            guard !snapshots.isEmpty || markedUnknown else { return }
            self.persist()
            if settled {
                self.automationNotice = "A tracked T3 run settled."
                self.announce("A tracked T3 run settled.")
            }
        }
    }

    /// Marks started threads as unknown only when their reported status changes,
    /// so an unreachable T3 run stays tracked without rewriting the workspace on
    /// every poll.
    @discardableResult
    private func markUnknownTrackedThreads(_ ids: [String]) -> Bool {
        var changed = false
        for id in ids {
            guard let index = workspace.automationRuns.firstIndex(where: { $0.threadID == id && $0.state == .started }) else { continue }
            if workspace.automationRuns[index].threadStatus != "unknown" {
                workspace.automationRuns[index].threadStatus = "unknown"
                changed = true
            }
        }
        return changed
    }

    /// Active runs attached to the exact card/task. A manual board run is
    /// detached when the board revision captured at launch no longer matches,
    /// so an external edit cannot attach it to a different task, even one with
    /// identical text.
    func activeAutomationRuns(cardID: UUID, itemID: Int? = nil) -> [AutomationRun] {
        guard let key = automationCardKey(cardID: cardID, itemID: itemID),
              let card = card(id: cardID) else { return [] }
        if let itemID {
            guard let item = boardItem(cardID: cardID, itemID: itemID) else { return [] }
            return workspace.attachedRuns(cardKey: key, itemTitle: item.text, cardRevision: card.snapshot?.revision)
        }
        return workspace.attachedRuns(cardKey: key, itemTitle: nil, cardRevision: card.snapshot?.revision)
    }

    func activeManualT3Runs(cardID: UUID, itemID: Int? = nil) -> [AutomationRun] {
        activeAutomationRuns(cardID: cardID, itemID: itemID).filter(\.isManual)
    }

    /// Render-path variant that reuses an already parsed board item instead of
    /// reparsing the board for every visible task.
    func activeManualT3Runs(cardID: UUID, item: KanbanBoard.Item) -> [AutomationRun] {
        guard let key = automationCardKey(cardID: cardID, itemID: item.id) else { return [] }
        return workspace.attachedRuns(
            cardKey: key, itemTitle: item.text, cardRevision: card(id: cardID)?.snapshot?.revision
        ).filter(\.isManual)
    }

    /// Every active manual run recorded for this card, whether or not it is
    /// still attached to a current task. Covers the workspace key and any board
    /// task key for the card's file.
    func trackedManualT3Runs(cardID: UUID) -> [AutomationRun] {
        guard let card = card(id: cardID) else { return [] }
        let workspaceKey = "workspace:\(cardID.uuidString)"
        let boardPath = card.url.resolvingSymlinksInPath().standardizedFileURL.path
        return workspace.automationRuns.filter { run in
            guard run.isManual, run.isActive else { return false }
            if run.cardKey == workspaceKey { return true }
            return ManualT3.boardLocation(of: run.cardKey)?.path == boardPath
        }
    }

    /// Tracked manual board runs that no longer match a current task. They stay
    /// tracked (settlement still applies) but show no in-place indicator, so the
    /// UI must surface them somewhere the user can clear them.
    func detachedManualT3Runs(cardID: UUID) -> [AutomationRun] {
        guard let card = card(id: cardID) else { return [] }
        let workspaceKey = "workspace:\(cardID.uuidString)"
        return trackedManualT3Runs(cardID: cardID).filter { run in
            if run.cardKey == workspaceKey { return false }
            guard let location = ManualT3.boardLocation(of: run.cardKey), let snapshot = card.snapshot else { return true }
            let board = KanbanBoard(markdown: snapshot.text)
            guard let item = board.columns.lazy.flatMap(\.cards).first(where: { $0.id == location.itemID }) else { return true }
            return !(run.cardTitle == item.text && run.cardRevision == snapshot.revision.base64EncodedString())
        }
    }

    /// A focused task shows `true` only when the run is attached to that exact
    /// task. Without a task, any tracked run (including detached board runs) is
    /// reported so the leader can still offer manual completion.
    func hasActiveManualT3(cardID: UUID, itemID: Int? = nil) -> Bool {
        if itemID != nil { return !activeManualT3Runs(cardID: cardID, itemID: itemID).isEmpty }
        return !trackedManualT3Runs(cardID: cardID).isEmpty
    }

    func hasActiveAutomation(cardID: UUID, itemID: Int? = nil) -> Bool {
        !activeAutomationRuns(cardID: cardID, itemID: itemID).isEmpty
    }

    func automationRerunChoices(cardID: UUID, itemID: Int? = nil) -> [AutomationRerunChoice] {
        guard let rules = currentAutomationRuleSet(), let card = card(id: cardID) else { return [] }
        let columnID: String
        let item: KanbanBoard.Item?
        if let itemID {
            let board = card.snapshot.map { KanbanBoard(markdown: $0.text) }
            item = board?.columns.flatMap(\.cards).first(where: { $0.id == itemID })
            let column = board?.columns.first { $0.cards.contains(where: { $0.id == itemID }) }
            columnID = "board:\(card.url.resolvingSymlinksInPath().standardizedFileURL.path)#\(column?.id ?? itemID)"
        } else {
            item = nil
            columnID = "workflow:\(status(card).rawValue)"
        }
        _ = item
        return rules.orderedRules().filter { $0.columnID == columnID && $0.enabled }.map { rule in
            let boardKey = itemID.map { "board:\(card.url.resolvingSymlinksInPath().standardizedFileURL.path)#\($0)" } ?? "workspace:\(cardID.uuidString)"
            let active = workspace.automationRuns.contains { $0.ruleID == rule.id && $0.cardKey == boardKey && $0.isActive }
            return AutomationRerunChoice(id: rule.id, ruleName: rule.name, columnName: rule.columnName ?? rule.columnID, event: .added, disabledReason: active ? "An execution is already active." : nil)
        }
    }

    func rerunAutomation(cardID: UUID, itemID: Int?, ruleID: String) {
        guard let rules = currentAutomationRuleSet(),
              let rule = rules.rules.first(where: { $0.id == ruleID }),
              let event = automationEvent(cardID: cardID, itemID: itemID, columnID: rule.columnID, columnName: rule.columnName ?? rule.columnID, kind: rule.event) else { return }
        refreshAutomationChanges()
        let result = AutomationDispatcher.dispatch(
            event: event, rules: rules, pendingChanges: automationPendingChanges,
            activeRuns: workspace.automationRuns,
            t3Launcher: CrowT3Launcher(projects: t3Projects),
            frontMatterUpdater: frontMatterUpdater(),
            workingDirectory: workspace.automationScriptFolderPath,
            ruleIDs: [ruleID]
        )
        guard !result.runs.isEmpty else {
            automationNotice = "That automation is already active."
            return
        }
        workspace.appendAutomationRuns(result.runs)
        persist()
        let run = result.runs[0]
        automationNotice = run.state == .started ? "Reran \(run.ruleName): started." : "Reran \(run.ruleName): \(run.state.rawValue)\(run.message.map { " — \($0)" } ?? "")."
    }

    static let automationTemplate = """
    # Crow column automations (version 1).
    # A rule binds to a stable column identity: inbox, workflow:<triage|backlog|work|done|archive>,
    # or board:<absolute board path>#<column id>.
    version: 1
    rules:
      - id: build
        name: Build
        column: workflow:work
        event: added
        enabled: false
        match:
          - field: project
            op: present
        required:
          - project
        action:
          type: t3
          projectInput: project
          modelInput: model
          providerInput: provider
        completion: t3Tracked
    """
}
