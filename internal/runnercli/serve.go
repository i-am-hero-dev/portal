package runnercli

import (
	"context"
	"errors"
	"os"
	"slices"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// Intervals of the serve loop. The hub counts a runner online for 90 s
// after a hello (model.OnlineWindow), so a 30 s hello survives one miss.
const (
	helloEvery  = 30 * time.Second
	doctorEvery = 5 * time.Minute
)

// Status builds the hello body: limits, free disk and the doctor checks.
func Status(version string, cfg *Config, checks []model.Check, d *Doctor) *proto.Hello {
	st := &proto.Hello{Version: version, Platform: Platform(), Protocol: model.ProtocolVersion, MaxRuns: cfg.MaxRuns, MinFreeGB: cfg.MinFreeGB, Doctor: checks, Modes: Modes(), Pipelines: pipelineNames(), Machine: MachineIdentity()}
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
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	if gone := SweepLeftovers(ctx, execOutput, log); len(gone) > 0 {
		log.Info("removed VMs and containers left by an earlier runner", zap.Strings("removed", gone))
	}
	loop := &Loop{Hub: hub, Cfg: cfg, Doctor: d, Log: log, Beat: 20 * time.Second, TestCommand: []string{"sleep", "30"}, Reload: LoadConfig, HubURL: cfg.Hub}
	leaseErr := make(chan error, 1)
	go func() {
		err := loop.Leases(ctx)
		if errors.Is(err, ErrRevoked) || errors.Is(err, ErrRestart) {
			cancel(err)
		}
		leaseErr <- err
	}()
	err := hello(ctx, hub, version, cfg, d, log, loop.workspace(), newSelfUpdate(version, cfg, log))
	cancel(err)
	if lerr := <-leaseErr; errors.Is(lerr, ErrRevoked) || errors.Is(lerr, ErrRestart) {
		return lerr
	}
	return err
}

// hello says hello every helloEvery until ctx ends or the runner is revoked.
// It carries the run folders and the results of removal requests; when the
// hub hands over removals, they are applied and hello is said again at once
// so the page shows the result (HERO-178).
func hello(ctx context.Context, hub Transport, version string, cfg *Config, d *Doctor, log *zap.Logger, w *Workspace, up *selfUpdate) error {
	var checks []model.Check
	var lastDoctor time.Time
	var rm removals
	var closed, prs map[string]string // task and PR states from the last hello reply
	var warnedProtocol bool
	var defaultAnswer *model.DefaultChange // answer to a default-login request, sent until a hello gets through
	nextSweep := time.Now().Add(sweepFirst)
	tick := time.NewTicker(helloEvery)
	defer tick.Stop()
	for {
		if time.Since(lastDoctor) >= doctorEvery {
			checks, lastDoctor = d.Checks(ctx, cfg), time.Now()
		}
		st := Status(version, cfg, checks, d)
		st.Folders, st.Removals = w.Folders(ctx), rm.list()
		st.DefaultChange = defaultAnswer
		if c := up.check(); c != nil {
			st.Doctor = append(slices.Clone(st.Doctor), *c)
		}
		for i := range st.Folders {
			st.Folders[i].Sweep = rm.keptReason(st.Folders[i].Path)
		}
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
			closed, prs = resp.Closed, resp.PRs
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
			// Only right after a good hello: closed is fresh, so an open
			// task is never mistaken for a closed one.
			nextSweep = time.Now().Add(sweepEvery)
			res := w.Sweep(ctx, closed, prs)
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
