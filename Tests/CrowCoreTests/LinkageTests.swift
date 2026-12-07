import XCTest
@testable import CrowCore

final class LinkageTests: XCTestCase {
    private let id = UUID(uuidString: "53BAE4F1-3F1A-446A-85B3-865CB83DA928")!

    func testDecodesLinkageV3HistoryAndPreservesUUIDsAndLoops() throws {
        let other = UUID()
        let entries = [
            LinkageEntry(id: id, reference: LinkageReference(pluginID: "finder", payload: ["path": "/tmp/a.md", "bookmark": Data("bookmark".utf8).base64EncodedString()]), lastCopiedAt: Date(timeIntervalSince1970: 100), linkedIDs: [other]),
            LinkageEntry(id: other, reference: LinkageReference(pluginID: "url", payload: ["url": "https://example.test", "title": "Example"]), lastCopiedAt: Date(timeIntervalSince1970: 200))
        ]
        let decoded = LinkageMigration.decodeHistory(try JSONEncoder().encode(entries))
        XCTAssertEqual(decoded.map(\.id), [other, id])
        XCTAssertEqual(decoded.first(where: { $0.id == id })?.linkedIDs, [other])
    }

    func testDecodesLegacyV2FinderEntry() throws {
        let json = "{\"id\":\"\(id.uuidString)\",\"path\":\"/tmp/old.md\",\"bookmark\":\"\(Data("b".utf8).base64EncodedString())\",\"lastCopiedAt\":0}"
        let entry = try XCTUnwrap(try JSONDecoder().decode([LinkageEntry].self, from: Data("[\(json)]".utf8)).first)
        XCTAssertEqual(entry.reference.pluginID, "finder")
        XCTAssertEqual(entry.reference.payload["path"], "/tmp/old.md")
    }

    func testExistingLinkageURLResolvesAfterRepeatSafeMigration() throws {
        let reference = LinkageReference(pluginID: "url", payload: ["url": "https://example.test/page", "title": "Page"])
        let imported = LinkageEntry(id: id, reference: reference, lastCopiedAt: Date(timeIntervalSince1970: 100))
        let first = LinkageMigration.merge([imported], into: [])
        let second = LinkageMigration.merge([imported], into: first)
        XCTAssertEqual(second.map(\.id), [id])

        let resolved = try LinkageURL.resolve(LinkageURL.makeOpenURL(id: id), history: second)
        XCTAssertEqual(resolved.entryID, id)
        XCTAssertEqual(resolved.title, "Page")
        XCTAssertTrue(resolved.available)

        let retained = try LinkageURL.resolve(URL(string: "linkage://open?id=\(id.uuidString)")!, history: second)
        XCTAssertEqual(retained.reference, reference)
    }

    func testMergeKeepsNewerCrowEntryAndUnionsLoops() {
        let old = LinkageEntry(id: id, reference: LinkageReference(pluginID: "url", payload: ["url": "https://old.test"]), lastCopiedAt: Date(timeIntervalSince1970: 1), linkedIDs: [])
        let newer = LinkageEntry(id: id, reference: LinkageReference(pluginID: "url", payload: ["url": "https://new.test"]), lastCopiedAt: Date(timeIntervalSince1970: 5), linkedIDs: [UUID()])
        let merged = LinkageMigration.merge([old], into: [newer])
        XCTAssertEqual(merged.first?.reference.payload["url"], "https://new.test")
        XCTAssertEqual(merged.first?.linkedIDs.count, 1)
    }

    func testMovedFinderBookmarkStillResolves() throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let original = root.appendingPathComponent("note.md")
        try Data("x".utf8).write(to: original)
        let bookmark = try original.bookmarkData(options: [], includingResourceValuesForKeys: nil, relativeTo: nil)
        let moved = root.appendingPathComponent("moved.md")
        try FileManager.default.moveItem(at: original, to: moved)
        let entry = LinkageEntry(id: id, reference: LinkageReference(pluginID: "finder", payload: ["path": original.path, "bookmark": bookmark.base64EncodedString()]), lastCopiedAt: Date())
        let resolved = try LinkageURL.resolve(LinkageURL.makeOpenURL(id: id), history: [entry])
        XCTAssertTrue(resolved.available)
        XCTAssertEqual(LinkageURL.resolvedFilePath(for: entry.reference).map { URL(fileURLWithPath: $0).lastPathComponent }, "moved.md")
    }

    func testInvalidAndUnavailableReferencesAreDistinct() {
        XCTAssertThrowsError(try LinkageURL.parse(URL(string: "linkage://open?id=not-a-uuid")!))
        XCTAssertThrowsError(try LinkageURL.parse(URL(string: "linkage://open?path=a&url=b")!))
        let missing = try? LinkageURL.resolve(LinkageURL.makeOpenURL(id: id), history: [])
        XCTAssertEqual(missing?.available, false)
        XCTAssertEqual(missing?.problem, "This Linkage entry is not in the imported history.")
    }

    func testImportsStandalonePreferencesPlistWithoutModifyingIt() throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let plist = root.appendingPathComponent("com.linkage.Linkage.plist")
        let history = [LinkageEntry(id: id, reference: LinkageReference(pluginID: "url", payload: ["url": "https://example.test"]), lastCopiedAt: Date())]
        let hotkey = try JSONEncoder().encode(["keyCode": 8, "modifierFlagsRaw": 1 << 17 | 1 << 20] as [String: UInt])
        let dictionary: [String: Any] = ["linkHistory.entries.v3": try JSONEncoder().encode(history), "hotkey": hotkey, "launchAtLogin": true]
        let data = try PropertyListSerialization.data(fromPropertyList: dictionary, format: .binary, options: 0)
        try data.write(to: plist)
        let before = try Data(contentsOf: plist)
        let snapshot = LinkageMigration.load(fromPlistAt: plist)
        XCTAssertEqual(snapshot.entries.map(\.id), [id])
        XCTAssertEqual(snapshot.actionHotkey?.keyCode, 8)
        XCTAssertEqual(snapshot.launchAtLogin, true)
        XCTAssertEqual(try Data(contentsOf: plist), before)
    }
}
