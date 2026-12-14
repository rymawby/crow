import SwiftUI
import AppKit
import CrowCore

struct CaptureComposerView: View {
    @EnvironmentObject var store: CrowStore
    let pending: PendingCapture
    @State private var title = ""
    @State private var appeared = false

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("New Card · Inbox").font(.title2)
            if let origin = pending.request.origin {
                Text("Origin   \(origin)").font(.callout).foregroundColor(CrowTheme.Palette.secondary)
            }
            if let link = pending.request.rawLink {
                VStack(alignment: .leading, spacing: 4) {
                    Text("Link").font(.caption).foregroundColor(CrowTheme.Palette.secondary)
                    Text(link).font(.caption2).lineLimit(2).textSelection(.enabled)
                    if let problem = pending.request.link?.problem {
                        Text(problem).font(.caption).foregroundColor(CrowTheme.Palette.amber)
                    }
                }
            }
            if let body = pending.request.body, !body.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                VStack(alignment: .leading, spacing: 4) {
                    Text("Captured text").font(.caption).foregroundColor(CrowTheme.Palette.secondary)
                    Text(body).font(.caption2).lineLimit(4).textSelection(.enabled)
                }
            }
            if let source = pending.request.sourceURL {
                VStack(alignment: .leading, spacing: 4) {
                    Text("URL").font(.caption).foregroundColor(CrowTheme.Palette.secondary)
                    Text(source).font(.caption2).lineLimit(2).textSelection(.enabled)
                }
            }
            TextField("Title", text: $title)
                .textFieldStyle(.roundedBorder)
                .onSubmit { create() }
            if let message = pending.message {
                Text(message).font(.caption).foregroundColor(CrowTheme.Palette.amber)
            }
            if pending.requiresFolder || pending.request.newMarkdown {
                HStack {
                    Button("Choose capture folder…") { store.chooseCaptureFolderForPending() }
                    Text(store.captureFolderURL()?.path ?? "No capture folder configured")
                        .font(.caption).foregroundColor(CrowTheme.Palette.secondary).lineLimit(1)
                }
            }
            HStack {
                Button("Cancel") { store.cancelPendingCapture() }.keyboardShortcut(.cancelAction)
                Spacer()
                Button("Create Card") { create() }
                    .keyboardShortcut(.defaultAction)
                    .disabled(title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
        }
        .padding(24)
        .frame(width: 440)
        .onAppear {
            guard !appeared else { return }
            appeared = true
            title = pending.title
        }
    }

    private func create() {
        store.completeCapture(pending.request, title: title)
    }
}

struct InboxView: View {
    @EnvironmentObject var store: CrowStore
    var openBoard: Card?
    @State private var mode = 0

    private var items: [InboxItem] { mode == 0 ? store.workspace.activeInbox : store.workspace.filedInbox }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack {
                Text("Inbox").font(CrowTheme.TypeScale.viewTitle)
                Picker("", selection: $mode) {
                    Text("Active \(store.workspace.activeInbox.count)").tag(0)
                    Text("Filed \(store.workspace.filedInbox.count)").tag(1)
                }.pickerStyle(.segmented).frame(width: 240)
                Spacer()
                Button("Import Linkage history") { store.importLinkageHistory() }
                    .help("Read the standalone Linkage history without modifying it")
            }
            if !store.automationPendingChanges.isEmpty {
                HStack(alignment: .top) {
                    VStack(alignment: .leading, spacing: 2) {
                        ForEach(Array(store.automationPendingChanges.enumerated()), id: \.offset) { _, change in
                            Text(change.message).font(.caption)
                        }
                    }.foregroundColor(CrowTheme.Palette.amber)
                    Spacer()
                    Button("Acknowledge") { store.acknowledgeAutomationChanges() }
                        .disabled(!store.automationPendingChanges.allSatisfy(\.isValid))
                }
                .padding(10)
                .background(.black.opacity(0.18), in: RoundedRectangle(cornerRadius: 8))
            }
            if let notice = store.automationNotice {
                HStack {
                    Text(notice).font(.caption).foregroundColor(CrowTheme.Palette.seafoam)
                    Spacer()
                    Button("Dismiss") { store.automationNotice = nil }.buttonStyle(.plain)
                }
            }
            if items.isEmpty {
                Spacer()
                VStack(spacing: 8) {
                    Text(mode == 0 ? "No Inbox captures" : "Nothing filed yet").font(.title3)
                    Text(mode == 0 ? "Cards accepted through crow://add-card arrive here." : "Filed cards remain in this history even if they move or disappear.")
                        .foregroundColor(CrowTheme.Palette.secondary)
                }.frame(maxWidth: .infinity)
                Spacer()
            } else {
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 10) {
                        ForEach(items) { item in inboxRow(item) }
                    }
                }
            }
            HStack {
                Text("Origin and Linkage references are capture metadata. Filing never copies or merges other notes.")
                Spacer()
                if let notice = store.automationNotice { Text(notice).lineLimit(1) }
            }.font(.caption).foregroundColor(CrowTheme.Palette.secondary)
        }
        .padding(24)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }

    @ViewBuilder
    private func inboxRow(_ item: InboxItem) -> some View {
        let runs = store.workspace.automationRuns.filter { $0.cardKey == "inbox:\(item.id.uuidString)" && $0.state == .started }
        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .firstTextBaseline) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(item.title).font(.headline)
                    HStack(spacing: 8) {
                        if let origin = item.origin { Text(origin) }
                        Text(item.capturedAt.formatted(date: .abbreviated, time: .shortened))
                        if item.referenceAvailable {
                            Text(item.reference?.pluginID ?? "link").foregroundColor(CrowTheme.Palette.seafoam)
                        } else {
                            Text("Link unavailable").foregroundColor(CrowTheme.Palette.amber)
                        }
                    }.font(.caption).foregroundColor(CrowTheme.Palette.secondary)
                }
                Spacer()
                if item.isFiled {
                    Text(item.destinationLabel ?? "Filed")
                        .font(.caption)
                        .padding(.horizontal, 8).padding(.vertical, 4)
                        .background(.white.opacity(0.1), in: Capsule())
                } else {
                    Menu("File to…") {
                        ForEach(Workflow.allCases) { status in
                            Button(status.label) { store.fileInboxItem(item.id, to: status) }
                        }
                        if let openBoard, let snapshot = openBoard.snapshot {
                            Divider()
                            ForEach(KanbanBoard(markdown: snapshot.text).columns) { column in
                                Button("\(openBoard.projection?.title ?? "Board") · \(column.title)") {
                                    store.fileInboxItem(item.id, toBoard: openBoard, column: column)
                                }
                            }
                        }
                    }.frame(width: 110)
                }
            }
            if let link = item.rawLink {
                HStack(spacing: 8) {
                    Text(link).font(.caption2).lineLimit(1).textSelection(.enabled)
                    Button("Open") { store.openInboxLink(item) }
                        .disabled(!item.referenceAvailable)
                    if !item.referenceAvailable, let problem = item.referenceProblem {
                        Text(problem).font(.caption2).foregroundColor(CrowTheme.Palette.amber)
                    }
                }.foregroundColor(CrowTheme.Palette.secondary)
            }
            if let source = item.sourceURL, let sourceURL = item.sourceURLValue {
                HStack(spacing: 8) {
                    Text(sourceURL.host ?? source).font(.caption2).lineLimit(1).textSelection(.enabled)
                    Button("Open URL") { store.openInboxSourceURL(item) }
                }.foregroundColor(CrowTheme.Palette.secondary)
            }
            if let body = item.body, !body.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                Text(body)
                    .font(.callout)
                    .lineLimit(4)
                    .textSelection(.enabled)
                    .foregroundColor(CrowTheme.Palette.secondary)
            }
            if !item.attachments.isEmpty {
                VStack(alignment: .leading, spacing: 6) {
                    ForEach(item.attachments) { attachment in
                        HStack(spacing: 8) {
                            if attachment.isImage, attachment.byteCount < 10_000_000, let image = NSImage(contentsOfFile: attachment.path) {
                                Image(nsImage: image)
                                    .resizable()
                                    .scaledToFill()
                                    .frame(width: 42, height: 42)
                                    .clipShape(RoundedRectangle(cornerRadius: 6))
                            } else {
                                Image(systemName: attachment.isImage ? "photo" : "doc")
                                    .frame(width: 20)
                                    .foregroundColor(CrowTheme.Palette.seafoam)
                            }
                            VStack(alignment: .leading, spacing: 1) {
                                Text(attachment.name).font(.caption).lineLimit(1)
                                Text(ByteCountFormatter.string(fromByteCount: attachment.byteCount, countStyle: .file))
                                    .font(.caption2).foregroundColor(CrowTheme.Palette.secondary)
                            }
                            Spacer()
                            Button("Open") { store.openInboxAttachment(attachment) }
                                .controlSize(.small)
                            Button("Reveal") { store.revealInboxAttachment(attachment) }
                                .controlSize(.small)
                        }
                        .padding(6)
                        .background(.black.opacity(0.12), in: RoundedRectangle(cornerRadius: 8))
                    }
                }
            }
            if let note = item.notePath {
                Text(URL(fileURLWithPath: note).lastPathComponent).font(.caption2).foregroundColor(CrowTheme.Palette.secondary)
            }
            if !runs.isEmpty {
                HStack {
                    Text("In progress").font(.caption).foregroundColor(CrowTheme.Palette.amber)
                    ForEach(runs) { run in
                        Button("Mark \(run.ruleName) complete") { store.markAutomationRunComplete(run.id) }
                            .font(.caption)
                    }
                }
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(CrowTheme.Palette.slateGlass.opacity(0.7), in: RoundedRectangle(cornerRadius: 12))
    }
}

struct AutomationSettingsSection: View {
    @EnvironmentObject var store: CrowStore

    var body: some View {
        Section("Capture") {
            Text("Staging: \(store.captureStagingRoot.path)")
                .font(.caption2).foregroundColor(.secondary).textSelection(.enabled)
            Text("Attachments: \(store.captureAttachmentsRoot.path)")
                .font(.caption2).foregroundColor(.secondary).textSelection(.enabled)
            if ProcessInfo.processInfo.environment["CROW_DISABLE_CAPTURE_URL"] == "1" {
                Text("This instance ignores crow:// capture URLs (CROW_DISABLE_CAPTURE_URL=1).")
                    .font(.caption2).foregroundColor(.orange)
            }
        }
        Section("Column automations") {
            Text(store.workspace.automationRulesText == nil ? "No automation rules configured." : "Rules: \(store.currentAutomationRuleSet()?.rules.count ?? 0)")
                .font(.caption).foregroundColor(.secondary)
            Text(store.workspace.automationScriptFolderPath ?? "Choose a scripts folder to store rules.yaml and shell scripts.")
                .font(.caption2).foregroundColor(.secondary).lineLimit(1)
            HStack {
                Button("Choose scripts folder…") { store.chooseAutomationScriptFolder() }
                Button("Open rules file") { store.openAutomationRulesFile() }
                    .disabled(store.automationRulesURL == nil)
                Button("Refresh changes") { store.refreshAutomationChanges() }
                    .disabled(store.automationRulesURL == nil)
            }
            if !store.automationPendingChanges.isEmpty {
                ForEach(Array(store.automationPendingChanges.enumerated()), id: \.offset) { _, change in
                    HStack(alignment: .top) {
                        Text(change.message).font(.caption2).foregroundColor(change.isValid ? .orange : .red)
                        Spacer()
                    }
                }
                Button("Acknowledge changed configuration") { store.acknowledgeAutomationChanges() }
                    .disabled(!store.automationPendingChanges.allSatisfy(\.isValid))
            }
            if let rules = store.currentAutomationRuleSet(), !rules.rules.isEmpty {
                ForEach(rules.orderedRules()) { rule in
                    HStack {
                        Text(rule.name)
                        Spacer()
                        Text(rule.columnID).font(.caption2).foregroundColor(.secondary)
                        if rule.action.kind == .script, let script = rule.action.script {
                            Button("Edit script") { store.openAutomationScript(script) }
                        }
                    }
                }
            }
            Text("T3 submission uses the supported t3 thread start/show CLI. Project bindings resolve through the T3 project catalog (id, title, path or repository); provider and model bindings are optional. Crow tracks started threads and clears the movement guard when T3 reports a terminal status.")
                .font(.caption2).foregroundColor(.secondary)
            Text("T3 CLI: \(T3CLI.discoverExecutable()?.path ?? "not found")")
                .font(.caption2).foregroundColor(T3CLI.discoverExecutable() == nil ? .orange : .secondary)
                .textSelection(.enabled)
        }
        Section("Linkage") {
            Text("Imported entries: \(store.workspace.linkageEntries.count)")
                .font(.caption)
            if let hotkey = store.workspace.linkageActionHotkey { Text("Capture hotkey: \(hotkey.displayString)").font(.caption2) }
            if let hotkey = store.workspace.linkageHistoryHotkey { Text("History hotkey: \(hotkey.displayString)").font(.caption2) }
            HStack {
                Button("Import Linkage history…") { store.importLinkageHistory() }
                Button("Open Inbox") { store.switchView("Inbox") }
            }
            Text("The original Linkage store is read only. UUIDs and loops are preserved so existing linkage:// URLs keep resolving.")
                .font(.caption2).foregroundColor(.secondary)
        }
    }
}
