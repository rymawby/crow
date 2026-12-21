package cli

import (
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"crow/tui/internal/agentboard"
	"crow/tui/internal/host"
	"crow/tui/internal/safeio"
)

const maxCardBodyBytes = 5 << 20

// cardBody is the CLI adapter for an explicit whole-body note replacement. It
// requires the reviewed note revision, reads the replacement body from --file
// or stdin (an empty body is valid), and passes the host's lock, retained-draft
// and live-Neovim guard to the coordinated domain boundary.
func cardBody(args []string, env Env, h *host.Host) int {
	flags := flag.NewFlagSet("card body", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	note := flags.String("note", strings.TrimSpace(env.Getenv("CROW_CARD_NOTE")), "supporting Markdown note")
	expected := flags.String("expected", "", "expected SHA-256 note revision")
	file := flags.String("file", "", "read the replacement body from this file instead of stdin")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 0 {
		return fail(env, errors.New("card body accepts flags only; pass the replacement body on stdin or with --file"))
	}
	if strings.TrimSpace(*note) == "" {
		return fail(env, errors.New("card body requires --note or CROW_CARD_NOTE"))
	}
	revision, err := parseCardBodyRevision(*expected)
	if err != nil {
		return fail(env, err)
	}
	body, err := readCardBodyInput(env, *file)
	if err != nil {
		return fail(env, err)
	}
	if h == nil {
		return fail(env, errors.New("card body safety guard is unavailable; no note was changed"))
	}
	result, err := agentboard.UpdateBody(agentboard.BodyRequest{
		NotePath: *note, Body: body, Expected: revision, Guard: h.GuardAgentNote,
	})
	if err != nil {
		return fail(env, err)
	}
	if *asJSON {
		output(env, map[string]any{
			"notePath": result.NotePath,
			"changed":  result.Changed,
			"revision": result.Snapshot.Revision.String(),
		})
		return 0
	}
	if result.Changed {
		fmt.Fprintf(env.Stdout, "Updated %s (revision %s).\n", result.NotePath, result.Snapshot.Revision.String())
	} else {
		fmt.Fprintf(env.Stdout, "%s already has that body (revision %s).\n", result.NotePath, result.Snapshot.Revision.String())
	}
	return 0
}

func parseCardBodyRevision(raw string) (safeio.Revision, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return safeio.Revision{}, errors.New("card body requires --expected with the reviewed SHA-256 note revision")
	}
	if len(value) != 64 {
		return safeio.Revision{}, errors.New("--expected must be a 64-character SHA-256 note revision")
	}
	decoded, err := hex.DecodeString(value)
	if err != nil {
		return safeio.Revision{}, errors.New("--expected must be a 64-character hexadecimal SHA-256 note revision")
	}
	var revision safeio.Revision
	copy(revision[:], decoded)
	return revision, nil
}

func readCardBodyInput(env Env, file string) (string, error) {
	if strings.TrimSpace(file) != "" && file != "-" {
		data, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("the replacement body file could not be read: %w", err)
		}
		if len(data) > maxCardBodyBytes {
			return "", safeio.ErrLargeFile
		}
		return string(data), nil
	}
	if env.Stdin == nil {
		return "", nil
	}
	data, err := io.ReadAll(io.LimitReader(env.Stdin, maxCardBodyBytes+1))
	if err != nil {
		return "", fmt.Errorf("the replacement body could not be read from stdin: %w", err)
	}
	if len(data) > maxCardBodyBytes {
		return "", safeio.ErrLargeFile
	}
	return string(data), nil
}
