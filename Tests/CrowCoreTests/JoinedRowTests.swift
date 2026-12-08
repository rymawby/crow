import XCTest
@testable import CrowCore

final class JoinedRowTests: XCTestCase {
    func testEmptyStackHidesTheRow() {
        let row = JoinedRowPresentation(stack: JoinStack())
        XCTAssertTrue(row.isEmpty)
        XCTAssertTrue(row.entries.isEmpty)
        XCTAssertEqual(row.hiddenCount, 0)
        XCTAssertEqual(row.accessibleSummary, "Joined: none")
    }

    func testRowListsPromptAndFileNamesInJoinOrderWithDistinctKinds() {
        var stack = JoinStack()
        stack.addPrompt(name: "Spec", text: "Spec")
        stack.addFile(name: "Ref", path: "/tmp/CrowFixture/reference.md")
        stack.addPrompt(name: "Review", text: "Review")

        let row = JoinedRowPresentation(stack: stack)
        XCTAssertFalse(row.isEmpty)
        XCTAssertEqual(row.entries.map(\.name), ["Spec", "Ref", "Review"])
        XCTAssertEqual(row.entries.map(\.kind), [.prompt, .file, .prompt])
        XCTAssertEqual(row.hiddenCount, 0)
        XCTAssertEqual(
            row.accessibleSummary,
            "Joined, in order: prompt “Spec”, file “Ref”, prompt “Review”"
        )
    }

    func testOverflowKeepsAFittingPrefixAndCountsTheRestWithAFullTooltip() {
        var stack = JoinStack()
        stack.addPrompt(name: "Write a very long specification prompt for credit card categorisation", text: "A")
        stack.addPrompt(name: "Second extremely long prompt that cannot fit on one card row", text: "B")
        stack.addPrompt(name: "Third prompt", text: "C")
        stack.addFile(name: "Reference notes", path: "/tmp/CrowFixture/reference.md")

        let row = JoinedRowPresentation(stack: stack)
        XCTAssertGreaterThan(row.hiddenCount, 0)
        XCTAssertLessThan(row.entries.count, 4)
        XCTAssertTrue(row.hasOverflow)
        XCTAssertEqual(row.overflowLabel, "+\(row.hiddenCount)")
        XCTAssertLessThanOrEqual(row.estimatedWidth, JoinedRowPresentation.defaultWidth + 0.001)
        XCTAssertTrue(row.accessibleSummary.contains("prompt “Write a very long specification prompt for credit card categorisation”"))
        XCTAssertTrue(row.accessibleSummary.contains("file “Reference notes”"))
        XCTAssertTrue(row.accessibleSummary.contains("Third prompt"))
    }

    func testShortNamesAndDuplicateJoinsStayVisibleInOrder() {
        var stack = JoinStack()
        stack.addPrompt(name: "A", text: "1")
        stack.addPrompt(name: "A", text: "2")
        stack.addFile(name: "B", path: "/tmp/CrowFixture/b.md")

        let row = JoinedRowPresentation(stack: stack)
        XCTAssertEqual(row.entries.map(\.name), ["A", "A", "B"])
        XCTAssertEqual(row.entries.map(\.kind), [.prompt, .prompt, .file])
        XCTAssertEqual(row.hiddenCount, 0)
        XCTAssertLessThanOrEqual(row.estimatedWidth, JoinedRowPresentation.defaultWidth + 0.001)
    }

    func testRowRefreshesAfterJoinRemoveClearConsumeAndRestore() throws {
        var workspace = Workspace()
        let board = UUID()
        let item = 7

        let first = workspace.addJoinPrompt(cardID: board, itemID: item, name: "First", text: "1")
        XCTAssertEqual(JoinedRowPresentation(stack: workspace.joins(cardID: board, itemID: item)).entries.map(\.name), ["First"])

        workspace.addJoinFile(cardID: board, itemID: item, name: "File", path: "/tmp/CrowFixture/file.md")
        XCTAssertEqual(JoinedRowPresentation(stack: workspace.joins(cardID: board, itemID: item)).entries.map(\.name), ["First", "File"])

        workspace.removeJoin(cardID: board, itemID: item, id: first)
        XCTAssertEqual(JoinedRowPresentation(stack: workspace.joins(cardID: board, itemID: item)).entries.map(\.name), ["File"])

        workspace.recordT3Restore(cardID: board, itemID: item, items: [
            .prompt(JoinedPrompt(name: "Restored", text: "R")),
        ])
        XCTAssertTrue(workspace.restoreT3Joins(cardID: board, itemID: item))
        XCTAssertEqual(JoinedRowPresentation(stack: workspace.joins(cardID: board, itemID: item)).entries.map(\.name), ["Restored", "File"])

        workspace.addJoinPrompt(cardID: board, itemID: item, name: "Later", text: "L")
        let ids = workspace.joins(cardID: board, itemID: item).items.map(\.id)
        _ = workspace.consumeJoins(cardID: board, itemID: item, ids: ids)
        XCTAssertTrue(JoinedRowPresentation(stack: workspace.joins(cardID: board, itemID: item)).isEmpty)

        workspace.addJoinPrompt(cardID: board, itemID: item, name: "After clear", text: "A")
        workspace.clearJoins(cardID: board, itemID: item)
        XCTAssertTrue(JoinedRowPresentation(stack: workspace.joins(cardID: board, itemID: item)).isEmpty)
    }

    func testRowOrderSurvivesRelaunchAndRestoreStaysAheadOfNewerJoins() throws {
        var workspace = Workspace()
        let board = UUID()
        let item = 3
        workspace.addJoinPrompt(cardID: board, itemID: item, name: "Newer", text: "N")
        workspace.recordT3Restore(cardID: board, itemID: item, items: [
            .prompt(JoinedPrompt(name: "Older A", text: "A")),
            .file(JoinedFile(name: "Older B", path: "/tmp/CrowFixture/b.md")),
        ])
        XCTAssertTrue(workspace.restoreT3Joins(cardID: board, itemID: item))

        let data = try JSONEncoder().encode(workspace)
        let decoded = try JSONDecoder().decode(Workspace.self, from: data)
        let row = JoinedRowPresentation(stack: decoded.joins(cardID: board, itemID: item))
        XCTAssertEqual(row.entries.map(\.name), ["Older A", "Older B", "Newer"])
    }

    func testTaskRowsStayIndependentFromTheBoardDocumentAndSiblingTasks() {
        var workspace = Workspace()
        let board = UUID()
        workspace.addJoinPrompt(cardID: board, name: "Document", text: "D")
        workspace.addJoinPrompt(cardID: board, itemID: 1, name: "Task 1", text: "1")
        workspace.addJoinPrompt(cardID: board, itemID: 2, name: "Task 2", text: "2")

        XCTAssertEqual(JoinedRowPresentation(stack: workspace.joins(cardID: board)).entries.map(\.name), ["Document"])
        XCTAssertEqual(JoinedRowPresentation(stack: workspace.joins(cardID: board, itemID: 1)).entries.map(\.name), ["Task 1"])
        XCTAssertEqual(JoinedRowPresentation(stack: workspace.joins(cardID: board, itemID: 2)).entries.map(\.name), ["Task 2"])
    }
}
