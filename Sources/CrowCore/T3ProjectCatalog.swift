import Foundation

/// Source-configured T3 Code projects.
///
/// Crow cannot enumerate T3 Code projects through a supported public API. The
/// owner registers the projects they want in a small JSON file and points
/// `CROW_T3_PROJECTS_PATH` at it (or keeps it at the default location below).
/// A `repository` (`owner/name`) enables the manual draft link; `path` or a
/// real T3 project `id` enables the supported `t3 thread start` CLI used by
/// automation. `provider` and `model` are optional defaults.
public enum T3ProjectCatalog {
    public struct Entry: Codable, Equatable {
        public var id: String?
        public var title: String
        public var repository: String?
        public var path: String?
        public var provider: String?
        public var model: String?
        public init(id: String? = nil, title: String, repository: String?, path: String? = nil, provider: String? = nil, model: String? = nil) {
            self.id = id
            self.title = title
            self.repository = repository
            self.path = path
            self.provider = provider
            self.model = model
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
            T3Project(
                id: entry.id ?? "project-\(index)",
                title: entry.title,
                repository: entry.repository,
                path: entry.path,
                provider: entry.provider,
                model: entry.model,
                cliTarget: entry.path?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == false
                    || entry.id?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == false
            )
        }
    }

    /// Actionable guidance used when the catalog cannot supply a usable project.
    public static func configurationGuidance(path: String? = ProcessInfo.processInfo.environment["CROW_T3_PROJECTS_PATH"]) -> String {
        let resolved = path ?? defaultPath.path
        return "Configure T3 Code projects in \(resolved). The file is a JSON array; each entry needs a title plus a path or T3 project id to start and track, and an owner/name repository to prepare a draft. Set CROW_T3_PROJECTS_PATH to use a different file."
    }
}
