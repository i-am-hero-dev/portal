package runnercli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// recipesDir holds the run's recipe snapshots: in the data dir, outside
// every folder the agent can write (runs/<TASK> is mounted into the VM).
func (l *Loop) recipesDir(runID string) string {
	return filepath.Join(l.Cfg.DataDir, "recipes", runID)
}

// recipes snapshots the recipe of every repo folder of the run (HERO-163);
// repos without .iamhero/run.yaml on the default branch have none.
func (l *Loop) recipes(ctx context.Context, runID string, ws *Workspace, f Folders) ([]*Recipe, error) {
	var out []*Recipe
	for _, path := range f.Repos {
		fo, err := ws.Reg.Find(path)
		if err != nil {
			return nil, err
		}
		rc, err := snapshotRecipe(ctx, fo.Checkout, filepath.Join(l.recipesDir(runID), filepath.Base(path)))
		if err != nil {
			return nil, fmt.Errorf("recipe of %s: %w", fo.Repo, err)
		}
		if rc != nil {
			rc.Repo, rc.Folder = fo.Repo, path
			out = append(out, rc)
		}
	}
	return out, nil
}

// runHook runs one hook with `sh -c` from the snapshot folder. IAMHERO_RUN
// is a name prefix for what setup creates (compose project, DB name),
// IAMHERO_FOLDER the run folder, IAMHERO_RECIPE the snapshot. A failure
// returns the last lines of its output.
func runHook(ctx context.Context, name string, h *Hook, def time.Duration, rc *Recipe, r *proto.Run, extra ...string) error {
	if h == nil || strings.TrimSpace(h.Run) == "" {
		return nil
	}
	limit := h.Timeout
	if limit <= 0 {
		limit = def
	}
	hctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(hctx, "sh", "-c", h.Run) //nolint:gosec // the command comes from the reviewed default branch, not the run
	cmd.Dir = rc.Dir
	// Own process group, and the whole group is killed on timeout or cancel:
	// `sh -c` runs the hook's children (docker compose, a dev server) as
	// separate processes, and killing only sh would orphan them with the
	// output pipe still open (HERO-219). WaitDelay then closes the pipes if
	// a straggler still holds them.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return killGroup(cmd) }
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = append(os.Environ(),
		"IAMHERO_RUN=iamhero-"+r.ID[:12], "IAMHERO_TASK="+r.TaskKey,
		"IAMHERO_FOLDER="+rc.Folder, "IAMHERO_RECIPE="+rc.Dir, "IAMHERO_REPO="+rc.Repo,
	)
	cmd.Env = append(cmd.Env, extra...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		if hctx.Err() == context.DeadlineExceeded {
			err = fmt.Errorf("timed out after %s", limit)
		}
		// The tail goes to the task page as the run's error: a hook that
		// printed one of its secrets must not show it there (HERO-289).
		return fmt.Errorf("%s hook of %s: %w: %s", name, rc.Repo, err, hookMasker(extra).Text(lastLines(out.String(), 5)))
	}
	return nil
}

// killGroup sends SIGKILL to the hook's whole process group. The group id is
// the child's pid because of Setpgid. An already finished group is not an error.
func killGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}

// hookMasker masks the values of the hook's secret env (NAME=value items).
func hookMasker(env []string) *Masker {
	vals := make([]string, 0, len(env))
	for _, kv := range env {
		if _, v, ok := strings.Cut(kv, "="); ok && v != "" {
			vals = append(vals, v)
		}
	}
	return NewMasker(vals...)
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

// setUp runs setup then check of every recipe, heartbeating "preparing"
// meanwhile so a long setup is not taken for a dead runner.
func (l *Loop) setUp(ctx context.Context, rcs []*Recipe, r *proto.Run, beat func(), env []string, vals map[string]string) error {
	if len(rcs) == 0 {
		return nil
	}
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		t := time.NewTicker(l.Beat)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				beat()
			}
		}
	}()
	for _, rc := range rcs {
		// A repo's hooks get only the secrets its own recipe needs.
		henv := append(append([]string(nil), env...), secretEnv(vals, rc)...)
		if err := runHook(ctx, "setup", rc.Setup, setupTimeout, rc, r, henv...); err != nil {
			return err
		}
		if err := runHook(ctx, "check", rc.Check, checkTimeout, rc, r, henv...); err != nil {
			return err
		}
	}
	return nil
}

// tearDown runs every teardown, whatever happened before (failure, cancel,
// shutdown): on a context of its own, each with its timeout. It never
// stops at an error, so one repo's teardown does not skip another's.
func (l *Loop) tearDown(ctx context.Context, rcs []*Recipe, r *proto.Run, vals map[string]string, log *zap.Logger) {
	tctx := context.WithoutCancel(ctx)
	for _, rc := range rcs {
		if err := runHook(tctx, "teardown", rc.Teardown, teardownTimeout, rc, r, secretEnv(vals, rc)...); err != nil {
			log.Warn("teardown", zap.Error(err))
		}
	}
	if err := os.RemoveAll(l.recipesDir(r.ID)); err != nil {
		log.Warn("remove recipe snapshots", zap.Error(err))
	}
}

// prepareRecipes snapshots the recipes and runs setup/check. It returns
// the teardown (nil without recipes) even when setup failed, so a setup
// that half-worked is still taken down, and the reason the run cannot go
// on ("" = go on). The caller defers teardown before the folder cleanup.
// vals are the run secrets the recipes need, opened for this run and kept in
// memory only (HERO-166); a missing one fails the run here, before setup.
func (l *Loop) prepareRecipes(ctx, rctx context.Context, r *proto.Run, ws *Workspace, f Folders, report func(string, *int) (*proto.ReportReply, error), log *zap.Logger) (rcs []*Recipe, vals map[string]string, teardown func(), why string) {
	rcs, err := l.recipes(ctx, r.ID, ws, f)
	if err != nil {
		log.Error("run recipe", zap.Error(err))
		_ = os.RemoveAll(l.recipesDir(r.ID)) //nolint:errcheck // best effort; nothing ran from it
		return nil, nil, nil, trimReason("could not read the run recipe: " + err.Error())
	}
	if len(rcs) == 0 {
		return nil, nil, nil, ""
	}
	if vals, err = openSecrets(r, rcs); err != nil {
		// Nothing ran yet: drop the snapshots and say which key is missing.
		log.Warn("run secrets", zap.Error(err)) // names only, never a value
		if rerr := os.RemoveAll(l.recipesDir(r.ID)); rerr != nil {
			log.Warn("remove recipe snapshots", zap.Error(rerr))
		}
		return nil, nil, nil, trimReason(err.Error())
	}
	env, stopNet := l.serviceEnv(ctx, r, log)
	teardown = func() { l.tearDown(rctx, rcs, r, vals, log); stopNet() }
	err = l.setUp(ctx, rcs, r, func() {
		if _, berr := report(model.RunPreparing, nil); berr != nil {
			log.Warn("heartbeat during setup", zap.Error(berr))
		}
	}, env, vals)
	if err != nil {
		log.Error("run recipe setup", zap.Error(err))
		return rcs, vals, teardown, trimReason("setup failed: " + err.Error())
	}
	log.Info("run recipe ready", zap.Int("repos", len(rcs)))
	return rcs, vals, teardown, ""
}

// serviceEnv tells the hooks of an auto run where the agent can reach test
// services (HERO-203): IAMHERO_VM_HOST to listen on and IAMHERO_FORWARDS to
// list them in. Other modes run on the host and get neither.
func (l *Loop) serviceEnv(ctx context.Context, r *proto.Run, log *zap.Logger) (env []string, stopNet func()) {
	if r.Mode != model.ModeAuto {
		return nil, func() {}
	}
	ip, err := l.vmHost(ctx)
	if err != nil {
		log.Warn("no container network address for test services", zap.Error(err))
		return nil, func() {}
	}
	stopNet = func() {}
	if l.Cfg.SandboxRuntime() == SandboxApple {
		stopNet = l.keepVMNet(ctx, r.ID, ip, log) // the vmnet bridge exists only while a VM runs
	}
	// Setup appends to the list; start it empty so a re-run does not add
	// to an older one.
	if err := os.MkdirAll(l.recipesDir(r.ID), 0o700); err == nil {
		if err := os.WriteFile(l.forwardsFile(r.ID), nil, 0o600); err != nil {
			log.Warn("reset the forwards list", zap.Error(err))
		}
	}
	return []string{"IAMHERO_VM_HOST=" + ip, "IAMHERO_FORWARDS=" + l.forwardsFile(r.ID)}, stopNet
}

// vmHost is the address test services listen on for the agent: the Mac's
// loopback with a Docker box (the gateway reaches it as
// host.docker.internal), vmHostIP with an Apple one. Tests replace it.
func (l *Loop) vmHost(ctx context.Context) (string, error) {
	if l.VMHost != nil {
		return l.VMHost(ctx)
	}
	if l.Cfg.SandboxRuntime() == SandboxDocker {
		return "127.0.0.1", nil
	}
	return vmHostIP(ctx)
}
