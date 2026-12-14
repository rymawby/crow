import XCTest
@testable import CrowApp
import CrowCore

@MainActor
final class AlfredCaptureStoreTests: XCTestCase {
    private func root() throws -> URL {
        let url = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
        addTeardownBlock { try? FileManager.default.removeItem(at: url) }
        return url
    }

    private func makeStore(_ root: URL) async -> CrowStore {
        let store = CrowStore(storage: root.appendingPathComponent("workspace.json"), lockProvider: UnlockedProvider())
        await store.waitForFileOperations()
        return store
    }

    @discardableResult
    private func stage(_ root: URL, manifest: CaptureStagingManifest, files: [String: Data]) throws -> String {
        let token = UUID().uuidString.lowercased()
        let directory = root.appendingPathComponent("Capture Staging").appendingPathComponent(token)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        for (name, data) in files { try data.write(to: directory.appendingPathComponent(name)) }
        try JSONEncoder().encode(manifest).write(to: directory.appendingPathComponent(CaptureStaging.manifestName))
        return token
    }

    func testImageCaptureCopiesADurableAttachmentAndLeavesTheOriginalUntouched() async throws {
        let root = try root()
        let store = await makeStore(root)
        let original = Data([0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A])
        let token = try stage(root, manifest: CaptureStagingManifest(requestID: "alfred-image-1", title: "Screenshot", origin: "Alfred", files: [CaptureStagedFile(name: "Screenshot.png", file: "Screenshot.png")]), files: ["Screenshot.png": original])
        store.receiveIncomingURL(CrowCaptureURL.makeStaged(token: token))
        let item = try XCTUnwrap(store.workspace.activeInbox.first)
        XCTAssertEqual(item.title, "Screenshot")
        let attachment = try XCTUnwrap(item.attachments.first)
        XCTAssertTrue(attachment.isImage)
        XCTAssertEqual(attachment.name, "Screenshot.png")
        XCTAssertFalse(attachment.path.contains("/Capture Staging/"))
        XCTAssertTrue(FileManager.default.fileExists(atPath: attachment.path))
        XCTAssertEqual(try Data(contentsOf: URL(fileURLWithPath: attachment.path)), original)
        XCTAssertFalse(FileManager.default.fileExists(atPath: root.appendingPathComponent("Capture Staging").appendingPathComponent(token).path))

        let restored = await makeStore(root)
        XCTAssertEqual(restored.workspace.activeInbox.first?.attachments.first?.path, attachment.path)
        XCTAssertEqual(try Data(contentsOf: URL(fileURLWithPath: attachment.path)), original)
    }

    func testMultipleFilesBecomeOneCaptureWithPerFileAttachmentsAndRetryIsIdempotent() async throws {
        let root = try root()
        let store = await makeStore(root)
        let token = try stage(root, manifest: CaptureStagingManifest(requestID: "alfred-multi-1", title: "Two files", origin: "Alfred", files: [
            CaptureStagedFile(name: "one.txt", file: "one.txt"),
            CaptureStagedFile(name: "two.txt", file: "two.txt")
        ]), files: ["one.txt": Data("one".utf8), "two.txt": Data("two".utf8)])
        let url = CrowCaptureURL.makeStaged(token: token)
        store.receiveIncomingURL(url)
        XCTAssertEqual(store.workspace.activeInbox.count, 1)
        XCTAssertEqual(store.workspace.activeInbox.first?.attachments.map(\.name), ["one.txt", "two.txt"])
        store.receiveIncomingURL(url)
        XCTAssertEqual(store.workspace.activeInbox.count, 1)
        XCTAssertEqual(store.workspace.activeInbox.first?.attachments.count, 2)
    }

    func testDuplicateDisplayNamesKeepDistinctDurableFiles() async throws {
        let root = try root()
        let store = await makeStore(root)
        let token = try stage(root, manifest: CaptureStagingManifest(requestID: "alfred-dupes-1", title: "Same names", origin: "Alfred", files: [
            CaptureStagedFile(name: "photo.png", file: "1-photo.png"),
            CaptureStagedFile(name: "photo.png", file: "2-photo.png")
        ]), files: ["1-photo.png": Data("first".utf8), "2-photo.png": Data("second".utf8)])
        store.receiveIncomingURL(CrowCaptureURL.makeStaged(token: token))
        let attachments = try XCTUnwrap(store.workspace.activeInbox.first?.attachments)
        XCTAssertEqual(attachments.map(\.name), ["photo.png", "photo.png"])
        XCTAssertEqual(Set(attachments.map(\.path)).count, 2)
        XCTAssertEqual(try Data(contentsOf: URL(fileURLWithPath: attachments[0].path)), Data("first".utf8))
        XCTAssertEqual(try Data(contentsOf: URL(fileURLWithPath: attachments[1].path)), Data("second".utf8))
    }

    func testReusingARequestIDForDifferentFilesIsRejected() async throws {
        let root = try root()
        let store = await makeStore(root)
        let firstToken = try stage(root, manifest: CaptureStagingManifest(requestID: "alfred-mismatch-1", title: "Same id", origin: "Alfred", files: [CaptureStagedFile(name: "first.txt", file: "first.txt")]), files: ["first.txt": Data("first".utf8)])
        store.receiveIncomingURL(CrowCaptureURL.makeStaged(token: firstToken))
        let original = try XCTUnwrap(store.workspace.activeInbox.first)
        let secondToken = try stage(root, manifest: CaptureStagingManifest(requestID: "alfred-mismatch-1", title: "Same id", origin: "Alfred", files: [CaptureStagedFile(name: "second.txt", file: "second.txt")]), files: ["second.txt": Data("second".utf8)])
        store.receiveIncomingURL(CrowCaptureURL.makeStaged(token: secondToken))
        XCTAssertEqual(store.workspace.activeInbox.count, 1)
        XCTAssertEqual(store.workspace.activeInbox.first?.id, original.id)
        XCTAssertEqual(store.workspace.activeInbox.first?.attachments.map(\.name), ["first.txt"])
        XCTAssertTrue(store.automationNotice?.contains("different") == true)
    }

    func testOriginalSourceFileIsNeverModifiedOrDeleted() async throws {
        let root = try root()
        let source = root.appendingPathComponent("Original.png")
        let data = Data("original-image".utf8)
        try data.write(to: source)
        let token = UUID().uuidString.lowercased()
        let directory = root.appendingPathComponent("Capture Staging").appendingPathComponent(token)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        try FileManager.default.copyItem(at: source, to: directory.appendingPathComponent("staged.png"))
        try JSONEncoder().encode(CaptureStagingManifest(requestID: "alfred-original-1", title: "Original", origin: "Alfred", files: [CaptureStagedFile(name: "Original.png", file: "staged.png")]))
            .write(to: directory.appendingPathComponent(CaptureStaging.manifestName))
        let store = await makeStore(root)
        store.receiveIncomingURL(CrowCaptureURL.makeStaged(token: token))
        XCTAssertEqual(try Data(contentsOf: source), data)
        let attachment = try XCTUnwrap(store.workspace.activeInbox.first?.attachments.first)
        XCTAssertEqual(try Data(contentsOf: URL(fileURLWithPath: attachment.path)), data)
    }

    func testRedeliveredStagedURLResolvesTheExistingCaptureAfterTheManifestIsGone() async throws {
        let root = try root()
        let store = await makeStore(root)
        let token = try stage(root, manifest: CaptureStagingManifest(requestID: "alfred-redeliver-1", title: "Once", origin: "Alfred"), files: [:])
        let url = CrowCaptureURL.makeStaged(token: token)
        store.receiveIncomingURL(url)
        let item = try XCTUnwrap(store.workspace.activeInbox.first)
        XCTAssertFalse(FileManager.default.fileExists(atPath: root.appendingPathComponent("Capture Staging").appendingPathComponent(token).path))
        let restored = await makeStore(root)
        restored.receiveIncomingURL(url)
        XCTAssertEqual(restored.workspace.activeInbox.count, 1)
        XCTAssertEqual(restored.workspace.activeInbox.first?.id, item.id)
        XCTAssertNil(restored.error)
    }

    func testRedeliveredStagedURLReportsFiledAndRemovedStates() async throws {
        let root = try root()
        let captureFolder = root.appendingPathComponent("Captures")
        try FileManager.default.createDirectory(at: captureFolder, withIntermediateDirectories: true)
        let store = await makeStore(root)
        try store.setCaptureFolder(captureFolder)
        let token = try stage(root, manifest: CaptureStagingManifest(requestID: "alfred-redeliver-2", title: "Filed", origin: "Alfred"), files: [:])
        let url = CrowCaptureURL.makeStaged(token: token)
        store.receiveIncomingURL(url)
        let item = try XCTUnwrap(store.workspace.activeInbox.first)
        store.fileInboxItem(item.id, to: .done)
        store.receiveIncomingURL(url)
        XCTAssertTrue(store.automationNotice?.contains("filed") == true)
        XCTAssertEqual(store.workspace.inboxItems.count, 1)

        let removedToken = try stage(root, manifest: CaptureStagingManifest(requestID: "alfred-redeliver-3", title: "Removed", origin: "Alfred"), files: [:])
        store.receiveIncomingURL(CrowCaptureURL.makeStaged(token: removedToken))
        let removed = try XCTUnwrap(store.workspace.activeInbox.first)
        store.workspace.removeInboxItem(removed.id)
        store.receiveIncomingURL(CrowCaptureURL.makeStaged(token: removedToken))
        XCTAssertTrue(store.automationNotice?.contains("removed") == true)
    }

    func testCancellingAStagedComposerRemovesTheHandoffAndLeavesInboxEmpty() async throws {
        let root = try root()
        let store = await makeStore(root)
        let token = try stage(root, manifest: CaptureStagingManifest(requestID: "alfred-cancel-1", origin: "Alfred", files: [CaptureStagedFile(name: "one.txt", file: "one.txt")]), files: ["one.txt": Data("one".utf8)])
        store.receiveIncomingURL(CrowCaptureURL.makeStaged(token: token))
        XCTAssertNotNil(store.pendingCapture)
        XCTAssertTrue(store.workspace.activeInbox.isEmpty)
        store.cancelPendingCapture()
        XCTAssertNil(store.pendingCapture)
        XCTAssertTrue(store.workspace.activeInbox.isEmpty)
        XCTAssertFalse(FileManager.default.fileExists(atPath: root.appendingPathComponent("Capture Staging").appendingPathComponent(token).path))
    }

    func testUnreadableStagedFileLeavesInboxEmptyWithAnError() async throws {
        let root = try root()
        let store = await makeStore(root)
        let token = try stage(root, manifest: CaptureStagingManifest(requestID: "alfred-denied-1", title: "Denied", origin: "Alfred", files: [CaptureStagedFile(name: "private.txt", file: "private.txt")]), files: ["private.txt": Data("secret".utf8)])
        let file = root.appendingPathComponent("Capture Staging").appendingPathComponent(token).appendingPathComponent("private.txt")
        try FileManager.default.setAttributes([.posixPermissions: 0o000], ofItemAtPath: file.path)
        store.receiveIncomingURL(CrowCaptureURL.makeStaged(token: token))
        XCTAssertTrue(store.workspace.activeInbox.isEmpty)
        XCTAssertNotNil(store.error)
        try? FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: file.path)
    }

    func testPartialFailureRollsBackTheWholeCaptureAndReportsTheItem() async throws {
        let root = try root()
        let store = await makeStore(root)
        let token = try stage(root, manifest: CaptureStagingManifest(requestID: "alfred-partial-1", title: "Partial", origin: "Alfred", files: [
            CaptureStagedFile(name: "good.txt", file: "good.txt"),
            CaptureStagedFile(name: "missing.txt", file: "missing.txt")
        ]), files: ["good.txt": Data("good".utf8)])
        store.receiveIncomingURL(CrowCaptureURL.makeStaged(token: token))
        XCTAssertTrue(store.workspace.activeInbox.isEmpty)
        let message = try XCTUnwrap(store.error)
        XCTAssertTrue(message.contains("missing.txt"), message)
        XCTAssertTrue(FileManager.default.fileExists(atPath: root.appendingPathComponent("Capture Staging").appendingPathComponent(token).path))
        XCTAssertFalse(FileManager.default.fileExists(atPath: root.appendingPathComponent("Capture Attachments").path))
    }

    func testTextAndURLArePreservedAndWrittenIntoTheFiledNote() async throws {
        let root = try root()
        let captureFolder = root.appendingPathComponent("Captures")
        try FileManager.default.createDirectory(at: captureFolder, withIntermediateDirectories: true)
        let store = await makeStore(root)
        try store.setCaptureFolder(captureFolder)
        let body = "Selected paragraph\nwith a second line."
        store.receiveIncomingURL(CrowCaptureURL.make(title: "Selected text", origin: "Alfred", body: body, sourceURL: "https://example.test/article", requestID: "alfred-text-1"))
        let item = try XCTUnwrap(store.workspace.activeInbox.first)
        XCTAssertEqual(item.body, body)
        XCTAssertEqual(item.sourceURL, "https://example.test/article")
        store.fileInboxItem(item.id, to: .backlog)
        let note = try XCTUnwrap(store.workspace.filedInbox.first?.notePath)
        let text = try String(contentsOfFile: note, encoding: .utf8)
        XCTAssertTrue(text.contains(body))
        XCTAssertTrue(text.contains("https://example.test/article"))
    }

    func testFilingATitleOnlyNewMarkdownCaptureKeepsTheNoteEmpty() async throws {
        let root = try root()
        let captureFolder = root.appendingPathComponent("Captures")
        try FileManager.default.createDirectory(at: captureFolder, withIntermediateDirectories: true)
        let store = await makeStore(root)
        try store.setCaptureFolder(captureFolder)
        store.receiveIncomingURL(CrowCaptureURL.make(title: "Empty note", newMarkdown: true, requestID: "alfred-empty-note-1"))
        let item = try XCTUnwrap(store.workspace.activeInbox.first)
        let note = try XCTUnwrap(item.notePath)
        XCTAssertEqual(try String(contentsOfFile: note, encoding: .utf8), "")
        store.fileInboxItem(item.id, to: .backlog)
        XCTAssertEqual(try String(contentsOfFile: note, encoding: .utf8), "")
    }

    func testFilingAnImageCaptureKeepsTheAttachmentAccessibleAndLinksIt() async throws {
        let root = try root()
        let captureFolder = root.appendingPathComponent("Captures")
        try FileManager.default.createDirectory(at: captureFolder, withIntermediateDirectories: true)
        let store = await makeStore(root)
        try store.setCaptureFolder(captureFolder)
        let token = try stage(root, manifest: CaptureStagingManifest(requestID: "alfred-image-file-1", title: "Image card", origin: "Alfred", files: [CaptureStagedFile(name: "Photo.jpg", file: "Photo.jpg")]), files: ["Photo.jpg": Data("jpeg-bytes".utf8)])
        store.receiveIncomingURL(CrowCaptureURL.makeStaged(token: token))
        let item = try XCTUnwrap(store.workspace.activeInbox.first)
        let attachment = try XCTUnwrap(item.attachments.first)
        store.fileInboxItem(item.id, to: .work)
        let filed = try XCTUnwrap(store.workspace.filedInbox.first)
        XCTAssertEqual(filed.attachments.map(\.path), [attachment.path])
        let note = try XCTUnwrap(filed.notePath)
        let text = try String(contentsOfFile: note, encoding: .utf8)
        XCTAssertTrue(text.contains("Photo.jpg"))
        XCTAssertTrue(text.contains(attachment.path) || text.contains(URL(fileURLWithPath: attachment.path).absoluteString))
        XCTAssertTrue(FileManager.default.fileExists(atPath: attachment.path))
        XCTAssertEqual(store.workspace.files.count, 1)
    }
}
