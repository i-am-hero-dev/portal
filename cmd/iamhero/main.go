// Command iamhero is the machine-side CLI of iamhero: it pairs the machine,
// keeps it online as an agent runner (`iamhero serve`, run by launchd or
// systemd), and is the Claude Code hook. The commands and their help are
// one table, in usage.go; `iamhero` alone prints it.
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
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runnercli"
	"iamhero.dev/internal/sessionrelay"
	"iamhero.dev/pkg/version"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout)
	stop()
	os.Exit(code)
}

// run dispatches the command and returns the exit code. A leading
// "runner" is dropped: the commands used to live under `iamhero runner`,
// and launchd/systemd units written then still run `iamhero runner serve`.
func run(ctx context.Context, args []string, w io.Writer) int {
	if len(args) > 0 && args[0] == "runner" {
		args = args[1:]
	}
	if len(args) == 0 {
		return exit(errUsage)
	}
	for _, c := range commandList() {
		if c.name == args[0] {
			if !c.nargs(len(args) - 1) {
				return exit(errUsage)
			}
			return c.run(ctx, args[1:], w)
		}
	}
	return exit(errUsage)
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
		checks = append(checks, model.Check{Name: "paired", Level: model.CheckFail, Detail: err.Error(), Fix: "run iamhero connect https://iamhero.dev"})
		printChecks(w, checks)
		return 1
	}
	d := runnercli.NewDoctor()
	d.AppAccess = runnercli.NewClient(cfg.Hub, tok).RepoAccess
	checks = append(checks,
		model.Check{Name: "paired", Level: model.CheckOK, Detail: cfg.Name + " on " + cfg.Hub},
		model.Check{Name: "version", Level: model.CheckOK, Detail: runnerVersion() + ", protocol " + strconv.Itoa(model.ProtocolVersion) + " (update: build, then iamhero install)"})
	machine := d.Checks(ctx, cfg)
	hello, herr := runnercli.NewClient(cfg.Hub, tok).Hello(ctx, runnercli.Status(runnerVersion(), cfg, machine, d))
	switch {
	case errors.Is(herr, runnercli.ErrRevoked):
		checks = append(checks, model.Check{Name: "online", Level: model.CheckFail, Detail: "the hub refused the token", Fix: "pair again: iamhero connect " + cfg.Hub})
	case herr != nil:
		checks = append(checks, model.Check{Name: "online", Level: model.CheckFail, Detail: herr.Error(), Fix: "check the network and that " + cfg.Hub + " is up"})
	default:
		checks = append(checks, model.Check{Name: "online", Level: model.CheckOK, Detail: "the hub answered; the result is on Settings → Runners"})
	}
	if herr == nil {
		checks = append(checks, runnercli.ProtocolCheck(model.ProtocolVersion, hello.Protocol))
	}
	checks = append(checks, machine...)
	checks = append(checks, sessionChecks(ctx)...)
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
	runnercli.LeaveBackground(ctx, log)
	if ctx.Err() != nil {
		return nil // being replaced: take no work
	}
	defer startRelay(ctx, cfg.Hub, log)()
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

// exit prints err and turns it into an exit code; errUsage prints the
// usage and gives 2.
func exit(err error) int {
	if errors.Is(err, errUsage) {
		fmt.Fprint(os.Stderr, usageText())
		return 2
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "iamhero:", err)
		return 1
	}
	return 0
}

// startRelay delivers iamhero messages to the open Claude Code sessions of
// this machine, next to the runs. Without a hook token it stays off: the
// runner works as before and the log says why. The returned function stops it and
// waits, so that it can finish what it changed in the config of Codex.
func startRelay(ctx context.Context, hub string, log *zap.Logger) (stop func()) {
	sugar := log.Sugar()
	r, err := sessionrelay.New(hub, sugar.Infof)
	if err != nil {
		log.Warn("session relay off", zap.Error(err))
		return func() {}
	}
	log.Info("session relay on", zap.String("sessions", r.Dir))
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.Run(ctx)
	}()
	return func() {
		cancel()
		select {
		case <-done:
		case <-time.After(relayStopLimit):
			log.Warn("session relay did not stop in time")
		}
	}
}

// relayStopLimit is how long the runner waits for the relay when it stops.
const relayStopLimit = 15 * time.Second
