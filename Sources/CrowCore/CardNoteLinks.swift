import Foundation

public enum CardNoteLink: Equatable, Sendable {
    case wiki(WikiReference)
    case markdown(target: String)
}

/// Finds the first Markdown or wiki link in a board card's task line and
/// indented details, ignoring fenced and inline code. Later links are not
/// considered when the first one cannot be resolved.
public enum CardNoteLinkParser {
    private static let pattern = try? NSRegularExpression(pattern: #"(!?)\[\[([^\]\n]+)\]\]|(!?)\[([^\]\n]*)\]\(([^)\n]+)\)"#)

    private static func maskCode(_ text: String) -> String {
        let lines = text.replacingOccurrences(of: "\r\n", with: "\n").replacingOccurrences(of: "\r", with: "\n").components(separatedBy: "\n")
        var output: [String] = []
        var fenceMarker: Character?
        var fenceLength = 0
        for line in lines {
            let trimmed = line.trimmingCharacters(in: .whitespaces)
            if let marker = trimmed.first, (marker == "`" || marker == "~") {
                let count = trimmed.prefix(while: { $0 == marker }).count
                if count >= 3 {
                    if let open = fenceMarker {
                        if open == marker && count >= fenceLength {
                            fenceMarker = nil
                            fenceLength = 0
                        }
                    } else {
                        fenceMarker = marker
                        fenceLength = count
                    }
                    output.append(String(repeating: " ", count: line.count))
                    continue
                }
            }
            if fenceMarker != nil {
                output.append(String(repeating: " ", count: line.count))
                continue
            }
            var chars = Array(line)
            var index = 0
            while index < chars.count {
                if chars[index] != "`" {
                    index += 1
                    continue
                }
                let start = index
                while index < chars.count && chars[index] == "`" { index += 1 }
                let run = index - start
                var closing: Int?
                var cursor = index
                while cursor < chars.count {
                    if chars[cursor] != "`" {
                        cursor += 1
                        continue
                    }
                    let endStart = cursor
                    while cursor < chars.count && chars[cursor] == "`" { cursor += 1 }
                    if cursor - endStart == run {
                        closing = cursor
                        break
                    }
                }
                guard let closing else { continue }
                for position in start..<closing { chars[position] = " " }
                index = closing
            }
            output.append(String(chars))
        }
        return output.joined(separator: "\n")
    }

    public static func first(in text: String) -> CardNoteLink? {
        guard let pattern else { return nil }
        let masked = maskCode(text) as NSString
        guard let match = pattern.firstMatch(in: masked as String, range: NSRange(location: 0, length: masked.length)) else { return nil }
        if match.range(at: 2).location != NSNotFound {
            let body = masked.substring(with: match.range(at: 2))
            let pieces = body.split(separator: "|", maxSplits: 1, omittingEmptySubsequences: false).map(String.init)
            let address = pieces[0].split(separator: "#", maxSplits: 1, omittingEmptySubsequences: false).map(String.init)
            let target = address[0].trimmingCharacters(in: .whitespaces)
            let fragment = address.count > 1 ? address[1] : nil
            let label = pieces.count > 1 ? pieces[1] : (target.isEmpty && fragment != nil ? fragment! : target)
            let embedded = match.range(at: 1).length > 0
            return .wiki(WikiReference(target: target, fragment: fragment, label: label, embedded: embedded))
        }
        guard match.range(at: 5).location != NSNotFound else { return nil }
        var destination = masked.substring(with: match.range(at: 5)).trimmingCharacters(in: .whitespaces)
        if destination.hasPrefix("<"), let end = destination.firstIndex(of: ">") {
            destination = String(destination[destination.index(after: destination.startIndex)..<end])
        } else if let space = destination.firstIndex(where: { $0 == " " || $0 == "\t" }) {
            destination = String(destination[..<space])
        }
        return .markdown(target: destination.trimmingCharacters(in: .whitespaces))
    }
}
