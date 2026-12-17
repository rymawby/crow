import Foundation
import CrowCore

extension CrowStore {
    /// The safe front matter updater boundary used by column automations.
    /// It resolves links only through authorized vaults and writes through
    /// Crow's coordinated, revision-checked save after lock and draft checks.
    func frontMatterUpdater() -> FrontMatterUpdater {
        return { [weak self] request in
            guard let self else {
                return FrontMatterUpdateResult(succeeded: false, message: "The automation host is unavailable; nothing was written.")
            }
            return self.updateLinkedNoteFrontMatter(request)
        }
    }

    private func authorizedLinkCandidates() -> (candidates: [URL], roots: [URL]) {
        var roots: [URL] = []
        var candidates: [URL] = []
        var seen = Set<String>()
        func add(_ raw: URL) {
            let url = raw.resolvingSymlinksInPath().standardizedFileURL
            guard url.pathExtension.lowercased() == "md" else { return }
            guard (try? url.resourceValues(forKeys: [.isRegularFileKey]).isRegularFile) == true else { return }
            guard seen.insert(url.path).inserted else { return }
            candidates.append(url)
        }
        for vault in workspace.vaults {
            var root = URL(fileURLWithPath: vault.path)
            var stale = false
            if let resolved = try? URL(resolvingBookmarkData: vault.bookmark, options: [.withSecurityScope, .withoutUI], relativeTo: nil, bookmarkDataIsStale: &stale) {
                root = resolved
            }
            let canonicalRoot = root.resolvingSymlinksInPath().standardizedFileURL
            roots.append(canonicalRoot)
            let access = root.startAccessingSecurityScopedResource()
            if let files = try? VaultIndex.markdownFiles(in: root) {
                for file in files { add(file) }
            }
            if access { root.stopAccessingSecurityScopedResource() }
        }
        for file in workspace.files { add(url(for: file)) }
        for card in allCards { add(card.url) }
        return (candidates, roots)
    }

    private func withOwningVaultAccess<T>(_ target: URL, _ body: () throws -> T) rethrows -> T {
        let canonical = target.resolvingSymlinksInPath().standardizedFileURL
        for vault in workspace.vaults {
            var root = URL(fileURLWithPath: vault.path)
            var stale = false
            if let resolved = try? URL(resolvingBookmarkData: vault.bookmark, options: [.withSecurityScope, .withoutUI], relativeTo: nil, bookmarkDataIsStale: &stale) {
                root = resolved
            }
            let canonicalRoot = root.resolvingSymlinksInPath().standardizedFileURL
            if canonical.path.hasPrefix(canonicalRoot.path + "/") {
                let access = root.startAccessingSecurityScopedResource()
                defer { if access { root.stopAccessingSecurityScopedResource() } }
                return try body()
            }
        }
        return try body()
    }

    private func activeLock(for target: URL) -> FileLock? {
        let canonical = target.resolvingSymlinksInPath().standardizedFileURL.path
        return fixtureLocks.first { URL(fileURLWithPath: $0.path).resolvingSymlinksInPath().standardizedFileURL.path == canonical }
    }

    private func dirtyDraftKind(for target: URL) -> String? {
        let canonical = target.resolvingSymlinksInPath().standardizedFileURL.path
        if editing, dirty, let id = focused ?? selected, let card = card(id: id),
           card.url.resolvingSymlinksInPath().standardizedFileURL.path == canonical {
            return "editor"
        }
        for (agentTarget, draft) in agentDrafts where draft.dirty {
            if let card = allCards.first(where: { $0.id == agentTarget.cardID }),
               card.url.resolvingSymlinksInPath().standardizedFileURL.path == canonical {
                return "agent"
            }
            if let card = card(id: agentTarget.cardID),
               card.url.resolvingSymlinksInPath().standardizedFileURL.path == canonical {
                return "agent"
            }
        }
        return nil
    }

    private func fail(_ message: String) -> FrontMatterUpdateResult {
        FrontMatterUpdateResult(succeeded: false, message: message)
    }

    private func resolveCardLink(_ link: CardNoteLink, sourcePath: String) -> (url: URL?, message: String?) {
        let sourceURL = URL(fileURLWithPath: sourcePath).resolvingSymlinksInPath().standardizedFileURL
        let (candidates, roots) = authorizedLinkCandidates()
        let candidatePaths = Set(candidates.map(\.path))
        switch link {
        case .wiki(let reference):
            let rawTarget = reference.target
            if rawTarget.isEmpty {
                return (nil, "The card's wiki link points at the board file itself; the board is not modified by this action.")
            }
            let decoded = rawTarget.removingPercentEncoding ?? rawTarget
            let ext = URL(fileURLWithPath: decoded).pathExtension
            if !ext.isEmpty, ext.lowercased() != "md" {
                return (nil, "The first linked target is non-Markdown: [[\(rawTarget)]].")
            }
            let index = WikiIndex(candidates: candidates, vaultRoots: roots)
            switch index.resolve(reference, from: sourceURL) {
            case .found(let position):
                let target = candidates[position].resolvingSymlinksInPath().standardizedFileURL
                if target.path == sourceURL.path {
                    return (nil, "The card's wiki link points at the board file itself; the board is not modified by this action.")
                }
                return (target, nil)
            case .ambiguous:
                return (nil, "The first linked note is ambiguous: [[\(rawTarget)]]. Use a path-qualified link or resolve the duplicate.")
            case .missing:
                return (nil, "The first linked note is missing: [[\(rawTarget)]].")
            }
        case .markdown(let target):
            var raw = target.trimmingCharacters(in: .whitespacesAndNewlines)
            if raw.isEmpty {
                return (nil, "The card's Markdown link has no target; nothing was written.")
            }
            let lower = raw.lowercased()
            if raw.contains("://") || lower.hasPrefix("mailto:") || lower.hasPrefix("obsidian:") {
                if lower.hasPrefix("file:") {
                    guard let parsed = URL(string: raw), !parsed.path.isEmpty else {
                        return (nil, "The first linked target is not a supported Markdown note target: \(raw).")
                    }
                    raw = parsed.path
                } else {
                    return (nil, "The first linked target is a non-Markdown external URL: \(raw).")
                }
            }
            if let hash = raw.firstIndex(of: "#") {
                raw = String(raw[..<hash])
            }
            if raw.isEmpty {
                return (nil, "The card's Markdown link points at the board file itself; the board is not modified by this action.")
            }
            let decoded = raw.removingPercentEncoding ?? raw
            if URL(fileURLWithPath: decoded).pathExtension.lowercased() != "md" {
                return (nil, "The first linked target is non-Markdown: \(target).")
            }
            let resolved: URL
            if decoded.hasPrefix("/") {
                resolved = URL(fileURLWithPath: decoded)
            } else {
                resolved = URL(fileURLWithPath: decoded, relativeTo: sourceURL.deletingLastPathComponent())
            }
            let canonical = resolved.resolvingSymlinksInPath().standardizedFileURL
            var authorized = candidatePaths.contains(canonical.path)
            if !authorized {
                for root in roots where canonical.path.hasPrefix(root.path + "/") {
                    authorized = true
                    break
                }
            }
            if !authorized {
                return (nil, "The first linked note is outside Crow's authorized vaults: \(target).")
            }
            if canonical.path == sourceURL.path {
                return (nil, "The card's Markdown link points at the board file itself; the board is not modified by this action.")
            }
            var isDirectory: ObjCBool = false
            if !FileManager.default.fileExists(atPath: canonical.path, isDirectory: &isDirectory) {
                return (nil, "The first linked note is missing: \(target).")
            }
            if isDirectory.boolValue {
                return (nil, "The first linked target is non-Markdown: \(target).")
            }
            return (canonical, nil)
        }
    }

    private func updateLinkedNoteFrontMatter(_ request: FrontMatterUpdateRequest) -> FrontMatterUpdateResult {
        guard !request.property.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            return fail("The front matter automation has no configured property; nothing was written.")
        }
        guard !request.sourcePath.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            return fail("The card has no source board path, so its linked note could not be resolved; nothing was written.")
        }
        guard let link = CardNoteLinkParser.first(in: request.cardText) else {
            return fail("The card has no Markdown or wiki note link; nothing was written.")
        }
        let (resolved, resolutionMessage) = resolveCardLink(link, sourcePath: request.sourcePath)
        if let resolutionMessage { return fail(resolutionMessage) }
        guard let target = resolved else { return fail("The first linked note could not be resolved; nothing was written.") }

        var isDirectory: ObjCBool = false
        guard FileManager.default.fileExists(atPath: target.path, isDirectory: &isDirectory), !isDirectory.boolValue,
              target.pathExtension.lowercased() == "md" else {
            return fail("The first linked note is missing or inaccessible: \(target.lastPathComponent).")
        }
        guard refreshLocks() else {
            return fail("The linked note's lock state could not be checked; nothing was written: \(lockProviderError ?? "unknown error")")
        }
        if let lock = activeLock(for: target) {
            return fail("The linked note is locked by \(lock.owner); nothing was written.")
        }
        if let draft = dirtyDraftKind(for: target) {
            return fail("The linked note has an unsaved \(draft) draft; save or discard it before the automation updates the note.")
        }

        let snapshot: FileSnapshot
        do {
            snapshot = try withOwningVaultAccess(target) { try FileRepository.read(target) }
        } catch {
            return fail("The first linked note is missing or inaccessible: \(error.localizedDescription)")
        }
        let update: (text: String, changed: Bool)
        do {
            update = try FrontMatterDocument.setScalar(snapshot.text, key: request.property, value: request.value)
        } catch {
            let reason = (error as? LocalizedError)?.errorDescription ?? error.localizedDescription
            return fail("The linked note's front matter could not be updated: \(reason). Nothing was written.")
        }
        let name = target.lastPathComponent
        if !update.changed {
            return FrontMatterUpdateResult(
                succeeded: true, changed: false,
                message: "\(name) already has \(request.property): \(request.value).",
                targetPath: target.path
            )
        }
        guard refreshLocks() else {
            return fail("The linked note's lock state could not be checked before saving; nothing was written: \(lockProviderError ?? "unknown error")")
        }
        if let lock = activeLock(for: target) {
            return fail("The linked note is locked by \(lock.owner); nothing was written.")
        }
        do {
            let saved = try withOwningVaultAccess(target) {
                try FileRepository.save(update.text, to: target, expected: snapshot.revision)
            }
            if let existing = allCards.first(where: { FileRepository.sameFile($0.url, target) }) {
                updateSnapshot(saved, for: existing)
            }
            return FrontMatterUpdateResult(
                succeeded: true, changed: true,
                message: "Updated \(request.property) in \(name).",
                targetPath: target.path
            )
        } catch FileError.changed {
            return fail("The linked note changed on disk; nothing was overwritten.")
        } catch {
            return fail("The linked note could not be saved: \(error.localizedDescription)")
        }
    }

    /// Dispatches the committed Added event after a new card's durable save.
    /// Failed and cancelled creations never reach this method.
    func dispatchCreatedCardAutomation(destination: CardDestination, outcome: CardCreationOutcome) {
        switch destination {
        case .board(let cardID, let columnID, _):
            guard let card = card(id: cardID), let snapshot = card.snapshot, outcome.itemID != nil else { return }
            let boardPath = card.url.resolvingSymlinksInPath().standardizedFileURL.path
            let board = KanbanBoard(markdown: snapshot.text)
            let title = board.columns.first(where: { $0.id == columnID })?.title ?? ""
            dispatchDestinationAutomation(cardID: cardID, itemID: outcome.itemID, columnID: "board:\(boardPath)#\(columnID)", columnName: title, kind: .added)
        case .workspace(let status):
            dispatchDestinationAutomation(cardID: outcome.cardID, itemID: nil, columnID: "workflow:\(status.rawValue)", columnName: status.label, kind: .added)
        }
    }
}
