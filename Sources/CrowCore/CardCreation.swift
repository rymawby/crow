import Foundation

/// Errors shared by the New Card flows. UI code maps these to inline messages
/// while preserving the draft.
public enum CardCreationError: Error, LocalizedError, Equatable {
    case notImplemented
    case emptyText
    case emptyTitle
    case invalidTitle(String)
    case requiresName(proposed: String)
    case requiresCaptureFolder
    case unsafeLinkPath
    case noCreationRoot
    case rejected(String)
    case partiallySaved(message: String, noteURL: URL)

    public var errorDescription: String? {
        switch self {
        case .notImplemented: return "Card creation is not implemented."
        case .emptyText: return "Enter some card text first."
        case .emptyTitle: return "Enter a note title first."
        case .invalidTitle(let reason): return reason
        case .requiresName(let proposed): return "That name is already used. Use “\(proposed)” or revise the title."
        case .requiresCaptureFolder: return "Choose a capture folder before saving this card."
        case .unsafeLinkPath: return "That link points outside the authorized folder."
        case .noCreationRoot: return "No authorized folder is available for the new note."
        case .rejected(let message): return message
        case .partiallySaved(let message, let url): return "\(message) The note was saved at \(url.path)."
        }
    }
}

/// Pure naming and collision rules for new Markdown notes.
public enum CardNaming {
    public static func validateTitle(_ raw: String) throws -> String {
        let value = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !value.isEmpty else { throw CardCreationError.emptyTitle }
        guard !value.contains("\n"), !value.contains("\r") else {
            throw CardCreationError.invalidTitle("Use a single-line title.")
        }
        guard !value.contains("/"), !value.contains("\\"), !value.contains(":"), !value.contains("\0") else {
            throw CardCreationError.invalidTitle("Titles cannot contain path separators.")
        }
        guard value != ".", value != ".." else {
            throw CardCreationError.invalidTitle("Choose a normal file name.")
        }
        return value
    }

    /// A safe filename derived from quick-capture text. The authored text is
    /// preserved separately; only the filename is normalized.
    public static func safeFilename(from text: String) -> String {
        var first = (text.components(separatedBy: .newlines).first ?? text)
            .trimmingCharacters(in: .whitespacesAndNewlines)
        while first.hasPrefix("#") {
            first.removeFirst()
            first = first.trimmingCharacters(in: .whitespaces)
        }
        for marker in ["- [ ] ", "- [x] ", "- [X] ", "- ", "* ", "+ ", "> "] where first.hasPrefix(marker) {
            first = String(first.dropFirst(marker.count)).trimmingCharacters(in: .whitespaces)
            break
        }
        let invalid = CharacterSet(charactersIn: "/\\:*?\"<>|\0")
        first = first.components(separatedBy: invalid).joined(separator: "-")
        first = first.trimmingCharacters(in: CharacterSet.whitespacesAndNewlines.union(CharacterSet(charactersIn: ".")))
        if first.count > 100 { first = String(first.prefix(100)).trimmingCharacters(in: .whitespaces) }
        return first.isEmpty ? "Untitled" : first
    }

    public static func availableName(_ base: String, in directory: URL, fileExists: (URL) -> Bool = { FileManager.default.fileExists(atPath: $0.path) }) -> String {
        var name = base
        if name.lowercased().hasSuffix(".md") { name = String(name.dropLast(3)) }
        if !fileExists(directory.appendingPathComponent(name + ".md")) { return name }
        var index = 2
        while fileExists(directory.appendingPathComponent("\(name) \(index).md")) { index += 1 }
        return "\(name) \(index)"
    }

    public static func availableURL(_ base: String, in directory: URL, fileExists: (URL) -> Bool = { FileManager.default.fileExists(atPath: $0.path) }) -> URL {
        let name = availableName(base, in: directory, fileExists: fileExists)
        return directory.appendingPathComponent(name + ".md")
    }
}

/// Safe creation of missing wiki-link targets.
public enum WikiTargetCreation {
    public static func fileURL(for reference: WikiReference, root: URL) throws -> URL {
        let raw = (reference.target.removingPercentEncoding ?? reference.target).trimmingCharacters(in: .whitespacesAndNewlines)
        guard !raw.isEmpty else { throw CardCreationError.unsafeLinkPath }
        guard !raw.hasPrefix("/"), !raw.hasPrefix("~"), !raw.contains("\\"), !raw.contains("\0") else {
            throw CardCreationError.unsafeLinkPath
        }
        if let scheme = URL(string: raw)?.scheme, !scheme.isEmpty, !raw.hasPrefix("//") { throw CardCreationError.unsafeLinkPath }
        let components = raw.split(separator: "/", omittingEmptySubsequences: false).map(String.init)
        guard !components.isEmpty,
              components.allSatisfy({ !$0.isEmpty && $0 != "." && $0 != ".." }) else {
            throw CardCreationError.unsafeLinkPath
        }
        let root = root.resolvingSymlinksInPath().standardizedFileURL
        var target = root
        for (index, component) in components.enumerated() {
            let isLast = index == components.count - 1
            let name = isLast && !component.lowercased().hasSuffix(".md") ? component + ".md" : component
            target.appendPathComponent(name)
        }
        let standardized = target.standardizedFileURL
        guard standardized.path.hasPrefix(root.path + "/") else { throw CardCreationError.unsafeLinkPath }
        try validateContainment(standardized, root: root)
        return standardized
    }

    public static func create(reference: WikiReference, root: URL) throws -> (url: URL, created: Bool) {
        let root = root.resolvingSymlinksInPath().standardizedFileURL
        let url = try fileURL(for: reference, root: root)
        let access = root.startAccessingSecurityScopedResource()
        defer { if access { root.stopAccessingSecurityScopedResource() } }
        try validateContainment(url, root: root)
        try FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
        try validateContainment(url, root: root)
        return (url, try FileRepository.create(text: "", at: url))
    }

    /// Existing ancestors must not resolve, through a symlink, outside the
    /// authorized root before a new target is created.
    private static func validateContainment(_ target: URL, root: URL) throws {
        var ancestor = target
        while !FileManager.default.fileExists(atPath: ancestor.path), ancestor.path != root.path {
            ancestor.deleteLastPathComponent()
        }
        let resolved = ancestor.resolvingSymlinksInPath().standardizedFileURL
        guard resolved.path == root.path || resolved.path.hasPrefix(root.path + "/") else {
            throw CardCreationError.unsafeLinkPath
        }
        if FileManager.default.fileExists(atPath: target.path) {
            let resolvedTarget = target.resolvingSymlinksInPath().standardizedFileURL
            guard resolvedTarget.path.hasPrefix(root.path + "/") else { throw CardCreationError.unsafeLinkPath }
        }
    }
}
