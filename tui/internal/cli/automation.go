package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"crow/tui/internal/automation"
	"crow/tui/internal/handoff"
	"crow/tui/internal/host"
	"crow/tui/internal/markdown"
)

func openHost(env Env) (*host.Host, error) {
	path, err := workspacePath(env)
	if err != nil {
		return nil, err
	}
	return host.Open(host.Options{
		WorkspacePath:  path,
		Getenv:         env.Getenv,
		GOOS:           env.GOOS,
		Now:            env.Now,
		ScriptExecutor: env.ScriptExecutor,
		T3Launcher:     env.T3Launcher,
		T3Runner:       env.T3Runner,
		T3CLI:          env.T3CLI,
	})
}

func runAutomation(args []string, env Env) int {
	if len(args) == 0 {
		return fail(env, errors.New("automation needs status, acknowledge, dispatch, poll or complete"))
	}
	h, err := openHost(env)
	if err != nil {
		return fail(env, err)
	}
	switch args[0] {
	case "status":
		return automationStatus(args[1:], env, h)
	case "acknowledge":
		return automationAcknowledge(args[1:], env, h)
	case "dispatch":
		return automationDispatch(args[1:], env, h)
	case "poll":
		return automationPoll(args[1:], env, h)
	case "complete":
		return automationComplete(args[1:], env, h)
	default:
		return fail(env, fmt.Errorf("unknown automation command %q", args[0]))
	}
}

func automationStatus(args []string, env Env, h *host.Host) int {
	flags := flag.NewFlagSet("automation status", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, _ := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	status, err := h.AutomationStatus()
	if err != nil {
		return fail(env, err)
	}
	if *asJSON {
		output(env, status)
		return 0
	}
	state := "disabled until acknowledged"
	if status.RuleCount == 0 {
		state = "no rules configured"
	} else if status.Enabled {
		state = "enabled"
	}
	fmt.Fprintf(env.Stdout, "Automation %s · %d rule(s) · %s\n", state, status.RuleCount, status.RulesPath)
	if status.AcknowledgedRevision != "" {
		fmt.Fprintf(env.Stdout, "Acknowledged revision: %s\n", short(status.AcknowledgedRevision))
	}
	for _, change := range status.Pending {
		label := "Needs acknowledgment: "
		if change.Kind == automation.ChangeBinding {
			label = "Binding needs review: "
		}
		message := strings.TrimSpace(change.Message)
		if message == "" {
			message = "Automation changes need acknowledgment."
		}
		fmt.Fprintln(env.Stdout, label+message)
	}
	for _, run := range status.ActiveRuns {
		fmt.Fprintf(env.Stdout, "Active: %s · %s · %s", run.RuleName, run.CardKey, run.State)
		if run.ThreadID != "" {
			fmt.Fprintf(env.Stdout, " · thread %s", run.ThreadID)
		}
		fmt.Fprintln(env.Stdout)
	}
	if status.RulesError != "" {
		fmt.Fprintln(env.Stdout, "Rules error: "+status.RulesError)
	}
	return 0
}

func automationAcknowledge(args []string, env Env, h *host.Host) int {
	flags := flag.NewFlagSet("automation acknowledge", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, _ := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	status, err := h.AcknowledgeAutomation()
	if err != nil {
		return fail(env, err)
	}
	if *asJSON {
		output(env, status)
		return 0
	}
	fmt.Fprintf(env.Stdout, "Acknowledged automation revision %s. New matching events may run.\n", short(status.AcknowledgedRevision))
	return 0
}

func automationDispatch(args []string, env Env, h *host.Host) int {
	flags := flag.NewFlagSet("automation dispatch", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	column := flags.String("column", "", "stable column identity, e.g. inbox, workflow:work or board:/path#2")
	card := flags.String("card", "", "stable card identity")
	title := flags.String("title", "", "card title")
	kind := flags.String("kind", "added", "added, edited or removed")
	origin := flags.String("origin", "", "self-reported origin")
	tags := flags.String("tags", "", "comma-separated tags")
	note := flags.String("note", "", "linked Markdown path for scalar front matter")
	sourcePath := flags.String("source-path", "", "owning board path for a board card event")
	cardText := flags.String("card-text", "", "board card task and details text for safe actions")
	linkPlugin := flags.String("link-plugin", "", "Linkage plugin identifier")
	linkType := flags.String("link-type", "", "Linkage reference type")
	revision := flags.String("revision", "", "stable observed-change revision")
	rule := flags.String("rule", "", "re-run one configured rule instead of a new event")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, _ := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	eventKind := automation.EventKind(strings.ToLower(strings.TrimSpace(*kind)))
	switch eventKind {
	case automation.EventAdded, automation.EventEdited, automation.EventRemoved:
	default:
		return fail(env, fmt.Errorf("unknown event kind %q", *kind))
	}
	event := automation.Event{
		Kind: eventKind, CardKey: strings.TrimSpace(*card), ColumnID: strings.TrimSpace(*column),
		ColumnName: columnLabel(*column), Title: *title, Origin: *origin,
		LinkPlugin: *linkPlugin, LinkType: *linkType,
		SourcePath: strings.TrimSpace(*sourcePath), CardText: *cardText,
	}
	for _, tag := range strings.Split(*tags, ",") {
		if trimmed := strings.TrimSpace(tag); trimmed != "" {
			event.Tags = append(event.Tags, trimmed)
		}
	}
	if strings.TrimSpace(*note) != "" {
		fields, err := frontMatterFromNote(*note)
		if err != nil {
			return fail(env, err)
		}
		event.FrontMatter = fields
	}
	var outcome host.DispatchOutcome
	var err error
	if strings.TrimSpace(*rule) != "" {
		outcome, err = h.Rerun(event, *rule)
	} else {
		outcome, err = h.DispatchCommitted(event, *revision)
	}
	if err != nil {
		return fail(env, err)
	}
	if *asJSON {
		output(env, outcome)
		return 0
	}
	if outcome.Duplicate {
		fmt.Fprintln(env.Stdout, "This observed change was already dispatched.")
		return 0
	}
	if len(outcome.Runs) == 0 {
		fmt.Fprintln(env.Stdout, "No matching enabled automation rule.")
		return 0
	}
	for _, run := range outcome.Runs {
		message := string(run.State) + " · " + run.RuleName
		if run.Message != "" {
			message += " · " + run.Message
		}
		fmt.Fprintln(env.Stdout, message)
	}
	if outcome.Warning != "" {
		fmt.Fprintln(env.Stderr, outcome.Warning)
	}
	return 0
}

func automationPoll(args []string, env Env, h *host.Host) int {
	flags := flag.NewFlagSet("automation poll", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, _ := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	result, err := h.RefreshThreads()
	if err != nil {
		return fail(env, err)
	}
	if *asJSON {
		output(env, result)
		return 0
	}
	fmt.Fprintf(env.Stdout, "Polled %d thread(s); %d settled; %d unknown.\n", result.Snapshots, len(result.Settled), len(result.Unknown))
	return 0
}

func automationComplete(args []string, env Env, h *host.Host) int {
	flags := flag.NewFlagSet("automation complete", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	runID := flags.String("run", "", "active automation run id")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, _ := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if strings.TrimSpace(*runID) == "" {
		return fail(env, errors.New("automation complete needs --run <id>; use automation status to list active ids"))
	}
	changed, err := h.CompleteRun(*runID)
	if err != nil {
		return fail(env, err)
	}
	if *asJSON {
		output(env, map[string]any{"completed": changed})
		return 0
	}
	if !changed {
		fmt.Fprintln(env.Stdout, "That automation run was no longer active.")
		return 0
	}
	fmt.Fprintln(env.Stdout, "Marked the automation task complete. Any external thread keeps running.")
	return 0
}

func runSettings(args []string, env Env) int {
	if len(args) == 0 {
		return fail(env, errors.New("settings needs show or set"))
	}
	h, err := openHost(env)
	if err != nil {
		return fail(env, err)
	}
	switch args[0] {
	case "show":
		flags := flag.NewFlagSet("settings show", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		asJSON := flags.Bool("json", false, "print JSON")
		flagArgs, _ := splitArgs(flags, args[1:])
		if err := flags.Parse(flagArgs); err != nil {
			return fail(env, err)
		}
		settings, err := h.Settings()
		if err != nil {
			return fail(env, err)
		}
		if *asJSON {
			output(env, settings)
			return 0
		}
		fmt.Fprintf(env.Stdout, "automationFolder: %s\n", settings.AutomationFolder)
		fmt.Fprintf(env.Stdout, "rules: %s\n", settings.RulesPath)
		fmt.Fprintf(env.Stdout, "t3Projects: %s\n", settings.T3ProjectsPath)
		fmt.Fprintf(env.Stdout, "t3CLI: %s\n", settings.T3CLIPath)
		fmt.Fprintf(env.Stdout, "agentDefaultProvider: %s\n", settings.AgentDefaultProvider)
		fmt.Fprintf(env.Stdout, "rolesConfigPath: %s\n", settings.RolesConfigPath)
		fmt.Fprintf(env.Stdout, "t3ProjectsConfigured: %d\n", len(settings.Projects))
		return 0
	case "set":
		flags := flag.NewFlagSet("settings set", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		folder := flags.String("automation-folder", "", "automation rules/scripts folder")
		projects := flags.String("t3-projects", "", "T3 project catalog path")
		cliPath := flags.String("t3-cli", "", "T3 CLI executable path")
		agentProvider := flags.String("agent-provider", "", "default agent provider: pi, codex, claude or opencode")
		asJSON := flags.Bool("json", false, "print JSON")
		flagArgs, _ := splitArgs(flags, args[1:])
		if err := flags.Parse(flagArgs); err != nil {
			return fail(env, err)
		}
		update := host.SettingsUpdate{}
		set := map[string]bool{}
		flags.Visit(func(entry *flag.Flag) { set[entry.Name] = true })
		if set["automation-folder"] {
			update.AutomationFolder = folder
		}
		if set["t3-projects"] {
			update.T3ProjectsPath = projects
		}
		if set["t3-cli"] {
			update.T3CLIPath = cliPath
		}
		if set["agent-provider"] {
			update.AgentDefaultProvider = agentProvider
		}
		if update.AutomationFolder == nil && update.T3ProjectsPath == nil && update.T3CLIPath == nil && update.AgentDefaultProvider == nil {
			return fail(env, errors.New("settings set needs --automation-folder, --t3-projects, --t3-cli or --agent-provider"))
		}
		settings, err := h.SaveSettings(update)
		if err != nil {
			return fail(env, err)
		}
		if *asJSON {
			output(env, settings)
			return 0
		}
		fmt.Fprintf(env.Stdout, "Saved settings. Automation folder: %s\n", settings.AutomationFolder)
		return 0
	default:
		return fail(env, fmt.Errorf("unknown settings command %q", args[0]))
	}
}

func runT3(args []string, env Env) int {
	if len(args) == 0 {
		return fail(env, errors.New("t3 needs start, draft, status, complete or poll"))
	}
	h, err := openHost(env)
	if err != nil {
		return fail(env, err)
	}
	switch args[0] {
	case "draft":
		return t3Draft(args[1:], env, h)
	case "start":
		return t3Start(args[1:], env, h)
	case "status":
		return t3Status(args[1:], env, h)
	case "complete":
		return t3Complete(args[1:], env, h)
	case "poll":
		return automationPoll(args[1:], env, h)
	default:
		return fail(env, fmt.Errorf("unknown t3 command %q", args[0]))
	}
}

func t3Draft(args []string, env Env, h *host.Host) int {
	flags := flag.NewFlagSet("t3 draft", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	project := flags.String("project", "", "configured T3 project id, title or repository")
	title := flags.String("title", "", "card title for {title} expansion")
	payload := flags.String("payload", "", "payload text")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, _ := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	outcome, err := h.Manual(host.ManualInput{
		Mode: handoff.ModePrepareDraft, Project: handoff.Project{ID: *project},
		Payload: *payload, Title: *title,
	})
	if err != nil {
		return fail(env, err)
	}
	if *asJSON {
		output(env, map[string]any{"url": outcome.Draft.URL, "text": outcome.Draft.Text})
		return 0
	}
	fmt.Fprintln(env.Stdout, outcome.Draft.URL)
	return 0
}

func t3Start(args []string, env Env, h *host.Host) int {
	flags := flag.NewFlagSet("t3 start", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	project := flags.String("project", "", "configured T3 project id, title or repository")
	card := flags.String("card", "", "stable card identity to track")
	column := flags.String("column", "", "stable column identity")
	title := flags.String("title", "", "run title and {title} expansion")
	payload := flags.String("payload", "", "payload text")
	boardTitle := flags.String("board-title", "", "board task text captured at launch")
	boardRevision := flags.String("board-revision", "", "board revision captured at launch")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, _ := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if strings.TrimSpace(*card) == "" {
		return fail(env, errors.New("t3 start needs --card so tracking attaches to the originating card"))
	}
	outcome, err := h.Manual(host.ManualInput{
		Mode: handoff.ModeStartAndTrack, Project: handoff.Project{ID: *project},
		Target: host.ManualTarget{
			CardKey: *card, ColumnID: *column, CardTitle: *boardTitle, CardRevision: *boardRevision,
		},
		Payload: *payload, Title: *title,
	})
	if err != nil {
		return fail(env, err)
	}
	if *asJSON {
		output(env, outcome)
		return 0
	}
	fmt.Fprintf(env.Stdout, "Started T3 Code run %s for %s.\n", outcome.Run.ThreadID, outcome.Run.CardKey)
	if !outcome.Persisted {
		fmt.Fprintln(env.Stderr, outcome.Warning)
	}
	return 0
}

func t3Status(args []string, env Env, h *host.Host) int {
	flags := flag.NewFlagSet("t3 status", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, _ := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	status, err := h.AutomationStatus()
	if err != nil {
		return fail(env, err)
	}
	var manual []automation.Run
	for _, run := range status.ActiveRuns {
		if run.IsManual() {
			manual = append(manual, run)
		}
	}
	if *asJSON {
		output(env, map[string]any{"active": manual, "trackedThreads": status.TrackedThreads})
		return 0
	}
	if len(manual) == 0 {
		fmt.Fprintln(env.Stdout, "No active T3 Code handoffs.")
		return 0
	}
	for _, run := range manual {
		fmt.Fprintf(env.Stdout, "%s\t%s\t%s\t%s\n", run.CardKey, run.ThreadID, run.StatusText(), run.Project)
	}
	return 0
}

func t3Complete(args []string, env Env, h *host.Host) int {
	flags := flag.NewFlagSet("t3 complete", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	card := flags.String("card", "", "stable card identity")
	cardID := flags.String("card-id", "", "workspace card membership id")
	board := flags.String("board", "", "Obsidian board path for a card-level completion")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, _ := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	count := 0
	var err error
	switch {
	case strings.TrimSpace(*card) != "":
		count, err = h.CompleteManual(*card)
	case strings.TrimSpace(*cardID) != "" && strings.TrimSpace(*board) != "":
		count, err = h.CompleteManualForCard(*cardID, *board)
	default:
		return fail(env, errors.New("t3 complete needs --card, or --card-id with --board"))
	}
	if err != nil {
		return fail(env, err)
	}
	if *asJSON {
		output(env, map[string]any{"completed": count})
		return 0
	}
	fmt.Fprintf(env.Stdout, "Cleared %d T3 Code tracking record(s). The T3 thread was not stopped.\n", count)
	return 0
}

func frontMatterFromNote(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return automation.FrontMatter(string(data)), nil
}

func columnLabel(column string) string {
	if workflow, ok := strings.CutPrefix(column, "workflow:"); ok {
		if parsed, ok := markdown.ParseWorkflow(workflow); ok {
			return parsed.Label()
		}
	}
	switch strings.ToLower(strings.TrimSpace(column)) {
	case "inbox":
		return "Inbox"
	default:
		return ""
	}
}

func short(revision string) string {
	if len(revision) > 12 {
		return revision[:12]
	}
	return revision
}
