import Foundation
import CoreGraphics

/// Geometry and keyboard policy for the in-Crow agent panel. Keeping the
/// measurements in CrowCore makes the window-size contract testable without a
/// native window.
public struct AgentPanelLayout: Equatable, Sendable {
    public static let coverage: CGFloat = 0.95
    public static let internalPadding: CGFloat = 16
    public static let paneSpacing: CGFloat = 12
    public static let editorMinimumWidth: CGFloat = 260
    public static let terminalMinimumWidth: CGFloat = 300
    public static let paneMinimumHeight: CGFloat = 220
    public static let headerReserve: CGFloat = 120

    public let available: CGSize

    public init(available: CGSize) {
        self.available = available
    }

    /// The panel's outer bounds, measured before its internal padding.
    public var panelSize: CGSize {
        CGSize(
            width: max(0, available.width) * Self.coverage,
            height: max(0, available.height) * Self.coverage
        )
    }

    public var contentWidth: CGFloat {
        max(0, panelSize.width - Self.internalPadding * 2)
    }

    public var paneWidth: CGFloat {
        max(0, (contentWidth - Self.paneSpacing) / 2)
    }

    public var editorWidth: CGFloat { paneWidth }
    public var terminalWidth: CGFloat { paneWidth }

    public var panesFitSideBySide: Bool {
        contentWidth >= Self.editorMinimumWidth + Self.terminalMinimumWidth + Self.paneSpacing
    }

    /// Height available to the editor and terminal after the panel's padding
    /// and the header/joined row reserve.
    public var paneHeight: CGFloat {
        max(0, panelSize.height - Self.internalPadding * 2 - Self.headerReserve)
    }
}

public enum AgentPanelResponder: Equatable, Sendable {
    case background
    case nonEditingControl
    case textInput
    case terminal
    case menuTracking
}

public enum AgentPanelEscapeAction: Equatable, Sendable {
    case dismiss
    case passThrough
}

public enum AgentPanelEscape {
    /// Escape dismisses the panel only from its background or a non-editing
    /// control. Text inputs, the terminal and a nested menu keep the event.
    public static func action(for responder: AgentPanelResponder) -> AgentPanelEscapeAction {
        switch responder {
        case .background, .nonEditingControl:
            return .dismiss
        case .textInput, .terminal, .menuTracking:
            return .passThrough
        }
    }
}
