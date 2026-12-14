// Package clipboard is Crow's device-local text clipboard adapter. It never
// reads or writes the clipboard unless an explicit user action asks for it.
package clipboard

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

var ErrUnavailable = errors.New("no system clipboard tool was found; install wl-clipboard or xclip")

// Runner runs one command without a shell. Tests inject a recorder.
type Runner interface {
	LookPath(name string) (string, error)
	Run(name string, args []string, stdin string) (string, error)
}

// System uses the platform clipboard utilities.
type System struct {
	goos   string
	runner Runner
}

// New returns an adapter for the current platform.
func New(goos string) *System {
	return &System{goos: goos}
}

// NewWithRunner allows tests and embedders to supply commands.
func NewWithRunner(goos string, runner Runner) *System {
	return &System{goos: goos, runner: runner}
}

func (s *System) ReadText() (string, error) {
	runner := s.effectiveRunner()
	name, args, err := s.readCommand(runner)
	if err != nil {
		return "", err
	}
	text, err := runner.Run(name, args, "")
	if err != nil {
		return "", fmt.Errorf("read the clipboard with %s: %w", name, err)
	}
	return text, nil
}

func (s *System) WriteText(text string) error {
	runner := s.effectiveRunner()
	name, args, err := s.writeCommand(runner)
	if err != nil {
		return err
	}
	if _, err := runner.Run(name, args, text); err != nil {
		return fmt.Errorf("write the clipboard with %s: %w", name, err)
	}
	return nil
}

func (s *System) effectiveRunner() Runner {
	if s.runner != nil {
		return s.runner
	}
	return execRunner{}
}

func (s *System) readCommand(runner Runner) (string, []string, error) {
	if s.goos == "darwin" {
		return requireTool(runner, "pbpaste", nil)
	}
	if _, err := runner.LookPath("wl-paste"); err == nil {
		if _, err := runner.LookPath("wl-copy"); err == nil {
			return "wl-paste", []string{"--no-newline"}, nil
		}
	}
	if _, err := runner.LookPath("xclip"); err == nil {
		return "xclip", []string{"-selection", "clipboard", "-o"}, nil
	}
	if _, err := runner.LookPath("xsel"); err == nil {
		return "xsel", []string{"--clipboard", "--output"}, nil
	}
	return "", nil, ErrUnavailable
}

func (s *System) writeCommand(runner Runner) (string, []string, error) {
	if s.goos == "darwin" {
		return requireTool(runner, "pbcopy", nil)
	}
	if _, err := runner.LookPath("wl-copy"); err == nil {
		if _, err := runner.LookPath("wl-paste"); err == nil {
			return "wl-copy", nil, nil
		}
	}
	if _, err := runner.LookPath("xclip"); err == nil {
		return "xclip", []string{"-selection", "clipboard", "-i"}, nil
	}
	if _, err := runner.LookPath("xsel"); err == nil {
		return "xsel", []string{"--clipboard", "--input"}, nil
	}
	return "", nil, ErrUnavailable
}

func requireTool(runner Runner, name string, args []string) (string, []string, error) {
	if _, err := runner.LookPath(name); err != nil {
		return "", nil, ErrUnavailable
	}
	return name, args, nil
}

type execRunner struct{}

func (execRunner) LookPath(name string) (string, error) {
	return exec.LookPath(name)
}

func (execRunner) Run(name string, args []string, stdin string) (string, error) {
	command := exec.Command(name, args...)
	if stdin != "" {
		command.Stdin = strings.NewReader(stdin)
	}
	output, err := command.CombinedOutput()
	if err != nil {
		return string(output), fmt.Errorf("%s: %s", err.Error(), strings.TrimSpace(string(output)))
	}
	return string(output), nil
}
