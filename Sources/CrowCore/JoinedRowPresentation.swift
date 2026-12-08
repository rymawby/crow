import Foundation
import CoreGraphics

/// A compact, order-preserving view of a card's pending joins. The row keeps
/// as many names as fit, reports how many are hidden and always exposes the
/// complete ordered list to accessibility and the tooltip.
public struct JoinedRowPresentation: Equatable, Sendable {
    public enum Kind: Equatable, Sendable {
        case prompt
        case file
    }

    public struct Entry: Identifiable, Equatable, Sendable {
        public var id: UUID
        public var name: String
        public var kind: Kind
        public var isTruncated: Bool

        public init(id: UUID, name: String, kind: Kind, isTruncated: Bool) {
            self.id = id
            self.name = name
            self.kind = kind
            self.isTruncated = isTruncated
        }
    }

    public static let defaultWidth: CGFloat = 232
    public static let label = "Joined"
    static let labelWidth: CGFloat = 38
    static let glyphWidth: CGFloat = 5.6
    static let chipChrome: CGFloat = 24
    static let chipSpacing: CGFloat = 4
    static let labelSpacing: CGFloat = 4
    static let overflowWidth: CGFloat = 22

    public let availableWidth: CGFloat
    public let entries: [Entry]
    public let hiddenCount: Int
    public let totalCount: Int
    public let allItems: [JoinItem]

    public init(stack: JoinStack, availableWidth: CGFloat = defaultWidth) {
        self.availableWidth = availableWidth
        self.allItems = stack.items
        totalCount = stack.items.count

        guard !stack.items.isEmpty else {
            entries = []
            hiddenCount = 0
            return
        }

        let budget = max(0, availableWidth - Self.labelWidth - Self.labelSpacing)
        let fullWidths = stack.items.map { Self.chipWidth(for: $0.displayName) }
        let fullTotal = zip(fullWidths, 0...).reduce(CGFloat(0)) { partial, pair in
            partial + pair.0 + (pair.1 == 0 ? 0 : Self.chipSpacing)
        }

        if fullTotal <= budget {
            entries = stack.items.map {
                Entry(id: $0.id, name: $0.displayName, kind: Self.kind(of: $0), isTruncated: false)
            }
            hiddenCount = 0
            return
        }

        var visible: [Entry] = []
        var used: CGFloat = 0
        var hidden = 0
        for (index, item) in stack.items.enumerated() {
            let remaining = stack.items.count - index
            let reserve = remaining > 1 ? Self.overflowWidth + Self.chipSpacing : 0
            let full = fullWidths[index]
            if used + (visible.isEmpty ? 0 : Self.chipSpacing) + full + reserve <= budget {
                if !visible.isEmpty { used += Self.chipSpacing }
                visible.append(Entry(id: item.id, name: item.displayName, kind: Self.kind(of: item), isTruncated: false))
                used += full
                continue
            }

            let leadingSpacing = visible.isEmpty ? 0 : Self.chipSpacing
            let room = budget - used - leadingSpacing - reserve - Self.chipChrome
            let characterCount = Int(floor(room / Self.glyphWidth))
            if characterCount >= 4 {
                let name = String(item.displayName.prefix(characterCount - 1)) + "…"
                used += leadingSpacing
                visible.append(Entry(id: item.id, name: name, kind: Self.kind(of: item), isTruncated: true))
                used += Self.chipWidth(for: name)
            }
            hidden = stack.items.count - visible.count
            break
        }

        if hidden == 0, visible.count < stack.items.count {
            hidden = stack.items.count - visible.count
        }

        // A truncated entry may have filled the row exactly; make room for the
        // overflow count by dropping the last visible name if necessary.
        if hidden > 0 {
            while !visible.isEmpty, used + Self.chipSpacing + Self.overflowWidth > budget {
                let removed = visible.removeLast()
                hidden += 1
                used -= Self.chipWidth(for: removed.name)
                if !visible.isEmpty { used -= Self.chipSpacing }
                if removed.isTruncated { break }
            }
        }

        entries = visible
        hiddenCount = hidden
    }

    public var isEmpty: Bool { totalCount == 0 }
    public var hasOverflow: Bool { hiddenCount > 0 }
    public var overflowLabel: String? { hiddenCount > 0 ? "+\(hiddenCount)" : nil }

    public var estimatedWidth: CGFloat {
        guard !isEmpty else { return Self.labelWidth }
        var width = Self.labelWidth + Self.labelSpacing
        for (index, entry) in entries.enumerated() {
            if index > 0 { width += Self.chipSpacing }
            width += Self.chipWidth(for: entry.name)
        }
        if hasOverflow {
            if !entries.isEmpty { width += Self.chipSpacing }
            width += Self.overflowWidth
        }
        return width
    }

    public var accessibleSummary: String {
        guard !isEmpty else { return "Joined: none" }
        let described = allItems.map { item -> String in
            let kind = item.isReadOnlyReference ? "file" : "prompt"
            return "\(kind) “\(item.displayName)”"
        }
        return "Joined, in order: " + described.joined(separator: ", ")
    }

    private static func kind(of item: JoinItem) -> Kind {
        item.isReadOnlyReference ? .file : .prompt
    }

    private static func chipWidth(for name: String) -> CGFloat {
        chipChrome + CGFloat(name.count) * glyphWidth
    }
}
