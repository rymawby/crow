import Foundation

/// Source-configured T3 Code projects.
///
/// Crow cannot enumerate T3 Code projects through a supported public API. The
/// owner registers the projects they want in a small JSON file and points
/// `CROW_T3_PROJECTS_PATH` at it (or keeps it at the default location below).
/// A project needs a `owner/name` repository identity because that is the only
/// project selector T3 Code's prompt links accept.
public enum T3ProjectCatalog {
    public struct Entry: Codable, Equatable {
        public var id: String?
        public var title: String
        public var repository: String?
        public init(id: String? = nil, title: String, repository: String?) {
            self.id = id
            self.title = title
            self.repository = repository
        }
    }

    public static var defaultPath: URL {
        FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
            .appendingPathComponent("Crow/t3-projects.json")
    }

    public static func load(
        path: String? = ProcessInfo.processInfo.environment["CROW_T3_PROJECTS_PATH"],
        inlineJSON: String? = ProcessInfo.processInfo.environment["CROW_T3_PROJECTS"]
    ) -> [T3Project] {
        if let inlineJSON, let data = inlineJSON.data(using: .utf8), let projects = decode(data) { return projects }
        let url = path.map { URL(fileURLWithPath: $0) } ?? defaultPath
        guard let data = try? Data(contentsOf: url) else { return [] }
        return decode(data) ?? []
    }

    public static func decode(_ data: Data) -> [T3Project]? {
        guard let entries = try? JSONDecoder().decode([Entry].self, from: data) else { return nil }
        return entries.enumerated().map { index, entry in
            T3Project(id: entry.id ?? "project-\(index)", title: entry.title, repository: entry.repository)
        }
    }
}
