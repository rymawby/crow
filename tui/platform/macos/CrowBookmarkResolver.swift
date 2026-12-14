import Foundation

// Resolves one base64 macOS security-scoped bookmark and prints its path.
// It is invoked only when CROW_BOOKMARK_RESOLVER points at this helper.
guard CommandLine.arguments.count == 2,
      let data = Data(base64Encoded: CommandLine.arguments[1]) else {
    FileHandle.standardError.write(Data("usage: CrowBookmarkResolver <base64-bookmark>\n".utf8))
    exit(2)
}

func resolve(_ data: Data, options: URL.BookmarkResolutionOptions) throws -> URL {
    var stale = false
    return try URL(resolvingBookmarkData: data, options: options, relativeTo: nil, bookmarkDataIsStale: &stale)
}

do {
    let url: URL
    do {
        url = try resolve(data, options: [.withoutUI, .withSecurityScope])
    } catch {
        // Linkage may have stored a non-security-scoped bookmark; retry the
        // ordinary form instead of refusing a bookmark that still resolves.
        url = try resolve(data, options: [.withoutUI])
    }
    let accessed = url.startAccessingSecurityScopedResource()
    defer {
        if accessed { url.stopAccessingSecurityScopedResource() }
    }
    print(url.path)
} catch {
    FileHandle.standardError.write(Data("bookmark resolution failed: \(error.localizedDescription)\n".utf8))
    exit(1)
}
