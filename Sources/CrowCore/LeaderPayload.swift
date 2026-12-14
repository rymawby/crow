import Foundation

public enum T3PayloadKind: String, CaseIterable, Identifiable, Sendable {
    case text, file, link, renderedText
    public var id: String { rawValue }
    public var key: String {
        switch self {
        case .text: return "t"
        case .file: return "f"
        case .link: return "l"
        case .renderedText: return "r"
        }
    }
    public var label: String {
        switch self {
        case .text: return "Text"
        case .file: return "File"
        case .link: return "Link"
        case .renderedText: return "Full rendered text"
        }
    }
}

/// One row in a leader submenu. A row with an `unavailableReason` is visible,
/// informational, and never dispatches.
public struct LeaderChoice: Identifiable, Equatable, Sendable {
    public let id: String
    public let key: String
    public let label: String
    public let detail: String?
    public let value: String?
    public let unavailableReason: String?
    public var isAvailable: Bool { unavailableReason == nil }

    public init(id: String, key: String, label: String, detail: String? = nil, value: String? = nil, unavailableReason: String? = nil) {
        self.id = id
        self.key = key
        self.label = label
        self.detail = detail
        self.value = value
        self.unavailableReason = unavailableReason
    }
}

public struct T3Project: Equatable, Identifiable, Sendable {
    /// Crow's local identity for the catalog entry. It is not necessarily a T3
    /// project id; see `cliTarget`.
    public let id: String
    public let title: String
    /// `owner/name` used by T3 Code's prompt-link project matching.
    public let repository: String?
    /// Optional T3 project id or a path inside the project, used by the
    /// supported `t3 thread start` CLI.
    public let path: String?
    public let provider: String?
    public let model: String?
    /// True only when the catalog supplied a real T3 project id or path. A
    /// synthesized local identity alone cannot target the CLI.
    public let cliTarget: Bool
    public init(id: String, title: String, repository: String?, path: String? = nil, provider: String? = nil, model: String? = nil, cliTarget: Bool? = nil) {
        self.id = id
        self.title = title
        self.repository = repository
        self.path = path
        self.provider = provider
        self.model = model
        self.cliTarget = cliTarget ?? (path?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == false)
    }

    /// `t3 thread start` needs a path or a real T3 project id.
    public var canStartWithCLI: Bool {
        cliTarget && (path?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == false || id.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == false)
    }
    /// T3 prompt links match a repository identity; drafts require it.
    public var canPrepareDraft: Bool { T3DraftLink.isValidRepository(repository) }
}

public enum LeaderText {
    /// Readable text matching what Crow shows for a card: headings and list
    /// markers are simplified, ordinary links keep their label and target, and
    /// an embedded note is expanded only when the caller has already resolved
    /// and authorized it. Remote targets are never fetched.
    public static func rendered(_ markdown: String, embed: (String) -> String? = { _ in nil }) -> String {
        rendered(markdown, embed: embed, depth: 0)
    }

    private static func rendered(_ markdown: String, embed: (String) -> String?, depth: Int) -> String {
        var text = stripFrontMatter(markdown)
        var fenced = false
        var output: [String] = []
        for raw in text.components(separatedBy: .newlines) {
            let trimmed = raw.trimmingCharacters(in: .whitespaces)
            if trimmed.hasPrefix("```") || trimmed.hasPrefix("~~~") {
                fenced.toggle()
                continue
            }
            var line = raw
            if !fenced {
                line = replaceWikiReferences(line, embed: depth < 1 ? embed : { _ in nil }, depth: depth)
                line = simplifyMarkdown(line)
            }
            output.append(trimTrailingWhitespace(line))
        }
        text = output.joined(separator: "\n")
        // Collapse runs of blank lines without touching intentional indentation.
        while text.contains("\n\n\n") { text = text.replacingOccurrences(of: "\n\n\n", with: "\n\n") }
        return text.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private static func stripFrontMatter(_ markdown: String) -> String {
        let normalized = markdown.replacingOccurrences(of: "\r\n", with: "\n").replacingOccurrences(of: "\r", with: "\n")
        guard normalized.hasPrefix("---\n") else { return normalized }
        let remainder = normalized.dropFirst(4)
        guard let closing = remainder.range(of: "\n---") else { return normalized }
        return String(remainder[closing.upperBound...]).trimmingCharacters(in: CharacterSet(charactersIn: "\n"))
    }

    private static func replaceWikiReferences(_ line: String, embed: (String) -> String?, depth: Int) -> String {
        guard let regex = try? NSRegularExpression(pattern: #"!?\[\[[^\]\n]+\]\]"#) else { return line }
        let ns = line as NSString
        var result = line
        for match in regex.matches(in: line, range: NSRange(location: 0, length: ns.length)).reversed() {
            let reference = WikiReference.parse(ns.substring(with: match.range)).first
            let label = reference?.label ?? ""
            var replacement = label
            if let reference, reference.embedded, let body = embed(reference.target) {
                replacement = rendered(body, embed: embed, depth: depth + 1)
            }
            if let range = Range(match.range, in: result) { result.replaceSubrange(range, with: replacement) }
        }
        return result
    }

    private static func simplifyMarkdown(_ line: String) -> String {
        var value = line
        let trimmed = value.trimmingCharacters(in: .whitespaces)
        if trimmed.hasPrefix("#") {
            value = String(trimmed.drop(while: { $0 == "#" })).trimmingCharacters(in: .whitespaces)
        } else if trimmed.hasPrefix(">") {
            value = String(trimmed.drop(while: { $0 == ">" })).trimmingCharacters(in: .whitespaces)
        } else if let range = value.range(of: #"^\s*[-*+] \[[ xX]\] "#, options: .regularExpression) {
            let marker = String(value[range]).contains("[x]") || String(value[range]).contains("[X]") ? "✓ " : "○ "
            value = value.replacingCharacters(in: range, with: marker)
        } else if let range = value.range(of: #"^\s*[-*+] "#, options: .regularExpression) {
            value = value.replacingCharacters(in: range, with: "• ")
        }
        value = value.replacingOccurrences(of: #"!\[([^\]]*)\]\(([^)]+)\)"#, with: "$1 ($2)", options: .regularExpression)
        value = value.replacingOccurrences(of: #"\[([^\]]+)\]\(([^)]+)\)"#, with: "$1 ($2)", options: .regularExpression)
        value = value.replacingOccurrences(of: #"\*\*([^*]+)\*\*"#, with: "$1", options: .regularExpression)
        value = value.replacingOccurrences(of: #"__([^_]+)__"#, with: "$1", options: .regularExpression)
        value = value.replacingOccurrences(of: #"\*([^*]+)\*"#, with: "$1", options: .regularExpression)
        value = value.replacingOccurrences(of: #"(?<![A-Za-z0-9])_([^_]+)_(?![A-Za-z0-9])"#, with: "$1", options: .regularExpression)
        value = value.replacingOccurrences(of: #"`([^`]+)`"#, with: "$1", options: .regularExpression)
        value = value.replacingOccurrences(of: #"\s+\^[A-Za-z0-9-]+$"#, with: "", options: .regularExpression)
        return value
    }

    private static func trimTrailingWhitespace(_ line: String) -> String {
        var value = line
        while value.last?.isWhitespace == true { value.removeLast() }
        return value
    }
}

public enum LeaderPayload {
    /// Ordered link choices. A link is offered only when it can resolve to the
    /// labeled target, so nil or malformed targets are omitted rather than shown
    /// as dead rows.
    public static func links(sourceURL: URL?, fileURL: URL?, obsidianURL: URL?, fileLabel: String = "Source file", linkedNotes: [LeaderChoice] = []) -> [LeaderChoice] {
        var values: [(id: String, label: String, detail: String?, value: String)] = []
        if let sourceURL, sourceURL.scheme != nil {
            values.append(("source", "Original source", sourceURL.absoluteString, sourceURL.absoluteString))
        }
        if let fileURL {
            values.append(("file", fileLabel, fileURL.path, fileURL.absoluteString))
        }
        if let obsidianURL, obsidianURL.scheme != nil {
            values.append(("obsidian", "Obsidian location", obsidianURL.absoluteString, obsidianURL.absoluteString))
        }
        for note in linkedNotes {
            guard let value = note.value else { continue }
            values.append((note.id, note.label, note.detail, value))
        }
        return values.enumerated().map { index, item in
            LeaderChoice(id: item.id, key: String(index + 1), label: item.label, detail: item.detail, value: item.value)
        }
    }

    public static func choices(hasText: Bool, hasRenderedText: Bool, links: [LeaderChoice]) -> [LeaderChoice] {
        var choices: [LeaderChoice] = []
        if hasText {
            choices.append(LeaderChoice(
                id: T3PayloadKind.text.id,
                key: T3PayloadKind.text.key,
                label: T3PayloadKind.text.label,
                detail: "Raw Markdown inside the selected card"
            ))
        }
        if !links.isEmpty {
            choices.append(LeaderChoice(
                id: T3PayloadKind.link.id,
                key: T3PayloadKind.link.key,
                label: T3PayloadKind.link.label,
                detail: "Choose a link"
            ))
        }
        if hasRenderedText {
            choices.append(LeaderChoice(
                id: T3PayloadKind.renderedText.id,
                key: T3PayloadKind.renderedText.key,
                label: T3PayloadKind.renderedText.label,
                detail: "Readable text shown for the card, including resolved embeds"
            ))
        }
        return choices
    }

    public static func projectChoices(_ projects: [T3Project], mode: T3HandoffMode? = nil) -> [LeaderChoice] {
        let eligible = projects.filter { project in
            switch mode {
            case .startAndTrack?: return project.canStartWithCLI
            case .prepareDraft?: return project.canPrepareDraft
            case nil: return project.canPrepareDraft
            }
        }
        return eligible.enumerated().map { index, project in
            let detail: String
            if mode == .startAndTrack {
                detail = "T3 project · \(project.path ?? project.id)"
            } else {
                detail = project.repository.map { "T3 project · \($0)" } ?? "T3 project"
            }
            return LeaderChoice(
                id: project.id,
                key: String(index + 1),
                label: project.title,
                detail: detail
            )
        }
    }
}
