import Foundation

/// A read-only projection: source Markdown remains authoritative.
public struct KanbanBoard {
    public struct Column: Identifiable {
        public let id: Int
        public let title: String
        public var cards: [Item]
    }
    public struct Item: Identifiable {
        public let id: Int
        public let text: String
        public let checked: Bool
        public var details: [String]
    }
    public let columns: [Column]

    public init(columns: [Column]) {
        self.columns = columns
    }

    /// Filters cards by their title line and their own indented Markdown.
    /// Columns, their order and their identities are preserved.
    public func filtered(_ text: String) -> KanbanBoard {
        let query = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !query.isEmpty else { return self }
        return KanbanBoard(columns: columns.map { column in
            var copy = column
            copy.cards = column.cards.filter { item in
                let content = ([item.text] + item.details).joined(separator: "\n")
                return content.localizedCaseInsensitiveContains(query)
            }
            return copy
        })
    }

    public init(markdown: String) {
        var columns: [Column] = []
        var fenced = false
        for (lineNumber, raw) in KanbanText.split(markdown).enumerated() {
            let raw = raw.text
            let line = raw.trimmingCharacters(in: .whitespaces)
            if line.hasPrefix("```") || line.hasPrefix("~~~") { fenced.toggle(); continue }
            guard !fenced else { continue }
            if line.hasPrefix("## ") {
                columns.append(Column(id: lineNumber, title: String(line.dropFirst(3)), cards: []))
            } else if !columns.isEmpty, (raw.hasPrefix("- [") || raw.hasPrefix("* [")) {
                let chars = Array(raw)
                guard chars.count >= 6, chars[4] == "]", chars[5] == " ", [" ", "x", "X"].contains(chars[3]) else { continue }
                columns[columns.count - 1].cards.append(Item(id: lineNumber, text: String(chars.dropFirst(6)), checked: chars[3] != " ", details: []))
            } else if !columns.isEmpty, !columns[columns.count - 1].cards.isEmpty, !line.isEmpty, raw.first?.isWhitespace == true {
                columns[columns.count - 1].cards[columns[columns.count - 1].cards.count - 1].details.append(line)
            }
        }
        self.columns = columns
    }
}

private enum KanbanText {
    struct Line { var text: String; var ending: String }
    static func split(_ text: String) -> [Line] {
        var result: [Line] = [], current = ""
        for char in text {
            let s = String(char)
            if s == "\n" || s == "\r\n" || s == "\r" { result.append(Line(text: current, ending: s)); current = "" }
            else { current.append(char) }
        }
        if !current.isEmpty || result.isEmpty { result.append(Line(text: current, ending: "")) }
        return result
    }
}

public enum KanbanMoveError: Error { case invalidTarget, unsafeContent, invalidColumnName }

public enum KanbanEditor {
    /// Appends one level-two heading after the last column, before any trailing
    /// Obsidian Kanban settings block, preserving existing bytes and endings.
    public static func addColumn(markdown: String, title: String) throws -> String {
        let name = title.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty, !name.contains("\n"), !name.contains("\r") else { throw KanbanMoveError.invalidColumnName }
        guard !markdown.isEmpty else { return "## \(name)\n" }
        var lines = KanbanText.split(markdown)
        let preferred = lines.first(where: { !$0.ending.isEmpty })?.ending ?? "\n"
        let settings = lines.firstIndex { $0.text.trimmingCharacters(in: .whitespaces).hasPrefix("%% kanban:settings") }
        var insertion = settings ?? lines.count
        if settings != nil {
            while insertion > 0, lines[insertion - 1].text.trimmingCharacters(in: .whitespaces).isEmpty { insertion -= 1 }
        }
        if insertion > 0, lines[insertion - 1].ending.isEmpty { lines[insertion - 1].ending = preferred }
        lines.insert(KanbanText.Line(text: "## \(name)", ending: preferred), at: insertion)
        return lines.map { $0.text + $0.ending }.joined()
    }

    /// Inserts a new top-level task immediately after the identified column
    /// heading. The column is addressed by its heading line identity, so
    /// duplicate names remain distinct. Multi-line text becomes the card's
    /// indented details.
    public static func insertTask(markdown: String, columnID: Int, text: String) throws -> String {
        let board = KanbanBoard(markdown: markdown)
        guard board.columns.contains(where: { $0.id == columnID }) else { throw KanbanMoveError.invalidTarget }
        let normalized = text.replacingOccurrences(of: "\r\n", with: "\n").replacingOccurrences(of: "\r", with: "\n")
        var content = normalized.components(separatedBy: "\n")
        while content.first?.trimmingCharacters(in: .whitespaces).isEmpty == true { content.removeFirst() }
        while content.last?.trimmingCharacters(in: .whitespaces).isEmpty == true { content.removeLast() }
        guard let first = content.first, !first.trimmingCharacters(in: .whitespaces).isEmpty else {
            throw KanbanMoveError.unsafeContent
        }
        var entries: [String] = []
        let trimmed = first.trimmingCharacters(in: .whitespaces)
        if trimmed.hasPrefix("- [ ] ") || trimmed.hasPrefix("- [x] ") || trimmed.hasPrefix("- [X] ") {
            entries.append(first)
        } else {
            entries.append("- [ ] " + first)
        }
        for line in content.dropFirst() {
            if line.trimmingCharacters(in: .whitespaces).isEmpty { entries.append("") }
            else if line.first?.isWhitespace == true { entries.append(line) }
            else { entries.append("  " + line) }
        }

        var lines = KanbanText.split(markdown)
        let preferred = lines.first(where: { !$0.ending.isEmpty })?.ending ?? "\n"
        let insertion = columnID + 1
        let hadFinalNewline = lines.last?.ending.isEmpty == false
        if lines[columnID].ending.isEmpty { lines[columnID].ending = preferred }
        let newLines = entries.enumerated().map { index, value -> KanbanText.Line in
            let isLast = index == entries.count - 1
            let ending = isLast && insertion == lines.count && !hadFinalNewline ? "" : preferred
            return KanbanText.Line(text: value, ending: ending)
        }
        lines.insert(contentsOf: newLines, at: insertion)
        return lines.map { $0.text + $0.ending }.joined()
    }

    public static func taskMarkdown(markdown: String, itemID: Int) throws -> String {
        let board = KanbanBoard(markdown: markdown)
        guard board.columns.contains(where: { $0.cards.contains(where: { $0.id == itemID }) }) else { throw KanbanMoveError.invalidTarget }
        let lines = KanbanText.split(markdown)
        var end = itemID + 1
        while end < lines.count {
            let line = lines[end].text
            if line.first?.isWhitespace == true && !line.trimmingCharacters(in: .whitespaces).isEmpty { end += 1; continue }
            if line.trimmingCharacters(in: .whitespaces).isEmpty {
                var next = end
                while next < lines.count && lines[next].text.trimmingCharacters(in: .whitespaces).isEmpty { next += 1 }
                if next < lines.count && lines[next].text.first?.isWhitespace == true && !lines[next].text.trimmingCharacters(in: .whitespaces).isEmpty { end = next; continue }
            }
            break
        }
        return lines[itemID..<end].map { $0.text + $0.ending }.joined()
    }
    public static func editText(markdown: String, itemID: Int, text: String) throws -> String {
        guard !text.contains("\n"), !text.contains("\r"), KanbanBoard(markdown: markdown).columns.contains(where: { $0.cards.contains(where: { $0.id == itemID }) }) else { throw KanbanMoveError.invalidTarget }
        var lines = KanbanText.split(markdown)
        lines[itemID].text = String(lines[itemID].text.prefix(6)) + text
        return lines.map { $0.text + $0.ending }.joined()
    }

    /// Replaces the complete task block, including indented detail lines, while
    /// keeping the surrounding board text and line-ending convention intact.
    public static func replaceTask(markdown: String, itemID: Int, text: String) throws -> String {
        let board = KanbanBoard(markdown: markdown)
        guard board.columns.contains(where: { $0.cards.contains(where: { $0.id == itemID }) }) else { throw KanbanMoveError.invalidTarget }
        var lines = KanbanText.split(markdown)
        var end = itemID + 1
        while end < lines.count {
            let line = lines[end].text
            if line.first?.isWhitespace == true && !line.trimmingCharacters(in: .whitespaces).isEmpty { end += 1; continue }
            if line.trimmingCharacters(in: .whitespaces).isEmpty {
                var next = end
                while next < lines.count && lines[next].text.trimmingCharacters(in: .whitespaces).isEmpty { next += 1 }
                if next < lines.count && lines[next].text.first?.isWhitespace == true && !lines[next].text.trimmingCharacters(in: .whitespaces).isEmpty { end = next; continue }
            }
            break
        }
        let preferred = lines[itemID].ending.isEmpty ? (lines.first(where: { !$0.ending.isEmpty })?.ending ?? "\n") : lines[itemID].ending
        var replacement = text.replacingOccurrences(of: "\r\n", with: "\n").replacingOccurrences(of: "\r", with: "\n")
            .components(separatedBy: "\n")
        while replacement.last?.isEmpty == true { replacement.removeLast() }
        guard var first = replacement.first else { throw KanbanMoveError.invalidTarget }
        let trimmed = first.trimmingCharacters(in: .whitespaces)
        if !trimmed.hasPrefix("- [ ]"), !trimmed.hasPrefix("- [x]"), !trimmed.hasPrefix("- [X]"), !trimmed.hasPrefix("-") {
            first = String(lines[itemID].text.prefix(6)) + first
            replacement[0] = first
        }
        let newLines = replacement.enumerated().map { index, value in
            KanbanText.Line(text: value, ending: index == replacement.count - 1 ? (lines[end - 1].ending.isEmpty ? "" : preferred) : preferred)
        }
        lines.replaceSubrange(itemID..<end, with: newLines)
        return lines.map { $0.text + $0.ending }.joined()
    }

    public static func remove(markdown: String, itemID: Int) throws -> String {
        let board = KanbanBoard(markdown: markdown)
        guard board.columns.contains(where: { $0.cards.contains(where: { $0.id == itemID }) }) else { throw KanbanMoveError.invalidTarget }
        var lines = KanbanText.split(markdown)
        var end = itemID + 1
        while end < lines.count {
            let line = lines[end].text
            if line.first?.isWhitespace == true && !line.trimmingCharacters(in: .whitespaces).isEmpty { end += 1; continue }
            if line.trimmingCharacters(in: .whitespaces).isEmpty {
                var next = end
                while next < lines.count && lines[next].text.trimmingCharacters(in: .whitespaces).isEmpty { next += 1 }
                if next < lines.count && lines[next].text.first?.isWhitespace == true && !lines[next].text.trimmingCharacters(in: .whitespaces).isEmpty { end = next; continue }
            }
            break
        }
        lines.removeSubrange(itemID..<end)
        return lines.map { $0.text + $0.ending }.joined()
    }

    /// Moves one complete top-level task, preserving other lines and duplicate headings.
    public static func move(markdown: String, itemID: Int, destinationID: Int, vertical: Int = 0) throws -> String {
        let board = KanbanBoard(markdown: markdown)
        guard let sourceColumn = board.columns.firstIndex(where: { $0.cards.contains(where: { $0.id == itemID }) }),
              let destinationColumn = board.columns.firstIndex(where: { $0.id == destinationID }), (sourceColumn != destinationColumn || vertical != 0) else { throw KanbanMoveError.invalidTarget }
        var lines = KanbanText.split(markdown)
        guard lines.indices.contains(itemID) else { throw KanbanMoveError.invalidTarget }
        var end = itemID + 1
        while end < lines.count {
            let line = lines[end].text
            if line.first?.isWhitespace == true && !line.trimmingCharacters(in: .whitespaces).isEmpty { end += 1; continue }
            if line.trimmingCharacters(in: .whitespaces).isEmpty {
                var next = end
                while next < lines.count && lines[next].text.trimmingCharacters(in: .whitespaces).isEmpty { next += 1 }
                if next < lines.count && lines[next].text.first?.isWhitespace == true && !lines[next].text.trimmingCharacters(in: .whitespaces).isEmpty { end = next; continue }
            }
            break
        }
        let dest = board.columns[destinationColumn]
        var insertion = dest.id + 1
        if sourceColumn == destinationColumn {
            guard let index = dest.cards.firstIndex(where: { $0.id == itemID }) else { throw KanbanMoveError.invalidTarget }
            let neighbor = index + (vertical < 0 ? -1 : 1)
            guard dest.cards.indices.contains(neighbor) else { throw KanbanMoveError.invalidTarget }
            if vertical < 0 { insertion = dest.cards[neighbor].id }
            else {
                insertion = dest.cards[neighbor].id + 1
                while insertion < lines.count {
                    let value = lines[insertion].text
                    if value.first?.isWhitespace == true && !value.trimmingCharacters(in: .whitespaces).isEmpty { insertion += 1; continue }
                    if value.trimmingCharacters(in: .whitespaces).isEmpty {
                        var next = insertion
                        while next < lines.count && lines[next].text.trimmingCharacters(in: .whitespaces).isEmpty { next += 1 }
                        if next < lines.count && lines[next].text.first?.isWhitespace == true && !lines[next].text.trimmingCharacters(in: .whitespaces).isEmpty { insertion = next; continue }
                    }
                    break
                }
            }
        }
        guard insertion <= lines.count, !(itemID..<end).contains(insertion) else { throw KanbanMoveError.unsafeContent }
        let preferred = lines.first(where: { !$0.ending.isEmpty })?.ending ?? "\n"
        let hadFinalNewline = lines.last?.ending.isEmpty == false
        var moving = Array(lines[itemID..<end]); lines.removeSubrange(itemID..<end)
        if insertion > itemID { insertion -= end - itemID }
        if insertion > 0 && lines[insertion - 1].ending.isEmpty { lines[insertion - 1].ending = preferred }
        if insertion < lines.count && moving.last?.ending.isEmpty == true { moving[moving.count - 1].ending = preferred }
        lines.insert(contentsOf: moving, at: insertion)
        if !hadFinalNewline, !lines.isEmpty { lines[lines.count - 1].ending = "" }
        return lines.map { $0.text + $0.ending }.joined()
    }
}
