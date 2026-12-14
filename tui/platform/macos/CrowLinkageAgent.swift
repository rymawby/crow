import AppKit
import Carbon
import Foundation

// Crow's SwiftUI-free menu-bar and global-hotkey agent. It only forwards
// explicit user actions to the portable `crow` CLI; capture, Linkage storage
// and clipboard behavior stay in Go. Development builds must not register
// hotkeys or launch-at-login items automatically.
private let captureHotKeyID: UInt32 = 1
private let historyHotKeyID: UInt32 = 2

private struct AgentConfig: Decodable {
    let captureKeyCode: UInt32?
    let captureModifiers: UInt64?
    let historyKeyCode: UInt32?
    let historyModifiers: UInt64?
    let launchAtLogin: Bool?
}

private struct CaptureOutput: Decodable {
    struct Entry: Decodable {
        struct Reference: Decodable {
            let pluginID: String
        }
        let id: String
        let reference: Reference
    }
    let entry: Entry
}

private struct CLIResult {
    let status: Int32
    let output: String
}

final class LinkageAgent: NSObject, NSApplicationDelegate {
    private var statusItem: NSStatusItem?
    private var captureHotKey: EventHotKeyRef?
    private var historyHotKey: EventHotKeyRef?
    private var eventHandler: EventHandlerRef?
    private var pendingEntryID: String?
    private var pendingPluginID: String?
    private var config = AgentConfig(captureKeyCode: nil, captureModifiers: nil, historyKeyCode: nil, historyModifiers: nil, launchAtLogin: nil)

    func applicationDidFinishLaunching(_ notification: Notification) {
        config = Self.loadConfig()
        NSApp.setActivationPolicy(.accessory)
        installMenu()
        registerHotKeys()
    }

    func applicationWillTerminate(_ notification: Notification) {
        if let captureHotKey { UnregisterEventHotKey(captureHotKey) }
        if let historyHotKey { UnregisterEventHotKey(historyHotKey) }
        if let eventHandler { RemoveEventHandler(eventHandler) }
    }

    private func installMenu() {
        let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
        if let button = item.button {
            button.image = NSImage(systemSymbolName: "link", accessibilityDescription: "Crow Linkage")
            button.image?.isTemplate = true
            button.toolTip = "Crow Linkage"
        }
        let menu = NSMenu()
        menu.addItem(withTitle: "Capture Selection…", action: #selector(performAction), keyEquivalent: "")
        menu.addItem(withTitle: "Send Selection to Crow Inbox", action: #selector(sendToInbox), keyEquivalent: "")
        menu.addItem(NSMenuItem.separator())
        menu.addItem(withTitle: "Copy Linkage Link", action: #selector(copyLinkage), keyEquivalent: "")
        menu.addItem(withTitle: "Copy Markdown Link", action: #selector(copyMarkdown), keyEquivalent: "")
        menu.addItem(withTitle: "Copy Containing Folder Link", action: #selector(copyFolder), keyEquivalent: "")
        menu.addItem(withTitle: "Copy File", action: #selector(copyFile), keyEquivalent: "")
        menu.addItem(withTitle: "Loop to Copied Link", action: #selector(loopToCopied), keyEquivalent: "")
        menu.addItem(NSMenuItem.separator())
        menu.addItem(withTitle: "Show Linkage History in Crow", action: #selector(openHistory), keyEquivalent: "")
        let launch = NSMenuItem(title: "Launch at Login", action: nil, keyEquivalent: "")
        launch.isEnabled = false
        launch.state = (config.launchAtLogin ?? false) ? .on : .off
        menu.addItem(launch)
        menu.addItem(NSMenuItem.separator())
        menu.addItem(withTitle: "Quit Crow Linkage", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")
        for entry in menu.items where entry.action != nil && entry.action != #selector(NSApplication.terminate(_:)) {
            entry.target = self
        }
        item.menu = menu
        statusItem = item
    }

    private func registerHotKeys() {
        var eventType = EventTypeSpec(eventClass: OSType(kEventClassKeyboard), eventKind: UInt32(kEventHotKeyPressed))
        let userData = Unmanaged.passUnretained(self).toOpaque()
        InstallEventHandler(GetApplicationEventTarget(), { _, event, userData in
            guard let event, let userData else { return OSStatus(eventNotHandledErr) }
            var identifier = EventHotKeyID()
            let status = GetEventParameter(event, EventParamName(kEventParamDirectObject), EventParamType(typeEventHotKeyID), nil, MemoryLayout<EventHotKeyID>.size, nil, &identifier)
            guard status == noErr else { return status }
            let agent = Unmanaged<LinkageAgent>.fromOpaque(userData).takeUnretainedValue()
            DispatchQueue.main.async {
                if identifier.id == captureHotKeyID {
                    agent.performAction(nil)
                } else if identifier.id == historyHotKeyID {
                    agent.openHistory()
                }
            }
            return noErr
        }, 1, &eventType, userData, &eventHandler)

        let capture = EventHotKeyID(signature: OSType(0x43524F57), id: captureHotKeyID)
        let captureStatus = RegisterEventHotKey(config.captureKeyCode ?? 8, carbonModifiers(config.captureModifiers ?? 1_179_648), capture, GetApplicationEventTarget(), 0, &captureHotKey)
        let history = EventHotKeyID(signature: OSType(0x43524F57), id: historyHotKeyID)
        let historyStatus = RegisterEventHotKey(config.historyKeyCode ?? 37, carbonModifiers(config.historyModifiers ?? 1_179_648), history, GetApplicationEventTarget(), 0, &historyHotKey)
        if captureStatus != noErr || historyStatus != noErr {
            alert("A Linkage hotkey could not be registered. Quit the app that owns it (standalone Linkage or another macro app), then relaunch Crow Linkage.")
        }
    }

    private func carbonModifiers(_ raw: UInt64) -> UInt32 {
        var modifiers: UInt32 = 0
        if raw & (1 << 20) != 0 { modifiers |= UInt32(cmdKey) }
        if raw & (1 << 17) != 0 { modifiers |= UInt32(shiftKey) }
        if raw & (1 << 19) != 0 { modifiers |= UInt32(optionKey) }
        if raw & (1 << 18) != 0 { modifiers |= UInt32(controlKey) }
        return modifiers
    }

    @objc private func performAction(_ sender: Any?) {
        captureThenChoose()
    }

    private func captureThenChoose() {
        guard let result = runCLI(["link", "capture", "--json"]) else { return }
        guard result.status == 0 else {
            alert(result.output.isEmpty ? "Crow could not capture the frontmost app." : result.output)
            return
        }
        guard let data = result.output.data(using: .utf8),
              let capture = try? JSONDecoder().decode(CaptureOutput.self, from: data) else {
            alert(result.output.isEmpty ? "Crow returned no capture." : result.output)
            return
        }
        pendingEntryID = capture.entry.id
        pendingPluginID = capture.entry.reference.pluginID
        presentChooser()
    }

    private func presentChooser() {
        guard pendingEntryID != nil else { return }
        let menu = NSMenu()
        addChooserItem(menu, "Copy linkage link", action: "copyLinkage", key: "1")
        addChooserItem(menu, "Copy Markdown link", action: "copyMarkdown", key: "2")
        if pendingPluginID == "finder" {
            addChooserItem(menu, "Copy containing folder link", action: "copyFolder", key: "3")
            addChooserItem(menu, "Copy file", action: "copyFile", key: "4")
        }
        addChooserItem(menu, "Loop to copied link", action: "loop", key: "5")
        addChooserItem(menu, "Send to Crow Inbox", action: "sendToInbox", key: "")
        menu.addItem(NSMenuItem.separator())
        let cancel = NSMenuItem(title: "Cancel capture", action: #selector(cancelChooser), keyEquivalent: "")
        cancel.target = self
        menu.addItem(cancel)
        if let button = statusItem?.button, let window = button.window {
            let point = button.convert(NSPoint(x: 0, y: button.bounds.height), to: nil)
            menu.popUp(positioning: nil, at: window.convertPoint(toScreen: point), in: nil)
        } else {
            menu.popUp(positioning: nil, at: NSEvent.mouseLocation, in: nil)
        }
    }

    private func addChooserItem(_ menu: NSMenu, _ title: String, action: String, key: String) {
        let item = NSMenuItem(title: title, action: #selector(runChosenAction(_:)), keyEquivalent: key)
        item.target = self
        item.representedObject = action
        menu.addItem(item)
    }

    @objc private func runChosenAction(_ sender: NSMenuItem) {
        guard let id = pendingEntryID, let action = sender.representedObject as? String else { return }
        if let result = runCLI(["link", "copy", id, "--action", action]) {
            if result.status == 0 {
                NSSound(named: "Glass")?.play()
            } else {
                alert(result.output.isEmpty ? "Crow could not run the Linkage action." : result.output)
            }
        }
        pendingEntryID = nil
        pendingPluginID = nil
    }

    @objc private func cancelChooser() {
        pendingEntryID = nil
        pendingPluginID = nil
    }

    @objc private func sendToInbox() { forward("linkage://capture?action=sendToInbox") }
    @objc private func copyLinkage() { forward("linkage://capture?action=copyLinkage") }
    @objc private func copyMarkdown() { forward("linkage://capture?action=copyMarkdown") }
    @objc private func copyFolder() { forward("linkage://capture?action=copyFolder") }
    @objc private func copyFile() { forward("linkage://capture?action=copyFile") }
    @objc private func loopToCopied() { forward("linkage://capture?action=loop") }

    @objc private func openHistory() {
        openCrow(history: true)
    }

    private func forward(_ url: String) {
        guard let result = runCLI(["handle-url", url]) else { return }
        if result.status == 0 {
            NSSound(named: "Glass")?.play()
        } else {
            alert(result.output.isEmpty ? "Crow Linkage capture failed." : result.output)
        }
    }

    private func runCLI(_ arguments: [String]) -> CLIResult? {
        guard let cli = locateCLI() else {
            alert("Crow's Linkage agent could not find the portable crow binary. Set CROW_CLI or place crow beside the agent in Contents/MacOS.")
            return nil
        }
        let process = Process()
        process.executableURL = cli
        process.arguments = arguments
        var environment = ProcessInfo.processInfo.environment
        if let resolver = bundledResolver() {
            environment["CROW_BOOKMARK_RESOLVER"] = resolver.path
        }
        process.environment = environment
        let outputPipe = Pipe()
        let errorPipe = Pipe()
        process.standardOutput = outputPipe
        process.standardError = errorPipe
        do {
            try process.run()
            process.waitUntilExit()
            let outputData = outputPipe.fileHandleForReading.readDataToEndOfFile()
            let errorData = errorPipe.fileHandleForReading.readDataToEndOfFile()
            let output = String(data: outputData, encoding: .utf8) ?? ""
            let error = String(data: errorData, encoding: .utf8) ?? ""
            if process.terminationStatus != 0 {
                return CLIResult(status: process.terminationStatus, output: error.isEmpty ? output : error)
            }
            return CLIResult(status: process.terminationStatus, output: output)
        } catch {
            alert("Crow's Linkage agent could not run the CLI: \(error.localizedDescription)")
            return nil
        }
    }

    private func openCrow(history: Bool) {
        guard let cli = locateCLI() else {
            alert("Crow's Linkage agent could not find the portable crow binary.")
            return
        }
        var command = shellQuote(cli.path)
        if history {
            command = "CROW_START_SCREEN=linkage " + command
        }
        let script = "tell application \"Terminal\" to do script \"" + appleScriptEscaped(command) + "\"\ntell application \"Terminal\" to activate"
        let process = Process()
        process.executableURL = URL(fileURLWithPath: "/usr/bin/osascript")
        process.arguments = ["-e", script]
        do {
            try process.run()
            process.waitUntilExit()
            if process.terminationStatus != 0 {
                alert("Crow could not open Terminal. Run `copy …` from the CLI instead.")
            }
        } catch {
            alert("Crow could not open Terminal: \(error.localizedDescription)")
        }
    }

    private func locateCLI() -> URL? {
        var candidates: [String] = []
        if let configured = ProcessInfo.processInfo.environment["CROW_CLI"], !configured.isEmpty {
            candidates.append(configured)
        }
        if let executable = Bundle.main.executableURL {
            candidates.append(executable.deletingLastPathComponent().appendingPathComponent("crow").path)
        }
        let home = FileManager.default.homeDirectoryForCurrentUser.path
        candidates.append(contentsOf: [
            "\(home)/bin/crow",
            "/usr/local/bin/crow",
            "/opt/homebrew/bin/crow",
            "/usr/bin/crow",
        ])
        for path in candidates where FileManager.default.isExecutableFile(atPath: path) {
            return URL(fileURLWithPath: path)
        }
        return nil
    }

    private func bundledResolver() -> URL? {
        guard let executable = Bundle.main.executableURL else { return nil }
        let path = executable.deletingLastPathComponent().appendingPathComponent("CrowBookmarkResolver").path
        return FileManager.default.isExecutableFile(atPath: path) ? URL(fileURLWithPath: path) : nil
    }

    private func alert(_ message: String) {
        let alert = NSAlert()
        alert.alertStyle = .warning
        alert.messageText = "Crow Linkage"
        alert.informativeText = message
        alert.addButton(withTitle: "OK")
        NSApp.activate(ignoringOtherApps: true)
        alert.runModal()
    }

    private static func loadConfig() -> AgentConfig {
        let environment = ProcessInfo.processInfo.environment
        let home = FileManager.default.homeDirectoryForCurrentUser.path
        let defaultPath = "\(home)/Library/Application Support/Crow/LinkageAgent.json"
        let path = environment["CROW_LINKAGE_AGENT_CONFIG"] ?? defaultPath
        guard let data = FileManager.default.contents(atPath: path),
              let config = try? JSONDecoder().decode(AgentConfig.self, from: data) else {
            return AgentConfig(captureKeyCode: nil, captureModifiers: nil, historyKeyCode: nil, historyModifiers: nil, launchAtLogin: nil)
        }
        return config
    }
}

private func shellQuote(_ value: String) -> String {
    return "'" + value.replacingOccurrences(of: "'", with: "'\\''") + "'"
}

private func appleScriptEscaped(_ value: String) -> String {
    return value.replacingOccurrences(of: "\\", with: "\\\\").replacingOccurrences(of: "\"", with: "\\\"")
}

let application = NSApplication.shared
let delegate = LinkageAgent()
application.delegate = delegate
application.run()
