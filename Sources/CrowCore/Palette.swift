import Foundation

/// A searchable palette destination supplied by the app before ranking.
public struct PaletteCandidate: Identifiable, Sendable, Equatable {
    public enum Kind: Int, Sendable, CaseIterable {
        case command = 0
        case view = 1
        case board = 2
        case column = 3

        public var label: String {
            switch self {
            case .command: return "Command"
            case .view: return "View"
            case .board: return "Board"
            case .column: return "Column"
            }
        }
    }

    public let id: String
    public let title: String
    public let kind: Kind
    /// Secondary identifying detail, shown only when another result of the same
    /// kind shares this display name.
    public let detail: String?
    public let enabled: Bool
    public let disabledReason: String?
    public let sourceOrder: Int

    public init(id: String, title: String, kind: Kind, detail: String? = nil, enabled: Bool = true, disabledReason: String? = nil, sourceOrder: Int = 0) {
        self.id = id
        self.title = title
        self.kind = kind
        self.detail = detail
        self.enabled = enabled
        self.disabledReason = disabledReason
        self.sourceOrder = sourceOrder
    }
}

public struct PaletteItem: Identifiable, Sendable, Equatable {
    public let id: String
    public let title: String
    public let kind: PaletteCandidate.Kind
    public let detail: String?
    public let enabled: Bool
    public let disabledReason: String?
    public let sourceOrder: Int

    public init(id: String, title: String, kind: PaletteCandidate.Kind, detail: String?, enabled: Bool, disabledReason: String?, sourceOrder: Int, matchRank: Int) {
        self.id = id
        self.title = title
        self.kind = kind
        self.detail = detail
        self.enabled = enabled
        self.disabledReason = disabledReason
        self.sourceOrder = sourceOrder
        self.matchRank = matchRank
    }

    public let matchRank: Int
}

public typealias PaletteKind = PaletteCandidate.Kind

/// Recognizes `⌘⇧P` by physical key as well as by produced character. Physical
/// key routing keeps the palette reachable on remapped, non-Latin and
/// alternative keyboard layouts, matching `BoardKeyRouter`. Control is accepted
/// in place of Command because a system remapper may swap those logical flags.
public enum PaletteShortcut {
    /// Virtual key code for the physical P key on ANSI, ISO and JIS keyboards.
    public static let keyCodeP: UInt16 = 35

    public static func matches(keyCode: UInt16, characters: String?,
                               hasCommand: Bool, hasShift: Bool,
                               hasOption: Bool, hasControl: Bool) -> Bool {
        // Command is the normal primary modifier. Control is accepted as well
        // because macOS modifier remapping (for example a Karabiner-Elements
        // Command/Control swap) changes which logical flag reaches the app.
        guard hasShift, !hasOption, hasCommand || hasControl else { return false }
        return keyCode == keyCodeP || characters?.lowercased() == "p"
    }
}

public enum PaletteSearch {
    /// Rank 0: exact name. 1: name prefix. 2: every query word appears as a
    /// contiguous substring. 3: in-order fuzzy match ignoring whitespace.
    public static func matchRank(query: String, title: String) -> Int? {
        let query = normalized(query)
        guard !query.isEmpty else { return 0 }
        let name = normalized(title)
        if name == query { return 0 }
        if name.hasPrefix(query) { return 1 }
        let words = query.split(separator: " ").map(String.init)
        if !words.isEmpty, words.allSatisfy({ name.contains($0) }) { return 2 }
        let letters = query.filter { !$0.isWhitespace }
        var cursor = name.startIndex
        for letter in letters {
            guard let found = name[cursor...].firstIndex(of: letter) else { return nil }
            cursor = name.index(after: found)
        }
        return 3
    }

    /// Ensures rows that would collide on both kind, title and detail get a
    /// stable sidebar/source order suffix. Rows with already distinct detail
    /// keep their meaningful context.
    public static func distinguished(_ candidates: [PaletteCandidate]) -> [PaletteCandidate] {
        var groups: [String: [PaletteCandidate]] = [:]
        for candidate in candidates {
            groups["\(candidate.kind.rawValue)|\(candidate.title)", default: []].append(candidate)
        }
        var detailCounts: [String: Int] = [:]
        for candidate in candidates {
            detailCounts["\(candidate.kind.rawValue)|\(candidate.title)|\(candidate.detail ?? "")", default: 0] += 1
        }
        var order: [String: Int] = [:]
        return candidates.map { candidate in
            let key = "\(candidate.kind.rawValue)|\(candidate.title)"
            guard let group = groups[key], group.count > 1 else { return candidate }
            let detail = candidate.detail ?? candidate.kind.label
            let detailKey = "\(key)|\(candidate.detail ?? "")"
            guard (detailCounts[detailKey] ?? 0) > 1 else { return candidate }
            let index = (order[detailKey] ?? 0) + 1
            order[detailKey] = index
            return PaletteCandidate(
                id: candidate.id,
                title: candidate.title,
                kind: candidate.kind,
                detail: "\(detail) · \(index)",
                enabled: candidate.enabled,
                disabledReason: candidate.disabledReason,
                sourceOrder: candidate.sourceOrder
            )
        }
    }

    public static func rank(_ candidates: [PaletteCandidate], query: String) -> [PaletteItem] {        let trimmed = query.trimmingCharacters(in: .whitespacesAndNewlines)
        var titleCounts: [PaletteCandidate.Kind: [String: Int]] = [:]
        for candidate in candidates {
            titleCounts[candidate.kind, default: [:]][candidate.title, default: 0] += 1
        }
        return candidates.compactMap { candidate -> PaletteItem? in
            guard let rank = matchRank(query: trimmed, title: candidate.title) else { return nil }
            let collides = titleCounts[candidate.kind]?[candidate.title, default: 0] ?? 0 > 1
            return PaletteItem(
                id: candidate.id,
                title: candidate.title,
                kind: candidate.kind,
                detail: collides ? candidate.detail : nil,
                enabled: candidate.enabled,
                disabledReason: candidate.disabledReason,
                sourceOrder: candidate.sourceOrder,
                matchRank: rank
            )
        }.sorted { left, right in
            if trimmed.isEmpty {
                if left.sourceOrder != right.sourceOrder { return left.sourceOrder < right.sourceOrder }
                return left.title.localizedStandardCompare(right.title) == .orderedAscending
            }
            if left.matchRank != right.matchRank { return left.matchRank < right.matchRank }
            let names = normalized(left.title).localizedStandardCompare(normalized(right.title))
            if names != .orderedSame { return names == .orderedAscending }
            if left.kind != right.kind { return left.kind.rawValue < right.kind.rawValue }
            return left.sourceOrder < right.sourceOrder
        }
    }

    public static func firstEnabled(in items: [PaletteItem]) -> String? {
        items.first(where: \.enabled)?.id
    }

    /// Moves the highlight by one enabled row in the requested direction,
    /// wrapping at the ends. A nil origin selects the first enabled row when
    /// moving forward and the last enabled row when moving backward.
    public static func nextEnabled(in items: [PaletteItem], from id: String?, direction: Int) -> String? {
        let enabled = items.filter(\.enabled)
        guard !enabled.isEmpty else { return nil }
        guard let id, let current = enabled.firstIndex(where: { $0.id == id }) else {
            return direction < 0 ? enabled.last?.id : enabled.first?.id
        }
        let next = (current + (direction < 0 ? -1 : 1) + enabled.count) % enabled.count
        return enabled[next].id
    }

    static func normalized(_ value: String) -> String {
        value
            .folding(options: [.caseInsensitive, .diacriticInsensitive], locale: .current)
            .lowercased()
            .replacingOccurrences(of: "…", with: "")
            .split(whereSeparator: \.isWhitespace)
            .joined(separator: " ")
            .trimmingCharacters(in: .whitespacesAndNewlines)
    }
}

/// Navigation destinations shared by the palette, sidebar and Back history.
public enum CrowDestination: Equatable, Sendable {
    case view(String)
    case board(UUID)
}

public struct NavigationHistory: Equatable, Sendable {
    public private(set) var entries: [CrowDestination]

    public init(initial: CrowDestination? = nil) {
        entries = initial.map { [$0] } ?? []
    }

    public mutating func record(_ destination: CrowDestination) {
        if entries.last == destination { return }
        entries.append(destination)
    }

    /// Removes the current destination and walks back to the next reachable one.
    /// Unreachable entries are discarded. When nothing reachable remains the
    /// current destination is retained and nil is returned.
    public mutating func back(where isAvailable: (CrowDestination) -> Bool) -> CrowDestination? {
        guard entries.count > 1 else { return nil }
        var candidate = entries
        candidate.removeLast()
        candidate.removeAll { !isAvailable($0) }
        guard let target = candidate.last else { return nil }
        entries = candidate
        return target
    }
}
