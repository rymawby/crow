import XCTest
@testable import CrowCore

final class AgentPanelLayoutTests: XCTestCase {
    private let wide = CGSize(width: 1600, height: 1000)
    private let normal = CGSize(width: 1280, height: 800)
    private let small = CGSize(width: 800, height: 600)

    func testPanelUsesNinetyFivePercentOfTheAvailableContentArea() {
        let wideLayout = AgentPanelLayout(available: wide)
        XCTAssertEqual(wideLayout.panelSize.width, 1520, accuracy: 0.001)
        XCTAssertEqual(wideLayout.panelSize.height, 950, accuracy: 0.001)

        let normalLayout = AgentPanelLayout(available: normal)
        XCTAssertEqual(normalLayout.panelSize.width, 1216, accuracy: 0.001)
        XCTAssertEqual(normalLayout.panelSize.height, 760, accuracy: 0.001)

        let smallLayout = AgentPanelLayout(available: small)
        XCTAssertEqual(smallLayout.panelSize.width, 760, accuracy: 0.001)
        XCTAssertEqual(smallLayout.panelSize.height, 570, accuracy: 0.001)
    }

    func testPanelRecomputesOnLiveResizeAndHasNoFixedMaximumWidth() {
        let before = AgentPanelLayout(available: normal)
        let after = AgentPanelLayout(available: wide)
        XCTAssertGreaterThan(after.panelSize.width, before.panelSize.width)
        XCTAssertGreaterThan(after.panelSize.height, before.panelSize.height)
        XCTAssertGreaterThan(after.panelSize.width, 1180)
    }

    func testDraftTerminalCloseAndSaveFitAtBothSupportedWindowSizes() {
        for size in [normal, small] {
            let layout = AgentPanelLayout(available: size)
            XCTAssertTrue(layout.panesFitSideBySide, "panes should fit at \(size)")
            XCTAssertGreaterThanOrEqual(layout.editorWidth, AgentPanelLayout.editorMinimumWidth)
            XCTAssertGreaterThanOrEqual(layout.terminalWidth, AgentPanelLayout.terminalMinimumWidth)
            XCTAssertGreaterThanOrEqual(layout.paneHeight, AgentPanelLayout.paneMinimumHeight)
            XCTAssertGreaterThan(layout.panelSize.width, 0)
            XCTAssertGreaterThan(layout.panelSize.height, 0)
        }
    }

    func testTinyAvailabilitiesStillProducePositiveBoundedSizes() {
        let layout = AgentPanelLayout(available: CGSize(width: 200, height: 160))
        XCTAssertGreaterThan(layout.panelSize.width, 0)
        XCTAssertGreaterThan(layout.panelSize.height, 0)
        XCTAssertFalse(layout.panesFitSideBySide)
        XCTAssertGreaterThanOrEqual(layout.editorWidth, 0)
        XCTAssertGreaterThanOrEqual(layout.terminalWidth, 0)
    }

    func testEscapeDismissesFromBackgroundAndNonEditingControls() {
        XCTAssertEqual(AgentPanelEscape.action(for: .background), .dismiss)
        XCTAssertEqual(AgentPanelEscape.action(for: .nonEditingControl), .dismiss)
    }

    func testEscapeStaysWithTextInputsAndTheTerminal() {
        XCTAssertEqual(AgentPanelEscape.action(for: .textInput), .passThrough)
        XCTAssertEqual(AgentPanelEscape.action(for: .terminal), .passThrough)
    }

    func testNestedMenuEscapeIsHandledBeforeThePanel() {
        XCTAssertEqual(AgentPanelEscape.action(for: .menuTracking), .passThrough)
    }
}
