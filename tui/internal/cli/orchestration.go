package cli

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"crow/tui/internal/orchestration"
)

const maxOrchestrationPromptBytes = 1 << 20

func runOrchestration(args []string, env Env) int {
	if len(args) == 0 {
		return fail(env, errors.New("orchestration needs run or adapters"))
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprint(env.Stdout, commandUsage)
		return 0
	}
	switch args[0] {
	case "run":
		return runOrchestrationRun(args[1:], env)
	case "adapters":
		return orchestrationAdapters(args[1:], env)
	case "worker":
		return orchestrationWorker(args[1:], env)
	default:
		return fail(env, fmt.Errorf("unknown orchestration command %q; choose run, adapters or worker", args[0]))
	}
}

func orchestrationAdaptersFor(env Env) (map[string]orchestration.Adapter, error) {
	if env.OrchestrationAdapters != nil {
		return env.OrchestrationAdapters, nil
	}
	root, err := hostRoot(env, "")
	if err != nil {
		return nil, err
	}
	cancelGrace := time.Duration(0)
	if raw := strings.TrimSpace(env.Getenv("CROW_ORCHESTRATION_CANCEL_GRACE_MS")); raw != "" {
		milliseconds, parseErr := strconv.Atoi(raw)
		if parseErr != nil || milliseconds <= 0 {
			return nil, fmt.Errorf("CROW_ORCHESTRATION_CANCEL_GRACE_MS must be a positive integer, got %q", raw)
		}
		cancelGrace = time.Duration(milliseconds) * time.Millisecond
	}
	return orchestration.NewDurableAdapters(orchestration.DurableOptions{
		StateDir:         filepath.Join(root, "orchestration", "adapters"),
		ExecutableExists: env.OrchestrationExecutableExists,
		CancelGrace:      cancelGrace,
	})
}

func orchestrationWorker(args []string, env Env) int {
	flags := flag.NewFlagSet("orchestration worker", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	threadState := flags.String("thread-state", "", "private harness thread state path")
	job := flags.String("job", "", "private harness job path")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 0 {
		return fail(env, errors.New("orchestration worker accepts flags only"))
	}
	if err := orchestration.RunWorker(*threadState, *job); err != nil {
		fmt.Fprintln(env.Stderr, "crow orchestration worker:", err)
		return 1
	}
	return 0
}

func orchestrationService(env Env) (*orchestration.Store, *orchestration.Coordinator, error) {
	root, err := hostRoot(env, "")
	if err != nil {
		return nil, nil, err
	}
	adapters, err := orchestrationAdaptersFor(env)
	if err != nil {
		return nil, nil, err
	}
	store := orchestration.NewStore(orchestration.DefaultRunsDir(root))
	coordinator := orchestration.NewCoordinator(store, adapters)
	if env.Now != nil {
		coordinator.Now = env.Now
	}
	return store, coordinator, nil
}

func orchestrationAdapters(args []string, env Env) int {
	flags := flag.NewFlagSet("orchestration adapters", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 0 {
		return fail(env, errors.New("orchestration adapters accepts flags only"))
	}
	adapters, err := orchestrationAdaptersFor(env)
	if err != nil {
		return fail(env, err)
	}
	names := make([]string, 0, len(adapters))
	for name := range adapters {
		names = append(names, name)
	}
	sort.Strings(names)
	capabilities := make([]orchestration.Capability, 0, len(names))
	for _, name := range names {
		capabilities = append(capabilities, adapters[name].Capability())
	}
	if *asJSON {
		output(env, capabilities)
		return 0
	}
	for _, capability := range capabilities {
		state := "available"
		if !capability.Available {
			state = "unavailable: " + capability.UnavailableReason
		}
		fmt.Fprintf(env.Stdout, "%s: %s start=%t status=%t cancel=%t resume=%t\n",
			capability.Harness, state, capability.SupportsStart, capability.SupportsStatus,
			capability.SupportsCancel, capability.SupportsResume)
	}
	return 0
}

func runOrchestrationRun(args []string, env Env) int {
	if len(args) == 0 {
		return fail(env, errors.New("orchestration run needs create, list, show, phase, evidence, start, status, cancel, resume, reconcile, merge or no-merge"))
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprint(env.Stdout, commandUsage)
		return 0
	}
	switch args[0] {
	case "create":
		return orchestrationRunCreate(args[1:], env)
	case "list":
		return orchestrationRunList(args[1:], env)
	case "show":
		return orchestrationRunShow(args[1:], env)
	case "phase":
		return orchestrationRunPhase(args[1:], env)
	case "evidence":
		return orchestrationRunEvidence(args[1:], env)
	case "start":
		return orchestrationRunStart(args[1:], env)
	case "status":
		return orchestrationRunStatus(args[1:], env)
	case "cancel":
		return orchestrationRunCancel(args[1:], env)
	case "resume":
		return orchestrationRunResume(args[1:], env)
	case "reconcile":
		return orchestrationRunReconcile(args[1:], env)
	case "merge":
		return orchestrationRunMerge(args[1:], env)
	case "bind":
		return orchestrationRunBind(args[1:], env)
	case "output":
		return orchestrationRunOutput(args[1:], env)
	case "no-merge":
		return orchestrationRunNoMerge(args[1:], env)
	default:
		return fail(env, fmt.Errorf("unknown orchestration run command %q", args[0]))
	}
}

func canonicalCLIPath(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("path is required")
	}
	absolute, err := filepath.Abs(trimmed)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
		return filepath.Clean(resolved), nil
	}
	return filepath.Clean(absolute), nil
}

func newRunID() string {
	var buffer [6]byte
	if _, err := rand.Read(buffer[:]); err == nil {
		return "run-" + hex.EncodeToString(buffer[:])
	}
	return fmt.Sprintf("run-%d", time.Now().UnixNano())
}

func orchestrationRunCreate(args []string, env Env) int {
	flags := flag.NewFlagSet("orchestration run create", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	id := flags.String("id", "", "run id (default generated)")
	note := flags.String("note", strings.TrimSpace(env.Getenv("CROW_CARD_NOTE")), "supporting Markdown note")
	board := flags.String("board", strings.TrimSpace(env.Getenv("CROW_BOARD_PATH")), "board path")
	repository := flags.String("repository", "", "repository path")
	worktree := flags.String("worktree", "", "feature worktree path")
	branch := flags.String("branch", "", "feature branch name")
	commit := flags.String("commit", "", "verified implementation commit")
	base := flags.String("base", "", "base commit")
	phase := flags.String("phase", string(orchestration.PhasePending), "initial phase: pending, spec, do, verify, merge or done")
	config := flags.String("config", "", "roles JSON path")
	asJSON := flags.Bool("json", false, "print JSON")
	var overrides roleOverrideFlag
	flags.Var(&overrides, "override", "repeatable per-run role override role=harness,provider,model")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 0 {
		return fail(env, errors.New("orchestration run create accepts flags only"))
	}
	if strings.TrimSpace(*note) == "" || strings.TrimSpace(*board) == "" {
		return fail(env, errors.New("orchestration run create requires --note and --board (or CROW_CARD_NOTE and CROW_BOARD_PATH)"))
	}
	notePath, err := canonicalCLIPath(*note)
	if err != nil {
		return fail(env, err)
	}
	boardPath, err := canonicalCLIPath(*board)
	if err != nil {
		return fail(env, err)
	}
	workspacePathValue, err := workspacePath(env)
	if err != nil {
		return fail(env, err)
	}
	resolution, err := orchestration.ResolveRoles(orchestration.RoleRequest{
		NotePath: notePath, ConfigPath: *config, WorkspacePath: workspacePathValue,
		Getenv: env.Getenv, Overrides: map[orchestration.Role]orchestration.Identity(overrides),
	})
	if err != nil {
		return fail(env, err)
	}
	runID := strings.TrimSpace(*id)
	if runID == "" {
		runID = newRunID()
	}
	repositoryPath := strings.TrimSpace(*repository)
	if repositoryPath != "" {
		if canonical, err := canonicalCLIPath(repositoryPath); err == nil {
			repositoryPath = canonical
		}
	}
	worktreePath := strings.TrimSpace(*worktree)
	if worktreePath != "" {
		if canonical, err := canonicalCLIPath(worktreePath); err == nil {
			worktreePath = canonical
		}
	}
	now := env.Now().UTC()
	run := &orchestration.Run{
		Version: 1, ID: runID, NotePath: notePath, BoardPath: boardPath,
		Repository: repositoryPath, Worktree: worktreePath, Branch: strings.TrimSpace(*branch),
		Commit:     strings.ToLower(strings.TrimSpace(*commit)),
		BaseCommit: strings.TrimSpace(*base), Phase: orchestration.Phase(strings.TrimSpace(*phase)),
		Roles: resolution.Roles, Threads: map[orchestration.Role]orchestration.ThreadRecord{},
		Merge:     orchestration.MergeState{Status: orchestration.MergeNotRequested},
		CreatedAt: now, UpdatedAt: now,
	}
	store, _, err := orchestrationService(env)
	if err != nil {
		return fail(env, err)
	}
	if err := store.Save(run); err != nil {
		return fail(env, err)
	}
	if *asJSON {
		output(env, run)
		return 0
	}
	fmt.Fprintf(env.Stdout, "Created run %s for %s (phase %s).\n", run.ID, run.NotePath, run.Phase)
	return 0
}

func orchestrationRunList(args []string, env Env) int {
	flags := flag.NewFlagSet("orchestration run list", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 0 {
		return fail(env, errors.New("orchestration run list accepts flags only"))
	}
	store, _, err := orchestrationService(env)
	if err != nil {
		return fail(env, err)
	}
	runs, err := store.List()
	if err != nil {
		return fail(env, err)
	}
	if *asJSON {
		output(env, map[string]any{"runs": runs})
		return 0
	}
	if len(runs) == 0 {
		fmt.Fprintln(env.Stdout, "No orchestration runs.")
		return 0
	}
	for _, run := range runs {
		fmt.Fprintf(env.Stdout, "%s\t%s\t%s\tmerge=%s\n", run.ID, run.Phase, run.NotePath, run.Merge.Status)
	}
	return 0
}

func orchestrationRunShow(args []string, env Env) int {
	flags := flag.NewFlagSet("orchestration run show", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 1 {
		return fail(env, errors.New("orchestration run show needs one run id"))
	}
	store, _, err := orchestrationService(env)
	if err != nil {
		return fail(env, err)
	}
	run, err := store.Load(positionals[0])
	if err != nil {
		return fail(env, err)
	}
	if *asJSON {
		output(env, run)
		return 0
	}
	fmt.Fprintf(env.Stdout, "Run: %s\nPhase: %s\nNote: %s\nBoard: %s\nRepository: %s\nWorktree: %s\nBranch: %s\nMerge: %s %s\n",
		run.ID, run.Phase, run.NotePath, run.BoardPath, run.Repository, run.Worktree, run.Branch, run.Merge.Status, run.Merge.Detail)
	if run.NoMerge {
		fmt.Fprintf(env.Stdout, "No-merge exception: %s\n", run.NoMergeReason)
	}
	for _, role := range orchestration.AllRoles() {
		resolved := run.Roles[role]
		fmt.Fprintf(env.Stdout, "Role %s: %s/%s/%s (%s)\n", role, resolved.Harness, resolved.Provider, resolved.Model, resolved.Source)
		if thread, ok := run.Threads[role]; ok {
			fmt.Fprintf(env.Stdout, "  Thread: %s state=%s detail=%s\n", thread.ThreadID, thread.State, thread.Detail)
		}
	}
	for _, evidence := range run.Evidence {
		fmt.Fprintf(env.Stdout, "Evidence: %s %s commit=%s accepted=%t\n", evidence.Kind, evidence.Summary, evidence.Commit, evidence.Accepted)
	}
	return 0
}

func orchestrationRunPhase(args []string, env Env) int {
	flags := flag.NewFlagSet("orchestration run phase", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 2 {
		return fail(env, errors.New("orchestration run phase needs a run id and phase"))
	}
	store, coordinator, err := orchestrationService(env)
	if err != nil {
		return fail(env, err)
	}
	if err := coordinator.SetPhase(positionals[0], orchestration.Phase(positionals[1])); err != nil {
		return fail(env, err)
	}
	run, err := store.Load(positionals[0])
	if err != nil {
		return fail(env, err)
	}
	if *asJSON {
		output(env, run)
		return 0
	}
	fmt.Fprintf(env.Stdout, "Run %s phase is now %s.\n", run.ID, run.Phase)
	return 0
}

func orchestrationRunEvidence(args []string, env Env) int {
	flags := flag.NewFlagSet("orchestration run evidence", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	kind := flags.String("kind", "", "evidence kind, for example tests or verification")
	summary := flags.String("summary", "", "task-relevant evidence summary (no transcripts or secrets)")
	role := flags.String("role", "", "optional role that produced the evidence")
	commit := flags.String("commit", "", "optional commit the evidence covers")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 1 {
		return fail(env, errors.New("orchestration run evidence needs one run id"))
	}
	store, coordinator, err := orchestrationService(env)
	if err != nil {
		return fail(env, err)
	}
	evidenceRole := orchestration.Role(strings.TrimSpace(*role))
	if _, err := coordinator.AcceptEvidence(positionals[0], orchestration.Evidence{
		Kind: *kind, Role: evidenceRole, Summary: *summary, Commit: strings.TrimSpace(*commit),
	}); err != nil {
		return fail(env, err)
	}
	run, err := store.Load(positionals[0])
	if err != nil {
		return fail(env, err)
	}
	if *asJSON {
		output(env, run)
		return 0
	}
	fmt.Fprintf(env.Stdout, "Recorded accepted %s evidence for run %s.\n", strings.TrimSpace(*kind), run.ID)
	return 0
}

func readOrchestrationPrompt(env Env, prompt, file string) (string, error) {
	prompt = strings.TrimSpace(prompt)
	file = strings.TrimSpace(file)
	if prompt != "" && file != "" {
		return "", errors.New("use either --prompt or --prompt-file, not both")
	}
	if prompt != "" {
		return prompt, nil
	}
	if file == "" {
		return "", errors.New("a non-empty --prompt or --prompt-file is required")
	}
	var data []byte
	var err error
	if file == "-" {
		data, err = io.ReadAll(io.LimitReader(env.Stdin, maxOrchestrationPromptBytes+1))
	} else {
		data, err = os.ReadFile(file)
	}
	if err != nil {
		return "", fmt.Errorf("the prompt could not be read: %w", err)
	}
	if len(data) > maxOrchestrationPromptBytes {
		return "", errors.New("the prompt is too large")
	}
	text := strings.TrimSpace(string(data))
	if text == "" {
		return "", errors.New("the prompt file is empty")
	}
	return text, nil
}

func orchestrationWorkingDir(env Env, store *orchestration.Store, runID, explicit string) (string, error) {
	explicit = strings.TrimSpace(explicit)
	if explicit != "" {
		return canonicalCLIPath(explicit)
	}
	run, err := store.Load(runID)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(run.Worktree) != "" {
		return run.Worktree, nil
	}
	if strings.TrimSpace(run.Repository) != "" {
		return run.Repository, nil
	}
	return "", errors.New("a working directory is required: record --worktree/--repository on the run or pass --workdir")
}

func printOrchestrationThreadResult(env Env, result orchestration.ThreadStartResult, err error, asJSON bool) {
	if !asJSON {
		return
	}
	payload := map[string]any{
		"threadId": result.ThreadID, "started": result.Started, "existing": result.Existing,
		"uncertain": result.Uncertain, "message": result.Message,
	}
	if err != nil {
		payload["error"] = err.Error()
	}
	output(env, payload)
}

func orchestrationRunStart(args []string, env Env) int {
	flags := flag.NewFlagSet("orchestration run start", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	prompt := flags.String("prompt", "", "task prompt for the role thread")
	promptFile := flags.String("prompt-file", "", "read the prompt from a file, or - for stdin")
	workdir := flags.String("workdir", "", "working directory for the role thread")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 2 {
		return fail(env, errors.New("orchestration run start needs a run id and role"))
	}
	role, err := orchestration.ParseRole(positionals[1])
	if err != nil {
		return fail(env, err)
	}
	promptText, err := readOrchestrationPrompt(env, *prompt, *promptFile)
	if err != nil {
		return fail(env, err)
	}
	store, coordinator, err := orchestrationService(env)
	if err != nil {
		return fail(env, err)
	}
	directory, err := orchestrationWorkingDir(env, store, positionals[0], *workdir)
	if err != nil {
		return fail(env, err)
	}
	result, err := coordinator.StartRole(positionals[0], role, orchestration.ThreadRequest{
		WorkingDir: directory, Prompt: promptText,
	})
	printOrchestrationThreadResult(env, result, err, *asJSON)
	if err != nil {
		return fail(env, err)
	}
	if *asJSON {
		return 0
	}
	if result.Existing {
		fmt.Fprintf(env.Stdout, "Role %s already has thread %s; no duplicate was started.\n", role, result.ThreadID)
	} else {
		fmt.Fprintf(env.Stdout, "Started %s role thread %s.\n", role, result.ThreadID)
	}
	return 0
}

func orchestrationRunStatus(args []string, env Env) int {
	flags := flag.NewFlagSet("orchestration run status", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 2 {
		return fail(env, errors.New("orchestration run status needs a run id and role"))
	}
	role, err := orchestration.ParseRole(positionals[1])
	if err != nil {
		return fail(env, err)
	}
	_, coordinator, err := orchestrationService(env)
	if err != nil {
		return fail(env, err)
	}
	status, err := coordinator.ThreadStatus(positionals[0], role)
	if err != nil {
		return fail(env, err)
	}
	payload := map[string]any{
		"threadId": status.ThreadID, "state": status.State, "detail": status.Detail,
		"outputPath": status.OutputPath, "exitCode": status.ExitCode,
	}
	if *asJSON {
		output(env, payload)
		return 0
	}
	line := fmt.Sprintf("%s thread %s: %s %s", role, status.ThreadID, status.State, status.Detail)
	if status.ExitCode != nil {
		line += fmt.Sprintf(" exit=%d", *status.ExitCode)
	}
	if status.OutputPath != "" {
		line += " output=" + status.OutputPath
	}
	fmt.Fprintln(env.Stdout, line)
	return 0
}

func orchestrationRunOutput(args []string, env Env) int {
	flags := flag.NewFlagSet("orchestration run output", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	maxBytes := flags.Int64("max-bytes", 262144, "maximum captured output bytes to return")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 2 {
		return fail(env, errors.New("orchestration run output needs a run id and role"))
	}
	role, err := orchestration.ParseRole(positionals[1])
	if err != nil {
		return fail(env, err)
	}
	_, coordinator, err := orchestrationService(env)
	if err != nil {
		return fail(env, err)
	}
	outputValue, err := coordinator.ThreadOutput(positionals[0], role, *maxBytes)
	if err != nil {
		return fail(env, err)
	}
	if *asJSON {
		output(env, outputValue)
		return 0
	}
	fmt.Fprint(env.Stdout, outputValue.Output)
	if outputValue.Truncated {
		fmt.Fprintln(env.Stdout)
		fmt.Fprintln(env.Stderr, "crow: captured output was truncated")
	}
	return 0
}

func orchestrationRunCancel(args []string, env Env) int {
	flags := flag.NewFlagSet("orchestration run cancel", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 2 {
		return fail(env, errors.New("orchestration run cancel needs a run id and role"))
	}
	role, err := orchestration.ParseRole(positionals[1])
	if err != nil {
		return fail(env, err)
	}
	store, coordinator, err := orchestrationService(env)
	if err != nil {
		return fail(env, err)
	}
	if err := coordinator.CancelRole(positionals[0], role); err != nil {
		return fail(env, err)
	}
	run, err := store.Load(positionals[0])
	if err != nil {
		return fail(env, err)
	}
	if *asJSON {
		output(env, run)
		return 0
	}
	fmt.Fprintf(env.Stdout, "Cancelled %s role for run %s.\n", role, run.ID)
	return 0
}

func orchestrationRunResume(args []string, env Env) int {
	flags := flag.NewFlagSet("orchestration run resume", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	prompt := flags.String("prompt", "", "follow-up prompt for the resumed role thread")
	promptFile := flags.String("prompt-file", "", "read the prompt from a file, or - for stdin")
	workdir := flags.String("workdir", "", "working directory for the role thread")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 2 {
		return fail(env, errors.New("orchestration run resume needs a run id and role"))
	}
	role, err := orchestration.ParseRole(positionals[1])
	if err != nil {
		return fail(env, err)
	}
	promptText, err := readOrchestrationPrompt(env, *prompt, *promptFile)
	if err != nil {
		return fail(env, err)
	}
	store, coordinator, err := orchestrationService(env)
	if err != nil {
		return fail(env, err)
	}
	directory, err := orchestrationWorkingDir(env, store, positionals[0], *workdir)
	if err != nil {
		return fail(env, err)
	}
	result, err := coordinator.ResumeRoleIn(positionals[0], role, promptText, directory)
	printOrchestrationThreadResult(env, result, err, *asJSON)
	if err != nil {
		return fail(env, err)
	}
	if *asJSON {
		return 0
	}
	fmt.Fprintf(env.Stdout, "Resumed %s role thread %s.\n", role, result.ThreadID)
	return 0
}

func orchestrationRunReconcile(args []string, env Env) int {
	flags := flag.NewFlagSet("orchestration run reconcile", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	state := flags.String("state", "", "confirmed thread state: started, failed, cancelled or uncertain")
	thread := flags.String("thread", "", "confirmed harness thread id when state is started")
	detail := flags.String("detail", "", "evidence or explanation for the reconciled state")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 2 {
		return fail(env, errors.New("orchestration run reconcile needs a run id and role"))
	}
	role, err := orchestration.ParseRole(positionals[1])
	if err != nil {
		return fail(env, err)
	}
	store, coordinator, err := orchestrationService(env)
	if err != nil {
		return fail(env, err)
	}
	if err := coordinator.ReconcileThread(positionals[0], role, orchestration.ThreadState(strings.TrimSpace(*state)), *thread, *detail); err != nil {
		return fail(env, err)
	}
	run, err := store.Load(positionals[0])
	if err != nil {
		return fail(env, err)
	}
	if *asJSON {
		output(env, run)
		return 0
	}
	fmt.Fprintf(env.Stdout, "Reconciled %s role for run %s as %s.\n", role, run.ID, *state)
	return 0
}

func orchestrationRunBind(args []string, env Env) int {
	flags := flag.NewFlagSet("orchestration run bind", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	repository := flags.String("repository", "", "immutable repository path")
	worktree := flags.String("worktree", "", "immutable feature worktree path")
	branch := flags.String("branch", "", "immutable feature branch name")
	commit := flags.String("commit", "", "immutable verified implementation commit")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 1 {
		return fail(env, errors.New("orchestration run bind needs one run id"))
	}
	store, coordinator, err := orchestrationService(env)
	if err != nil {
		return fail(env, err)
	}
	if err := coordinator.BindRunTarget(positionals[0], orchestration.RunTarget{
		Repository: *repository, Worktree: *worktree, Branch: *branch, Commit: *commit,
	}); err != nil {
		return fail(env, err)
	}
	run, err := store.Load(positionals[0])
	if err != nil {
		return fail(env, err)
	}
	if *asJSON {
		output(env, run)
		return 0
	}
	fmt.Fprintf(env.Stdout, "Bound run %s to %s on %s at %s.\n", run.ID, run.Repository, run.Branch, run.Commit)
	return 0
}

func orchestrationRunMerge(args []string, env Env) int {
	flags := flag.NewFlagSet("orchestration run merge", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	commit := flags.String("commit", "", "verified implementation commit")
	expectedMain := flags.String("expected-main", "", "reviewed local main commit")
	repository := flags.String("repository", "", "repository path override")
	mainWorktree := flags.String("main-worktree", "", "expected clean worktree where main is checked out")
	worktree := flags.String("worktree", "", "feature worktree path override")
	branch := flags.String("branch", "", "feature branch override")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 1 {
		return fail(env, errors.New("orchestration run merge needs one run id"))
	}
	_, coordinator, err := orchestrationService(env)
	if err != nil {
		return fail(env, err)
	}
	result, err := coordinator.MergeRun(positionals[0], orchestration.MergeRequest{
		Repository: *repository, MainWorktree: *mainWorktree, Worktree: *worktree,
		Branch: *branch, Commit: *commit, ExpectedMain: *expectedMain,
	})
	printMergeResult := func(errText string) {
		if !*asJSON {
			return
		}
		payload := map[string]any{
			"merged": result.Merged, "alreadyContained": result.AlreadyContained,
			"repository": result.Repository, "mainWorktree": result.MainWorktree,
			"branch": result.Branch, "commit": result.Commit,
			"mainHeadBefore": result.MainHeadBefore, "mergeCommit": result.MergeCommit,
			"mainHeadAfter": result.MainHeadAfter,
		}
		if errText != "" {
			payload["error"] = errText
		}
		output(env, payload)
	}
	if err != nil {
		printMergeResult(err.Error())
		return fail(env, err)
	}
	if *asJSON {
		printMergeResult("")
		return 0
	}
	if result.Merged {
		fmt.Fprintf(env.Stdout, "Merged %s into local main at %s (%s).\n", result.Commit, result.MergeCommit, result.MainWorktree)
	} else if result.AlreadyContained {
		fmt.Fprintf(env.Stdout, "Local main %s already contains %s; no second merge was created.\n", result.MainHeadAfter, result.Commit)
	}
	return 0
}

func orchestrationRunNoMerge(args []string, env Env) int {
	flags := flag.NewFlagSet("orchestration run no-merge", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	reason := flags.String("reason", "", "the user's explicit no-merge instruction")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 1 {
		return fail(env, errors.New("orchestration run no-merge needs one run id"))
	}
	store, coordinator, err := orchestrationService(env)
	if err != nil {
		return fail(env, err)
	}
	if err := coordinator.RecordNoMerge(positionals[0], *reason); err != nil {
		return fail(env, err)
	}
	run, err := store.Load(positionals[0])
	if err != nil {
		return fail(env, err)
	}
	if *asJSON {
		output(env, run)
		return 0
	}
	fmt.Fprintf(env.Stdout, "Recorded the no-merge exception for run %s; main was not changed.\n", run.ID)
	return 0
}
