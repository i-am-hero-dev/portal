package reaction

import (
	"context"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

// What tells which model worked: the usage of the sessions that held the task,
// and the steps of its runs.
type (
	// Intervals says which sessions held the task, and when.
	Intervals interface {
		IntervalsForTasks(ctx context.Context, taskIDs []bson.ObjectID) ([]eventmodel.Interval, error)
	}
	// Usage lists the answers of sessions with their models.
	Usage interface {
		UsageBySessions(ctx context.Context, ids []string, within eventmodel.UsageRange) ([]eventmodel.SessionUsage, error)
	}
	// HandOvers tells who handed the task over, when last, and who had claimed it.
	HandOvers interface {
		HandedOver(ctx context.Context, taskID bson.ObjectID) (HandOver, error)
	}
	// Activity knows what the hooks of a session reported.
	Activity interface {
		// WorkedBetween: a prompt or a tool call after from, up to to.
		WorkedBetween(ctx context.Context, sessionID string, from, to time.Time) (bool, error)
		// SessionOfActor finds the session behind an agent's calls; "" = not known.
		SessionOfActor(ctx context.Context, actorID string, at time.Time) (string, error)
		// SessionsOfActor lists all of them that were alive at some time from from to to.
		SessionsOfActor(ctx context.Context, actorID string, from, to time.Time) ([]string, error)
	}
	// RunTokens lists the ids of the tokens a run's agent had.
	RunTokens interface {
		RunTokenIDs(ctx context.Context, tenantID, runID string) ([]string, error)
	}
	// TaskRuns lists the runs of tasks with what they cost.
	TaskRuns interface {
		CostRuns(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID]runnermodel.CostRuns, error)
	}
)

// Workers finds the models that did a task's work.
type Workers struct {
	Intervals Intervals
	Usage     Usage
	HandOvers HandOvers
	Activity  Activity
	Tokens    RunTokens
	Runs      TaskRuns
}

var _ AuthorsOf = (*Workers)(nil)

// Authors names the models of everybody who worked on the task. One session or
// run whose model cannot be told makes the whole answer ErrAuthorUnknown: its
// model might be the one we would pick. So does a commit made while none of them
// worked: a push after the release, before anybody reported it.
func (w *Workers) Authors(ctx context.Context, r *Record) (Authors, error) {
	var a Authors
	if r.CommittedAt.IsZero() && !r.OfReport {
		return a, ErrAuthorUnknown
	}
	// A session that still holds the task worked on it up to asked.
	taskID, asked := r.TaskID, r.CreatedAt
	ivs, err := w.Intervals.IntervalsForTasks(ctx, []bson.ObjectID{taskID})
	if err != nil {
		return a, fmt.Errorf("load who held the task: %w", err)
	}
	all, err := w.Runs.CostRuns(ctx, []bson.ObjectID{taskID})
	if err != nil {
		return a, fmt.Errorf("load the models of the runs: %w", err)
	}
	// A run that reviews the epic did none of its work.
	runs := slices.DeleteFunc(slices.Clone(all[taskID].Runs), (*runnermodel.Run).ReviewsEpic)
	handed, err := w.HandOvers.HandedOver(ctx, taskID)
	if err != nil {
		return a, fmt.Errorf("load when the task was handed over: %w", err)
	}
	stored := ivs
	ivs, between, claims, err := w.withClaims(ctx, &a, ivs, handed.Claims, runs)
	if err != nil {
		return a, fmt.Errorf("add the claims of the task: %w", err)
	}
	ivs, told, err := w.withReporters(ctx, &a, ivs, handed.By, runs, func(rep Reporter) string {
		for i := range handed.Claims {
			if c := &handed.Claims[i]; c.ActorID == rep.ID && !rep.At.Before(c.From) && !rep.At.After(c.To) {
				return sessionThatHeld(stored, c)
			}
		}
		return ""
	})
	if err != nil {
		return a, fmt.Errorf("find who handed the task over: %w", err)
	}
	if !told || all[taskID].Capped {
		return a, ErrAuthorUnknown
	}
	if handed.At.After(asked) {
		asked = handed.At
	}
	committed := r.CommittedAt
	if r.OfReport { // the work is what was done by the time of the hand-over
		committed = handed.At
	}
	made, err := w.addSessions(ctx, &a, ivs, between, claims, asked, committed)
	if err != nil {
		return a, err
	}
	if !made && !madeByRun(committed, runs) {
		return a, ErrAuthorUnknown
	}
	for _, r := range runs {
		if !a.addRun(r) {
			return a, ErrAuthorUnknown
		}
	}
	if len(a.Main) == 0 {
		return a, ErrAuthorUnknown
	}
	return a, nil
}

// addSessions adds the models of the sessions that held the task, and of those between. made: one
// of ivs worked when the commit was made. The first claims of ivs held it, the others only
// handed it over: for these a time without usage says nothing about the commit.
func (w *Workers) addSessions(ctx context.Context, a *Authors, ivs, between []eventmodel.Interval, claims int, asked, committed time.Time) (made bool, err error) {
	var ids []string
	for _, iv := range slices.Concat(ivs, between) {
		if !slices.Contains(ids, iv.SessionID) {
			ids = append(ids, iv.SessionID)
		}
	}
	used, err := w.Usage.UsageBySessions(ctx, ids, eventmodel.UsageRange{From: time.Unix(0, 0)})
	if err != nil {
		return false, fmt.Errorf("load the models of the sessions: %w", err)
	}
	for n := range ivs {
		iv := &ivs[n]
		u, whole, err := w.addSession(ctx, a, used, iv, workEnd(ivs, n, asked, utc.Now()))
		if err != nil {
			return false, err
		}
		made = made || (!whole && n < claims && heldWhole(committed, iv)) || (u != nil && madeIn(committed, iv, u))
	}
	for i := range between {
		if _, _, err := w.addSession(ctx, a, used, &between[i], *between[i].To); err != nil {
			return false, err
		}
	}
	return made, nil
}

// addSession adds the models of one session's work in iv up to end. u is its usage, nil when it is
// not all there and so shows no answer; whole is false for a Codex session whose models it lacks.
func (w *Workers) addSession(ctx context.Context, a *Authors, used []eventmodel.SessionUsage, iv *eventmodel.Interval, end time.Time) (u *eventmodel.SessionUsage, whole bool, err error) {
	i := slices.IndexFunc(used, func(u eventmodel.SessionUsage) bool { return u.SessionID == iv.SessionID })
	if i < 0 {
		if !isCodex(iv.SessionID) {
			return nil, false, ErrAuthorUnknown
		}
		a.Main = addModel(a.Main, codexModel) // no usage arrived, but its id names the vendor
		return nil, false, nil
	}
	all, err := w.measured(ctx, &used[i], iv, end)
	if err != nil {
		return nil, false, err
	}
	if !all || !a.addWork(&used[i], iv) {
		if !isCodex(iv.SessionID) {
			return nil, false, ErrAuthorUnknown
		}
		a.Main = addModel(a.Main, codexModel)
		if !all {
			return nil, false, nil
		}
		return &used[i], false, nil
	}
	return &used[i], true, nil
}

// addRun adds the models of a run: of the steps in which an agent worked, or of
// the turns of a hosted session. False: it still works, or it worked and did not
// name its model.
func (a *Authors) addRun(r *runnermodel.Run) bool {
	if r.Pipeline == runnermodel.ReviewPipeline {
		return true
	}
	if runnermodel.IsLive(r.State) {
		return false
	}
	if hosted := runnermodel.PipelineOf(r); hosted == runnermodel.SessionPipeline || hosted == runnermodel.CodexPipeline {
		for _, m := range r.Hosted.Models {
			a.Main = addModel(a.Main, m)
		}
		if hosted == runnermodel.CodexPipeline && r.SessionHigh > 0 {
			a.Main = addModel(a.Main, "codex") // an older session does not name its model; no reviewer of ours is one
			return true
		}
		return len(r.Hosted.Models) > 0 || r.SessionHigh == 0
	}
	for i := range r.Steps {
		s := &r.Steps[i]
		if s.Name != "agent" {
			continue
		}
		if len(s.Models) == 0 {
			return false
		}
		for _, m := range s.Models {
			a.Main = addModel(a.Main, m.Model)
		}
	}
	return true
}

func addModel(to []string, m string) []string {
	if m == "" || slices.Contains(to, m) {
		return to
	}
	return append(to, m)
}
