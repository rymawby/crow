import Foundation
import AppKit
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
        } else if name.contains("testKanbanCardsAndOffscreenColumnsAreAccessible") || name.contains("testDragCardBetweenColumns") || name.contains("testLeaderShortlist") || name.contains("testMoveCardUpShortcutStillMovesSelectedCard") || name.contains("testCommandKDoesNotOpenPalette") || name.contains("testMoveCardRightMenuAndArrow") {
            fixture = "---\ntitle: UI Fixture\nkanban-plugin: board\n---\n"
            for column in 1...7 {
                fixture += "## Column \(column)\n"
                for row in 1...25 { fixture += "- [ ] Card \(column)-\(row)\n" }
            }
        }
        if name.contains("testAddColumnOnEmptyBoard") {
            fixture = "---\ntitle: UI Fixture\nkanban-plugin: board\n---\n"
        }
        if name.contains("testRecentBoardRemovalKeepsSourceFile") || name.contains("testStandaloneViewRenameAndRemoval") {
            fixture = "---\ntitle: Board Fixture\nkanban-plugin: board\n---\n## Backlog\n- [ ] Recent card\n  Alpha detail\n"
        }
        try Data(fixture.utf8).write(to: note)
        if name.contains("testRecentBoardLocateRecovery") {
            let missing = root.appendingPathComponent("Moved Board.md")
            let actual = root.appendingPathComponent("Actual Board.md")
            try Data("---\ntitle: Actual Board\nkanban-plugin: board\n---\n## Backlog\n- [ ] Recovered card\n".utf8).write(to: actual)
            let reference: [String: Any] = ["id": UUID().uuidString, "bookmark": "", "path": missing.path, "name": "Moved Board"]
            let workspaceJSON: [String: Any] = ["recentBoards": [["reference": reference, "lastOpened": 786_000_000]]]
            try JSONSerialization.data(withJSONObject: workspaceJSON).write(to: root.appendingPathComponent("workspace.json"))
        }
        let workspace = root.appendingPathComponent("workspace.json")
        let projects = root.appendingPathComponent("t3-projects.json")
        var projectJSON = #"[{"id":"crow","title":"crow","repository":"rymawby/crow"}]"#
        var t3CLI: URL?
        if name.contains("testLeaderStartsAndTracksT3Card") {
            let cli = root.appendingPathComponent("t3")
            try Data("""
            #!/bin/sh
            printf '{"threadId":"thread-ui-1","projectId":"project-ui","runId":"run-ui-1"}\\n'
            """.utf8).write(to: cli)
            try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: cli.path)
            t3CLI = cli
            projectJSON = "[{\"title\":\"UI Start\",\"path\":\"\(root.path)\"}]"
        }
        try Data(projectJSON.utf8).write(to: projects)
        app = XCUIApplication()
        app.launchEnvironment["CROW_WORKSPACE_PATH"] = workspace.path
        app.launchEnvironment["CROW_T3_PROJECTS_PATH"] = projects.path
        if let t3CLI { app.launchEnvironment["CROW_T3_CLI_PATH"] = t3CLI.path }
        app.launch()
        app.typeKey("o", modifierFlags: .command)
        let panel = app.dialogs.firstMatch
        XCTAssertTrue(panel.waitForExistence(timeout: 5))
        app.typeKey("g", modifierFlags: [.command, .shift])
        app.typeText(note.path)
        app.typeKey(.return, modifierFlags: [])
        app.typeKey(.return, modifierFlags: [])
        app.activate()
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

    func testRepeatedCaptureURLsReuseExistingWindow() throws {
        let runningApps = NSRunningApplication.runningApplications(withBundleIdentifier: "local.crow.development.xcode")
        guard runningApps.count == 1 else { throw XCTSkip("URL delivery requires exactly one isolated Xcode Crow process") }
        let running = try XCTUnwrap(runningApps.first)
        let applicationURL = try XCTUnwrap(running.bundleURL)
        XCTAssertEqual(app.windows.count, 1)
        for index in 1...3 {
            let url = try XCTUnwrap(URL(string: "crow://add-card?title=Capture%20\(index)&requestId=window-test-\(index)"))
            try NSWorkspace.shared.open([url], withApplicationAt: applicationURL, options: [.withoutActivation], configuration: [:])
        }
        let workspace = root.appendingPathComponent("workspace.json")
        let captures = expectation(for: NSPredicate { _, _ in
            guard let data = try? Data(contentsOf: workspace),
                  let json = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
                  let items = json["inboxItems"] as? [[String: Any]] else { return false }
            return items.filter { ($0["title"] as? String)?.hasPrefix("Capture ") == true }.count == 3
        }, evaluatedWith: nil)
        wait(for: [captures], timeout: 10)
        XCTAssertEqual(app.windows.count, 1, app.debugDescription)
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

    func testCommandPaletteOpensAndRunsViewCommand() {
        XCTAssertTrue(app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "UI Fixture")).firstMatch.waitForExistence(timeout: 10))
        app.typeKey("p", modifierFlags: [.command, .shift])
        let search = app.textFields["Search commands, boards and views"]
        XCTAssertTrue(search.waitForExistence(timeout: 5), app.debugDescription)
        search.typeText("Backlog")
        app.typeKey(.return, modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Backlog"].firstMatch.waitForExistence(timeout: 5))
        XCTAssertFalse(search.exists)
    }

    func testCommandPaletteCancelRestoresEditorCaretAndDraft() throws {
        openFixture()
        let editor = app.textViews.firstMatch
        XCTAssertTrue(editor.waitForExistence(timeout: 5))
        editor.click(); editor.typeKey("a", modifierFlags: .command); editor.typeText("# Draft line")
        app.typeKey("p", modifierFlags: [.command, .shift])
        let search = app.textFields["Search commands, boards and views"]
        XCTAssertTrue(search.waitForExistence(timeout: 5))
        app.typeKey(.escape, modifierFlags: [])
        XCTAssertFalse(search.exists)
        app.typeText("X")
        XCTAssertTrue((editor.value as? String ?? "").hasSuffix("# Draft lineX"), editor.value as? String ?? "")
        XCTAssertTrue(try String(contentsOf: note, encoding: .utf8).contains("Original body."))
        app.buttons["Close"].firstMatch.click()
        let discard = app.buttons["Discard draft"]
        XCTAssertTrue(discard.waitForExistence(timeout: 5)); discard.click()
    }

    func testCommandShiftKNoLongerOpensPalette() {
        XCTAssertTrue(app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "UI Fixture")).firstMatch.waitForExistence(timeout: 10))
        app.typeKey("k", modifierFlags: [.command, .shift])
        XCTAssertFalse(app.textFields["Search commands, boards and views"].waitForExistence(timeout: 1))
    }

    func testCommandKDoesNotOpenPalette() {
        let fixture = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "UI Fixture")).firstMatch
        XCTAssertTrue(fixture.waitForExistence(timeout: 10))
        let search = app.textFields["Search commands, boards and views"]
        app.typeKey("k", modifierFlags: [.command])
        XCTAssertFalse(search.waitForExistence(timeout: 1))
        fixture.click()
        app.buttons["Open as Kanban board"].click()
        app.typeKey("k", modifierFlags: [.command])
        XCTAssertFalse(search.waitForExistence(timeout: 1))
    }

    func testMoveCardRightMenuAndArrow() throws {
        let fixture = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "UI Fixture")).firstMatch
        XCTAssertTrue(fixture.waitForExistence(timeout: 10)); fixture.click()
        app.buttons["Open as Kanban board"].click()
        XCTAssertTrue(app.buttons["Next column"].waitForExistence(timeout: 5))
        // Card 1-1 starts selected. The Card menu exposes the same Command-L action.
        app.menuBars.menuBarItems["Card"].click()
        app.menuItems["Move selected right"].click()
        let byMenu = expectation(for: NSPredicate { _, _ in
            guard let text = try? String(contentsOf: self.note, encoding: .utf8),
                  let column = text.range(of: "## Column 2"), let card = text.range(of: "- [ ] Card 1-1\n") else { return false }
            return card.lowerBound > column.lowerBound
        }, evaluatedWith: nil)
        wait(for: [byMenu], timeout: 8)
        // The moved card is selected. Command-Right should now move it to Column 3.
        app.typeKey(XCUIKeyboardKey.rightArrow, modifierFlags: [.command])
        let byArrow = expectation(for: NSPredicate { _, _ in
            guard let text = try? String(contentsOf: self.note, encoding: .utf8),
                  let column = text.range(of: "## Column 3"), let card = text.range(of: "- [ ] Card 1-1\n") else { return false }
            return card.lowerBound > column.lowerBound
        }, evaluatedWith: nil)
        wait(for: [byArrow], timeout: 8)
    }

    func testMoveCardUpShortcutStillMovesSelectedCard() throws {
        let fixture = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "UI Fixture")).firstMatch
        XCTAssertTrue(fixture.waitForExistence(timeout: 10)); fixture.click()
        app.buttons["Open as Kanban board"].click()
        app.typeKey(XCUIKeyboardKey.downArrow, modifierFlags: [])
        app.typeKey("k", modifierFlags: [.command])
        XCTAssertFalse(app.textFields["Search commands, boards and views"].waitForExistence(timeout: 1))
        let moved = expectation(for: NSPredicate { _, _ in
            guard let text = try? String(contentsOf: self.note, encoding: .utf8) else { return false }
            guard let second = text.range(of: "- [ ] Card 1-2\n"), let first = text.range(of: "- [ ] Card 1-1\n") else { return false }
            return second.lowerBound < first.lowerBound
        }, evaluatedWith: nil)
        wait(for: [moved], timeout: 8)
    }

    func testRecentBoardRemovalKeepsSourceFile() throws {
        let bytes = try Data(contentsOf: note)
        let fixture = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "Board Fixture")).firstMatch
        XCTAssertTrue(fixture.waitForExistence(timeout: 10)); fixture.click()
        app.buttons["Open as Kanban board"].click()
        let recent = app.buttons.matching(identifier: "recentBoard").firstMatch
        XCTAssertTrue(recent.waitForExistence(timeout: 10), app.debugDescription)
        recent.rightClick()
        let remove = app.menuItems["Remove from Recents"].firstMatch
        if remove.waitForExistence(timeout: 3) { remove.click() } else { app.buttons["Remove from Recents"].firstMatch.click() }
        XCTAssertFalse(recent.waitForExistence(timeout: 2))
        XCTAssertTrue(FileManager.default.fileExists(atPath: note.path))
        XCTAssertEqual(try Data(contentsOf: note), bytes)
    }

    func testStandaloneViewRenameAndRemoval() throws {
        let bytes = try Data(contentsOf: note)
        let fixture = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "Board Fixture")).firstMatch
        XCTAssertTrue(fixture.waitForExistence(timeout: 10)); fixture.click()
        app.buttons["Open as Kanban board"].click()

        app.typeKey("p", modifierFlags: [.command, .shift])
        let search = app.textFields["Search commands, boards and views"]
        XCTAssertTrue(search.waitForExistence(timeout: 5)); search.typeText("Focus Filter")
        app.typeKey(.return, modifierFlags: [])
        app.typeText("Alpha")
        app.typeKey("p", modifierFlags: [.command, .shift])
        XCTAssertTrue(search.waitForExistence(timeout: 5)); search.typeText("Save Current Filter as a View")
        app.typeKey(.return, modifierFlags: [])
        let nameField = app.dialogs.textFields.firstMatch
        XCTAssertTrue(nameField.waitForExistence(timeout: 5))
        nameField.typeText("Alpha only")
        app.dialogs.buttons["Save"].click()

        let recent = app.buttons.matching(identifier: "recentBoard").firstMatch
        if recent.waitForExistence(timeout: 3) {
            recent.rightClick()
            let removeRecent = app.menuItems["Remove from Recents"].firstMatch
            if removeRecent.waitForExistence(timeout: 3) { removeRecent.click() } else { app.buttons["Remove from Recents"].firstMatch.click() }
        }

        let saved = app.buttons.matching(identifier: "standaloneView").firstMatch
        XCTAssertTrue(saved.waitForExistence(timeout: 10), app.debugDescription)
        saved.rightClick()
        let rename = app.menuItems["Rename…"].firstMatch
        if rename.waitForExistence(timeout: 3) { rename.click() } else { app.buttons["Rename…"].firstMatch.click() }
        let renameField = app.dialogs.textFields.firstMatch
        XCTAssertTrue(renameField.waitForExistence(timeout: 5))
        renameField.typeKey("a", modifierFlags: .command)
        renameField.typeText("Alpha renamed")
        let renameButton = app.dialogs.buttons["Save"]
        if renameButton.waitForExistence(timeout: 2) { renameButton.click() } else { app.buttons["Save"].firstMatch.click() }
        XCTAssertTrue(saved.waitForExistence(timeout: 5))
        saved.rightClick()
        let remove = app.menuItems["Remove view"].firstMatch
        if remove.waitForExistence(timeout: 3) { remove.click() } else { app.buttons["Remove view"].firstMatch.click() }
        XCTAssertFalse(saved.waitForExistence(timeout: 2))
        XCTAssertEqual(try Data(contentsOf: note), bytes)
    }

    func testRecentBoardLocateRecovery() throws {
        let actual = root.appendingPathComponent("Actual Board.md")
        let bytes = try Data(contentsOf: actual)
        let recent = app.buttons.matching(identifier: "recentBoard").firstMatch
        XCTAssertTrue(recent.waitForExistence(timeout: 10), app.debugDescription)
        recent.rightClick()
        let locate = app.menuItems["Locate…"].firstMatch
        if locate.waitForExistence(timeout: 3) { locate.click() } else { app.buttons["Locate…"].firstMatch.click() }
        let panel = app.dialogs.firstMatch
        XCTAssertTrue(panel.waitForExistence(timeout: 5))
        app.typeKey("g", modifierFlags: [.command, .shift])
        app.typeText(actual.path)
        app.typeKey(.return, modifierFlags: [])
        app.typeKey(.return, modifierFlags: [])
        let recovered = app.buttons.matching(identifier: "recentBoard").firstMatch
        XCTAssertTrue(recovered.waitForExistence(timeout: 5))
        recovered.click()
        XCTAssertTrue(app.staticTexts["Actual Board"].firstMatch.waitForExistence(timeout: 5))
        XCTAssertEqual(try Data(contentsOf: actual), bytes)
    }

    func testPaletteNavigationHonorsDirtyDraftGuard() throws {
        openFixture()
        let editor = app.textViews.firstMatch
        XCTAssertTrue(editor.waitForExistence(timeout: 5))
        editor.click(); editor.typeKey("a", modifierFlags: .command); editor.typeText("# Unsaved palette draft\n")
        app.typeKey("p", modifierFlags: [.command, .shift])
        let search = app.textFields["Search commands, boards and views"]
        XCTAssertTrue(search.waitForExistence(timeout: 5)); search.typeText("Backlog")
        app.typeKey(.return, modifierFlags: [])
        let keep = app.buttons["Keep editing"]
        XCTAssertTrue(keep.waitForExistence(timeout: 5)); keep.click()
        XCTAssertTrue((editor.value as? String ?? "").contains("Unsaved palette draft"))
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8).contains("Original body."), true)
        app.buttons["Close"].firstMatch.click()
        let discard = app.buttons["Discard draft"]
        XCTAssertTrue(discard.waitForExistence(timeout: 5)); discard.click()
    }

    func testAddColumnOnEmptyBoardWritesOneHeading() throws {
        let fixture = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "UI Fixture")).firstMatch
        XCTAssertTrue(fixture.waitForExistence(timeout: 10)); fixture.click()
        app.buttons["Open as Kanban board"].click()
        let add = app.buttons["Add Column…"].firstMatch
        XCTAssertTrue(add.waitForExistence(timeout: 5)); add.click()
        let field = app.textFields["Column name"]
        XCTAssertTrue(field.waitForExistence(timeout: 5)); field.typeText("Backlog")
        app.buttons["Add Column"].click()
        let written = expectation(for: NSPredicate { _, _ in
            (try? String(contentsOf: self.note, encoding: .utf8))?.contains("## Backlog\n") == true
        }, evaluatedWith: nil)
        wait(for: [written], timeout: 8)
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
        let editor = app.textFields["Card text"]
        XCTAssertTrue(editor.waitForExistence(timeout: 5))
        XCTAssertEqual(editor.value as? String, "Card 2-2")
        app.buttons["Cancel"].click()
        let next = app.buttons["Next column"]
        XCTAssertTrue(next.waitForExistence(timeout: 5))
        for _ in 0..<5 { next.click() }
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

    private func workspaceAutomationRuns() -> [[String: Any]] {
        guard let data = try? Data(contentsOf: root.appendingPathComponent("workspace.json")),
              let object = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else { return [] }
        return object["automationRuns"] as? [[String: Any]] ?? []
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
        XCTAssertTrue(app.buttons["Start and track"].exists)
        XCTAssertTrue(app.buttons["Prepare draft"].exists)
        app.typeKey("d", modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Space › T3 Code › Prepare draft"].waitForExistence(timeout: 5))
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

    func testLeaderStartsAndTracksT3Card() throws {
        let card = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "UI Fixture")).firstMatch
        XCTAssertTrue(card.waitForExistence(timeout: 10))
        let original = try String(contentsOf: note, encoding: .utf8)
        app.activate()
        card.click()
        XCTAssertTrue(app.buttons["Edit Markdown"].waitForExistence(timeout: 5), app.debugDescription)
        app.typeKey(.escape, modifierFlags: [])
        XCTAssertTrue(card.waitForExistence(timeout: 5))
        app.typeKey(.space, modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Commands"].waitForExistence(timeout: 5), app.debugDescription)
        app.typeKey("a", modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Space › Apps"].waitForExistence(timeout: 5))
        app.typeKey("t", modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Space › T3 Code"].waitForExistence(timeout: 5))
        app.typeKey("s", modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Space › T3 Code › Start and track"].waitForExistence(timeout: 5))
        app.typeKey("t", modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Space › T3 Code › Start and track › Project"].waitForExistence(timeout: 5))
        app.typeKey("1", modifierFlags: [])
        let tracked = expectation(for: NSPredicate { _, _ in
            self.workspaceAutomationRuns().contains {
                ($0["threadID"] as? String) == "thread-ui-1" && ($0["manual"] as? Bool) == true
            }
        }, evaluatedWith: nil)
        wait(for: [tracked], timeout: 10)
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "T3 in progress")).firstMatch.waitForExistence(timeout: 5))
        XCTAssertEqual(try String(contentsOf: note, encoding: .utf8), original)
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

/// Native path for the reported failure: activating a normal note from a
/// Kanban board reference must open the note card, while the explicit board
/// command keeps its separate board projection.
final class CrowLinkedNoteOpenUITests: XCTestCase {
    private var root: URL!
    private var vault: URL!
    private var note: URL!
    private var board: URL!
    private var app: XCUIApplication!

    override func setUpWithError() throws {
        continueAfterFailure = false
        root = FileManager.default.temporaryDirectory.appendingPathComponent("CrowLinkedNoteUITest-\(UUID().uuidString)")
        vault = root.appendingPathComponent("Vault")
        let kanban = vault.appendingPathComponent("kanban")
        try FileManager.default.createDirectory(at: vault.appendingPathComponent(".obsidian"), withIntermediateDirectories: true)
        try FileManager.default.createDirectory(at: kanban, withIntermediateDirectories: true)
        note = vault.appendingPathComponent("Credit Card Categorisation.md")
        board = kanban.appendingPathComponent("Board Fixture.md")
        try Data("# Spending Analysis\n\nStatus: discovery.\n\n## Purpose\n\nA normal note with headings.\n\n## Open questions\n\n- One question.\n".utf8).write(to: note)
        try Data("---\nkanban-plugin: board\n---\n\n## Doing\n- [ ] [[Credit Card Categorisation]]\n".utf8).write(to: board)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        app = XCUIApplication()
        app.launchEnvironment["CROW_WORKSPACE_PATH"] = root.appendingPathComponent("workspace.json").path
        app.launch()
        // The app creates the membership bookmark; the sandboxed test runner
        // cannot create a resolvable security-scoped bookmark itself.
        app.typeKey("o", modifierFlags: .command)
        let panel = app.dialogs.firstMatch
        XCTAssertTrue(panel.waitForExistence(timeout: 5))
        app.typeKey("g", modifierFlags: [.command, .shift])
        app.typeText(board.path)
        app.typeKey(.return, modifierFlags: [])
        app.typeKey(.return, modifierFlags: [])
        app.activate()
    }

    override func tearDownWithError() throws {
        app?.terminate()
        if let root { try? FileManager.default.removeItem(at: root) }
    }

    func testBoardReferenceOpensNormalNoteAndExplicitBoardStillWorks() throws {
        let original = try Data(contentsOf: note)
        let boardCard = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "Board Fixture")).firstMatch
        XCTAssertTrue(boardCard.waitForExistence(timeout: 10), app.debugDescription)
        boardCard.click()
        app.activate()
        app.typeKey(.escape, modifierFlags: [])
        app.typeKey(.space, modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Commands"].waitForExistence(timeout: 5), app.debugDescription)
        app.typeKey("k", modifierFlags: [])
        XCTAssertTrue(app.buttons["Read / edit Markdown"].waitForExistence(timeout: 10), "The explicit board view must open first.\n\(app.debugDescription)")

        let link = app.buttons["Credit Card Categorisation"]
        XCTAssertTrue(link.waitForExistence(timeout: 15), app.debugDescription)
        link.click()

        XCTAssertTrue(app.buttons["Close"].waitForExistence(timeout: 10), "A normal note must open as a focused card.\n\(app.debugDescription)")
        XCTAssertFalse(app.buttons["Read / edit Markdown"].exists, "Clicking a note reference must not open board mode.")
        XCTAssertTrue(app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "Spending Analysis")).firstMatch.waitForExistence(timeout: 5))
        XCTAssertEqual(try Data(contentsOf: note), original)

        app.buttons["Close"].click()
        XCTAssertTrue(link.waitForExistence(timeout: 10))
        app.typeKey(.escape, modifierFlags: [])
        app.typeKey(.space, modifierFlags: [])
        XCTAssertTrue(app.staticTexts["Commands"].waitForExistence(timeout: 5), app.debugDescription)
        app.typeKey("k", modifierFlags: [])
        XCTAssertTrue(app.buttons["Read / edit Markdown"].waitForExistence(timeout: 10), "Explicit board opening must remain available.\n\(app.debugDescription)")
        XCTAssertTrue(app.staticTexts["Purpose"].exists)
        XCTAssertEqual(try Data(contentsOf: note), original)
    }
}
