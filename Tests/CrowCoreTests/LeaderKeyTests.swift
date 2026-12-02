import XCTest
@testable import CrowCore

final class LeaderKeyTests: XCTestCase {
    func testShortlistBackRestoresFullDestinationMap() {
        var menu = LeaderDestinations(titles: ["Backlog", "Blocked", "Done"], current: 2)
        XCTAssertEqual(menu.select("b"), .shortlist)
        XCTAssertTrue(menu.back())
        XCTAssertEqual(menu.candidates, [0, 1])
        XCTAssertFalse(menu.back())
    }
    func testT3PromptLinkEncodesTextAndRejectsUnsupportedLength() throws {
        let url = try T3DraftLink.make(text: "# Fixture\nText & symbols")
        XCTAssertEqual(URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems?.first?.value, "# Fixture\nText & symbols")
        XCTAssertThrowsError(try T3DraftLink.make(text: String(repeating: "x", count: 8001)))
        XCTAssertThrowsError(try T3DraftLink.make(text: "  "))
        XCTAssertTrue(try T3DraftLink.make(text: "C++").absoluteString.contains("%2B%2B"))
    }
    func testRegistryRejectsDuplicateKeysAndRoutesNestedActionsOnce() throws {
        XCTAssertThrowsError(try LeaderRegistry(nodes: [.action("a", "One", "one"), .group("a", "Other", [])]))
        let registry = try LeaderRegistry(nodes: [.group("m", "Move", [.action("x", "Example", "move")])])
        var session = LeaderSession(registry: registry, origin: "card-revision")
        XCTAssertEqual(session.input("M", currentOrigin: "card-revision"), .branch)
        XCTAssertEqual(session.input("x", currentOrigin: "card-revision"), .action("move"))
        XCTAssertEqual(session.input("x", currentOrigin: "card-revision"), .closed)
    }

    func testUnmatchedAndStaleContextCloseWithoutDispatch() throws {
        let registry = try LeaderRegistry(nodes: [.action("m", "Move", "move")])
        var stale = LeaderSession(registry: registry, origin: "old")
        XCTAssertEqual(stale.input("m", currentOrigin: "new"), .closed)
        var unmatched = LeaderSession(registry: registry, origin: "old")
        XCTAssertEqual(unmatched.input("z", currentOrigin: "old"), .closed)
    }
    func testDuplicateInitialsAndOverflowRetainColumnIdentity() {
        let columns = ["Triage", "Backlog", "Work", "Done", "Blocked"] + (6...12).map { "Column \($0)" }
        var menu = LeaderDestinations(titles: columns, current: 0)
        XCTAssertEqual(menu.select("b"), .shortlist)
        XCTAssertEqual(menu.select("5"), .destination(4))
        menu = LeaderDestinations(titles: columns, current: 0)
        XCTAssertEqual(menu.select("0"), .page)
        XCTAssertEqual(menu.select("3"), .destination(11))
    }

    func testUnmatchedInputCancelsAndCurrentColumnIsUnavailable() {
        var menu = LeaderDestinations(titles: ["A", "B"], current: 0)
        XCTAssertEqual(menu.select("1"), .cancel)
        XCTAssertEqual(menu.select("z"), .cancel)
    }

    // MARK: - Numbered moves

    func testOriginalColumnNumbersAndPageShortcutsRemainDistinctAfterOmission() {
        let titles = (1...12).map { "Column \($0)" }
        var menu = LeaderDestinations(titles: titles, current: 2)
        XCTAssertEqual(menu.originalNumber(0), 1)
        XCTAssertEqual(menu.originalNumber(11), 12)
        XCTAssertEqual(menu.pageShortcut(11), "3")
        XCTAssertTrue(menu.hasMorePages)
        XCTAssertEqual(menu.visible, Array(0...8).filter { $0 != 2 })
        XCTAssertEqual(menu.select("0"), .page)
        XCTAssertEqual(menu.visible, [9, 10, 11])
        XCTAssertEqual(menu.select("3"), .destination(11))
    }

    func testShortlistUsesPageLocalShortcutsAndSkipsEmptyPages() {
        var titles = (0..<19).map { "Column \($0)" }
        titles[10] = "Backlog"
        titles[18] = "Blocked"
        var menu = LeaderDestinations(titles: titles)
        XCTAssertEqual(menu.select("b"), .shortlist)
        XCTAssertEqual(menu.page, 1)
        XCTAssertEqual(menu.visible, [10])
        XCTAssertEqual(menu.pageShortcut(10), "2")
        XCTAssertEqual(menu.select("1"), .cancel)

        var paging = LeaderDestinations(titles: titles)
        XCTAssertEqual(paging.select("b"), .shortlist)
        XCTAssertEqual(paging.select("0"), .page)
        XCTAssertEqual(paging.page, 2)
        XCTAssertEqual(paging.visible, [18])
        XCTAssertEqual(paging.select("1"), .destination(18))
    }

    // MARK: - Registry validation

    func testRegistryRejectsInvalidKeysAndNestedCollisions() {
        XCTAssertThrowsError(try LeaderRegistry(nodes: [.action("ab", "Long", "long")]))
        XCTAssertThrowsError(try LeaderRegistry(nodes: [.group("m", "Move", [.action("x", "One", "one"), .group("x", "Two", [])])]))
    }

    // MARK: - T3 payloads

    func testRenderedTextUnwrapsLinksAndExpandsResolvedEmbedsOnly() {
        let markdown = """
        ---
        title: Fixture
        ---
        # Heading
        Read [the docs](https://example.com/docs) and [[Other note|other]] now.
        ![[Embedded]]
        ![[Missing]]
        - [ ] Task
        """
        let rendered = LeaderText.rendered(markdown) { target in
            target == "Embedded" ? "# Embedded title\nEmbedded body" : nil
        }
        XCTAssertTrue(rendered.contains("Heading"))
        XCTAssertTrue(rendered.contains("the docs (https://example.com/docs)"))
        XCTAssertTrue(rendered.contains("other"))
        XCTAssertTrue(rendered.contains("Embedded body"))
        XCTAssertTrue(rendered.contains("Missing"))
        XCTAssertFalse(rendered.contains("title: Fixture"))
        XCTAssertFalse(rendered.contains("![[Embedded]]"))
    }

    func testLinkChoicesOnlyOfferResolvableTargets() {
        let links = LeaderPayload.links(
            sourceURL: URL(string: "https://example.com/item"),
            fileURL: URL(fileURLWithPath: "/tmp/notes/fixture.md"),
            obsidianURL: URL(string: "obsidian://open?vault=Vault&file=fixture")
        )
        XCTAssertEqual(links.map(\.label), ["Original source", "Source file", "Obsidian location"])
        XCTAssertTrue(links.allSatisfy { $0.isAvailable })

        let fileOnly = LeaderPayload.links(sourceURL: nil, fileURL: nil, obsidianURL: nil)
        XCTAssertTrue(fileOnly.isEmpty)
        let boardLink = LeaderPayload.links(sourceURL: nil, fileURL: URL(fileURLWithPath: "/tmp/board.md"), obsidianURL: nil, fileLabel: "Owning board")
        XCTAssertEqual(boardLink.first?.label, "Owning board")

        let note = LeaderChoice(id: "note-other", key: "", label: "Other note", detail: "/tmp/other.md", value: "file:///tmp/other.md")
        let withNote = LeaderPayload.links(sourceURL: nil, fileURL: URL(fileURLWithPath: "/tmp/a.md"), obsidianURL: nil, linkedNotes: [note])
        XCTAssertEqual(withNote.map(\.label), ["Source file", "Other note"])
        XCTAssertEqual(withNote.map(\.key), ["1", "2"])
    }

    func testPayloadChoicesOnlyIncludeAvailableTransports() {
        let links = LeaderPayload.links(sourceURL: URL(string: "https://example.com/item"), fileURL: nil, obsidianURL: nil)
        let choices = LeaderPayload.choices(hasText: true, hasRenderedText: true, links: links)
        XCTAssertEqual(choices.map(\.id), ["text", "link", "renderedText"])
        XCTAssertFalse(choices.contains { $0.id == "file" })
        XCTAssertTrue(choices.allSatisfy(\.isAvailable))
        let noLink = LeaderPayload.choices(hasText: true, hasRenderedText: false, links: [])
        XCTAssertEqual(noLink.map(\.id), ["text"])
    }

    func testT3DraftLinkCanTargetARepositoryAndRejectsMalformedOnes() throws {
        let url = try T3DraftLink.make(text: "Crow note", repository: "rymawby/crow")
        let items = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems ?? []
        XCTAssertEqual(items.first { $0.name == "repo" }?.value, "rymawby/crow")
        XCTAssertThrowsError(try T3DraftLink.make(text: "Crow note", repository: "not a repo"))
        XCTAssertThrowsError(try T3DraftLink.make(text: "Crow note", repository: "-owner/name"))
        XCTAssertThrowsError(try T3DraftLink.make(text: "Crow note", repository: "owner/..."))
        XCTAssertFalse(T3DraftLink.isValidRepository("owner/na me"))
        XCTAssertFalse(T3DraftLink.isValidRepository("a/.."))
        XCTAssertTrue(T3DraftLink.isValidRepository("a/b"))
    }

    func testProjectChoicesOnlyIncludeTargetableProjects() {
        let projects = [
            T3Project(id: "a", title: "Crow", repository: "rymawby/crow"),
            T3Project(id: "b", title: "Local only", repository: nil)
        ]
        let choices = LeaderPayload.projectChoices(projects)
        XCTAssertEqual(choices.map(\.label), ["Crow"])
        XCTAssertTrue(choices.allSatisfy(\.isAvailable))
    }

    func testProjectCatalogReadsInlineConfigurationAndKeepsUnavailableEntries() {
        let json = #"[{"title":"Crow","repository":"rymawby/crow"},{"id":"local","title":"Local","repository":null}]"#
        let projects = try! XCTUnwrap(T3ProjectCatalog.decode(Data(json.utf8)))
        XCTAssertEqual(projects.map(\.title), ["Crow", "Local"])
        XCTAssertEqual(projects[0].repository, "rymawby/crow")
        XCTAssertNil(projects[1].repository)
        XCTAssertNotNil(T3ProjectCatalog.load(path: nil, inlineJSON: json).first)
        XCTAssertTrue(T3ProjectCatalog.load(path: "/nonexistent/t3-projects.json", inlineJSON: nil).isEmpty)
    }

    func testKanbanBoardCommandExplainsUnavailableCards() {
        XCTAssertNil(KanbanBoardCommand.unavailableReason(markdown: "## Do\n- [ ] Task\n", alreadyOpen: false))
        XCTAssertEqual(KanbanBoardCommand.unavailableReason(markdown: "# Note\n", alreadyOpen: false), "This file has no Kanban columns.")
        XCTAssertEqual(KanbanBoardCommand.unavailableReason(markdown: "## Do\n", alreadyOpen: true), "This card is already open as a board.")
        XCTAssertNotNil(KanbanBoardCommand.unavailableReason(markdown: nil, alreadyOpen: false))
    }
}
