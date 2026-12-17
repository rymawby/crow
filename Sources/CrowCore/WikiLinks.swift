import Foundation

public struct WikiReference: Equatable, Sendable {
    public let target: String
    public let fragment: String?
    public let label: String
    public let embedded: Bool

    public init(target: String, fragment: String?, label: String, embedded: Bool) {
        self.target = target
        self.fragment = fragment
        self.label = label
        self.embedded = embedded
    }

    public static func parse(_ text: String) -> [WikiReference] {
        guard let regex = try? NSRegularExpression(pattern: #"(!)?\[\[([^\]\n]+)\]\]"#) else { return [] }
        let ns = text as NSString
        return regex.matches(in: text, range: NSRange(location: 0, length: ns.length)).map { match in
            let body = ns.substring(with: match.range(at: 2))
            let pieces = body.split(separator: "|", maxSplits: 1, omittingEmptySubsequences: false).map(String.init)
            let address = pieces[0].split(separator: "#", maxSplits: 1, omittingEmptySubsequences: false).map(String.init)
            return WikiReference(target: address[0], fragment: address.count > 1 ? address[1] : nil, label: pieces.count > 1 ? pieces[1] : (address[0].isEmpty && address.count > 1 ? address[1] : address[0]), embedded: match.range(at: 1).location != NSNotFound)
        }
    }
}

public enum WikiResolution: Equatable {
    case found(Int)
    case missing
    case ambiguous
}

public enum WikiResolver {
    /// Resolves among the caller’s authorized workspace and vault candidates.
    public static func resolve(_ reference: WikiReference, from current: URL, candidates: [URL]) -> WikiResolution {
        if reference.target.isEmpty { return candidates.firstIndex(where: { $0.standardizedFileURL == current.standardizedFileURL }).map(WikiResolution.found) ?? .missing }
        let target = reference.target.removingPercentEncoding ?? reference.target
        let normalized = (target as NSString).deletingPathExtension.lowercased()
        let pathTarget = normalized.contains("/")
        let matches = candidates.enumerated().filter { _, url in
            let path = url.deletingPathExtension().standardizedFileURL.path.lowercased()
            if pathTarget { return path.hasSuffix("/" + normalized) || path == normalized }
            return url.deletingPathExtension().lastPathComponent.lowercased() == normalized
        }
        if matches.count == 1 { return .found(matches[0].offset) }
        return matches.isEmpty ? .missing : .ambiguous
    }

    public static func resolve(_ reference: WikiReference, from current: URL, candidates: [URL], vaultRoots: [URL]) -> WikiResolution {
        let path = current.resolvingSymlinksInPath().standardizedFileURL.path
        let root = vaultRoots.map { $0.resolvingSymlinksInPath().standardizedFileURL.path }.filter { path.hasPrefix($0 + "/") }.max { $0.count < $1.count }
        if let root {
            let indices = candidates.indices.filter { candidates[$0].resolvingSymlinksInPath().standardizedFileURL.path.hasPrefix(root + "/") }
            switch resolve(reference, from: current, candidates: indices.map { candidates[$0] }) {
            case .found(let index): return .found(indices[index])
            case .ambiguous: return .ambiguous
            case .missing: break
            }
        }
        return resolve(reference, from: current, candidates: candidates)
    }

    /// Extracts a heading section or Obsidian block from an authorized snapshot.
    public static func excerpt(_ fragment: String?, markdown: String) -> String? {
        guard let fragment, !fragment.isEmpty else { return markdown }
        let lines = markdown.components(separatedBy: .newlines)
        if fragment.hasPrefix("^") {
            let marker = " " + fragment
            guard let line = lines.first(where: { $0.trimmingCharacters(in: .whitespaces).hasSuffix(marker) }) else { return nil }
            return String(line.dropLast(marker.count)).trimmingCharacters(in: .whitespaces)
        }
        guard let start = lines.firstIndex(where: { line in
            let trimmed = line.trimmingCharacters(in: .whitespaces)
            return trimmed.hasPrefix("#") && trimmed.drop(while: { $0 == "#" }).trimmingCharacters(in: .whitespaces).localizedCaseInsensitiveCompare(fragment) == .orderedSame
        }) else { return nil }
        let level = lines[start].prefix(while: { $0 == "#" }).count
        var end = start + 1
        while end < lines.count {
            let count = lines[end].prefix(while: { $0 == "#" }).count
            if count > 0 && count <= level && lines[end].dropFirst(count).hasPrefix(" ") { break }
            end += 1
        }
        return lines[start..<end].joined(separator: "\n")
    }
}

/// Prepared lookup for repeated links on a board. Construction is linear in the
/// number of paths; resolving a link does not traverse the vault or stat files.
public struct WikiIndex {
    private let candidates: [URL]
    private let roots: [String]
    private var names: [String: [Int]] = [:]
    private var suffixes: [String: [Int]] = [:]

    public init(candidates: [URL], vaultRoots: [URL]) {
        self.candidates = candidates.map { $0.resolvingSymlinksInPath().standardizedFileURL }
        self.roots = vaultRoots.map { $0.resolvingSymlinksInPath().standardizedFileURL.path }
        for (index, url) in self.candidates.enumerated() {
            let path = url.deletingPathExtension().path.lowercased()
            names[url.deletingPathExtension().lastPathComponent.lowercased(), default: []].append(index)
            let parts = path.split(separator: "/")
            for start in parts.indices { suffixes[parts[start...].joined(separator: "/"), default: []].append(index) }
        }
    }

    public func resolve(_ reference: WikiReference, from current: URL) -> WikiResolution {
        let currentPath = current.resolvingSymlinksInPath().standardizedFileURL.path
        if reference.target.isEmpty {
            return candidates.firstIndex(where: { $0.path == currentPath }).map(WikiResolution.found) ?? .missing
        }
        let target = reference.target.removingPercentEncoding ?? reference.target
        let normalized = (target as NSString).deletingPathExtension.lowercased().trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        let matches = normalized.contains("/") ? (suffixes[normalized] ?? []) : (names[normalized] ?? [])
        let root = roots.filter { currentPath.hasPrefix($0 + "/") }.max { $0.count < $1.count }
        if let root {
            let local = matches.filter { candidates[$0].path.hasPrefix(root + "/") }
            if local.count == 1 { return .found(local[0]) }
            if local.count > 1 { return .ambiguous }
        }
        if matches.count == 1 { return .found(matches[0]) }
        return matches.isEmpty ? .missing : .ambiguous
    }
}
