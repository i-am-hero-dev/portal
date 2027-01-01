package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"iamhero.dev/internal/logincli"
	"iamhero.dev/internal/runnercli"
)

// loginCmd is `iamhero login [hub-url]`: it pairs this machine for a hook
// token by a code the owner confirms in the browser. The hub is the argument,
// else IAMHERO_URL (what the channel and hook read too), else the default.
func loginCmd(ctx context.Context, args []string, w io.Writer) error {
	hub := os.Getenv("IAMHERO_URL")
	if len(args) == 1 {
		hub = args[0]
	}
	if hub == "" {
		hub = logincli.DefaultHub
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("find home directory: %w", err)
	}
	host, err := os.Hostname()
	if err != nil {
		host = "unknown"
	}
	o := logincli.Options{Hub: hub, Host: host, TokenPath: logincli.TokenPath(home)}
	// A machine that is not a runner yet asks for one with the same
	// approval; an existing pairing is left alone.
	if _, _, perr := paired(); perr != nil {
		secrets := runnercli.NewSecretStore()
		o.RunnerName = runnercli.RunnerName(host)
		o.SaveRunner = func(hub, id, name, token string) error {
			return runnercli.SavePairing(w, hub, id, name, token, secrets)
		}
	}
	return logincli.Login(ctx, w, o)
}
