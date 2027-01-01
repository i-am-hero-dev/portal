package reaction

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"time"

	eventmodel "iamhero.dev/internal/agentevent/model"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// withClaims adds the released claims to the intervals: of two tasks held, one has no open one.
// The first held of all worked until the end. between are the sessions seen only between the ends
// of a claim: they add their models and nothing else. One of Codex with no session adds its model.
func (w *Workers) withClaims(ctx context.Context, a *Authors, ivs []eventmodel.Interval, claims []taskmodel.ClaimSpan, runs []*runnermodel.Run) (all, between []eventmodel.Interval, held int, err error) {
	all = slices.Clone(ivs)
	var others []eventmodel.Interval
	isRun := map[string]bool{}
	for i := range claims {
		c := &claims[i]
		run, asked := isRun[c.ActorID]
		if !asked {
			if run, err = w.isRun(ctx, c.ActorID, runs); err != nil {
				return nil, nil, 0, err
			}
			isRun[c.ActorID] = run
		}
		if run {
			continue // its models count anyway
		}
		sids, err := w.claimants(ctx, c)
		if err != nil {
			return nil, nil, 0, err
		}
		if sid := sessionThatHeld(ivs, c); len(sids) == 0 && sid != "" {
			sids = []string{sid} // all of the claim counts, pauses too
		}
		if len(sids) == 0 && c.Codex {
			a.Main = addModel(a.Main, codexModel)
		}
		for _, sid := range sids {
			iv := eventmodel.Interval{SessionID: sid, From: c.From, To: &c.To}
			if c.Own {
				all = append(all, iv)
			} else {
				others = append(others, iv)
			}
		}
		alive, err := w.Activity.SessionsOfActor(ctx, c.ActorID, c.From, c.To)
		if err != nil {
			return nil, nil, 0, fmt.Errorf("list the sessions of a claim: %w", err)
		}
		for _, sid := range alive {
			if slices.Contains(sids, sid) {
				continue
			}
			// /clear and /resume leave sessions that did nothing and never upload usage.
			worked, err := w.Activity.WorkedBetween(ctx, sid, c.From, c.To)
			if err != nil {
				return nil, nil, 0, fmt.Errorf("check the work of a session: %w", err)
			}
			if worked {
				between = append(between, eventmodel.Interval{SessionID: sid, From: c.From, To: &c.To})
			}
		}
	}
	return append(all, others...), between, len(all), nil
}

// claimants are the sessions behind a claim at its start and at its end: a process keeps
// its claims when it starts a new session.
func (w *Workers) claimants(ctx context.Context, c *taskmodel.ClaimSpan) ([]string, error) {
	var out []string
	for _, at := range []time.Time{c.From, c.To} {
		sid, err := w.Activity.SessionOfActor(ctx, c.ActorID, at)
		if err != nil {
			return nil, fmt.Errorf("find the session of a claim: %w", err)
		}
		if sid != "" && !slices.Contains(out, sid) {
			out = append(out, sid)
		}
	}
	return out, nil
}

// oldName is what older hooks sent as the session of an actor: two process ids.
var oldName = regexp.MustCompile(`#[0-9]+-[0-9]+$`)

// sessionThatHeld is for a claim under such a name, which no session has: the one session
// whose stored work intervals started when the claim did and ended when it was released.
// "" = none, or another session held the task meanwhile: then nobody can tell.
func sessionThatHeld(stored []eventmodel.Interval, c *taskmodel.ClaimSpan) string {
	if !c.Own || !oldName.MatchString(c.ActorID) {
		return ""
	}
	near := func(a, b time.Time) bool { return a.Sub(b).Abs() <= eventmodel.StartSlack }
	var found string
	var began, ended bool
	for i := range stored {
		iv := &stored[i]
		if !iv.From.Before(c.To) || (iv.To != nil && !iv.To.After(c.From)) {
			continue // another time
		}
		if found != "" && found != iv.SessionID {
			return ""
		}
		found = iv.SessionID
		began, ended = began || near(iv.From, c.From), ended || (iv.To != nil && near(*iv.To, c.To))
	}
	if !began || !ended {
		return ""
	}
	return found
}
