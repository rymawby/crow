import XCTest
@testable import CrowCore

final class CrowCoreTests: XCTestCase {
    func testCRLFFrontMatterAndFencedContentProjectCorrectly() {
        let text = "---\r\ntitle: CRLF title\r\nstatus: work\r\n---\r\n```\r\n# Wrong heading\r\n~~~\r\n#wrong\r\n```\r\n# Real heading\r\nA **bold** [link](https://example.com/#fragment).\r\n#real"
        let result = DocumentParser.parse(text, filename: "fallback.md")
        XCTAssertEqual(result.title, "CRLF title")
        XCTAssertEqual(result.workflow, .work)
        XCTAssertEqual(result.preview, "A bold link.")
        XCTAssertEqual(result.tags, ["real"])
    }
    func testFenceLengthAndHashtagExclusions() {
        let text = "````\n```\n# hidden heading\n#hidden\n````\n# Real\nOrdinary text with #visible and `#inline` and \\#escaped.\n[link](https://example.test/#fragment)"
        let result = DocumentParser.parse(text, filename: "fallback.md")
        XCTAssertEqual(result.title, "Real")
        XCTAssertEqual(result.tags, ["visible"])
    }
    func testHashtagsExcludeMultibacktickAndMultilineCodeSpans() {
        let text = "# Note\n`` code #hidden `` and `continued\n#still-hidden` then #shown\n[link](https://example.test/a_(b)/#fragment)"
        let result = DocumentParser.parse(text, filename: "note.md")
        XCTAssertEqual(result.tags, ["shown"])
    }
    func testUnknownStatusAndInvalidMetadataFallBackWithWarning() {
        let text = "---\ntitle: [not, a, title]\nstatus: waiting\ntags: not-an-array\nsource_url: javascript:alert(1)\n---\n# Heading\nBody"
        let result = DocumentParser.parse(text, filename: "fallback.md")
        XCTAssertEqual(result.title, "Heading")
        XCTAssertEqual(result.workflow, .triage)
        XCTAssertNil(result.sourceURL)
        XCTAssertGreaterThanOrEqual(result.warnings.count, 4)
    }
    func testComplexKeysAndCustomTagsDoNotConstructObjects() {
        let text = "---\n? [complex, key]\n: ignored\ntitle: !custom unsafe\ntags: [safe, !custom bad]\nunknown:\n  nested: value\n---\n# Fallback\nBody"
        let result = DocumentParser.parse(text, filename: "fallback.md")
        XCTAssertEqual(result.title, "Fallback")
        XCTAssertTrue(result.tags.isEmpty)
        XCTAssertGreaterThanOrEqual(result.warnings.count, 3)
    }
    func testProjectionUsesMetadataAndExcludesCodeTags() {
        let text = "---\ntitle: Example\nstatus: BACKLOG\ntags: [One, two]\n---\n# Ignored\nProse here.\n\n#one #three `#hidden` [link](https://a.test/#url)"
        let result = DocumentParser.parse(text, filename: "fallback.md")
        XCTAssertEqual(result.title, "Example")
        XCTAssertEqual(result.workflow, .backlog)
        XCTAssertEqual(result.tags, ["One", "two", "three"])
        XCTAssertEqual(result.preview, "Prose here.")
    }
    func testMalformedMetadataFallsBackWithoutChangingInput() {
        let text = "---\ntitle: [broken\n---\n# Real title\nBody"
        let result = DocumentParser.parse(text, filename: "fallback.md")
        XCTAssertEqual(result.title, "Real title")
        XCTAssertFalse(result.warnings.isEmpty)
    }
    func testSaveRejectsExternalChangeAndPreservesBothVersions() throws {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: dir) }
        let file = dir.appendingPathComponent("note.md")
        try Data("original".utf8).write(to: file)
        let initial = try FileRepository.read(file)
        try Data("external".utf8).write(to: file)
        XCTAssertThrowsError(try FileRepository.save("draft", to: file, expected: initial.revision))
        XCTAssertEqual(try FileRepository.read(file).text, "external")
    }
    func testWorkspaceRoundTripsOverridesAndDuplicateFilterNames() throws {
        var workspace = Workspace()
        workspace.files = [Membership(bookmark: Data([1]), path: "/tmp/a.md", override: .work)]
        workspace.filters = [SavedFilter(name: "Same", text: "a"), SavedFilter(name: "Same", text: "b")]
        workspace.filters[1].parentView = "Backlog"
        workspace.activeView = workspace.filters[1].id.uuidString
        let decoded = try JSONDecoder().decode(Workspace.self, from: JSONEncoder().encode(workspace))
        XCTAssertEqual(decoded.files.first?.override, .work)
        XCTAssertNotEqual(decoded.filters[0].id, decoded.filters[1].id)
        XCTAssertEqual(decoded.activeView, workspace.filters[1].id.uuidString)
        XCTAssertEqual(decoded.filters[1].parentView, "Backlog")
    }
    func testOlderSavedFilterDefaultsToAllWorkParent() throws {
        let json = "{\"id\":\"\(UUID().uuidString)\",\"name\":\"Old\",\"text\":\"\"}"
        let filter = try JSONDecoder().decode(SavedFilter.self, from: Data(json.utf8))
        XCTAssertEqual(filter.parentView, "All work")
    }
    func testWorkspaceRejectsDuplicateMembershipIdentifiers() throws {
        let item = Membership(bookmark: Data([1]), path: "/tmp/a.md")
        var workspace = Workspace(); workspace.files = [item, item]
        let encoded = try JSONEncoder().encode(workspace)
        XCTAssertThrowsError(try JSONDecoder().decode(Workspace.self, from: encoded))
    }
    func testFilterCombinesGroupsAndSupportsAllOrAnyTags() {
        let projection = DocumentParser.parse("---\ntitle: Plan\nproject: Crow\nsource: slack\ntags: [alpha, beta]\n---\nText", filename: "plan.md")
        var filter = SavedFilter(name: "Test", text: "plan")
        filter.projects = ["other", "crow"]; filter.sources = ["slack"]; filter.statuses = [.work]
        filter.tags = ["alpha", "missing"]
        XCTAssertTrue(filter.matches(projection: projection, filename: "plan.md", status: .work, isLocked: false, isAvailable: true))
        filter.requireAllTags = true
        XCTAssertFalse(filter.matches(projection: projection, filename: "plan.md", status: .work, isLocked: false, isAvailable: true))
        filter.tags = ["alpha", "beta"]; filter.locked = true
        XCTAssertFalse(filter.matches(projection: projection, filename: "plan.md", status: .work, isLocked: false, isAvailable: true))
    }
    func testSecondExternalChangeAfterReconciliationStillBlocksSave() throws {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: dir) }
        let file = dir.appendingPathComponent("note.md")
        try Data("first".utf8).write(to: file)
        let compared = try FileRepository.read(file)
        try Data("second".utf8).write(to: file)
        XCTAssertThrowsError(try FileRepository.save("reconciled draft", to: file, expected: compared.revision))
        XCTAssertEqual(try FileRepository.read(file).text, "second")
    }
    func testSavingEmptyFileChangesOnlySelectedTarget() throws {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: dir) }
        let first = dir.appendingPathComponent("first.md"), second = dir.appendingPathComponent("second.md")
        try Data("first\r\n".utf8).write(to: first); try Data("second\r\n".utf8).write(to: second)
        let baseline = try FileRepository.read(first)
        _ = try FileRepository.save("", to: first, expected: baseline.revision)
        XCTAssertEqual(try Data(contentsOf: first), Data())
        XCTAssertEqual(try Data(contentsOf: second), Data("second\r\n".utf8))
    }
    func testAtomicSavePreservesFilePermissions() throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let file = root.appendingPathComponent("note.md")
        try Data("original".utf8).write(to: file)
        try FileManager.default.setAttributes([.posixPermissions: 0o640], ofItemAtPath: file.path)
        let baseline = try FileRepository.read(file)
        _ = try FileRepository.save("changed", to: file, expected: baseline.revision)
        let permissions = try XCTUnwrap(FileManager.default.attributesOfItem(atPath: file.path)[.posixPermissions] as? NSNumber)
        XCTAssertEqual(permissions.intValue & 0o777, 0o640)
    }
    func testFixtureLockProviderDoesNotInferLocksFromMarkdown() throws {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: dir) }
        let file = dir.appendingPathComponent("locks.json")
        try Data("[{\"path\":\"/tmp/note.md\",\"owner\":\"Fixture agent\",\"updated\":\"now\"}]".utf8).write(to: file)
        XCTAssertEqual(try FixtureLockProvider(url: file).locks().first?.owner, "Fixture agent")
        XCTAssertTrue(try UnlockedProvider().locks().isEmpty)
    }
    func testCRLFIsPreservedWhenEditorUsesLF() {
        XCTAssertEqual(FileRepository.preservingLineEndings("one\ntwo\n", baseline: "one\r\nold\r\n"), "one\r\ntwo\r\n")
        XCTAssertEqual(FileRepository.preservingLineEndings("one\ntwo\n", baseline: "one\nold\n"), "one\ntwo\n")
        XCTAssertEqual(FileRepository.preservingLineEndings("one\nchanged\nthree\n", baseline: "one\r\ntwo\nthree\r"), "one\r\nchanged\r\nthree\r")
        XCTAssertEqual(FileRepository.preservingLineEndings("one\ntwo\n", baseline: "one\rold\r"), "one\rtwo\r")
        XCTAssertTrue(FileRepository.equivalentEditorText("one\ntwo\n", "one\r\ntwo\r\n"))
        XCTAssertFalse(FileRepository.equivalentEditorText("one\nchanged\n", "one\r\ntwo\r\n"))
    }
    func testOldMembershipDecodesWithoutLargeFileApproval() throws {
        let id = UUID()
        let json = "{\"id\":\"\(id.uuidString)\",\"bookmark\":\"AQ==\",\"path\":\"/tmp/note.md\"}"
        let membership = try JSONDecoder().decode(Membership.self, from: Data(json.utf8))
        XCTAssertEqual(membership.id, id)
        XCTAssertFalse(membership.largeFileApproved)
    }
    func testMoveAppendsAndPersistsOverrideWithoutChangingOtherMemberships() throws {
        let a = Membership(bookmark: Data([1]), path: "/tmp/a.md")
        let b = Membership(bookmark: Data([2]), path: "/tmp/b.md", override: .work)
        let c = Membership(bookmark: Data([3]), path: "/tmp/c.md", override: .work)
        var workspace = Workspace(); workspace.files = [a, b, c]
        workspace.place(a.id, in: .work)
        let restored = try JSONDecoder().decode(Workspace.self, from: JSONEncoder().encode(workspace))
        XCTAssertEqual(restored.files.map(\.id), [b.id, c.id, a.id])
        XCTAssertEqual(restored.files.last?.override, .work)
        XCTAssertEqual(restored.files.first?.bookmark, b.bookmark)
    }
    func testFileIdentityResolvesSymlinksButNotEqualNamesOrContent() throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        let a = root.appendingPathComponent("a"), b = root.appendingPathComponent("b")
        try FileManager.default.createDirectory(at: a, withIntermediateDirectories: true)
        try FileManager.default.createDirectory(at: b, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let first = a.appendingPathComponent("same.md"), second = b.appendingPathComponent("same.md"), alias = root.appendingPathComponent("alias.md")
        try Data("same".utf8).write(to: first); try Data("same".utf8).write(to: second)
        try FileManager.default.createSymbolicLink(at: alias, withDestinationURL: first)
        let hardLink = root.appendingPathComponent("hard-link.md")
        try FileManager.default.linkItem(at: first, to: hardLink)
        XCTAssertTrue(FileRepository.sameFile(first, alias))
        XCTAssertTrue(FileRepository.sameFile(first, hardLink))
        XCTAssertFalse(FileRepository.sameFile(first, second))
    }
}
