package runnercli

import (
	"context"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
)

// agentTry starts (or restarts) the agent and waits for it; -1 when a
// restart could not start.
func (a *autoRun) agentTry(ctx context.Context, v *verifier, try, maxTries int, feedback string, fromReview bool, started *bool) (int, error) {
	switch {
	case feedback == "":
	case fromReview:
		// The review prompt is already the whole message (reviewFeedback).
		v.say("── agent try %d: fixing the review findings\n", try)
	default:
		feedback = feedbackPrompt(a.r.TaskKey, try, maxTries, feedback)
		v.say("── agent try %d of at most %d: fixing what verify found\n", try, maxTries)
	}
	done, stop, serr := a.l.startAgent(ctx, a.r, a.ws, a.f, a.ep, a.session, a.rcs, a.skills, a.secrets, a.ship, feedback)
	if serr != nil {
		if !*started {
			return 0, serr
		}
		a.log.Warn("restart the agent", zap.Int("try", try), zap.Error(serr))
		return -1, nil
	}
	if !*started {
		*started = true
		if !a.running(ctx, stop, done) {
			return -1, errRunEnded
		}
	}
	return a.l.watch(ctx, done, stop, func() string { return model.RunRunning }, nil, a.report, a.log), nil
}
