import XCTest

final class AlfredWorkflowTests: XCTestCase {
    private var workflow: URL {
        URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .appendingPathComponent("alfred/CrowCapture", isDirectory: true)
    }

    func testWorkflowHasValidObjectsConnectionsAndScripts() throws {
        let plistURL = workflow.appendingPathComponent("info.plist")
        let data = try Data(contentsOf: plistURL)
        let plist = try XCTUnwrap(PropertyListSerialization.propertyList(from: data, options: [], format: nil) as? [String: Any])
        XCTAssertEqual(plist["bundleid"] as? String, "local.crow.alfred-capture")
        let objects = try XCTUnwrap(plist["objects"] as? [[String: Any]])
        let uids = Set(objects.compactMap { $0["uid"] as? String })
        XCTAssertEqual(uids.count, objects.count)
        let types = Set(objects.compactMap { $0["type"] as? String })
        XCTAssertTrue(types.contains("alfred.workflow.input.scriptfilter"))
        XCTAssertTrue(types.contains("alfred.workflow.trigger.universalaction"))
        XCTAssertTrue(types.contains("alfred.workflow.trigger.action"))
        XCTAssertTrue(types.contains("alfred.workflow.action.script"))
        XCTAssertTrue(types.contains("alfred.workflow.output.notification"))
        let connections = try XCTUnwrap(plist["connections"] as? [String: [[String: Any]]])
        XCTAssertFalse(connections.isEmpty)
        for (source, destinations) in connections {
            XCTAssertTrue(uids.contains(source), "Unknown connection source \(source)")
            for destination in destinations {
                let uid = try XCTUnwrap(destination["destinationuid"] as? String)
                XCTAssertTrue(uids.contains(uid), "Unknown connection destination \(uid)")
            }
        }

        for script in ["filter.js", "run.js"] {
            let url = workflow.appendingPathComponent("scripts/\(script)")
            XCTAssertTrue(FileManager.default.fileExists(atPath: url.path), script)
            let attributes = try FileManager.default.attributesOfItem(atPath: url.path)
            let permissions = try XCTUnwrap(attributes[.posixPermissions] as? NSNumber).intValue
            XCTAssertNotEqual(permissions & 0o111, 0, "\(script) must be executable")
            let text = try String(contentsOf: url, encoding: .utf8)
            XCTAssertTrue(text.contains("function run("), script)
        }
        XCTAssertTrue(FileManager.default.fileExists(atPath: workflow.appendingPathComponent("icon.png").path))
    }

    func testTrackedWorkflowArchiveMatchesSource() throws {
        let repoRoot = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
        let archive = repoRoot.appendingPathComponent("alfred/Crow Capture.alfredworkflow")
        XCTAssertTrue(FileManager.default.fileExists(atPath: archive.path), "Tracked .alfredworkflow archive is missing")
        let expected = ["info.plist", "README.md", "icon.png", "scripts/run.js", "scripts/filter.js"]
        let listing = String(data: try unzip(["-Z1", archive.path]), encoding: .utf8) ?? ""
        let entries = Set(listing.split(separator: "\n").map(String.init).filter { !$0.hasSuffix("/") })
        XCTAssertEqual(entries, Set(expected), "Tracked workflow archive does not contain the expected source files")
        for file in expected {
            let archived = try unzip(["-p", archive.path, file])
            let source = try Data(contentsOf: workflow.appendingPathComponent(file))
            XCTAssertEqual(archived, source, "Tracked workflow archive is stale for \(file); rerun scripts/build-alfred-workflow.sh")
        }
    }

    private func unzip(_ arguments: [String]) throws -> Data {
        let process = Process()
        process.executableURL = URL(fileURLWithPath: "/usr/bin/unzip")
        process.arguments = arguments
        let output = Pipe()
        process.standardOutput = output
        try process.run()
        let data = output.fileHandleForReading.readDataToEndOfFile()
        process.waitUntilExit()
        XCTAssertEqual(process.terminationStatus, 0, "unzip failed: \(arguments)")
        return data
    }
}
