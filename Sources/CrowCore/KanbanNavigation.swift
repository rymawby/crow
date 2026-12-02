import Foundation

/// Maps physical navigation keys to directions. Key codes are checked before
/// characters so H/J/K/L continue to work when a keyboard layout would produce
/// a different character for the same physical key.
public enum BoardKeyRouter {
    public static func direction(keyCode: UInt16, characters: String?) -> String? {
        switch Int(keyCode) {
        case 123: return "left"
        case 124: return "right"
        case 125: return "down"
        case 126: return "up"
        case 4: return "left"
        case 38: return "down"
        case 40: return "up"
        case 37: return "right"
        default:
            switch characters?.lowercased() {
            case "h": return "left"
            case "j": return "down"
            case "k": return "up"
            case "l": return "right"
            default: return nil
            }
        }
    }
}

public struct KanbanCursor: Equatable {    public private(set) var column = 0
    public private(set) var row = 0
    public init() {}
    public mutating func select(column: Int, row: Int) { self.column = column; self.row = row }
    public mutating func move(horizontal: Int, vertical: Int, counts: [Int]) {
        guard !counts.isEmpty else { column = 0; row = 0; return }
        column = min(max(column, 0), counts.count - 1)
        if horizontal != 0 {
            var next = column + (horizontal < 0 ? -1 : 1)
            while counts.indices.contains(next), counts[next] == 0 { next += horizontal < 0 ? -1 : 1 }
            if counts.indices.contains(next) { column = next }
        }
        if counts[column] == 0, let first = counts.firstIndex(where: { $0 > 0 }) { column = first }
        row = min(max(row + vertical, 0), max(0, counts[column] - 1))
    }
}
