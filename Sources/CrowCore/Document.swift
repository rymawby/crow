import Foundation
import Yams

public enum Workflow: String, Codable, CaseIterable, Identifiable, Sendable {
    case triage, backlog, work, done, archive
    public var id: String { rawValue }
    public var label: String { rawValue.capitalized }
}

public struct Projection: Equatable, Sendable {
    public var title: String
    public var preview: String
    public var project: String?
    public var source: String
    public var sourceURL: URL?
    public var tags: [String]
    public var workflow: Workflow
    public var warnings: [String]
}

public enum DocumentParser {
    private static func tagSearchText(_ line: String) -> String {
        let chars = Array(line)
        var output = ""
        var index = 0
        while index < chars.count {
            if chars[index] == "\\", index + 1 < chars.count {
                output.append(chars[index]); output.append(chars[index + 1]); index += 2; continue
            }
            if chars[index] == "`" {
                var end = index
                while end < chars.count && chars[end] == "`" { end += 1 }
                let length = end - index
                var cursor = end
                var closing: Int?
                while cursor < chars.count {
                    if chars[cursor] != "`" { cursor += 1; continue }
                    var runEnd = cursor
                    while runEnd < chars.count && chars[runEnd] == "`" { runEnd += 1 }
                    if runEnd - cursor == length { closing = runEnd; break }
                    cursor = runEnd
                }
                if let closing { output.append(" "); index = closing; continue }
            }
            if chars[index] == "]", index + 1 < chars.count, chars[index + 1] == "(" {
                var cursor = index + 2, depth = 1
                while cursor < chars.count && depth > 0 {
                    if chars[cursor] == "\\", cursor + 1 < chars.count { cursor += 2; continue }
                    if chars[cursor] == "(" { depth += 1 }
                    if chars[cursor] == ")" { depth -= 1 }
                    cursor += 1
                }
                if depth == 0 { output.append("]"); index = cursor; continue }
            }
            output.append(chars[index]); index += 1
        }
        return output
    }
    /// Scalar front-matter values used by deterministic automation bindings.
    /// Unknown, nested and non-string values are ignored.
    public static func frontMatter(_ text: String) -> [String: String] {
        let lines = text.replacingOccurrences(of: "\r\n", with: "\n").replacingOccurrences(of: "\r", with: "\n").components(separatedBy: "\n")
        guard lines.first?.trimmingCharacters(in: .whitespaces) == "---",
              let end = lines.dropFirst().firstIndex(where: { $0.trimmingCharacters(in: .whitespaces) == "---" }) else { return [:] }
        let yaml = lines[1..<end].joined(separator: "\n")
        guard let root = try? Yams.compose(yaml: yaml), let mapping = root.mapping, root.tag == Tag(.map) else { return [:] }
        var values: [String: String] = [:]
        for (key, value) in mapping {
            guard key.tag == Tag(.str), let name = key.scalar?.string,
                  value.tag == Tag(.str), let raw = value.scalar?.string else { continue }
            let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty { values[name] = trimmed }
        }
        return values
    }

    public static func parse(_ text: String, filename: String) -> Projection {        let lines = text.replacingOccurrences(of: "\r\n", with: "\n").replacingOccurrences(of: "\r", with: "\n").components(separatedBy: "\n")
        var body = lines
        var fields: [String: Node] = [:]
        var warnings: [String] = []
        if lines.first?.trimmingCharacters(in: .whitespaces) == "---" {
            if let end = lines.dropFirst().firstIndex(where: { $0.trimmingCharacters(in: .whitespaces) == "---" }) {
                let yaml = lines[1..<end].joined(separator: "\n")
                do {
                    if let root = try Yams.compose(yaml: yaml), let mapping = root.mapping, root.tag == Tag(.map) {
                        for (key, value) in mapping {
                            guard key.tag == Tag(.str), let name = key.scalar?.string else { warnings.append("Front matter contains a non-string key."); continue }
                            fields[name] = value
                        }
                    } else if !yaml.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { warnings.append("Front matter must be a mapping.") }
                } catch { warnings.append("Malformed front matter: \(error.localizedDescription)") }
                body = Array(lines.dropFirst(end + 1))
            } else { warnings.append("Front matter has no closing delimiter.") }
        }
        func string(_ key: String) -> String? {
            guard let value = fields[key] else { return nil }
            guard value.tag == Tag(.str), let raw = value.scalar?.string else { warnings.append("Invalid \(key) metadata."); return nil }
            let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            return trimmed.isEmpty ? nil : trimmed
        }
        let explicitTitle = string("title")
        let summary = string("summary")
        let project = string("project")
        let source = string("source") ?? "markdown"
        let status = string("status")
        let workflow = status.flatMap { Workflow(rawValue: $0.lowercased()) } ?? .triage
        if let status, Workflow(rawValue: status.lowercased()) == nil { warnings.append("Unknown status: \(status)") }
        var url: URL?
        if let raw = string("source_url") {
            if let candidate = URL(string: raw), ["http", "https"].contains(candidate.scheme?.lowercased() ?? ""), candidate.host != nil { url = candidate }
            else { warnings.append("Invalid source URL.") }
        }
        var tags: [String] = []
        if let value = fields["tags"] {
            if value.tag == Tag(.seq), let list = value.sequence, list.allSatisfy({ $0.tag == Tag(.str) && $0.scalar != nil }) { tags = list.compactMap { $0.scalar?.string } }
            else { warnings.append("Tags must be an array of strings.") }
        }
        var heading: String?
        var paragraph: [String] = []
        var proseDone = false
        var fence: (marker: Character, count: Int)?
        var tagBody: [String] = []
        for line in body {
            let trimmed = line.trimmingCharacters(in: .whitespaces)
            if let marker = trimmed.first, marker == "`" || marker == "~" {
                let count = trimmed.prefix(while: { $0 == marker }).count
                if count >= 3 {
                    if fence == nil { fence = (marker, count) }
                    else if let active = fence, active.marker == marker, count >= active.count { fence = nil }
                    continue
                }
            }
            if fence != nil { continue }
            if heading == nil, trimmed.hasPrefix("# ") {
                heading = String(trimmed.dropFirst(2)).replacingOccurrences(of: #"\s+#+\s*$"#, with: "", options: .regularExpression).trimmingCharacters(in: .whitespaces)
            }
            if trimmed.isEmpty { if !paragraph.isEmpty { proseDone = true } }
            else if !proseDone && !trimmed.hasPrefix("#") && !trimmed.hasPrefix(">") && !trimmed.hasPrefix("- ") && !trimmed.hasPrefix("* ") && !trimmed.hasPrefix("+ ") && trimmed.range(of: #"^\d+[.)]\s"#, options: .regularExpression) == nil && !["---", "***", "___"].contains(trimmed) { paragraph.append(trimmed) }
            tagBody.append(line)
        }
        let tagText = tagSearchText(tagBody.joined(separator: "\n"))
        let pattern = #"(?<!\\)(?:^|\s)#([\p{L}\p{N}_-]+(?:/[\p{L}\p{N}_-]+)*)"#
        if let regex = try? NSRegularExpression(pattern: pattern, options: [.anchorsMatchLines]) {
            let range = NSRange(tagText.startIndex..., in: tagText)
            for match in regex.matches(in: tagText, range: range) {
                if let r = Range(match.range(at: 1), in: tagText) { tags.append(String(tagText[r])) }
            }
        }
        var seen = Set<String>()
        tags = tags.map { $0.trimmingCharacters(in: CharacterSet(charactersIn: "# ")) }.filter { !$0.isEmpty && seen.insert($0.lowercased()).inserted }
        let fallback = URL(fileURLWithPath: filename).deletingPathExtension().lastPathComponent
        let rawPreview = summary ?? paragraph.joined(separator: " ")
        let plainPreview = rawPreview.replacingOccurrences(of: #"!?\[([^\]]+)\]\([^)]*\)"#, with: "$1", options: .regularExpression)
            .replacingOccurrences(of: #"[`*_~]"#, with: "", options: .regularExpression)
        return Projection(title: explicitTitle ?? heading.flatMap { $0.isEmpty ? nil : $0 } ?? fallback,
                          preview: plainPreview, project: project,
                          source: source, sourceURL: url, tags: tags, workflow: workflow, warnings: warnings)
    }
}
