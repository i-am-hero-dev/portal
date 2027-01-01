package runnercli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/host"
	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// A dedicated pipeline keeps ordinary auto runs on their existing graph.
const keeperPipeline = model.SessionPipeline

type keeperPool struct {
	data   string
	ws     *Workspace // the copies of repos sessions work in
	ctx    context.Context
	host   *host.Host
	hub    *Client
	log    *zap.Logger
	binary string
	// own: run id → *host.Host, see keeper_hosts.go. host serves Codex and
	// sessions of the older pipeline.
	own sync.Map
	// launch builds what a retry starts; nil = this runner starts nothing.
	launch func(ctx context.Context, r *proto.Run, id, work string) (client.SessionConfig, error)
	// poll is how often the hub is asked for commands (0 = 2 s), beat how often
	// a session is reported alive and hears of a Stop (0 = 20 s).
	poll, beat time.Duration
	// judge decides what a session without a sandbox asks for; nil = a person does.
	judge *judge
	// stopAgain is how often a stopped session whose keeper did not answer is
	// tried again (0 = 1 min).
	stopAgain time.Duration
	// Tests may shorten waits while a specific keeper is suspended.
	waitOverride func(run string) keeperWaits
	// A test releases a contested lock only after the host has observed it.
	onReopenLocked func()
	tuneRestore    func(run string, cfg *client.SessionConfig)
	// awake keeps the machine from sleep until the returned call; nil =
	// stayAwake.
	awake func(*zap.Logger) func()
	// giveUp is how long an unanswered lease keeps the machine awake; 0 = as
	// long as the hub waits for the runner.
	giveUp time.Duration
	docker dockerFunc // tries the endpoint and makes the network of a box; nil = dockerCLI
	active atomic.Int32
	codex  atomic.Int32 // of the active ones: Codex sessions
	busy   sync.Map     // run id → true while this process follows or finishes it
	// reviews: run id → *followed, of the hosted reviews, see restart_reviews.go.
	reviews sync.Map
	wg      sync.WaitGroup
	places  places
}

func (p *keeperPool) pollEvery() time.Duration      { return cmp.Or(p.poll, 2*time.Second) }
func (p *keeperPool) stopAgainEvery() time.Duration { return cmp.Or(p.stopAgain, time.Minute) }
func (p *keeperPool) beatEvery() time.Duration      { return cmp.Or(p.beat, 20*time.Second) }

// stayAwake is held while a session starts and while it is followed, also when it
// waits for a person: asleep, the runner cannot tell the hub that it lives.
func (p *keeperPool) stayAwake() func() {
	if p.awake != nil {
		return p.awake(p.log)
	}
	return stayAwake(p.log)
}

// Count startup synchronously, then keep leasing in parallel. A restart
// waits only until the session has a keeper and a grant, or startup fails.
func (l *Loop) startHosted(ctx context.Context, r *proto.Run, gone func()) {
	codex := 0
	if isCodex(r) {
		codex = 1
	}
	l.mu.Lock()
	l.active, l.codex = l.active+1, l.codex+codex
	l.mu.Unlock()
	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		defer func() { l.mu.Lock(); l.active, l.codex = l.active-1, l.codex-codex; l.mu.Unlock() }()
		if l.keepers != nil {
			defer l.keepers.stayAwake()()
		}
		gone()
		l.launchHosted(ctx, r)
	}()
}

func (p *keeperPool) startSession(ctx context.Context, r *proto.Run, spec *host.Spec, cfg *client.SessionConfig) (result error) {
	id := spec.ID
	if err := p.markSecrets(r); err != nil {
		return notFilled(err)
	}
	if cfg != nil {
		spec.Options["pipeline"] = keeperPipeline
		if g := r.Goal; g != nil {
			spec.Goal = &agent.GoalState{Desired: agent.Goal{Version: g.Version, Text: g.Text}}
		}
		fixed := *cfg
		if _, err := p.openOwn(p.ctx, r.ID, func(context.Context, string, string) (client.SessionConfig, error) { return fixed, nil }); err != nil {
			return notFilled(err)
		}
	}
	if len(r.ReviewTasks) > 0 {
		if err := p.writeKeeper(r.ID, reviewMark, true); err != nil {
			return errors.Join(notFilled(fmt.Errorf("note that the run is a review: %w", err)), p.closeOwn(ctx, r.ID))
		}
	}
	session, err := p.hostOf(r.ID).Create(*spec)
	if err != nil {
		return errors.Join(notFilled(fmt.Errorf("create hosted session: %w", err)), p.closeOwn(ctx, r.ID))
	}
	defer func() {
		if result != nil {
			if cleanupErr := p.cleanup(r.ID, id); cleanupErr != nil {
				result = errors.Join(result, fmt.Errorf("%w: %w", errNotRolledBack, cleanupErr))
			}
		}
	}()
	started := &proto.Report{KeeperSession: true, SessionID: id, Folder: spec.WorkDir, State: model.RunRunning}
	if r.ReviewCommit != "" {
		started.Past = r.ReviewPast.Counts()
	}
	var passes *reviewPasses
	if asksAgain(r) {
		passes = newReviewPasses(passesFile(p.data, r.ID), r)
		started.VerdictCode = passes.Code
	}
	reply, err := p.hub.Report(ctx, r.ID, started)
	if err != nil {
		return notFilled(fmt.Errorf("tell the hub that the session starts: %w", err))
	}
	if reply.Cancel {
		return errors.New("hosted run cancelled before first turn")
	}
	// Codex uses a thread, without the Claude keeper journal.
	if cod, ok := session.(*hostedCodex); ok {
		start, cancel := context.WithTimeout(ctx, startFor)
		defer cancel()
		if err = cod.prepare(start, reply.CheckLiveGoal); err != nil {
			return fmt.Errorf("%w: %w", errNotAttached, err)
		}
		if cod.passes = passes; passes != nil {
			if err = passes.save(); err != nil {
				return err
			}
		}
		if err = p.hostOf(r.ID).Send(start, id, codexPrompt(r)); err != nil {
			return fmt.Errorf("send Codex first turn: %w", err)
		}
	} else {
		start, cancel := context.WithTimeout(ctx, startFor)
		defer cancel()
		keeper, err := p.hostOf(r.ID).Attach(start, id)
		if err != nil {
			return fmt.Errorf("%w: %w", errNotAttached, err)
		}
		if err = saveCommandLease(p.data, r.ID, id, r.LeaseEpoch); err != nil {
			return notFilled(fmt.Errorf("save command lease: %w", err))
		}
		if err = p.firstCommand(ctx, r, id, keeper); err != nil {
			return err
		}
	}
	p.follow(&followed{run: r.ID, id: id, epoch: r.LeaseEpoch, next: 1, s: session, stay: r.Stay}, "")
	return nil
}

// Cleanup follows the confirmed exit. Paths come only from the grant and
// runner root, never from the agent or a work directory saved in a record.
func (p *keeperPool) cleanup(run, id string) error {
	if !runIDRe.MatchString(run) || !filepath.IsAbs(p.data) {
		return errors.New("invalid keeper cleanup path")
	}
	row, _ := p.recordOf(run) //nolint:errcheck // no record: it has no box either
	docker := row != nil && row.Spec.Options["backend"] == SandboxDocker
	err := p.hostOf(run).Remove(id)
	if errors.Is(err, host.ErrNotFound) {
		err = p.forget(id) // it ended under an earlier runner process
	}
	if err != nil {
		p.log.Warn("remove session", zap.String("run", run), zap.Error(err))
		if err = p.again(p.ctx, run, removeFor, func() error { return p.removeRest(run, id, docker) }); err != nil {
			return err
		}
	}
	if err = p.closeOwn(context.Background(), run); err != nil {
		return err
	}
	retireDaemons(context.Background(), p.data, p.log, stopCodexDaemon)
	return dropRunFolders(p.data, run)
}

// dropRunFolders removes all that a session has on this machine.
func dropRunFolders(data, run string) error {
	root, err := os.OpenRoot(data)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, name := range []string{"runs", "claude", "keeper-transcripts", "keepers"} {
		if err = root.RemoveAll(filepath.Join(name, run)); err != nil {
			return err
		}
	}
	return nil
}

type keeperWaits struct {
	attach, signal, exitPoll, retry time.Duration
	// Tests can wake a held session when its Retry is committed.
	retryTick <-chan time.Time
}

func (p *keeperPool) waits(run string) keeperWaits {
	if p.waitOverride != nil {
		return p.waitOverride(run)
	}
	return normalKeeperWaits()
}

func normalKeeperWaits() keeperWaits {
	return keeperWaits{retry: time.Second, attach: attachFor, signal: 5 * time.Second, exitPoll: 200 * time.Millisecond}
}
