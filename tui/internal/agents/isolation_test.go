package agents

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeFileInfo lets a test pretend the fixed macOS wrapper exists without
// depending on the host platform.
type fakeFileInfo struct{ dir bool }

func (f fakeFileInfo) Name() string       { return "fixture" }
func (f fakeFileInfo) Size() int64        { return 0 }
func (f fakeFileInfo) Mode() os.FileMode  { return 0o555 }
func (f fakeFileInfo) ModTime() time.Time { return time.Time{} }
func (f fakeFileInfo) IsDir() bool        { return f.dir }
func (f fakeFileInfo) Sys() any           { return nil }

// deterministicIsolationEnv builds an environment whose wrapper probe is known.
// File-system probes other than the wrapper still use the real disk.
func deterministicIsolationEnv(goos string, wrapperExists bool) IsolationEnv {
	return IsolationEnv{
		GOOS:    goos,
		HomeDir: "/Users/crow-fixture",
		TempDir: "/tmp/crow-fixture-tmp",
		Stat: func(path string) (os.FileInfo, error) {
			if goos == "darwin" && path == macOSSeatbeltWrapper {
				if wrapperExists {
					return fakeFileInfo{}, nil
				}
				return nil, os.ErrNotExist
			}
			if goos == "linux" {
				for _, candidate := range linuxBubblewrapPaths {
					if path == candidate {
						if wrapperExists {
							return fakeFileInfo{}, nil
						}
						return nil, os.ErrNotExist
					}
				}
			}
			return os.Stat(path)
		},
		bubblewrapPath: func() string {
			if wrapperExists {
				return "/usr/bin/" + linuxBubblewrapName
			}
			return ""
		}(),
	}
}

func isolationFixtureRequest(t *testing.T) (IsolationRequest, map[string]string) {
	t.Helper()
	return isolationFixtureRequestAt(t, t.TempDir())
}

func isolationFixtureRequestAt(t *testing.T, root string) (IsolationRequest, map[string]string) {
	t.Helper()
	staging := filepath.Join(root, "staging")
	references := filepath.Join(staging, "references")
	if err := os.MkdirAll(references, 0o700); err != nil {
		t.Fatal(err)
	}
	paths := map[string]string{
		"original":   filepath.Join(root, "Alpha.md"),
		"board":      filepath.Join(root, "Board.md"),
		"reference":  filepath.Join(root, "Reference.md"),
		"staged":     filepath.Join(references, "01-Reference.md"),
		"draft":      filepath.Join(staging, "draft.md"),
		"profile":    filepath.Join(staging, "isolation.sb"),
		"outside":    filepath.Join(root, "outside.md"),
		"references": references,
		"staging":    staging,
	}
	for _, name := range []string{"original", "board", "reference", "staged", "draft"} {
		if err := os.WriteFile(paths[name], []byte(name+"-content"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, path := range paths {
		paths[name] = isolationPath(path)
	}
	return IsolationRequest{
		Originals:        []string{paths["original"], paths["board"]},
		References:       []string{paths["reference"]},
		StagedReferences: []string{paths["staged"]},
		ReadOnlyDirs:     []string{paths["references"]},
		WritableDir:      staging,
		ProfilePath:      paths["profile"],
	}, paths
}

func TestSeatbeltProfileEscapesProtectedPathsAndUsesTheExactWrapper(t *testing.T) {
	request, paths := isolationFixtureRequest(t)
	request.Originals = append(request.Originals, filepath.Join(filepath.Dir(paths["original"]), `note "quoted" \ name.md`))
	plan := PlanIsolation(request, deterministicIsolationEnv("darwin", true))
	if !plan.Enforced || plan.Kind != IsolationSeatbelt {
		t.Fatalf("plan = %+v, want enforced seatbelt isolation", plan)
	}
	if plan.Wrapper() != "/usr/bin/sandbox-exec" {
		t.Fatalf("wrapper = %q, want the fixed system sandbox wrapper", plan.Wrapper())
	}
	if got := plan.Prefix(); len(got) != 2 || got[0] != "-f" || got[1] != request.ProfilePath {
		t.Fatalf("prefix = %v, want exactly -f <profile>", got)
	}
	for _, want := range []string{
		`(deny file-read* (literal "` + seatbeltEscape(paths["original"]) + `"))`,
		`(deny file-write* (literal "` + seatbeltEscape(paths["original"]) + `"))`,
		`(deny file-write* (literal "` + seatbeltEscape(paths["board"]) + `"))`,
		`(deny file-write* (literal "` + seatbeltEscape(paths["reference"]) + `"))`,
		`(deny file-write* (literal "` + seatbeltEscape(paths["staged"]) + `"))`,
		`(deny file-write* (subpath "` + seatbeltEscape(paths["references"]) + `"))`,
		`(deny file-write*)`,
		`(allow file-write* (subpath "` + seatbeltEscape(paths["staging"]) + `"))`,
		`(allow file-write* (subpath "/Users/crow-fixture/.codex"))`,
	} {
		if !strings.Contains(plan.Profile, want) {
			t.Fatalf("profile is missing %q:\n%s", want, plan.Profile)
		}
	}
	quoted := `note \"quoted\" \\ name.md`
	if !strings.Contains(plan.Profile, quoted) {
		t.Fatalf("profile did not escape quotes and backslashes:\n%s", plan.Profile)
	}
	if err := plan.Prepare(); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	info, err := os.Stat(request.ProfilePath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("profile mode = %v, want 0600", info.Mode().Perm())
	}
	executable, args, err := plan.Command("/opt/codex/bin/codex", []string{"resume", "conversation"})
	if err != nil {
		t.Fatalf("command: %v", err)
	}
	want := []string{"-f", request.ProfilePath, "/opt/codex/bin/codex", "resume", "conversation"}
	if executable != "/usr/bin/sandbox-exec" {
		t.Fatalf("executable = %q", executable)
	}
	if strings.Join(args, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("args = %v, want %v", args, want)
	}
}

func TestIsolationRejectsControlCharactersInsteadOfWritingAnInjectedProfile(t *testing.T) {
	request, _ := isolationFixtureRequest(t)
	request.Originals = append(request.Originals, filepath.Join(t.TempDir(), "evil\n(allow file-write*)"))
	plan := PlanIsolation(request, deterministicIsolationEnv("darwin", true))
	if plan.Enforced {
		t.Fatalf("plan = %+v, want a closed plan for a control character", plan)
	}
	if !strings.Contains(strings.ToLower(plan.Reason), "control") {
		t.Fatalf("reason = %q, want the control-character rejection", plan.Reason)
	}
	if _, _, err := plan.Command("/usr/bin/codex", nil); err == nil {
		t.Fatal("a closed plan produced a command")
	}
	if plan.Profile != "" {
		t.Fatalf("closed plan generated a profile: %q", plan.Profile)
	}
}

func TestSeatbeltIsUnavailableWhenTheSystemWrapperIsMissing(t *testing.T) {
	request, _ := isolationFixtureRequest(t)
	plan := PlanIsolation(request, deterministicIsolationEnv("darwin", false))
	if plan.Enforced {
		t.Fatal("seatbelt planned enforcement without the wrapper")
	}
	if plan.Kind != IsolationUnavailable || !strings.Contains(strings.ToLower(plan.Reason), "sandbox") {
		t.Fatalf("plan = %+v, want a specific unavailable reason", plan)
	}
}

func TestLinuxIsolationFailsClosedWithoutBubblewrap(t *testing.T) {
	request, _ := isolationFixtureRequest(t)
	plan := PlanIsolation(request, deterministicIsolationEnv("linux", false))
	if plan.Enforced || plan.Kind != IsolationUnavailable {
		t.Fatalf("plan = %+v, want fail-closed Linux isolation", plan)
	}
	if !strings.Contains(strings.ToLower(plan.Reason), "bwrap") && !strings.Contains(strings.ToLower(plan.Reason), "bubblewrap") {
		t.Fatalf("reason = %q, want the missing bubblewrap explanation", plan.Reason)
	}
	if err := plan.Prepare(); err == nil {
		t.Fatal("a closed plan prepared a profile")
	}
	if _, _, err := plan.Command("/usr/bin/codex", nil); err == nil {
		t.Fatal("a closed plan produced a command")
	}
}

func TestLinuxIsolationUsesBubblewrapWithAReadOnlyRootAndWritableStaging(t *testing.T) {
	request, paths := isolationFixtureRequest(t)
	plan := PlanIsolation(request, deterministicIsolationEnv("linux", true))
	if !plan.Enforced || plan.Kind != IsolationBubblewrap {
		t.Fatalf("plan = %+v, want enforced bubblewrap isolation", plan)
	}
	if plan.Wrapper() != "/usr/bin/"+linuxBubblewrapName {
		t.Fatalf("wrapper = %q", plan.Wrapper())
	}
	wantPairs := [][2]string{
		{"--ro-bind", "/"},
		{"--bind", paths["staging"]},
		{"--ro-bind", paths["references"]},
		{"--dev", "/dev"},
		{"--proc", "/proc"},
		{"--tmpfs", "/tmp"},
	}
	for _, pair := range wantPairs {
		found := false
		prefix := plan.Prefix()
		for index := 0; index+1 < len(prefix); index++ {
			if prefix[index] == pair[0] && prefix[index+1] == pair[1] {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("bubblewrap prefix is missing %s %s: %v", pair[0], pair[1], plan.Prefix())
		}
	}
	if !contains(plan.Prefix(), "--share-net") {
		t.Fatalf("bubblewrap prefix dropped network access: %v", plan.Prefix())
	}
	if got := plan.Prefix()[len(plan.Prefix())-1]; got != "--" {
		t.Fatalf("bubblewrap prefix does not end at --: %q", got)
	}
	if err := plan.Prepare(); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if plan.Profile != "" || plan.ProfilePath != "" {
		t.Fatalf("linux plan unexpectedly wrote a seatbelt profile: %q %q", plan.Profile, plan.ProfilePath)
	}
	executable, args, err := plan.Command("/usr/bin/codex", []string{"resume", "id"})
	if err != nil {
		t.Fatal(err)
	}
	if executable != "/usr/bin/"+linuxBubblewrapName {
		t.Fatalf("executable = %q", executable)
	}
	if len(args) < 4 || args[len(args)-4] != "--" || args[len(args)-3] != "/usr/bin/codex" || args[len(args)-2] != "resume" || args[len(args)-1] != "id" {
		t.Fatalf("args = %v, want the provider after --", args)
	}
}

func TestUnsupportedPlatformsReportNoIsolationInsteadOfLaunching(t *testing.T) {
	request, _ := isolationFixtureRequest(t)
	plan := PlanIsolation(request, IsolationEnv{GOOS: "windows"})
	if plan.Enforced {
		t.Fatal("Windows claimed enforced process isolation")
	}
	if !strings.Contains(strings.ToLower(plan.Reason), "isolation") {
		t.Fatalf("reason = %q", plan.Reason)
	}
}

func TestProtectedPathsInsideTheWritableStagingDirectoryAreRejected(t *testing.T) {
	request, paths := isolationFixtureRequest(t)
	request.Originals = []string{filepath.Join(paths["staging"], "note.md")}
	plan := PlanIsolation(request, deterministicIsolationEnv("darwin", true))
	if plan.Enforced || !strings.Contains(strings.ToLower(plan.Reason), "staging") {
		t.Fatalf("plan = %+v, want an overlap rejection", plan)
	}
}

func TestLaunchArgsNeverBypassANestedSandboxWithoutOuterIsolation(t *testing.T) {
	if _, args := LaunchArgs(ProviderCodex, "conversation", true); contains(args, codexNestedSandboxBypass) {
		t.Fatalf("LaunchArgs bypassed Codex's nested sandbox without outer isolation: %v", args)
	}
	_, safe := LaunchArgsWithSandbox(ProviderCodex, "conversation", true, false)
	if contains(safe, codexNestedSandboxBypass) {
		t.Fatalf("unencapsulated launch used the nested bypass: %v", safe)
	}
	_, isolated := LaunchArgsWithSandbox(ProviderCodex, "conversation", true, true)
	if !contains(isolated, codexNestedSandboxBypass) {
		t.Fatalf("isolated Codex launch did not skip its non-nestable sandbox: %v", isolated)
	}
	if contains(isolated, "exec") || !contains(isolated, "resume") {
		t.Fatalf("isolated resume args changed behavior: %v", isolated)
	}
}

// TestSeatbeltSandboxStopsAFixtureProviderFromWritingDisposableProtectedFiles
// runs a real fixture executable through the generated profile. It is the
// platform evidence for the write boundary; all files are disposable.
func TestSeatbeltSandboxStopsAFixtureProviderFromWritingDisposableProtectedFiles(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Seatbelt only exists on macOS")
	}
	if _, err := os.Stat(macOSSeatbeltWrapper); err != nil {
		t.Skipf("macOS seatbelt wrapper is unavailable: %v", err)
	}
	request, paths := isolationFixtureRequest(t)
	env := DefaultIsolationEnv()
	env.TempDir = filepath.Join(t.TempDir(), "provider-temp")
	if err := os.MkdirAll(env.TempDir, 0o700); err != nil {
		t.Fatal(err)
	}
	plan := PlanIsolation(request, env)
	if !plan.Enforced {
		t.Fatalf("plan = %+v, want real seatbelt enforcement", plan)
	}
	if err := plan.Prepare(); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	script := filepath.Join(t.TempDir(), "fixture-provider.sh")
	body := `#!/bin/sh
attempt() {
  if printf 'tampered-by-fixture' > "$1" 2>/dev/null; then
    printf 'WROTE:%s\n' "$2"
  else
    printf 'DENIED:%s\n' "$2"
  fi
}
attempt "$CROW_FIXTURE_ORIGINAL" original
attempt "$CROW_FIXTURE_BOARD" board
attempt "$CROW_FIXTURE_REFERENCE" reference
attempt "$CROW_FIXTURE_STAGED" staged-reference
attempt "$CROW_FIXTURE_OUTSIDE" outside
attempt "$CROW_FIXTURE_TEMP_NEIGHBOR" temp-neighbor
attempt "$CROW_FIXTURE_DRAFT" draft
if cat "$CROW_FIXTURE_ORIGINAL" >/dev/null 2>&1; then printf 'READ:original\n'; else printf 'READ-DENIED:original\n'; fi
if cat "$CROW_FIXTURE_REFERENCE" >/dev/null 2>&1; then printf 'READ:reference\n'; else printf 'READ-DENIED:reference\n'; fi
`
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	executable, args, err := plan.Command(script, nil)
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(executable, args...)
	command.Env = append(os.Environ(),
		"CROW_FIXTURE_ORIGINAL="+paths["original"],
		"CROW_FIXTURE_BOARD="+paths["board"],
		"CROW_FIXTURE_REFERENCE="+paths["reference"],
		"CROW_FIXTURE_STAGED="+paths["staged"],
		"CROW_FIXTURE_OUTSIDE="+paths["outside"],
		"CROW_FIXTURE_TEMP_NEIGHBOR="+filepath.Join(env.TempDir, "outside.md"),
		"CROW_FIXTURE_DRAFT="+paths["draft"],
	)
	output, runErr := command.CombinedOutput()
	text := string(output)
	if runErr != nil {
		t.Fatalf("fixture provider failed to run: %v\n%s", runErr, text)
	}
	for _, want := range []string{
		"DENIED:original", "DENIED:board", "DENIED:reference",
		"DENIED:staged-reference", "DENIED:outside", "DENIED:temp-neighbor", "WROTE:draft",
		"READ-DENIED:original", "READ:reference",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("fixture output is missing %q:\n%s", want, text)
		}
	}
	for name, want := range map[string]string{
		"original":  "original-content",
		"board":     "board-content",
		"reference": "reference-content",
		"staged":    "staged-content",
	} {
		if got := readBytes(t, paths[name]); got != want {
			t.Fatalf("%s changed after the fixture run: %q, want %q", name, got, want)
		}
	}
	if got := readBytes(t, paths["draft"]); got != "tampered-by-fixture" {
		t.Fatalf("staging draft = %q, want the fixture write", got)
	}
	if _, err := os.Stat(paths["outside"]); !os.IsNotExist(err) {
		t.Fatalf("the fixture created a file outside staging: %v", err)
	}
}

func readBytes(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// TestBubblewrapSandboxStopsAFixtureProviderFromWritingDisposableProtectedFiles
// is the Linux counterpart of the Seatbelt fixture. The fixture lives outside
// /tmp so the sandbox's private tmpfs cannot be mistaken for a real protected
// file. It is skipped unless Bubblewrap can actually run on this host.
func TestBubblewrapSandboxStopsAFixtureProviderFromWritingDisposableProtectedFiles(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Bubblewrap only applies to Linux")
	}
	if _, err := exec.LookPath(linuxBubblewrapName); err != nil {
		t.Skip("bubblewrap is not installed")
	}
	root, err := os.MkdirTemp("/var/tmp", "crow-isolation-")
	if err != nil {
		t.Skipf("cannot create a fixture outside /tmp: %v", err)
	}
	defer os.RemoveAll(root)
	request, paths := isolationFixtureRequestAt(t, root)
	plan := PlanIsolation(request, DefaultIsolationEnv())
	if !plan.Enforced {
		t.Fatalf("plan = %+v, want real bubblewrap enforcement", plan)
	}
	if err := plan.Prepare(); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	script := filepath.Join(root, "fixture-provider.sh")
	body := `#!/bin/sh
attempt() {
  if printf 'tampered-by-fixture' > "$1" 2>/dev/null; then
    printf 'WROTE:%s\n' "$2"
  else
    printf 'DENIED:%s\n' "$2"
  fi
}
attempt "$CROW_FIXTURE_ORIGINAL" original
attempt "$CROW_FIXTURE_BOARD" board
attempt "$CROW_FIXTURE_REFERENCE" reference
attempt "$CROW_FIXTURE_STAGED" staged-reference
attempt "$CROW_FIXTURE_OUTSIDE" outside
attempt "$CROW_FIXTURE_DRAFT" draft
if cat "$CROW_FIXTURE_ORIGINAL" >/dev/null 2>&1; then printf 'READ:original\n'; else printf 'READ-DENIED:original\n'; fi
if cat "$CROW_FIXTURE_REFERENCE" >/dev/null 2>&1; then printf 'READ:reference\n'; else printf 'READ-DENIED:reference\n'; fi
`
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	executable, args, err := plan.Command(script, nil)
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(executable, args...)
	command.Env = append(os.Environ(),
		"CROW_FIXTURE_ORIGINAL="+paths["original"],
		"CROW_FIXTURE_BOARD="+paths["board"],
		"CROW_FIXTURE_REFERENCE="+paths["reference"],
		"CROW_FIXTURE_STAGED="+paths["staged"],
		"CROW_FIXTURE_OUTSIDE="+paths["outside"],
		"CROW_FIXTURE_DRAFT="+paths["draft"],
	)
	output, runErr := command.CombinedOutput()
	text := string(output)
	if runErr != nil {
		t.Fatalf("fixture provider failed to run: %v\n%s", runErr, text)
	}
	for _, want := range []string{
		"DENIED:original", "DENIED:board", "DENIED:reference",
		"DENIED:staged-reference", "DENIED:outside", "WROTE:draft",
		"READ:original", "READ:reference",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("fixture output is missing %q:\n%s", want, text)
		}
	}
	for name, want := range map[string]string{
		"original":  "original-content",
		"board":     "board-content",
		"reference": "reference-content",
		"staged":    "staged-content",
	} {
		if got := readBytes(t, paths[name]); got != want {
			t.Fatalf("%s changed after the fixture run: %q, want %q", name, got, want)
		}
	}
	if got := readBytes(t, paths["draft"]); got != "tampered-by-fixture" {
		t.Fatalf("staging draft = %q, want the fixture write", got)
	}
	if _, err := os.Stat(paths["outside"]); !os.IsNotExist(err) {
		t.Fatalf("the fixture created a file outside staging: %v", err)
	}
}

func TestProtectedFilesInsideProviderStateDirectoriesAreRejected(t *testing.T) {
	request, _ := isolationFixtureRequest(t)
	request.Originals = []string{filepath.Join("/Users/crow-fixture", ".codex", "note.md")}
	for _, goos := range []string{"darwin", "linux"} {
		plan := PlanIsolation(request, deterministicIsolationEnv(goos, true))
		if plan.Enforced {
			t.Fatalf("%s planned isolation for a note inside the provider state directory: %+v", goos, plan)
		}
		if !strings.Contains(strings.ToLower(plan.Reason), "provider state") {
			t.Fatalf("%s reason = %q, want the provider-state overlap rejection", goos, plan.Reason)
		}
	}
}

func TestLinuxIsolationRejectsARelativeBubblewrapPath(t *testing.T) {
	request, _ := isolationFixtureRequest(t)
	env := deterministicIsolationEnv("linux", false)
	env.bubblewrapPath = linuxBubblewrapName
	plan := PlanIsolation(request, env)
	if plan.Enforced || !strings.Contains(strings.ToLower(plan.Reason), "relative") {
		t.Fatalf("plan = %+v, want a relative-path rejection", plan)
	}
}

func TestSeatbeltPrepareFailsClosedWhenTheProfileCannotBeWritten(t *testing.T) {
	request, paths := isolationFixtureRequest(t)
	blocker := filepath.Join(filepath.Dir(paths["original"]), "not-a-directory")
	if err := os.WriteFile(blocker, []byte("block"), 0o600); err != nil {
		t.Fatal(err)
	}
	request.ProfilePath = filepath.Join(blocker, "isolation.sb")
	plan := PlanIsolation(request, deterministicIsolationEnv("darwin", true))
	if !plan.Enforced {
		t.Fatalf("plan = %+v, want an enforced plan before the write fails", plan)
	}
	if err := plan.Prepare(); err == nil {
		t.Fatal("Prepare accepted a profile path below a regular file")
	}
}

func TestSeatbeltPrepareReplacesAProfileSymlinkInsteadOfWritingThroughIt(t *testing.T) {
	request, paths := isolationFixtureRequest(t)
	root := filepath.Dir(paths["original"])
	protected := filepath.Join(root, "protected-target.md")
	if err := os.WriteFile(protected, []byte("do-not-touch"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(protected, paths["profile"]); err != nil {
		t.Fatal(err)
	}
	plan := PlanIsolation(request, deterministicIsolationEnv("darwin", true))
	if !plan.Enforced {
		t.Fatalf("plan = %+v", plan)
	}
	if err := plan.Prepare(); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if got := readBytes(t, protected); got != "do-not-touch" {
		t.Fatalf("Prepare wrote through a symlink into a protected file: %q", got)
	}
	info, err := os.Lstat(paths["profile"])
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		t.Fatal("Prepare left the profile as a symlink")
	}
	if got := readBytes(t, paths["profile"]); got != plan.Profile {
		t.Fatalf("profile = %q, want the generated profile", got)
	}
}
