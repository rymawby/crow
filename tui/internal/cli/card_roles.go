package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"

	"crow/tui/internal/orchestration"
)

type roleOverrideFlag map[orchestration.Role]orchestration.Identity

func (f *roleOverrideFlag) String() string { return "" }

func (f *roleOverrideFlag) Set(value string) error {
	parts := strings.SplitN(value, "=", 2)
	if len(parts) != 2 {
		return errors.New("use role=harness,provider,model")
	}
	role, err := orchestration.ParseRole(parts[0])
	if err != nil {
		return err
	}
	fields := strings.Split(parts[1], ",")
	if len(fields) != 3 || strings.TrimSpace(fields[0]) == "" || strings.TrimSpace(fields[1]) == "" || strings.TrimSpace(fields[2]) == "" {
		return errors.New("use role=harness,provider,model with three complete values")
	}
	identity := orchestration.Identity{Harness: strings.TrimSpace(fields[0]), Provider: strings.TrimSpace(fields[1]), Model: strings.TrimSpace(fields[2])}
	if err := identity.Validate(); err != nil {
		return err
	}
	if *f == nil {
		*f = roleOverrideFlag{}
	}
	(*f)[role] = identity
	return nil
}

func cardRoles(args []string, env Env) int {
	flags := flag.NewFlagSet("card roles", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	note := flags.String("note", strings.TrimSpace(env.Getenv("CROW_CARD_NOTE")), "supporting Markdown note with optional role front matter")
	config := flags.String("config", "", "roles JSON path (defaults to roles.json beside the workspace or CROW_ROLES_PATH)")
	asJSON := flags.Bool("json", false, "print JSON")
	var overrides roleOverrideFlag
	flags.Var(&overrides, "override", "repeatable per-run role override role=harness,provider,model")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 0 {
		return fail(env, errors.New("card roles accepts flags only"))
	}
	workspacePathValue, err := workspacePath(env)
	if err != nil {
		return fail(env, err)
	}
	resolution, err := orchestration.ResolveRoles(orchestration.RoleRequest{
		NotePath: *note, ConfigPath: *config, WorkspacePath: workspacePathValue,
		Getenv: env.Getenv, Overrides: map[orchestration.Role]orchestration.Identity(overrides),
	})
	if err != nil {
		return fail(env, err)
	}
	if *asJSON {
		output(env, resolution)
		return 0
	}
	fmt.Fprintf(env.Stdout, "Roles config: %s (loaded=%t)\n", resolution.ConfigPath, resolution.ConfigLoaded)
	if resolution.NotePath != "" {
		fmt.Fprintf(env.Stdout, "Card note: %s\n", resolution.NotePath)
	}
	roles := make([]string, 0, len(resolution.Roles))
	for role := range resolution.Roles {
		roles = append(roles, string(role))
	}
	sort.Strings(roles)
	for _, name := range roles {
		role := orchestration.Role(name)
		resolved := resolution.Roles[role]
		fmt.Fprintf(env.Stdout, "%s: harness=%s provider=%s model=%s source=%s\n",
			resolved.Role, resolved.Harness, resolved.Provider, resolved.Model, resolved.Source)
	}
	return 0
}
