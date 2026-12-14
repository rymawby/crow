import Foundation
import CryptoKit
#if canImport(UniformTypeIdentifiers)
import UniformTypeIdentifiers
#endif

/// The manifest Alfred writes into Crow's app-owned staging directory. The
/// capture URL contains only the opaque token, so selected text and file paths
/// never appear in a URL, shell command or log.
public struct CaptureStagingManifest: Codable, Equatable, Sendable {
    public var version: Int
    public var requestID: String?
    public var title: String?
    public var origin: String?
    public var body: String?
    public var url: String?
    public var link: String?
    public var newMarkdown: Bool
    public var files: [CaptureStagedFile]
    public init(version: Int = 1, requestID: String? = nil, title: String? = nil, origin: String? = nil, body: String? = nil, url: String? = nil, link: String? = nil, newMarkdown: Bool = false, files: [CaptureStagedFile] = []) {
        self.version = version; self.requestID = requestID; self.title = title
        self.origin = origin; self.body = body; self.url = url; self.link = link
        self.newMarkdown = newMarkdown; self.files = files
    }
    private enum CodingKeys: String, CodingKey { case version, requestID, title, origin, body, url, link, newMarkdown, files }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        version = try c.decodeIfPresent(Int.self, forKey: .version) ?? 1
        requestID = try c.decodeIfPresent(String.self, forKey: .requestID)
        title = try c.decodeIfPresent(String.self, forKey: .title)
        origin = try c.decodeIfPresent(String.self, forKey: .origin)
        body = try c.decodeIfPresent(String.self, forKey: .body)
        url = try c.decodeIfPresent(String.self, forKey: .url)
        link = try c.decodeIfPresent(String.self, forKey: .link)
        newMarkdown = try c.decodeIfPresent(Bool.self, forKey: .newMarkdown) ?? false
        files = try c.decodeIfPresent([CaptureStagedFile].self, forKey: .files) ?? []
    }
}

public struct CaptureStagedFile: Codable, Equatable, Sendable {
    /// The name shown in Inbox and written into a filed note.
    public var name: String
    /// A single file name inside the token directory. Paths are never accepted.
    public var file: String
    public init(name: String, file: String) { self.name = name; self.file = file }
}

public struct CaptureStagedAttachment: Equatable, Sendable {
    public var name: String
    public var url: URL
    public var byteCount: Int64
    public var digest: String
    public var isImage: Bool
    public init(name: String, url: URL, byteCount: Int64, digest: String, isImage: Bool) {
        self.name = name; self.url = url; self.byteCount = byteCount; self.digest = digest; self.isImage = isImage
    }
}

public struct ResolvedStagedCapture: Equatable, Sendable {
    public var request: AddCardRequest
    public var files: [CaptureStagedAttachment]
    public var stagingDirectory: URL
    public init(request: AddCardRequest, files: [CaptureStagedAttachment], stagingDirectory: URL) {
        self.request = request; self.files = files; self.stagingDirectory = stagingDirectory
    }
}

public enum CaptureStagingError: Error, LocalizedError, Equatable {
    case invalidToken
    case unavailable(String)
    case invalidManifest(String)
    case unsafeFile(String)
    case fileTooLarge(String)

    public var errorDescription: String? {
        switch self {
        case .invalidToken: return "The staged capture token is invalid."
        case .unavailable(let reason): return reason
        case .invalidManifest(let reason): return reason
        case .unsafeFile(let reason): return reason
        case .fileTooLarge(let name): return "“\(name)” is larger than the 50 MB capture limit."
        }
    }
}

public enum CaptureStaging {
    public static let manifestName = "capture.json"
    public static let maxFileBytes: Int64 = 50 * 1024 * 1024
    public static let maxTotalBytes: Int64 = 200 * 1024 * 1024
    public static let maxFiles = 20
    public static let maxManifestBytes = 1_048_576

    public static func load(token: String, root: URL, history: [LinkageEntry]) throws -> ResolvedStagedCapture {
        guard let uuid = UUID(uuidString: token) else { throw CaptureStagingError.invalidToken }
        let normalizedToken = uuid.uuidString.lowercased()
        let root = root.resolvingSymlinksInPath().standardizedFileURL
        let directory = root.appendingPathComponent(normalizedToken, isDirectory: true)
        guard isContained(directory, in: root) else { throw CaptureStagingError.invalidToken }
        guard let directoryValues = try? directory.resourceValues(forKeys: [.isDirectoryKey, .isSymbolicLinkKey]),
              directoryValues.isDirectory == true, directoryValues.isSymbolicLink != true else {
            throw CaptureStagingError.unavailable("The staged capture is no longer available. Try the capture again from Alfred.")
        }
        let manifestURL = directory.appendingPathComponent(manifestName)
        guard let manifestValues = try? manifestURL.resourceValues(forKeys: [.isRegularFileKey, .isSymbolicLinkKey, .fileSizeKey]),
              manifestValues.isRegularFile == true, manifestValues.isSymbolicLink != true else {
            throw CaptureStagingError.invalidManifest("The staged capture has no readable manifest.")
        }
        guard Int64(manifestValues.fileSize ?? 0) <= Int64(maxManifestBytes) else {
            throw CaptureStagingError.invalidManifest("The staged capture manifest is too large.")
        }
        let manifest: CaptureStagingManifest
        do { manifest = try JSONDecoder().decode(CaptureStagingManifest.self, from: Data(contentsOf: manifestURL)) }
        catch { throw CaptureStagingError.invalidManifest("The staged capture manifest could not be read.") }
        guard manifest.version == 1 else {
            throw CaptureStagingError.invalidManifest("This capture was staged by an unsupported workflow version.")
        }
        guard manifest.files.count <= maxFiles else {
            throw CaptureStagingError.invalidManifest("Select at most \(maxFiles) files for one capture.")
        }
        if let body = manifest.body {
            guard !body.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
                throw CaptureStagingError.invalidManifest("The staged capture body is empty.")
            }
            guard body.utf8.count <= 1_000_000 else {
                throw CaptureStagingError.invalidManifest("The staged capture text is too large.")
            }
        }
        if manifest.url != nil && manifest.link != nil {
            throw CaptureStagingError.invalidManifest("Use either a web url or a Linkage link, not both.")
        }
        var request = AddCardRequest(
            title: normalized(manifest.title),
            origin: normalized(manifest.origin) ?? "Alfred",
            body: manifest.body,
            sourceURL: normalized(manifest.url),
            stagedToken: normalizedToken,
            newMarkdown: manifest.newMarkdown,
            requestID: normalized(manifest.requestID)
        )
        if let rawURL = request.sourceURL {
            guard let parsed = URL(string: rawURL), let scheme = parsed.scheme?.lowercased(),
                  scheme == "http" || scheme == "https", parsed.host?.isEmpty == false,
                  rawURL.utf8.count <= 8_192 else {
                throw CaptureStagingError.invalidManifest("The staged url is not a valid HTTP(S) address.")
            }
        }
        if let rawLink = normalized(manifest.link) {
            guard let linkURL = URL(string: rawLink), linkURL.scheme?.lowercased() == LinkageURL.scheme else {
                throw CaptureStagingError.invalidManifest("The staged Linkage reference is not a linkage://open URL.")
            }
            do { request.link = try LinkageURL.resolve(linkURL, history: history) }
            catch { throw CaptureStagingError.invalidManifest((error as? LocalizedError)?.errorDescription ?? "The staged Linkage reference is malformed.") }
            request.rawLink = rawLink
        }
        var resolved: [CaptureStagedAttachment] = []
        var total: Int64 = 0
        var seen = Set<String>()
        var unavailable: [String] = []
        for entry in manifest.files {
            let file = entry.file.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !file.isEmpty, !file.contains("/"), !file.contains("\\"), file != ".", file != "..",
                  !file.contains("\0") else {
                throw CaptureStagingError.unsafeFile("The staged file name “\(entry.file)” is not allowed.")
            }
            guard seen.insert(file).inserted else {
                throw CaptureStagingError.unsafeFile("The staged file “\(file)” is listed twice.")
            }
            let url = directory.appendingPathComponent(file)
            guard isContained(url, in: directory) else {
                throw CaptureStagingError.unsafeFile("The staged file “\(file)” is outside the capture directory.")
            }
            guard let values = try? url.resourceValues(forKeys: [.isRegularFileKey, .isSymbolicLinkKey, .fileSizeKey]),
                  values.isRegularFile == true, values.isSymbolicLink != true else {
                unavailable.append(entry.name.isEmpty ? file : entry.name)
                continue
            }
            let size = Int64(values.fileSize ?? 0)
            guard size <= maxFileBytes else { throw CaptureStagingError.fileTooLarge(entry.name) }
            total += size
            guard total <= maxTotalBytes else {
                throw CaptureStagingError.invalidManifest("The staged files exceed the 200 MB total capture limit.")
            }
            let digest: String
            do { digest = try FileDigest.sha256Hex(of: url) }
            catch { unavailable.append("\(entry.name.isEmpty ? file : entry.name) (\(error.localizedDescription))"); continue }
            let name = safeDisplayName(entry.name.isEmpty ? file : entry.name)
            resolved.append(CaptureStagedAttachment(name: name, url: url, byteCount: size, digest: digest, isImage: isImage(file: file, name: name)))
        }
        guard unavailable.isEmpty else {
            throw CaptureStagingError.unavailable("These staged files are missing or unreadable: \(unavailable.joined(separator: ", ")).")
        }
        request.attachmentDescriptors = resolved.map { CaptureAttachmentDescriptor(name: $0.name, byteCount: $0.byteCount, digest: $0.digest) }
        return ResolvedStagedCapture(request: request, files: resolved, stagingDirectory: directory)
    }

    /// Removes only a token directory that resolves inside the staging root.
    public static func remove(token: String, root: URL) {
        guard let uuid = UUID(uuidString: token) else { return }
        let root = root.resolvingSymlinksInPath().standardizedFileURL
        let directory = root.appendingPathComponent(uuid.uuidString.lowercased(), isDirectory: true)
        guard isContained(directory, in: root) else { return }
        try? FileManager.default.removeItem(at: directory)
    }

    /// Staging is a single-use hand-off. Clean up abandoned requests after a day.
    public static func cleanup(root: URL, olderThan: TimeInterval = 86_400, now: Date = Date()) {
        guard let entries = try? FileManager.default.contentsOfDirectory(at: root, includingPropertiesForKeys: [.contentModificationDateKey, .isDirectoryKey]) else { return }
        for entry in entries {
            guard let values = try? entry.resourceValues(forKeys: [.contentModificationDateKey, .isDirectoryKey]),
                  values.isDirectory == true,
                  let modified = values.contentModificationDate,
                  now.timeIntervalSince(modified) > olderThan else { continue }
            try? FileManager.default.removeItem(at: entry)
        }
    }

    private static func safeDisplayName(_ name: String) -> String {
        let base = URL(fileURLWithPath: name).lastPathComponent
        var value = base.replacingOccurrences(of: "/", with: "-").replacingOccurrences(of: "\\", with: "-")
        value = value.trimmingCharacters(in: CharacterSet(charactersIn: ". "))
        if value.isEmpty { value = "Attachment" }
        if value.count > 120 { value = String(value.prefix(120)) }
        return value
    }

    private static func isImage(file: String, name: String) -> Bool {
        #if canImport(UniformTypeIdentifiers)
        if let type = UTType(filenameExtension: URL(fileURLWithPath: name).pathExtension) { return type.conforms(to: .image) }
        #endif
        return ["png", "jpg", "jpeg", "gif", "heic", "heif", "tiff", "tif", "webp", "bmp", "svg"].contains(URL(fileURLWithPath: name).pathExtension.lowercased())
    }

    private static func normalized(_ value: String?) -> String? {
        guard let value else { return nil }
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }

    private static func isContained(_ url: URL, in root: URL) -> Bool {
        let resolved = url.standardizedFileURL
        return resolved.path == root.path || resolved.path.hasPrefix(root.path + "/")
    }
}

/// Copies staged files into Crow's durable attachment store. A batch is
/// all-or-nothing so a partial failure cannot look like a successful capture.
public struct CaptureAttachmentImporter {
    public let root: URL
    public init(root: URL) { self.root = root }

    public func importAttachments(_ files: [CaptureStagedAttachment], batchID: UUID = UUID()) throws -> [InboxAttachment] {
        guard !files.isEmpty else { return [] }
        let root = root.standardizedFileURL
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
        let batch = root.appendingPathComponent(batchID.uuidString.lowercased(), isDirectory: true)
        do {
            try FileManager.default.createDirectory(at: batch, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
        } catch {
            throw CaptureAttachmentError.failure("The attachment store could not be prepared: \(error.localizedDescription)")
        }
        var imported: [InboxAttachment] = []
        do {
            for (index, file) in files.enumerated() {
                let destination = uniqueDestination(in: batch, name: file.name, index: index + 1)
                try copy(file.url, to: destination)
                let size = (try? destination.resourceValues(forKeys: [.fileSizeKey]).fileSize).map(Int64.init) ?? 0
                guard size == file.byteCount, try FileDigest.sha256Hex(of: destination) == file.digest else {
                    throw CaptureAttachmentError.failure("“\(file.name)” could not be verified after copying.")
                }
                imported.append(InboxAttachment(name: file.name, path: destination.path, byteCount: size, isImage: file.isImage))
            }
            return imported
        } catch {
            try? FileManager.default.removeItem(at: batch)
            throw error
        }
    }

    public func remove(batchID: UUID) {
        try? FileManager.default.removeItem(at: root.appendingPathComponent(batchID.uuidString.lowercased(), isDirectory: true))
    }

    private func copy(_ source: URL, to destination: URL) throws {
        do {
            try FileManager.default.copyItem(at: source, to: destination)
        } catch {
            throw CaptureAttachmentError.failure("“\(source.lastPathComponent)” could not be copied into Crow: \(error.localizedDescription)")
        }
    }

    private func uniqueDestination(in directory: URL, name: String, index: Int) -> URL {
        let safe = safeFileName(name)
        var candidate = directory.appendingPathComponent(safe)
        var suffix = 2
        while FileManager.default.fileExists(atPath: candidate.path) {
            candidate = directory.appendingPathComponent("\(index)-\(suffix)-\(safe)")
            suffix += 1
        }
        return candidate
    }

    private func safeFileName(_ name: String) -> String {
        let base = URL(fileURLWithPath: name).lastPathComponent
        var value = base.replacingOccurrences(of: ":", with: "-").replacingOccurrences(of: "/", with: "-")
        value = value.trimmingCharacters(in: CharacterSet(charactersIn: ". "))
        if value.isEmpty { value = "Attachment" }
        if value.count > 120 { value = String(value.prefix(120)) }
        return value
    }
}

public enum CaptureAttachmentError: Error, LocalizedError, Equatable {
    case failure(String)
    public var errorDescription: String? {
        switch self { case .failure(let reason): return reason }
    }
}

public enum FileDigest {
    public static func sha256Hex(of url: URL) throws -> String {
        let handle = try FileHandle(forReadingFrom: url)
        defer { try? handle.close() }
        var hasher = SHA256()
        while true {
            let data = try handle.read(upToCount: 1_048_576) ?? Data()
            if data.isEmpty { break }
            hasher.update(data: data)
        }
        return hasher.finalize().map { String(format: "%02x", $0) }.joined()
    }
}
