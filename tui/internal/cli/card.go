package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"crow/tui/internal/agentboard"
	"crow/tui/internal/host"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
)

func runCard(args []string, env Env) int {
	if len(args) == 0 {
		return fail(env, errors.New("card needs create or status"))
	}
	h, err := openHost(env)
	if err != nil {
		return fail(env, err)
	}
	switch args[0] {
	case "create":
		return cardCreate(args[1:], env, h)
	case "status":
		return cardStatus(args[1:], env, h)
	default:
		return fail(env, fmt.Errorf("unknown card command %q; choose create or status", args[0]))
	}
}

func cardCreate(args []string, env Env, h *host.Host) int {
	flags := flag.NewFlagSet("card create", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	board := flags.String("board", strings.TrimSpace(env.Getenv("CROW_BOARD_PATH")), "destination Obsidian board")
	column := flags.String("column", strings.TrimSpace(env.Getenv("CROW_BOARD_COLUMN")), "one-based destination column")
	title := flags.String("title", "", "new card and note title")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 0 {
		return fail(env, errors.New("card create accepts flags only"))
	}
	if strings.TrimSpace(*column) == "" {
		*column = "1"
	}
	ordinal, err := strconv.Atoi(*column)
	if err != nil || ordinal < 1 {
		return fail(env, errors.New("--column must be a one-based column number"))
	}
	snapshot, err := safeio.Read(*board)
	if err != nil {
		return fail(env, err)
	}
	boardProjection := markdown.ParseBoard(snapshot.Text)
	if ordinal > len(boardProjection.Columns) {
		return fail(env, fmt.Errorf("column %d does not exist; the board has %d column(s)", ordinal, len(boardProjection.Columns)))
	}
	result, err := agentboard.Create(agentboard.CreateRequest{
		BoardPath: *board, Title: *title, ColumnID: boardProjection.Columns[ordinal-1].ID,
		Expected: snapshot.Revision, Now: env.Now(), Guard: h.GuardAgentBoard,
	})
	if err != nil {
		return fail(env, err)
	}
	if *asJSON {
		output(env, map[string]any{
			"notePath": result.NotePath, "noteName": result.NoteName,
			"boardPath": result.BoardPath, "cardKey": result.CardKey, "columnKey": result.ColumnKey,
			"itemID": result.ItemID, "columnID": result.ColumnID,
			"boardRevision": result.BoardSnapshot.Revision.String(), "agentStatus": agentboard.StatusInputRequired,
		})
		return 0
	}
	fmt.Fprintf(env.Stdout, "Created %s in %s column %d. Card: %s\n", result.NotePath, result.BoardPath, ordinal, result.CardKey)
	return 0
}

func cardStatus(args []string, env Env, h *host.Host) int {
	flags := flag.NewFlagSet("card status", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	note := flags.String("note", strings.TrimSpace(env.Getenv("CROW_CARD_NOTE")), "supporting Markdown note")
	status := flags.String("status", "", "input_required, working, done or error")
	detail := flags.String("detail", "", "current question, progress, result or actionable error")
	board := flags.String("board", strings.TrimSpace(env.Getenv("CROW_BOARD_PATH")), "originating board path")
	card := flags.String("card", strings.TrimSpace(env.Getenv("CROW_CARD_KEY")), "originating card key")
	column := flags.String("column", strings.TrimSpace(env.Getenv("CROW_COLUMN_KEY")), "originating column key")
	session := flags.String("session", strings.TrimSpace(env.Getenv("CROW_SESSION_KEY")), "stable session key")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 0 {
		return fail(env, errors.New("card status accepts flags only"))
	}
	result, err := agentboard.SetStatus(agentboard.StatusRequest{
		NotePath: *note, Status: agentboard.Status(*status), Detail: *detail,
		BoardPath: *board, CardKey: *card, ColumnKey: *column, SessionKey: *session,
		Now: env.Now(), Guard: h.GuardAgentNote,
	})
	if err != nil {
		return fail(env, err)
	}
	if *asJSON {
		output(env, map[string]any{
			"notePath": result.NotePath, "status": result.Status, "changed": result.Changed,
			"revision": result.Snapshot.Revision.String(),
		})
		return 0
	}
	fmt.Fprintf(env.Stdout, "%s: agent_status=%s\n", result.NotePath, result.Status)
	return 0
}
