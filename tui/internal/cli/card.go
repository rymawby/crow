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
		return fail(env, errors.New("card needs create, status, complete, body, move, roles, intake-context or intake-create"))
	}
	if (len(args) == 1 && (args[0] == "--help" || args[0] == "-h")) ||
		(len(args) == 2 && (args[1] == "--help" || args[1] == "-h")) {
		fmt.Fprint(env.Stdout, commandUsage)
		return 0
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
	case "complete":
		return cardComplete(args[1:], env, h)
	case "body":
		return cardBody(args[1:], env, h)
	case "move":
		return cardMove(args[1:], env, h)
	case "roles":
		return cardRoles(args[1:], env)
	case "intake-context":
		return cardIntakeContext(args[1:], env)
	case "intake-create":
		return cardIntakeCreate(args[1:], env, h)
	default:
		return fail(env, fmt.Errorf("unknown card command %q; choose create, status, complete, body, move, roles, intake-context or intake-create", args[0]))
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

func cardMove(args []string, env Env, h *host.Host) int {
	flags := flag.NewFlagSet("card move", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	note := flags.String("note", strings.TrimSpace(env.Getenv("CROW_CARD_NOTE")), "supporting Markdown note")
	board := flags.String("board", strings.TrimSpace(env.Getenv("CROW_BOARD_PATH")), "originating board path")
	to := flags.String("to", "", "unique existing destination column heading")
	expected := flags.String("expected", "", "optional reviewed SHA-256 board revision")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 0 {
		return fail(env, errors.New("card move accepts flags only"))
	}
	if strings.TrimSpace(*note) == "" || strings.TrimSpace(*board) == "" {
		return fail(env, errors.New("card move requires both --note and --board (or CROW_CARD_NOTE and CROW_BOARD_PATH)"))
	}
	if strings.TrimSpace(*to) == "" {
		return fail(env, errors.New("card move requires --to with an existing destination column heading"))
	}
	var revision safeio.Revision
	if strings.TrimSpace(*expected) != "" {
		parsed, err := parseCardBodyRevision(*expected)
		if err != nil {
			return fail(env, errors.New("--expected must be a 64-character SHA-256 board revision"))
		}
		revision = parsed
	}
	outcome, err := agentboard.Move(agentboard.MoveRequest{
		NotePath: *note, BoardPath: *board, Destination: *to, Expected: revision,
		Guard: h.GuardAgentBoard,
	})
	if err != nil {
		if *asJSON {
			output(env, map[string]any{
				"notePath": outcome.NotePath, "boardPath": outcome.BoardPath,
				"destination": outcome.Destination, "sourceColumn": outcome.SourceColumn,
				"moved": outcome.Moved, "alreadyThere": outcome.AlreadyThere,
				"error": err.Error(),
			})
		}
		return fail(env, err)
	}
	if *asJSON {
		output(env, map[string]any{
			"notePath": outcome.NotePath, "boardPath": outcome.BoardPath,
			"destination": outcome.Destination, "sourceColumn": outcome.SourceColumn,
			"moved": outcome.Moved, "alreadyThere": outcome.AlreadyThere,
		})
		return 0
	}
	if outcome.AlreadyThere {
		fmt.Fprintf(env.Stdout, "The board task for %s is already in %s; the board was not rewritten.\n", outcome.NotePath, outcome.Destination)
	} else {
		fmt.Fprintf(env.Stdout, "Moved the board task for %s from %s to %s in %s.\n", outcome.NotePath, outcome.SourceColumn, outcome.Destination, outcome.BoardPath)
	}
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

func cardComplete(args []string, env Env, h *host.Host) int {
	flags := flag.NewFlagSet("card complete", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	note := flags.String("note", strings.TrimSpace(env.Getenv("CROW_CARD_NOTE")), "supporting Markdown note")
	board := flags.String("board", strings.TrimSpace(env.Getenv("CROW_BOARD_PATH")), "originating board path")
	result := flags.String("result", "", "completion result recorded in the note")
	verification := flags.String("verification", "", "verification or checks performed")
	limitations := flags.String("limitations", "", "remaining limitations or follow-up work")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 0 {
		return fail(env, errors.New("card complete accepts flags only"))
	}
	if strings.TrimSpace(*note) == "" || strings.TrimSpace(*board) == "" {
		return fail(env, errors.New("card complete requires both --note and --board (or CROW_CARD_NOTE and CROW_BOARD_PATH)"))
	}
	outcome, err := agentboard.Complete(agentboard.CompleteRequest{
		NotePath: *note, BoardPath: *board, Result: *result,
		Verification: *verification, Limitations: *limitations,
		Now: env.Now(), GuardNote: h.GuardAgentNote, GuardBoard: h.GuardAgentBoard,
	})
	printResult := func(errText string) {
		if !*asJSON {
			return
		}
		payload := map[string]any{
			"notePath": outcome.NotePath, "boardPath": outcome.BoardPath,
			"noteRecorded": outcome.NoteRecorded, "noteChanged": outcome.NoteChanged,
			"boardMoved": outcome.BoardMoved, "alreadyDone": outcome.AlreadyDone,
		}
		if errText != "" {
			payload["error"] = errText
		}
		output(env, payload)
	}
	if err != nil {
		printResult(err.Error())
		return fail(env, err)
	}
	if *asJSON {
		printResult("")
		return 0
	}
	message := "Recorded completion in " + outcome.NotePath
	if !outcome.NoteChanged {
		message = "Completion is already recorded in " + outcome.NotePath
	}
	if outcome.AlreadyDone {
		fmt.Fprintf(env.Stdout, "%s; the board task was already in Done.\n", message)
	} else {
		fmt.Fprintf(env.Stdout, "%s and moved the board task to Done in %s.\n", message, outcome.BoardPath)
	}
	return 0
}
