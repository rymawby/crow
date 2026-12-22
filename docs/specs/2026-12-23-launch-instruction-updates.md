# Feature: Launch instruction updates for spec drafts and role identity

Status: implemented (launch-prompt/unit verification; no live provider execution performed)

Date: 2026-12-23

Related: [Product spec](../../SPEC.md) §16; [agent board skill and lifecycle](2026-12-18-agent-board-skills.md); [board orchestration, role models and Enter-to-reconnect](2026-12-22-board-orchestration.md); [ADR 030](../adr/030-agent-board-skill-and-lifecycle.md); [ADR 035](../adr/035-board-orchestration-roles-and-merge.md).

## Problem and outcome

A Crow-launched agent receives an embedded `crow-board` skill and launch context. The launch instructions need to make durable spec work observable in the attached card note, keep the repository's authoritative specification unambiguous, direct agents to newer canonical project instructions, and clearly distinguish the orchestration harness from the provider/model identity so an explicit per-run override can select Pi with `openai-codex`/`gpt-6.1-terra` without weakening role validation.

## Scope and constraints

- In scope:
  - Canonical embedded skill guidance and both normal and provisional launch prompts in `tui/internal/agentboard`.
  - Guidance for spec requests to write a substantive draft into an attached `CROW_CARD_NOTE` through guarded `crow card body`, identify/link the authoritative repository spec, and verify the guarded write before reporting completion.
  - Guidance to read the full canonical skill at `.agents/skills/crow-board/SKILL.md` when available and account for project instructions outside the repository, recognizing that the embedded skill is a launch snapshot.
  - Clarification that harness and provider/model are distinct identity fields, with an example explicit per-run override using harness `pi`, provider `openai-codex`, model `gpt-6.1-terra`, while preserving role checks and fail-closed behavior.
  - A feature spec and launch-prompt tests proving the guidance is present in normal and provisional prompts.
- Out of scope:
  - Changing role precedence, adapter execution, CLI flags, board/card data, or session behavior.
  - Rewriting the real source board/card note or launching live providers.
- Existing behavior and compatibility:
  - Existing launch context variables, normal/provisional prompt structure, canonical skill symlink and guarded write contracts remain unchanged.
  - Existing role checks, provenance reporting, run snapshots and fail-closed rules remain required.

## Behavior and acceptance criteria

- Given an agent receives a normal launch prompt for an attached card note, when it inspects the embedded skill, then the skill requires spec requests to put a substantive draft in `CROW_CARD_NOTE` using guarded `crow card body` with a reviewed revision rather than leaving it only in chat.
- Given a spec request, when the agent finishes, then it identifies and links the authoritative repository spec or card note, distinguishes document roles, verifies the guarded body write succeeded (exit status/re-read) before reporting completion, and reports limitations instead of claiming success on failure.
- Given a repository or environment with additional project instructions, when the embedded skill is a launch snapshot, then the agent reads `.agents/skills/crow-board/SKILL.md` when available, accounts for project instructions outside the repository such as `AGENTS.md`, and reports conflicts instead of silently letting the embedded copy override newer instructions.
- Given roles are resolved, then harness is described as a distinct identity field from provider/model, explicit per-run overrides may select harness `pi` with provider `openai-codex` and model `gpt-6.1-terra`, and actual harness/provider/model matching, provenance, run snapshots and fail-closed validation are preserved.
- Given normal and provisional launch prompts, then they embed the updated canonical skill so launch prompts include this guidance.

## Design and decisions

The canonical embedded skill remains `tui/internal/agentboard/SKILL.md`, symlinked from `.agents/skills/crow-board/SKILL.md`. `LaunchPrompt` and `ProvisionalLaunchPrompt` continue to embed the canonical skill text; no runtime schema, session host or role resolution changes are required. The feature spec is the repository contract; the source card note, when present in a live session, remains the user request/activity record.

## Test plan

- Red tests first in `tui/internal/agentboard/launch_instruction_skill_test.go`: assert required spec-draft, authoritative-spec, write-verification, canonical-skill/external-instruction and harness/provider/model phrases in `Skill()`, `LaunchPrompt(...)` and `ProvisionalLaunchPrompt(...)`.
- Isolation: no real notes, board or workspace; tests use package-local strings and empty/temporary paths. No provider is launched.

## Evidence and remaining work

- Red test observed first: `cd tui && go test ./internal/agentboard -run TestLaunchInstructionsCoverSpecDraftsAuthoritativeSpecsSkillAndRoles -count=1` failed because the canonical skill lacked the substantive-draft/`CROW_CARD_NOTE`/guarded `crow card body` wording, authoritative-repository-spec and verified-write guidance, `.agents/skills/crow-board/SKILL.md` launch-snapshot/external-instruction guidance, and distinct harness/provider/model plus explicit Pi `openai-codex`/`gpt-6.1-terra` override guidance in both normal and provisional prompts.
- After updating `tui/internal/agentboard/SKILL.md` (the symlink target for `.agents/skills/crow-board/SKILL.md`) and the `LaunchPrompt`/`ProvisionalLaunchPrompt` preambles in `tui/internal/agentboard/skill.go`, `go test ./internal/agentboard -count=1` passed including existing skill coverage and the new launch-instruction tests. Existing role precedence, validation, provenance, fail-closed and run-snapshot behavior in the skill and orchestration package was preserved; no role-resolution code changed.
- Final repository verification (run from `tui/` after all changes): `go test ./... -count=1`, `go test -race ./... -count=1`, `go vet ./...` and `go build -o ../build/crow-terminal ./cmd/crow` passed. Tests used package strings only and touched no real notes, board or workspace.
- Remaining: this change updates instructions and tests prompt embedding only; actual provider/model interpretation, authenticated `pi`/`openai-codex`/`gpt-6.1-terra` execution and real card-note writing were not exercised in this run.
