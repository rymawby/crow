package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"crow/tui/internal/capture"
	"crow/tui/internal/ingress"
	"crow/tui/internal/linkage"
	"crow/tui/internal/workspace"
)

type linkActionOutcome struct {
	Message  string
	Entry    linkage.Entry
	TargetID string
	Inbox    *ingress.Result
}

func runLinkCapture(args []string, env Env) int {
	flags := flag.NewFlagSet("link capture", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	actionRaw := flags.String("action", "", "copyLinkage, copyMarkdown, copyFolder, copyFile, loop or sendToInbox")
	asJSON := flags.Bool("json", false, "print JSON")
	if err := flags.Parse(args); err != nil {
		return fail(env, err)
	}
	action, hasAction, err := parseLinkAction(*actionRaw)
	if err != nil {
		return fail(env, err)
	}
	if env.Capturer == nil {
		return fail(env, errors.New("frontmost-app capture is not available on this platform. Set CROW_LINKAGE_CAPTURE_CMD to an explicit capture adapter, or use `crow capture --path`/`crow capture --url`."))
	}
	reference, err := env.Capturer.CaptureFrontmost()
	if err != nil {
		return fail(env, err)
	}
	path, err := workspacePath(env)
	if err != nil {
		return fail(env, err)
	}
	now := env.Now()
	var entry linkage.Entry
	if err := workspace.Mutate(path, func(ws *workspace.Workspace) error {
		ws.LinkageEntries, entry, _ = linkage.Record(ws.LinkageEntries, reference, now)
		return nil
	}); err != nil {
		return fail(env, err)
	}
	outcome := linkActionOutcome{
		Message: fmt.Sprintf("Captured “%s” (%s). Pass --action for a headless action, or open the TUI chooser with ctrl+l.", entryTitle(entry), entry.Reference.PluginID),
		Entry:   entry,
	}
	if hasAction {
		outcome, err = runLinkAction(env, path, entry, action, now)
		if err != nil {
			return fail(env, err)
		}
	}
	return printLinkOutcome(env, outcome, *asJSON)
}

func runLinkStore(args []string, env Env) int {
	flags := flag.NewFlagSet("link store", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	rawURL := flags.String("url", "", "URL reference")
	rawPath := flags.String("path", "", "file path reference")
	title := flags.String("title", "", "human title")
	actionRaw := flags.String("action", string(linkage.DefaultAction), "chooser action")
	asJSON := flags.Bool("json", false, "print JSON")
	if err := flags.Parse(args); err != nil {
		return fail(env, err)
	}
	reference, err := storeReference(strings.TrimSpace(*rawURL), strings.TrimSpace(*rawPath), strings.TrimSpace(*title))
	if err != nil {
		return fail(env, err)
	}
	action, ok := linkage.ParseAction(*actionRaw)
	if !ok {
		return fail(env, fmt.Errorf("the Linkage action %q is not supported", *actionRaw))
	}
	if !action.Supported(reference) {
		return fail(env, fmt.Errorf("the Linkage action %q does not apply to this reference", action))
	}
	path, err := workspacePath(env)
	if err != nil {
		return fail(env, err)
	}
	now := env.Now()
	var entry linkage.Entry
	if err := workspace.Mutate(path, func(ws *workspace.Workspace) error {
		ws.LinkageEntries, entry, _ = linkage.Record(ws.LinkageEntries, reference, now)
		return nil
	}); err != nil {
		return fail(env, err)
	}
	outcome, err := runLinkAction(env, path, entry, action, now)
	if err != nil {
		return fail(env, err)
	}
	return printLinkOutcome(env, outcome, *asJSON)
}

func runLinkCopy(args []string, env Env) int {
	flags := flag.NewFlagSet("link copy", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	actionRaw := flags.String("action", string(linkage.DefaultAction), "chooser action")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 1 {
		return fail(env, errors.New("link copy needs one entry id"))
	}
	action, ok := linkage.ParseAction(*actionRaw)
	if !ok {
		return fail(env, fmt.Errorf("the Linkage action %q is not supported", *actionRaw))
	}
	entry, path, err := loadLinkEntry(env, positionals[0])
	if err != nil {
		return fail(env, err)
	}
	outcome, err := runLinkAction(env, path, entry, action, env.Now())
	if err != nil {
		return fail(env, err)
	}
	return printLinkOutcome(env, outcome, *asJSON)
}

func runLinkLoop(args []string, env Env) int {
	if len(args) != 1 {
		return fail(env, errors.New("link loop needs one entry id"))
	}
	entry, path, err := loadLinkEntry(env, args[0])
	if err != nil {
		return fail(env, err)
	}
	outcome, err := runLinkAction(env, path, entry, linkage.ActionLoop, env.Now())
	if err != nil {
		return fail(env, err)
	}
	return printLinkOutcome(env, outcome, false)
}

func runLinkRelink(args []string, env Env) int {
	flags := flag.NewFlagSet("link relink", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	rawPath := flags.String("path", "", "current file path")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 1 || strings.TrimSpace(*rawPath) == "" {
		return fail(env, errors.New("link relink needs one entry id and --path"))
	}
	path, err := workspacePath(env)
	if err != nil {
		return fail(env, err)
	}
	var entry linkage.Entry
	if err := workspace.Mutate(path, func(ws *workspace.Workspace) error {
		updated, err := linkage.Relink(ws.LinkageEntries, positionals[0], *rawPath)
		if err != nil {
			return err
		}
		ws.LinkageEntries = updated
		entry, _ = linkEntryByID(ws.LinkageEntries, positionals[0])
		return nil
	}); err != nil {
		return fail(env, err)
	}
	if *asJSON {
		output(env, map[string]any{"message": "Relinked the Linkage entry. Its UUID and loops were kept.", "entry": entry})
		return 0
	}
	fmt.Fprintln(env.Stdout, "Relinked the Linkage entry. Its UUID and loops were kept.")
	return 0
}

func runLinkPrefs(args []string, env Env) int {
	flags := flag.NewFlagSet("link prefs", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	asJSON := flags.Bool("json", false, "print JSON")
	agent := flags.Bool("agent", false, "print macOS agent arguments")
	agentJSON := flags.Bool("agent-json", false, "print flat macOS agent preferences")
	if err := flags.Parse(args); err != nil {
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
	if *agentJSON {
		payload := map[string]any{}
		if ws.LinkageActionHotkey != nil {
			payload["captureKeyCode"] = ws.LinkageActionHotkey.KeyCode
			payload["captureModifiers"] = ws.LinkageActionHotkey.ModifierFlagsRaw
		}
		if ws.LinkageHistoryHotkey != nil {
			payload["historyKeyCode"] = ws.LinkageHistoryHotkey.KeyCode
			payload["historyModifiers"] = ws.LinkageHistoryHotkey.ModifierFlagsRaw
		}
		if ws.LinkageLaunchAtLogin != nil {
			payload["launchAtLogin"] = *ws.LinkageLaunchAtLogin
		}
		output(env, payload)
		return 0
	}
	if *agent {
		var parts []string
		if ws.LinkageActionHotkey != nil {
			parts = append(parts, "--capture-keycode", fmt.Sprint(ws.LinkageActionHotkey.KeyCode), "--capture-modifiers", fmt.Sprint(ws.LinkageActionHotkey.ModifierFlagsRaw))
		}
		if ws.LinkageHistoryHotkey != nil {
			parts = append(parts, "--history-keycode", fmt.Sprint(ws.LinkageHistoryHotkey.KeyCode), "--history-modifiers", fmt.Sprint(ws.LinkageHistoryHotkey.ModifierFlagsRaw))
		}
		fmt.Fprintln(env.Stdout, strings.Join(parts, " "))
		return 0
	}
	if *asJSON {
		output(env, map[string]any{
			"actionHotkey":  ws.LinkageActionHotkey,
			"historyHotkey": ws.LinkageHistoryHotkey,
			"launchAtLogin": ws.LinkageLaunchAtLogin,
		})
		return 0
	}
	action := "not recorded"
	if ws.LinkageActionHotkey != nil {
		action = ws.LinkageActionHotkey.DisplayString()
	}
	history := "not recorded"
	if ws.LinkageHistoryHotkey != nil {
		history = ws.LinkageHistoryHotkey.DisplayString()
	}
	launch := "not recorded"
	if ws.LinkageLaunchAtLogin != nil {
		launch = fmt.Sprint(*ws.LinkageLaunchAtLogin)
	}
	fmt.Fprintf(env.Stdout, "capture\t%s\nhistory\t%s\nlaunchAtLogin\t%s\n", action, history, launch)
	return 0
}

func handleLinkageURL(raw string, env Env) int {
	request, err := linkage.ParseURL(raw)
	if err != nil {
		return fail(env, err)
	}
	switch request.Kind {
	case linkage.KindOpen:
		path, err := workspacePath(env)
		if err != nil {
			return fail(env, err)
		}
		ws, err := workspace.Load(path)
		if err != nil {
			return fail(env, err)
		}
		reference, err := linkage.ResolveURLWith(raw, ws.LinkageEntries, env.Bookmarks)
		if err != nil {
			return fail(env, err)
		}
		if err := linkage.OpenWith(reference, env.Opener, env.Bookmarks); err != nil {
			return fail(env, err)
		}
		fmt.Fprintf(env.Stdout, "Opened %s.\n", reference.Title)
		return 0
	case linkage.KindHistory:
		return fail(env, errors.New("open Linkage history in the terminal UI with ctrl+l; the headless handler cannot show a browser"))
	case linkage.KindCapture:
		var args []string
		if request.HasAction {
			args = append(args, "--action", string(request.Action))
		}
		return runLinkCapture(args, env)
	case linkage.KindStore:
		var args []string
		if request.Reference != nil {
			if value := request.Reference.Payload["path"]; value != "" {
				args = append(args, "--path", value)
			} else if value := request.Reference.Payload["url"]; value != "" {
				args = append(args, "--url", value)
			}
		}
		if request.Title != "" {
			args = append(args, "--title", request.Title)
		}
		action := request.Action
		if !request.HasAction {
			action = linkage.DefaultAction
		}
		args = append(args, "--action", string(action))
		return runLinkStore(args, env)
	default:
		return fail(env, linkage.ErrUnsupportedURL)
	}
}

func runLinkAction(env Env, path string, entry linkage.Entry, action linkage.Action, now time.Time) (linkActionOutcome, error) {
	outcome := linkActionOutcome{Entry: entry}
	switch action {
	case linkage.ActionCopyLinkage, linkage.ActionCopyMarkdown, linkage.ActionCopyFolder, linkage.ActionCopyFile:
		result, err := linkage.Copy(action, entry, now)
		if err != nil {
			return outcome, err
		}
		if env.Clipboard == nil {
			return outcome, linkage.ErrNoClipboard
		}
		if err := env.Clipboard.WriteText(result.Clipboard); err != nil {
			return outcome, fmt.Errorf("the clipboard could not be written: %w", err)
		}
		if err := workspace.Mutate(path, func(ws *workspace.Workspace) error {
			if result.New {
				ws.LinkageEntries = append([]linkage.Entry{result.Entry}, ws.LinkageEntries...)
				return nil
			}
			for index := range ws.LinkageEntries {
				if strings.EqualFold(ws.LinkageEntries[index].ID, result.Entry.ID) {
					ws.LinkageEntries[index] = result.Entry
					return nil
				}
			}
			ws.LinkageEntries = append(ws.LinkageEntries, result.Entry)
			return nil
		}); err != nil {
			return outcome, err
		}
		outcome.Entry = result.Entry
		outcome.Message = "Copied " + strings.ToLower(action.Label()) + "."
		if result.IsFileURL {
			outcome.Message = "Copied the file URL."
		}
		return outcome, nil
	case linkage.ActionLoop:
		if env.Clipboard == nil {
			return outcome, linkage.ErrNoClipboard
		}
		text, err := env.Clipboard.ReadText()
		if err != nil {
			return outcome, fmt.Errorf("the clipboard could not be read: %w", err)
		}
		targetID := ""
		if err := workspace.Mutate(path, func(ws *workspace.Workspace) error {
			updated, id, err := linkage.Loop(ws.LinkageEntries, entry.ID, text, now)
			if err != nil {
				return err
			}
			ws.LinkageEntries = updated
			targetID = id
			return nil
		}); err != nil {
			return outcome, err
		}
		outcome.TargetID = targetID
		outcome.Message = "Looped “" + entryTitle(entry) + "” ↔ “" + linkEntryTitleByID(path, targetID) + "”."
		return outcome, nil
	case linkage.ActionSendToInbox:
		service, err := captureService(env, "")
		if err != nil {
			return outcome, err
		}
		reference := linkage.DescribeWith(entry.Reference, env.Bookmarks)
		reference.EntryID = entry.ID
		title := strings.TrimSpace(reference.Title)
		if title == "" {
			title = entry.ID
		}
		result, err := service.CaptureRequest(capture.Request{
			Title:     title,
			Origin:    "Linkage",
			RawLink:   linkage.MakeOpenURL(entry.ID),
			Link:      &reference,
			RequestID: linkage.InboxRequestID(entry.ID),
		})
		if err != nil {
			return outcome, err
		}
		outcome.Inbox = &result
		outcome.Message = result.Message
		return outcome, nil
	default:
		return outcome, fmt.Errorf("the Linkage action %q is not supported", action)
	}
}

func parseLinkAction(raw string) (linkage.Action, bool, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false, nil
	}
	action, ok := linkage.ParseAction(raw)
	if !ok {
		return "", false, fmt.Errorf("the Linkage action %q is not supported", raw)
	}
	return action, true, nil
}

func storeReference(rawURL, rawPath, title string) (linkage.Reference, error) {
	if (rawURL == "") == (rawPath == "") {
		return linkage.Reference{}, errors.New("link store needs exactly one --url or --path")
	}
	if rawURL != "" {
		parsed, err := url.Parse(rawURL)
		if err != nil || parsed.Scheme == "" {
			return linkage.Reference{}, errors.New("that Linkage URL target is not a valid URL")
		}
		return linkage.ReferenceForURL(rawURL, title), nil
	}
	path, err := filepath.Abs(rawPath)
	if err != nil {
		return linkage.Reference{}, err
	}
	return linkage.Reference{PluginID: "finder", Payload: map[string]string{"path": filepath.Clean(path)}}, nil
}

func loadLinkEntry(env Env, id string) (linkage.Entry, string, error) {
	path, err := workspacePath(env)
	if err != nil {
		return linkage.Entry{}, "", err
	}
	ws, err := workspace.Load(path)
	if err != nil {
		return linkage.Entry{}, "", err
	}
	entry, ok := linkEntryByID(ws.LinkageEntries, id)
	if !ok {
		return linkage.Entry{}, "", fmt.Errorf("the Linkage entry %s is not in the imported history", id)
	}
	return entry, path, nil
}

func linkEntryByID(entries []linkage.Entry, id string) (linkage.Entry, bool) {
	for _, entry := range entries {
		if strings.EqualFold(entry.ID, id) {
			return entry, true
		}
	}
	return linkage.Entry{}, false
}

func linkEntryTitleByID(workspacePath, id string) string {
	ws, err := workspace.Load(workspacePath)
	if err != nil {
		return id
	}
	if entry, ok := linkEntryByID(ws.LinkageEntries, id); ok {
		return entryTitle(entry)
	}
	return id
}

func entryTitle(entry linkage.Entry) string {
	if title := strings.TrimSpace(linkage.Describe(entry.Reference).Title); title != "" {
		return title
	}
	return entry.ID
}

func printLinkOutcome(env Env, outcome linkActionOutcome, asJSON bool) int {
	if asJSON {
		payload := map[string]any{
			"message": outcome.Message,
			"entry":   outcome.Entry,
		}
		if outcome.TargetID != "" {
			payload["targetID"] = outcome.TargetID
		}
		if outcome.Inbox != nil {
			payload["inbox"] = outcome.Inbox
		}
		output(env, payload)
	} else {
		fmt.Fprintln(env.Stdout, outcome.Message)
	}
	if outcome.Inbox != nil && outcome.Inbox.Pending != nil {
		fmt.Fprintln(env.Stderr, outcome.Inbox.Message)
		return 2
	}
	return 0
}
