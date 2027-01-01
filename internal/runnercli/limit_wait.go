package runnercli

import (
	"context"
	"errors"
	"time"

	"github.com/i-am-hero-dev/agents/providers/claude/claudecli"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/usagelimit"
	"iamhero.dev/pkg/utc"
)

// An agent whose login used up its plan did not fail: the runner waits for the
// reset and goes on in the same conversation. No try is used, nobody is asked.

// afterLimit is the message that goes on with the work.
const afterLimit = "The usage limit that stopped you is over. Go on with your work from where you stopped. What you did before is still there: do not start again."

// maxRunLife only ends the reports of a run that hangs. Its work has limits of its
// own, and a wait for a weekly reset takes days; the hub keeps its key alive then.
const maxRunLife = 60 * 24 * time.Hour

// toldByAgent is what the stream of an agent says beside its work.
type toldByAgent struct {
	models []model.StepModel   // from the result event
	limits usagelimit.Measured // of the login the agent uses, whichever that is
}

func (t *toldByAgent) add(ev *claudecli.StreamEvent) {
	t.models = keepModels(t.models, ev)
	if m, ok := usagelimit.FromClaude(ev.Raw); ok {
		t.limits = m
	}
}

// limitWait waits for the resets of one agent step of a run in a sandbox.
type limitWait struct {
	l      *Loop
	report func(string, *int) (*proto.ReportReply, error)
	// show sets the end of the wait for every following report; nil = no wait.
	show func(until *time.Time)
	log  *zap.Logger
}

// run starts the agent, and again after each limit that it met. The first start
// gets "", every other the message to go on with. A limit that no wait can end
// (see usagelimit.Waits) comes back as the *usagelimit.Stop.
func (w *limitWait) run(ctx context.Context, start func(goOn string) (int, error)) (int, error) {
	var waits usagelimit.Waits
	for goOn := ""; ; goOn = afterLimit {
		exit, err := start(goOn)
		var stop *usagelimit.Stop
		if !errors.As(err, &stop) || ctx.Err() != nil {
			return exit, err
		}
		until, ok := waits.Next(stop, utc.Now())
		if !ok {
			until = utc.Now().Add(model.LimitRetry)
		} else if w.l.limitPause > 0 {
			until = utc.Now().Add(w.l.limitPause)
		}
		w.log.Info("the agent is at its usage limit", zap.String("said", stop.Said), zap.Time("until", until))
		w.show(&until)
		if !ok { // the hub has to know the limit all the same
			if _, rerr := w.report(model.RunRunning, nil); rerr != nil {
				w.log.Warn("report the usage limit", zap.Error(rerr))
			}
			w.show(nil) // a run that goes on without this agent does not wait
			return exit, err
		}
		if err = w.sitOut(ctx, until); err != nil {
			return -1, err
		}
	}
}

// longWait: a run in a sandbox does not outlive the runner, so a restart waits for it.
// While a reset is further away than this, the restart is put off and the runner goes
// on taking work; see Loop.restartDue.
const longWait = time.Hour

// sitOut heartbeats until the time has come. errRunStopped: the run ended first.
func (w *limitWait) sitOut(ctx context.Context, until time.Time) error {
	tctx, stop := context.WithCancel(ctx)
	defer stop()
	back, gone := w.l.park()
	done, now, waited := make(chan error, 1), make(chan struct{}, 1), make(chan struct{})
	now <- struct{}{} // the first report says that it waits
	go func() {
		defer close(waited)
		far := false
		setFar := func(now bool) {
			if far != now {
				far = now
				w.l.countFar(now)
			}
		}
		defer setFar(false)
		// In short steps: a timer stands still while the computer sleeps.
		for left := until.Sub(utc.Now()); left > 0 && tctx.Err() == nil; left = until.Sub(utc.Now()) {
			setFar(left > longWait)
			sleepCtx(tctx, min(left, time.Minute))
		}
		setFar(false)
		for tctx.Err() == nil && !back() {
			sleepCtx(tctx, 3*time.Second)
		}
		done <- tctx.Err()
	}()
	w.l.watch(ctx, done, stop, func() string { return model.RunRunning }, now, w.report, w.log)
	<-waited
	if tctx.Err() != nil {
		gone()
		return errRunStopped
	}
	w.show(nil)
	if _, err := w.report(model.RunRunning, nil); err != nil {
		if runEnded(err) {
			return errRunStopped
		}
		w.log.Warn("report the end of the usage limit", zap.Error(err)) // the next heartbeat says it
	}
	return nil
}

func (l *Loop) newLimitWait(shown *reported, report func(string, *int) (*proto.ReportReply, error), log *zap.Logger) limitWait {
	return limitWait{l: l, report: report, show: shown.setLimit, log: log}
}

// atLimit marks the end of an agent that its usage limit stopped.
func atLimit(said string, isError bool, failed error, m usagelimit.Measured) error {
	if !isError {
		return failed
	}
	if stop, ok := usagelimit.Detect(said, utc.Now().In(time.Local)); ok && stop.Confirm(m, utc.Now()) { // the program names clock times of this computer's zone
		return stop
	}
	return failed
}
