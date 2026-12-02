import Foundation
import XCTest

final class CrowUITests: XCTestCase {
    private var root: URL!
    private var note: URL!
    private var app: XCUIApplication!

    override func setUpWithError() throws {
        continueAfterFailure = false
        root = FileManager.default.temporaryDirectory.appendingPathComponent("CrowUITest-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        if name.contains("testLeaderShowsObsidianForVaultCard") {
            try FileManager.default.createDirectory(at: root.appendingPathComponent(".obsidian"), withIntermediateDirectories: true)
        }
        note = root.appendingPathComponent("fixture.md")
        var fixture = "---\ntitle: UI Fixture\nstatus: backlog\n---\n# UI Fixture\nOriginal body.\n"
        if name.contains("testLeaderDuplicateHeadingSecondBlockedIsDistinct") {
            fixture = "---\ntitle: UI Fixture\nkanban-plugin: board\n---\n## Backlog\n- [ ] First backlog task\n  Indented detail\n## Blocked\n- [ ] First blocked task\n## Work\n- [ ] Work task\n## Blocked\n- [ ] Second blocked task\n"
        } else if name.contains("testLeaderOpensCardAsKanbanBoard") || name.contains("testLeaderEditsBoardTask") {
            fixture = "---\ntitle: UI Fixture\nkanban-plugin: board\n---\n## Backlog\n- [ ] Board task\n## Work\n- [ ] Work task\n"
        } else if name.contains("testOpenBoardAppearsInSidebar") {
            fixture = "---\ntitle: UI Fixture\nkanban-plugin: board\n---\n## Backlog\n- [ ] Board task\n## Work\n- [ ] Work task\n"
        } else if name.contains("testKanbanCardsAndOffscreenColumnsAreAccessible") || name.contains("testDragCardBetweenColumns") || name.contains("testLeaderShortlist") {
            fixture = "---\ntitle: UI Fixture\nkanban-plugin: board\n---\n"
            for column in 1...7 {
                fixture += "## Column \(column)\n"
                for row in 1...25 { fixture += "- [ ] Card \(column)-\(row)\n" }
            }
        }
        try Data(fixture.utf8).write(to: note)
        let workspace = root.appendingPathComponent("workspace.json")
        let projects = root.appendingPathComponent("t3-projects.json")
        try Data(#"[{"id":"crow","title":"crow","repository":"rymawby/crow"}]"#.utf8).write(to: projects)
        app = XCUIApplication()
        app.launchEnvironment["CROW_WORKSPACE_PATH"] = workspace.path
        app.launchEnvironment["CROW_T3_PROJECTS_PATH"] = projects.path
        app.launch()
        app.typeKey("o", modifierFlags: .command)
        let panel = app.dialogs.firstMatch
        XCTAssertTrue(panel.waitForExistence(timeout: 5))
        app.typeKey("g", modifierFlags: [.command, .shift])
        app.typeText(note.path)
        app.typeKey(.return, modifierFlags: [])
        app.typeKey(.return, modifierFlags: [])
    }

    override func tearDownWithError() throws {
        app?.terminate()
        if let root { try? FileManager.default.removeItem(at: root) }
    }

    private func openFixture() {
        let card = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "UI Fixture")).firstMatch
        XCTAssertTrue(card.waitForExistence(timeout: 10))
        card.click()
        XCTAssertTrue(app.buttons["Edit Markdown"].waitForExistence(timeout: 5), app.debugDescription)
        app.buttons["Edit Markdown"].click()
    }

    func testExplicitSaveUpdatesOnlyFixture() throws {
        openFixture()
        let editor = app.textViews.firstMatch
        XCTAssertTrue(editor.waitForExistence(timeout: 5))
        editor.click()
        editor.typeKey("a", modifierFlags: .command)
        editor.typeText("# Changed fixture\nSaved text.\n")
        app.typeKey("s", modifierFlags: .command)
        let predicate = NSPredicate { _, _ in (try? String(contentsOf: self.note, encoding: .utf8)) == "# Changed fixture\nSaved text.\n" }
        let saved = expectation(for: predicate, evaluatedWith: nil)
        wait(for: [saved], timeout: 10)
    }

    func testExternalChangePreservesDirtyDraft() throws {
        openFixture()
        let editor = app.textViews.firstMatch
        XCTAssertTrue(editor.waitForExistence(timeout: 5))
        editor.click(); editor.typeKey("a", modifierFlags: .command); editor.typeText("# Unsaved draft\n")
        try Data("# External version\n".utf8).write(to: note, options: .atomic)
        XCTAssertTrue(app.staticTexts["Changed externally — your draft is preserved."].waitForExistence(timeout: 10))
        XCTAssertFalse(app.buttons["Save changes"].isEnabled)
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), "# External version\n")
        XCTAssertTrue((editor.value as? String ?? "").contains("Unsaved draft"))
    }

    func testCommandSearchOpensMatchingCard() {
        XCTAssertTrue(app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "UI Fixture")).firstMatch.waitForExistence(timeout: 10))
        let capture = XCTAttachment(screenshot: app.screenshot())
        capture.name = "Small board"; capture.lifetime = .keepAlways; add(capture)
        app.typeKey("k", modifierFlags: [.command, .shift])
        let palette = app.sheets.firstMatch
        XCTAssertTrue(palette.waitForExistence(timeout: 5))
        let search = palette.textFields["Search"]
        XCTAssertTrue(search.waitForExistence(timeout: 5))
        search.click(); search.typeText("UI Fixture")
        let match = palette.buttons.matching(NSPredicate(format: "label CONTAINS %@", "UI Fixture")).firstMatch
        XCTAssertTrue(match.waitForExistence(timeout: 5)); match.click()
        XCTAssertTrue(app.buttons["Edit Markdown"].waitForExistence(timeout: 5), app.debugDescription)
    }

    func testWindowCloseKeepsDirtyDraftWhenCancelled() throws {
        openFixture()
        let editor = app.textViews.firstMatch
        XCTAssertTrue(editor.waitForExistence(timeout: 5))
        editor.click(); editor.typeKey("a", modifierFlags: .command); editor.typeText("# Unsaved fixture\n")
        app.windows.firstMatch.buttons[XCUIIdentifierCloseWindow].click()
        let keep = app.buttons["Keep editing"]
        XCTAssertTrue(keep.waitForExistence(timeout: 5)); keep.click()
        XCTAssertTrue((editor.value as? String ?? "").contains("Unsaved fixture"))
        XCTAssertTrue(try String(contentsOf: note, encoding: .utf8).contains("Original body."))
        app.buttons["Close"].click()
        let discard = app.buttons["Discard draft"]
        XCTAssertTrue(discard.waitForExistence(timeout: 5)); discard.click()
    }

    func testSecondExternalChangeDuringComparisonCannotBeOverwritten() throws {
        openFixture()
        let editor = app.textViews.firstMatch
        XCTAssertTrue(editor.waitForExistence(timeout: 5))
        editor.click(); editor.typeKey("a", modifierFlags: .command); editor.typeText("# My draft\n")
        try Data("# First external edit\n".utf8).write(to: note, options: .atomic)
        let compare = app.buttons["Compare versions"]
        XCTAssertTrue(compare.waitForExistence(timeout: 10)); compare.click()
        let reconciled = app.buttons["I reconciled the draft…"]
        XCTAssertTrue(reconciled.waitForExistence(timeout: 5))
        try Data("# Second external edit\n".utf8).write(to: note, options: .atomic)
        reconciled.click()
        let confirm = app.buttons["I reconciled the draft"]
        XCTAssertTrue(confirm.waitForExistence(timeout: 5)); confirm.click()
        app.typeKey("s", modifierFlags: .command)
        XCTAssertTrue(compare.waitForExistence(timeout: 10))
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), "# Second external edit\n")
        XCTAssertTrue((editor.value as? String ?? "").contains("My draft"))
        app.buttons["Close"].firstMatch.click()
        let discard = app.buttons["Discard draft"]
        XCTAssertTrue(discard.waitForExistence(timeout: 5)); discard.click()
    }

    func testKeyboardFilterOpenEditAndSave() throws {
        let fixture = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "UI Fixture")).firstMatch
        if !fixture.waitForExistence(timeout: 10) {
            let capture = XCTAttachment(screenshot: app.screenshot()); capture.name = "Fixture missing"; capture.lifetime = .keepAlways; add(capture)
            XCTFail("Fixture not imported: \(app.debugDescription)"); return
        }
        app.typeKey("/", modifierFlags: [])
        let filter = app.textFields["Filter title or preview"]
        XCTAssertTrue(filter.waitForExistence(timeout: 5)); filter.typeText("UI Fixture")
        filter.typeKey(.escape, modifierFlags: [])
        app.typeKey(.return, modifierFlags: [])
        XCTAssertTrue(app.buttons["Edit Markdown"].waitForExistence(timeout: 5))
        app.typeKey("e", modifierFlags: [])
        let editor = app.textViews.firstMatch
        XCTAssertTrue(editor.waitForExistence(timeout: 5))
        editor.typeKey("a", modifierFlags: .command); editor.typeText("# Keyboard fixture\n")
        app.typeKey("s", modifierFlags: .command)
        let saved = expectation(for: NSPredicate { _, _ in (try? String(contentsOf: self.note, encoding: .utf8)) == "# Keyboard fixture\n" }, evaluatedWith: nil)
        wait(for: [saved], timeout: 10)
    }

    func testKanbanCardsAndOffscreenColumnsAreAccessible() throws {
        let markdown = try String(contentsOf: note, encoding: .utf8)
        let fixture = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "UI Fixture")).firstMatch
        XCTAssertTrue(fixture.waitForExistence(timeout: 10)); fixture.click()
        app.buttons["Open as Kanban board"].click()
        app.typeKey("j", modifierFlags: [])
        app.typeKey("l", modifierFlags: [])
        app.typeKey(.return, modifierFlags: [])
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "Card 2-2")).firstMatch.waitForExistence(timeout: 5))
        app.buttons["Close"].firstMatch.click()
        let next = app.buttons["Next column"]
        XCTAssertTrue(next.waitForExistence(timeout: 5))
        for _ in 0..<4 { next.click() }
        let card = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "Card 6-1")).firstMatch
        XCTAssertTrue(card.waitForExistence(timeout: 5)); card.click()
        XCTAssertTrue(app.staticTexts["Kanban card"].waitForExistence(timeout: 5))
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), markdown)
    }

    func testDragCardBetweenColumns() throws {
        let fixture = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "UI Fixture")).firstMatch
        XCTAssertTrue(fixture.waitForExistence(timeout: 10)); fixture.click()
        app.buttons["Open as Kanban board"].click()
        let source = app.buttons["Card 1-1"], destination = app.buttons["Card 2-1"]
        XCTAssertTrue(source.waitForExistence(timeout: 5)); XCTAssertTrue(destination.waitForExistence(timeout: 5))
        source.press(forDuration: 0.6, thenDragTo: destination)
        let expected = expectation(for: NSPredicate { _, _ in
            guard let text = try? String(contentsOf: self.note, encoding: .utf8) else { return false }
            guard let column = text.range(of: "## Column 2"), let card = text.range(of: "- [ ] Card 1-1\n") else { return false }
            return card.lowerBound > column.lowerBound
        }, evaluatedWith: nil)
        wait(for: [expected], timeout: 8)
    }

    func testClearingSearchKeepsCurrentView() {
        let backlog = app.buttons["Backlog"].firstMatch
        XCTAssertTrue(backlog.waitForExistence(timeout: 10)); backlog.click()
        let search = app.textFields["Filter title or preview"]
        search.click(); search.typeText("no such fixture")
        let clear = app.buttons["Clear filters"]
        XCTAssertTrue(clear.waitForExistence(timeout: 5)); clear.click()
        XCTAssertTrue(app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "UI Fixture")).firstMatch.waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["Backlog"].firstMatch.exists)
    }

    // MARK: - Leader menu

    private func workspaceOverrides() -> [[String: Any]] {
        guard let data = try? Data(contentsOf: root.appendingPathComponent("workspace.json")),
              let object = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else { return [] }
        return object["files"] as? [[String: Any]] ?? []
    }

    func testLeaderSpaceMovesWorkspaceCardAndPreservesSource() throws {
        XCTAssertTrue(app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "UI Fixture")).firstMatch.waitForExistence(timeout: 10))
        let original = try String(contentsOf: note, encoding: .utf8)
        app.typeKey(.escape, modifierFlags: [])
        app.typeKey(.space, modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Commands"].waitForExistence(timeout: 5), app.debugDescription)
        app.typeKey("m", modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Space › Move"].waitForExistence(timeout: 5))
        app.typeKey("w", modifierFlags: [])
        let moved = expectation(for: NSPredicate { _, _ in self.workspaceOverrides().contains { ($0["override"] as? String) == "work" } }, evaluatedWith: nil)
        wait(for: [moved], timeout: 10)
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), original)
        XCTAssertFalse(app.staticTexts["Commands"].exists)
    }

    func testLeaderAppsShowsPayloadAvailabilityAndCancelRestoresTyping() {
        XCTAssertTrue(app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "UI Fixture")).firstMatch.waitForExistence(timeout: 10))
        app.typeKey(.escape, modifierFlags: [])
        app.typeKey(.space, modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Commands"].waitForExistence(timeout: 5))
        XCTAssertFalse(app.buttons["Open as Kanban board"].exists)
        app.typeKey("a", modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Space › Apps"].waitForExistence(timeout: 5))
        XCTAssertFalse(app.buttons["Obsidian"].exists)
        XCTAssertTrue(app.buttons["Open in default editor"].exists)
        app.typeKey("t", modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Space › T3 Code"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.buttons["Text"].exists)
        XCTAssertTrue(app.buttons["Link"].exists)
        XCTAssertTrue(app.buttons["Full rendered text"].exists)
        XCTAssertFalse(app.buttons["File"].exists)
        app.typeKey(.escape, modifierFlags: [])
        XCTAssertFalse(app.staticTexts["Space › T3 Code"].exists)
        let search = app.textFields["Filter title or preview"]
        search.click()
        search.typeText("UI Fixture ")
        XCTAssertTrue((search.value as? String ?? "").contains("UI Fixture "))
    }

    func testLeaderShowsObsidianForVaultCard() {
        XCTAssertTrue(app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "UI Fixture")).firstMatch.waitForExistence(timeout: 10))
        app.typeKey(.escape, modifierFlags: [])
        app.typeKey(.space, modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Commands"].waitForExistence(timeout: 5))
        app.typeKey("a", modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Space › Apps"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.buttons["Obsidian"].exists)
        XCTAssertTrue(app.buttons["Open in default editor"].exists)
        app.typeKey(.escape, modifierFlags: [])
        XCTAssertFalse(app.staticTexts["Space › Apps"].exists)
    }

    func testLeaderOpensCardAsKanbanBoard() {
        XCTAssertTrue(app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "UI Fixture")).firstMatch.waitForExistence(timeout: 10))
        app.typeKey(.escape, modifierFlags: [])
        app.typeKey(.space, modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Commands"].waitForExistence(timeout: 5))
        app.typeKey("k", modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Backlog"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.buttons["Board task"].waitForExistence(timeout: 5))
    }

    func testLeaderEditsWorkspaceCardWithoutChangingSource() throws {
        XCTAssertTrue(app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "UI Fixture")).firstMatch.waitForExistence(timeout: 10))
        let original = try String(contentsOf: note, encoding: .utf8)
        app.typeKey(.escape, modifierFlags: [])
        app.typeKey(.space, modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Commands"].waitForExistence(timeout: 5))
        app.typeKey("e", modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Editing Markdown"].waitForExistence(timeout: 5), app.debugDescription)
        XCTAssertTrue(app.textViews.firstMatch.waitForExistence(timeout: 5))
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), original)
        app.typeKey(.escape, modifierFlags: [])
        XCTAssertTrue(app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "UI Fixture")).firstMatch.waitForExistence(timeout: 5))
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), original)
    }

    func testLeaderEditsBoardTaskWithoutChangingBoard() throws {
        let fixture = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "UI Fixture")).firstMatch
        XCTAssertTrue(fixture.waitForExistence(timeout: 10)); fixture.click()
        app.buttons["Open as Kanban board"].click()
        XCTAssertTrue(app.buttons["Board task"].waitForExistence(timeout: 5))
        let original = try String(contentsOf: note, encoding: .utf8)
        app.typeKey(.escape, modifierFlags: [])
        app.typeKey(.space, modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Commands"].waitForExistence(timeout: 5))
        app.typeKey("e", modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Edit card"].waitForExistence(timeout: 5), app.debugDescription)
        let field = app.textFields["Card text"]
        XCTAssertTrue(field.waitForExistence(timeout: 5))
        XCTAssertEqual(field.value as? String, "Board task")
        app.buttons["Cancel"].click()
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), original)
    }

    func testLeaderUnmatchedKeyClosesWithoutMoving() throws {
        XCTAssertTrue(app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "UI Fixture")).firstMatch.waitForExistence(timeout: 10))
        let before = workspaceOverrides()
        app.typeKey(.escape, modifierFlags: [])
        app.typeKey(.space, modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Commands"].waitForExistence(timeout: 5))
        app.typeKey("z", modifierFlags: [])
        XCTAssertFalse(app.staticTexts["Commands"].exists)
        XCTAssertEqual(workspaceOverrides().count, before.count)
        XCTAssertFalse(workspaceOverrides().contains { ($0["override"] as? String) == "work" })
    }

    func testLeaderShortlistDoesNotMoveUntilOriginalNumberSelected() throws {
        let fixture = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "UI Fixture")).firstMatch
        XCTAssertTrue(fixture.waitForExistence(timeout: 10)); fixture.click()
        app.buttons["Open as Kanban board"].click()
        let original = try String(contentsOf: note, encoding: .utf8)
        app.typeKey(.escape, modifierFlags: [])
        app.typeKey(.space, modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Commands"].waitForExistence(timeout: 5))
        app.typeKey("m", modifierFlags: [])
        app.typeKey("c", modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Space › Move"].waitForExistence(timeout: 5))
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), original)
        app.typeKey("3", modifierFlags: [])
        let moved = expectation(for: NSPredicate { _, _ in
            guard let text = try? String(contentsOf: self.note, encoding: .utf8),
                  let first = text.range(of: "## Column 1"),
                  let third = text.range(of: "## Column 3"),
                  let fourth = text.range(of: "## Column 4"),
                  let card = text.range(of: "- [ ] Card 1-1\n") else { return false }
            return card.lowerBound > third.lowerBound && card.lowerBound < fourth.lowerBound && card.lowerBound > first.lowerBound
        }, evaluatedWith: nil)
        wait(for: [moved], timeout: 10)
    }

    func testOpenBoardAppearsInSidebarAndCloses() {
        let fixture = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "UI Fixture")).firstMatch
        XCTAssertTrue(fixture.waitForExistence(timeout: 10)); fixture.click()
        app.buttons["Open as Kanban board"].click()
        XCTAssertTrue(app.staticTexts["Open boards"].waitForExistence(timeout: 5))
        let close = app.buttons["Close UI Fixture board"]
        XCTAssertTrue(close.waitForExistence(timeout: 5))
        close.click()
        XCTAssertFalse(app.staticTexts["Open boards"].exists)
        XCTAssertTrue(app.staticTexts["All work"].waitForExistence(timeout: 5))
    }

    func testLeaderDuplicateHeadingSecondBlockedIsDistinct() throws {
        let fixture = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "UI Fixture")).firstMatch
        XCTAssertTrue(fixture.waitForExistence(timeout: 10)); fixture.click()
        app.buttons["Open as Kanban board"].click()
        let original = try String(contentsOf: note, encoding: .utf8)
        app.typeKey(.escape, modifierFlags: [])
        app.typeKey(.space, modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Commands"].waitForExistence(timeout: 5))
        app.typeKey("m", modifierFlags: [])
        app.typeKey("b", modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Space › Move"].waitForExistence(timeout: 5))
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), original)
        app.typeKey("4", modifierFlags: [])
        let moved = expectation(for: NSPredicate { _, _ in
            guard let text = try? String(contentsOf: self.note, encoding: .utf8),
                  let secondBlocked = text.range(of: "## Blocked\n- [ ] Second blocked task") else { return false }
            guard let task = text.range(of: "- [ ] First backlog task\n  Indented detail\n") else { return false }
            return task.lowerBound > secondBlocked.lowerBound
        }, evaluatedWith: nil)
        wait(for: [moved], timeout: 10)
        let text = try String(contentsOf: note, encoding: .utf8)
        XCTAssertTrue(text.contains("- [ ] First blocked task"))
        XCTAssertEqual(text.components(separatedBy: "## Blocked").count, 3)
    }
}
