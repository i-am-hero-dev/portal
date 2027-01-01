package reaction

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	eventmodel "iamhero.dev/internal/agentevent/model"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// HandOver tells who handed a task over. At is the last time, By are the agents
// that ever did; a person or the system is not in it. Claims are the released claims.
type HandOver struct {
	At     time.Time
	By     []Reporter
	Claims []taskmodel.ClaimSpan
}

// Reporter is an agent that handed the task over, by its actor id.
type Reporter struct {
	ID string
	At time.Time
	// Codex: its id or the name of its client says that it is a Codex session.
	Codex bool
}

// isCodex: the id of the session says that Codex runs it, whatever model that is.
func isCodex(sessionID string) bool { return strings.HasPrefix(sessionID, "codex-") }

// withReporters adds the work of the sessions that handed the task over without
// holding it then: a fix after a "back" is often made by a session that did not
// claim the task again. One of Codex that gave no session id adds the model codex to a:
// which session it was does not matter then. Where such work began is not known, so all the session
// did since it last held the task counts, else all it ever did. False: nothing
// says which session or run an agent was.
func (w *Workers) withReporters(ctx context.Context, a *Authors, ivs []eventmodel.Interval, by []Reporter, runs []*runnermodel.Run, tied func(Reporter) string) ([]eventmodel.Interval, bool, error) {
	ivs = slices.Clone(ivs)
	for _, rep := range by {
		run, err := w.isRun(ctx, rep.ID, runs)
		if err != nil {
			return nil, false, err
		}
		if run {
			continue // its models count anyway
		}
		sid, err := w.Activity.SessionOfActor(ctx, rep.ID, rep.At)
		if err == nil && sid == "" && rep.Codex {
			a.Main = addModel(a.Main, codexModel)
			continue
		}
		if err == nil && sid == "" {
			sid = tied(rep)
		}
		if err != nil || sid == "" {
			return nil, false, err
		}
		held := false
		var from time.Time
		for i := range ivs {
			iv := &ivs[i]
			if iv.SessionID != sid {
				continue
			}
			held = held || iv.Covers(rep.At)
			if iv.To != nil && iv.To.After(from) && !iv.To.After(rep.At) {
				from = *iv.To
			}
		}
		if !held {
			ivs = append(ivs, eventmodel.Interval{SessionID: sid, From: from, To: &rep.At})
		}
	}
	return ivs, true, nil
}

// isRun reports whether the actor is one of the runs: the runner that hands over
// what its run did, or the agent in it by the token of the run.
func (w *Workers) isRun(ctx context.Context, actorID string, runs []*runnermodel.Run) (bool, error) {
	id, _, _ := strings.Cut(actorID, "#")
	for _, r := range runs {
		if r.RunnerID != nil && r.RunnerID.Hex() == id {
			return true, nil
		}
		tokens, err := w.Tokens.RunTokenIDs(ctx, tenant.MustGet(ctx), r.ID.Hex())
		if err != nil {
			return false, fmt.Errorf("load the tokens of a run: %w", err)
		}
		if slices.Contains(tokens, id) {
			return true, nil
		}
	}
	return false, nil
}

// madeIn reports whether the session may have made a commit in iv: it held the
// task then and answered a little before. A claim nobody ended covers all later
// commits, also those of others. The minute is for clocks that differ.
func madeIn(at time.Time, iv *eventmodel.Interval, used *eventmodel.SessionUsage) bool {
	early, late := at.Add(time.Minute), at.Add(-time.Minute)
	if iv.From.After(early) || (iv.To != nil && iv.To.Before(late)) {
		return false
	}
	return slices.ContainsFunc(used.Usage, func(u eventmodel.UsageEntry) bool {
		return u.At.After(at.Add(-10*time.Minute)) && !u.At.After(early)
	})
}

// heldWhole is madeIn for a Codex session whose usage is not all there, so that it cannot
// show an answer. Only a claim that ended says that the session still worked then.
func heldWhole(at time.Time, iv *eventmodel.Interval) bool {
	return iv.To != nil && !iv.From.After(at.Add(time.Minute)) && !iv.To.Before(at.Add(-time.Minute))
}

// madeByRun is madeIn for the runs: a run commits only while it lives.
func madeByRun(at time.Time, runs []*runnermodel.Run) bool {
	return slices.ContainsFunc(runs, func(r *runnermodel.Run) bool {
		return r.Pipeline != runnermodel.ReviewPipeline && !r.ID.Timestamp().After(at.Add(time.Minute)) && !r.UpdatedAt.Before(at.Add(-time.Minute))
	})
}

// workEnd is when the work of ivs[n] on the task was over: when the session let
// the task go, else when its review was asked for or another session took it,
// whichever came first. now: it still goes on.
func workEnd(ivs []eventmodel.Interval, n int, asked, now time.Time) time.Time {
	iv := &ivs[n]
	if iv.To != nil {
		return *iv.To
	}
	end := now
	first := func(at time.Time) {
		if at.After(iv.From) && at.Before(end) {
			end = at
		}
	}
	first(asked)
	for i := range ivs {
		if ivs[i].SessionID != iv.SessionID {
			first(ivs[i].From)
		}
	}
	return end
}

// measured reports whether the usage has all the session did in iv up to end.
// The usage of a turn arrives when the turn ends, and until then the model may
// have changed: what the session answered with before says nothing.
func (w *Workers) measured(ctx context.Context, used *eventmodel.SessionUsage, iv *eventmodel.Interval, end time.Time) (bool, error) {
	// The oldest answers of a long session are cut, and an old plugin does not say
	// what it left out.
	if !used.Known || used.Through == nil || used.Through.Before(used.LastAt) || (used.From != nil && used.From.After(iv.Start())) {
		return false, nil
	}
	// Taking the task was work too, so an upload from before it lacks something.
	if !used.UpdatedAt.After(iv.Start()) {
		return false, nil
	}
	// The slack: the hub hears of a call a moment after it answered it.
	if end = end.Add(eventmodel.StartSlack); !used.UpdatedAt.Before(end) {
		return true, nil
	}
	missing, err := w.Activity.WorkedBetween(ctx, used.SessionID, used.UpdatedAt, end)
	if err != nil {
		return false, fmt.Errorf("look for work without usage: %w", err)
	}
	return !missing, nil
}

// addWork adds the models of the answers a session gave in iv. False: one of
// them, or all, name no model.
func (a *Authors) addWork(used *eventmodel.SessionUsage, iv *eventmodel.Interval) bool {
	known := false
	var before eventmodel.UsageEntry // the last answer before iv: it is the one that took the task
	for _, u := range used.Usage {
		switch {
		case !iv.Covers(u.At):
			if !u.Sidechain && u.At.Before(iv.Start()) && !u.At.Before(before.At) {
				before = u
			}
		case u.Model == "":
			return false
		case u.Sidechain:
			a.Helpers = addModel(a.Helpers, u.Model)
		default:
			known = true
			a.Main = addModel(a.Main, u.Model)
		}
	}
	if !known {
		// All usage is there and none in between: taken and let go by one answer.
		a.Main = addModel(a.Main, before.Model)
	}
	return known || before.Model != ""
}
