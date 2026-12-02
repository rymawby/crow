import Foundation

/// A stable, numbered menu for moving a card or choosing a project.
///
/// Numbers are the original one-based positions in the full list. They do not
/// change when the current destination is omitted, and page-local shortcuts are
/// derived from the original number so duplicate destinations stay distinct.
public struct LeaderDestinations {
    public enum Result: Equatable { case destination(Int), shortlist, page, cancel }
    public let titles: [String]
    public let current: Int?
    public private(set) var candidates: [Int]
    public private(set) var page = 0
    private var history: [([Int], Int)] = []

    public init(titles: [String], current: Int? = nil) {
        self.titles = titles
        self.current = current
        self.candidates = titles.indices.filter { $0 != current }
    }

    /// The original one-based column/project number shown to the user.
    public func originalNumber(_ index: Int) -> Int { index + 1 }

    /// The key shown for a row on its current page.
    public func pageShortcut(_ index: Int) -> String { String(index % 9 + 1) }

    public var visible: [Int] { candidates.filter { $0 / 9 == page } }

    /// Whether a later page exists among the current candidates.
    public var hasMorePages: Bool { candidates.contains { $0 / 9 > page } }

    @discardableResult public mutating func back() -> Bool {
        guard let previous = history.popLast() else { return false }
        candidates = previous.0; page = previous.1
        return true
    }

    public mutating func select(_ key: String) -> Result {
        let key = key.lowercased()
        if key == "0" {
            guard let next = candidates.map({ $0 / 9 }).filter({ $0 > page }).min() else { return .cancel }
            history.append((candidates, page))
            page = next
            return .page
        }
        if let number = Int(key), (1...9).contains(number), !key.isEmpty {
            let index = page * 9 + number - 1
            return visible.contains(index) ? .destination(index) : .cancel
        }
        let matches = candidates.filter { titles[$0].prefix(1).lowercased() == key }
        if matches.count == 1 { return .destination(matches[0]) }
        guard !matches.isEmpty else { return .cancel }
        history.append((candidates, page))
        candidates = matches
        // Skip pages that contain no shortlist row.
        page = matches[0] / 9
        return .shortlist
    }
}
