import Foundation
#if canImport(CryptoKit)
import CryptoKit
#endif

/// A decoded `crow://add-card` request. `rawLink` is kept verbatim so the
/// original Linkage reference survives filing and relaunch.
public struct AddCardRequest: Equatable, Sendable {
    public var title: String?
    public var origin: String?
    public var rawLink: String?
    public var link: LinkageOpenReference?
    public var body: String?
    public var sourceURL: String?
    /// A staged hand-off token. Its manifest supplies the body and files; the
    /// URL never contains attachment paths or image bytes.
    public var stagedToken: String?
    public var attachmentDescriptors: [CaptureAttachmentDescriptor]
    public var newMarkdown: Bool
    public var requestID: String?

    public init(title: String? = nil, origin: String? = nil, rawLink: String? = nil, link: LinkageOpenReference? = nil, body: String? = nil, sourceURL: String? = nil, stagedToken: String? = nil, attachmentDescriptors: [CaptureAttachmentDescriptor] = [], newMarkdown: Bool = false, requestID: String? = nil) {
        self.title = title; self.origin = origin; self.rawLink = rawLink
        self.link = link; self.body = body; self.sourceURL = sourceURL
        self.stagedToken = stagedToken; self.attachmentDescriptors = attachmentDescriptors
        self.newMarkdown = newMarkdown; self.requestID = requestID
    }

    public var effectiveTitle: String? {
        Self.normalized(title) ?? link?.title
    }
    public var missingTitle: Bool { effectiveTitle == nil }
    public var canonicalPayload: String {
        var parts = [Self.normalized(title) ?? "", Self.normalized(origin) ?? "", rawLink ?? "", newMarkdown ? "true" : "false"]
        // Old payloads stay byte-for-byte compatible so request ids saved by an
        // earlier Crow build still resolve. New fields only participate when used.
        if body != nil || sourceURL != nil || !attachmentDescriptors.isEmpty {
            parts.append(body ?? "")
            parts.append(sourceURL ?? "")
            let attachments = attachmentDescriptors.map(\.canonicalToken).joined(separator: "\u{1D}")
            if !attachments.isEmpty { parts.append(attachments) }
        }
        return parts.joined(separator: "\u{1F}")
    }
    private static func normalized(_ value: String?) -> String? {
        guard let value else { return nil }
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }
}

public struct CaptureAttachmentDescriptor: Equatable, Sendable {
    public var name: String
    public var byteCount: Int64
    public var digest: String
    public init(name: String, byteCount: Int64, digest: String) {
        self.name = name; self.byteCount = byteCount; self.digest = digest
    }
    public var canonicalToken: String { "\(name)\u{1E}\(byteCount)\u{1E}\(digest)" }
}

public enum CaptureURLParse: Equatable, Sendable {
    case request(AddCardRequest)
    /// A staged manifest token. The caller loads it from Crow's app-owned
    /// staging root; the URL itself carries no paths or content.
    case staged(String)
    case malformed(String)
    case blocked(String)
}

public enum CrowCaptureURL {
    public static let scheme = "crow"
    public static let host = "add-card"
    public static let knownParameters: Set<String> = ["title", "origin", "link", "body", "url", "newMarkdown", "requestId", "staged"]

    public static func make(title: String? = nil, origin: String? = nil, link: URL? = nil, body: String? = nil, sourceURL: String? = nil, newMarkdown: Bool? = nil, requestID: String? = nil) -> URL {
        var components = URLComponents()
        components.scheme = scheme
        components.host = host
        var items: [URLQueryItem] = []
        if let title { items.append(URLQueryItem(name: "title", value: title)) }
        if let origin { items.append(URLQueryItem(name: "origin", value: origin)) }
        if let link { items.append(URLQueryItem(name: "link", value: link.absoluteString)) }
        if let body { items.append(URLQueryItem(name: "body", value: body)) }
        if let sourceURL { items.append(URLQueryItem(name: "url", value: sourceURL)) }
        if let newMarkdown { items.append(URLQueryItem(name: "newMarkdown", value: newMarkdown ? "true" : "false")) }
        if let requestID { items.append(URLQueryItem(name: "requestId", value: requestID)) }
        components.queryItems = items
        components.percentEncodedQuery = components.percentEncodedQuery?.replacingOccurrences(of: "+", with: "%2B")
        return components.url ?? URL(string: "crow://add-card")!
    }

    public static func makeStaged(token: String) -> URL {
        var components = URLComponents()
        components.scheme = scheme
        components.host = host
        components.queryItems = [URLQueryItem(name: "staged", value: token)]
        return components.url ?? URL(string: "crow://add-card")!
    }

    public static func parse(_ url: URL, history: [LinkageEntry]) -> CaptureURLParse {
        guard url.scheme?.lowercased() == scheme else {
            return .blocked("Only crow://add-card URLs are accepted.")
        }
        guard url.host?.lowercased() == host else {
            return .blocked("Unsupported Crow action. Use crow://add-card.")
        }
        guard url.fragment == nil else {
            return .malformed("Crow capture URLs cannot contain a fragment.")
        }
        guard let components = URLComponents(url: url, resolvingAgainstBaseURL: false) else {
            return .malformed("The Crow URL contains malformed percent encoding.")
        }
        let items = components.queryItems ?? []
        var values: [String: String] = [:]
        for item in items {
            if item.name == "board" || item.name == "column" {
                return .blocked("Every Crow capture goes to Inbox; board and column routing is not supported.")
            }
            guard knownParameters.contains(item.name) else {
                return .malformed("Unsupported Crow capture parameter “\(item.name)”.")
            }
            guard values[item.name] == nil else {
                return .malformed("The Crow capture URL repeats “\(item.name)”.")
            }
            guard let value = item.value else {
                return .malformed("The Crow capture parameter “\(item.name)” has no value.")
            }
            values[item.name] = value
        }
        if values["staged"] != nil {
            guard items.count == 1 else {
                return .malformed("A staged capture carries its values in the manifest; do not combine it with other parameters.")
            }
            guard let token = normalized(values["staged"]), let uuid = UUID(uuidString: token) else {
                return .malformed("The staged capture token is invalid.")
            }
            return .staged(uuid.uuidString.lowercased())
        }
        let newMarkdown: Bool
        switch values["newMarkdown"] {
        case nil, "false"?: newMarkdown = false
        case "true"?: newMarkdown = true
        default: return .malformed("newMarkdown must be true or false.")
        }
        var request = AddCardRequest(
            title: normalized(values["title"]),
            origin: normalized(values["origin"]),
            newMarkdown: newMarkdown,
            requestID: normalized(values["requestId"])
        )
        if let body = values["body"] {
            guard !body.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
                return .malformed("The body must not be empty.")
            }
            guard body.utf8.count <= 1_000_000 else {
                return .malformed("The captured text is too large.")
            }
            request.body = body
        }
        if let rawURL = normalized(values["url"]) {
            guard let parsed = URL(string: rawURL), let scheme = parsed.scheme?.lowercased(),
                  scheme == "http" || scheme == "https", parsed.host?.isEmpty == false,
                  rawURL.utf8.count <= 8_192 else {
                return .malformed("The url must be a valid HTTP(S) address.")
            }
            request.sourceURL = rawURL
        }
        if let raw = normalized(values["link"]) {
            guard request.sourceURL == nil else {
                return .malformed("Use either a web url or a Linkage link, not both.")
            }
            guard let linkURL = URL(string: raw), linkURL.scheme?.lowercased() == LinkageURL.scheme else {
                return .malformed("The link must be a valid linkage://open reference.")
            }
            do {
                request.link = try LinkageURL.resolve(linkURL, history: history)
            } catch {
                return .malformed((error as? LocalizedError)?.errorDescription ?? "The Linkage reference is malformed.")
            }
            request.rawLink = raw
        }
        return .request(request)
    }

    private static func normalized(_ value: String?) -> String? {
        guard let value else { return nil }
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }
}

/// A durable copy of a captured file. The original selected file is never
/// modified or deleted; this path points at Crow's attachment store.
public struct InboxAttachment: Codable, Identifiable, Equatable, Sendable {
    public var id: UUID
    public var name: String
    public var path: String
    public var byteCount: Int64
    public var isImage: Bool
    public init(id: UUID = UUID(), name: String, path: String, byteCount: Int64, isImage: Bool) {
        self.id = id; self.name = name; self.path = path; self.byteCount = byteCount; self.isImage = isImage
    }
    private enum CodingKeys: String, CodingKey { case id, name, path, byteCount, isImage }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(UUID.self, forKey: .id) ?? UUID()
        name = try c.decode(String.self, forKey: .name)
        path = try c.decode(String.self, forKey: .path)
        byteCount = try c.decodeIfPresent(Int64.self, forKey: .byteCount) ?? 0
        isImage = try c.decodeIfPresent(Bool.self, forKey: .isImage) ?? false
    }
    public var url: URL { URL(fileURLWithPath: path) }
}

/// A persistent Inbox arrival. The Linkage reference and origin are Inbox
/// metadata; a backing Markdown note is independent and optional.
public struct InboxItem: Codable, Identifiable, Equatable, Sendable {
    public var id: UUID
    public var title: String
    public var origin: String?
    public var rawLink: String?
    public var reference: LinkageReference?
    public var referenceAvailable: Bool
    public var referenceProblem: String?
    public var body: String?
    public var sourceURL: String?
    public var attachments: [InboxAttachment]
    public var notePath: String?
    public var noteBookmark: Data?
    public var capturedAt: Date
    public var requestID: String?
    public var filedAt: Date?
    public var destinationLabel: String?
    public var destinationIsBoard: Bool
    public var destinationPath: String?
    public var destinationCardID: UUID?
    public var destinationItemID: Int?
    public init(id: UUID = UUID(), title: String, origin: String? = nil, rawLink: String? = nil, reference: LinkageReference? = nil, referenceAvailable: Bool = true, referenceProblem: String? = nil, body: String? = nil, sourceURL: String? = nil, attachments: [InboxAttachment] = [], notePath: String? = nil, noteBookmark: Data? = nil, capturedAt: Date = Date(), requestID: String? = nil) {
        self.id = id; self.title = title; self.origin = origin; self.rawLink = rawLink
        self.reference = reference; self.referenceAvailable = referenceAvailable; self.referenceProblem = referenceProblem
        self.body = body; self.sourceURL = sourceURL; self.attachments = attachments
        self.notePath = notePath; self.noteBookmark = noteBookmark; self.capturedAt = capturedAt
        self.requestID = requestID; destinationIsBoard = false
    }
    private enum CodingKeys: String, CodingKey {
        case id, title, origin, rawLink, reference, referenceAvailable, referenceProblem, body, sourceURL, attachments
        case notePath, noteBookmark, capturedAt, requestID, filedAt, destinationLabel, destinationIsBoard, destinationPath, destinationCardID, destinationItemID
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(UUID.self, forKey: .id)
        title = try c.decode(String.self, forKey: .title)
        origin = try c.decodeIfPresent(String.self, forKey: .origin)
        rawLink = try c.decodeIfPresent(String.self, forKey: .rawLink)
        reference = try c.decodeIfPresent(LinkageReference.self, forKey: .reference)
        referenceAvailable = try c.decodeIfPresent(Bool.self, forKey: .referenceAvailable) ?? true
        referenceProblem = try c.decodeIfPresent(String.self, forKey: .referenceProblem)
        body = try c.decodeIfPresent(String.self, forKey: .body)
        sourceURL = try c.decodeIfPresent(String.self, forKey: .sourceURL)
        attachments = try c.decodeIfPresent([InboxAttachment].self, forKey: .attachments) ?? []
        notePath = try c.decodeIfPresent(String.self, forKey: .notePath)
        noteBookmark = try c.decodeIfPresent(Data.self, forKey: .noteBookmark)
        capturedAt = try c.decode(Date.self, forKey: .capturedAt)
        requestID = try c.decodeIfPresent(String.self, forKey: .requestID)
        filedAt = try c.decodeIfPresent(Date.self, forKey: .filedAt)
        destinationLabel = try c.decodeIfPresent(String.self, forKey: .destinationLabel)
        destinationIsBoard = try c.decodeIfPresent(Bool.self, forKey: .destinationIsBoard) ?? false
        destinationPath = try c.decodeIfPresent(String.self, forKey: .destinationPath)
        destinationCardID = try c.decodeIfPresent(UUID.self, forKey: .destinationCardID)
        destinationItemID = try c.decodeIfPresent(Int.self, forKey: .destinationItemID)
    }
    public var isFiled: Bool { filedAt != nil }
    public var linkURL: URL? { rawLink.flatMap(URL.init(string:)) }
    public var sourceURLValue: URL? { sourceURL.flatMap(URL.init(string:)) }
}

public enum InboxRequestState: String, Codable, Sendable { case reserved, active, filed, removed }

public struct InboxRequestRecord: Codable, Equatable, Sendable {
    public var payload: String
    public var itemID: UUID?
    public var state: InboxRequestState
    public var message: String?
    public init(payload: String, itemID: UUID? = nil, state: InboxRequestState = .reserved, message: String? = nil) {
        self.payload = payload; self.itemID = itemID; self.state = state; self.message = message
    }
}

public struct InboxCaptureOutcome: Equatable, Sendable {
    public var item: InboxItem
    public var created: Bool
    public var state: InboxRequestState
    public var message: String?
    public init(item: InboxItem, created: Bool, state: InboxRequestState, message: String? = nil) {
        self.item = item; self.created = created; self.state = state; self.message = message
    }
}

public enum InboxError: Error, LocalizedError, Equatable {
    case missingTitle
    case requiresCaptureFolder
    case requestMismatch
    case unavailable(String)
    case failure(String)

    public var errorDescription: String? {
        switch self {
        case .missingTitle: return "A title is required before this card can be captured."
        case .requiresCaptureFolder: return "Choose a capture folder before creating a new Markdown note."
        case .requestMismatch: return "That requestId was already used for a different capture."
        case .unavailable(let message): return message
        case .failure(let message): return message
        }
    }
}

extension Workspace {
    /// Starts or resolves a request-scoped capture. No file writes happen here.
    /// The caller supplies a note that has already been created when one is
    /// needed. A reserved record is released by `cancelCapture`.
    public mutating func beginCapture(_ request: AddCardRequest, now: Date = Date()) -> InboxCaptureOutcome {
        if let id = request.requestID, let existing = inboxRequests[id] {
            if existing.payload != request.canonicalPayload {
                return InboxCaptureOutcome(item: placeholderItem(for: request), created: false, state: existing.state, message: InboxError.requestMismatch.errorDescription)
            }
            switch existing.state {
            case .reserved:
                return InboxCaptureOutcome(item: placeholderItem(for: request), created: false, state: .reserved, message: "This capture is already being confirmed.")
            case .active, .filed, .removed:
                if let itemID = existing.itemID, let item = inboxItems.first(where: { $0.id == itemID }) {
                    return InboxCaptureOutcome(item: item, created: false, state: existing.state, message: existing.state == .removed ? "That capture was removed." : existing.state == .filed ? "That capture was already filed." : "That capture already exists.")
                }
                return InboxCaptureOutcome(item: placeholderItem(for: request), created: false, state: existing.state, message: "That capture is no longer in the active Inbox.")
            }
        }
        if let id = request.requestID {
            inboxRequests[id] = InboxRequestRecord(payload: request.canonicalPayload, state: .reserved)
        }
        return InboxCaptureOutcome(item: placeholderItem(for: request), created: true, state: .reserved)
    }

    public mutating func cancelCapture(_ request: AddCardRequest) {
        guard let id = request.requestID, inboxRequests[id]?.state == .reserved else { return }
        inboxRequests.removeValue(forKey: id)
    }

    /// Commits a reserved (or independent) capture. This mutates only Inbox
    /// state; the app persists the workspace afterwards.
    @discardableResult
    public mutating func commitCapture(_ request: AddCardRequest, title: String, notePath: String? = nil, noteBookmark: Data? = nil, reference: LinkageOpenReference? = nil, attachments: [InboxAttachment] = [], now: Date = Date()) -> InboxItem {
        let item = InboxItem(
            title: title,
            origin: request.origin,
            rawLink: request.rawLink,
            reference: reference?.reference ?? request.link?.reference,
            referenceAvailable: reference?.available ?? request.link?.available ?? true,
            referenceProblem: reference?.problem ?? request.link?.problem,
            body: request.body,
            sourceURL: request.sourceURL,
            attachments: attachments,
            notePath: notePath,
            noteBookmark: noteBookmark,
            capturedAt: now,
            requestID: request.requestID
        )
        inboxItems.insert(item, at: 0)
        if let id = request.requestID {
            inboxRequests[id] = InboxRequestRecord(payload: request.canonicalPayload, itemID: item.id, state: .active)
        }
        if let token = request.stagedToken { stagedCaptureTokens[token] = item.id }
        return item
    }

    public mutating func markInboxFiled(_ itemID: UUID, destinationLabel: String, isBoard: Bool, path: String?, cardID: UUID?, itemID destinationItemID: Int?, notePath: String? = nil, now: Date = Date()) {
        guard let index = inboxItems.firstIndex(where: { $0.id == itemID }) else { return }
        inboxItems[index].filedAt = now
        inboxItems[index].destinationLabel = destinationLabel
        inboxItems[index].destinationIsBoard = isBoard
        inboxItems[index].destinationPath = path
        inboxItems[index].destinationCardID = cardID
        inboxItems[index].destinationItemID = destinationItemID
        if let notePath { inboxItems[index].notePath = notePath }
        if let requestID = inboxItems[index].requestID, var record = inboxRequests[requestID] {
            record.state = .filed
            inboxRequests[requestID] = record
        }
    }

    public mutating func removeInboxItem(_ itemID: UUID) {
        guard let index = inboxItems.firstIndex(where: { $0.id == itemID }) else { return }
        let item = inboxItems.remove(at: index)
        if let requestID = item.requestID, var record = inboxRequests[requestID] {
            record.state = .removed
            inboxRequests[requestID] = record
        }
    }

    public var activeInbox: [InboxItem] {
        inboxItems.filter { !$0.isFiled }.sorted { $0.capturedAt > $1.capturedAt }
    }
    public var filedInbox: [InboxItem] {
        inboxItems.filter(\.isFiled).sorted { ($0.filedAt ?? .distantPast) > ($1.filedAt ?? .distantPast) }
    }

    /// A staged URL can be redelivered after its manifest is removed. Resolve
    /// the token receipt instead of failing or creating another card.
    public func existingStagedCapture(token: String) -> InboxCaptureOutcome? {
        guard let normalized = UUID(uuidString: token)?.uuidString.lowercased(),
              let itemID = stagedCaptureTokens[normalized] else { return nil }
        if let item = inboxItems.first(where: { $0.id == itemID }) {
            return InboxCaptureOutcome(item: item, created: false, state: item.isFiled ? .filed : .active,
                                       message: item.isFiled ? "That capture was already filed." : "That capture already exists.")
        }
        return InboxCaptureOutcome(item: InboxItem(title: "Inbox capture"), created: false, state: .removed,
                                   message: "That capture was removed.")
    }

    /// A late retry for an already committed request resolves to the existing
    /// capture and reports its current state without creating another Inbox row.
    public func existingCapture(for request: AddCardRequest) -> InboxCaptureOutcome? {
        guard let id = request.requestID, let record = inboxRequests[id] else { return nil }
        guard record.payload == request.canonicalPayload else {
            return InboxCaptureOutcome(item: placeholderItem(for: request), created: false, state: record.state, message: InboxError.requestMismatch.errorDescription)
        }
        if let itemID = record.itemID, let item = inboxItems.first(where: { $0.id == itemID }) {
            return InboxCaptureOutcome(item: item, created: false, state: record.state, message: record.state == .filed ? "That capture was already filed." : record.state == .removed ? "That capture was removed." : "That capture already exists.")
        }
        return InboxCaptureOutcome(item: placeholderItem(for: request), created: false, state: record.state, message: "That capture is no longer in the active Inbox.")
    }

    private func placeholderItem(for request: AddCardRequest) -> InboxItem {
        InboxItem(title: request.effectiveTitle ?? request.title ?? "Inbox capture", origin: request.origin, rawLink: request.rawLink, reference: request.link?.reference, referenceAvailable: request.link?.available ?? true, referenceProblem: request.link?.problem, requestID: request.requestID)
    }
}
