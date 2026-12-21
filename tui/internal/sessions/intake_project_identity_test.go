package sessions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crow/tui/internal/agents"
)

func TestProvisionalRetryCannotChangeBoardProjectOrWorkingFolder(t *testing.T) {
	server, starter, _, dir := testHost(t)
	first := filepath.Join(dir, "first")
	second := filepath.Join(dir, "second")
	for _, path := range []string{first, second} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	request := Request{Op: "open-provisional-agent", Key: "intake:identity", InitialPrompt: "Fix the bug", BoardPath: filepath.Join(dir, "Board.md"), Project: "First", WorkingFolder: first, Provider: agents.ProviderPi}
	if response := server.Handle(request); response.Error != "" {
		t.Fatal(response.Error)
	}
	for _, mutate := range []func(*Request){
		func(r *Request) { r.Project = "Second" },
		func(r *Request) { r.WorkingFolder = second },
		func(r *Request) { r.BoardPath = filepath.Join(dir, "Another.md") },
	} {
		retry := request
		mutate(&retry)
		if response := server.Handle(retry); !strings.Contains(strings.ToLower(response.Error), "different") {
			t.Fatalf("mismatched retry accepted: %+v, response: %+v", retry, response)
		}
	}
	if starter.count() != 1 {
		t.Fatalf("provider starts = %d, want one", starter.count())
	}
}
