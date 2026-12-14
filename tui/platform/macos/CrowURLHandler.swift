import AppKit
import Carbon
import Foundation

// A SwiftUI-free LaunchServices bridge. It receives crow:// and linkage://
// events and forwards them to the portable CLI, which owns all capture and
// reference behavior. The shim never reads notes, workspace JSON or Linkage.
final class CrowURLHandler: NSObject, NSApplicationDelegate {
    private var forwarding = false
    private var seen = Set<String>()
    private var receivedURL = false
    private var idleExit: DispatchWorkItem?

    func applicationDidFinishLaunching(_ notification: Notification) {
        NSAppleEventManager.shared().setEventHandler(
            self,
            andSelector: #selector(handleURLEvent(_:withReply:)),
            forEventClass: AEEventClass(kInternetEventClass),
            andEventID: AEEventID(kAEGetURL)
        )
        // The installer suggests opening the app once so LaunchServices can
        // discover it. That launch has no URL, and an accessory app with no
        // windows must not stay running forever.
        scheduleIdleExit()
    }

    func application(_ application: NSApplication, open urls: [URL]) {
        receivedURL = true
        cancelIdleExit()
        for url in urls {
            forward(url)
        }
        finishSoon()
    }

    @objc private func handleURLEvent(_ event: NSAppleEventDescriptor, withReply reply: NSAppleEventDescriptor) {
        receivedURL = true
        cancelIdleExit()
        if let raw = event.paramDescriptor(forKeyword: keyDirectObject)?.stringValue,
           let url = URL(string: raw) {
            forward(url)
        }
        finishSoon()
    }

    private func forward(_ url: URL) {
        let key = url.absoluteString
        guard !seen.contains(key) else { return }
        seen.insert(key)
        guard !forwarding else { return }
        forwarding = true
        defer { forwarding = false }
        guard let cli = locateCLI() else {
            alert("Crow’s URL handler could not find the portable crow binary. Set CROW_CLI or place crow beside the handler in Contents/MacOS.")
            return
        }
        let process = Process()
        process.executableURL = cli
        process.arguments = ["handle-url", url.absoluteString]
        if let resolver = bundledResolver() {
            var environment = ProcessInfo.processInfo.environment
            environment["CROW_BOOKMARK_RESOLVER"] = resolver.path
            process.environment = environment
        }
        let errorPipe = Pipe()
        process.standardError = errorPipe
        do {
            try process.run()
            // Drain stderr while the child runs so it cannot block on a full
            // pipe. Only keep the portion displayed in the alert.
            var diagnostic = Data()
            while true {
                let chunk = errorPipe.fileHandleForReading.availableData
                if chunk.isEmpty { break }
                diagnostic.append(contentsOf: chunk.prefix(max(0, 4096 - diagnostic.count)))
            }
            process.waitUntilExit()
            guard process.terminationStatus == 0 else {
                let message = diagnostic.isEmpty ? "Crow capture failed." : String(decoding: diagnostic, as: UTF8.self)
                alert(message)
                return
            }
        } catch {
            alert("Crow’s URL handler could not run the CLI: \(error.localizedDescription)")
        }
    }

    private func bundledResolver() -> URL? {
        guard let executable = Bundle.main.executableURL else { return nil }
        let path = executable.deletingLastPathComponent().appendingPathComponent("CrowBookmarkResolver").path
        return FileManager.default.isExecutableFile(atPath: path) ? URL(fileURLWithPath: path) : nil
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
        for path in candidates {
            if FileManager.default.isExecutableFile(atPath: path) {
                return URL(fileURLWithPath: path)
            }
        }
        return nil
    }

    private func scheduleIdleExit() {
        guard !receivedURL, !forwarding else { return }
        cancelIdleExit()
        let work = DispatchWorkItem { NSApp.terminate(nil) }
        idleExit = work
        DispatchQueue.main.asyncAfter(deadline: .now() + 5, execute: work)
    }

    private func cancelIdleExit() {
        idleExit?.cancel()
        idleExit = nil
    }

    private func finishSoon() {
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.2) {
            NSApp.terminate(nil)
        }
    }

    private func alert(_ message: String) {
        let alert = NSAlert()
        alert.alertStyle = .warning
        alert.messageText = "Crow"
        alert.informativeText = message
        alert.addButton(withTitle: "OK")
        NSApp.activate(ignoringOtherApps: true)
        alert.runModal()
    }
}

let application = NSApplication.shared
let delegate = CrowURLHandler()
application.delegate = delegate
application.setActivationPolicy(.accessory)
application.run()
