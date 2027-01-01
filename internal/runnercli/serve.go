package runnercli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// Intervals of the serve loop. The hub counts a runner online for 90 s
// after a hello (model.OnlineWindow), so a 30 s hello survives one miss.
const (
	helloEvery  = 30 * time.Second
	doctorEvery = 5 * time.Minute
)

// Status builds the hello body: limits, free disk and the doctor checks.
func Status(version string, cfg *Config, checks []model.Check, d *Doctor) *proto.Hello {
	st := &proto.Hello{Version: version, Platform: Platform(), Protocol: model.ProtocolVersion, MaxRuns: cfg.MaxRuns, MinFreeGB: cfg.MinFreeGB, Doctor: checks, Modes: Modes(), Pipelines: pipelineNames(), Danger: true, StartFolder: true, Machine: MachineIdentity(), Checkouts: cfg.checkouts()}
	st.Pipelines = append(st.Pipelines, model.RepairPipeline) // ended as failed until it is built
	if cfg.KeeperSessions && cfg.SandboxRuntime() == SandboxDocker {
		st.Pipelines = append(st.Pipelines, keeperPipeline, model.ClaudeCommits, model.ClaudeReports)
		st.StartHosted, st.Orchestrates = true, true
	}
	if cfg.CodexSessions && keeperManager() != "unsupported" {
		st.Pipelines = append(st.Pipelines, model.CodexWork...)
	}
	if d.walks.Load() {
		st.Pipelines = append(st.Pipelines, model.QAPipeline)
	}
	st.TestJobs = cfg.TestJobs
	if d.Profiles != nil {
		st.Profiles = d.Profiles.Status(context.Background(), cfg, os.Getenv, homeDir())
	}
	if free, err := d.FreeGB(cfg.DataDir); err == nil {
		st.FreeGB = free
	}
	// The public key the hub seals run secrets for (HERO-166). An unusable
	// key file is a warning line, not a failure: the runner still works,
	// it just gets no secrets.
	if pub, err := PublicKey(); err != nil {
		st.Doctor = append(slices.Clone(st.Doctor), model.Check{Name: "run secrets", Level: model.CheckWarn, Detail: err.Error(), Fix: "fix or delete the runner key file, then enter the run secrets again"})
	} else {
		st.PublicKey = pub
	}
	return st
}

// Serve keeps the runner online (hello) and takes runs (Loop) until ctx
// ends or the hub revokes the runner. A revoked runner returns ErrRevoked;
// the launchd agent then stays stopped (it restarts only after a failure
// exit), because asking again is pointless.
func Serve(ctx context.Context, hub Transport, version string, cfg *Config, d *Doctor, log *zap.Logger) error {
	defer zap.ReplaceGlobals(log)()
	if err := cfg.checkPlaces(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	pool := &keeperPool{judge: hostedJudge(cfg)}
	loop := &Loop{keepers: pool, Hub: hub, Cfg: cfg, Doctor: d, Log: log, Beat: 20 * time.Second, TestCommand: []string{"sleep", "30"}, Reload: LoadConfig, HubURL: cfg.Hub}
	pool.launch = loop.hostedLaunch
	pool.places.limit, pool.places.kept, pool.places.others = cfg.MaxRuns, cfg.CodexPlaces, loop.working
	pool.ws = loop.workspace()
	if onMac {
		d.awake = newAlwaysAwake(cfg, loop.Reload)
		defer d.awake.hold(ctx, log)()
	}
	owners, detach := openKeeperPool(ctx, hub, cfg, log, pool)
	defer detach()
	if err := removeWarmBox(ctx, cfg.DataDir); err != nil && !errors.Is(err, exec.ErrNotFound) {
		log.Warn("the warm-up container of an earlier runner", zap.Error(err))
	}
	if err := pool.ws.releaseLeft(); err != nil {
		log.Warn("release the run folders of an earlier runner", zap.Error(err))
	}
	runs, err := ownRuns(cfg.DataDir, utc.Now())
	if err != nil {
		log.Warn("read this runner's runs", zap.Error(err))
	}
	if gone := sweepUnowned(ctx, execOutput, log, runs, owners); len(gone) > 0 {
		log.Info("removed VMs and containers left by an earlier runner", zap.Strings("removed", gone))
	}
	left := pool.dropLeft(cfg.DataDir, log) // the boxes of these runs are gone now
	pool.tearDownAgain(ctx, cfg.DataDir, left, teardownAgain, log)
	if err = sweepReviews(cfg.DataDir); err != nil {
		log.Warn("left review folders", zap.Error(err))
	}
	cacheDone := upkeepHostGoCache(ctx, cfg, log)
	testsDone := make(chan struct{})
	go func() {
		defer close(testsDone)
		loop.testJobs(ctx)
	}()
	resolved := make(chan struct{})
	go func() {
		defer close(resolved)
		loop.resolutions(ctx)
	}()
	worktreesDone := upkeepOldWorktrees(ctx, cfg, log)
	leaseErr := make(chan error, 1)
	go func() {
		lerr := loop.Leases(ctx)
		if errors.Is(lerr, ErrRevoked) || errors.Is(lerr, ErrRestart) {
			cancel(lerr)
		}
		leaseErr <- lerr
	}()
	err = hello(ctx, hub, version, cfg, d, log, loop.workspace(), newSelfUpdate(version, cfg, log), loop.testsHeld)
	cancel(err)
	<-cacheDone
	<-testsDone
	<-resolved
	<-worktreesDone
	if lerr := <-leaseErr; errors.Is(lerr, ErrRevoked) || errors.Is(lerr, ErrRestart) {
		return lerr
	}
	return err
}

// hello says hello every helloEvery until ctx ends or the runner is revoked.
// It carries the run folders and the results of removal requests; when the
// hub hands over removals, they are applied and hello is said again at once
// so the page shows the result (HERO-178).
func hello(ctx context.Context, hub Transport, version string, cfg *Config, d *Doctor, log *zap.Logger, w *Workspace, up *selfUpdate, testsHeld func() string) error {
	var checks []model.Check
	var lastDoctor time.Time
	var rm removals
	reviews := newReviewTrees(cfg, log)
	var state proto.HelloResponse // task and PR states from the last hello reply
	var warnedProtocol bool
	var defaultAnswer *model.DefaultChange // answer to a default-login request, sent until a hello gets through
	nextSweep := time.Now().Add(sweepFirst)
	tick := time.NewTicker(helloEvery)
	defer tick.Stop()
	for {
		if time.Since(lastDoctor) >= doctorEvery {
			checks, lastDoctor = d.Checks(ctx, cfg), time.Now()
		}
		st := Status(version, cfg, d.awakeNow(checks), d)
		st.Folders, st.Removals = w.Folders(ctx), rm.list()
		st.DefaultChange = defaultAnswer
		if st.TestJobs {
			st.TestsHeld = testsHeld()
		}
		if c := up.check(); c != nil {
			st.Doctor = append(slices.Clone(st.Doctor), *c)
		}
		for i := range st.Folders {
			st.Folders[i].Sweep = rm.keptReason(st.Folders[i].Path)
		}
		trees := reviews.list(ctx)
		st.ReviewTrees = reviewsOf(trees)
		resp, err := hub.Hello(ctx, st)
		switch {
		case errors.Is(err, ErrRevoked):
			log.Warn("runner revoked by the hub, stopping")
			return err
		case err != nil && ctx.Err() == nil:
			// The hub or the network is down: keep trying, the hub shows us
			// offline meanwhile.
			log.Warn("hello failed", zap.Error(err))
		case err == nil:
			log.Debug("hello ok")
		}
		if err == nil && resp != nil {
			state = *resp
			reviews.drop(ctx, trees, resp.EndedReviews)
			up.offer(ctx, resp.Update)
			if resp.Protocol > model.ProtocolVersion && !warnedProtocol {
				warnedProtocol = true // once: the hub is newer than this runner
				log.Warn("the hub speaks a newer runner protocol: update this runner (build, then iamhero install)",
					zap.Int("hub", resp.Protocol), zap.Int("runner", model.ProtocolVersion))
			}
		}
		// The owner's requests first: the hub handed them over once and
		// cleared them, so skipping them here would lose them (HERO-178
		// review: the sweep branch used to come first and continue).
		applied := false
		if err == nil {
			defaultAnswer = nil // the hub has it
		}
		if err == nil && resp != nil && resp.SetDefault != "" {
			// The owner pressed "Make default" on the runners page: apply it
			// to the config and read it back, then say hello again at once
			// with the answer (applied or refused). The hub repeats the
			// request until it has the answer, so a crash in between only
			// means it is applied again.
			cfg, defaultAnswer = applyDefaultRequest(cfg, resp.SetDefault, log)
			applied = true
		}
		if err == nil && resp != nil && len(resp.Remove) > 0 {
			log.Info("removing run folders on the owner's request", zap.Int("count", len(resp.Remove)))
			rm.apply(ctx, w, resp.Remove)
			applied = true
		}
		if err == nil && time.Now().After(nextSweep) {
			// Only right after a good hello: state is fresh, so an open
			// task is never mistaken for a closed one.
			nextSweep = time.Now().Add(sweepEvery)
			res := w.Sweep(ctx, state.Closed, state.PRs, state.Merged)
			rm.record(res, time.Now().UTC())
			for _, r := range res {
				log.Info("sweep", zap.String("folder", r.Path), zap.Bool("removed", r.Removed), zap.String("why", r.Reason))
			}
			// After the sweep: clones it removed no longer hold a mirror back.
			for _, m := range w.MaintainMirrors(ctx) {
				log.Info("mirror upkeep", zap.String("mirror", m.Mirror), zap.Bool("done", m.Done), zap.String("why", m.Reason))
			}
			// The Go cache warm-up is only marked due here: it takes a
			// minute or more and the memory of a run, so the lease loop
			// runs it when no run is going, and hello keeps its beat.
			w.warmDue.Store(true)
			applied = true
		}
		if applied {
			continue // say hello again at once: the page shows the result
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}
