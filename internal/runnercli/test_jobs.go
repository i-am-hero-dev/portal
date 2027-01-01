package runnercli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

// testsDir holds the clones of the test jobs that run now.
const testsDir = "tests"

// testHub is the part of the hub that has test jobs.
type testHub interface {
	// LeaseTest returns the next job, nil when none came within the wait.
	LeaseTest(ctx context.Context) (*proto.TestJob, error)
	// ReportTest: ErrRunGone = the job is not this machine's any more.
	ReportTest(ctx context.Context, id string, r *proto.TestReport) error
}

var _ testHub = (*Client)(nil)

// LeaseTest implements testHub.
func (c *Client) LeaseTest(ctx context.Context) (*proto.TestJob, error) {
	var out proto.TestJob
	ok, err := c.postMaybe(ctx, proto.PathTestLease, struct{}{}, &out)
	if err != nil || !ok {
		return nil, err
	}
	return &out, nil
}

// ReportTest implements testHub.
func (c *Client) ReportTest(ctx context.Context, id string, r *proto.TestReport) error {
	var none struct{}
	err := c.post(ctx, fmt.Sprintf(proto.PathTestReportFmt, id), r, &none)
	var he *HubError
	switch {
	case errors.Is(err, errNoContent):
		return nil
	case errors.As(err, &he) && he.Status == http.StatusNotFound:
		return ErrRunGone
	}
	return err
}

// testLane is the attempt of one kind that runs, or ran last.
type testLane struct {
	stop context.CancelCauseFunc
	done chan struct{} // closed when nothing of it, or of those before it, is left
}

var (
	errTestReplaced  = errors.New("the hub gave this machine another job of the kind")
	errTestNoContact = errors.New("the hub did not hear from this machine")
)

// testJobs takes test jobs until ctx ends, then waits for those that run: they give
// their job back. It is beside Leases and counts nothing there, so tests never take
// the place of an agent. One attempt of a kind runs at a time: the hub sees to it, and
// the lanes here do when the hub has lost sight of this machine.
func (l *Loop) testJobs(ctx context.Context) {
	hub, ok := l.Hub.(testHub)
	if !ok || !l.Cfg.TestJobs {
		return
	}
	l.endLeftTests(ctx)
	lanes := map[string]*testLane{}
	var running sync.WaitGroup
	defer func() {
		ended := make(chan struct{})
		go func() { defer close(ended); running.Wait() }()
		if !overWithin(ended, 2*time.Minute) {
			l.Log.Warn("a test job hangs: the next runner ends what is left of it")
		}
	}()
	for ctx.Err() == nil {
		if l.testsBlocked() {
			sleepCtx(ctx, 3*time.Second)
			continue
		}
		// From before the question: the hub counts the lease from its answer.
		leased, over := countdown(l.testLeaseTime())
		pause, waited := countdown(min(l.Beat, 5*time.Second))
		j, err := hub.LeaseTest(ctx)
		var he *HubError
		switch {
		case errors.Is(err, ErrRevoked):
			return // Leases ends the runner
		case errors.As(err, &he) && he.Status == http.StatusNotFound: // a hub older than this runner
			sleepCtx(ctx, 5*time.Minute)
		case err != nil:
			if ctx.Err() == nil {
				l.Log.Warn("ask for a test job", zap.Error(err))
				sleepCtx(ctx, 5*time.Second)
			}
		case j == nil:
			// The hub answers at once, not after its wait, until a hello told it that
			// this machine takes test jobs.
			if left := pause(); left > 0 {
				sleepCtx(ctx, left)
			}
		case l.testsBlocked(): // since the question was asked
			l.reportTest(ctx, hub, j, &proto.TestReport{State: proto.TestWaiting}, l.Log)
		default:
			work, stop := context.WithCancelCause(ctx)
			before, lane := lanes[j.Kind], &testLane{stop: stop, done: make(chan struct{})}
			lanes[j.Kind] = lane
			running.Go(func() {
				defer close(lane.done)
				defer stop(nil)
				l.testJob(ctx, work, hub, j, before, lane, leased)
				if before != nil {
					<-before.done
				}
			})
		}
		waited()
		over()
	}
}

// testLeaseTime is how long a test job runs without news from the hub. The hub gives it
// out again after proto.TestSilence; the command is stopped before that.
func (l *Loop) testLeaseTime() time.Duration {
	if l.testLease != 0 {
		return l.testLease
	}
	return proto.TestSilence * 3 / 4
}

// testJob runs one job from its lease to its result. work ends with the lease, ctx with
// the runner. left is what is left of the lease until the first heartbeat.
func (l *Loop) testJob(ctx, work context.Context, hub testHub, j *proto.TestJob, before, lane *testLane, left func() time.Duration) {
	log := l.Log.With(zap.String("test job", j.ID), zap.String("kind", j.Kind), zap.String("repo", j.Repo), zap.String("sha", j.SHA))
	if err := checkTestJob(j); err != nil {
		l.reportTest(ctx, hub, j, brokenTest(err), log)
		return
	}
	awake := l.newRunAwake(log)
	defer awake.end()
	out := newLogEnd(proto.MaxTestLog)
	silent := time.AfterFunc(left(), func() { lane.stop(errTestNoContact) })
	defer silent.Stop()
	renewable, ended := countdown(l.longestTest(j))
	defer ended()
	hangs := false
	beating := l.beating(func() {
		if renewable() < 0 {
			if !hangs { // without news the job is stopped here and freed at the hub
				hangs = true
				l.testsStuck.Add(1)
				log.Warn("test jobs wait: this one hangs")
			}
			return
		}
		renewed, over := countdown(l.testLeaseTime())
		defer over()
		call, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		err := hub.ReportTest(call, j.ID, &proto.TestReport{Lease: j.Lease, State: proto.TestRunning, Log: out.String()})
		awake.heard(err == nil)
		switch {
		case err == nil:
			silent.Reset(renewed())
		case errors.Is(err, ErrRunGone):
			lane.stop(ErrRunGone)
		case ctx.Err() == nil:
			log.Warn("report a test job", zap.Error(err))
		}
	})
	a := l.testAttempt(fmt.Sprintf("%s-%d", j.ID, j.Lease))
	res := &proto.TestReport{State: proto.TestWaiting} // given back: another try runs it from the start
	if before.gone(work, &l.testsStuck, log) {
		log.Info("test job starts")
		res = l.runTest(work, j, a, out)
	}
	over, stuck := l.endAttempt(ctx, a, log)
	if stuck != nil { // said before the hub hears that this lane is free
		l.testsStuck.Add(1)
		defer l.testsStuck.Add(-1)
	}
	beating()
	if hangs {
		defer l.testsStuck.Add(-1)
	}
	switch cause := context.Cause(work); {
	case ctx.Err() != nil:
		res = &proto.TestReport{State: proto.TestWaiting}
	case stuck != nil:
		res = brokenTest(stuck)
	case cause != nil:
		log.Info("the test job is not ours any more", zap.Error(cause))
		return
	}
	res.Log = out.String()
	l.reportTest(ctx, hub, j, res, log)
	awake.end()
	l.overOrStopped(ctx, over) // this machine takes no test job until then
}

// gone stops the attempt before and waits until nothing of it is left; false: it takes
// too long, or work ended. One that takes too long is counted in stuck until it is over.
func (t *testLane) gone(work context.Context, stuck *atomic.Int32, log *zap.Logger) bool {
	if t == nil {
		return work.Err() == nil
	}
	t.stop(errTestReplaced)
	late := time.NewTimer(3 * time.Minute)
	defer late.Stop()
	select {
	case <-t.done:
		return work.Err() == nil
	case <-work.Done():
	case <-late.C:
		log.Warn("the job of this kind before is not stopped yet")
		stuck.Add(1)
		go func() {
			<-t.done
			stuck.Add(-1)
		}()
	}
	return false
}

// reportTest tells the hub how the job ended.
func (l *Loop) reportTest(ctx context.Context, hub testHub, j *proto.TestJob, res *proto.TestReport, log *zap.Logger) {
	res.Lease = j.Lease
	last, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	if err := retryDelivery(last, func() error { return hub.ReportTest(last, j.ID, res) }); err != nil && !runEnded(err) {
		log.Warn("report the result of a test job: the hub gives it out again", zap.Error(err))
	}
	log.Info("test job ended", zap.String("state", res.State), zap.String("why", res.Reason))
}
