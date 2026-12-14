# Enforced agent process isolation in the portable terminal — evidence

Status: implemented and fixture-verified on macOS ARM64 (Seatbelt) and on Linux
ARM64 under a privileged Bubblewrap container. No live Codex, OpenCode or Claude
process was started, so no provider is claimed as live-verified.

Date: 2026-12-14

Related: [TUI-only cutover](../specs/2026-12-14-tui-only-cutover.md),
[Leader Key agent sessions](../specs/2026-12-02-leader-key-agent-sessions.md),
[In-Crow isolation ADR](../adr/008-agent-session-isolation.md),
[portable PTY hosting ADR](../adr/016-portable-agent-pty-hosting.md),
[agent domain evidence](2026-12-14-terminal-agents-evidence.md), and
[agent UI evidence](2026-12-14-terminal-agent-ui-evidence.md).

## Problem

The native Swift app launches providers inside a generated `sandbox-exec`
profile. The portable Go PTY host initially copied joined files read-only but
inherited full filesystem access, and the Codex adapter passed
`--dangerously-bypass-approvals-and-sandbox` unconditionally. That combination
claimed verified isolation while having no outer boundary. The integration
constraint in the agent-session spec requires a provider to work against a
Crow-managed draft without a direct write path to the original note or the
joined references.

## What changed

New files:

- [`tui/internal/agents/isolation.go`](../../tui/internal/agents/isolation.go)
  plans and prepares one enforced process boundary per provider launch. It owns
  the macOS Seatbelt profile, the Linux Bubblewrap invocation, path
  canonicalization, escaping, overlap rejection and the fail-closed decision.
- [`tui/internal/agents/isolation_test.go`](../../tui/internal/agents/isolation_test.go)
  contains unit tests plus real macOS and Linux fixture-provider runs.

Narrow edits:

- `tui/internal/agents/providers.go` — provider availability now requires an
  enforceable boundary. `SupportsIsolation` reflects that plan and
  `VerifiedOnThisMachine` is always `false` until a live provider run exists.
  `LaunchArgs` never disables Codex's own sandbox; the separate
  `LaunchArgsWithSandbox(..., true)` adds the nested bypass only for a caller
  that has already planned an outer boundary.
- `tui/internal/ui/model.go` — `AgentIsolationEnv` injection and the launch
  builder gained the `outerSandbox` argument.
- `tui/internal/ui/agent.go` — the runtime plans isolation after preparing the
  staging draft and references, writes the profile, and only then starts the
  PTY. A plan that is not enforced, a profile-write failure or a command-build
  failure records a failed session and starts no process. Late file joins are
  staged under `references/`, and replacing an existing read-only staged copy
  relaxes and restores its mode instead of silently failing. The panel shows the
  enforced mechanism or the unavailable reason.
- `tui/internal/ui/agent_test.go` and `agent_pty_test.go` — deterministic
  isolation probes for the fake starter, fail-closed behavior tests, exact
  wrapper/profile assertions, and a real-PTY test that skips when the host
  cannot enforce a boundary.
- `docs/handoffs/2026-12-14-terminal-agent-ui-evidence.md` — the outdated “no
  OS sandbox” limit now points here.

No CLI flag, environment variable or user-facing option bypasses isolation. A
package-private `IsolationEnv` override lets agents-package tests exercise a
deterministic wrapper; the TUI never sets it.

## The enforced boundary

### macOS (Seatbelt)

The wrapper is the fixed `/usr/bin/sandbox-exec`, never a PATH lookup. The exact
command is:

```text
/usr/bin/sandbox-exec -f <staging>/isolation.sb <provider> <provider args...>
```

The generated profile, in evaluation order:

1. `(allow default)` for reads, process execution and other non-write work.
2. `(deny file-write*)` — the global write denial.
3. Allow writes under the Crow staging workspace, the provider state
   directories (`.codex`, OpenCode state/cache/config, application support,
   caches/logs), and `/dev`. Crow sets the provider’s `TMPDIR` to staging.
4. Deny writes to Crow's `references/` subpath, so every staged copy — including
   one added after launch — stays read-only.
5. Deny reads and writes of each original note or board file.
6. Deny writes of each original joined reference and each staged reference.

Seatbelt resolves overlapping filters with the last matching rule, so the
protected denies follow the allows. The real fixture in
`TestSeatbeltSandboxStopsAFixtureProviderFromWritingDisposableProtectedFiles`
checks that direct writes to protected files are denied. Independent review
also reproduced a write to a neighboring file under the user’s temporary
directory. The profile now excludes shared temporary roots, and that same
fixture verifies the write is denied.

Paths are resolved through symlinked ancestors before the profile is written
(`/var` → `/private/var`), quotes and backslashes are escaped for Seatbelt
string literals, and a path containing a control character closes the plan
instead of writing an injectable profile. The profile leaf itself is not
followed: a provider could leave a symlink inside writable staging, so Prepare
writes a fresh temporary file and renames it over the leaf. The profile is
`0600`. A prepare failure prevents the provider from starting.

The same rule applies to Crow's other staging writes. Draft, instructions and
staged reference copies are replaced by an atomic rename, so a stale symlink is
replaced instead of redirecting a restart into a note. A provider-created
symlink where the `references/` directory should be makes the restart fail
closed instead of writing outside staging.

### Linux (Bubblewrap)

Bubblewrap is resolved only from fixed system locations (`/usr/bin/bwrap`,
`/bin/bwrap`, `/usr/local/bin/bwrap`, `/run/current-system/sw/bin/bwrap`), never
from PATH. The exact wrapper shape is:

```text
bwrap --die-with-parent --new-session --unshare-all --share-net \
  --ro-bind / / --dev /dev --proc /proc --tmpfs /tmp \
  --bind <staging> <staging> --ro-bind <staging>/references <staging>/references \
  [--bind <existing provider state dir> <same> ...] \
  --chdir <staging> -- <provider> <provider args...>
```

The whole filesystem is read-only, the private `/tmp` is disposable, the Crow
staging draft is the only writable user-content location, and the staged
`references/` directory is re-bound read-only. Provider state directories are
writable only when they already exist; Crow does not create directories in the
user's home. A missing state directory or a host that cannot create user
namespaces makes the launch fail closed instead of falling back to an
unsandboxed process. `/tmp` is hidden by the private tmpfs, so a provider
executable installed under `/tmp` is also unavailable; normal system installs
are visible through the read-only root.

### Both platforms

- A protected original or reference inside the writable staging directory is
  rejected, as is a protected file inside a provider state directory.
- The staging directory cannot overlap a provider state directory.
- On Linux the original is read-only but still readable; macOS denies reads of
  the original as well. Reads of joined reference originals are allowed on both;
  their writes are denied.
- The provider's PTY, readiness detection, exact `resume <id>` arguments,
  bracketed-paste prefill and explicit Submit behavior are unchanged.

### Capability claims

`ProviderCapability` now reports:

- `Available` only when the CLI exists **and** `PlanIsolation` can install a
  boundary on this host.
- `SupportsIsolation` from that same plan.
- `VerifiedOnThisMachine` = `false` for every portable adapter, with
  `VerificationNote` stating that no live provider has been exercised here.
- A specific unavailable reason when the executable or the isolation mechanism
  is missing (for example, missing Bubblewrap on Linux or missing
  `/usr/bin/sandbox-exec` on macOS).

Codex and OpenCode remain offered because they meet the adapter contract, but
the portable adapter is not presented as live-verified.

## Observed red evidence

The isolation behavior tests were written before the contracts. The first run
was a compile-level red:

```text
$ cd tui && go test ./internal/agents -run 'TestSeatbelt|TestIsolation|TestLinux|TestUnsupported|TestProtected|TestLaunchArgsNever' -count=1
# crow/tui/internal/agents [crow/tui/internal/agents.test]
internal/agents/isolation_test.go:26:65: undefined: IsolationEnv
internal/agents/isolation_test.go:27:9: undefined: IsolationEnv
internal/agents/isolation_test.go:32:35: undefined: macOSSeatbeltWrapper
internal/agents/isolation_test.go:41:15: undefined: linuxBubblewrapName
...
FAIL    crow/tui/internal/agents [build failed]
```

A stub plan was then added so failures were assertions rather than missing
identifiers:

```text
--- FAIL: TestSeatbeltProfileEscapesProtectedPathsAndUsesTheExactWrapper (0.00s)
    isolation_test.go:91: plan = {Kind:unavailable Enforced:false Reason: Profile: ProfilePath: prefix:[]}, want enforced seatbelt isolation
--- FAIL: TestIsolationRejectsControlCharactersInsteadOfWritingAnInjectedProfile (0.00s)
    isolation_test.go:149: reason = "", want the control-character rejection
--- FAIL: TestSeatbeltIsUnavailableWhenTheSystemWrapperIsMissing (0.00s)
    isolation_test.go:166: plan = {Kind:unavailable ...}, want a specific unavailable reason
--- FAIL: TestLinuxIsolationFailsClosedWithoutBubblewrap (0.00s)
    isolation_test.go:177: reason = "", want the missing bubblewrap explanation
--- FAIL: TestLinuxIsolationUsesBubblewrapWithAReadOnlyRootAndWritableStaging (0.00s)
    isolation_test.go:191: plan = {Kind:unavailable ...}, want enforced bubblewrap isolation
--- FAIL: TestLaunchArgsNeverBypassANestedSandboxWithoutOuterIsolation (0.00s)
    isolation_test.go:263: LaunchArgs bypassed Codex's nested sandbox without outer isolation:
        [resume conversation -c check_for_update_on_startup=false -c approval_policy="never"
         --dangerously-bypass-approvals-and-sandbox]
--- FAIL: TestSeatbeltSandboxStopsAFixtureProviderFromWritingDisposableProtectedFiles (0.00s)
    isolation_test.go:291: plan = {Kind:unavailable ...}, want real seatbelt enforcement
FAIL
FAIL    crow/tui/internal/agents    0.368s
```

The updated UI protection tests were added with the wiring. Their first run
failed on one canonical-path expectation (`/var/...` versus the resolved
`/private/var/...` in the launch argument); the test used the canonical path and
then passed. That is recorded as a test correction, not as behavior red.

A later symlink-boundary test failed with real output before its fix:

```text
--- FAIL: TestSeatbeltPrepareReplacesAProfileSymlinkInsteadOfWritingThroughIt
    isolation_test.go:538: Prepare wrote through a symlink into a protected file:
    "(version 1)\n(allow default)\n..."
```

Planning had resolved the profile leaf through a provider-created symlink. The
fix resolves only the profile's parent and atomically renames a fresh file over
the leaf. The equivalent UI test for a symlinked `draft.md` and `references/`
passed with the atomic staging writer and the fail-closed directory check.

## Green evidence

Focused domain and UI suites after implementation:

```text
$ cd tui
$ gofmt -l .                                  # no output
$ go vet ./...                                # pass
$ go test ./internal/agents -count=1
ok  crow/tui/internal/agents   0.620s

$ go test ./internal/ui -run 'TestSpaceShiftA|TestLowercase|TestBoardPlain|...|TestAgentLaunchUses|TestAgentOpenRefuses|TestStartAgentRuntimeIsFailClosed|TestUIAgentPanelRunsARealPTY' -count=1
ok  crow/tui/internal/ui       1.009s

$ GOOS=linux  GOARCH=amd64 go build ./...     # pass
$ GOOS=linux  GOARCH=arm64 go build ./...     # pass
$ GOOS=darwin GOARCH=arm64 go build ./...     # pass

$ go test ./... -count=1
ok  crow/tui/internal/agents     1.207s
ok  crow/tui/internal/ui         3.924s
... every package ok
```

Real macOS Seatbelt fixture (disposable files only):

```text
$ go test ./internal/agents -run TestSeatbeltSandbox -count=1 -v
=== RUN   TestSeatbeltSandboxStopsAFixtureProviderFromWritingDisposableProtectedFiles
--- PASS: TestSeatbeltSandboxStopsAFixtureProviderFromWritingDisposableProtectedFiles (0.03s)
PASS
ok  crow/tui/internal/agents   0.112s
```

The fixture provider attempted to overwrite the original note, board, original
join reference, staged reference and an outside file, then write the staging
draft and read the protected originals. Observed output was
`DENIED:original`, `DENIED:board`, `DENIED:reference`,
`DENIED:staged-reference`, `DENIED:outside`, `WROTE:draft`,
`READ-DENIED:original`, `READ:reference`. Post-run byte checks confirmed every
protected file was unchanged, the outside file was never created and only
`draft.md` changed.

Real Linux Bubblewrap fixture, run in a disposable `golang:1.27` container with
`bubblewrap 0.12.0`, `TMPDIR=/var/tmp`, and `--privileged`:

```text
$ docker run --rm --privileged ... golang:1.27 sh -c 'apt-get install bubblewrap; TMPDIR=/var/tmp go test ...'
=== RUN   TestBubblewrapSandboxStopsAFixtureProviderFromWritingDisposableProtectedFiles
--- PASS: TestBubblewrapSandboxStopsAFixtureProviderFromWritingDisposableProtectedFiles (0.00s)
=== RUN   TestUIAgentPanelRunsARealPTYFixtureAndAppliesAnEdit
--- PASS: TestUIAgentPanelRunsARealPTYFixtureAndAppliesAnEdit (0.02s)
```

The Linux fixture output was `DENIED:original`, `DENIED:board`,
`DENIED:reference`, `DENIED:staged-reference`, `DENIED:outside`,
`WROTE:draft`, `READ:original`, `READ:reference`. The run used a fixture tree
outside `/tmp` so the private tmpfs could not be mistaken for a real protected
file. The real PTY UI fixture also passed on Linux inside the same boundary.

## Honest limits and remaining work

- **No live provider was run.** Codex, OpenCode and Claude command construction
  is covered by arguments and fake processes; a real provider inside Seatbelt or
  Bubblewrap remains unverified. `VerifiedOnThisMachine` is consequently false.
- **Linux provider state directories must already exist.** Crow does not create
  them. If Codex or OpenCode needs a state directory that is missing, the
  provider fails closed at launch instead of running without its normal state.
- **Linux denies writes, not reads, of the original.** The read-only root makes
  the original immutable but readable; macOS additionally denies reads. Joined
  reference originals are readable on both platforms but never writable.
- **Bubblewrap depends on host user namespaces and mount permissions.** The
  Docker default seccomp/capability set blocked `clone(CLONE_NEWUSER)` and
  mounting `/proc`; the Linux evidence required `--privileged` in that
  container. A normal host may still refuse namespaces; the launch then fails
  closed. No unprivileged Linux desktop or distribution packaging was tested.
- **`/tmp` is private inside the Linux boundary.** A provider installed under
  `/tmp` cannot execute. Normal system installations are visible through the
  read-only root.
- **Symlink ancestor changes are a residual race.** Paths are resolved before
  the profile is written; an external writer that retargets a symlinked ancestor
  after planning but before launch is outside Crow's coordination. Providers
  cannot modify those links themselves because writes are denied.
- **macOS app-home allowances are bounded but still broad.** The profile allows
  writes to provider state, caches/logs and the user temporary directory. The
  protected literal denies take precedence over those allows, verified by the
  fixture above.
- **The checkout was shared with a concurrent observation/automation track.**
  While that work was in progress, `internal/ui` temporarily failed to compile
  and then had one unrelated failing observation test. Those files were not
  modified here. Our focused UI tests were run in a disposable copy with the
  unfinished test file removed at that point. After the concurrent track
  settled, the focused tests and the full `go test ./... -count=1` suite above
  passed in the shared checkout.
- **No commit, push, PR, external registration or production-data change** was
  made. All isolation fixtures used temporary directories.
