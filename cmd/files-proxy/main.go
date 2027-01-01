// Package main is files-proxy (HERO-118): it serves one vault's files to
// hub-signed links. Run it on the machine that holds the files.
//
//	files-proxy enroll <code> --hub https://iamhero.dev [--state FILE]
//	files-proxy serve --root DIR --public https://files.example.com [--listen 127.0.0.1:8099] [--push]
//	files-proxy push-grant --as NAME     (one-time code for a source machine; needs serve --push)
//	files-proxy push-revoke --as NAME
//	files-proxy push enroll <code> --to https://files.example.com   (on the source machine)
//	files-proxy push run --dir DIR --include FOLDER [--include FOLDER ...] [--once]
//	files-proxy push install --dir DIR --include FOLDER ...   (macOS: keep it running as a launchd agent)
//	files-proxy push uninstall
//
// Every flag can also come from env: FILES_ROOT, FILES_LISTEN, FILES_PUBLIC_URL,
// FILES_HUB_URL, FILES_STATE, FILES_PUSH (1 = --push), FILES_PUSH_GRANTS, FILES_TRUSTED_PROXIES (comma list of CIDRs whose
// X-Forwarded-For is believed, e.g. 127.0.0.1 for a local Caddy).
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/vaultfiles"
	"iamhero.dev/pkg/vaultlink"
	"iamhero.dev/pkg/version"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func defaultState() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return env("FILES_STATE", filepath.Join(dir, "files-proxy", "state.json"))
}

func main() {
	log := zap.Must(zap.NewProduction())
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: files-proxy enroll <code> --hub URL | files-proxy serve --root DIR --public URL")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "enroll":
		err = enroll(os.Args[2:])
	case "serve":
		err = serve(os.Args[2:], log)
	case "push":
		err = pushCmd(os.Args[2:], log)
	case "push-grant":
		err = pushGrant(os.Args[2:])
	case "push-revoke":
		err = pushRevoke(os.Args[2:])
	case "version":
		fmt.Println(vaultlink.ProxyVersion(version.GitCommit))
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	_ = log.Sync() //nolint:errcheck // stderr sync fails on some terminals
	if err != nil {
		fmt.Fprintln(os.Stderr, "files-proxy:", err)
		os.Exit(1)
	}
}

func enroll(args []string) error {
	fs := flag.NewFlagSet("enroll", flag.ExitOnError)
	hub := fs.String("hub", env("FILES_HUB_URL", "https://iamhero.dev"), "hub URL")
	state := fs.String("state", defaultState(), "state file (0600)")
	if len(args) < 1 {
		return fmt.Errorf("enroll needs the code from the hub (MCP vault_create)")
	}
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	st, err := vaultfiles.Enroll(ctx, *hub, args[0], *state)
	if err != nil {
		return err
	}
	fmt.Printf("enrolled vault %s (%s); state in %s\n", st.Name, st.VaultID, *state)
	return nil
}

func serve(args []string, log *zap.Logger) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	root := fs.String("root", env("FILES_ROOT", ""), "vault directory")
	listen := fs.String("listen", env("FILES_LISTEN", "127.0.0.1:8099"), "listen address")
	public := fs.String("public", env("FILES_PUBLIC_URL", ""), "public https URL of this proxy")
	stateFile := fs.String("state", defaultState(), "state file from enroll")
	pushOn := fs.Bool("push", os.Getenv("FILES_PUSH") == "1", "accept mirrored folders from paired machines (/push/*); writes into --root")
	trusted := fs.String("trusted-proxies", env("FILES_TRUSTED_PROXIES", ""), "CIDRs allowed to set X-Forwarded-For")
	if err := fs.Parse(args); err != nil {
		return err
	}
	st, err := vaultfiles.LoadState(*stateFile)
	if err != nil {
		return err
	}
	nets, err := vaultfiles.ParseCIDRs(*trusted)
	if err != nil {
		return err
	}
	cfg := vaultfiles.Config{Root: *root, Listen: *listen, PublicURL: *public, HubURL: st.HubURL, StateFile: *stateFile, TrustedProxies: nets}
	if *pushOn {
		cfg.PushGrants = grantsFile(*stateFile)
	}
	p, err := vaultfiles.New(cfg, st, vaultlink.ProxyVersion(version.GitCommit), log)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return p.Run(ctx)
}
