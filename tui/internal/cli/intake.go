package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"crow/tui/internal/agentboard"
	"crow/tui/internal/handoff"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
	"crow/tui/internal/sessions"
)

type intakeSessionContext struct {
	client    *sessions.Client
	key       string
	view      sessions.SessionView
	boardPath string
	request   string
	project   string
}

func canonicalIntakeBoardPath(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("the authenticated intake session has no board target")
	}
	absolute, err := filepath.Abs(trimmed)
	if err != nil {
		return "", fmt.Errorf("the session board path could not be resolved: %w", err)
	}
	absolute = filepath.Clean(absolute)
	if !strings.EqualFold(filepath.Ext(absolute), ".md") {
		return "", fmt.Errorf("the session board must be a Markdown file: %s", trimmed)
	}
	return absolute, nil
}

func intakePathIdentity(path string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return ""
	}
	absolute, err := filepath.Abs(trimmed)
	if err != nil {
		absolute = filepath.Clean(trimmed)
	}
	if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
		return filepath.Clean(resolved)
	}
	return filepath.Clean(absolute)
}

func sameIntakePath(left, right string) bool {
	return intakePathIdentity(left) == intakePathIdentity(right)
}

// lookupIntakeSession uses the already-running session host and its durable
// provisional/intake session as the authority for the board target and the
// initial request. It never starts a host, guesses a board or opens arbitrary
// paths supplied on the command line.
func lookupIntakeSession(env Env, sessionKey, expectedBoard string) (intakeSessionContext, error) {
	key := strings.TrimSpace(sessionKey)
	if key == "" {
		return intakeSessionContext{}, errors.New("a session key is required (use --session or CROW_SESSION_KEY)")
	}
	root, err := hostRoot(env, "")
	if err != nil {
		return intakeSessionContext{}, err
	}
	client, ok := sessions.AttachExisting(root)
	if !ok || client == nil {
		return intakeSessionContext{}, errors.New("the session host is unavailable; open the intake conversation in Crow before retrying")
	}
	response, err := client.Do(sessions.Request{Op: "lookup-session", Key: key})
	if err != nil {
		return intakeSessionContext{}, fmt.Errorf("the session host is unavailable: %w", err)
	}
	if response.Error != "" {
		return intakeSessionContext{}, errors.New(response.Error)
	}
	if response.Session == nil {
		return intakeSessionContext{}, fmt.Errorf("intake session not found: %s", key)
	}
	view := *response.Session
	if view.Kind != sessions.SessionKindProvisional || view.Intake == nil {
		return intakeSessionContext{}, errors.New("the session is not a provisional intake conversation")
	}
	if view.Key != key && view.Intake.ProvisionalKey != key {
		return intakeSessionContext{}, fmt.Errorf("the session host returned mismatched session key %q for %q", view.Key, key)
	}
	boardPath, err := canonicalIntakeBoardPath(view.BoardPath)
	if err != nil {
		return intakeSessionContext{}, err
	}
	if strings.TrimSpace(expectedBoard) != "" && !sameIntakePath(boardPath, expectedBoard) {
		return intakeSessionContext{}, fmt.Errorf("session %q is bound to board %s, not %s", key, boardPath, strings.TrimSpace(expectedBoard))
	}
	request := view.Intake.InitialPrompt
	if strings.TrimSpace(request) == "" {
		return intakeSessionContext{}, errors.New("the intake session has no initial request to record")
	}
	project, err := agentboard.NormalizeProject(view.Project)
	if err != nil {
		return intakeSessionContext{}, fmt.Errorf("the intake session project is invalid: %w", err)
	}
	return intakeSessionContext{client: client, key: key, view: view, boardPath: boardPath, request: request, project: project}, nil
}

type intakeContextColumn struct {
	Ordinal   int    `json:"ordinal"`
	Title     string `json:"title"`
	ColumnID  int    `json:"columnID"`
	ColumnKey string `json:"columnKey"`
	Cards     int    `json:"cards"`
}

func cardIntakeContext(args []string, env Env) int {
	flags := flag.NewFlagSet("card intake-context", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	session := flags.String("session", strings.TrimSpace(env.Getenv("CROW_SESSION_KEY")), "authenticated provisional intake session key")
	board := flags.String("board", strings.TrimSpace(env.Getenv("CROW_BOARD_PATH")), "expected board path (must match the session board)")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 0 {
		return fail(env, errors.New("card intake-context accepts flags only"))
	}
	context, err := lookupIntakeSession(env, *session, *board)
	if err != nil {
		return fail(env, err)
	}
	snapshot, err := safeio.Read(context.boardPath)
	if err != nil {
		return fail(env, fmt.Errorf("the authenticated session board could not be read: %w", err))
	}
	boardProject, err := agentboard.BoardProject(snapshot.Text)
	if err != nil {
		return fail(env, fmt.Errorf("the authenticated session board project metadata is invalid: %w", err))
	}
	if boardProject != context.project {
		return fail(env, fmt.Errorf("the board project %q does not match the intake session project %q; review the board and retry", boardProject, context.project))
	}
	if !markdown.IsKanbanBoard(snapshot.Text) {
		return fail(env, errors.New("the authenticated session board lacks an Obsidian Kanban board marker"))
	}
	boardProjection := markdown.ParseBoard(snapshot.Text)
	columns := make([]intakeContextColumn, 0, len(boardProjection.Columns))
	for index, column := range boardProjection.Columns {
		columns = append(columns, intakeContextColumn{
			Ordinal:   index + 1,
			Title:     column.Title,
			ColumnID:  column.ID,
			ColumnKey: handoff.BoardKey(context.boardPath, column.ID),
			Cards:     len(column.Cards),
		})
	}
	payload := map[string]any{
		"sessionKey":     context.view.Key,
		"provisionalKey": context.view.Intake.ProvisionalKey,
		"kind":           context.view.Kind,
		"associated":     context.view.Intake.Associated,
		"notePath":       context.view.NotePath,
		"title":          context.view.Title,
		"request":        context.request,
		"boardPath":      context.boardPath,
		"boardRevision":  snapshot.Revision.String(),
		"columns":        columns,
	}
	if boardProject != "" {
		payload["project"] = boardProject
	}
	if *asJSON {
		output(env, payload)
		return 0
	}
	fmt.Fprintf(env.Stdout, "Board: %s\nRevision: %s\nSession: %s\n", context.boardPath, snapshot.Revision.String(), context.view.Key)
	if boardProject != "" {
		fmt.Fprintf(env.Stdout, "Project: %s\n", boardProject)
	}
	if context.view.Intake.Associated {
		fmt.Fprintf(env.Stdout, "Associated note: %s\n", context.view.NotePath)
	} else {
		fmt.Fprintln(env.Stdout, "Associated note: none yet")
	}
	fmt.Fprintf(env.Stdout, "Initial request: %s\n", context.request)
	for _, column := range columns {
		fmt.Fprintf(env.Stdout, "  %d. %s (%d card(s))\n", column.Ordinal, column.Title, column.Cards)
	}
	return 0
}
