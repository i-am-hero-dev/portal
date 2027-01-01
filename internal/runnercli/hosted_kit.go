package runnercli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

// A hosted session in a copy of its repos works with what an auto run of them
// gets: the Go modules and a build cache, and from the repos' recipes the test
// services, secrets, MCP servers and settings. All of it stays while the
// session lives, also through a runner restart and while the session waits for
// a Retry, and goes when the session ends (dropKit).

// equipCopy puts that into a, for the first start and for a Retry.
func (l *Loop) equipCopy(ctx context.Context, r *proto.Run, a *AgentRun) error {
	ws := l.workspace()
	held, err := ws.heldBy(r.ID)
	if err != nil {
		return err
	}
	a.ModCache = goModCache(ctx)
	if a.GoCache, err = sessionGoCache(ctx, l.Cfg.DataDir, r.ID, l.Log); err != nil {
		return err
	}
	rcs, secrets, err := l.hostedRecipes(ctx, r, ws, held)
	if err != nil {
		return err
	}
	if a.Extra, err = buildAgentConfig(rcs, r.ID, settingsDir(l.Cfg.DataDir, r.ID)); err != nil {
		return err
	}
	if a.Extra.Forwards, err = l.agentForwards(ctx, r.ID, rcs); err != nil {
		return err
	}
	a.SecretEnv = agentSecretEnv(secrets, rcs)
	values := make([]string, 0, len(secrets))
	for _, v := range secrets {
		values = append(values, v)
	}
	return l.keepers.addMarks(r.ID, values...) // the agent can print what it was given
}

// hostedRecipes starts the services of the repos' recipes. A Retry can find
// the agent still running, with only the connection to it lost: then nothing
// it uses is touched. Otherwise the services start anew, because after a reboot
// the old ones are down and setup need not work twice.
func (l *Loop) hostedRecipes(ctx context.Context, r *proto.Run, ws *Workspace, held []Folder) ([]*Recipe, map[string]string, error) {
	if live, _ := inspectKeeper(l.Cfg.DataDir, r.ID); live { //nolint:errcheck // an unreadable keeper counts as live
		given, rcs, err := loadRecipes(l.Cfg.DataDir, r.ID)
		if err != nil || given == nil {
			return nil, nil, err
		}
		secrets, err := openSecrets(given, rcs)
		return rcs, secrets, err
	}
	// The agent could write here, and a hook may run git in the folder.
	for i := range held {
		if err := makeCloneSafe(held[i].Path, held[i].Checkout); err != nil {
			return nil, nil, fmt.Errorf("make the session's copy safe for the setup: %w", err)
		}
	}
	// What stops the earlier services is given up only after they stopped: the
	// new recipe can be unreadable, or no longer know them.
	if err := tearDownSaved(l.Cfg.DataDir, r.ID, l.Log); err != nil {
		return nil, nil, fmt.Errorf("stop the session's earlier test services: %w", err)
	}
	// The caller keeps the run alive at the hub meanwhile.
	quiet := func(string, *int) (*proto.ReportReply, error) { return &proto.ReportReply{}, nil }
	rcs, secrets, _, _, why := l.recipesOrMerge(ctx, ctx, r, ws, foldersOf(held), quiet, l.Log)
	if why != "" {
		return nil, nil, errors.New(why)
	}
	return rcs, secrets, nil
}

// sessionGoCache is the session's build cache, made as an auto run's is. A
// Retry goes on with the one the session has.
func sessionGoCache(ctx context.Context, data, run string, log *zap.Logger) (string, error) {
	dir := runGoCacheDir(data, run)
	if _, err := os.Stat(filepath.Join(dir, "build")); err == nil {
		return dir, os.MkdirAll(filepath.Join(dir, "tmp"), 0o700)
	}
	dir, _, err := runGoCache(ctx, data, run, log)
	return dir, err
}

func settingsDir(data, run string) string { return filepath.Join(data, "claude", run+".settings") }

// dropKit stops the run's test services and removes its cache and settings.
// The agent is gone by now. Errors are logged: the end of the session does not
// wait for them, and the services are tried again (tearDownAgain).
func dropKit(data, run string, log *zap.Logger) {
	if !runIDRe.MatchString(run) {
		return
	}
	log = log.With(zap.String("run", run))
	if err := tearDownSaved(data, run, log); err != nil {
		log.Warn("stop the test services", zap.Error(errors.Join(err, markFailedTeardown(data, run))))
	}
	if err := errors.Join(os.RemoveAll(runGoCacheDir(data, run)), os.RemoveAll(settingsDir(data, run))); err != nil {
		log.Warn("remove the build cache and settings", zap.Error(err))
	}
}

// dropLeft drops what runs of an earlier runner process left behind: a crash
// ended them, or their teardown failed. A session that goes on or waits for a
// Retry keeps its own. Called before this process takes work, so every run it
// finds is an old one; the removal itself does not hold up the start.
func (p *keeperPool) dropLeft(data string, log *zap.Logger) (done <-chan struct{}) {
	kept := map[string]bool{}
	for _, o := range keeperInventory(data) {
		kept[o.run] = true
	}
	left := map[string]bool{}
	for _, pattern := range []string{savedRecipesFile(data, "*"), runGoCacheDir(data, "*"), settingsDir(data, "*")} {
		found, err := filepath.Glob(pattern)
		if err != nil {
			log.Warn("look for what earlier runs left", zap.Error(err))
		}
		for _, f := range found {
			run := strings.TrimSuffix(filepath.Base(f), ".settings")
			if !runIDRe.MatchString(run) {
				run = filepath.Base(filepath.Dir(f))
			}
			if _, busy := p.busy.Load(run); !busy && !kept[run] {
				left[run] = true
			}
		}
	}
	p.wg.Add(1)
	end := make(chan struct{})
	go func() {
		defer p.wg.Done()
		defer close(end)
		for run := range left {
			dropKit(data, run, log)
		}
	}()
	return end
}
