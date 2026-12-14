// Package bookmarks is the optional macOS bookmark helper adapter. Foundation
// security-scoped bookmarks cannot be decoded in Go, so resolution requires an
// explicitly configured helper. A nil resolver keeps paths and reports
// unresolved records instead of guessing.
package bookmarks

import (
	"fmt"
	"os/exec"
	"strings"

	"crow/tui/internal/linkage"
)

// Runner runs one command without a shell.
type Runner interface {
	Run(name string, args []string) (string, error)
}

// FromEnv returns a resolver only when CROW_BOOKMARK_RESOLVER names an
// executable. On Linux it always returns nil.
func FromEnv(goos string, getenv func(string) string) linkage.BookmarkResolver {
	if goos != "darwin" {
		return nil
	}
	path := strings.TrimSpace(getenv("CROW_BOOKMARK_RESOLVER"))
	if path == "" {
		return nil
	}
	return newHelper(path, execRunner{})
}

type helper struct {
	path   string
	runner Runner
}

func newHelper(path string, runner Runner) linkage.BookmarkResolver {
	return &helper{path: path, runner: runner}
}

func (h *helper) ResolveBookmark(data string) (string, error) {
	if strings.TrimSpace(data) == "" {
		return "", fmt.Errorf("the Linkage bookmark is empty; relink the entry with `crow link relink <id> --path <file>`")
	}
	output, err := h.runner.Run(h.path, []string{data})
	if err != nil {
		return "", fmt.Errorf("the macOS bookmark could not be resolved (%v); relink the entry with `crow link relink <id> --path <file>`", err)
	}
	path := strings.TrimSpace(output)
	if path == "" {
		return "", fmt.Errorf("the macOS bookmark resolver returned no path; relink the entry with `crow link relink <id> --path <file>`")
	}
	return path, nil
}

type execRunner struct{}

func (execRunner) Run(name string, args []string) (string, error) {
	output, err := exec.Command(name, args...).Output()
	return string(output), err
}
