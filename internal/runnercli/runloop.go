package runnercli

import (
	"context"
	"errors"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// Transport is everything the runner says to the hub (one small
// interface, HTTPS today; a direct Temporal worker could be another
// implementation later without touching the loop).
type Transport interface {
	Hello(ctx context.Context, st *proto.Hello) (*proto.HelloResponse, error)
	// Lease returns the next run, or nil when none came within the wait.
	// With codexOnly only a Codex session is asked for.
	Lease(ctx context.Context, codexOnly bool) (*proto.Run, error)
	// Report sends a heartbeat (same state) or an event; ErrRunGone when
	// the hub ended the run.
	Report(ctx context.Context, runID string, rep *proto.Report) (*proto.ReportReply, error)
	// Deliverer: push tokens, App PRs and delivery records.
	Deliverer
}

var _ Transport = (*Client)(nil)

// Loop takes runs within the limits and works them. TestCommand is what a
// "test" run executes (sleep 30 in production; shorter in tests).
type Loop struct {
	Hub         Transport
	Cfg         *Config
	Doctor      *Doctor
	Log         *zap.Logger
	Beat        time.Duration
	TestCommand []string
	// Work makes and keeps run folders (nil: a workspace on Cfg is made).
	Work *Workspace
	// Herdr runs hands-on runs; nil = the default herdr session.
	Herdr *Herdr
	// HerdrPoll is how often herdr is asked for a hands-on agent's state (0 = 3 s).
	HerdrPoll time.Duration
	// HubURL is the hub the agent's MCP route points at (auto runs).
	HubURL string
	// StartAgent starts an auto run's agent (nil = the Apple sandbox; tests
	// replace it).
	StartAgent func(ctx context.Context, a *AgentRun) (done <-chan error, stop func(), err error)
	// Repair holds the steps of a conflict-repair run of its own (zero: production).
	Repair RepairHooks
	// Reload re-reads the config file before each run, so `iamhero repo
	// add` and noGH take effect without restarting serve (nil = never).
	Reload func() (*Config, error)
	// WarmGoCache refreshes the shared Go cache (nil = the workspace's;
	// tests replace it).
	WarmGoCache func(ctx context.Context) []MirrorResult
	now         func() time.Time // tests: the clock of the pause between warm-ups
	warmWait    time.Duration    // tests: instead of warmStopWait
	limitPause  time.Duration    // tests: how long every usage limit is waited for
	// VMHost returns the host's address on the container network (nil = ask Apple container).
	VMHost func(ctx context.Context) (string, error)

	// awake and giveUp: see keeperPool.
	awake    func(*zap.Logger) func()
	qaTools  func(*verifier) // tests: other tools than Docker for a QA walk
	qaAgain  time.Duration   // tests: instead of qaAgain
	giveUp   time.Duration
	again    time.Duration // tests: instead of launchAgainAfter
	copyTime time.Duration // tests: instead of copyTime

	keepers *keeperPool
	mu      sync.Mutex
	active  int
	parked  int // of the active ones: they wait for a usage limit, see park
	codex   int // of the active ones: Codex sessions
	// oldHubUntil: no request for Codex sessions alone goes out before, see takeRun.
	oldHubUntil time.Time
	warm        *warmRun
	// warmNotBefore: a stopped warm-up does not begin again before it.
	warmNotBefore time.Time
	warmPauseRead bool // the pause of an earlier process was read
	far           int  // runs in a wait that puts a restart off, see restartDue
	// dueSince is when the restart that is due became so; only the lease loop uses it.
	dueSince time.Time
	wg       sync.WaitGroup
	// memUnread: the last reading of free memory failed, and the log says so.
	memUnread  bool
	testShell  string        // the program of testshell; "" = this one
	testLease  time.Duration // how long a test job runs without news from the hub; 0 = the default
	clocks     clocks        // tests: the clocks that show a sleep of the machine
	testTimes  testTimes
	testsStuck atomic.Int32 // attempts of test jobs that cannot be ended
}

// runIDRe is the shape of a run id; it becomes a folder name.
var runIDRe = regexp.MustCompile(`^[0-9a-f]{24}$`)

// Leases runs until ctx ends, then waits for the runs in progress to wind
// down (they see ctx cancelled, stop their command and clean up).
func (l *Loop) Leases(ctx context.Context) error {
	defer l.wg.Wait()
	defer func() { l.stopWarm("the runner ends").wait() }()
	drainLogged, lastWhy := false, "" // say "restart requested" once, not every 2 s
	lost, slept := 0, newSleepLog(l.clocks, l.Log)
	for ctx.Err() == nil {
		slept.look()
		if drain, done := l.draining(); done {
			l.stopWarm("a restart").wait()
			l.Log.Info("restarting: no run left")
			return ErrRestart
		} else if drain {
			l.stopWarm("a restart")
			if !drainLogged {
				l.Log.Info("restart requested: taking no new work until the runs in progress finish")
				drainLogged = true
			}
			sleepCtx(ctx, 2*time.Second)
			continue
		}
		drainLogged = false // a long wait can put the restart off
		l.warmIfDue(ctx)
		why, codexOnly := l.notTaking()
		if sameReason(why) != sameReason(lastWhy) && why != "" {
			// Logged when the reason changes, not every 3 s: a machine short
			// of memory for hours would otherwise fill the log.
			l.Log.Info("not taking work", zap.String("why", why))
		}
		lastWhy = why
		if why != "" {
			sleepCtx(ctx, 3*time.Second) // short: a restart request must be seen soon
			continue
		}
		r, err := l.Hub.Lease(ctx, codexOnly)
		switch {
		case errors.Is(err, ErrRevoked):
			return err
		case err != nil:
			if ctx.Err() == nil {
				lost = l.leaseFailed(ctx, lost, err)
			}
		default:
			if lost = 0; r != nil {
				l.takeRun(ctx, r, codexOnly)
			}
		}
		l.keepers.endLease() // a run that came is counted by now
	}
	return nil
}

// refresh takes the repo bindings, noGH and herdrSession from the config file; limits
// and the data dir stay as serve started with them.
func (l *Loop) refresh() {
	if l.Reload == nil {
		return
	}
	fresh, err := l.Reload()
	if err != nil {
		l.Log.Warn("reload config", zap.Error(err))
		return
	}
	l.mu.Lock()
	l.Cfg.Repos, l.Cfg.NoGH, l.Cfg.HerdrSession = fresh.Repos, fresh.NoGH, fresh.HerdrSession
	l.mu.Unlock()
}

func (l *Loop) start(ctx context.Context, r *proto.Run) {
	l.refresh()
	if !runIDRe.MatchString(r.ID) || (r.Mode != model.ModeTest && r.Mode != model.ModeAuto && r.Mode != model.ModeHandsOn) {
		l.Log.Warn("refusing a run it cannot do", zap.String("run", r.ID), zap.String("mode", r.Mode))
		return // no report: the hub's deadline fails it
	}
	if l.refuseDanger(ctx, r) {
		return
	}
	// The run waits for the box in its own goroutine, so the loop goes on leasing.
	gone := l.makeRoom(ctx, r)
	if r.Pipeline == model.RepairPipeline {
		l.startRepair(ctx, r, gone)
		return
	}
	if r.Mode == model.ModeAuto && (r.Pipeline == keeperPipeline || r.Pipeline == model.CodexPipeline) {
		l.startHosted(ctx, r, gone)
		return
	}
	if r.Mode == model.ModeAuto && l.Cfg.KeeperSessions && l.Cfg.SandboxRuntime() == SandboxApple {
		l.Log.Warn("sandbox cannot survive runner restart; using legacy drain", zap.String("run", r.ID))
	}
	l.mu.Lock()
	l.active++
	l.mu.Unlock()
	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		defer func() { l.mu.Lock(); l.active--; l.mu.Unlock() }()
		gone()
		l.work(proto.WithLeaseEpoch(ctx, r.LeaseEpoch), r)
	}()
}

func (l *Loop) workspace() *Workspace {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.Work == nil {
		l.Work = &Workspace{Cfg: l.Cfg, Reg: NewRegistry(l.Cfg.DataDir), Now: time.Now, Tokens: l.mirrorTokens()}
	}
	return l.Work
}

func exitCode(err error) int {
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &ee):
		return ee.ExitCode()
	}
	return -1
}

func sleepCtx(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// trimReason keeps a reason within the hub's 300 characters.
func trimReason(s string) string {
	if len(s) > 300 {
		return s[:297] + "..."
	}
	return s
}

// sameReason drops the numbers from a "not taking work" reason, so a free
// memory figure moving between 9 and 11 GB is one reason, logged once.
func sameReason(why string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return -1
		}
		return r
	}, why)
}
