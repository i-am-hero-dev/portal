package runnercli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

// launchAgainAfter is how long after a failed launch a review is launched again.
const launchAgainAfter = time.Minute

// copyTime bounds one git call that prepares a review. On a machine under
// heavy load it can take minutes that otherwise take a second.
const copyTime = 10 * time.Minute

// errNotFilled: what a session needs could not be prepared on this machine.
var errNotFilled = errors.New("prepare the session")

// hopeless is a failure of what was asked for or set up: it is the same in a minute.
type hopeless struct{ error }

func (h hopeless) Unwrap() error { return h.error }

// notFilled marks a failure of a step before the agent has its message.
func notFilled(err error) error {
	if err == nil || errors.Is(err, errNotFilled) {
		return err
	}
	return fmt.Errorf("%w: %w", errNotFilled, err)
}

// copySlot lets one copy for a review run at a time: reviews launched together
// slow each other down until git runs out of its time.
var copySlot = make(chan struct{}, 1)

// copyGit is GitEnv for a call that copies a repo: it waits for the copies of other
// reviews, and the wait does not count as its time.
func copyGit(ctx context.Context, dir string, env []string, args ...string) error {
	select {
	case copySlot <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-copySlot }()
	_, err := GitEnv(ctx, dir, env, args...)
	return err
}

// launchTwice launches the review of a commit once more, a while after a launch that
// failed on this machine. Each try gets its own copy of the run, because a launch
// changes it. The heartbeats go on meanwhile, and a Stop of the hub ends the wait.
func (l *Loop) launchTwice(ctx context.Context, r *proto.Run, launch func(context.Context, *proto.Run) error) error {
	first := *r
	err := launch(ctx, &first)
	if err == nil || r.ReviewCommit == "" {
		return err
	}
	if err = l.clearLaunch(r.ID, err); !canLaunchAgain(err) {
		return err
	}
	l.Log.Warn("the review did not start, one more try follows", zap.String("run", r.ID), zap.Error(err))
	wait, stop := l.beatPreparing(ctx, l.hostedReport(ctx, r.ID), l.Log)
	select {
	case <-wait.Done():
	case <-time.After(cmp.Or(l.again, launchAgainAfter)):
	}
	stop()
	if wait.Err() != nil { // the hub ended the run, or the runner stops
		return err
	}
	second := *r
	if err = launch(ctx, &second); err != nil {
		err = l.clearLaunch(r.ID, err)
	}
	return err
}

// clearLaunch removes the folders that a failed launch left: the next one begins as the
// first did, and nothing stays after the last. It leaves them when an agent may still work
// there, and says so. It returns why the launch failed, with what went wrong here.
func (l *Loop) clearLaunch(run string, why error) error {
	if errors.Is(why, errNotRolledBack) || !runIDRe.MatchString(run) {
		return why
	}
	if live, err := inspectKeeper(l.Cfg.DataDir, run); live || err != nil {
		return errors.Join(why, fmt.Errorf("%w: an agent may still be there", errNotRolledBack), err)
	}
	if err := dropRunFolders(l.Cfg.DataDir, run); err != nil {
		return errors.Join(why, hopeless{fmt.Errorf("clean up after the launch: %w", err)})
	}
	return why
}

// canLaunchAgain: the agent was given no message, nothing of it is left, and another
// try can end otherwise.
func canLaunchAgain(err error) bool {
	for _, no := range []error{errNotRolledBack, errStoppedEarly, ErrRunGone, ErrStaleEpoch, errBadCommit, errAmbiguousCommit} {
		if errors.Is(err, no) {
			return false
		}
	}
	return !errors.As(err, new(hopeless)) && (errors.Is(err, errNotFilled) || errors.Is(err, errNotAttached))
}
