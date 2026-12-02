import Foundation
import Yams

/// Detection for files that Obsidian Kanban owns. The marker must be a
/// top-of-file YAML frontmatter key; headings alone never qualify.
public enum KanbanMarker {    /// Matches the upstream `basicFrontmatter` used when Kanban creates a board.
    public static let newBoardContents = "---\n\nkanban-plugin: board\n\n---\n\n"

    public static func isBoard(markdown: String) -> Bool {
        guard let value = pluginValue(in: markdown) else { return false }
        return ["board", "basic"].contains(value.lowercased())
    }

    public static func pluginValue(in markdown: String) -> String? {
        let text = markdown.hasPrefix("\u{FEFF}") ? String(markdown.dropFirst()) : markdown
        let normalized = text.replacingOccurrences(of: "\r\n", with: "\n").replacingOccurrences(of: "\r", with: "\n")
        let lines = normalized.split(separator: "\n", omittingEmptySubsequences: false).map(String.init)
        guard let first = lines.first, first.trimmingCharacters(in: .whitespaces) == "---" else { return nil }
        var body: [String] = []
        for line in lines.dropFirst() {
            if line.trimmingCharacters(in: .whitespaces) == "---" {
                guard let loaded = try? Yams.load(yaml: body.joined(separator: "\n")),
                      let yaml = loaded as? [String: Any] else { return nil }
                return yaml["kanban-plugin"] as? String
            }
            body.append(line)
        }
        return nil
    }
}

/// A marker-bearing standalone board found in one of Crow's authorized sources.
public struct DiscoveredBoard: Identifiable, Sendable, Equatable {
    public let url: URL
    public let name: String
    /// Vault-relative folder or parent path, shown only when names collide.
    public let detail: String

    public var id: String { url.resolvingSymlinksInPath().standardizedFileURL.path }

    public init(url: URL, name: String, detail: String) {
        self.url = url
        self.name = name
        self.detail = detail
    }
}

public enum BoardWriteError: LocalizedError, Equatable {
    case destinationExists
    case changed
    case notABoard

    public var errorDescription: String? {
        switch self {
        case .destinationExists: return "A file already exists at that location. Confirm replacement to continue."
        case .changed: return "The destination changed after confirmation. The newer contents were kept; review and try again."
        case .notABoard: return "That file does not contain the Obsidian Kanban marker."
        }
    }
}
