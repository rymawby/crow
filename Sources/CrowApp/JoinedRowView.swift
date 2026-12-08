import SwiftUI
import CrowCore

/// Compact joined-item summary shown on workspace and opened-board cards.
/// Prompts and files use different symbols as well as different accents, and
/// the complete ordered list stays available through the tooltip and
/// accessibility label.
struct JoinedRowView: View {
    let stack: JoinStack
    var availableWidth: CGFloat = JoinedRowPresentation.defaultWidth

    var body: some View {
        let row = JoinedRowPresentation(stack: stack, availableWidth: availableWidth)
        if !row.isEmpty {
            HStack(spacing: 4) {
                Text(JoinedRowPresentation.label)
                    .font(.caption2.bold())
                    .foregroundColor(CrowTheme.Palette.secondary)
                ForEach(row.entries) { entry in
                    chip(entry)
                }
                if let overflow = row.overflowLabel {
                    Text(overflow)
                        .font(.caption2.bold())
                        .foregroundColor(CrowTheme.Palette.secondary)
                        .padding(.horizontal, 5)
                        .padding(.vertical, 2)
                        .background(.white.opacity(0.12), in: Capsule())
                        .accessibilityLabel("\(row.hiddenCount) more joined items")
                }
                Spacer(minLength: 0)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .help(row.accessibleSummary)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(row.accessibleSummary)
        }
    }

    private func chip(_ entry: JoinedRowPresentation.Entry) -> some View {
        HStack(spacing: 2) {
            Image(systemName: entry.kind == .prompt ? "text.quote" : "doc.text")
                .font(.system(size: 9))
            Text(entry.name)
                .font(.caption2)
                .lineLimit(1)
        }
        .padding(.horizontal, 5)
        .padding(.vertical, 2)
        .background(.white.opacity(0.10), in: Capsule())
        .foregroundColor(entry.kind == .prompt ? CrowTheme.Palette.violet : CrowTheme.Palette.seafoam)
        .accessibilityHidden(true)
    }
}
