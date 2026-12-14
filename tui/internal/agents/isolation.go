package agents

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// The macOS wrapper is a fixed system path. Never resolve it through PATH: a
// provider must not be able to influence which binary installs the boundary.
const macOSSeatbeltWrapper = "/usr/bin/sandbox-exec"

const linuxBubblewrapName = "bwrap"

// Bubblewrap is resolved from fixed system locations, never PATH: the process
// that installs the boundary must not be chosen by a provider or shell
// environment.
var linuxBubblewrapPaths = []string{
	"/usr/bin/bwrap",
	"/bin/bwrap",
	"/usr/local/bin/bwrap",
	"/run/current-system/sw/bin/bwrap",
}

// codexNestedSandboxBypass disables Codex's inner Seatbelt profile. It may only
// be added after Crow has installed an outer boundary, because Seatbelt cannot
// nest inside another Seatbelt profile on current macOS.
const codexNestedSandboxBypass = "--dangerously-bypass-approvals-and-sandbox"

// IsolationKind names the process boundary Crow enforces around a provider.
type IsolationKind string

const (
	IsolationUnavailable IsolationKind = "unavailable"
	IsolationSeatbelt    IsolationKind = "seatbelt"
	IsolationBubblewrap  IsolationKind = "bubblewrap"
)

// IsolationEnv is the host probe used to plan isolation. Tests inject it so a
// plan never depends on the developer's installed tools.
type IsolationEnv struct {
	GOOS string
	Stat func(string) (os.FileInfo, error)
	// bubblewrapPath is a package-private test override. Production leaves it
	// empty so PlanIsolation uses only the fixed trusted paths above.
	bubblewrapPath string
	HomeDir        string
	TempDir        string
}

// DefaultIsolationEnv probes the running machine.
func DefaultIsolationEnv() IsolationEnv {
	home, _ := os.UserHomeDir()
	return IsolationEnv{
		GOOS:    runtime.GOOS,
		Stat:    os.Stat,
		HomeDir: home,
		TempDir: os.TempDir(),
	}
}

func (e IsolationEnv) normalized() IsolationEnv {
	defaults := DefaultIsolationEnv()
	if e.GOOS == "" {
		e.GOOS = defaults.GOOS
	}
	if e.Stat == nil {
		e.Stat = defaults.Stat
	}
	if e.HomeDir == "" {
		e.HomeDir = defaults.HomeDir
	}
	if e.TempDir == "" {
		e.TempDir = defaults.TempDir
	}
	return e
}

// IsolationRequest describes the paths one provider launch must protect.
//
// Originals are the selected note or board file. References are the original
// joined files. StagedReferences are Crow's read-only copies. Only WritableDir
// (Crow's staging workspace) and the provider's own state directories are
// writable inside the boundary.
type IsolationRequest struct {
	Originals        []string
	References       []string
	StagedReferences []string
	ReadOnlyDirs     []string
	WritableDir      string
	ProfilePath      string
}

// Isolation is a planned process boundary. Enforced is false when this host
// cannot install one; callers must then refuse to start the provider.
type Isolation struct {
	Kind        IsolationKind
	Enforced    bool
	Reason      string
	Profile     string
	ProfilePath string

	prefix  []string
	wrapper string
}

// PlanIsolation decides whether the current host can enforce a boundary and
// prepares the exact wrapper invocation. It never writes anything; Prepare does
// the file work so a failed profile write cannot leave a claimed boundary.
func PlanIsolation(request IsolationRequest, env IsolationEnv) Isolation {
	env = env.normalized()
	request = canonicalIsolationRequest(request)

	if !filepath.IsAbs(request.WritableDir) {
		return closed("Crow could not determine the agent staging directory, so the provider was not started.")
	}
	for _, paths := range [][]string{request.Originals, request.References, append(append([]string{}, request.StagedReferences...), request.ReadOnlyDirs...)} {
		for _, path := range paths {
			if hasControlCharacters(path) {
				return closed("An agent path contains control characters, so Crow did not write a sandbox profile.")
			}
		}
	}
	if hasControlCharacters(request.WritableDir) || hasControlCharacters(request.ProfilePath) {
		return closed("The agent staging path contains control characters, so Crow did not start the provider.")
	}
	if hasControlCharacters(env.HomeDir) || hasControlCharacters(env.TempDir) {
		return closed("The home or temporary directory contains control characters, so Crow did not start the provider.")
	}
	if overlap, path := overlapsWritable(request.WritableDir, request.Originals, request.References); overlap {
		return closed("The protected file " + path + " is inside the agent staging directory, so Crow refused to start the provider.")
	}

	switch env.GOOS {
	case "darwin":
		return planSeatbelt(request, env)
	case "linux":
		return planBubblewrap(request, env)
	default:
		return closed(fmt.Sprintf("Crow cannot enforce process isolation for agent sessions on %s.", env.GOOS))
	}
}

func closed(reason string) Isolation {
	return Isolation{Kind: IsolationUnavailable, Reason: reason}
}

func indexed(paths []string) []string {
	seen := map[string]bool{}
	result := make([]string, 0, len(paths))
	for _, path := range paths {
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		result = append(result, path)
	}
	sort.Strings(result)
	return result
}

func canonicalIsolationRequest(request IsolationRequest) IsolationRequest {
	toPaths := func(values []string) []string {
		result := make([]string, 0, len(values))
		for _, value := range values {
			if value == "" {
				continue
			}
			result = append(result, isolationPath(value))
		}
		return indexed(result)
	}
	request.Originals = toPaths(request.Originals)
	request.References = toPaths(request.References)
	request.StagedReferences = toPaths(request.StagedReferences)
	request.ReadOnlyDirs = toPaths(request.ReadOnlyDirs)
	request.WritableDir = isolationPath(request.WritableDir)
	if request.ProfilePath != "" {
		// Resolve the parent only. The profile leaf is replaced atomically by
		// Prepare; following a stale provider-created symlink here would make
		// Crow write the profile through that link.
		request.ProfilePath = isolationPathKeepLeaf(request.ProfilePath)
	}
	return request
}

// isolationPath resolves symlinked ancestors even when the leaf does not exist
// yet, so a protected path cannot hide behind an unresolved /var or /tmp alias.
func isolationPath(value string) string {
	value = filepath.Clean(value)
	if resolved, err := filepath.EvalSymlinks(value); err == nil {
		return filepath.Clean(resolved)
	}
	parent := filepath.Dir(value)
	if parent == value {
		return value
	}
	return filepath.Join(isolationPath(parent), filepath.Base(value))
}

// isolationPathKeepLeaf resolves symlinked ancestors but leaves the final
// component untouched, for paths Crow is about to replace.
func isolationPathKeepLeaf(value string) string {
	value = filepath.Clean(value)
	return filepath.Join(isolationPath(filepath.Dir(value)), filepath.Base(value))
}

func hasControlCharacters(value string) bool {
	for _, character := range value {
		if character < 0x20 || character == 0x7f {
			return true
		}
	}
	return false
}

func nearbyPath(parent, child string) bool {
	parent = filepath.Clean(parent)
	child = filepath.Clean(child)
	if parent == child {
		return true
	}
	return strings.HasPrefix(child, parent+string(filepath.Separator))
}

func overlapsAny(parents []string, groups ...[]string) (bool, string) {
	for _, parent := range parents {
		if overlap, path := overlapsWritable(parent, groups...); overlap {
			return true, path
		}
	}
	return false, ""
}

func overlapsWritable(writable string, groups ...[]string) (bool, string) {
	if writable == "" {
		return false, ""
	}
	for _, group := range groups {
		for _, path := range group {
			if path == "" {
				continue
			}
			if nearbyPath(writable, path) || nearbyPath(path, writable) {
				return true, path
			}
		}
	}
	return false, ""
}

// providerStatePaths lists the provider-owned application directories that may
// receive writes. They are deliberately narrow: no provider gets the home
// directory, the workspace or the vault.
func providerStatePaths(home, goos string) []string {
	if strings.TrimSpace(home) == "" {
		return nil
	}
	relative := []string{
		".codex",
		".local/share/opencode",
		".local/state/opencode",
		".cache/opencode",
		".config/opencode",
	}
	if goos == "darwin" {
		relative = append(relative,
			"Library/Application Support/opencode",
			"Library/Caches",
			"Library/Logs",
		)
	}
	paths := make([]string, 0, len(relative))
	for _, suffix := range relative {
		paths = append(paths, isolationPath(filepath.Join(home, suffix)))
	}
	return paths
}

func seatbeltEscape(value string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value)
}

func seatbeltLiteral(value string) string {
	return `(literal "` + seatbeltEscape(value) + `")`
}

func seatbeltSubpath(value string) string {
	return `(subpath "` + seatbeltEscape(value) + `")`
}

func buildSeatbeltProfile(request IsolationRequest, env IsolationEnv) string {
	// Seatbelt resolves overlapping filters with the last matching rule, so the
	// broad write deny is followed by the narrow allows and then by the
	// protected literal/read-only denies. A protected file therefore stays
	// closed even when it lives under a writable cache or temporary root.
	rules := []string{"(version 1)", "(allow default)", "(deny file-write*)"}
	rules = append(rules, "(allow file-write* "+seatbeltSubpath(request.WritableDir)+")")
	allow := providerStatePaths(env.HomeDir, env.GOOS)
	allow = append(allow, "/dev")
	for _, path := range indexed(allow) {
		rules = append(rules, "(allow file-write* "+seatbeltSubpath(path)+")")
	}
	for _, directory := range request.ReadOnlyDirs {
		rules = append(rules, "(deny file-write* "+seatbeltSubpath(directory)+")")
	}
	for _, original := range request.Originals {
		rules = append(rules, "(deny file-write* "+seatbeltLiteral(original)+")")
		rules = append(rules, "(deny file-read* "+seatbeltLiteral(original)+")")
	}
	for _, reference := range request.References {
		rules = append(rules, "(deny file-write* "+seatbeltLiteral(reference)+")")
	}
	for _, staged := range request.StagedReferences {
		rules = append(rules, "(deny file-write* "+seatbeltLiteral(staged)+")")
	}
	return strings.Join(rules, "\n") + "\n"
}

func planSeatbelt(request IsolationRequest, env IsolationEnv) Isolation {
	if request.ProfilePath == "" {
		return closed("Crow could not choose a location for the macOS sandbox profile, so the provider was not started.")
	}
	if _, err := env.Stat(macOSSeatbeltWrapper); err != nil {
		return closed("The macOS sandbox-exec wrapper is unavailable, so Crow cannot isolate the provider on this machine.")
	}
	stateDirectories := providerStatePaths(env.HomeDir, env.GOOS)
	if overlap, path := overlapsWritable(request.WritableDir, stateDirectories); overlap {
		return closed("The agent staging directory overlaps the provider state directory " + path + ", so Crow refused to start the provider.")
	}
	if overlap, path := overlapsAny(stateDirectories, request.Originals, request.References); overlap {
		return closed("The protected file " + path + " is inside a provider state directory, so Crow refused to start the provider.")
	}
	return Isolation{
		Kind:        IsolationSeatbelt,
		Enforced:    true,
		Profile:     buildSeatbeltProfile(request, env),
		ProfilePath: request.ProfilePath,
		prefix:      []string{"-f", request.ProfilePath},
		wrapper:     macOSSeatbeltWrapper,
	}
}

func planBubblewrap(request IsolationRequest, env IsolationEnv) Isolation {
	wrapper := env.bubblewrapPath
	if wrapper == "" {
		for _, candidate := range linuxBubblewrapPaths {
			if info, err := env.Stat(candidate); err == nil && !info.IsDir() {
				wrapper = candidate
				break
			}
		}
	}
	if wrapper == "" {
		return closed("Bubblewrap (bwrap) is not installed, so Crow cannot enforce agent process isolation on Linux.")
	}
	if !filepath.IsAbs(wrapper) || hasControlCharacters(wrapper) {
		return closed("Bubblewrap was resolved to a relative or unsafe path, so Crow refused to install a process boundary.")
	}
	if info, err := env.Stat(wrapper); err != nil || info.IsDir() {
		return closed("The Bubblewrap (bwrap) wrapper is unavailable, so Crow cannot enforce agent process isolation on Linux.")
	}
	stateDirectories := providerStatePaths(env.HomeDir, env.GOOS)
	if overlap, path := overlapsWritable(request.WritableDir, stateDirectories); overlap {
		return closed("The agent staging directory overlaps the provider state directory " + path + ", so Crow refused to start the provider.")
	}
	if overlap, path := overlapsAny(stateDirectories, request.Originals, request.References); overlap {
		return closed("The protected file " + path + " is inside a provider state directory, so Crow refused to start the provider.")
	}

	prefix := []string{
		"--die-with-parent",
		"--new-session",
		"--unshare-all",
		"--share-net",
		"--ro-bind", "/", "/",
		"--dev", "/dev",
		"--proc", "/proc",
		"--tmpfs", "/tmp",
		"--bind", request.WritableDir, request.WritableDir,
	}
	for _, directory := range request.ReadOnlyDirs {
		prefix = append(prefix, "--ro-bind", directory, directory)
	}
	// Bind only provider state directories that already exist. Creating a
	// missing directory in the user's home is not Crow's decision, and a bind
	// mount point cannot be created below the read-only root. A provider whose
	// own state directory is missing fails closed at launch instead of running
	// outside the boundary.
	for _, directory := range stateDirectories {
		info, statErr := env.Stat(directory)
		if statErr == nil && info.IsDir() {
			prefix = append(prefix, "--bind", directory, directory)
		}
	}
	prefix = append(prefix, "--chdir", request.WritableDir, "--")
	return Isolation{
		Kind:     IsolationBubblewrap,
		Enforced: true,
		prefix:   prefix,
		wrapper:  wrapper,
	}
}

// Wrapper reports the exact wrapper executable, or "" when unavailable.
func (i Isolation) Wrapper() string {
	if !i.Enforced {
		return ""
	}
	return i.wrapper
}

// Prefix returns a copy of the wrapper arguments that precede the provider
// executable.
func (i Isolation) Prefix() []string {
	return append([]string(nil), i.prefix...)
}

// Command returns the exact wrapper invocation for one provider command.
func (i Isolation) Command(executable string, args []string) (string, []string, error) {
	if !i.Enforced {
		reason := i.Reason
		if reason == "" {
			reason = "Crow did not establish process isolation."
		}
		return "", nil, errors.New(reason)
	}
	if strings.TrimSpace(executable) == "" {
		return "", nil, errors.New("the provider executable is empty")
	}
	if i.Kind == IsolationSeatbelt && (i.ProfilePath == "" || i.Profile == "") {
		return "", nil, errors.New("the macOS sandbox profile is missing")
	}
	wrapper := i.Wrapper()
	if wrapper == "" {
		return "", nil, errors.New("the isolation wrapper is unavailable")
	}
	command := append([]string{}, i.prefix...)
	command = append(command, executable)
	command = append(command, args...)
	return wrapper, command, nil
}

// Prepare writes the generated profile. It is the only filesystem step;
// callers must refuse to launch if it fails.
func (i Isolation) Prepare() error {
	if !i.Enforced {
		reason := i.Reason
		if reason == "" {
			reason = "Crow did not establish process isolation."
		}
		return errors.New(reason)
	}
	switch i.Kind {
	case IsolationSeatbelt:
		if i.Profile == "" || i.ProfilePath == "" {
			return errors.New("the macOS sandbox profile is missing")
		}
		directory := filepath.Dir(i.ProfilePath)
		if err := os.MkdirAll(directory, 0o700); err != nil {
			return err
		}
		info, err := os.Lstat(directory)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return errors.New("the sandbox profile directory is not a real directory")
		}
		// Replace the target atomically. A stale profile path could be a
		// symlink left inside Crow's writable staging directory; renaming over
		// it replaces the link instead of truncating its target.
		temp, err := os.CreateTemp(directory, ".crow-isolation-*.sb")
		if err != nil {
			return err
		}
		tempName := temp.Name()
		remove := func() { _ = os.Remove(tempName) }
		if _, err := temp.WriteString(i.Profile); err != nil {
			_ = temp.Close()
			remove()
			return err
		}
		if err := temp.Chmod(0o600); err != nil {
			_ = temp.Close()
			remove()
			return err
		}
		if err := temp.Close(); err != nil {
			remove()
			return err
		}
		if err := os.Rename(tempName, i.ProfilePath); err != nil {
			remove()
			return err
		}
		return nil
	case IsolationBubblewrap:
		return nil
	default:
		return errors.New("the isolation mechanism is unknown")
	}
}
