package ui

import (
	"os/exec"
	"path/filepath"
)

// systemOpener is the device-local adapter used only for an explicit open
// action. It never runs automatically and never uses a shell.
type systemOpener struct{ goos string }

func (o systemOpener) command() string {
	if o.goos == "darwin" {
		return "open"
	}
	return "xdg-open"
}

func (o systemOpener) OpenPath(path string) error {
	return exec.Command(o.command(), path).Run()
}

func (o systemOpener) OpenURL(rawURL string) error {
	return exec.Command(o.command(), rawURL).Run()
}

// RevealPath asks the platform file manager to select the exact file.
func (o systemOpener) RevealPath(path string) error {
	if o.goos == "darwin" {
		return exec.Command("open", "-R", path).Run()
	}
	return exec.Command("xdg-open", filepath.Dir(path)).Run()
}
