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
    public var newMarkdown: Bool
    public var requestID: String?

    public init(title: String? = nil, origin: String? = nil, rawLink: String? = nil, link: LinkageOpenReference? = nil, newMarkdown: Bool = false, requestID: String? = nil) {
        self.title = title; self.origin = origin; self.rawLink = rawLink
        self.link = link; self.newMarkdown = newMarkdown; self.requestID = requestID
    }

    public var effectiveTitle: String? {
        Self.normalized(title) ?? link?.title
    }
    public var missingTitle: Bool { effectiveTitle == nil }
    public var canonicalPayload: String {
        [Self.normalized(title) ?? "", Self.normalized(origin) ?? "", rawLink ?? "", newMarkdown ? "true" : "false"].joined(separator: "\u{1F}")
    }
    private static func normalized(_ value: String?) -> String? {
        guard let value else { return nil }
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }
}

public enum CaptureURLParse: Equatable, Sendable {
    case request(AddCardRequest)
    case malformed(String)
    case blocked(String)
}

public enum CrowCaptureURL {
    public static let scheme = "crow"
    public static let host = "add-card"
    public static let knownParameters: Set<String> = ["title", "origin", "link", "newMarkdown", "requestId"]

    public static func make(title: String? = nil, origin: String? = nil, link: URL? = nil, newMarkdown: Bool? = nil, requestID: String? = nil) -> URL {
        var components = URLComponents()
        components.scheme = scheme
        components.host = host
        var items: [URLQueryItem] = []
        if let title { items.append(URLQueryItem(name: "title", value: title)) }
        if let origin { items.append(URLQueryItem(name: "origin", value: origin)) }
        if let link { items.append(URLQueryItem(name: "link", value: link.absoluteString)) }
        if let newMarkdown { items.append(URLQueryItem(name: "newMarkdown", value: newMarkdown ? "true" : "false")) }
        if let requestID { items.append(URLQueryItem(name: "requestId", value: requestID)) }
        components.queryItems = items
        components.percentEncodedQuery = components.percentEncodedQuery?.replacingOccurrences(of: "+", with: "%2B")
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
        if let raw = normalized(values["link"]) {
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
    public init(id: UUID = UUID(), title: String, origin: String? = nil, rawLink: String? = nil, reference: LinkageReference? = nil, referenceAvailable: Bool = true, referenceProblem: String? = nil, notePath: String? = nil, noteBookmark: Data? = nil, capturedAt: Date = Date(), requestID: String? = nil) {
        self.id = id; self.title = title; self.origin = origin; self.rawLink = rawLink
        self.reference = reference; self.referenceAvailable = referenceAvailable; self.referenceProblem = referenceProblem
        self.notePath = notePath; self.noteBookmark = noteBookmark; self.capturedAt = capturedAt
        self.requestID = requestID; destinationIsBoard = false
    }
    public var isFiled: Bool { filedAt != nil }
    public var linkURL: URL? { rawLink.flatMap(URL.init(string:)) }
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
    public mutating func commitCapture(_ request: AddCardRequest, title: String, notePath: String? = nil, noteBookmark: Data? = nil, reference: LinkageOpenReference? = nil, now: Date = Date()) -> InboxItem {
        let item = InboxItem(
            title: title,
            origin: request.origin,
            rawLink: request.rawLink,
            reference: reference?.reference ?? request.link?.reference,
            referenceAvailable: reference?.available ?? request.link?.available ?? true,
            referenceProblem: reference?.problem ?? request.link?.problem,
            notePath: notePath,
            noteBookmark: noteBookmark,
            capturedAt: now,
            requestID: request.requestID
        )
        inboxItems.insert(item, at: 0)
        if let id = request.requestID {
            inboxRequests[id] = InboxRequestRecord(payload: request.canonicalPayload, itemID: item.id, state: .active)
        }
        return item
    }

    public mutating func markInboxFiled(_ itemID: UUID, destinationLabel: String, isBoard: Bool, path: String?, cardID: UUID?, itemID destinationItemID: Int?, now: Date = Date()) {
        guard let index = inboxItems.firstIndex(where: { $0.id == itemID }) else { return }
        inboxItems[index].filedAt = now
        inboxItems[index].destinationLabel = destinationLabel
        inboxItems[index].destinationIsBoard = isBoard
        inboxItems[index].destinationPath = path
        inboxItems[index].destinationCardID = cardID
        inboxItems[index].destinationItemID = destinationItemID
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
