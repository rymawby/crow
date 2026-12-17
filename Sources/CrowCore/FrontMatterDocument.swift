import Foundation
import Yams

public enum FrontMatterUpdateError: Error, LocalizedError, Equatable {
    case emptyProperty
    case malformed(String)
    case unsupported(String)

    public var errorDescription: String? {
        switch self {
        case .emptyProperty: return "front matter property is empty"
        case .malformed(let reason): return "front matter is not valid YAML: \(reason)"
        case .unsupported(let reason): return reason
        }
    }
}

/// Line-preserving writer for one top-level scalar front matter property.
/// Unrelated lines, comments, nested YAML and the file's line endings stay
/// untouched. Malformed or ambiguous front matter is rejected without producing
/// modified text.
public enum FrontMatterDocument {
    private struct TextLine {
        var text: String
        var ending: String
    }

    private static func splitLines(_ text: String) -> [TextLine] {
        let bytes = Array(text.utf8)
        var lines: [TextLine] = []
        var start = 0
        var index = 0
        while index < bytes.count {
            if bytes[index] == 13 {
                let value = String(decoding: bytes[start..<index], as: UTF8.self)
                if index + 1 < bytes.count && bytes[index + 1] == 10 {
                    lines.append(TextLine(text: value, ending: "\r\n"))
                    index += 2
                } else {
                    lines.append(TextLine(text: value, ending: "\r"))
                    index += 1
                }
                start = index
                continue
            }
            if bytes[index] == 10 {
                let value = String(decoding: bytes[start..<index], as: UTF8.self)
                lines.append(TextLine(text: value, ending: "\n"))
                index += 1
                start = index
                continue
            }
            index += 1
        }
        if start < bytes.count || lines.isEmpty {
            let value = String(decoding: bytes[start..<bytes.count], as: UTF8.self)
            lines.append(TextLine(text: value, ending: ""))
        }
        return lines
    }

    private static func joinLines(_ lines: [TextLine]) -> String {
        lines.map { $0.text + $0.ending }.joined()
    }

    private static func preferredEnding(_ lines: [TextLine]) -> String {
        var counts: [String: Int] = [:]
        var first: String?
        for line in lines where !line.ending.isEmpty {
            if first == nil { first = line.ending }
            counts[line.ending, default: 0] += 1
        }
        guard let fallback = first else { return "\n" }
        var best = fallback
        var bestCount = 0
        for (ending, count) in counts where count > bestCount {
            best = ending
            bestCount = count
        }
        return best
    }

    private static func encodeKeyValue(key: String, value: String) throws -> [String] {
        let rendered = try Yams.dump(object: [key: value], allowUnicode: true)
        var trimmed = rendered
        while trimmed.hasSuffix("\n") || trimmed.hasSuffix("\r") {
            trimmed.removeLast()
        }
        if trimmed.hasPrefix("---\n") {
            trimmed = String(trimmed.dropFirst(4))
        }
        if trimmed.hasSuffix("\n...") {
            trimmed = String(trimmed.dropLast(4))
        }
        if trimmed.isEmpty {
            throw FrontMatterUpdateError.unsupported("could not render front matter value")
        }
        return trimmed.replacingOccurrences(of: "\r\n", with: "\n").components(separatedBy: "\n")
    }

    private static func isBlank(_ value: String) -> Bool {
        value.trimmingCharacters(in: .whitespaces).isEmpty
    }

    public static func setScalar(_ text: String, key: String, value: String) throws -> (text: String, changed: Bool) {
        if key.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            throw FrontMatterUpdateError.emptyProperty
        }
        var lines = splitLines(text)
        var firstText = lines[0].text
        var bom = ""
        if firstText.hasPrefix("\u{FEFF}") {
            bom = "\u{FEFF}"
            firstText.removeFirst()
        }
        let preferred = preferredEnding(lines)
        let encoded = try encodeKeyValue(key: key, value: value)

        if firstText.trimmingCharacters(in: .whitespaces) != "---" || firstText != firstText.trimmingCharacters(in: .whitespaces) {
            var front: [TextLine] = [TextLine(text: bom + "---", ending: preferred)]
            for line in encoded {
                front.append(TextLine(text: line, ending: preferred))
            }
            front.append(TextLine(text: "---", ending: preferred))
            var body = lines
            if body[0].text.hasPrefix("\u{FEFF}") {
                body[0].text.removeFirst()
            }
            return (joinLines(front + body), true)
        }

        guard let closing = lines.indices.dropFirst().first(where: { lines[$0].text.trimmingCharacters(in: .whitespaces) == "---" }) else {
            throw FrontMatterUpdateError.unsupported("front matter has no closing delimiter")
        }
        let raw = lines[1..<closing].map(\.text).joined(separator: "\n")
        var mapping: Node.Mapping?
        if !raw.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            let root: Node
            do {
                guard let parsed = try Yams.compose(yaml: raw) else {
                    throw FrontMatterUpdateError.malformed("empty document")
                }
                root = parsed
            } catch let error as FrontMatterUpdateError {
                throw error
            } catch {
                throw FrontMatterUpdateError.malformed(error.localizedDescription)
            }
            guard let map = root.mapping, root.tag == Tag(.map) else {
                throw FrontMatterUpdateError.unsupported("front matter must be a YAML mapping")
            }
            mapping = map
        }
        var seen = Set<String>()
        if let mapping {
            for (keyNode, _) in mapping {
                guard keyNode.tag == Tag(.str), let name = keyNode.scalar?.string else {
                    throw FrontMatterUpdateError.unsupported("front matter contains a non-string key")
                }
                if !seen.insert(name).inserted {
                    throw FrontMatterUpdateError.unsupported("front matter contains duplicate property \"\(name)\"")
                }
            }
            for (keyNode, valueNode) in mapping {
                guard keyNode.scalar?.string == key else { continue }
                guard valueNode.scalar != nil else {
                    throw FrontMatterUpdateError.unsupported("front matter property \"\(key)\" is not a scalar")
                }
                if valueNode.tag == Tag(.str), valueNode.scalar?.string == value {
                    return (text, false)
                }
                guard let keyLine = keyNode.mark?.line, let valueLine = valueNode.mark?.line else {
                    throw FrontMatterUpdateError.unsupported("front matter property location could not be resolved")
                }
                let lineIndex = keyLine
                guard lineIndex >= 1, lineIndex < closing else {
                    throw FrontMatterUpdateError.unsupported("front matter property location could not be resolved")
                }
                let start = lineIndex
                var end = start + 1
                let scalarStyle = valueNode.scalar?.style
                let inlineScalar = valueLine == keyLine && scalarStyle != .literal && scalarStyle != .folded
                if !inlineScalar {
                    var cursor = start + 1
                    while cursor < closing {
                        let current = lines[cursor]
                        if current.text.hasPrefix(" ") || current.text.hasPrefix("\t") {
                            end = cursor + 1
                            cursor += 1
                            continue
                        }
                        if isBlank(current.text) {
                            var next = cursor
                            while next < closing && isBlank(lines[next].text) { next += 1 }
                            if next < closing && (lines[next].text.hasPrefix(" ") || lines[next].text.hasPrefix("\t")) {
                                end = next + 1
                                cursor = next
                                continue
                            }
                        }
                        break
                    }
                }
                var ending = lines[start].ending
                if ending.isEmpty { ending = preferred }
                var replacement = encoded.map { TextLine(text: $0, ending: ending) }
                if !replacement.isEmpty {
                    let lastEnding = lines[start].ending.isEmpty ? ending : lines[start].ending
                    replacement[replacement.count - 1].ending = lastEnding
                }
                var updated: [TextLine] = []
                updated.append(contentsOf: lines[0..<start])
                updated.append(contentsOf: replacement)
                updated.append(contentsOf: lines[end...])
                return (joinLines(updated), true)
            }
        }
        var ending = preferred
        if closing > 0, !lines[closing - 1].ending.isEmpty {
            ending = lines[closing - 1].ending
        } else if !lines[closing].ending.isEmpty {
            ending = lines[closing].ending
        }
        let inserted = encoded.map { TextLine(text: $0, ending: ending) }
        var updated: [TextLine] = []
        updated.append(contentsOf: lines[0..<closing])
        updated.append(contentsOf: inserted)
        updated.append(contentsOf: lines[closing...])
        return (joinLines(updated), true)
    }
}
