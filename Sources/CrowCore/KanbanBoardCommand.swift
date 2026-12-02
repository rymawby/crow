import Foundation

/// Availability for the leader command that opens the selected workspace card
/// as an Obsidian/Kanban board. Opening is read-only; source writes still go
/// through the coordinated Kanban editor.
public enum KanbanBoardCommand {
    public static func unavailableReason(markdown: String?, alreadyOpen: Bool) -> String? {
        if alreadyOpen { return "This card is already open as a board." }
        guard let markdown else { return "The card is unavailable." }
        return KanbanBoard(markdown: markdown).columns.isEmpty ? "This file has no Kanban columns." : nil
    }
}
