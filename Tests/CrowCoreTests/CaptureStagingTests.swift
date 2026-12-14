import XCTest
@testable import CrowCore

final class CaptureStagingTests: XCTestCase {
    private var root: URL!

    override func setUpWithError() throws {
        root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
    }

    override func tearDownWithError() throws {
        if let root { try? FileManager.default.removeItem(at: root) }
    }

    private func stage(_ manifest: CaptureStagingManifest, token: String = UUID().uuidString.lowercased(), files: [String: Data] = [:]) throws -> URL {
        let directory = root.appendingPathComponent(token)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        for (name, data) in files {
            try data.write(to: directory.appendingPathComponent(name))
        }
        let data = try JSONEncoder().encode(manifest)
        try data.write(to: directory.appendingPathComponent(CaptureStaging.manifestName))
        return directory
    }

    func testStagedURLIsExclusiveAndValidatesItsToken() {
        guard case .staged(let token) = CrowCaptureURL.parse(URL(string: "crow://add-card?staged=\(UUID().uuidString)")!, history: []) else {
            return XCTFail("expected staged")
        }
        XCTAssertNotNil(UUID(uuidString: token))
        if case .malformed = CrowCaptureURL.parse(URL(string: "crow://add-card?staged=\(UUID().uuidString)&title=Extra")!, history: []) {} else {
            XCTFail("staged must be exclusive")
        }
        if case .malformed = CrowCaptureURL.parse(URL(string: "crow://add-card?staged=not-a-token")!, history: []) {} else {
            XCTFail("invalid token")
        }
        if case .malformed = CrowCaptureURL.parse(URL(string: "crow://add-card?staged=")!, history: []) {} else {
            XCTFail("empty token")
        }
    }

    func testBodyAndSourceURLArePreservedAndValidated() throws {
        let body = "First line\n\nSecond paragraph with + and 100%."
        let url = CrowCaptureURL.make(title: "Selected text", origin: "Alfred", body: body, sourceURL: "https://example.test/a?b=1%202", requestID: "alfred-text-1")
        guard case .request(let request) = CrowCaptureURL.parse(url, history: []) else { return XCTFail("expected request") }
        XCTAssertEqual(request.body, body)
        XCTAssertEqual(request.sourceURL, "https://example.test/a?b=1%202")
        XCTAssertEqual(request.canonicalPayload, "Selected text\u{1F}Alfred\u{1F}\u{1F}false\u{1F}\(body)\u{1F}https://example.test/a?b=1%202")

        if case .malformed = CrowCaptureURL.parse(URL(string: "crow://add-card?url=file%3A%2F%2F%2Fetc%2Fpasswd")!, history: []) {} else {
            XCTFail("only HTTP(S) source URLs are accepted")
        }
        if case .malformed = CrowCaptureURL.parse(URL(string: "crow://add-card?url=https%3A%2F%2Fexample.test&link=linkage%3A%2F%2Fopen%3Fid%3D\(UUID().uuidString)")!, history: []) {} else {
            XCTFail("source URL and Linkage are distinct")
        }
    }

    func testLegacyCanonicalPayloadIsUnchanged() {
        XCTAssertEqual(AddCardRequest(title: "One", origin: "Alfred").canonicalPayload, "One\u{1F}Alfred\u{1F}\u{1F}false")
        XCTAssertEqual(AddCardRequest(title: "One", origin: "Alfred", requestID: "same").canonicalPayload, "One\u{1F}Alfred\u{1F}\u{1F}false")
    }

    func testStagedManifestBuildsARequestAndHashesRegularFiles() throws {
        let data = Data("not really a png".utf8)
        let manifest = CaptureStagingManifest(
            requestID: "alfred-image-1",
            title: "Screenshot",
            origin: "Alfred",
            body: "Selected text body",
            files: [CaptureStagedFile(name: "Screenshot.png", file: "Screenshot.png")]
        )
        _ = try stage(manifest, files: ["Screenshot.png": data])
        let token = try XCTUnwrap(root.contentsOfDirectoryForTest().first?.lastPathComponent)
        let resolved = try CaptureStaging.load(token: token, root: root, history: [])
        XCTAssertEqual(resolved.request.title, "Screenshot")
        XCTAssertEqual(resolved.request.body, "Selected text body")
        XCTAssertEqual(resolved.request.requestID, "alfred-image-1")
        XCTAssertEqual(resolved.files.count, 1)
        XCTAssertEqual(resolved.files[0].name, "Screenshot.png")
        XCTAssertEqual(resolved.files[0].byteCount, Int64(data.count))
        XCTAssertEqual(resolved.files[0].digest.count, 64)
    }

    func testWorkflowStyleManifestWithNullFieldsDecodes() throws {
        let token = UUID().uuidString.lowercased()
        let directory = root.appendingPathComponent(token)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        let json = """
        {"version":1,"requestID":"alfred-null-1","title":"Text","origin":"Alfred","body":"Selected","url":null,"link":null,"newMarkdown":false,"files":[]}
        """
        try Data(json.utf8).write(to: directory.appendingPathComponent(CaptureStaging.manifestName))
        let resolved = try CaptureStaging.load(token: token, root: root, history: [])
        XCTAssertEqual(resolved.request.body, "Selected")
        XCTAssertNil(resolved.request.sourceURL)
        XCTAssertNil(resolved.request.rawLink)
        XCTAssertTrue(resolved.files.isEmpty)
    }

    func testStagedManifestRejectsTraversalSymlinksAndUnsafeNames() throws {
        let outside = root.deletingLastPathComponent().appendingPathComponent("outside-\(UUID().uuidString)")
        try Data("secret".utf8).write(to: outside)
        defer { try? FileManager.default.removeItem(at: outside) }

        let traversal = root.appendingPathComponent(UUID().uuidString.lowercased())
        try FileManager.default.createDirectory(at: traversal, withIntermediateDirectories: true)
        try JSONEncoder().encode(CaptureStagingManifest(files: [CaptureStagedFile(name: "secret", file: "../secret")]))
            .write(to: traversal.appendingPathComponent(CaptureStaging.manifestName))
        XCTAssertThrowsError(try CaptureStaging.load(token: traversal.lastPathComponent, root: root, history: []))

        let symlink = root.appendingPathComponent(UUID().uuidString.lowercased())
        try FileManager.default.createDirectory(at: symlink, withIntermediateDirectories: true)
        try FileManager.default.createSymbolicLink(at: symlink.appendingPathComponent("secret"), withDestinationURL: outside)
        try JSONEncoder().encode(CaptureStagingManifest(files: [CaptureStagedFile(name: "secret", file: "secret")]))
            .write(to: symlink.appendingPathComponent(CaptureStaging.manifestName))
        XCTAssertThrowsError(try CaptureStaging.load(token: symlink.lastPathComponent, root: root, history: []))

        let missing = root.appendingPathComponent(UUID().uuidString.lowercased())
        try FileManager.default.createDirectory(at: missing, withIntermediateDirectories: true)
        try JSONEncoder().encode(CaptureStagingManifest(files: [CaptureStagedFile(name: "missing", file: "missing.png")]))
            .write(to: missing.appendingPathComponent(CaptureStaging.manifestName))
        XCTAssertThrowsError(try CaptureStaging.load(token: missing.lastPathComponent, root: root, history: []))
    }
}

private extension URL {
    func contentsOfDirectoryForTest() -> [URL] {
        (try? FileManager.default.contentsOfDirectory(at: self, includingPropertiesForKeys: nil)) ?? []
    }
}
