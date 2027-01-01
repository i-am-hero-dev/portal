package runnercli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
)

// awakeAgain is the wait before caffeinate is started again after it failed.
const awakeAgain = time.Minute

// alwaysAwake holds this Mac awake all the time that the runner works, for an owner who
// set Config.StayAwake, and knows whether it does. The setting is read when the runner
// starts. Without -i a Mac on battery sleeps as it likes.
type alwaysAwake struct {
	wanted bool
	again  time.Duration
	// start starts caffeinate and returns what waits for its end; tests replace it.
	start func(ctx context.Context) (wait func() error, err error)
	// setting is Config.StayAwake as it is in the file now.
	setting func() bool

	mu  sync.Mutex
	err error // why the Mac is not held awake now
}

func newAlwaysAwake(cfg *Config, reload func() (*Config, error)) *alwaysAwake {
	a := &alwaysAwake{wanted: cfg.StayAwake, again: awakeAgain, start: startCaffeinate}
	a.setting = func() bool {
		if fresh, err := reload(); err == nil {
			return fresh.StayAwake
		}
		return a.wanted // the file cannot be read: other checks say so
	}
	return a
}

func startCaffeinate(ctx context.Context) (func() error, error) {
	cmd := caffeinateCmd(ctx, "-s")
	return cmd.Wait, cmd.Start()
}

// hold keeps the Mac awake until the returned func is called. It starts caffeinate again
// when that did not start or ended by itself.
func (a *alwaysAwake) hold(ctx context.Context, log *zap.Logger) (release func()) {
	if !a.wanted {
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	wait, err := a.begin(ctx, log)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if err == nil {
				ended := fmt.Errorf("caffeinate ended by itself: %w", cmp.Or(wait(), errors.New("exit status 0")))
				if ctx.Err() == nil {
					a.tell(ended, log)
				}
			}
			sleepCtx(ctx, a.again)
			if ctx.Err() != nil {
				return
			}
			wait, err = a.begin(ctx, log)
		}
	}()
	return func() { cancel(); <-done }
}

func (a *alwaysAwake) begin(ctx context.Context, log *zap.Logger) (func() error, error) {
	wait, err := a.start(ctx)
	if err != nil {
		err = fmt.Errorf("caffeinate did not start: %w", err)
	}
	a.tell(err, log)
	return wait, err
}

func (a *alwaysAwake) tell(err error, log *zap.Logger) {
	a.mu.Lock()
	a.err = err
	a.mu.Unlock()
	if err != nil {
		log.Warn("the machine is not kept awake", zap.Error(err), zap.Duration("nextTry", a.again))
		return
	}
	log.Info("keeping the machine awake on mains power while the runner works")
}

// check says on the runner's card whether this Mac may fall asleep between runs.
func (a *alwaysAwake) check() model.Check {
	a.mu.Lock()
	err := a.err
	a.mu.Unlock()
	c := model.Check{Name: "awake", Level: model.CheckOK}
	switch now := a.setting(); {
	case now && !a.wanted:
		c.Level, c.Detail, c.Fix = model.CheckWarn, "kept awake only during a run: \"stayAwake\" was set after this runner started", "restart the runner: iamhero install"
	case now && err != nil:
		c.Level, c.Detail, c.Fix = model.CheckWarn, "not kept awake now: "+err.Error(), "nothing to do if it goes away: it is started again every minute"
	case a.wanted && !now && err != nil:
		c.Level, c.Detail, c.Fix = model.CheckWarn, "not kept awake now, and \"stayAwake\" was taken out after this runner started: "+err.Error(), "restart the runner: iamhero install"
	case a.wanted && !now:
		c.Level, c.Detail, c.Fix = model.CheckWarn, "kept awake on mains power: \"stayAwake\" was taken out after this runner started", "restart the runner: iamhero install"
	case now:
		c.Detail = "kept awake on mains power while the runner works"
	default:
		c.Detail = onlyDuringARun()
	}
	return c
}

func onlyDuringARun() string {
	return "kept awake only during a run: asleep it takes no work. Set \"stayAwake\": true in " + mustConfigPath() + " to change it"
}

// awakeChecks is the check "awake" of a Mac. a is nil in another process than the runner:
// that one knows the setting, not whether the runner holds the Mac awake.
func awakeChecks(cfg *Config, a *alwaysAwake, mac bool) []model.Check {
	switch {
	case !mac:
		return nil
	case a != nil:
		return []model.Check{a.check()}
	case cfg.StayAwake:
		return []model.Check{{Name: "awake", Level: model.CheckOK, Detail: "set to stay awake on mains power while the runner works. Whether it is held awake now is on Settings → Runners"}}
	}
	return []model.Check{{Name: "awake", Level: model.CheckOK, Detail: onlyDuringARun()}}
}

// awakeNow is checks with the check "awake" of this moment: the others may be minutes old.
func (d *Doctor) awakeNow(checks []model.Check) []model.Check {
	i := slices.IndexFunc(checks, func(c model.Check) bool { return c.Name == "awake" })
	if i < 0 || d.awake == nil {
		return checks
	}
	checks = slices.Clone(checks)
	checks[i] = d.awake.check()
	return checks
}
