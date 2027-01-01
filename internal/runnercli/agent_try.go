package runnercli

import (
	"context"
	"errors"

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
	return a.atLimit.run(ctx, func(goOn string) (int, error) { return a.tryOnce(ctx, try, feedback, goOn, started) })
}

func (a *autoRun) tryOnce(ctx context.Context, try int, feedback, goOn string, started *bool) (int, error) {
	done, stop, serr := a.startAgent(ctx, feedback, goOn)
	if serr != nil {
		if !*started || errors.Is(serr, errEndpointAway) {
			return -1, serr
		}
		a.log.Warn("restart the agent", zap.Int("try", try), zap.Error(serr))
		return -1, nil
	}
	done, away := noteAway(done)
	if !*started {
		*started = true
		if !a.running(ctx, stop, done) {
			return -1, errRunEnded
		}
	}
	exit := a.l.watch(ctx, done, stop, func() string { return model.RunRunning }, nil, a.report, a.log)
	return exit, away()
}

// startAgent builds the agent of this run and starts it; the price the CLI
// reports at the end goes onto the step that is running (the agent step).
func (a *autoRun) startAgent(ctx context.Context, feedback, goOn string) (done <-chan error, stop func(), err error) {
	ag, err := a.l.agentRun(ctx, a.r, a.ws, a.f, a.ep, a.session, a.rcs, a.skills, a.secrets, a.ship, feedback)
	if err != nil {
		return nil, nil, err
	}
	ag.GoOn = goOn
	ag.OnCost = a.trail.addCost
	return a.l.launch(ctx, ag)
}
