import Foundation

/// The persisted shape used by standalone Linkage. Crow imports these records
/// without changing the original store, preserving UUIDs so `linkage://` URLs
/// that were already copied into documents keep resolving.
public struct LinkageReference: Codable, Equatable, Hashable, Sendable {
    public var pluginID: String
    public var payload: [String: String]
    public init(pluginID: String, payload: [String: String]) {
        self.pluginID = pluginID
        self.payload = payload
    }
}

public struct LinkageEntry: Codable, Identifiable, Equatable, Hashable, Sendable {
    public var id: UUID
    public var reference: LinkageReference
    public var lastCopiedAt: Date
    public var linkedIDs: Set<UUID>
    public init(id: UUID, reference: LinkageReference, lastCopiedAt: Date, linkedIDs: Set<UUID> = []) {
        self.id = id; self.reference = reference; self.lastCopiedAt = lastCopiedAt; self.linkedIDs = linkedIDs
    }

    private enum CodingKeys: String, CodingKey { case id, reference, lastCopiedAt, linkedIDs, path, bookmark }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(UUID.self, forKey: .id)
        lastCopiedAt = try c.decode(Date.self, forKey: .lastCopiedAt)
        linkedIDs = try c.decodeIfPresent(Set<UUID>.self, forKey: .linkedIDs) ?? []
        if let reference = try c.decodeIfPresent(LinkageReference.self, forKey: .reference) {
            self.reference = reference
        } else {
            // v2 entries stored a Finder path/bookmark directly.
            let path = try c.decode(String.self, forKey: .path)
            var payload = ["path": path]
            if let bookmark = try c.decodeIfPresent(Data.self, forKey: .bookmark) {
                payload["bookmark"] = bookmark.base64EncodedString()
            }
            reference = LinkageReference(pluginID: "finder", payload: payload)
        }
    }
    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(id, forKey: .id)
        try c.encode(reference, forKey: .reference)
        try c.encode(lastCopiedAt, forKey: .lastCopiedAt)
        try c.encode(linkedIDs, forKey: .linkedIDs)
    }
}

/// A Linkage `open` URL resolved against the imported history. Parsing does not
/// open the target; availability is a separate check.
public struct LinkageOpenReference: Equatable, Sendable {
    public enum Lookup: Equatable, Sendable {
        case id(UUID)
        case path(String)
        case url(String)
    }
    public var lookup: Lookup
    public var entryID: UUID?
    public var reference: LinkageReference
    public var title: String?
    public var available: Bool
    public var problem: String?
}

public enum LinkageError: Error, LocalizedError, Equatable {
    case unsupportedURL
    case malformedReference(String)
    case unavailable(String)

    public var errorDescription: String? {
        switch self {
        case .unsupportedURL: return "That is not a supported Linkage reference."
        case .malformedReference(let reason): return reason
        case .unavailable(let reason): return reason
        }
    }
}

public enum LinkageURL {
    public static let scheme = "linkage"

    public static func makeOpenURL(id: UUID) -> URL {
        var components = URLComponents()
        components.scheme = scheme
        components.host = "open"
        components.queryItems = [URLQueryItem(name: "id", value: id.uuidString)]
        return components.url ?? URL(string: "linkage://open?id=\(id.uuidString)")!
    }

    /// Copies Linkage's `open` host contract: exactly one of id/path/url.
    public static func parse(_ url: URL) throws -> LinkageOpenReference.Lookup {
        guard url.scheme?.lowercased() == scheme else { throw LinkageError.unsupportedURL }
        guard url.host?.lowercased() == "open" else { throw LinkageError.unsupportedURL }
        guard let components = URLComponents(url: url, resolvingAgainstBaseURL: false) else {
            throw LinkageError.malformedReference("The Linkage URL is malformed.")
        }
        guard components.fragment == nil else {
            throw LinkageError.malformedReference("Linkage references cannot contain a fragment.")
        }
        let items = components.queryItems ?? []
        let known = Set(["id", "path", "url"])
        guard items.allSatisfy({ known.contains($0.name) }) else {
            throw LinkageError.malformedReference("The Linkage URL contains an unsupported parameter.")
        }
        guard Set(items.map(\.name)).count == items.count else {
            throw LinkageError.malformedReference("The Linkage URL repeats a parameter.")
        }
        guard items.count == 1, let item = items.first, let value = item.value?.trimmingCharacters(in: .whitespacesAndNewlines), !value.isEmpty else {
            throw LinkageError.malformedReference("A Linkage open URL needs one id, path, or url parameter.")
        }
        switch item.name {
        case "id":
            guard let id = UUID(uuidString: value) else {
                throw LinkageError.malformedReference("That Linkage identifier is not a UUID.")
            }
            return .id(id)
        case "path":
            return .path(value)
        default:
            guard let parsed = URL(string: value), parsed.scheme != nil else {
                throw LinkageError.malformedReference("That Linkage URL target is not a valid URL.")
            }
            return .url(value)
        }
    }

    public static func resolve(_ url: URL, history: [LinkageEntry]) throws -> LinkageOpenReference {
        let lookup = try parse(url)
        switch lookup {
        case .id(let id):
            guard let entry = history.first(where: { $0.id == id }) else {
                return LinkageOpenReference(lookup: lookup, entryID: id, reference: LinkageReference(pluginID: "unknown", payload: ["id": id.uuidString]), title: nil, available: false, problem: "This Linkage entry is not in the imported history.")
            }
            return describe(lookup: lookup, entryID: id, reference: entry.reference)
        case .path(let path):
            let reference = LinkageReference(pluginID: "finder", payload: ["path": (path as NSString).expandingTildeInPath])
            return describe(lookup: lookup, entryID: nil, reference: entryMerged(nil, reference))
        case .url(let value):
            return describe(lookup: lookup, entryID: nil, reference: reference(forImportedURL: value, title: nil))
        }
    }

    public static func reference(forImportedURL value: String, title: String?) -> LinkageReference {
        let lower = value.lowercased()
        if lower.hasPrefix("outlook://") || lower.hasPrefix("ms-outlook://") {
            var payload = ["url": value]
            if let title, !title.isEmpty { payload["subject"] = title }
            return LinkageReference(pluginID: "outlook", payload: payload)
        }
        if lower.hasPrefix("obsidian://") {
            var payload = ["url": value]
            if let components = URLComponents(string: value) {
                if let vault = components.queryItems?.first(where: { $0.name == "vault" })?.value, !vault.isEmpty { payload["vault"] = vault }
                if let file = components.queryItems?.first(where: { ["file", "filepath"].contains($0.name) })?.value, !file.isEmpty { payload["file"] = file }
            }
            if let title, !title.isEmpty, payload["file"] == nil { payload["file"] = title }
            return LinkageReference(pluginID: "obsidian", payload: payload)
        }
        var payload = ["url": value]
        if let title, !title.isEmpty { payload["title"] = title }
        return LinkageReference(pluginID: "url", payload: payload)
    }

    private static func entryMerged(_ entry: LinkageEntry?, _ incoming: LinkageReference) -> LinkageReference {
        guard var reference = entry?.reference else { return incoming }
        for (key, value) in incoming.payload where reference.payload[key] == nil { reference.payload[key] = value }
        return reference
    }

    private static func describe(lookup: LinkageOpenReference.Lookup, entryID: UUID?, reference: LinkageReference) -> LinkageOpenReference {
        let currentPath = resolvedFilePath(for: reference)
        let title: String?
        switch reference.pluginID {
        case "finder":
            title = currentPath.map { ($0 as NSString).lastPathComponent }
        case "url":
            title = reference.payload["title"].flatMap(nonEmpty) ?? reference.payload["url"].flatMap { URL(string: $0)?.host }
        case "obsidian":
            title = reference.payload["file"].flatMap(nonEmpty) ?? reference.payload["url"].flatMap(nonEmpty)
        case "outlook":
            title = reference.payload["subject"].flatMap(nonEmpty) ?? reference.payload["url"].flatMap(nonEmpty)
        default:
            title = reference.payload["title"].flatMap(nonEmpty) ?? reference.payload["url"].flatMap(nonEmpty)
        }
        var available = true
        var problem: String?
        switch reference.pluginID {
        case "finder":
            if let currentPath {
                available = FileManager.default.fileExists(atPath: currentPath)
                if !available { problem = "The linked file could not be found." }
            } else {
                available = false
                problem = "The linked file reference is unavailable."
            }
        case "url", "outlook":
            if let raw = reference.payload["url"], URL(string: raw) != nil { available = true }
            else { available = false; problem = "The linked URL is unavailable." }
        case "obsidian":
            available = reference.payload["file"] != nil || reference.payload["url"] != nil
            if !available { problem = "The linked Obsidian note is unavailable." }
        default:
            available = false
            problem = "No importer can open this reference."
        }
        return LinkageOpenReference(lookup: lookup, entryID: entryID, reference: reference, title: title, available: available, problem: problem)
    }

    public static func resolvedFilePath(for reference: LinkageReference) -> String? {
        if let bookmark = reference.payload["bookmark"], let data = Data(base64Encoded: bookmark) {
            var stale = false
            if let url = try? URL(resolvingBookmarkData: data, options: [], relativeTo: nil, bookmarkDataIsStale: &stale) {
                return url.path
            }
        }
        return reference.payload["path"].flatMap(nonEmpty)
    }

    public static func defaultOpenTargetTitle(_ reference: LinkageReference) -> String? {
        describe(lookup: .path(""), entryID: nil, reference: reference).title
    }

    private static func nonEmpty(_ value: String) -> String? {
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }
}

/// Reads a standalone Linkage preferences plist without modifying it.
public enum LinkageMigration {
    public struct Snapshot: Equatable, Sendable {
        public var entries: [LinkageEntry]
        public var actionHotkey: LinkageHotkey?
        public var historyHotkey: LinkageHotkey?
        public var launchAtLogin: Bool?
        public var problem: String?
        public init(entries: [LinkageEntry], actionHotkey: LinkageHotkey? = nil, historyHotkey: LinkageHotkey? = nil, launchAtLogin: Bool? = nil, problem: String? = nil) {
            self.entries = entries; self.actionHotkey = actionHotkey; self.historyHotkey = historyHotkey; self.launchAtLogin = launchAtLogin; self.problem = problem
        }
    }

    public static var defaultPlist: URL {
        FileManager.default.homeDirectoryForCurrentUser
            .appendingPathComponent("Library/Preferences/com.linkage.Linkage.plist")
    }

    public static func load(fromPlistAt url: URL? = nil) -> Snapshot {
        let plist = url ?? defaultPlist
        guard let data = try? Data(contentsOf: plist),
              let dictionary = try? PropertyListSerialization.propertyList(from: data, options: [], format: nil) as? [String: Any] else {
            return Snapshot(entries: [], problem: "Linkage preferences were not found at \(plist.path).")
        }
        let historyData = (dictionary["linkHistory.entries.v3"] as? Data)
            ?? (dictionary["linkHistory.entries.v2"] as? Data)
        var entries: [LinkageEntry] = []
        if let historyData {
            entries = decodeHistory(historyData)
        }
        let action = (dictionary["hotkey"] as? Data).flatMap(decodeHotkey)
        let history = (dictionary["historyHotkey"] as? Data).flatMap(decodeHotkey)
        let launch = dictionary["launchAtLogin"] as? Bool
        return Snapshot(entries: entries, actionHotkey: action, historyHotkey: history, launchAtLogin: launch)
    }

    public static func decodeHistory(_ data: Data) -> [LinkageEntry] {
        guard let decoded = try? JSONDecoder().decode([LinkageEntry].self, from: data) else { return [] }
        // Preserve UUIDs and loops. Keep the newest occurrence of an ID.
        var seen = Set<UUID>()
        return decoded
            .sorted { $0.lastCopiedAt > $1.lastCopiedAt }
            .filter { seen.insert($0.id).inserted }
    }

    public static func decodeHotkey(_ data: Data) -> LinkageHotkey? {
        struct Legacy: Decodable { var keyCode: UInt16; var modifierFlagsRaw: UInt }
        guard let decoded = try? JSONDecoder().decode(Legacy.self, from: data) else { return nil }
        return LinkageHotkey(keyCode: decoded.keyCode, modifierFlagsRaw: decoded.modifierFlagsRaw)
    }

    /// Merges imported entries into Crow's own store. UUID collisions keep the
    /// newer `lastCopiedAt` entry; loops are unioned so migration is repeat-safe.
    public static func merge(_ imported: [LinkageEntry], into existing: [LinkageEntry]) -> [LinkageEntry] {
        var byID = Dictionary(uniqueKeysWithValues: existing.map { ($0.id, $0) })
        for entry in imported {
            if let current = byID[entry.id] {
                if entry.lastCopiedAt > current.lastCopiedAt {
                    var merged = entry
                    merged.linkedIDs.formUnion(current.linkedIDs)
                    byID[entry.id] = merged
                } else {
                    var merged = current
                    merged.linkedIDs.formUnion(entry.linkedIDs)
                    byID[entry.id] = merged
                }
            } else {
                byID[entry.id] = entry
            }
        }
        return byID.values.sorted { $0.lastCopiedAt > $1.lastCopiedAt }
    }
}

/// A Linkage hotkey preserved across migration. Crow shows it in settings; the
/// app registers the preferred shortcut where macOS permits.
public struct LinkageHotkey: Codable, Equatable, Sendable {
    public var keyCode: UInt16
    public var modifierFlagsRaw: UInt
    public init(keyCode: UInt16, modifierFlagsRaw: UInt) {
        self.keyCode = keyCode; self.modifierFlagsRaw = modifierFlagsRaw
    }
    public var displayString: String {
        var parts: [String] = []
        if modifierFlagsRaw & (1 << 18) != 0 { parts.append("⌃") }
        if modifierFlagsRaw & (1 << 19) != 0 { parts.append("⌥") }
        if modifierFlagsRaw & (1 << 17) != 0 { parts.append("⇧") }
        if modifierFlagsRaw & (1 << 20) != 0 { parts.append("⌘") }
        parts.append(Self.keyName(keyCode))
        return parts.joined()
    }
    private static func keyName(_ code: UInt16) -> String {
        switch code {
        case 0x08: return "C"
        case 0x25: return "L"
        default: return "Key \(code)"
        }
    }
}
