import Foundation

public indirect enum LeaderNode: Equatable {
    case action(String, String, String)
    case group(String, String, [LeaderNode])

    public var key: String { switch self { case .action(let key, _, _), .group(let key, _, _): return key } }
    public var label: String { switch self { case .action(_, let label, _), .group(_, let label, _): return label } }
    public var actionID: String? { if case .action(_, _, let id) = self { return id }; return nil }
    public var children: [LeaderNode]? { if case .group(_, _, let children) = self { return children }; return nil }
}

/// Source-registered command declarations. Both rendering and routing use the
/// same validated tree, so a visible binding is always an executable binding.
public struct LeaderRegistry {
    public enum ValidationError: Error, Equatable { case duplicateKey, invalidKey, duplicateActionID }
    public let nodes: [LeaderNode]
    public init(nodes: [LeaderNode]) throws {
        var actionIDs = Set<String>()
        func validate(_ nodes: [LeaderNode]) throws {
            var keys = Set<String>()
            for node in nodes {
                guard node.key.count == 1, node.key.rangeOfCharacter(from: .alphanumerics) != nil else { throw ValidationError.invalidKey }
                guard keys.insert(node.key).inserted else { throw ValidationError.duplicateKey }
                if let id = node.actionID {
                    guard actionIDs.insert(id).inserted else { throw ValidationError.duplicateActionID }
                }
                if let children = node.children { try validate(children) }
            }
        }
        try validate(nodes)
        self.nodes = nodes
    }
}

public struct LeaderSession {
    public enum Result: Equatable { case branch, action(String), closed }
    public let origin: String
    public private(set) var levels: [[LeaderNode]]
    public private(set) var isOpen = true
    public var nodes: [LeaderNode] { levels.last ?? [] }
    public var path: [String] { levels.map { $0.map(\.label).joined(separator: " / ") } }
    public init(registry: LeaderRegistry, origin: String) { self.origin = origin; self.levels = [registry.nodes] }
    public mutating func input(_ key: String, currentOrigin: String) -> Result {
        guard isOpen, origin == currentOrigin,
              let node = nodes.first(where: { $0.key == key }) ?? nodes.first(where: { $0.key == key.lowercased() }) else {
            isOpen = false
            return .closed
        }
        switch node {
        case .group(_, _, let children): levels.append(children); return .branch
        case .action(_, _, let id): isOpen = false; return .action(id)
        }
    }
    @discardableResult public mutating func back() -> Bool {
        if levels.count > 1 { levels.removeLast(); return true }
        isOpen = false
        return false
    }
}
