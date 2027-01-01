package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"iamhero.dev/internal/runnercli"
	"iamhero.dev/internal/sessionchannel"
)

// channelCmd is the Claude Code channel: claude starts it as an MCP server
// and it pushes the session's iamhero messages into the session. stdout
// belongs to MCP, so everything else goes to stderr.
func channelCmd(ctx context.Context) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("home dir: %w", err)
	}
	env, envErr := sessionchannel.LoadEnv(os.Getenv, home)
	return sessionchannel.Run(ctx, os.Stdin, os.Stdout, os.Stderr, &env, envErr, runnerVersion())
}

func repoCmd(ctx context.Context, args []string, w io.Writer) error {
	switch {
	case args[0] == "add" && len(args) == 2:
		return runnercli.RepoAdd(ctx, w, args[1])
	case args[0] == "list" && len(args) == 1:
		return runnercli.RepoList(w)
	}
	return fmt.Errorf("usage: iamhero repo add <checkout> | iamhero repo list")
}

// profileCmd names and forgets Claude config folders (profiles).
func profileCmd(args []string, w io.Writer) error {
	switch {
	case args[0] == "add" && len(args) == 4 && args[2] == "--name":
		return runnercli.ProfileAdd(w, args[1], args[3])
	case args[0] == "remove" && len(args) == 2:
		return runnercli.ProfileRemove(w, args[1])
	case args[0] == "default" && len(args) == 2:
		return runnercli.ProfileDefault(w, args[1])
	case args[0] == "list" && len(args) == 1:
		return runnercli.ProfileList(w)
	}
	return fmt.Errorf("usage: iamhero profile add <config folder> --name <name> | remove <name> | default <name|-> | list")
}

// withWorkspace opens the workspace of the paired config.
func withWorkspace(f func(*runnercli.Workspace) error) error {
	cfg, err := runnercli.LoadConfig()
	if err != nil {
		return err
	}
	return f(&runnercli.Workspace{Cfg: cfg, Reg: runnercli.NewRegistry(cfg.DataDir), Now: time.Now})
}

// endpointCmd sets, shows or clears this machine's model endpoint. The key
// is read from stdin, never from the command line (shell history, ps).
func endpointCmd(args []string, w io.Writer) error {
	switch {
	case len(args) == 3 && args[0] == "set" && args[1] == "--base":
		if fi, err := os.Stdin.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
			fmt.Fprint(w, "key: ")
		}
		return runnercli.SetHostEndpoint(w, args[2], os.Stdin)
	case len(args) == 1 && args[0] == "show":
		ep, err := runnercli.LoadHostEndpoint()
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "%s ••••%s\n", ep.Base, ep.Key[len(ep.Key)-4:])
		return nil
	case len(args) == 1 && args[0] == "clear":
		return runnercli.ClearHostEndpoint()
	}
	return fmt.Errorf("usage: iamhero endpoint set --base <url> (key on stdin) | show | clear")
}
