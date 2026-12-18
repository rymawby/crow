package agents

import (
	"path/filepath"
)

// ProviderID is one supported embedded terminal provider. A provider that has
// not met the shared contract is reported unavailable instead of silently
// falling back to another one.
type ProviderID string

const (
	ProviderPi       ProviderID = "pi"
	ProviderCodex    ProviderID = "codex"
	ProviderClaude   ProviderID = "claude"
	ProviderOpenCode ProviderID = "opencode"
)

func (p ProviderID) Title() string {
	switch p {
	case ProviderPi:
		return "Pi"
	case ProviderCodex:
		return "Codex"
	case ProviderClaude:
		return "Claude"
	case ProviderOpenCode:
		return "OpenCode"
	default:
		return string(p)
	}
}

func (p ProviderID) ExecutableName() string { return string(p) }

// portableProviderNote is deliberately visible in capability data so the TUI
// never presents the portable adapter as live-verified. Real evidence requires
// a provider run against disposable files on this machine.
const portableProviderNote = "The portable adapter has not been exercised with a live provider on this machine."

type ProviderCapability struct {
	Provider                 ProviderID
	Available                bool
	UnavailableReason        string
	SupportsEmbeddedTerminal bool
	SupportsEditablePrefill  bool
	SupportsSubmitDetection  bool
	SupportsExactResume      bool
	SupportsIsolation        bool
	VerifiedOnThisMachine    bool
	VerificationNote         string
}

// Capability reports provider availability from an injected executable check
// and this machine's isolation support. Codex and OpenCode meet the adapter
// contract; Claude stays unavailable until its adapter is verified.
func Capability(provider ProviderID, executableExists func(string) bool) ProviderCapability {
	return CapabilityIn(provider, executableExists, DefaultIsolationEnv())
}

// CapabilityIn is Capability with an injected host probe for tests and hosts.
func CapabilityIn(provider ProviderID, executableExists func(string) bool, env IsolationEnv) ProviderCapability {
	isolation := probeIsolation(env)
	capability := ProviderCapability{
		Provider:              provider,
		SupportsIsolation:     isolation.Enforced,
		VerifiedOnThisMachine: false,
	}
	installed := executableExists != nil && executableExists(provider.ExecutableName())
	if !installed {
		name := provider.Title()
		if provider == ProviderClaude {
			name = "Claude Code"
		}
		capability.UnavailableReason = name + " CLI is not installed."
		return capability
	}
	if !isolation.Enforced {
		capability.UnavailableReason = isolation.Reason
		return capability
	}
	switch provider {
	case ProviderCodex, ProviderOpenCode:
		capability.Available = true
		capability.SupportsEmbeddedTerminal = true
		capability.SupportsEditablePrefill = true
		capability.SupportsSubmitDetection = true
		capability.SupportsExactResume = true
		capability.VerificationNote = portableProviderNote
		return capability
	case ProviderPi:
		capability.UnavailableReason = "Pi is available in persistent sessions; the isolated draft adapter is not yet verified."
		return capability
	case ProviderClaude:
		capability.SupportsEmbeddedTerminal = true
		capability.SupportsEditablePrefill = true
		capability.SupportsSubmitDetection = true
		capability.SupportsExactResume = true
		capability.UnavailableReason = "The Claude Code adapter has not been verified on this machine."
		return capability
	default:
		capability.UnavailableReason = "The provider adapter is not supported."
		return capability
	}
}

func Capabilities(executableExists func(string) bool) []ProviderCapability {
	return CapabilitiesIn(executableExists, DefaultIsolationEnv())
}

// CapabilitiesIn reports every adapter with an injected host probe.
func CapabilitiesIn(executableExists func(string) bool, env IsolationEnv) []ProviderCapability {
	providers := []ProviderID{ProviderPi, ProviderCodex, ProviderClaude, ProviderOpenCode}
	result := make([]ProviderCapability, 0, len(providers))
	for _, provider := range providers {
		result = append(result, CapabilityIn(provider, executableExists, env))
	}
	return result
}

// probeIsolation asks the planner whether a representative launch can be
// enclosed without writing any files.
func probeIsolation(env IsolationEnv) Isolation {
	env = env.normalized()
	profile := ""
	if env.GOOS == "darwin" {
		profile = filepath.Join("/tmp", "crow-isolation-probe.sb")
	}
	return PlanIsolation(IsolationRequest{
		Originals:   []string{filepath.Join("/var", "empty", "crow-probe-note.md")},
		WritableDir: filepath.Join("/tmp", "crow-isolation-probe"),
		ProfilePath: profile,
	}, env)
}

// LaunchArgs returns the provider command with no prompt or submit argument and
// without disabling a provider's own sandbox. The prompt is delivered
// separately as an editable terminal paste.
func LaunchArgs(provider ProviderID, conversationID string, resume bool) (string, []string) {
	return LaunchArgsWithSandbox(provider, conversationID, resume, false)
}

// LaunchArgsWithSandbox returns the provider command. outerSandbox must be true
// only after Crow installed an enforced boundary; only then may Codex's
// non-nestable inner Seatbelt sandbox be disabled.
func LaunchArgsWithSandbox(provider ProviderID, conversationID string, resume bool, outerSandbox bool) (string, []string) {
	switch provider {
	case ProviderCodex:
		options := []string{
			"-c", "check_for_update_on_startup=false",
			"-c", `approval_policy="never"`,
		}
		if outerSandbox {
			options = append(options, codexNestedSandboxBypass)
		}
		if resume && conversationID != "" {
			return "codex", append([]string{"resume", conversationID}, options...)
		}
		return "codex", options
	case ProviderOpenCode:
		// --standalone keeps the private server inside Crow's outer sandbox.
		return "opencode", []string{"--session", conversationID, "--standalone", "--auto"}
	case ProviderClaude:
		if resume && conversationID != "" {
			return "claude", []string{"--resume", conversationID}
		}
		if conversationID != "" {
			return "claude", []string{"--session-id", conversationID}
		}
		return "claude", nil
	default:
		return string(provider), nil
	}
}
