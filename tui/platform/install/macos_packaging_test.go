//go:build darwin

package install

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// These checks launch a disposable, uniquely identified copy of the URL
// handler. They do not register a scheme, change the default handler, write a
// real workspace or touch the user's notes. They are opt-in because they need
// a GUI session and launch a temporary app:
//
//	CROW_PACKAGING_TESTS=1 go test ./platform/install -run MacOS -count=1 -v
const packagingOptIn = "CROW_PACKAGING_TESTS"

var (
	packagingRoot string
	urlHandlerApp string
)

func TestMain(m *testing.M) {
	code := 1
	if os.Getenv(packagingOptIn) == "1" {
		dir, err := os.MkdirTemp("", "crow-packaging-")
		if err != nil {
			fmt.Fprintln(os.Stderr, "packaging fixture:", err)
			os.Exit(1)
		}
		packagingRoot = dir
		urlHandlerApp = filepath.Join(dir, "Crow URL Handler.app")
		root := repoRootForMain()
		bash, err := exec.LookPath("bash")
		if err != nil {
			fmt.Fprintln(os.Stderr, "packaging fixture: bash:", err)
		} else {
			cmd := exec.Command(bash, filepath.Join(root, "scripts", "install-macos-url-handler.sh"))
			cmd.Env = append(os.Environ(), "CROW_URL_HANDLER_OUT="+urlHandlerApp)
			if output, err := cmd.CombinedOutput(); err != nil {
				fmt.Fprintf(os.Stderr, "packaging fixture: build handler: %v\n%s", err, output)
			} else {
				code = m.Run()
			}
		}
		os.RemoveAll(dir)
		os.Exit(code)
	}
	os.Exit(m.Run())
}

func repoRootForMain() string {
	wd, err := os.Getwd()
	if err != nil {
		return "."
	}
	return filepath.Clean(filepath.Join(wd, "..", "..", ".."))
}

func requirePackaging(t *testing.T) {
	t.Helper()
	if urlHandlerApp == "" {
		t.Skipf("set %s=1 to build and launch the disposable URL handler", packagingOptIn)
	}
}

func cloneHandler(t *testing.T, name string) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), name)
	if output, err := exec.Command("cp", "-R", urlHandlerApp, dst).CombinedOutput(); err != nil {
		t.Fatalf("copy handler: %v\n%s", err, output)
	}
	unique := fmt.Sprintf("app.crow.terminal.url-handler.test.%d", time.Now().UnixNano())
	plist := filepath.Join(dst, "Contents", "Info.plist")
	if output, err := exec.Command("plutil", "-replace", "CFBundleIdentifier", "-string", unique, plist).CombinedOutput(); err != nil {
		t.Fatalf("set test bundle id: %v\n%s", err, output)
	}
	return dst
}

func resign(t *testing.T, app string) {
	t.Helper()
	if output, err := exec.Command("codesign", "--force", "--deep", "--sign", "-", app).CombinedOutput(); err != nil {
		t.Fatalf("sign test app: %v\n%s", err, output)
	}
}

func installStubCLI(t *testing.T, app, logPath string, sleep time.Duration) {
	t.Helper()
	script := fmt.Sprintf(`#!/bin/bash
printf 'BEGIN\n' >> %q
for a in "$@"; do printf 'ARG:%%s\n' "$a" >> %q; done
sleep %s
/usr/bin/head -c 1048576 /dev/zero >&2
printf 'END\n' >> %q
exit 0
`, logPath, logPath, strconv.FormatFloat(sleep.Seconds(), 'f', 3, 64), logPath)
	if err := os.WriteFile(filepath.Join(app, "Contents", "MacOS", "crow"), []byte(script), 0o755); err != nil {
		t.Fatalf("write stub CLI: %v", err)
	}
	resign(t, app)
}

func waitFor(t *testing.T, timeout time.Duration, check func() bool, describe string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", describe)
}

func waitForFile(t *testing.T, path string, timeout time.Duration, check func(string) bool, describe string) string {
	t.Helper()
	var content string
	waitFor(t, timeout, func() bool {
		data, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		content = string(data)
		return check(content)
	}, describe)
	return content
}

func openApp(t *testing.T, app string, urls ...string) {
	t.Helper()
	args := append([]string{"-a", app}, urls...)
	if output, err := exec.Command("open", args...).CombinedOutput(); err != nil {
		t.Fatalf("open -a: %v\n%s", err, output)
	}
}

func handlerRunning(app string) bool {
	marker := filepath.Join(app, "Contents", "MacOS", "CrowURLHandler")
	return exec.Command("pgrep", "-f", marker).Run() == nil
}

func waitForHandlerExit(t *testing.T, app string) {
	t.Helper()
	waitFor(t, 10*time.Second, func() bool { return !handlerRunning(app) }, "the URL handler to exit")
}

func killAppProcesses(app string) {
	marker := filepath.Join(app, "Contents", "MacOS", "CrowURLHandler")
	output, err := exec.Command("pgrep", "-f", marker).Output()
	if err != nil {
		return
	}
	for _, field := range strings.Fields(string(output)) {
		if pid, err := strconv.Atoi(field); err == nil {
			if process, err := os.FindProcess(pid); err == nil {
				_ = process.Kill()
			}
		}
	}
}

// A launch with no URL is the installer's "open it once" registration step.
// It must not leave an invisible accessory process running forever.
func TestMacOSURLHandlerIdleLaunchExits(t *testing.T) {
	requirePackaging(t)
	app := cloneHandler(t, "Crow Idle Handler.app")
	defer killAppProcesses(app)

	handler := filepath.Join(app, "Contents", "MacOS", "CrowURLHandler")
	cmd := exec.Command(handler)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start handler: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("idle handler exited with an error: %v", err)
		}
	case <-time.After(12 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("the URL handler stayed running after an idle launch")
	}
}

// The bridge must pass the URL through unchanged and run only the portable
// CLI, never a SwiftUI app.
func TestMacOSURLHandlerForwardsExactURLsWithoutSwiftUI(t *testing.T) {
	requirePackaging(t)
	app := cloneHandler(t, "Crow Stub Handler.app")
	defer killAppProcesses(app)
	logPath := filepath.Join(t.TempDir(), "forward.log")
	installStubCLI(t, app, logPath, 2*time.Second)

	handler := filepath.Join(app, "Contents", "MacOS", "CrowURLHandler")
	linked := "crow://add-card?link=linkage%3A%2F%2Fopen%3Fid%3D53BAE4F1-3F1A-446A-85B3-865CB83DA928&title=Nested"
	plus := "crow://add-card?title=A+B%20C&requestId=plus-1"
	openApp(t, app, linked, plus)

	// While the stub is still running, inspect the handler's descendants.
	waitFor(t, 5*time.Second, func() bool {
		return processTreeHasChild(handler, "Contents/MacOS/crow")
	}, "the portable CLI to be the handler's child")
	for _, command := range processTree(handler) {
		if strings.Contains(command, "/Crow.app/Contents/MacOS/Crow") {
			t.Fatalf("a SwiftUI Crow process was launched: %s", command)
		}
	}

	content := waitForFile(t, logPath, 10*time.Second, func(s string) bool {
		return strings.Count(s, "END") == 2
	}, "both forwarded URLs to finish")
	for _, want := range []string{"ARG:" + linked, "ARG:" + plus} {
		if !strings.Contains(content, want) {
			t.Fatalf("the bridge changed the URL; missing %q in:\n%s", want, content)
		}
	}

	linkage, err := exec.Command("otool", "-L", handler).CombinedOutput()
	if err != nil {
		t.Fatalf("otool: %v\n%s", err, linkage)
	}
	if strings.Contains(string(linkage), "SwiftUI.framework") {
		t.Fatalf("the URL handler links SwiftUI:\n%s", linkage)
	}
	entries, err := os.ReadDir(filepath.Join(app, "Contents", "MacOS"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() == "Crow" {
			t.Fatal("the handler bundle contains the native Crow executable")
		}
	}
}

// The complete installed path: LaunchServices -> handler -> portable CLI with
// a disposable workspace. Capture and Linkage retries must be repeat-safe.
func TestMacOSURLHandlerRoutesCapturesAndLinkage(t *testing.T) {
	requirePackaging(t)
	app := cloneHandler(t, "Crow E2E Handler.app")
	defer killAppProcesses(app)

	home := t.TempDir()
	workspace := filepath.Join(home, "workspace.json")
	fakeBin := filepath.Join(home, "bin")
	if err := os.MkdirAll(fakeBin, 0o755); err != nil {
		t.Fatal(err)
	}
	opened := filepath.Join(home, "opened.log")
	if err := os.WriteFile(filepath.Join(fakeBin, "open"), []byte("#!/bin/sh\nprintf '%s\\n' \"$*\" >> "+strconv.Quote(opened)+"\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"pbcopy", "pbpaste"} {
		body := "#!/bin/sh\ncat >/dev/null\nexit 0\n"
		if name == "pbpaste" {
			body = "#!/bin/sh\nexit 0\n"
		}
		if err := os.WriteFile(filepath.Join(fakeBin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	cli := filepath.Join(home, "crow")
	data, err := os.ReadFile(filepath.Join(urlHandlerApp, "Contents", "MacOS", "crow"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cli, data, 0o755); err != nil {
		t.Fatal(err)
	}
	wrapper := fmt.Sprintf(`#!/bin/bash
export CROW_WORKSPACE_PATH=%q
export CROW_CAPTURE_STAGING=%q
export CROW_CAPTURE_ATTACHMENTS=%q
export PATH=%q:"$PATH"
exec %q "$@"
`, workspace, filepath.Join(home, "staging"), filepath.Join(home, "attachments"), fakeBin, cli)
	if err := os.WriteFile(filepath.Join(app, "Contents", "MacOS", "crow"), []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	resign(t, app)

	runCLI := func(args ...string) string {
		cmd := exec.Command(cli, args...)
		cmd.Env = append(os.Environ(), "CROW_WORKSPACE_PATH="+workspace)
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("crow %v: %v\n%s", args, err, output)
		}
		return string(output)
	}

	captureURL := "crow://add-card?title=Mac%20E2E&origin=URL&url=https%3A%2F%2Fexample.test%2Fmac&body=offline&requestId=mac-e2e-1"
	openApp(t, app, captureURL)
	waitFor(t, 10*time.Second, func() bool {
		var inbox struct {
			Active []struct {
				RequestID string `json:"requestID"`
			} `json:"active"`
		}
		if json.Unmarshal([]byte(runCLI("inbox", "list", "--json")), &inbox) != nil {
			return false
		}
		return len(inbox.Active) == 1 && inbox.Active[0].RequestID == "mac-e2e-1"
	}, "the first capture")
	waitForHandlerExit(t, app)
	openApp(t, app, captureURL)
	waitFor(t, 10*time.Second, func() bool {
		var inbox struct {
			Active []struct{} `json:"active"`
		}
		json.Unmarshal([]byte(runCLI("inbox", "list", "--json")), &inbox)
		return len(inbox.Active) == 1
	}, "the repeated capture to resolve to one Inbox row")

	storeURL := "linkage://store?url=https%3A%2F%2Fexample.test%2Fref&title=Mac%20Ref"
	openApp(t, app, storeURL)
	waitForHandlerExit(t, app)
	openApp(t, app, storeURL)
	var stored struct {
		Entries []struct {
			ID string `json:"id"`
		} `json:"entries"`
	}
	waitFor(t, 10*time.Second, func() bool {
		if json.Unmarshal([]byte(runCLI("link", "list", "--json")), &stored) != nil {
			return false
		}
		return len(stored.Entries) == 1
	}, "one repeat-safe Linkage entry")
	id := stored.Entries[0].ID

	openApp(t, app, "linkage://open?id="+id)
	waitForHandlerExit(t, app)
	openApp(t, app, "linkage://open?id="+id)
	waitForFile(t, opened, 10*time.Second, func(s string) bool {
		return strings.Count(s, "https://example.test/ref") == 2
	}, "both Linkage open requests")
	json.Unmarshal([]byte(runCLI("link", "list", "--json")), &stored)
	if len(stored.Entries) != 1 {
		t.Fatalf("opening a reference changed the history: %+v", stored.Entries)
	}
}

func processSnapshot() map[int]struct {
	parent  int
	command string
} {
	output, err := exec.Command("ps", "-axo", "pid=,ppid=,command=").Output()
	if err != nil {
		return nil
	}
	result := map[int]struct {
		parent  int
		command string
	}{}
	for _, line := range strings.Split(string(output), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 3 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		parent, err := strconv.Atoi(fields[1])
		if err != nil {
			continue
		}
		result[pid] = struct {
			parent  int
			command string
		}{parent: parent, command: strings.Join(fields[2:], " ")}
	}
	return result
}

func processTree(marker string) []string {
	snapshot := processSnapshot()
	rootPID := 0
	for pid, entry := range snapshot {
		if strings.Contains(entry.command, marker) {
			rootPID = pid
			break
		}
	}
	if rootPID == 0 {
		return nil
	}
	var commands []string
	queue := []int{rootPID}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		commands = append(commands, snapshot[current].command)
		for pid, entry := range snapshot {
			if entry.parent == current {
				queue = append(queue, pid)
			}
		}
	}
	return commands
}

func processTreeHasChild(marker, child string) bool {
	for _, command := range processTree(marker) {
		if strings.Contains(command, child) {
			return true
		}
	}
	return false
}
