package reaction

import (
	"fmt"
	"slices"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

// pushLine is what was pushed to one pull request or to the default branch of one repo. Each
// waits for itself.
type pushLine struct {
	pushes []Push
	next   time.Time // when it is looked at
	until  time.Time // when that ends, zero before the first look
}

func (l *pushLine) of(x *Push) bool {
	return l.pushes[0].sameLine(x)
}

// add takes a push to the line. One that is known, or older than the last one, does not
// make the wait longer.
func (l *pushLine) add(x *Push) {
	last := &l.pushes[len(l.pushes)-1]
	if x.PR != 0 { // its last commit is all that counts
		if x.At.After(last.At) {
			*l = *newLine(x)
		}
		return
	}
	known := func(sha string) bool {
		return slices.ContainsFunc(l.pushes, func(o Push) bool { return slices.Contains(o.SHAs, sha) })
	}
	if !slices.ContainsFunc(x.SHAs, func(sha string) bool { return !known(sha) }) {
		return
	}
	l.pushes, l.until = append(l.pushes, *x), time.Time{}
	newest := slices.MaxFunc(l.pushes, func(a, b Push) int { return a.At.Compare(b.At) })
	l.next = newest.At.Add(Grace)
}

func newLine(x *Push) *pushLine { return &pushLine{pushes: []Push{*x}, next: x.At.Add(Grace)} }

// pushedByLine is PushedWorkflow with a wait for each line.
func pushedByLine(ctx workflow.Context, in PushedInput, came workflow.ReceiveChannel) error {
	var lines []*pushLine
	receive := func() {
		for {
			var x Push // a new one each time: a field that is not sent would keep its value
			if !came.ReceiveAsync(&x) {
				return
			}
			if at := slices.IndexFunc(lines, func(l *pushLine) bool { return l.of(&x) }); at >= 0 {
				lines[at].add(&x)
			} else {
				lines = append(lines, newLine(&x))
			}
		}
	}
	if _, err := workflow.AwaitWithTimeout(ctx, Grace, func() bool { return came.Len() > 0 }); err != nil { // the first comes with the start
		return fmt.Errorf("wait for a push: %w", err)
	}
	for receive(); len(lines) > 0; receive() {
		l := slices.MinFunc(lines, func(a, b *pushLine) int { return a.next.Compare(b.next) })
		if left := l.next.Sub(workflow.Now(ctx)); left > 0 {
			if _, err := workflow.AwaitWithTimeout(ctx, left, func() bool { return came.Len() > 0 }); err != nil {
				return fmt.Errorf("wait for the end of a push: %w", err)
			}
			continue
		}
		if l.until.IsZero() {
			l.until = workflow.Now(ctx).Add(pushedTime)
		}
		seen := len(l.pushes)
		first := l.pushes[0].At
		s, err := lookAtPushed(ctx, in, l.pushes)
		if err != nil {
			return err
		}
		receive()
		if len(l.pushes) != seen || !l.pushes[0].At.Equal(first) { // pushed again during the look
			continue
		}
		if now := workflow.Now(ctx); s.Outcome == Later && now.Before(l.until) {
			l.next = now.Add(pushedLookEvery)
			if s.In > 0 {
				l.next = now.Add(s.In)
			}
			continue
		}
		if s.Outcome == Later {
			if err = sayPushedFailed(ctx, in, s.Why); err != nil {
				return err
			}
		}
		lines = slices.DeleteFunc(lines, func(o *pushLine) bool { return o == l })
	}
	return nil
}

// lookAtPushed has the pushes looked at. A failure is a reason to look again.
func lookAtPushed(ctx workflow.Context, in PushedInput, pushes []Push) (s Step, err error) {
	err = workflow.ExecuteActivity(ctx, pushedActivity, in, pushes).Get(ctx, &s)
	switch {
	case temporal.IsCanceledError(err) || gone(err):
		return s, err //nolint:wrapcheck // the workflow ends with it
	case err != nil:
		workflow.GetLogger(ctx).Warn("pushed work is looked at again", "error", err)
		return Step{Outcome: Later, Why: "what was pushed could not be read"}, nil
	}
	return s, nil
}
