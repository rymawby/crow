package sessions

import (
	"crow/tui/internal/agents"
	"strings"
	"testing"
)

func TestPiLaunchCarriesSessionID(t *testing.T) {
	launch := defaultAgentLauncher(agents.ProviderID("pi"), "crow-123", false, "/notes/card.md", "/project", false)
	if launch.Executable != "pi" || strings.Join(launch.Args, "|") != "--session-id|crow-123" {
		t.Fatalf("unexpected launch: %s %v", launch.Executable, launch.Args)
	}
}

func TestPiResumeDoesNotSubmitContextAgain(t *testing.T) {
	launch := defaultAgentLauncher(agents.ProviderPi, "crow-123", true, "/notes/card.md", "/project", false)
	if launch.Executable != "pi" || strings.Join(launch.Args, "|") != "--session|crow-123" {
		t.Fatalf("resume = %s %v", launch.Executable, launch.Args)
	}
}

func TestPiResetKeepsDistinctTranscriptWithoutClaimingResume(t *testing.T) {
	server, starter, note, dir := testHost(t)
	key := NoteKey(note)
	opened := server.Handle(Request{Op: "open-agent", Key: key, NotePath: note, WorkingFolder: dir, Provider: agents.ProviderPi})
	if opened.Error != "" {
		t.Fatal(opened.Error)
	}
	first := opened.Snapshot.Sessions[0].ConversationID
	if first == "" || starter.launch(1).Executable != "pi" || !strings.Contains(strings.Join(starter.launch(1).Args, " "), "crow-board") {
		t.Fatalf("Pi did not start with an ID: %q", first)
	}
	reset := server.Handle(Request{Op: "reset-agent", Key: key})
	if reset.Error != "" {
		t.Fatal(reset.Error)
	}
	view := reset.Snapshot.Sessions[0]
	if view.ConversationID == "" || view.ConversationID == first || len(view.History) != 1 || view.History[0].ConversationID != first || view.History[0].Restorable {
		t.Fatalf("unexpected Pi history: %+v", view)
	}
}

func TestReopenPreservesLiveProviderWhenDefaultChanges(t *testing.T) {
	server, starter, note, dir := testHost(t)
	key := NoteKey(note)
	first := server.Handle(Request{Op: "open-agent", Key: key, NotePath: note, WorkingFolder: dir, Provider: agents.ProviderCodex})
	if first.Error != "" {
		t.Fatal(first.Error)
	}
	server.executable = func(name string) bool { return name != "pi" }
	reopened := server.Handle(Request{Op: "open-agent", Key: key, NotePath: note, WorkingFolder: dir, Provider: agents.ProviderPi})
	if reopened.Error != "" {
		t.Fatal(reopened.Error)
	}
	if starter.count() != 2 || reopened.Snapshot.Sessions[0].Provider != "codex" {
		t.Fatalf("reopen lost provider: %+v", reopened.Snapshot.Sessions[0])
	}
	reset := server.Handle(Request{Op: "reset-agent", Key: key})
	if reset.Error != "" || len(reset.Snapshot.Sessions[0].History) != 1 || reset.Snapshot.Sessions[0].History[0].Provider != "codex" {
		t.Fatalf("history: %+v", reset)
	}
}
