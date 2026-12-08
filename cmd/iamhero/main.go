// Command iamhero is the machine-side CLI of iamhero. Today it has one
// group, `iamhero runner …`, which turns this machine into an agent runner
// (HERO-152, HERO-156):
//
//	iamhero runner connect https://iamhero.dev   pair by code (once)
//	iamhero runner doctor                        check the machine, exit 1 on a failure
//	iamhero runner serve                         stay online (what launchd runs)
//	iamhero runner install | uninstall           the launchd agent (macOS) or systemd user service (Linux)
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"syscall"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runnercli"
	"iamhero.dev/pkg/version"
)

const usage = `usage:
  iamhero runner connect <hub-url>   pair this machine (once)
  iamhero runner doctor              check the machine
  iamhero runner serve               stay online (launchd runs this)
  iamhero runner install             install the launchd agent (macOS) / systemd user service (Linux)
  iamhero runner uninstall           remove it
  iamhero runner folders             list run folders and their state
  iamhero runner rm <path> [--discard]  remove a run folder (refuses live or dirty ones)
  iamhero runner endpoint set --base <url>   model endpoint of this machine (key on stdin)
  iamhero runner endpoint show | clear
  iamhero repo add <checkout>        bind a local checkout to its repo (from origin)
  iamhero repo list                  show bound repos
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout)
	stop()
	os.Exit(code)
}

// run dispatches the command and returns the exit code.
func run(ctx context.Context, args []string, w io.Writer) int {
	if len(args) >= 2 && args[0] == "repo" {
		return exit(repoCmd(ctx, args[1:], w))
	}
	if len(args) < 2 || args[0] != "runner" {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	var err error
	switch args[1] {
	case "endpoint":
		err = endpointCmd(args[2:], w)
	case "folders":
		err = withWorkspace(func(ws *runnercli.Workspace) error { return ws.List(ctx, w) })
	case "rm":
		if len(args) < 3 || len(args) > 4 || (len(args) == 4 && args[3] != "--discard") {
			fmt.Fprint(os.Stderr, usage)
			return 2
		}
		err = withWorkspace(func(ws *runnercli.Workspace) error { return ws.Remove(ctx, w, args[2], len(args) == 4) })
	case "connect":
		if len(args) != 3 {
			fmt.Fprint(os.Stderr, usage)
			return 2
		}
		_, err = runnercli.Connect(ctx, w, args[2], runnercli.NewSecretStore())
	case "doctor":
		return doctor(ctx, w)
	case "serve":
		err = serve(ctx)
		if errors.Is(err, runnercli.ErrRestart) {
			return runnercli.RestartExitCode // launchd restarts a non-zero exit, on the new binary
		}
	case "install":
		err = install(w)
	case "uninstall":
		var p string
		if p, err = runnercli.Uninstall(); err == nil {
			fmt.Fprintln(w, "removed", p)
		}
	default:
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "iamhero:", err)
		return 1
	}
	return 0
}

// paired loads the config and the token, or says what is missing.
func paired() (*runnercli.Config, string, error) {
	cfg, err := runnercli.LoadConfig()
	if err != nil {
		return nil, "", err
	}
	tok, err := runnercli.NewSecretStore().Get()
	if err != nil {
		return nil, "", err
	}
	return cfg, tok, nil
}

// doctor prints the checks and reports them to the hub, so the Runners
// page shows the same lines.
func doctor(ctx context.Context, w io.Writer) int {
	checks := []model.Check{}
	cfg, tok, err := paired()
	if err != nil {
		checks = append(checks, model.Check{Name: "paired", Level: model.CheckFail, Detail: err.Error(), Fix: "run iamhero runner connect https://iamhero.dev"})
		printChecks(w, checks)
		return 1
	}
	d := runnercli.NewDoctor()
	d.AppAccess = runnercli.NewClient(cfg.Hub, tok).RepoAccess
	checks = append(checks,
		model.Check{Name: "paired", Level: model.CheckOK, Detail: cfg.Name + " on " + cfg.Hub},
		model.Check{Name: "version", Level: model.CheckOK, Detail: runnerVersion() + ", protocol " + strconv.Itoa(model.ProtocolVersion) + " (update: build, then iamhero runner install)"})
	machine := d.Checks(ctx, cfg)
	hello, herr := runnercli.NewClient(cfg.Hub, tok).Hello(ctx, runnercli.Status(runnerVersion(), cfg, machine, d))
	switch {
	case errors.Is(herr, runnercli.ErrRevoked):
		checks = append(checks, model.Check{Name: "online", Level: model.CheckFail, Detail: "the hub refused the token", Fix: "pair again: iamhero runner connect " + cfg.Hub})
	case herr != nil:
		checks = append(checks, model.Check{Name: "online", Level: model.CheckFail, Detail: herr.Error(), Fix: "check the network and that " + cfg.Hub + " is up"})
	default:
		checks = append(checks, model.Check{Name: "online", Level: model.CheckOK, Detail: "the hub answered; the result is on Settings → Runners"})
	}
	if herr == nil {
		checks = append(checks, runnercli.ProtocolCheck(model.ProtocolVersion, hello.Protocol))
	}
	checks = append(checks, machine...)
	printChecks(w, checks)
	if runnercli.Failed(checks) {
		return 1
	}
	return 0
}

func printChecks(w io.Writer, cs []model.Check) {
	for _, c := range cs {
		fmt.Fprintf(w, "%-4s  %-18s %s\n", c.Level, c.Name, c.Detail)
		if c.Fix != "" {
			fmt.Fprintf(w, "      %-18s → %s\n", "", c.Fix)
		}
	}
}

func serve(ctx context.Context) error {
	log, err := zap.NewProduction()
	if err != nil {
		return fmt.Errorf("logger: %w", err)
	}
	defer log.Sync() //nolint:errcheck // stderr sync errors are harmless
	cfg, tok, err := paired()
	if err != nil {
		return err
	}
	log.Info("runner serving", zap.String("name", cfg.Name), zap.String("hub", cfg.Hub), zap.String("version", runnerVersion()))
	hub := runnercli.NewClient(cfg.Hub, tok)
	d := runnercli.NewDoctor()
	d.AppAccess = hub.RepoAccess
	err = runnercli.Serve(ctx, hub, runnerVersion(), cfg, d, log)
	if errors.Is(err, runnercli.ErrRevoked) {
		return nil // exit 0: launchd does not restart a revoked runner
	}
	if errors.Is(err, runnercli.ErrRestart) {
		log.Info("exiting for a restart on the new binary")
	}
	return err
}

// install puts this binary at ~/.local/bin/iamhero (temp file + rename, so
// a running copy is not killed) and installs or updates the launchd agent;
// an agent already running is asked to drain and restart on the new binary.
func install(w io.Writer) error {
	cfg, _, err := paired() // install only a paired machine
	if err != nil {
		return err
	}
	bin, err := runnercli.BinPath()
	if err != nil {
		return err
	}
	if err = runnercli.CopySelf(bin); err != nil {
		return err
	}
	p, drained, err := runnercli.Install(bin, cfg.DataDir)
	if err != nil {
		return err
	}
	if drained {
		fmt.Fprintf(w, "updated %s (%s)\nthe runner restarts on it as soon as its runs in progress finish\nlogs: %s\n", bin, runnerVersion(), runnercli.LogPath())
		return nil
	}
	fmt.Fprintf(w, "installed %s (%s) and %s\nlogs: %s\n", bin, runnerVersion(), p, runnercli.LogPath())
	return nil
}

// runnerVersion is the commit the binary was built from: the ldflags value
// from `make build`, else the VCS stamp of `go build`, else "dev".
func runnerVersion() string {
	if version.GitCommit != "unknown" {
		return version.GitCommit
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "vcs.revision" && len(s.Value) >= 7 {
				return s.Value[:7]
			}
		}
	}
	return "dev"
}

// exit prints err and turns it into an exit code.
func exit(err error) int {
	if err != nil {
		fmt.Fprintln(os.Stderr, "iamhero:", err)
		return 1
	}
	return 0
}
