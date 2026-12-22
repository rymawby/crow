// Package cli is Crow's portable ingress and migration command surface. It is
// the entry point used by the TUI, a URL-handler shim and Linux desktop
// dispatch, so captures never require a running UI.
package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"crow/tui/internal/automation"
	"crow/tui/internal/capture"
	"crow/tui/internal/filing"
	"crow/tui/internal/handoff"
	"crow/tui/internal/ingress"
	"crow/tui/internal/linkage"
	"crow/tui/internal/locks"
	"crow/tui/internal/markdown"
	"crow/tui/internal/orchestration"
	"crow/tui/internal/workspace"
	"crow/tui/platform/bookmarks"
	platformcapture "crow/tui/platform/capture"
	"crow/tui/platform/clipboard"
)

type Env struct {
	Stdout io.Writer
	Stderr io.Writer
	Stdin  io.Reader
	Getenv func(string) string
	GOOS   string
	Now    func() time.Time
	Opener linkage.Opener
	// Linkage device adapters. Tests inject fakes so no real clipboard,
	// frontmost app or bookmark is touched.
	Clipboard linkage.Clipboard
	Capturer  linkage.Capturer
	Bookmarks linkage.BookmarkResolver
	// Injected boundaries. Tests supply fakes so no live script, T3 CLI or
	// provider is started; production leaves these nil for OS adapters.
	ScriptExecutor automation.ScriptExecutor
	T3Launcher     automation.T3Launcher
	T3Runner       handoff.Runner
	T3CLI          *handoff.CLI
	// Orchestration harness injection. Tests supply deterministic adapters;
	// production builds documented CLI adapters and never starts a shell.
	OrchestrationAdapters         map[string]orchestration.Adapter
	OrchestrationExecutableExists func(string) bool
}

// Run executes one command and returns a process exit code. 0 is success, 2 is
// an incomplete capture retained for recovery, and 1 is a failure.
func Run(args []string, env Env) int {
	env = normalize(env)
	if len(args) == 0 {
		fmt.Fprintln(env.Stderr, "crow: no command. Run `crow --help`.")
		return 1
	}
	switch args[0] {
	case "capture", "capture-url":
		return runCapture(args[0], args[1:], env)
	case "inbox":
		return runInbox(args[1:], env)
	case "card":
		return runCard(args[1:], env)
	case "link", "linkage":
		return runLink(args[1:], env)
	case "migrate-native":
		return runMigrateNative(args[1:], env)
	case "automation":
		return runAutomation(args[1:], env)
	case "settings":
		return runSettings(args[1:], env)
	case "orchestration":
		return runOrchestration(args[1:], env)
	case "t3":
		return runT3(args[1:], env)
	case "host":
		return runHost(args[1:], env)
	case "handle-url":
		return runHandleURL(args[1:], env)
	case "help", "--help", "-h":
		fmt.Fprint(env.Stdout, commandUsage)
		return 0
	default:
		fmt.Fprintf(env.Stderr, "crow: unknown command %q. Run `crow --help`.\n", args[0])
		return 1
	}
}

func normalize(env Env) Env {
	if env.Stdout == nil {
		env.Stdout = io.Discard
	}
	if env.Stderr == nil {
		env.Stderr = io.Discard
	}
	if env.Stdin == nil {
		env.Stdin = strings.NewReader("")
	}
	if env.Getenv == nil {
		env.Getenv = os.Getenv
	}
	if env.GOOS == "" {
		env.GOOS = runtime.GOOS
	}
	if env.Now == nil {
		env.Now = time.Now
	}
	if env.Opener == nil {
		env.Opener = execOpener{goos: env.GOOS}
	}
	if env.Clipboard == nil {
		env.Clipboard = clipboard.New(env.GOOS)
	}
	if env.Capturer == nil {
		env.Capturer = platformcapture.Provider(env.GOOS, env.Getenv, nil)
	}
	if env.Bookmarks == nil {
		env.Bookmarks = bookmarks.FromEnv(env.GOOS, env.Getenv)
	}
	return env
}

func runCapture(command string, args []string, env Env) int {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	title := flags.String("title", "", "card title")
	origin := flags.String("origin", "", "self-reported origin label")
	link := flags.String("link", "", "linkage://open reference")
	body := flags.String("body", "", "selected text")
	webURL := flags.String("url", "", "HTTP(S) source URL")
	newMarkdown := flags.Bool("new-markdown", false, "create an empty Markdown backing note")
	requestID := flags.String("request-id", "", "opaque idempotency id")
	staged := flags.String("staged", "", "staged hand-off token")
	folder := flags.String("folder", "", "capture folder for a new Markdown note")
	resume := flags.String("resume", "", "complete an incomplete capture id")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	service, err := captureService(env, *folder)
	if err != nil {
		return fail(env, err)
	}
	if *resume != "" {
		result, err := service.CompletePending(*resume, *title)
		return printCaptureResult(env, result, *asJSON, err)
	}
	if command == "capture-url" {
		raw := ""
		if len(positionals) == 1 {
			raw = positionals[0]
		} else if *staged != "" {
			raw = "crow://add-card?staged=" + escape(*staged)
		}
		if raw == "" {
			return fail(env, errors.New("capture-url needs one crow:// URL or --staged token"))
		}
		result, err := service.CaptureURL(raw)
		return printCaptureResult(env, result, *asJSON, err)
	}
	if len(positionals) > 0 {
		if len(positionals) != 1 || !strings.HasPrefix(positionals[0], "crow://") {
			return fail(env, errors.New("capture accepts one crow:// URL or explicit flags"))
		}
		result, err := service.CaptureURL(positionals[0])
		return printCaptureResult(env, result, *asJSON, err)
	}
	if *webURL != "" && *link != "" {
		return fail(env, errors.New("use either --url or --link, not both"))
	}
	request := capture.Request{
		Title:       strings.TrimSpace(*title),
		Origin:      strings.TrimSpace(*origin),
		Body:        *body,
		SourceURL:   strings.TrimSpace(*webURL),
		StagedToken: strings.TrimSpace(*staged),
		NewMarkdown: *newMarkdown,
		RequestID:   strings.TrimSpace(*requestID),
	}
	if *link != "" {
		ws, err := workspace.Load(service.WorkspacePath)
		if err != nil {
			return fail(env, err)
		}
		reference, err := linkage.ResolveURL(*link, ws.LinkageEntries)
		if err != nil {
			return fail(env, err)
		}
		request.RawLink = *link
		request.Link = &reference
	}
	result, err := service.CaptureRequest(request)
	return printCaptureResult(env, result, *asJSON, err)
}

func printCaptureResult(env Env, result ingress.Result, asJSON bool, err error) int {
	if err != nil {
		return fail(env, err)
	}
	if asJSON {
		if result.Pending != nil {
			output(env, map[string]any{"incomplete": true, "id": result.Pending.ID, "pending": result.Pending, "message": result.Message})
		} else {
			output(env, map[string]any{
				"created": result.Outcome.Created,
				"state":   result.Outcome.State,
				"id":      result.Outcome.Item.ID,
				"title":   result.Outcome.Item.Title,
				"item":    result.Outcome.Item,
				"message": result.Message,
			})
		}
	}
	if result.Pending != nil {
		fmt.Fprintln(env.Stderr, result.Message)
		fmt.Fprintf(env.Stderr, "Incomplete capture %s. Finish it with `crow capture --resume %s --title <title>`.\n", result.Pending.ID, result.Pending.ID)
		return 2
	}
	if !asJSON {
		fmt.Fprintln(env.Stdout, result.Message)
	}
	return 0
}

func runInbox(args []string, env Env) int {
	if len(args) == 0 {
		return fail(env, errors.New("inbox needs list, file, remove, resume or cancel"))
	}
	switch args[0] {
	case "list":
		return runInboxList(args[1:], env)
	case "file":
		return runInboxFile(args[1:], env)
	case "remove":
		return runInboxRemove(args[1:], env)
	case "resume":
		return runCapture("capture", append([]string{"--resume"}, args[1:]...), env)
	case "cancel":
		service, err := captureService(env, "")
		if err != nil {
			return fail(env, err)
		}
		if len(args) != 2 {
			return fail(env, errors.New("inbox cancel needs one pending id"))
		}
		if err := service.CancelPending(args[1]); err != nil {
			return fail(env, err)
		}
		fmt.Fprintln(env.Stdout, "Cancelled the incomplete capture. Inbox was not changed.")
		return 0
	default:
		return fail(env, fmt.Errorf("unknown inbox command %q", args[0]))
	}
}

func runInboxList(args []string, env Env) int {
	flags := flag.NewFlagSet("inbox list", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	filed := flags.Bool("filed", false, "show filed history")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, _ := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	path, err := workspacePath(env)
	if err != nil {
		return fail(env, err)
	}
	ws, err := workspace.Load(path)
	if err != nil {
		return fail(env, err)
	}
	if *asJSON {
		output(env, map[string]any{
			"active":   ws.ActiveInbox(),
			"filed":    ws.FiledInbox(),
			"pending":  ws.PendingCaptureList(),
			"reserved": ws.ReservedRequestIDs(),
		})
		return 0
	}
	items := ws.ActiveInbox()
	if *filed {
		items = ws.FiledInbox()
	}
	if len(items) == 0 {
		fmt.Fprintln(env.Stdout, "Inbox is empty.")
	} else {
		for _, item := range items {
			line := fmt.Sprintf("%s\t%s", item.ID, item.Title)
			if item.Origin != "" {
				line += "\t" + item.Origin
			}
			if item.IsFiled() {
				line += "\tfiled: " + item.DestinationLabel
			}
			fmt.Fprintln(env.Stdout, line)
		}
	}
	for _, pending := range ws.PendingCaptureList() {
		if *filed {
			continue
		}
		fmt.Fprintf(env.Stdout, "%s\tincomplete\t%s\n", pending.ID, pending.Message)
	}
	for _, requestID := range ws.ReservedRequestIDs() {
		if *filed {
			continue
		}
		fmt.Fprintf(env.Stdout, "%s\tinterrupted\t%s\n", requestID, "previous capture did not commit")
	}
	return 0
}

func runInboxFile(args []string, env Env) int {
	flags := flag.NewFlagSet("inbox file", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	workflowName := flags.String("workflow", "", "workflow destination")
	board := flags.String("board", "", "Obsidian board path")
	column := flags.Int("column", 0, "1-based board column")
	folder := flags.String("folder", "", "capture folder")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 1 {
		return fail(env, errors.New("inbox file needs one Inbox item id"))
	}
	id := positionals[0]
	path, err := workspacePath(env)
	if err != nil {
		return fail(env, err)
	}
	ws, err := workspace.Load(path)
	if err != nil {
		return fail(env, err)
	}
	hook := filing.Hook(nil)
	if h, err := openHost(env); err == nil {
		hook = h.FilingCommitted
	}
	switch {
	case *workflowName != "" && *board != "":
		return fail(env, errors.New("choose one destination: --workflow or --board"))
	case *workflowName != "":
		workflow, ok := markdown.ParseWorkflow(*workflowName)
		if !ok {
			return fail(env, fmt.Errorf("unknown workflow %q", *workflowName))
		}
		result, err := filing.ToWorkflowWithHook(ws, path, id, workflow, *folder, env.Now(), hook)
		if err != nil {
			return fail(env, err)
		}
		fmt.Fprintf(env.Stdout, "Filed %q in %s. Backing note: %s\n", result.Item.Title, result.Item.DestinationLabel, result.NotePath)
		if result.Warning != "" {
			fmt.Fprintln(env.Stderr, result.Warning)
		}
		return 0
	case *board != "":
		if *column < 1 {
			return fail(env, errors.New("--column is required and is 1-based"))
		}
		if fixture := strings.TrimSpace(env.Getenv("CROW_LOCK_FIXTURE")); fixture != "" {
			current, err := (locks.Fixture{Path: fixture}).Locks()
			if err != nil {
				return fail(env, fmt.Errorf("could not read locks: %w", err))
			}
			if lock := locks.Match(current, *board); lock != nil {
				return fail(env, fmt.Errorf("the board is locked by %s", lock.Owner))
			}
		}
		result, err := filing.ToBoardWithHook(ws, path, id, *board, *column-1, *folder, env.Now(), hook)
		if err != nil {
			return fail(env, err)
		}
		fmt.Fprintf(env.Stdout, "Filed %q in %s.\n", result.Item.Title, result.Item.DestinationLabel)
		if result.Warning != "" {
			fmt.Fprintln(env.Stderr, result.Warning)
		}
		return 0
	default:
		return fail(env, errors.New("choose a destination with --workflow or --board"))
	}
}

func runInboxRemove(args []string, env Env) int {
	if len(args) != 1 {
		return fail(env, errors.New("inbox remove needs one Inbox item id"))
	}
	path, err := workspacePath(env)
	if err != nil {
		return fail(env, err)
	}
	removed := false
	err = workspace.Mutate(path, func(ws *workspace.Workspace) error {
		item, ok := ws.InboxItem(args[0])
		if !ok {
			return errors.New("that Inbox item no longer exists")
		}
		if item.IsFiled() {
			return errors.New("filed Inbox history cannot be removed")
		}
		ws.RemoveInboxItem(args[0])
		removed = true
		return nil
	})
	if err != nil {
		return fail(env, err)
	}
	if removed {
		fmt.Fprintln(env.Stdout, "Removed the Inbox item. No note or attachment was deleted.")
	}
	return 0
}

func runLink(args []string, env Env) int {
	if len(args) == 0 {
		return fail(env, errors.New("link needs capture, store, copy, loop, relink, import, list, open or prefs"))
	}
	path, err := workspacePath(env)
	if err != nil {
		return fail(env, err)
	}
	switch args[0] {
	case "capture":
		return runLinkCapture(args[1:], env)
	case "store":
		return runLinkStore(args[1:], env)
	case "copy":
		return runLinkCopy(args[1:], env)
	case "loop":
		return runLinkLoop(args[1:], env)
	case "relink":
		return runLinkRelink(args[1:], env)
	case "prefs":
		return runLinkPrefs(args[1:], env)
	case "import":
		flags := flag.NewFlagSet("link import", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		plist := flags.String("plist", "", "Linkage preferences plist")
		asJSON := flags.Bool("json", false, "print JSON")
		flagArgs, _ := splitArgs(flags, args[1:])
		if err := flags.Parse(flagArgs); err != nil {
			return fail(env, err)
		}
		source := *plist
		if source == "" {
			source = env.Getenv("CROW_LINKAGE_PLIST")
		}
		if source == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return fail(env, err)
			}
			source = filepath.Join(home, "Library", "Preferences", "com.linkage.Linkage.plist")
		}
		snapshot, err := linkage.ImportPlist(source)
		if err != nil {
			return fail(env, err)
		}
		if snapshot.Problem != "" && len(snapshot.Entries) == 0 {
			return fail(env, errors.New(snapshot.Problem))
		}
		added := 0
		if err := workspace.Mutate(path, func(ws *workspace.Workspace) error {
			added = ws.MergeLinkage(snapshot)
			return nil
		}); err != nil {
			return fail(env, err)
		}
		if *asJSON {
			output(env, map[string]any{"imported": len(snapshot.Entries), "added": added, "problem": snapshot.Problem})
		} else {
			fmt.Fprintf(env.Stdout, "Imported %d Linkage entries (%d new).\n", len(snapshot.Entries), added)
		}
		return 0
	case "list":
		flags := flag.NewFlagSet("link list", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		asJSON := flags.Bool("json", false, "print JSON")
		flagArgs, _ := splitArgs(flags, args[1:])
		if err := flags.Parse(flagArgs); err != nil {
			return fail(env, err)
		}
		ws, err := workspace.Load(path)
		if err != nil {
			return fail(env, err)
		}
		if *asJSON {
			output(env, map[string]any{
				"entries":       ws.LinkageEntries,
				"actionHotkey":  ws.LinkageActionHotkey,
				"historyHotkey": ws.LinkageHistoryHotkey,
				"launchAtLogin": ws.LinkageLaunchAtLogin,
			})
			return 0
		}
		for _, entry := range ws.LinkageEntries {
			description := linkage.Describe(entry.Reference)
			state := "available"
			if !description.Available {
				state = "unavailable"
			}
			fmt.Fprintf(env.Stdout, "%s\t%s\t%s\n", entry.ID, description.Title, state)
		}
		return 0
	case "open":
		if len(args) != 2 {
			return fail(env, errors.New("link open needs one id or linkage:// URL"))
		}
		ws, err := workspace.Load(path)
		if err != nil {
			return fail(env, err)
		}
		raw := args[1]
		if !strings.HasPrefix(raw, "linkage://") {
			raw = linkage.MakeOpenURL(raw)
		}
		reference, err := linkage.ResolveURL(raw, ws.LinkageEntries)
		if err != nil {
			return fail(env, err)
		}
		if err := linkage.Open(reference, env.Opener); err != nil {
			return fail(env, err)
		}
		fmt.Fprintf(env.Stdout, "Opened %s.\n", reference.Title)
		return 0
	default:
		return fail(env, fmt.Errorf("unknown link command %q", args[0]))
	}
}

func runHandleURL(args []string, env Env) int {
	if len(args) != 1 {
		return fail(env, errors.New("handle-url needs one crow:// or linkage:// URL"))
	}
	raw := args[0]
	lower := strings.ToLower(raw)
	switch {
	case strings.HasPrefix(lower, "crow://"):
		service, err := captureService(env, "")
		if err != nil {
			return fail(env, err)
		}
		result, err := service.CaptureURL(raw)
		return printCaptureResult(env, result, false, err)
	case strings.HasPrefix(lower, "linkage://"):
		return handleLinkageURL(raw, env)
	default:
		return fail(env, errors.New("unsupported URL scheme; Crow handles crow:// and linkage://"))
	}
}

func runMigrateNative(args []string, env Env) int {
	flags := flag.NewFlagSet("migrate-native", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	outputPath := flags.String("output", "", "terminal workspace output path")
	force := flags.Bool("force", false, "replace an existing terminal workspace")
	dryRun := flags.Bool("dry-run", false, "validate without writing")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 1 {
		return fail(env, errors.New("migrate-native needs an explicit native workspace copy"))
	}
	source := positionals[0]
	data, err := os.ReadFile(source)
	if err != nil {
		return fail(env, err)
	}
	imported, report, err := workspace.ImportNative(data)
	if err != nil {
		return fail(env, err)
	}
	if *outputPath == "" {
		*outputPath, err = workspacePath(env)
		if err != nil {
			return fail(env, err)
		}
	}
	sourceAbs, _ := filepath.Abs(source)
	outputAbs, _ := filepath.Abs(*outputPath)
	if filepath.Clean(sourceAbs) == filepath.Clean(outputAbs) {
		return fail(env, errors.New("the migration output must be a separate terminal workspace, not the native source copy"))
	}
	if !*dryRun {
		if _, err := os.Stat(*outputPath); err == nil && !*force {
			return fail(env, fmt.Errorf("%s already exists; pass --force to replace it", *outputPath))
		}
		if *force {
			err = imported.SaveReplacing(*outputPath)
		} else {
			err = imported.Save(*outputPath)
		}
		if err != nil {
			return fail(env, err)
		}
	}
	if *asJSON {
		output(env, map[string]any{"report": report, "output": *outputPath, "dryRun": *dryRun})
	} else {
		fmt.Fprintf(env.Stdout, "Migrated %d files, %d vaults, %d boards, %d Inbox items and %d Linkage entries to %s.\n",
			report.Files, report.Vaults, report.Boards, report.Inbox, report.Linkage, *outputPath)
		for _, item := range report.Unresolved {
			fmt.Fprintln(env.Stdout, "Unresolved: "+item)
		}
		for _, item := range report.Skipped {
			fmt.Fprintln(env.Stdout, "Skipped: "+item)
		}
	}
	return 0
}

func captureService(env Env, folder string) (ingress.Service, error) {
	path, err := workspacePath(env)
	if err != nil {
		return ingress.Service{}, err
	}
	staging, err := capture.DefaultStagingRoot(env.Getenv, env.GOOS)
	if err != nil {
		return ingress.Service{}, err
	}
	attachments, err := capture.DefaultAttachmentsRoot(env.Getenv, env.GOOS)
	if err != nil {
		return ingress.Service{}, err
	}
	return ingress.Service{
		WorkspacePath:   path,
		StagingRoot:     staging,
		AttachmentsRoot: attachments,
		Folder:          folder,
		DefaultFolder:   capture.DefaultInboxFolder(path, env.Getenv),
		Now:             env.Now,
		Committed:       captureCommittedHook(env),
	}, nil
}

// captureCommittedHook wires the optional post-commit automation boundary. A
// hook failure is reported by the capture result and never fails the capture.
func captureCommittedHook(env Env) func(ingress.Committed) error {
	h, err := openHost(env)
	if err != nil {
		return nil
	}
	return h.CaptureCommitted
}

func workspacePath(env Env) (string, error) {
	return workspace.DefaultPath(env.Getenv, env.GOOS)
}

// splitArgs lets flags appear before or after positional arguments. The
// standard flag package stops at the first positional.
func splitArgs(flags *flag.FlagSet, args []string) ([]string, []string) {
	var flagArgs, positionals []string
	for index := 0; index < len(args); index++ {
		arg := args[index]
		if arg == "--" {
			positionals = append(positionals, args[index+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			positionals = append(positionals, arg)
			continue
		}
		flagArgs = append(flagArgs, arg)
		name, _, hasValue := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if hasValue {
			continue
		}
		definition := flags.Lookup(name)
		if definition == nil {
			continue
		}
		if boolean, ok := definition.Value.(interface{ IsBoolFlag() bool }); ok && boolean.IsBoolFlag() {
			continue
		}
		if index+1 < len(args) {
			index++
			flagArgs = append(flagArgs, args[index])
		}
	}
	return flagArgs, positionals
}

func fail(env Env, err error) int {
	fmt.Fprintln(env.Stderr, "crow: "+err.Error())
	return 1
}

func output(env Env, value any) {
	encoder := json.NewEncoder(env.Stdout)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(value)
}

// escapeComponent percent-encodes a query value without converting a space to
// a plus, so the capture parser's literal-plus contract round trips.
func escape(value string) string {
	return strings.ReplaceAll(url.PathEscape(value), "+", "%2B")
}

type execOpener struct{ goos string }

func (o execOpener) command() string {
	if o.goos == "darwin" {
		return "open"
	}
	return "xdg-open"
}

func (o execOpener) OpenPath(path string) error {
	return exec.Command(o.command(), path).Run()
}

func (o execOpener) OpenURL(rawURL string) error {
	return exec.Command(o.command(), rawURL).Run()
}

const commandUsage = `Crow terminal ingress and migration

Usage:
  crow capture --title <title> [--origin O] [--body TEXT] [--url HTTP(S)]
              [--link linkage://open?id=...] [--new-markdown] [--request-id ID]
              [--staged TOKEN] [--folder DIR] [--json]
  crow capture --resume <pending-id> --title <title>
  crow capture-url <crow://add-card?...>
  crow handle-url <crow://...|linkage://...>   platform URL-handler entry
  crow inbox list [--filed] [--json]
  crow inbox file <id> --workflow <name> [--folder DIR]
  crow inbox file <id> --board <path> --column <1-based> [--folder DIR]
  crow inbox remove <id>
  crow inbox resume <id> --title <title>
  crow inbox cancel <id>
  crow card create --title <title> [--board PATH] [--column 1-based] [--json]
  crow card intake-context [--session KEY] [--board PATH] [--json]
  crow card intake-create --session KEY --operation-key ID
                       --revision SHA256 --column 1-based --column-title TITLE
                       --title TITLE [--intent other|specification|implementation]
                       [--request TEXT] [--board PATH] [--json]
  crow card status --status <input_required|working|done|error>
                       [--note PATH] [--detail TEXT] [--json]
  crow card body --expected SHA256 [--note PATH] [--file PATH] [--json]
                       (replacement Markdown body from stdin or --file)
  crow card move --to <existing-column-heading> [--note PATH] [--board PATH]
                       [--expected SHA256] [--json]
  crow card roles [--note PATH] [--config PATH] [--json]
                       [--override role=harness/provider/model ...]
  crow card complete --result TEXT [--verification TEXT] [--limitations TEXT]
                       [--note PATH] [--board PATH] [--json]
  crow link import [--plist PATH] [--json]
  crow link list [--json]
  crow link open <id|linkage://open?...>
  crow link capture [--action ACTION] [--json]
  crow link store (--url URL | --path PATH) [--title T] [--action ACTION] [--json]
  crow link copy <id> [--action ACTION] [--json]
  crow link loop <id>
  crow link relink <id> --path PATH [--json]
  crow link prefs [--json|--agent|--agent-json]
  crow migrate-native <native-workspace-copy.json> [--output PATH]
                      [--force] [--dry-run] [--json]
  crow automation status [--json]
  crow automation acknowledge [--json]
  crow automation dispatch --column <id> --card <key> --title T --revision R
                      [--kind added|edited|removed] [--origin O] [--tags a,b]
                      [--note PATH] [--link-plugin P] [--link-type T]
                      [--rule ID] [--json]
  crow automation poll [--json]
  crow automation complete --run <id> [--json]
  crow orchestration adapters [--json]
  crow orchestration run create --note PATH --board PATH [--id ID]
                       [--repository PATH] [--worktree PATH] [--branch NAME]
                       [--commit SHA] [--base COMMIT] [--phase PHASE] [--config PATH]
                       [--override role=harness,provider,model] [--json]
  crow orchestration run bind <id> [--repository PATH] [--worktree PATH]
                       [--branch NAME] [--commit SHA] [--json]
  crow orchestration run show <id> [--json] | list [--json]
  crow orchestration run phase <id> <phase> [--json]
  crow orchestration run evidence <id> --kind KIND --summary TEXT
                       [--role ROLE] [--commit SHA] [--json]
  crow orchestration run start <id> <role> (--prompt TEXT | --prompt-file PATH)
                       [--workdir DIR] [--json]
  crow orchestration run status <id> <role> [--json]
  crow orchestration run output <id> <role> [--max-bytes N] [--json]
  crow orchestration run cancel <id> <role> [--json]
  crow orchestration run resume <id> <role> (--prompt TEXT | --prompt-file PATH)
                       [--workdir DIR] [--json]
  crow orchestration run reconcile <id> <role> --state STATE [--thread ID]
                       [--detail TEXT] [--json]
  crow orchestration run merge <id> --expected-main SHA
                       [--commit SHA] [--repository PATH] [--main-worktree PATH]
                       [--worktree PATH] [--branch NAME] [--json]
  crow orchestration run no-merge <id> --reason TEXT [--json]
  crow settings show [--json]
  crow settings set [--automation-folder DIR] [--t3-projects PATH] [--agent-provider pi|codex|claude|opencode]
                      [--t3-cli PATH] [--json]
  crow t3 draft --project <id> [--title T] [--payload TEXT] [--json]
  crow t3 start --project <id> --card <key> [--column ID] [--title T]
                      [--payload TEXT] [--board-title TEXT]
                      [--board-revision REV] [--json]
  crow t3 status [--json]
  crow t3 complete (--card <key> | --card-id <id> --board <path>) [--json]
  crow t3 poll [--json]
  crow host serve --root DIR [--workspace PATH]   detached session host
  crow host status|snapshot|stop [--root DIR] [--json]

Exit codes: 0 success, 2 incomplete capture retained for recovery, 1 failure.
CROW_WORKSPACE_PATH selects the terminal workspace. Intake journals are stored
under the session host root. CROW_CAPTURE_STAGING,
CROW_CAPTURE_ATTACHMENTS, CROW_INBOX_FOLDER, CROW_SESSION_ROOT,
CROW_KEYBINDINGS_PATH and CROW_PROJECT_FOLDERS_PATH override the matching roots.
Roles resolve from optional note front matter orchestrator/implementer/verifier,
roles.json beside the workspace or CROW_ROLES_PATH, then shipped defaults.
Crow agent sessions also supply CROW_CARD_NOTE, CROW_CARD_KEY, CROW_BOARD_PATH,
CROW_COLUMN_KEY, CROW_BOARD_COLUMN, CROW_SESSION_KEY and CROW_CLI_PATH.
`
