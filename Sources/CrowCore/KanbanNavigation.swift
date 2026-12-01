import Foundation

public struct KanbanCursor: Equatable {
    public private(set) var column = 0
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
