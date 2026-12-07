import XCTest
@testable import CrowCore

final class CaptureTests: XCTestCase {
    private let entryID = UUID(uuidString: "53BAE4F1-3F1A-446A-85B3-865CB83DA928")!
    private var history: [LinkageEntry] {
        [LinkageEntry(id: entryID, reference: LinkageReference(pluginID: "finder", payload: ["path": "/private/tmp/crow-capture-note.md", "bookmark": ""]), lastCopiedAt: Date())]
    }

    func testParsesNestedLinkageURLAndPreservesPlusAsPlus() throws {
        let linkage = LinkageURL.makeOpenURL(id: entryID)
        let url = CrowCaptureURL.make(title: "Follow up + more", origin: "Alfred", link: linkage, requestID: "alfred-001")
        guard case .request(let request) = CrowCaptureURL.parse(url, history: history) else { return XCTFail("expected request") }
        XCTAssertEqual(request.title, "Follow up + more")
        XCTAssertEqual(request.origin, "Alfred")
        XCTAssertEqual(request.rawLink, linkage.absoluteString)
        XCTAssertEqual(request.link?.entryID, entryID)
        XCTAssertEqual(request.requestID, "alfred-001")
        XCTAssertFalse(request.newMarkdown)
    }

    func testRejectsUnknownRepeatedFragmentAndRoutingParameters() {
        func parse(_ text: String) -> CaptureURLParse { CrowCaptureURL.parse(URL(string: text)!, history: history) }
        if case .malformed = parse("crow://add-card?title=A&title=B") {} else { XCTFail("repeated") }
        if case .malformed = parse("crow://add-card?unknown=x") {} else { XCTFail("unknown") }
        if case .malformed = parse("crow://add-card?title=A#fragment") {} else { XCTFail("fragment") }
        if case .malformed = parse("crow://add-card?newMarkdown=yes") {} else { XCTFail("newMarkdown") }
        if case .blocked(let message) = parse("crow://add-card?title=A&board=work") {
            XCTAssertTrue(message.contains("Inbox"))
        } else { XCTFail("routing") }
    }

    func testWhitespaceTitleIsMissingAndLinkSuppliesTitle() {
        guard case .request(let request) = CrowCaptureURL.parse(CrowCaptureURL.make(title: "   ", link: LinkageURL.makeOpenURL(id: entryID)), history: history) else { return XCTFail() }
        XCTAssertNil(request.title)
        XCTAssertEqual(request.effectiveTitle, "crow-capture-note.md")
        XCTAssertFalse(request.missingTitle)
    }

    func testUnavailableButValidReferenceNeedsTitle() throws {
        let linkage = LinkageURL.makeOpenURL(id: entryID).absoluteString.replacingOccurrences(of: entryID.uuidString, with: UUID().uuidString)
        let parsed = CrowCaptureURL.parse(URL(string: "crow://add-card?link=\(linkage.addingPercentEncoding(withAllowedCharacters: .alphanumerics)!)")!, history: history)
        guard case .request(let request) = parsed else { return XCTFail() }
        XCTAssertNotNil(request.rawLink)
        XCTAssertEqual(request.link?.available, false)
        XCTAssertNil(request.effectiveTitle)
        XCTAssertTrue(request.missingTitle)
    }

    func testRequestIdIsIdempotentAcrossWorkspaceRoundTripAndRejectsDifferentPayload() throws {
        var workspace = Workspace()
        let request = AddCardRequest(title: "One", origin: "Alfred", requestID: "same")
        let started = workspace.beginCapture(request)
        XCTAssertTrue(started.created)
        let item = workspace.commitCapture(request, title: "One")
        XCTAssertEqual(workspace.activeInbox.map(\.id), [item.id])
        let retry = workspace.beginCapture(request)
        XCTAssertFalse(retry.created)
        XCTAssertEqual(retry.item.id, item.id)
        XCTAssertEqual(workspace.inboxItems.count, 1)

        var restored = try JSONDecoder().decode(Workspace.self, from: JSONEncoder().encode(workspace))
        let restoredRetry = restored.beginCapture(request)
        XCTAssertEqual(restoredRetry.item.id, item.id)
        XCTAssertEqual(restored.inboxItems.count, 1)

        var changed = request; changed.title = "Different"
        let mismatch = workspace.beginCapture(changed)
        XCTAssertEqual(mismatch.message, InboxError.requestMismatch.errorDescription)
        XCTAssertEqual(workspace.inboxItems.count, 1)

        let independent = AddCardRequest(title: "One")
        _ = workspace.beginCapture(independent)
        XCTAssertEqual(workspace.commitCapture(independent, title: "One").id == item.id, false)
        XCTAssertEqual(workspace.inboxItems.count, 2)
    }

    func testCancelledReservationLeavesInboxUntouchedAndReleasesID() {
        var workspace = Workspace()
        let request = AddCardRequest(title: "One", requestID: "cancel-me")
        _ = workspace.beginCapture(request)
        workspace.cancelCapture(request)
        XCTAssertTrue(workspace.inboxItems.isEmpty)
        XCTAssertNil(workspace.inboxRequests["cancel-me"])
        let retry = workspace.beginCapture(request)
        XCTAssertTrue(retry.created)
    }

    func testFilingMarksRequestFiledAndRetainsHistory() {
        var workspace = Workspace()
        let request = AddCardRequest(title: "One", origin: "Agent", requestID: "file-me")
        _ = workspace.beginCapture(request)
        let item = workspace.commitCapture(request, title: "One")
        workspace.markInboxFiled(item.id, destinationLabel: "Backlog", isBoard: false, path: "/tmp/crow.md", cardID: UUID(), itemID: nil)
        XCTAssertTrue(workspace.activeInbox.isEmpty)
        XCTAssertEqual(workspace.filedInbox.count, 1)
        XCTAssertEqual(workspace.filedInbox.first?.origin, "Agent")
        let retry = workspace.beginCapture(request)
        XCTAssertFalse(retry.created)
        XCTAssertEqual(retry.state, .filed)
        XCTAssertTrue(retry.message?.contains("filed") == true)
    }
}
