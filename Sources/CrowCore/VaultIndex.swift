import Foundation

public enum VaultIndex {
    /// Index names only; do not follow symlinks or inspect Markdown contents.
    public static func markdownFiles(in directory: URL) throws -> [URL] {
        let root = directory.resolvingSymlinksInPath().standardizedFileURL
        let keys: Set<URLResourceKey> = [.isRegularFileKey, .isSymbolicLinkKey, .isDirectoryKey]
        guard let enumerator = FileManager.default.enumerator(at: root, includingPropertiesForKeys: Array(keys), options: [.skipsHiddenFiles], errorHandler: { _, _ in true }) else { throw CocoaError(.fileReadNoPermission) }
        var result: [URL] = []
        for case let url as URL in enumerator {
            let attributes = try url.resourceValues(forKeys: keys)
            if attributes.isSymbolicLink == true { if attributes.isDirectory == true { enumerator.skipDescendants() }; continue }
            if attributes.isRegularFile == true && url.pathExtension.lowercased() == "md" { result.append(url.standardizedFileURL) }
        }
        return result.sorted { $0.path.localizedStandardCompare($1.path) == .orderedAscending }
    }
}
