// Package install tests the shell installers at the repository edge. They use
// disposable directory trees and fake desktop utilities, so no scheme, login
// item or user preference is changed.
package install

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate the test source")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

func copyExecutable(t *testing.T, source, target string) {
	t.Helper()
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatalf("read %s: %v", source, err)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatalf("create %s: %v", filepath.Dir(target), err)
	}
	if err := os.WriteFile(target, data, 0o755); err != nil {
		t.Fatalf("write %s: %v", target, err)
	}
}

func writeExecutable(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func symlinkTool(t *testing.T, binDir, name string) {
	t.Helper()
	target, err := exec.LookPath(name)
	if err != nil {
		t.Fatalf("find %s: %v", name, err)
	}
	if err := os.Symlink(target, filepath.Join(binDir, name)); err != nil {
		t.Fatalf("link %s: %v", name, err)
	}
}

func minimalPath(t *testing.T, names ...string) string {
	t.Helper()
	binDir := t.TempDir()
	for _, name := range names {
		symlinkTool(t, binDir, name)
	}
	return binDir
}

func runScript(t *testing.T, script string, env []string, args ...string) (string, error) {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatalf("find bash: %v", err)
	}
	cmd := exec.Command(bash, append([]string{script}, args...)...)
	cmd.Env = env
	output, runErr := cmd.CombinedOutput()
	return string(output), runErr
}

// The README tells users to build build/crow-terminal. The installer must find
// that documented output without an extra CROW_CLI setting.
func TestLinuxInstallerFindsDocumentedBuildOutput(t *testing.T) {
	root := repoRoot(t)
	tree := t.TempDir()
	copyExecutable(t, filepath.Join(root, "scripts", "install-linux-desktop.sh"), filepath.Join(tree, "scripts", "install-linux-desktop.sh"))
	copyExecutable(t, filepath.Join(root, "tui", "platform", "linux", "crow-url-handler.desktop.in"), filepath.Join(tree, "tui", "platform", "linux", "crow-url-handler.desktop.in"))
	writeExecutable(t, filepath.Join(tree, "build", "crow-terminal"), "#!/bin/sh\nexit 0\n")
	// A legacy build/crow must not win over the documented crow-terminal output.
	writeExecutable(t, filepath.Join(tree, "build", "crow"), "#!/bin/sh\nexit 0\n")

	output, err := runScript(t, filepath.Join(tree, "scripts", "install-linux-desktop.sh"), []string{
		"HOME=" + t.TempDir(),
		"PATH=" + minimalPath(t, "cat", "dirname"),
	})
	if err != nil {
		t.Fatalf("dry run failed: %v\n%s", err, output)
	}
	want := `Exec="` + filepath.Join(tree, "build", "crow-terminal") + `" handle-url %u`
	if !strings.Contains(output, want) {
		t.Fatalf("dry run did not select the documented build output\nwant: %s\ngot:\n%s", want, output)
	}
}

// A CLI path with spaces must stay one Exec argument, and both schemes must be
// selected explicitly.
func TestLinuxInstallerQuotesCLIAndRegistersBothSchemes(t *testing.T) {
	root := repoRoot(t)
	tree := t.TempDir()
	copyExecutable(t, filepath.Join(root, "scripts", "install-linux-desktop.sh"), filepath.Join(tree, "scripts", "install-linux-desktop.sh"))
	copyExecutable(t, filepath.Join(root, "tui", "platform", "linux", "crow-url-handler.desktop.in"), filepath.Join(tree, "tui", "platform", "linux", "crow-url-handler.desktop.in"))

	home := t.TempDir()
	dataHome := filepath.Join(home, "data")
	configHome := filepath.Join(home, "config")
	cli := filepath.Join(tree, "Crow Bin", "crow")
	writeExecutable(t, cli, "#!/bin/sh\nexit 0\n")

	binDir := minimalPath(t, "cat", "dirname", "mkdir", "chmod", "basename")
	mimeLog := filepath.Join(home, "xdg-mime.log")
	writeExecutable(t, filepath.Join(binDir, "xdg-mime"), "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \""+mimeLog+"\"\nexit 0\n")
	writeExecutable(t, filepath.Join(binDir, "update-desktop-database"), "#!/bin/sh\nexit 0\n")

	output, err := runScript(t, filepath.Join(tree, "scripts", "install-linux-desktop.sh"), []string{
		"HOME=" + home,
		"XDG_DATA_HOME=" + dataHome,
		"XDG_CONFIG_HOME=" + configHome,
		"CROW_CLI=" + cli,
		"PATH=" + binDir,
	}, "--install")
	if err != nil {
		t.Fatalf("install failed: %v\n%s", err, output)
	}

	entry, err := os.ReadFile(filepath.Join(dataHome, "applications", "crow-url-handler.desktop"))
	if err != nil {
		t.Fatalf("read desktop entry: %v", err)
	}
	want := `Exec="` + cli + `" handle-url %u`
	if !strings.Contains(string(entry), want) {
		t.Fatalf("desktop entry did not quote the CLI path\nwant: %s\ngot:\n%s", want, entry)
	}
	log, err := os.ReadFile(mimeLog)
	if err != nil {
		t.Fatalf("read xdg-mime log: %v", err)
	}
	for _, scheme := range []string{"x-scheme-handler/crow", "x-scheme-handler/linkage"} {
		if !strings.Contains(string(log), "default crow-url-handler.desktop "+scheme) {
			t.Fatalf("xdg-mime did not select %s\ngot:\n%s", scheme, log)
		}
	}
}

// Removing a login item must not need Xcode or Go; it only unloads and deletes
// one plist.
func TestLinkageAgentRemoveLoginItemNeedsNoToolchain(t *testing.T) {
	root := repoRoot(t)
	home := t.TempDir()
	binDir := minimalPath(t, "dirname", "rm")
	launchLog := filepath.Join(home, "launchctl.log")
	writeExecutable(t, filepath.Join(binDir, "launchctl"), "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \""+launchLog+"\"\nexit 0\n")
	loginItem := filepath.Join(home, "Library", "LaunchAgents", "app.crow.terminal.linkage-agent.plist")
	if err := os.MkdirAll(filepath.Dir(loginItem), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(loginItem, []byte("<plist/>"), 0o644); err != nil {
		t.Fatal(err)
	}

	output, err := runScript(t, filepath.Join(root, "scripts", "install-macos-linkage-agent.sh"), []string{
		"HOME=" + home,
		"PATH=" + binDir,
	}, "--remove-login-item")
	if err != nil {
		t.Fatalf("remove-login-item failed without a toolchain: %v\n%s", err, output)
	}
	log, err := os.ReadFile(launchLog)
	if err != nil {
		t.Fatalf("read launchctl log: %v", err)
	}
	if !strings.Contains(string(log), "bootout") {
		t.Fatalf("launchctl bootout was not attempted\ngot:\n%s", log)
	}
	if _, err := os.Stat(loginItem); !os.IsNotExist(err) {
		t.Fatalf("the login item plist was not removed: %v", err)
	}
}
