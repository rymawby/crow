import Foundation

/// Stable command identities used by both rendering and dispatch.
public enum PaletteCommand: String, CaseIterable, Sendable {
    case createBoard
    case openExistingBoard
    case addMarkdownFiles
    case focusFilter
    case clearFilter
    case saveFilterView
    case addColumn
    case jumpToColumn
    case goBack

    public var title: String {
        switch self {
        case .createBoard: return "Create New Board…"
        case .openExistingBoard: return "Open Existing Board"
        case .addMarkdownFiles: return "Add Markdown Files…"
        case .focusFilter: return "Focus Filter"
        case .clearFilter: return "Clear Filter Text"
        case .saveFilterView: return "Save Current Filter as a View…"
        case .addColumn: return "Add Column…"
        case .jumpToColumn: return "Jump to Column"
        case .goBack: return "Go Back to Previous Board"
        }
    }

    /// The approved empty-query command list and its order. Open Existing Board
    /// and Jump to Column remain searchable but are not shown on open.
    public static let emptyQueryOrder: [PaletteCommand] = [
        .createBoard, .addMarkdownFiles, .focusFilter, .clearFilter, .saveFilterView, .addColumn, .goBack
    ]
}

public struct PaletteCommandContext: Sendable, Equatable {
    public var activeBoard: Bool
    public var filterText: String
    public var loading: Bool
    public var workspaceError: String?
    public var canGoBack: Bool
    public var columnCount: Int
    public var editing: Bool

    public init(activeBoard: Bool = false, filterText: String = "", loading: Bool = false, workspaceError: String? = nil, canGoBack: Bool = false, columnCount: Int = 0, editing: Bool = false) {
        self.activeBoard = activeBoard
        self.filterText = filterText
        self.loading = loading
        self.workspaceError = workspaceError
        self.canGoBack = canGoBack
        self.columnCount = columnCount
        self.editing = editing
    }
}

public enum PaletteCatalog {
    public static func availability(_ command: PaletteCommand, context: PaletteCommandContext) -> String? {
        switch command {
        case .createBoard:
            return nil
        case .openExistingBoard:
            return nil
        case .jumpToColumn:
            return context.columnCount == 0 ? "Open a board with columns to jump to one." : nil
        case .addMarkdownFiles:
            if context.workspaceError != nil { return "The workspace could not be loaded." }
            return context.loading ? "Finish loading the workspace first." : nil
        case .focusFilter:
            return nil
        case .clearFilter:
            return context.filterText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "Filter is already empty" : nil
        case .saveFilterView:
            return context.activeBoard && context.filterText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "The filter is empty." : nil
        case .addColumn:
            if context.editing { return "Finish or discard the Markdown draft before adding a column." }
            return context.activeBoard ? nil : "Open a standalone board to add a column."
        case .goBack:
            return context.canGoBack ? nil : "There is nowhere to go back to."
        }
    }

    public static func commands(_ context: PaletteCommandContext, emptyQueryOnly: Bool, startingOrder: Int = 0) -> [PaletteCandidate] {
        let commands = emptyQueryOnly ? PaletteCommand.emptyQueryOrder : PaletteCommand.allCases
        return commands.enumerated().map { offset, command in
            let reason = availability(command, context: context)
            return PaletteCandidate(
                id: "command:\(command.rawValue)",
                title: command.title,
                kind: .command,
                enabled: reason == nil,
                disabledReason: reason,
                sourceOrder: startingOrder + offset
            )
        }
    }
}
