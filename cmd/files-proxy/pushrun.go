package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/vaultfiles/push"
)

// pushStateFile is the source machine's state (host address and push token),
// kept apart from the vault proxy's own state file.
func pushStateFile() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return env("FILES_PUSH_STATE", filepath.Join(dir, "files-proxy", "push.json"))
}

// pushCmd is the source machine's `files-proxy push ...`.
func pushCmd(args []string, log *zap.Logger) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: files-proxy push enroll <code> --to URL | files-proxy push run --dir DIR --include FOLDER [--include FOLDER] | files-proxy push install --dir DIR --include FOLDER | files-proxy push uninstall")
	}
	switch args[0] {
	case "enroll":
		return pushEnroll(args[1:])
	case "run":
		return pushRun(args[1:], log)
	case "install":
		return pushInstall(args[1:])
	case "uninstall":
		return pushUninstall()
	}
	return fmt.Errorf("unknown push command %q", args[0])
}

func pushEnroll(args []string) error {
	fs := flag.NewFlagSet("push enroll", flag.ExitOnError)
	to := fs.String("to", "", "address of the vault host's files-proxy, https://files.example.com")
	state := fs.String("state", pushStateFile(), "state file (0600)")
	if len(args) < 1 {
		return fmt.Errorf("push enroll needs the code printed by files-proxy push-grant")
	}
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	st, err := push.Enroll(ctx, *to, args[0], nil)
	if err != nil {
		return err
	}
	if err = push.SaveState(*state, st); err != nil {
		return err
	}
	fmt.Printf("paired: this machine may mirror folders into %q on %s; state in %s\n", st.Target, st.To, *state)
	return nil
}

// list is a repeatable string flag (--include a --include b).
type list []string

func (l *list) String() string     { return strings.Join(*l, ",") }
func (l *list) Set(v string) error { *l = append(*l, v); return nil }

func pushRun(args []string, log *zap.Logger) error {
	fs := flag.NewFlagSet("push run", flag.ExitOnError)
	dir := fs.String("dir", "", "source folder")
	var include, exclude list
	fs.Var(&include, "include", "folder inside --dir to mirror (repeatable; nothing is pushed unless named)")
	fs.Var(&exclude, "exclude", "name or path pattern to leave out, e.g. *.tmp (repeatable)")
	maxFile := fs.Int64("max-file-mb", push.DefaultMaxFileBytes>>20, "skip files bigger than this many MB")
	state := fs.String("state", pushStateFile(), "state file from push enroll")
	once := fs.Bool("once", false, "make one pass and exit (for cron); default keeps watching until stopped")
	rescan := fs.Duration("rescan", push.DefaultRescan, "full pass every this long, whatever the watcher said")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dir == "" {
		return fmt.Errorf("--dir is required")
	}
	st, err := push.LoadState(*state)
	if err != nil {
		return err
	}
	sy := &push.Syncer{
		Dir: *dir, Filter: push.Filter{Include: include, Exclude: exclude, MaxFileBytes: *maxFile << 20},
		Client: &push.Client{BaseURL: st.To, Token: st.Token}, Log: log,
	}
	if !*once {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		log.Info("mirroring", zap.String("dir", *dir), zap.Strings("include", include), zap.String("to", st.To))
		(&push.Loop{Syncer: sy, Rescan: *rescan, Log: log}).Run(ctx)
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	res, err := sy.Once(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("uploaded %d, deleted %d, left out %d, failed %d\n", res.Uploaded, res.Deleted, len(res.Skipped), len(res.Failed))
	for _, s := range res.Skipped {
		fmt.Printf("  left out %s: %s\n", s.Path, s.Reason)
	}
	for _, p := range res.Failed {
		fmt.Printf("  failed %s (tried again on the next run)\n", p)
	}
	if len(res.Failed) > 0 {
		return fmt.Errorf("%d files could not be sent", len(res.Failed))
	}
	return nil
}
