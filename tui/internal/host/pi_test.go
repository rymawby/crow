package host

import (
	"crow/tui/internal/agents"
	"testing"
)

func TestPiIsDefaultAndCanBeConfigured(t *testing.T) {
	if got := AgentDefaultProvider(""); got != agents.ProviderID("pi") {
		t.Fatalf("default = %q", got)
	}
	if got, err := ValidateAgentProvider("pi"); err != nil || got != agents.ProviderID("pi") {
		t.Fatalf("configured = %q, %v", got, err)
	}
	if got := AgentDefaultProvider(agents.ProviderCodex); got != agents.ProviderCodex {
		t.Fatalf("explicit default changed: %q", got)
	}
}
