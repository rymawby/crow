package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"crow/tui/internal/sessions"
)

func runHost(args []string, env Env) int {
	if len(args) == 0 {
		return fail(env, errors.New("host needs serve, status, snapshot or stop"))
	}
	switch args[0] {
	case "serve":
		return runHostServe(args[1:], env)
	case "status":
		return runHostStatus(args[1:], env, false)
	case "snapshot":
		return runHostStatus(args[1:], env, true)
	case "stop":
		return runHostStop(args[1:], env)
	default:
		return fail(env, fmt.Errorf("unknown host command %q", args[0]))
	}
}

func hostRoot(env Env, root string) (string, error) {
	if strings.TrimSpace(root) != "" {
		absolute, err := filepath.Abs(root)
		if err != nil {
			return "", err
		}
		return absolute, nil
	}
	path, err := workspacePath(env)
	if err != nil {
		return "", err
	}
	if value := strings.TrimSpace(env.Getenv("CROW_SESSION_ROOT")); value != "" {
		return filepath.Abs(value)
	}
	return filepath.Join(filepath.Dir(path), "sessions"), nil
}

func runHostServe(args []string, env Env) int {
	flags := flag.NewFlagSet("host serve", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	root := flags.String("root", "", "session host root")
	workspace := flags.String("workspace", "", "terminal workspace JSON")
	flagArgs, _ := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	rootPath, err := hostRoot(env, *root)
	if err != nil {
		return fail(env, err)
	}
	workspacePathValue := strings.TrimSpace(*workspace)
	if workspacePathValue == "" {
		workspacePathValue, err = workspacePath(env)
		if err != nil {
			return fail(env, err)
		}
	}
	server := sessions.NewServer(sessions.Options{
		Root:          rootPath,
		WorkspacePath: workspacePathValue,
	})
	socket := sessions.HostSocketPath(rootPath)
	if err := server.Serve(socket); err != nil {
		fmt.Fprintln(env.Stderr, "crow host:", err)
		return 1
	}
	return 0
}

func runHostStatus(args []string, env Env, snapshotOnly bool) int {
	flags := flag.NewFlagSet("host status", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	root := flags.String("root", "", "session host root")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, _ := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	rootPath, err := hostRoot(env, *root)
	if err != nil {
		return fail(env, err)
	}
	socket := sessions.HostSocketPath(rootPath)
	if _, err := os.Stat(socket); err != nil {
		if snapshotOnly {
			fmt.Fprintln(env.Stdout, `{"sessions":[],"running":false}`)
			return 0
		}
		fmt.Fprintln(env.Stdout, "Session host is not running.")
		return 0
	}
	// Ensure uses an existing socket; if the socket disappeared between stat
	// and dial this returns an error visibly.
	existing, err := sessions.Ensure(rootPath, "", sessions.Options{Root: rootPath, InProcess: false})
	if err != nil {
		return fail(env, err)
	}
	resp, err := existing.Do(sessions.Request{Op: "snapshot"})
	if err != nil {
		return fail(env, err)
	}
	if *asJSON || snapshotOnly {
		encoder := json.NewEncoder(env.Stdout)
		encoder.SetIndent("", "  ")
		_ = encoder.Encode(resp.Snapshot)
		return 0
	}
	if len(resp.Snapshot.Sessions) == 0 {
		fmt.Fprintln(env.Stdout, "Session host is running with no sessions.")
		return 0
	}
	for _, view := range resp.Snapshot.Sessions {
		state := "running"
		if view.Interrupted {
			state = "interrupted"
		}
		fmt.Fprintf(env.Stdout, "%s\t%s\t%s\tfocus=%s\teditor=%v\tagent=%v\tactivity=%s\n", view.Key, view.Title, state, view.Focus, view.EditorLive, view.AgentLive, view.Activity)
	}
	return 0
}

func runHostStop(args []string, env Env) int {
	flags := flag.NewFlagSet("host stop", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	root := flags.String("root", "", "session host root")
	flagArgs, _ := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	rootPath, err := hostRoot(env, *root)
	if err != nil {
		return fail(env, err)
	}
	if err := sessions.StopHost(rootPath); err != nil {
		return fail(env, err)
	}
	fmt.Fprintln(env.Stdout, "Stopped the session host.")
	return 0
}
