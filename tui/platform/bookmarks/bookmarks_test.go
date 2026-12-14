package bookmarks

import (
	"errors"
	"strings"
	"testing"
)

type fakeRunner struct {
	output string
	err    error
	calls  []string
}

func (f *fakeRunner) Run(name string, args []string) (string, error) {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	return f.output, f.err
}

func TestNoResolverWithoutExplicitConfiguration(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		if got := FromEnv(goos, func(string) string { return "" }); got != nil {
			t.Errorf("%s resolver = %#v, want nil", goos, got)
		}
	}
	if got := FromEnv("linux", func(string) string { return "/opt/resolver" }); got != nil {
		t.Errorf("linux resolver = %#v, want nil", got)
	}
}

func TestHelperResolvesBookmarkData(t *testing.T) {
	runner := &fakeRunner{output: "/Users/me/moved.pdf\n"}
	resolver := newHelper("/opt/CrowBookmarkResolver", runner)
	path, err := resolver.ResolveBookmark("Ym9va21hcms=")
	if err != nil || path != "/Users/me/moved.pdf" {
		t.Fatalf("resolve = %q, %v", path, err)
	}
	if len(runner.calls) != 1 || !strings.Contains(runner.calls[0], "Ym9va21hcms=") {
		t.Errorf("calls = %v", runner.calls)
	}
}

func TestHelperErrorsKeepRelinkGuidance(t *testing.T) {
	runner := &fakeRunner{err: errors.New("bookmark is stale")}
	_, err := newHelper("/opt/CrowBookmarkResolver", runner).ResolveBookmark("Ym9va21hcms=")
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "relink") {
		t.Errorf("error = %v", err)
	}
}
