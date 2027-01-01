package runnercli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// reportTry is how long one try of a report may take: a session may wait for it,
// and the hub answers in milliseconds.
const reportTry = 5 * time.Second

// reportPauses are the waits before the second and the third try.
var reportPauses = []time.Duration{300 * time.Millisecond, 1500 * time.Millisecond}

// reportFor is enough for every try of a report.
func reportFor() time.Duration {
	all := reportTry
	for _, p := range reportPauses {
		all += p + reportTry
	}
	return all
}

// Report sends a heartbeat or event of a run, and sends it again while the way to
// the hub is broken: the hub may have applied one whose answer was lost, and knows
// the copy by its number. A hub that does not know numbers gets each report once.
func (c *Client) Report(ctx context.Context, runID string, rep *proto.Report) (*proto.ReportReply, error) {
	one, done, err := c.numberReport(ctx, runID, rep)
	if err != nil {
		return nil, err
	}
	defer done()
	return one.send(ctx, c.numbered.Load)
}

// confirmLease confirms a lease. It says nothing new about the run, so a hub that
// does not know numbers may get it twice as well.
func (c *Client) confirmLease(ctx context.Context, runID string) (*proto.ReportReply, error) {
	if c.reports.kept(runID) {
		// Without a number it renews the lease and does not overtake the loss that waits.
		return c.reportOnce(ctx, runID, &proto.Report{State: model.RunPreparing, KeeperSession: true})
	}
	one, done, err := c.numberReport(ctx, runID, &proto.Report{State: model.RunPreparing, KeeperSession: true})
	if err != nil {
		return nil, err
	}
	defer done()
	return one.send(ctx, func() bool { return true })
}

// numberedReport is one report of a run with its number. However often it is
// sent, it is the same report to the hub.
type numberedReport struct {
	c   *Client
	run string
	rep proto.Report
	// unsure: a try failed. Whatever the error says, the hub may have applied the
	// report before it: an HTTP 500 can come after the write.
	unsure bool
}

// numberReport waits for the turn of the run and gives the report its number. No
// other report of the run is sent until done is called: a newer one would make
// the hub drop this one.
func (c *Client) numberReport(ctx context.Context, runID string, rep *proto.Report) (one *numberedReport, done func(), err error) {
	if done, err = c.reports.turn(ctx, runID); err != nil {
		return nil, nil, fmt.Errorf("wait for the report before this one: %w", err)
	}
	one = &numberedReport{c: c, run: runID, rep: *rep}
	one.rep.Number = c.reports.next()
	return one, done, nil
}

func (r *numberedReport) send(ctx context.Context, again func() bool) (*proto.ReportReply, error) {
	reply, err := r.tries(ctx, again)
	if err != nil || reply.Last <= r.rep.Number {
		return reply, err
	}
	// The higher number is from before a restart and the clock went back, or from
	// another machine.
	r.c.reports.heard(reply.Last)
	if r.unsure && r.rep.KeeperIssue != "" {
		// Perhaps applied, and a newer process of this runner took the session
		// over and retried it since: under a new number the loss would undo that.
		// A clock that went back does not lead here: a loss is numbered after the
		// counter has heard the hub's number from Readopt.
		return reply, nil
	}
	r.rep.Number = r.c.reports.next()
	return r.tries(ctx, again)
}

func (r *numberedReport) tries(ctx context.Context, again func() bool) (*proto.ReportReply, error) {
	for i := 0; ; i++ {
		// The try's time starts after a beat limit, or a report would be lost to it.
		reply, err := r.c.reportOnce(tryUpTo(ctx, reportTry), r.run, &r.rep)
		if err == nil {
			r.c.numbered.Store(reply.Last > 0)
			return reply, nil
		}
		if _, limited := rateLimited(err); !limited { // a limited one was not applied
			r.unsure = true
		}
		if i == len(reportPauses) || !again() || !connectionLost(err) {
			return reply, err
		}
		if sleepCtx(ctx, reportPauses[i]); ctx.Err() != nil {
			return nil, err // it says more than that the time is over
		}
	}
}

// errAnswerCut: the connection broke while the hub's answer was read.
var errAnswerCut = errors.New("read hub answer")

// connectionLost: no whole answer of the hub itself, so another try may get one. A
// proxy in front of it answers 502, 503 or 504 while the hub restarts.
func connectionLost(err error) bool {
	if he := (*HubError)(nil); errors.As(err, &he) {
		return he.Status == http.StatusBadGateway || he.Status == http.StatusServiceUnavailable || he.Status == http.StatusGatewayTimeout
	}
	return errors.As(err, new(net.Error)) || errors.Is(err, errAnswerCut)
}
