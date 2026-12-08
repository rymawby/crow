import XCTest
@testable import CrowCore

final class AgentSessionTests: XCTestCase {
    // MARK: - Joins

    func testJoinStackAppendsInOrderAndKeepsRepeatedSelectionsDistinct() {
        var stack = JoinStack()
        let first = stack.addPrompt(name: "Write a spec", text: "Spec one")
        let second = stack.addPrompt(name: "Write a spec", text: "Spec two")
        XCTAssertNotEqual(first, second)
        XCTAssertEqual(stack.items.map(\.displayName), ["Write a spec", "Write a spec"])
        XCTAssertEqual(stack.compose(), "Spec one\n\nSpec two")
        XCTAssertEqual(stack.items.map(\.id), [first, second])
    }

    func testJoinStackRemovesOneEntryOrClearsWithoutChangingSnapshots() {
        var stack = JoinStack()
        let a = stack.addPrompt(name: "A", text: "Alpha")
        _ = stack.addPrompt(name: "B", text: "Beta")
        stack.remove(a)
        XCTAssertEqual(stack.items.map(\.displayName), ["B"])
        stack.clear()
        XCTAssertTrue(stack.items.isEmpty)
    }

    func testJoinedPromptKeepsSnapshotAfterSourceChanges() {
        var stack = JoinStack()
        _ = stack.addPrompt(name: "Original name", text: "Original text")
        // The source prompt is not consulted again; the join is a snapshot.
        XCTAssertEqual(stack.items.first?.promptText, "Original text")
        XCTAssertEqual(stack.compose(), "Original text")
    }

    func testJoinedFilesComposeAsReadOnlyLinksInJoinOrder() {
        var stack = JoinStack()
        _ = stack.addFile(name: "Reference", path: "/tmp/Crow Fixture/reference.md")
        _ = stack.addPrompt(name: "Write a spec", text: "Draft a spec")
        XCTAssertEqual(stack.compose(), "[Reference](file:///tmp/Crow%20Fixture/reference.md)\n\nDraft a spec")
        XCTAssertTrue(stack.items[0].isReadOnlyReference)
        XCTAssertFalse(stack.items[1].isReadOnlyReference)
    }

    func testConsumeRemovesOnlyThePreparedBatchAndKeepsLaterJoins() {
        var stack = JoinStack()
        let a = stack.addPrompt(name: "A", text: "Alpha")
        let b = stack.addPrompt(name: "B", text: "Beta")
        stack.consume([a, b])
        let c = stack.addPrompt(name: "C", text: "Gamma")
        XCTAssertEqual(stack.items.map(\.id), [c])
        XCTAssertEqual(stack.compose(), "Gamma")
    }

    func testJoinStackRoundTripsThroughWorkspaceJSON() throws {
        var workspace = Workspace()
        let cardID = UUID()
        workspace.addJoinPrompt(cardID: cardID, name: "Write a spec", text: "Draft it")
        let data = try JSONEncoder().encode(workspace)
        let decoded = try JSONDecoder().decode(Workspace.self, from: data)
        XCTAssertEqual(decoded.joins(cardID: cardID).items.map(\.displayName), ["Write a spec"])
    }

    // MARK: - Prompt catalog

    func testPromptCatalogListsBuiltInPromptAndReadableMarkdownByFilename() throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent("CrowPromptCatalog-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        try "# Plan\nPlan body".write(to: root.appendingPathComponent("b-plan.md"), atomically: true, encoding: .utf8)
        try "Alpha".write(to: root.appendingPathComponent("a-alpha.md"), atomically: true, encoding: .utf8)
        try "Ignored".write(to: root.appendingPathComponent("notes.txt"), atomically: true, encoding: .utf8)
        let prompts = PromptCatalog.prompts(folder: root)
        XCTAssertEqual(prompts.map(\.name), ["Write a spec", "a-alpha", "b-plan"])
        XCTAssertEqual(prompts.first?.key, "s")
        XCTAssertEqual(prompts.dropFirst().map(\.key), ["1", "2"])
        XCTAssertEqual(PromptCatalog.prompts(folder: nil).map(\.name), ["Write a spec"])
    }

    func testPromptMenuPagesWithNumericKeysAndReservesSForTheBuiltInPrompt() {
        let prompts = [PromptTemplate(name: "Write a spec", text: "", key: "s")]
            + (1...11).map { PromptTemplate(name: "Prompt \($0)", text: "", key: "") }
        var menu = PromptMenu(prompts: prompts)
        XCTAssertEqual(menu.visible.map(\.name), ["Write a spec"] + (1...8).map { "Prompt \($0)" })
        XCTAssertEqual(menu.select("s"), .prompt(prompts[0].id))
        XCTAssertEqual(menu.select("p"), .prompt(prompts[1].id))
        XCTAssertEqual(menu.select("0"), .page)
        XCTAssertEqual(menu.select("1"), .prompt(prompts[9].id))
    }

    // MARK: - Prefill and delivery

    func testNewSessionPrefillsJoinedItemsAndWaitsForSend() {
        var stack = JoinStack()
        _ = stack.addPrompt(name: "Write a spec", text: "Draft a spec")
        let plan = AgentPrefill.plan(joins: stack, isNewSession: true, inputIsEmpty: true)
        guard case .prefill(let text, let ids) = plan else { return XCTFail("Expected prefill") }
        XCTAssertEqual(text, "Draft a spec")
        XCTAssertEqual(ids, stack.items.map(\.id))
        XCTAssertFalse(plan.submits)
    }

    func testResumePrefillsOnlyWhenInputIsEmptyOtherwiseOffersInsert() {
        var stack = JoinStack()
        let id = stack.addPrompt(name: "Later", text: "Later prompt")
        XCTAssertEqual(AgentPrefill.plan(joins: stack, isNewSession: false, inputIsEmpty: true), .prefill("Later prompt", [id]))
        XCTAssertEqual(AgentPrefill.plan(joins: stack, isNewSession: false, inputIsEmpty: false), .offerInsert("Later prompt", [id]))
    }

    func testPrefillWithNoJoinsDoesNothing() {
        XCTAssertEqual(AgentPrefill.plan(joins: JoinStack(), isNewSession: true, inputIsEmpty: true), .none)
    }

    func testSubmitConsumesTheInsertedBatchEvenWhenTheInputWasEdited() {
        var stack = JoinStack()
        let a = stack.addPrompt(name: "A", text: "Alpha")
        let b = stack.addPrompt(name: "B", text: "Beta")
        let batch = [a, b]
        let c = stack.addPrompt(name: "C", text: "Gamma")
        stack.consume(batch)
        XCTAssertEqual(stack.items.map(\.id), [c])
    }

    // MARK: - T3 handoff and restore

    func testT3PayloadPrefixesJoinedPromptsAndFilesBeforeTheSelectedPayload() {
        var stack = JoinStack()
        _ = stack.addPrompt(name: "A", text: "Alpha")
        _ = stack.addFile(name: "Ref", path: "/tmp/ref.md")
        let text = AgentHandoff.t3Text(joins: stack, payload: "Card body")
        XCTAssertEqual(text, "Alpha\n\n[Ref](file:///tmp/ref.md)\n\nCard body")
    }

    func testT3HandoffConsumesIncludedJoinsAndRestorePrependsTheAlbum() {
        var workspace = Workspace()
        let cardID = UUID()
        let a = workspace.addJoinPrompt(cardID: cardID, name: "A", text: "Alpha")
        let b = workspace.addJoinPrompt(cardID: cardID, name: "B", text: "Beta")
        let consumed = workspace.consumeJoins(cardID: cardID, ids: [a, b])
        workspace.recordT3Restore(cardID: cardID, items: consumed, at: Date(timeIntervalSince1970: 10))
        let c = workspace.addJoinPrompt(cardID: cardID, name: "C", text: "Gamma")
        let d = workspace.addJoinPrompt(cardID: cardID, name: "D", text: "Delta")
        XCTAssertTrue(workspace.restoreT3Joins(cardID: cardID))
        XCTAssertEqual(workspace.joins(cardID: cardID).items.map(\.id), [a, b, c, d])
        XCTAssertNil(workspace.t3Restore(cardID: cardID))
    }

    func testT3RestoreSurvivesRelaunchAndIsSupersededByANewHandoff() throws {
        var workspace = Workspace()
        let cardID = UUID()
        let a = workspace.addJoinPrompt(cardID: cardID, name: "A", text: "Alpha")
        let consumed = workspace.consumeJoins(cardID: cardID, ids: [a])
        workspace.recordT3Restore(cardID: cardID, items: consumed, at: Date())
        let data = try JSONEncoder().encode(workspace)
        var decoded = try JSONDecoder().decode(Workspace.self, from: data)
        XCTAssertNotNil(decoded.t3Restore(cardID: cardID))
        let b = decoded.addJoinPrompt(cardID: cardID, name: "B", text: "Beta")
        let newer = decoded.consumeJoins(cardID: cardID, ids: [b])
        decoded.recordT3Restore(cardID: cardID, items: newer, at: Date())
        XCTAssertEqual(decoded.t3Restore(cardID: cardID)?.items.map(\.id), [b])
    }

    func testT3LinkLimitReportsLengthAndPreservesJoins() {
        var stack = JoinStack()
        _ = stack.addPrompt(name: "Long", text: String(repeating: "x", count: 7_990))
        XCTAssertThrowsError(try AgentHandoff.t3Link(joins: stack, payload: String(repeating: "y", count: 20), repository: "rymawby/crow")) {
            XCTAssertEqual($0 as? T3DraftLink.LinkError, .tooLong)
        }
        XCTAssertEqual(stack.items.count, 1)
    }

    // MARK: - Eligibility and providers

    func testEligibilityRequiresWorkspaceCardAvailableAndUnlocked() {
        XCTAssertNil(AgentEligibility.unavailableReason(isWorkspaceCard: true, sourceAvailable: true, locked: false))
        XCTAssertEqual(AgentEligibility.unavailableReason(isWorkspaceCard: false, sourceAvailable: true, locked: false), "Only workspace file cards can open an in-Crow session.")
        XCTAssertEqual(AgentEligibility.unavailableReason(isWorkspaceCard: true, sourceAvailable: false, locked: false), "The source file is unavailable.")
        XCTAssertEqual(AgentEligibility.unavailableReason(isWorkspaceCard: true, sourceAvailable: true, locked: true), "The source file is locked.")
    }

    func testProviderCatalogReportsSpecificUnavailableReasons() {
        let codex = AgentProviderCatalog.capability(for: .codex, executableExists: { _ in true })
        XCTAssertTrue(codex.isAvailable)
        XCTAssertTrue(codex.supportsEmbeddedTerminal)
        XCTAssertTrue(codex.supportsExactResume)
        XCTAssertTrue(codex.supportsIsolation)

        let claude = AgentProviderCatalog.capability(for: .claude, executableExists: { _ in false })
        XCTAssertFalse(claude.isAvailable)
        XCTAssertEqual(claude.unavailableReason, "Claude Code CLI is not installed.")

        let opencode = AgentProviderCatalog.capability(for: .opencode, executableExists: { _ in true })
        XCTAssertTrue(opencode.isAvailable)
    }

    func testProviderCommandsUseExactResumeIdentityAndNoSubmitFlag() {
        let codex = AgentProviderCatalog.launch(for: .codex, conversationID: "11111111-1111-1111-1111-111111111111", resume: true)
        XCTAssertTrue(codex.arguments.contains("resume"))
        XCTAssertTrue(codex.arguments.contains("11111111-1111-1111-1111-111111111111"))
        XCTAssertFalse(codex.arguments.contains("exec"))

        let opened = AgentProviderCatalog.launch(for: .opencode, conversationID: "ses_fixture", resume: true)
        XCTAssertEqual(opened.arguments.first, "--session")
        XCTAssertEqual(opened.arguments.dropFirst().first, "ses_fixture")
        XCTAssertFalse(opened.arguments.contains("--prompt"))

        let freshOpenCode = AgentProviderCatalog.launch(for: .opencode, conversationID: "ses_fresh", resume: false)
        XCTAssertEqual(freshOpenCode.arguments.prefix(2), ["--session", "ses_fresh"])
    }

    func testSessionHistoryIsPerCardAndNewSessionKeepsThePreviousConversation() {
        var workspace = Workspace()
        let a = UUID()
        let b = UUID()
        let first = workspace.newAgentSession(cardID: a, provider: .codex, conversationID: "c1")
        let second = workspace.newAgentSession(cardID: a, provider: .codex, conversationID: "c2")
        let other = workspace.newAgentSession(cardID: b, provider: .opencode, conversationID: "c3")
        XCTAssertEqual(workspace.agentSessions(cardID: a).map(\.id), [second.id, first.id])
        XCTAssertEqual(workspace.agentSessions(cardID: b).map(\.id), [other.id])
        XCTAssertEqual(workspace.activeAgentSession(cardID: a)?.id, second.id)
    }

    func testOneActiveRunPerCardButConcurrentCardsAreAllowed() throws {
        var state = AgentRunRegistry()
        let a = UUID()
        let b = UUID()
        XCTAssertTrue(state.begin(cardID: a))
        XCTAssertFalse(state.begin(cardID: a))
        XCTAssertTrue(state.begin(cardID: b))
        XCTAssertTrue(state.isActive(cardID: a))
        XCTAssertTrue(state.isActive(cardID: b))
        state.finish(cardID: a)
        XCTAssertTrue(state.begin(cardID: a))
        state.stopAll()
        XCTAssertTrue(state.activeTargetKeys.isEmpty)
    }

    func testTaskSessionsAndJoinsAreScopedToTheFocusedCard() {
        var workspace = Workspace()
        let boardID = UUID()
        let fileSession = workspace.newAgentSession(cardID: boardID, provider: .codex, conversationID: "file")
        let taskSession = workspace.newAgentSession(cardID: boardID, itemID: 7, provider: .codex, conversationID: "task")
        XCTAssertEqual(workspace.agentSessions(cardID: boardID).map(\.id), [fileSession.id])
        XCTAssertEqual(workspace.agentSessions(cardID: boardID, itemID: 7).map(\.id), [taskSession.id])
        XCTAssertEqual(workspace.activeAgentSession(cardID: boardID, itemID: 7)?.id, taskSession.id)

        workspace.addJoinPrompt(cardID: boardID, name: "File join", text: "file")
        workspace.addJoinPrompt(cardID: boardID, itemID: 7, name: "Task join", text: "task")
        XCTAssertEqual(workspace.joins(cardID: boardID).items.map(\.displayName), ["File join"])
        XCTAssertEqual(workspace.joins(cardID: boardID, itemID: 7).items.map(\.displayName), ["Task join"])
    }

    func testNewSessionStartsInDirectApplyAndReviewIsSessionLocal() {
        var workspace = Workspace()
        let record = workspace.newAgentSession(cardID: UUID(), provider: .codex, conversationID: "c1")
        XCTAssertEqual(record.editMode, .direct)
        workspace.setAgentEditMode(sessionID: record.id, mode: .review)
        let newer = workspace.newAgentSession(cardID: record.cardID, provider: .codex, conversationID: "c2")
        XCTAssertEqual(newer.editMode, .direct)
        XCTAssertEqual(workspace.agentSession(id: record.id)?.editMode, .review)
    }

    // MARK: - Edit merge

    func testDirectApplyOfClearEditDoesNotTouchDiskAndProducesUndoState() {
        let base = "# Intro\nOld intro\n\n## Body\nBody text\n\n## Conclusion\nOld end\n"
        let proposed = base.replacingOccurrences(of: "Old end", with: "New conclusion")
        let result = AgentEditMerger.merge(base: base, proposed: proposed, current: base)
        XCTAssertEqual(result.text, proposed)
        XCTAssertTrue(result.conflicts.isEmpty)
        XCTAssertEqual(result.appliedCount, 1)
        XCTAssertNotNil(result.undoText)
    }

    func testManualEditToAnotherSectionIsPreservedWhileTheClearEditApplies() {
        let base = "# Intro\nOld intro\n\n## Body\nBody text\n\n## Conclusion\nOld end\n"
        let proposed = base
            .replacingOccurrences(of: "Old intro", with: "AI intro")
            .replacingOccurrences(of: "Old end", with: "AI conclusion")
        let current = base.replacingOccurrences(of: "Old intro", with: "User intro in progress")
        let result = AgentEditMerger.merge(base: base, proposed: proposed, current: current)
        XCTAssertTrue(result.text.contains("User intro in progress"))
        XCTAssertTrue(result.text.contains("AI conclusion"))
        XCTAssertFalse(result.text.contains("AI intro"))
        XCTAssertEqual(result.conflicts.count, 1)
        XCTAssertTrue(result.conflicts[0].baseText.contains("Old intro"))
    }

    func testOverlappingEditPreservesCurrentTextAndIsPresentedAsAConflict() {
        let base = "Alpha\nBeta\nGamma\n"
        let proposed = "Alpha\nAgent Beta\nGamma\n"
        let current = "Alpha\nUser Beta\nGamma\n"
        let result = AgentEditMerger.merge(base: base, proposed: proposed, current: current)
        XCTAssertEqual(result.text, current)
        XCTAssertEqual(result.appliedCount, 0)
        XCTAssertEqual(result.conflicts.count, 1)
        XCTAssertEqual(result.conflicts[0].proposedText, "Agent Beta")
    }

    func testAmbiguousRepeatedTargetIsAConflictInsteadOfGuessing() {
        let base = "Repeat\nMiddle\nRepeat\n"
        let proposed = base.replacingOccurrences(of: "Middle", with: "Changed")
        let current = base
        let result = AgentEditMerger.merge(base: base, proposed: proposed, current: current)
        XCTAssertEqual(result.text, proposed)
        XCTAssertTrue(result.conflicts.isEmpty)

        let repeatedBase = "Same\n---\nSame\n"
        let repeatedProposed = "Same\nAgent\nSame\n"
        let repeatedCurrent = "Same\nUser\nSame\n"
        let repeated = AgentEditMerger.merge(base: repeatedBase, proposed: repeatedProposed, current: repeatedCurrent)
        XCTAssertEqual(repeated.text, repeatedCurrent)
        XCTAssertEqual(repeated.conflicts.count, 1)
    }

    func testReviewModeDoesNotChangeTheDraftUntilApply() {
        let base = "One\nTwo\n"
        let proposed = "One\nChanged\n"
        var review = AgentReview(base: base, proposed: proposed, current: base)
        XCTAssertEqual(review.current, base)
        XCTAssertTrue(review.hasChanges)
        review.reject()
        XCTAssertEqual(review.current, base)
        var accepted = AgentReview(base: base, proposed: proposed, current: base)
        accepted.apply()
        XCTAssertEqual(accepted.current, proposed)
    }

    func testUnsupportedReferenceIsNeverAnEditableTarget() {
        let targets = AgentWriteTargets(selected: URL(fileURLWithPath: "/tmp/note.md"), references: [URL(fileURLWithPath: "/tmp/ref.md")])
        XCTAssertTrue(targets.canEdit(URL(fileURLWithPath: "/tmp/note.md")))
        XCTAssertFalse(targets.canEdit(URL(fileURLWithPath: "/tmp/ref.md")))
        XCTAssertEqual(targets.readOnlyFiles, [URL(fileURLWithPath: "/tmp/ref.md")])
    }

    // MARK: - Join title expansion and insertion

    func testTitleTokenExpandsEveryOccurrenceInOnePassAndPreservesTemplateText() {
        let template = """
        You are an expert spec writer. I want to create a spec for a new feature: {title}. \
        Keep the prose on this line and preserve it exactly.

        ## Problem and outcome

        Describe {title} and its {title} behaviour.
        """
        let expanded = AgentPromptText.expandingTitle(template, title: "Credit Card Categorisation")
        XCTAssertTrue(expanded.hasPrefix(
            "You are an expert spec writer. I want to create a spec for a new feature: Credit Card Categorisation. Keep the prose on this line and preserve it exactly."
        ))
        XCTAssertTrue(expanded.hasSuffix("Describe Credit Card Categorisation and its Credit Card Categorisation behaviour."))
        XCTAssertFalse(expanded.contains("{title}"))
        XCTAssertEqual(expanded.components(separatedBy: "\n\n").count, template.components(separatedBy: "\n\n").count)
    }

    func testTitleExpansionLeavesUnrelatedBracesLiteralAndNeverReexpandsTheTitle() {
        let expanded = AgentPromptText.expandingTitle(
            "Feature: {title}. Literal {Title}, {other}, {{title}} and {title}.",
            title: "Uses {title} literally"
        )
        XCTAssertEqual(
            expanded,
            "Feature: Uses {title} literally. Literal {Title}, {other}, {{title}} and Uses {title} literally."
        )
        XCTAssertEqual(
            AgentPromptText.expandingTitle("Plan {title}\n{title}.", title: "Café — 分類"),
            "Plan Café — 分類\nCafé — 分類."
        )
        XCTAssertEqual(AgentPromptText.expandingTitle("Literal {titles} and {{title}}.", title: "Card"),
                       "Literal {titles} and {{title}}.")
    }

    func testJoinStackComposeExpandsTitleWithoutChangingTheStoredSnapshot() {
        var stack = JoinStack()
        _ = stack.addPrompt(
            name: "Spec",
            text: "I want to create a spec for a new feature: {title}.\nThen write the rest."
        )
        XCTAssertEqual(
            stack.compose(title: "Credit Card Categorisation"),
            "I want to create a spec for a new feature: Credit Card Categorisation.\nThen write the rest."
        )
        XCTAssertEqual(stack.items.first?.promptText, "I want to create a spec for a new feature: {title}.\nThen write the rest.")
    }

    func testPrefillExpandsTitleForTheTargetCard() {
        var stack = JoinStack()
        let id = stack.addPrompt(name: "Spec", text: "Feature: {title}.")
        let plan = AgentPrefill.plan(joins: stack, isNewSession: true, inputIsEmpty: true, title: "Credit Card Categorisation")
        XCTAssertEqual(plan, .prefill("Feature: Credit Card Categorisation.", [id]))
    }

    func testInsertionIsUnavailableWithAnActionableReasonUntilTheProviderIsReady() {
        var stack = JoinStack()
        _ = stack.addPrompt(name: "Spec", text: "Feature: {title}.")

        for (state, reasonFragment) in [
            (AgentProcessState.starting, "still starting"),
            (AgentProcessState.running, "working on a response"),
            (AgentProcessState.exited(0), "has exited"),
            (AgentProcessState.failed("sandbox denied the launch"), "could not start")
        ] {
            guard case .unavailable(let reason) = AgentInsertion.plan(joins: stack, title: "Card", insertedIDs: [], state: state) else {
                return XCTFail("Expected unavailable for \(state)")
            }
            XCTAssertTrue(reason.localizedCaseInsensitiveContains(reasonFragment), "\(reason) should mention \(reasonFragment)")
        }

        guard case .insert(let text, _) = AgentInsertion.plan(joins: stack, title: "Card", insertedIDs: [], state: .ready) else {
            return XCTFail("Expected insertion when ready")
        }
        XCTAssertEqual(text, "Feature: Card.")
    }

    func testRepeatedInsertionSkipsAlreadyDeliveredIDsButKeepsDuplicateJoinsDistinct() {
        var stack = JoinStack()
        let first = stack.addPrompt(name: "Spec", text: "One {title}")
        let duplicate = stack.addPrompt(name: "Spec", text: "One {title}")
        let later = stack.addPrompt(name: "Later", text: "Two {title}")

        guard case .insert(let initial, let initialIDs) = AgentInsertion.plan(
            joins: stack, title: "Card", insertedIDs: [], state: .ready
        ) else { return XCTFail("Expected initial insertion") }
        XCTAssertEqual(initial, "One Card\n\nOne Card\n\nTwo Card")
        XCTAssertEqual(initialIDs, [first, duplicate, later])

        guard case .insert(let afterFirst, let remainingIDs) = AgentInsertion.plan(
            joins: stack, title: "Card", insertedIDs: Set([first, duplicate]), state: .ready
        ) else { return XCTFail("Expected the later join to remain insertable") }
        XCTAssertEqual(afterFirst, "Two Card")
        XCTAssertEqual(remainingIDs, [later])

        guard case .unavailable = AgentInsertion.plan(
            joins: stack, title: "Card", insertedIDs: Set([first, duplicate, later]), state: .ready
        ) else { return XCTFail("Repeated clicks must not repeat already inserted joins") }
    }

    func testInsertionWithoutPendingPromptsIsUnavailable() {
        guard case .unavailable = AgentInsertion.plan(joins: JoinStack(), title: "Card", insertedIDs: [], state: .ready) else {
            return XCTFail("Expected unavailable without joins")
        }
    }

    func testT3CompositionExpandsTheTitleBeforeApplyingTheLinkLimit() throws {
        var stack = JoinStack()
        _ = stack.addPrompt(name: "Spec", text: "Feature: {title}.")
        let short = try AgentHandoff.t3Link(
            joins: stack,
            payload: "",
            repository: "rymawby/crow",
            title: "Credit Card Categorisation"
        )
        XCTAssertTrue(short.absoluteString.removingPercentEncoding?.contains("Feature: Credit Card Categorisation.") == true)

        let longTitle = String(repeating: "x", count: 8_050)
        XCTAssertThrowsError(try AgentHandoff.t3Link(
            joins: stack,
            payload: "",
            repository: "rymawby/crow",
            title: longTitle
        )) {
            XCTAssertEqual($0 as? T3DraftLink.LinkError, .tooLong)
        }
        XCTAssertEqual(stack.items.count, 1)
    }
}

final class AgentSessionReopenCoreTests: XCTestCase {
    func testProcessLifecycleRequiresReadinessAndIgnoresLateCallbacksFromAnEarlierProcess() {
        var lifecycle = AgentProcessLifecycle()
        XCTAssertEqual(lifecycle.state, .idle)
        XCTAssertFalse(lifecycle.state.isLive)

        lifecycle.beginStart()
        let first = lifecycle.generation
        XCTAssertEqual(lifecycle.state, .starting)
        XCTAssertTrue(lifecycle.state.isLive)
        XCTAssertFalse(lifecycle.state.needsRecovery)
        XCTAssertFalse(lifecycle.markReady(generation: first + 1))
        XCTAssertEqual(lifecycle.state, .starting)
        XCTAssertTrue(lifecycle.markReady(generation: first))
        XCTAssertEqual(lifecycle.state, .ready)
        XCTAssertEqual(lifecycle.state.unavailableReason, nil)

        lifecycle.beginRun()
        XCTAssertEqual(lifecycle.state, .running)
        lifecycle.finishRun()
        XCTAssertEqual(lifecycle.state, .ready)

        lifecycle.beginStart()
        let second = lifecycle.generation
        XCTAssertNotEqual(first, second)
        // The terminated process reports after the replacement has started.
        XCTAssertFalse(lifecycle.end(generation: first, code: 1))
        XCTAssertEqual(lifecycle.state, .starting)
        XCTAssertTrue(lifecycle.end(generation: second, code: 1))
        XCTAssertFalse(lifecycle.state.isLive)
        XCTAssertTrue(lifecycle.state.needsRecovery)
        XCTAssertNotNil(lifecycle.state.unavailableReason)
    }

    func testProcessLifecycleStopInvalidatesLateCallbacks() {
        var lifecycle = AgentProcessLifecycle()
        lifecycle.beginStart()
        let generation = lifecycle.generation
        XCTAssertTrue(lifecycle.markReady(generation: generation))
        lifecycle.stop()
        XCTAssertEqual(lifecycle.state, .idle)
        XCTAssertFalse(lifecycle.end(generation: generation, code: 0))
    }

    func testReopenDecisionReusesLiveProcessesAndResumesRecordedConversations() {
        XCTAssertEqual(
            AgentSessionReopener.decision(state: .starting, provider: .codex, conversationID: "conversation"),
            .reuseLiveProcess
        )
        XCTAssertEqual(
            AgentSessionReopener.decision(state: .ready, provider: .codex, conversationID: "conversation"),
            .reuseLiveProcess
        )
        XCTAssertEqual(
            AgentSessionReopener.decision(state: .running, provider: .codex, conversationID: "conversation"),
            .reuseLiveProcess
        )
        XCTAssertEqual(
            AgentSessionReopener.decision(state: .exited(0), provider: .codex, conversationID: "conversation"),
            .resume(provider: .codex, conversationID: "conversation")
        )
        XCTAssertEqual(
            AgentSessionReopener.decision(state: .failed("launch failed"), provider: .opencode, conversationID: "session"),
            .resume(provider: .opencode, conversationID: "session")
        )
        XCTAssertEqual(
            AgentSessionReopener.decision(state: .failed("launch failed"), provider: .codex, conversationID: nil),
            .startFresh(provider: .codex)
        )
    }

    func testProviderStateReasonsAreActionable() {
        XCTAssertTrue(AgentProcessState.starting.unavailableReason?.contains("starting") == true)
        XCTAssertTrue(AgentProcessState.running.unavailableReason?.contains("working") == true)
        XCTAssertTrue(AgentProcessState.exited(nil).unavailableReason?.contains("exited") == true)
        XCTAssertTrue(AgentProcessState.failed("no sandbox").unavailableReason?.contains("no sandbox") == true)
        XCTAssertNil(AgentProcessState.ready.unavailableReason)
    }
}
