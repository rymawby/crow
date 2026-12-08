import SwiftUI
import CrowCore

struct AgentSessionPanel: View {
    @ObservedObject var runtime: AgentTerminalRuntime
    @ObservedObject var store: CrowStore
    @ObservedObject var manager: AgentSessionManager
    @FocusState private var editorFocused: Bool

    private var draft: Binding<String> {
        Binding(
            get: { store.agentDrafts[runtime.target]?.text ?? "" },
            set: { store.setAgentDraft(cardID: runtime.cardID, itemID: runtime.itemID, text: $0) }
        )
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            header
            joinedBar
            Divider().overlay(.white.opacity(0.15))
            HStack(alignment: .top, spacing: AgentPanelLayout.paneSpacing) {
                editorPane
                terminalPane
            }
            .frame(maxHeight: .infinity, alignment: .topLeading)
        }
        .padding(AgentPanelLayout.internalPadding)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(
            RoundedRectangle(cornerRadius: CrowTheme.Radius.focusedCard)
                .fill(CrowTheme.Palette.deepWater.opacity(0.98))
                .contentShape(RoundedRectangle(cornerRadius: CrowTheme.Radius.focusedCard))
                .onTapGesture { leaveInputFocus() }
        )
        .overlay(RoundedRectangle(cornerRadius: CrowTheme.Radius.focusedCard).strokeBorder(.white.opacity(0.28)))
        .clipShape(RoundedRectangle(cornerRadius: CrowTheme.Radius.focusedCard))
        .shadow(color: .black.opacity(0.4), radius: 30)
        .onAppear { editorFocused = true }
        .onChange(of: store.workspace.joins(cardID: runtime.cardID, itemID: runtime.itemID)) { stack in
            runtime.updateJoins(stack)
        }
    }

    /// Clicking the panel's background is the explicit way to leave an input
    /// so the next Escape can dismiss the panel.
    private func leaveInputFocus() {
        editorFocused = false
        if let view = BoardFocusView.latest {
            NSApp.keyWindow?.makeFirstResponder(view)
        } else {
            NSApp.keyWindow?.makeFirstResponder(nil)
        }
    }

    private var header: some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            VStack(alignment: .leading, spacing: 2) {
                Text(store.agentDisplayTitle(cardID: runtime.cardID, itemID: runtime.itemID)).font(.title3.bold()).lineLimit(1)
                Text("\(runtime.record.provider.title) · \(runtime.statusText)").font(.caption).foregroundColor(CrowTheme.Palette.secondary)
            }
            Spacer()
            providerMenu
            newSessionMenu
            historyMenu
            Button("Close") { manager.closePanel() }
        }
    }

    private var providerMenu: some View {
        Menu(runtime.record.provider.title) {
            ForEach(manager.capabilities, id: \.provider) { capability in
                Button(capability.isAvailable ? capability.provider.title : "\(capability.provider.title) — \(capability.unavailableReason ?? "Unavailable")") {
                    manager.switchProvider(capability.provider, runtime: runtime)
                }
                .disabled(!capability.isAvailable || runtime.runActive || runtime.submittedOnce)
            }
        }
    }

    private var newSessionMenu: some View {
        Menu("New session") {
            ForEach(manager.availableProviders, id: \.provider) { capability in
                Button(capability.provider.title) {
                    manager.newSession(cardID: runtime.cardID, itemID: runtime.itemID, provider: capability.provider)
                }
                .disabled(runtime.runActive)
            }
        }
    }

    private var historyMenu: some View {
        Menu("History") {
            ForEach(manager.sessionHistory(cardID: runtime.cardID, itemID: runtime.itemID)) { session in
                Button("\(session.provider.title) · \(session.updatedAt.formatted(date: .abbreviated, time: .shortened))\(session.id == runtime.recordID ? " · current" : "")") {
                    manager.resume(record: session)
                }
            }
        }
    }

    private var joinedBar: some View {
        let stack = store.workspace.joins(cardID: runtime.cardID, itemID: runtime.itemID)
        return HStack(spacing: 6) {
            Text("Joined").font(.caption.bold())
            if stack.items.isEmpty {
                Text("None").font(.caption).foregroundColor(CrowTheme.Palette.secondary)
            } else {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 4) {
                        ForEach(stack.items) { item in joinChip(item) }
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                Button("Clear") { store.workspace.clearJoins(cardID: runtime.cardID, itemID: runtime.itemID); store.persist() }.font(.caption)
            }
            if store.workspace.t3Restore(cardID: runtime.cardID, itemID: runtime.itemID) != nil {
                Button("Restore joined prompts") { store.t3RestoreJoinAlbum(cardID: runtime.cardID, itemID: runtime.itemID) }.font(.caption)
            }
            Spacer(minLength: 0)
            Button("Add reference…") { manager.addReference(to: runtime) }.font(.caption)
            ForEach(runtime.references) { reference in
                referenceChip(reference)
            }
        }
    }

    private func joinChip(_ item: JoinItem) -> some View {
        HStack(spacing: 3) {
            Text(item.displayName).font(.caption)
            if item.isReadOnlyReference { Text("read-only").font(.caption2).foregroundColor(CrowTheme.Palette.secondary) }
            Button {
                store.workspace.removeJoin(cardID: runtime.cardID, itemID: runtime.itemID, id: item.id)
                store.persist()
            } label: { Image(systemName: "xmark.circle.fill") }
            .buttonStyle(.plain)
            .font(.caption2)
        }
        .padding(.horizontal, 7)
        .padding(.vertical, 3)
        .background(.white.opacity(0.10), in: Capsule())
    }

    private func referenceChip(_ reference: JoinedFile) -> some View {
        HStack(spacing: 3) {
            Text("\(reference.name) · session").font(.caption)
            Button { manager.removeReference(reference.id, from: runtime) } label: { Image(systemName: "xmark.circle.fill") }
                .buttonStyle(.plain).font(.caption2)
        }
        .padding(.horizontal, 7).padding(.vertical, 3)
        .background(.white.opacity(0.10), in: Capsule())
    }

    private var editorPane: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Text("Crow Markdown draft").font(.headline)
                if store.agentDrafts[runtime.target]?.dirty == true { Text("• Unsaved").foregroundColor(CrowTheme.Palette.amber) }
                Spacer()
                if store.agentDrafts[runtime.target]?.undoText != nil {
                    Button("Undo AI edit") { store.undoAgentDraft(cardID: runtime.cardID, itemID: runtime.itemID); runtime.statusText = "Undone" }
                }
                Button("Save") { runtime.save() }.keyboardShortcut("s", modifiers: .command)
            }
            .font(.caption)
            TextEditor(text: draft)
                .font(.system(.body, design: .monospaced))
                .focused($editorFocused)
                .scrollContentBackground(.hidden)
                .padding(6)
                .background(Color.black.opacity(0.16), in: RoundedRectangle(cornerRadius: 8))
                .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(.white.opacity(0.14)))
                .frame(minWidth: 260, minHeight: 220)
            if let conflict = store.agentDrafts[runtime.target]?.conflict {
                HStack {
                    Text("The file changed on disk. Your draft is preserved.").font(.caption)
                    Button("Reload disk version") { store.reloadAgentDiskVersion(cardID: runtime.cardID, itemID: runtime.itemID) }.font(.caption)
                }.foregroundColor(CrowTheme.Palette.amber)
            }
            if let review = runtime.pendingReview { reviewPane(review) }
            if !runtime.conflicts.isEmpty { conflictPane }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func reviewPane(_ review: AgentReview) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack {
                Text("Review changes").font(.caption.bold())
                Spacer()
                Button("Apply") { runtime.applyReview() }
                Button("Reject") { runtime.rejectReview() }
            }.font(.caption)
            ScrollView {
                Text(review.result.text).font(.system(.caption, design: .monospaced)).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading)
            }.frame(maxHeight: 100)
        }
        .padding(7)
        .background(.white.opacity(0.08), in: RoundedRectangle(cornerRadius: 8))
    }

    private var conflictPane: some View {
        VStack(alignment: .leading, spacing: 3) {
            Text("Conflicts kept for review").font(.caption.bold()).foregroundColor(CrowTheme.Palette.amber)
            ForEach(Array(runtime.conflicts.enumerated()), id: \.offset) { _, conflict in
                Text("\(conflict.reason) Proposed: \(conflict.proposedText.prefix(180))")
                    .font(.caption2).foregroundColor(CrowTheme.Palette.secondary)
            }
        }
        .padding(7)
        .background(CrowTheme.Palette.amber.opacity(0.14), in: RoundedRectangle(cornerRadius: 8))
    }

    private var terminalPane: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Text(runtime.record.provider.title).font(.headline)
                Text(runtime.statusText).font(.caption).foregroundColor(CrowTheme.Palette.secondary)
                Spacer()
                Button(runtime.record.editMode == .review ? "Review changes · on" : "Review changes · off") {
                    manager.setEditMode(runtime.record.editMode == .review ? .direct : .review, runtime: runtime)
                }.font(.caption)
                if runtime.hasPendingJoinedPrompts {
                    Button("Insert joined prompts") { runtime.insertJoinedPrompts() }
                        .font(.caption)
                        .disabled(!runtime.canInsertJoinedPrompts)
                        .help(runtime.insertionNotice ?? "Insert the pending joins at the composer cursor.")
                }
            }
            if runtime.hasPendingJoinedPrompts, !runtime.canInsertJoinedPrompts, let notice = runtime.insertionNotice {
                Text(notice).font(.caption2).foregroundColor(CrowTheme.Palette.secondary)
            }
            AgentTerminalRepresentable(terminal: runtime.terminal)
                .frame(minWidth: 300, minHeight: 220)
                .background(Color.black)
                .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(.white.opacity(0.14)))
            Text("The prefill is editable and is not sent until you press Return.").font(.caption2).foregroundColor(CrowTheme.Palette.secondary)
            if let error = runtime.errorText, !runtime.needsRecovery {
                Text(error).font(.caption).foregroundColor(CrowTheme.Palette.amber)
            }
            if runtime.needsRecovery {
                HStack(spacing: 8) {
                    Text(runtime.recoveryMessage ?? "The provider needs attention.")
                        .font(.caption)
                        .foregroundColor(CrowTheme.Palette.amber)
                    Spacer()
                    Button("Retry") { _ = manager.retry(runtime) }.font(.caption)
                    Button("New session") {
                        _ = manager.newSession(cardID: runtime.cardID, itemID: runtime.itemID, provider: runtime.record.provider)
                    }.font(.caption)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}
