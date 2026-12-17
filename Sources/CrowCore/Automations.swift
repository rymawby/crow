import Foundation
import Yams
#if canImport(CryptoKit)
import CryptoKit
#endif

public enum AutomationEventKind: String, Codable, CaseIterable, Sendable {
    case added, edited, removed
}

public enum AutomationScope: String, Codable, Sendable {
    case inbox
    case workspace
    case board
}

public enum AutomationMatchOperator: String, Codable, Sendable {
    case present, equals, contains
}

public struct AutomationMatch: Codable, Equatable, Sendable {
    public var field: String
    public var op: AutomationMatchOperator
    public var value: String?
    public init(field: String, op: AutomationMatchOperator, value: String? = nil) {
        self.field = field; self.op = op; self.value = value
    }
}

public enum AutomationActionKind: String, Codable, Sendable {
    case script, t3
    case frontMatter = "frontmatter"
}

public enum AutomationCompletion: String, Codable, Sendable {
    case manual, t3Tracked
}

public struct AutomationAction: Codable, Equatable, Sendable {
    public var kind: AutomationActionKind
    public var script: String?
    public var interpreter: String?
    /// T3 project identifier or repository identity. The value can come from
    /// the card (`input` below) or from the rule (`fallback`).
    public var projectInput: String?
    public var projectFallback: String?
    public var modelInput: String?
    public var model: String?
    public var providerInput: String?
    public var provider: String?
    public var promptInput: String?
    public var promptTemplate: String?
    /// Front matter action configuration: scalar key and string value.
    public var property: String?
    public var value: String?
    public init(kind: AutomationActionKind, script: String? = nil, interpreter: String? = nil, projectInput: String? = nil, projectFallback: String? = nil, modelInput: String? = nil, model: String? = nil, providerInput: String? = nil, provider: String? = nil, promptInput: String? = nil, promptTemplate: String? = nil, property: String? = nil, value: String? = nil) {
        self.kind = kind; self.script = script; self.interpreter = interpreter
        self.projectInput = projectInput; self.projectFallback = projectFallback
        self.modelInput = modelInput; self.model = model
        self.providerInput = providerInput; self.provider = provider
        self.promptInput = promptInput; self.promptTemplate = promptTemplate
        self.property = property; self.value = value
    }
}

public struct AutomationRule: Codable, Identifiable, Equatable, Sendable {
    public var id: String
    public var name: String
    public var scope: AutomationScope
    /// Stable column identity. Workspace columns use `workflow:<raw value>`,
    /// Inbox uses `inbox`, and board columns use an explicit identity so a
    /// duplicate display name never selects the wrong target.
    public var columnID: String
    public var columnName: String?
    /// Duplicate-heading occurrence fingerprint for board-column selectors.
    public var columnOccurrence: Int?
    public var columnOccurrences: Int?
    public var event: AutomationEventKind
    public var enabled: Bool
    public var order: Int
    public var matches: [AutomationMatch]
    public var requiredInputs: [String]
    public var action: AutomationAction
    public var completion: AutomationCompletion
    public init(id: String, name: String, scope: AutomationScope = .workspace, columnID: String, columnName: String? = nil, columnOccurrence: Int? = nil, columnOccurrences: Int? = nil, event: AutomationEventKind, enabled: Bool = true, order: Int = 0, matches: [AutomationMatch] = [], requiredInputs: [String] = [], action: AutomationAction, completion: AutomationCompletion = .manual) {
        self.id = id; self.name = name; self.scope = scope
        self.columnID = columnID; self.columnName = columnName
        self.columnOccurrence = columnOccurrence; self.columnOccurrences = columnOccurrences
        self.event = event; self.enabled = enabled; self.order = order
        self.matches = matches; self.requiredInputs = requiredInputs
        self.action = action; self.completion = completion
    }
}

public struct AutomationRuleSet: Equatable, Sendable {
    public static let version = 1
    public var version: Int
    public var rules: [AutomationRule]
    public init(version: Int = AutomationRuleSet.version, rules: [AutomationRule]) {
        self.version = version; self.rules = rules
    }
    public func orderedRules() -> [AutomationRule] {
        rules.enumerated().sorted { lhs, rhs in
            lhs.element.order == rhs.element.order ? lhs.offset < rhs.offset : lhs.element.order < rhs.element.order
        }.map(\.element)
    }
}

public enum AutomationError: Error, LocalizedError, Equatable {
    case unsupportedVersion(Int)
    case invalidConfiguration(String)
    case missingRequiredInput(String)
    case unavailableModel(String)
    case t3Unsupported(String)

    public var errorDescription: String? {
        switch self {
        case .unsupportedVersion(let version): return "Automation rules use unsupported version \(version)."
        case .invalidConfiguration(let reason): return "Automation rules are invalid: \(reason)"
        case .missingRequiredInput(let field): return "The automation needs “\(field)” before it can run."
        case .unavailableModel(let model): return "The requested model “\(model)” is unavailable; use the T3 default."
        case .t3Unsupported(let reason): return reason
        }
    }
}

// MARK: - YAML

public enum AutomationConfiguration {
    public static func revision(_ text: String) -> String {
        #if canImport(CryptoKit)
        return SHA256.hash(data: Data(text.utf8)).map { String(format: "%02x", $0) }.joined()
        #else
        return text
        #endif
    }

    /// `Yams.load` force-unwraps every mapping key as a string, so a complex
    /// key would trap instead of reporting a configuration error.
    private static func containsNonScalarKey(_ node: Node) -> Bool {
        if let mapping = node.mapping {
            return mapping.contains { key, value in
                key.scalar == nil || containsNonScalarKey(value)
            }
        }
        if let sequence = node.sequence {
            return sequence.contains(where: containsNonScalarKey)
        }
        return false
    }

    public static func decode(_ text: String) throws -> AutomationRuleSet {
        if let root = try? Yams.compose(yaml: text), containsNonScalarKey(root) {
            throw AutomationError.invalidConfiguration("The root must use string keys.")
        }
        let raw: Any
        do { raw = try Yams.load(yaml: text) ?? [:] }
        catch { throw AutomationError.invalidConfiguration(error.localizedDescription) }
        guard let root = raw as? [String: Any] else {
            throw AutomationError.invalidConfiguration("The root must be a mapping with a version and rules.")
        }
        let version = (root["version"] as? Int) ?? Int("\(root["version"] ?? "")") ?? 0
        guard version == AutomationRuleSet.version else { throw AutomationError.unsupportedVersion(version) }
        guard let ruleValues = root["rules"] as? [Any] else {
            throw AutomationError.invalidConfiguration("rules must be a list.")
        }
        var rules: [AutomationRule] = []
        for (index, value) in ruleValues.enumerated() {
            guard let map = value as? [String: Any], let id = map["id"] as? String, !id.isEmpty,
                  let column = map["column"] as? String, !column.isEmpty else {
                throw AutomationError.invalidConfiguration("Rule \(index + 1) needs id and column.")
            }
            let eventRaw = (map["event"] as? String) ?? "added"
            guard let event = AutomationEventKind(rawValue: eventRaw.lowercased()) else {
                throw AutomationError.invalidConfiguration("Rule \(id) has an unknown event.")
            }
            let scope = AutomationScope(rawValue: ((map["scope"] as? String) ?? (column == "inbox" ? "inbox" : "workspace")).lowercased()) ?? .workspace
            let actionMap = (map["action"] as? [String: Any]) ?? [:]
            let actionRaw = ((actionMap["type"] as? String) ?? (actionMap["kind"] as? String) ?? "script").lowercased()
            let kind = AutomationActionKind(rawValue: actionRaw) ?? .script
            let matches = ((map["match"] as? [Any]) ?? []).compactMap { entry -> AutomationMatch? in
                guard let item = entry as? [String: Any], let field = item["field"] as? String,
                      let op = AutomationMatchOperator(rawValue: ((item["op"] as? String) ?? "present").lowercased()) else { return nil }
                return AutomationMatch(field: field, op: op, value: item["value"].map { "\($0)" })
            }
            var actionValue: String?
            if let rawValue = actionMap["value"] {
                switch rawValue {
                case let string as String: actionValue = string
                case let bool as Bool: actionValue = bool ? "true" : "false"
                case let number as NSNumber: actionValue = number.stringValue
                default: actionValue = nil
                }
            }
            let action = AutomationAction(
                kind: kind,
                script: actionMap["script"] as? String,
                interpreter: actionMap["interpreter"] as? String,
                projectInput: actionMap["projectInput"] as? String,
                projectFallback: actionMap["projectFallback"] as? String,
                modelInput: actionMap["modelInput"] as? String,
                model: actionMap["model"] as? String,
                providerInput: actionMap["providerInput"] as? String,
                provider: actionMap["provider"] as? String,
                promptInput: actionMap["promptInput"] as? String,
                promptTemplate: actionMap["promptTemplate"] as? String,
                property: actionMap["property"] as? String,
                value: actionValue
            )
            if kind == .script, action.script?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty != false {
                throw AutomationError.invalidConfiguration("Rule \(id) needs a script.")
            }
            if kind == .frontMatter {
                if action.property?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty != false {
                    throw AutomationError.invalidConfiguration("Rule \(id) needs a property.")
                }
                if action.value == nil {
                    throw AutomationError.invalidConfiguration("Rule \(id) needs a value.")
                }
            }
            let completionRaw = ((map["completion"] as? String) ?? (kind == .t3 ? "t3Tracked" : "manual")).lowercased()
            let completion: AutomationCompletion = completionRaw == "t3tracked" ? .t3Tracked : .manual
            rules.append(AutomationRule(
                id: id,
                name: (map["name"] as? String) ?? id,
                scope: scope,
                columnID: column,
                columnName: map["columnName"] as? String,
                columnOccurrence: map["columnOccurrence"] as? Int,
                columnOccurrences: map["columnOccurrences"] as? Int,
                event: event,
                enabled: (map["enabled"] as? Bool) ?? true,
                order: (map["order"] as? Int) ?? index,
                matches: matches,
                requiredInputs: (map["required"] as? [String]) ?? [],
                action: action,
                completion: completion
            ))
        }
        return AutomationRuleSet(rules: rules)
    }
}

// MARK: - Events and matching

public struct AutomationEvent: Equatable, Sendable {
    public var kind: AutomationEventKind
    public var cardKey: String
    public var columnID: String
    public var columnName: String
    public var title: String
    public var origin: String?
    public var tags: [String]
    public var linkPlugin: String?
    public var linkType: String?
    public var frontMatter: [String: String]
    /// Owning board file and complete task/details text for board card events.
    public var sourcePath: String?
    public var cardText: String?
    /// Destination board selector before a committed local move shifted its
    /// heading line, plus the destination column's duplicate-heading position.
    public var previousColumnID: String?
    public var columnOccurrence: Int
    public var columnOccurrences: Int
    public init(kind: AutomationEventKind, cardKey: String, columnID: String, columnName: String, title: String, origin: String? = nil, tags: [String] = [], linkPlugin: String? = nil, linkType: String? = nil, frontMatter: [String: String] = [:], sourcePath: String? = nil, cardText: String? = nil, previousColumnID: String? = nil, columnOccurrence: Int = 0, columnOccurrences: Int = 0) {
        self.kind = kind; self.cardKey = cardKey; self.columnID = columnID; self.columnName = columnName
        self.title = title; self.origin = origin; self.tags = tags
        self.linkPlugin = linkPlugin; self.linkType = linkType; self.frontMatter = frontMatter
        self.sourcePath = sourcePath; self.cardText = cardText
        self.previousColumnID = previousColumnID
        self.columnOccurrence = columnOccurrence; self.columnOccurrences = columnOccurrences
    }

    public func value(for field: String) -> String? {
        let key = field.lowercased()
        switch key {
        case "title", "card.title": return title
        case "origin", "card.origin": return origin
        case "tags", "card.tags": return tags.isEmpty ? nil : tags.joined(separator: ",")
        case "linkage.plugin", "link.plugin": return linkPlugin
        case "linkage.type", "link.type": return linkType
        case "column", "column.name": return columnName
        default:
            if key.hasPrefix("frontmatter.") { return frontMatter[String(field.dropFirst("frontmatter.".count))] }
            return frontMatter[field]
        }
    }

    public func matches(_ rule: AutomationRule) -> Bool {
        for match in rule.matches {
            let value = self.value(for: match.field)?.trimmingCharacters(in: .whitespacesAndNewlines)
            switch match.op {
            case .present:
                if value == nil || value?.isEmpty == true { return false }
            case .equals:
                guard let expected = match.value?.trimmingCharacters(in: .whitespacesAndNewlines) else { return false }
                if value?.caseInsensitiveCompare(expected) != .orderedSame { return false }
            case .contains:
                guard let expected = match.value, !expected.isEmpty else { return false }
                if !(value ?? "").localizedCaseInsensitiveContains(expected) { return false }
            }
        }
        return true
    }

    public func missingRequiredInputs(for rule: AutomationRule) -> [String] {
        rule.requiredInputs.filter { field in
            let value = self.value(for: field)?.trimmingCharacters(in: .whitespacesAndNewlines)
            return value == nil || value?.isEmpty == true
        }
    }
}

// MARK: - External changes

public struct AutomationPendingChange: Equatable, Sendable {
    public enum Kind: Equatable, Sendable { case rules, script(String) }
    public var kind: Kind
    public var revision: String
    public var affectedRuleIDs: [String]
    public var isValid: Bool
    public var message: String
    public init(kind: Kind, revision: String, affectedRuleIDs: [String], isValid: Bool, message: String) {
        self.kind = kind; self.revision = revision; self.affectedRuleIDs = affectedRuleIDs
        self.isValid = isValid; self.message = message
    }
}

public enum AutomationExternalChanges {
    /// Compares the acknowledged configuration with the current plaintext
    /// files. Pending edits never supply executable configuration.
    public static func detect(
        acknowledgedRulesText: String?,
        acknowledgedRulesRevision: String?,
        diskRulesText: String,
        acknowledgedScripts: [String: String],
        diskScripts: [String: String],
        acknowledgedRuleSet: AutomationRuleSet?
    ) -> [AutomationPendingChange] {
        var changes: [AutomationPendingChange] = []
        let rulesRevision = AutomationConfiguration.revision(diskRulesText)
        let knownRulesRevision = acknowledgedRulesRevision ?? acknowledgedRulesText.map(AutomationConfiguration.revision)
        if knownRulesRevision != rulesRevision {
            var valid = true
            var message = "Automation rules changed outside Crow. Acknowledge the exact revision to activate it."
            if acknowledgedRulesText != nil || acknowledgedRulesRevision != nil {
                do { _ = try AutomationConfiguration.decode(diskRulesText) }
                catch { valid = false; message = "Automation rules changed outside Crow but are invalid: \((error as? LocalizedError)?.errorDescription ?? error.localizedDescription)" }
            }
            let affected = acknowledgedRuleSet?.rules.map(\.id) ?? []
            changes.append(AutomationPendingChange(kind: .rules, revision: rulesRevision, affectedRuleIDs: affected, isValid: valid, message: message))
        }
        for (rawPath, revision) in diskScripts.sorted(by: { $0.key < $1.key }) {
            let path = canonicalPath(rawPath)
            let known = acknowledgedScripts[path] ?? acknowledgedScripts[rawPath] ?? ""
            guard known != revision else { continue }
            let affected = acknowledgedRuleSet?.rules.filter {
                guard $0.action.kind == .script, let script = $0.action.script else { return false }
                return canonicalPath(script) == path
            }.map(\.id) ?? []
            changes.append(AutomationPendingChange(
                kind: .script(path),
                revision: revision,
                affectedRuleIDs: affected,
                isValid: true,
                message: "\(URL(fileURLWithPath: path).lastPathComponent) changed outside Crow. Acknowledge it before affected automations launch."
            ))
        }
        return changes
    }

    public static func canonicalPath(_ path: String) -> String {
        URL(fileURLWithPath: path).resolvingSymlinksInPath().standardizedFileURL.path
    }
}

// MARK: - Dispatch

public struct T3Handoff: Equatable, Sendable {
    public var prompt: String
    public var project: String?
    public var repository: String?
    public var model: String?
    public var provider: String?
    public var ruleID: String
    public var cardKey: String
    public init(prompt: String, project: String?, repository: String?, model: String?, ruleID: String, cardKey: String, provider: String? = nil) {
        self.prompt = prompt; self.project = project; self.repository = repository; self.model = model
        self.provider = provider
        self.ruleID = ruleID; self.cardKey = cardKey
    }
}

public enum T3LaunchResult: Equatable, Sendable {
    case started(threadID: String)
    case startedRun(T3CLIThreadStart)
    case draftOpened(url: URL, reason: String)
    case failed(String)
}

public protocol T3RunLaunching: AnyObject {
    func launch(_ handoff: T3Handoff) -> T3LaunchResult
}

public struct ScriptResult: Equatable, Sendable {
    public var status: Int32
    public var output: String
    public var error: String
    public init(status: Int32, output: String = "", error: String = "") {
        self.status = status; self.output = output; self.error = error
    }
    public var succeeded: Bool { status == 0 }
}

public protocol ScriptExecuting: AnyObject {
    func run(scriptPath: String, interpreter: String?, eventJSON: Data, workingDirectory: String?) -> ScriptResult
}

public final class ProcessScriptExecutor: ScriptExecuting {
    public init() {}
    public func run(scriptPath: String, interpreter: String?, eventJSON: Data, workingDirectory: String?) -> ScriptResult {
        let process = Process()
        let command = interpreter?.trimmingCharacters(in: .whitespacesAndNewlines)
        if let command, !command.isEmpty {
            let pieces = command.split(separator: " ").map(String.init)
            process.executableURL = URL(fileURLWithPath: "/usr/bin/env")
            process.arguments = pieces + [scriptPath]
        } else {
            process.executableURL = URL(fileURLWithPath: scriptPath)
        }
        if let workingDirectory { process.currentDirectoryURL = URL(fileURLWithPath: workingDirectory) }
        let input = Pipe(), output = Pipe(), error = Pipe()
        process.standardInput = input; process.standardOutput = output; process.standardError = error
        do {
            try process.run()
            input.fileHandleForWriting.write(eventJSON)
            try? input.fileHandleForWriting.close()
            process.waitUntilExit()
            let out = String(data: output.fileHandleForReading.readDataToEndOfFile(), encoding: .utf8) ?? ""
            let err = String(data: error.fileHandleForReading.readDataToEndOfFile(), encoding: .utf8) ?? ""
            return ScriptResult(status: process.terminationStatus, output: out, error: err)
        } catch {
            return ScriptResult(status: -1, error: error.localizedDescription)
        }
    }
}

public struct AutomationRun: Codable, Identifiable, Equatable, Sendable {
    public enum State: String, Codable, Sendable { case started, succeeded, failed, skipped, complete }
    public var id: UUID
    public var ruleID: String
    public var ruleName: String
    public var cardKey: String
    public var columnID: String
    public var event: AutomationEventKind
    public var state: State
    public var message: String?
    public var threadID: String?
    public var completion: AutomationCompletion
    public var startedAt: Date
    public var finishedAt: Date?
    public var model: String?
    public var project: String?
    public var provider: String?
    public var runID: String?
    public var threadStatus: String?
    public var threadLink: String?
    /// True for a user-started manual handoff rather than a configured rule.
    /// Optional so workspaces written before manual tracking still decode.
    public var manual: Bool?
    /// The card/task title captured at launch. Used to avoid attaching a manual
    /// board run to a different task after an external board edit shifts line
    /// identities.
    public var cardTitle: String?
    /// Base64 SHA-256 of the board file at launch. Line ids are not durable task
    /// identities: a title alone cannot distinguish duplicate task text, so a
    /// manual board run attaches only while the whole board revision still
    /// matches. Any external edit detaches it rather than risk misattribution.
    public var cardRevision: String?
    public init(id: UUID = UUID(), ruleID: String, ruleName: String, cardKey: String, columnID: String, event: AutomationEventKind, state: State, message: String? = nil, threadID: String? = nil, completion: AutomationCompletion, startedAt: Date = Date(), finishedAt: Date? = nil, model: String? = nil, project: String? = nil, provider: String? = nil, runID: String? = nil, threadStatus: String? = nil, threadLink: String? = nil, manual: Bool? = nil, cardTitle: String? = nil, cardRevision: String? = nil) {
        self.id = id; self.ruleID = ruleID; self.ruleName = ruleName; self.cardKey = cardKey
        self.columnID = columnID; self.event = event; self.state = state; self.message = message
        self.threadID = threadID; self.completion = completion; self.startedAt = startedAt
        self.finishedAt = finishedAt; self.model = model; self.project = project
        self.provider = provider; self.runID = runID; self.threadStatus = threadStatus; self.threadLink = threadLink
        self.manual = manual; self.cardTitle = cardTitle; self.cardRevision = cardRevision
    }
    public var blocksMovement: Bool { state == .started }
    public var isActive: Bool { state == .started }
    public var isManual: Bool { manual == true }

    /// A confirmed manual T3 launch. No run is recorded until T3 returns a
    /// thread identity.
    public static func manualT3(
        thread: T3CLIThreadStart,
        cardKey: String,
        columnID: String,
        cardTitle: String?,
        cardRevision: Data? = nil,
        project: T3Project,
        now: Date = Date()
    ) -> AutomationRun {
        AutomationRun(
            ruleID: ManualT3.ruleID,
            ruleName: ManualT3.ruleName,
            cardKey: cardKey,
            columnID: columnID,
            event: .added,
            state: .started,
            threadID: thread.threadID,
            completion: .t3Tracked,
            startedAt: now,
            model: project.model,
            project: thread.projectID ?? project.path ?? project.id,
            provider: project.provider,
            runID: thread.runID,
            manual: true,
            cardTitle: cardTitle,
            cardRevision: cardRevision?.base64EncodedString()
        )
    }

    /// Accessible card indicator. Unknown or not-yet-polled runs stay visible
    /// and are labelled as unknown rather than silently disappearing.
    public var manualT3StatusText: String? {
        guard isManual, isActive else { return nil }
        let status = (threadStatus ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if status.isEmpty || status.lowercased() == "unknown" {
            return "T3 in progress · status unknown"
        }
        return "T3 in progress · \(status)"
    }

    public var manualT3AccessibilityLabel: String {
        guard isManual, isActive else { return "T3 Code run" }
        let status = (threadStatus ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if status.isEmpty || status.lowercased() == "unknown" {
            return "T3 Code run in progress, status unknown"
        }
        return "T3 Code run in progress, status \(status)"
    }
}

public struct FrontMatterUpdateRequest: Equatable, Sendable {
    public var sourcePath: String
    public var cardText: String
    public var property: String
    public var value: String
    public init(sourcePath: String, cardText: String, property: String, value: String) {
        self.sourcePath = sourcePath; self.cardText = cardText
        self.property = property; self.value = value
    }
}

public struct FrontMatterUpdateResult: Equatable, Sendable {
    public var succeeded: Bool
    public var changed: Bool
    public var message: String
    public var targetPath: String?
    public init(succeeded: Bool, changed: Bool = false, message: String, targetPath: String? = nil) {
        self.succeeded = succeeded; self.changed = changed
        self.message = message; self.targetPath = targetPath
    }
}

public typealias FrontMatterUpdater = (FrontMatterUpdateRequest) -> FrontMatterUpdateResult

public struct AutomationDispatchResult: Equatable, Sendable {
    public var runs: [AutomationRun]
    public var maxEvents: Int
    public init(runs: [AutomationRun], maxEvents: Int = 1) {
        self.runs = runs; self.maxEvents = maxEvents
    }
}

private func eventMatchesColumn(_ event: AutomationEvent, _ rule: AutomationRule) -> Bool {
    if rule.columnID == event.columnID { return true }
    guard let previous = event.previousColumnID, !previous.isEmpty, rule.columnID == previous else { return false }
    let configured = (rule.columnName ?? "").trimmingCharacters(in: .whitespaces)
    let current = event.columnName.trimmingCharacters(in: .whitespaces)
    if !configured.isEmpty, configured != current { return false }
    if configured.isEmpty, event.columnOccurrences == 0 { return false }
    if event.columnOccurrences > 0 {
        let ruleOccurrence = rule.columnOccurrence ?? 0
        let ruleOccurrences = rule.columnOccurrences ?? 0
        let hasFingerprint = ruleOccurrence > 0 || ruleOccurrences > 0
        if hasFingerprint {
            return ruleOccurrence == event.columnOccurrence && ruleOccurrences == event.columnOccurrences
        }
        if event.columnOccurrences > 1 { return false }
    }
    return true
}

public enum AutomationDispatcher {
    /// Dispatches matching rules in configured order. Shell rules block only
    /// their own step; a confirmed T3 launch lets the next rule start.
    public static func dispatch(
        event: AutomationEvent,
        rules: AutomationRuleSet,
        pendingChanges: [AutomationPendingChange] = [],
        activeRuns: [AutomationRun] = [],
        scriptExecutor: ScriptExecuting = ProcessScriptExecutor(),
        t3Launcher: T3RunLaunching? = nil,
        frontMatterUpdater: FrontMatterUpdater? = nil,
        workingDirectory: String? = nil,
        ruleIDs: Set<String>? = nil,
        now: Date = Date()
    ) -> AutomationDispatchResult {
        var runs: [AutomationRun] = []
        let paused = Set(pendingChanges.flatMap(\.affectedRuleIDs))
        for rule in rules.orderedRules() {
            if let ruleIDs, !ruleIDs.contains(rule.id) { continue }
            guard rule.enabled, rule.event == event.kind, eventMatchesColumn(event, rule) else { continue }
            guard event.matches(rule) else { continue }
            if paused.contains(rule.id) {
                if let change = pendingChanges.first(where: { $0.affectedRuleIDs.contains(rule.id) }) {
                    runs.append(AutomationRun(ruleID: rule.id, ruleName: rule.name, cardKey: event.cardKey, columnID: event.columnID, event: event.kind, state: .skipped, message: "Skipped: \(change.message)", completion: rule.completion, startedAt: now, finishedAt: now))
                }
                continue
            }
            if activeRuns.contains(where: { $0.ruleID == rule.id && $0.cardKey == event.cardKey && $0.isActive }) {
                continue
            }
            let missing = event.missingRequiredInputs(for: rule)
            if !missing.isEmpty {
                runs.append(AutomationRun(ruleID: rule.id, ruleName: rule.name, cardKey: event.cardKey, columnID: event.columnID, event: event.kind, state: .failed, message: AutomationError.missingRequiredInput(missing.joined(separator: ", ")).errorDescription, completion: rule.completion, startedAt: now, finishedAt: now))
                continue
            }
            switch rule.action.kind {
            case .script:
                guard let path = rule.action.script else { continue }
                let json = (try? JSONSerialization.data(withJSONObject: eventJSON(event), options: [.sortedKeys])) ?? Data()
                let result = scriptExecutor.run(scriptPath: path, interpreter: rule.action.interpreter, eventJSON: json, workingDirectory: workingDirectory)
                runs.append(AutomationRun(
                    ruleID: rule.id, ruleName: rule.name, cardKey: event.cardKey, columnID: event.columnID,
                    event: event.kind,
                    state: result.succeeded ? (rule.completion == .manual ? .started : .succeeded) : .failed,
                    message: result.succeeded ? nil : (result.error.isEmpty ? "Script exited with status \(result.status)." : result.error),
                    completion: rule.completion, startedAt: now, finishedAt: result.succeeded && rule.completion != .manual ? now : nil
                ))
            case .t3:
                guard let launcher = t3Launcher else {
                    runs.append(AutomationRun(ruleID: rule.id, ruleName: rule.name, cardKey: event.cardKey, columnID: event.columnID, event: event.kind, state: .failed, message: "T3 submission is not configured in this build.", completion: .t3Tracked, startedAt: now, finishedAt: now))
                    continue
                }
                let prompt = rule.action.promptInput.flatMap { event.value(for: $0) } ?? rule.action.promptTemplate ?? event.title
                let project = rule.action.projectInput.flatMap { event.value(for: $0) } ?? rule.action.projectFallback
                let model = rule.action.modelInput.flatMap { event.value(for: $0) } ?? rule.action.model
                let provider = rule.action.providerInput.flatMap { event.value(for: $0) } ?? rule.action.provider
                let handoff = T3Handoff(prompt: prompt, project: project, repository: nil, model: model, ruleID: rule.id, cardKey: event.cardKey, provider: provider)
                switch launcher.launch(handoff) {
                case .started(let threadID):
                    runs.append(AutomationRun(ruleID: rule.id, ruleName: rule.name, cardKey: event.cardKey, columnID: event.columnID, event: event.kind, state: .started, threadID: threadID, completion: .t3Tracked, startedAt: now, model: model, project: project, provider: provider))
                case .startedRun(let started):
                    runs.append(AutomationRun(ruleID: rule.id, ruleName: rule.name, cardKey: event.cardKey, columnID: event.columnID, event: event.kind, state: .started, threadID: started.threadID, completion: .t3Tracked, startedAt: now, model: model, project: started.projectID ?? project, provider: provider, runID: started.runID))
                case .draftOpened(_, let reason):
                    runs.append(AutomationRun(ruleID: rule.id, ruleName: rule.name, cardKey: event.cardKey, columnID: event.columnID, event: event.kind, state: .failed, message: reason, completion: .t3Tracked, startedAt: now, finishedAt: now, model: model, project: project, provider: provider))
                case .failed(let message):
                    runs.append(AutomationRun(ruleID: rule.id, ruleName: rule.name, cardKey: event.cardKey, columnID: event.columnID, event: event.kind, state: .failed, message: message, completion: .t3Tracked, startedAt: now, finishedAt: now, model: model, project: project, provider: provider))
                }
            case .frontMatter:
                guard let updater = frontMatterUpdater else {
                    runs.append(AutomationRun(ruleID: rule.id, ruleName: rule.name, cardKey: event.cardKey, columnID: event.columnID, event: event.kind, state: .failed, message: "Front matter updates are not configured in this build.", completion: rule.completion, startedAt: now, finishedAt: now))
                    continue
                }
                let updated = updater(FrontMatterUpdateRequest(
                    sourcePath: event.sourcePath ?? "",
                    cardText: event.cardText ?? "",
                    property: rule.action.property ?? "",
                    value: rule.action.value ?? ""
                ))
                runs.append(AutomationRun(
                    ruleID: rule.id, ruleName: rule.name, cardKey: event.cardKey, columnID: event.columnID,
                    event: event.kind, state: updated.succeeded ? .succeeded : .failed,
                    message: updated.message, completion: rule.completion,
                    startedAt: now, finishedAt: now
                ))
            }
        }
        return AutomationDispatchResult(runs: runs, maxEvents: 1)
    }

    public static func eventJSON(_ event: AutomationEvent) -> [String: Any] {
        var payload: [String: Any] = [
            "kind": event.kind.rawValue,
            "card": event.cardKey,
            "column": ["id": event.columnID, "name": event.columnName],
            "title": event.title,
            "tags": event.tags,
            "frontMatter": event.frontMatter
        ]
        if let origin = event.origin { payload["origin"] = origin }
        if let plugin = event.linkPlugin { payload["linkage"] = ["plugin": plugin, "type": event.linkType ?? ""] }
        return payload
    }
}

extension Workspace {
    public func hasActiveAutomation(cardKey: String) -> Bool {
        automationRuns.contains { $0.cardKey == cardKey && $0.blocksMovement }
    }

    public mutating func appendAutomationRuns(_ runs: [AutomationRun]) {
        automationRuns.append(contentsOf: runs)
        if automationRuns.count > 200 { automationRuns = Array(automationRuns.suffix(200)) }
    }

    public mutating func completeAutomationRun(_ id: UUID, now: Date = Date()) {
        guard let index = automationRuns.firstIndex(where: { $0.id == id }) else { return }
        automationRuns[index].state = .complete
        automationRuns[index].finishedAt = now
    }

    public mutating func settleTrackedAutomation(threadID: String, status: String? = nil, link: String? = nil, now: Date = Date()) {
        for index in automationRuns.indices where automationRuns[index].threadID == threadID && automationRuns[index].state == .started {
            automationRuns[index].state = .complete
            automationRuns[index].finishedAt = now
            if let status { automationRuns[index].threadStatus = status }
            if let link { automationRuns[index].threadLink = link }
            automationRuns[index].message = automationRuns[index].message ?? "T3 thread \(status ?? "settled")."
        }
    }

    public mutating func updateTrackedAutomation(threadID: String, status: String, link: String? = nil) {
        for index in automationRuns.indices where automationRuns[index].threadID == threadID && automationRuns[index].state == .started {
            automationRuns[index].threadStatus = status
            if let link { automationRuns[index].threadLink = link }
        }
    }

    public func automationRuns(for cardKey: String) -> [AutomationRun] {
        automationRuns.filter { $0.cardKey == cardKey }.sorted { $0.startedAt > $1.startedAt }
    }

    /// Active runs attached to a card. A manual board run is only attached when
    /// the task at the recorded line identity still has the captured title and
    /// the board file still has the revision captured at launch, so an external
    /// edit cannot move the indicator onto a different task, even when another
    /// task shares the same text.
    public func attachedRuns(cardKey: String, itemTitle: String?, cardRevision: Data? = nil) -> [AutomationRun] {
        automationRuns.filter { run in
            guard run.cardKey == cardKey, run.isActive else { return false }
            guard run.isManual, cardKey.hasPrefix("board:") else { return true }
            guard let storedTitle = run.cardTitle, let storedRevision = run.cardRevision,
                  let itemTitle, let cardRevision else { return false }
            return storedTitle == itemTitle && storedRevision == cardRevision.base64EncodedString()
        }
    }

    public func hasActiveManualT3(cardKey: String) -> Bool {
        automationRuns.contains { $0.isManual && $0.isActive && $0.cardKey == cardKey }
    }

    /// Stops tracking manual T3 runs while leaving configured automation runs
    /// and the T3 thread itself untouched.
    @discardableResult
    public mutating func completeManualT3Runs(matching predicate: (AutomationRun) -> Bool, now: Date = Date()) -> Int {
        var count = 0
        for index in automationRuns.indices where automationRuns[index].isManual && automationRuns[index].isActive && predicate(automationRuns[index]) {
            automationRuns[index].state = .complete
            automationRuns[index].finishedAt = now
            count += 1
        }
        return count
    }

    @discardableResult
    public mutating func completeManualT3Runs(cardKey: String, now: Date = Date()) -> Int {
        completeManualT3Runs(matching: { $0.cardKey == cardKey }, now: now)
    }
}
