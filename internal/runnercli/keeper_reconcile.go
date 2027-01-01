package runnercli

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/i-am-hero-dev/agents/keeper"
	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"github.com/i-am-hero-dev/agents/transport"
	"go.uber.org/zap"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// KeeperFor delegates backend support to the pinned agents library.
func (c *Config) KeeperFor(binary, run string, inner transport.Transport) *transport.Keeper {
	if !c.KeeperSessions || !runIDRe.MatchString(run) || inner == nil {
		return nil
	}
	switch inner.(type) {
	case transport.Local, transport.DockerSandbox:
	default:
		return nil
	}
	if !transport.CanKeep(inner) {
		return nil
	}
	k := ManagerKeeper(binary, keeperBase(c.DataDir, run))
	if keeperManager() == "unsupported" {
		zap.L().Warn("no user service manager; starting detached keeper without service restart protection", zap.String("run", run))
		k.Launcher = nil
	}
	k.Inner = inner
	return k
}

func reconcileKeepers(ctx context.Context, hub Transport, cfg *Config, log *zap.Logger) (owners []keeperOwner, detach func()) {
	return openKeeperPool(ctx, hub, cfg, log, nil)
}
func openKeeperPool(ctx context.Context, hub Transport, cfg *Config, log *zap.Logger, pool *keeperPool) (owners []keeperOwner, detach func()) {
	if c, ok := hub.(*Client); ok {
		c.dropEndedKeepers(ctx, cfg.DataDir, log)
		retireDaemons(ctx, cfg.DataDir, log, stopCodexDaemon)
	}
	owners = keeperInventory(cfg.DataDir)
	noop := func() {}
	eligible := map[string]bool{}
	records := map[string]keeperOwner{}
	for _, o := range owners {
		if o.problem == nil {
			eligible[o.run] = true
			records[o.run] = o
		} else {
			log.Warn("keeper needs attention", zap.String("run", o.run), zap.Error(o.problem))
			if hub != nil && o.epoch > 0 && errors.Is(o.problem, keeper.ErrVersion) {
				beat, cancel := context.WithTimeout(proto.WithLeaseEpoch(ctx, o.epoch), 5*time.Second)
				_, err := hub.Report(beat, o.run, &proto.Report{State: model.RunPreparing, KeeperSession: true, Step: "Keeper needs attention: incompatible protocol version"})
				cancel()
				if err != nil {
					log.Warn("report incompatible keeper", zap.String("run", o.run), zap.Error(err))
				}
			}
		}
	}
	c, ok := hub.(*Client)
	if !ok {
		return owners, noop
	}
	c.closeOrphanCommands(ctx, cfg.DataDir, eligible, log)
	if len(eligible) == 0 && (pool == nil || (!cfg.KeeperSessions && !cfg.CodexSessions)) {
		return owners, noop
	}
	binary, err := os.Executable()
	if err != nil {
		log.Warn("keeper executable", zap.Error(err))
		return owners, noop
	}
	var grants sync.Map                    // run id → grant; the sessions are opened side by side
	beats, stop := context.WithCancel(ctx) // what an adopted session does ends with stop
	runtime := func(lease context.Context, run, id string) (client.SessionConfig, error) {
		epoch, valid := proto.LeaseEpoch(lease)
		if !valid {
			return client.SessionConfig{}, ErrStaleEpoch
		}
		if pool != nil && pool.host != nil && !eligible[run] {
			return client.SessionConfig{}, nil // a new Codex session
		}
		o := records[run]
		if o.hosted {
			if folderErr := c.checkRecoveryFolder(proto.WithLeaseEpoch(beats, epoch), log, cfg.DataDir, run, id, o.work); folderErr != nil {
				return client.SessionConfig{}, folderErr
			}
		}
		grants.Store(run, grant{run, id, epoch})
		if o.backend == model.CodexPipeline {
			return client.SessionConfig{}, nil
		}
		if o.backend == SandboxDocker {
			// Replay needs only the original workspace and session identity. Never
			// reconstruct credentials or launch a new process from the registry.
			if !filepath.IsAbs(o.work) {
				return client.SessionConfig{}, errors.New("missing keeper workspace")
			}
			replay := *cfg
			replay.KeeperSessions = true
			return replay.KeeperConfig(binary, run, id, replayDockerSandbox(o.work))
		}
		if o.backend != "" {
			return client.SessionConfig{}, errors.New("unsupported keeper backend")
		}
		sc := client.SessionConfig{LockDir: filepath.Join(cfg.DataDir, "keeper-locks"), Keeper: ManagerKeeper(binary, keeperBase(cfg.DataDir, run))}
		if pool != nil && pool.tuneRestore != nil {
			pool.tuneRestore(run, &sc)
		}
		return sc, nil
	}
	report := func(id string, e error) { log.Warn("keeper needs attention", zap.String("session", id), zap.Error(e)) }
	// A hosted Claude session gets a host of its own, see keeper_hosts.go.
	own := func(run string) bool {
		return pool != nil && records[run].hosted && records[run].backend != model.CodexPipeline
	}
	h, err := c.restoreKeeperHost(ctx, cfg.DataDir, runtime, report, 0, func(run string) bool {
		return eligible[run] && !own(run) || pool != nil && pool.host != nil
	})
	if err != nil {
		stop()
		report("", err)
		return owners, noop
	}
	for _, e := range h.LoadErrors() {
		if !errors.Is(e, errNotEligible) {
			report("", e)
		}
	}
	if pool != nil {
		pool.data = cfg.DataDir
		if pool.ws == nil {
			pool.ws = &Workspace{Cfg: cfg, Reg: NewRegistry(cfg.DataDir), Now: utc.Now, Tokens: c.PullToken}
		}
		pool.hub = c
		pool.binary = binary
		pool.log = log
		pool.ctx = beats
		pool.openEach(ctx, slices.DeleteFunc(slices.Collect(maps.Keys(records)), func(run string) bool { return !own(run) }), runtime)
		pool.host = h
	}
	ad := &adoption{c: c, data: cfg.DataDir, log: log, pool: pool, shared: h, records: records, beats: beats}
	away := pool.hubAwayRuns(h)
	grants.Range(func(_, g any) bool { ad.adopt(g.(grant)); return true })
	for run, reason := range away {
		pool.openLater(run, records[run].backend == model.CodexPipeline, reason, runtime, func() bool {
			if g, ok := grants.Load(run); ok {
				return ad.adopt(g.(grant))
			}
			o := records[run]
			pool.finish(&o) // the hub ended it: what is left is cleaned
			return false
		})
	}
	pool.finishEnded(owners, away)
	pool.endAllStopped()
	return owners, func() {
		stop()
		if pool != nil {
			pool.wg.Wait()
			c.later.Wait()
			pool.closeAllOwn(ctx)
		}
		end, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if e := h.Shutdown(end); e != nil {
			report("", e)
		}
	}
}

// KeeperConfig prepares a dedicated session sandbox. The Claude client
// takes its transport from Config, even if Keeper.Inner is already set.
func (c *Config) KeeperConfig(binary, run, id string, inner transport.Transport) (client.SessionConfig, error) {
	var cfg client.SessionConfig
	k := c.KeeperFor(binary, run, inner)
	if k == nil || id == "" {
		return cfg, errors.New("keeper disabled or unsupported session")
	}
	tr, err := transport.KeeperTransport(inner, id, k.Dir)
	if err != nil {
		return cfg, err
	}
	if d, ok := tr.(transport.DockerSandbox); ok {
		cfg.WorkDir = d.Sandbox.WorkDir()
		if !transport.CapabilitiesOf(d, cfg.WorkDir).Resume {
			m, e := transport.SessionMount(filepath.Join(c.DataDir, "keeper-transcripts", run), d.Sandbox)
			if e != nil {
				return cfg, e
			}
			d.Sandbox.Mounts = append(d.Sandbox.Mounts, m)
			tr = d
		}
	}
	k.Inner = tr
	cfg.ID = id
	cfg.Transport = tr
	cfg.Keeper = k
	cfg.LockDir = filepath.Join(c.DataDir, "keeper-locks")
	return cfg, nil
}

// replayDockerSandbox restores the sandbox metadata needed by DockerSandbox.Down.
// Credentials and network access remain absent on replay.
func replayDockerSandbox(work string) transport.DockerSandbox {
	return transport.DockerSandbox{Sandbox: transport.Sandbox{
		Image:     AgentImage,
		Workspace: transport.Workspace{HostPath: work},
	}}
}
