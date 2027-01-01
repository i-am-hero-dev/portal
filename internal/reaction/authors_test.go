package reaction

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/tenant"
)

type past struct {
	held []eventmodel.Interval
	used []eventmodel.SessionUsage
	runs []*runnermodel.Run
	// handed tells the hand-overs, reporter the session behind them, token the
	// one every run had.
	handed   HandOver
	reporter string
	token    string
	// work is when the sessions had a prompt or a tool call.
	work map[string][]time.Time
}

func (p *past) IntervalsForTasks(context.Context, []bson.ObjectID) ([]eventmodel.Interval, error) {
	return p.held, nil
}

func (p *past) UsageBySessions(context.Context, []string, eventmodel.UsageRange) ([]eventmodel.SessionUsage, error) {
	return p.used, nil
}

func (p *past) HandedOver(context.Context, bson.ObjectID) (HandOver, error) { return p.handed, nil }

func (p *past) RunTokenIDs(context.Context, string, string) ([]string, error) {
	return []string{p.token}, nil
}

func (p *past) CostRuns(_ context.Context, ids []bson.ObjectID) (map[bson.ObjectID]runnermodel.CostRuns, error) {
	return map[bson.ObjectID]runnermodel.CostRuns{ids[0]: {Runs: p.runs}}, nil
}

func answer(at time.Time, m string, helper bool) eventmodel.UsageEntry {
	return eventmodel.UsageEntry{At: at, Model: m, Sidechain: helper}
}

func session(id string, us ...eventmodel.UsageEntry) eventmodel.SessionUsage {
	out := eventmodel.SessionUsage{SessionID: id, Known: len(us) > 0, Usage: us}
	for _, u := range us { // the turn ended, and was uploaded, a second after its last answer
		out.LastAt, out.Through, out.UpdatedAt = u.At, &u.At, u.At.Add(time.Second)
	}
	return out
}

func TestAuthors(t *testing.T) {
	end := noon.Add(time.Hour)
	held := func(id string) eventmodel.Interval { return eventmodel.Interval{SessionID: id, From: noon, To: &end} }
	mid, before, after := noon.Add(time.Minute), noon.Add(-3*time.Hour), end.Add(time.Minute)
	open := func(id string, from time.Time) eventmodel.Interval {
		return eventmodel.Interval{SessionID: id, From: from}
	}
	const opus, sonnet = "claude-opus-5-6", "claude-sonnet-5-6"
	// one session held the task and worked at these times.
	one := func(iv eventmodel.Interval, work []time.Time, us ...eventmodel.UsageEntry) past {
		return past{
			held: []eventmodel.Interval{iv}, used: []eventmodel.SessionUsage{session(iv.SessionID, us...)}, handed: HandOver{At: end},
			work: map[string][]time.Time{iv.SessionID: work},
		}
	}
	at := func(ts ...time.Time) []time.Time { return ts }
	later := end.Add(10 * time.Minute)
	fixed := func(reporter string, runs ...*runnermodel.Run) past { // released at end, handed over again at later
		return past{
			held: []eventmodel.Interval{held("s1")}, handed: HandOver{At: later.Add(time.Hour), By: []Reporter{{ID: "tok#x", At: later}}}, reporter: reporter, runs: runs,
			used: []eventmodel.SessionUsage{session("s1", answer(mid, sonnet, false), answer(after, opus, false), answer(later, opus, false))},
		}
	}
	agentStep := func(models ...runnermodel.StepModel) *runnermodel.Run {
		return &runnermodel.Run{Mode: runnermodel.ModeAuto, Steps: []runnermodel.RunStep{
			{Name: "agent", Status: runnermodel.StepOK, Models: models},
			{Name: "review", Status: runnermodel.StepOK, Models: []runnermodel.StepModel{{Model: "claude-fable-5-2"}}},
		}}
	}
	machine := bson.NewObjectID()
	ofRun := func(p past) past {
		run := agentStep(runnermodel.StepModel{Model: opus})
		run.RunnerID, p.runs = &machine, []*runnermodel.Run{run}
		return p
	}
	cut := func(from time.Time) past {
		p := one(held("s1"), at(mid), answer(mid, sonnet, false))
		p.used[0].From = &from
		return p
	}
	noExtent := one(held("s1"), at(mid), answer(mid, sonnet, false))
	noExtent.used[0].Through = nil
	live, hung := agentStep(runnermodel.StepModel{Model: opus}), agentStep()
	live.State, hung.Steps[0].Status = runnermodel.RunRunning, runnermodel.StepRunning
	failed := agentStep()
	failed.Steps[0].Status = runnermodel.StepFailed
	for name, tc := range map[string]struct {
		p    past
		want Authors // zero = not known
	}{
		"nobody": {},
		"a session and its helper": {
			past{held: []eventmodel.Interval{held("s1")}, used: []eventmodel.SessionUsage{session("s1", answer(mid, opus, false), answer(mid, sonnet, true), answer(after, opus, false))}},
			Authors{Main: []string{"claude-opus-5-6"}, Helpers: []string{"claude-sonnet-5-6"}},
		},
		"another model outside the task does not count": {
			past{held: []eventmodel.Interval{held("s1")}, used: []eventmodel.SessionUsage{session("s1", answer(before, sonnet, false), answer(mid, opus, false), answer(after, sonnet, false))}},
			Authors{Main: []string{"claude-opus-5-6"}},
		},
		"the turn is not over yet": {p: one(held("s1"), at(mid), answer(before, sonnet, false))},
		"the turn after a change of model is not over yet": {
			p: one(held("s1"), at(mid, end), answer(before, sonnet, false), answer(mid, sonnet, false)),
		},
		"the change of model has arrived": {
			one(held("s1"), at(mid, end), answer(before, sonnet, false), answer(mid, opus, false), answer(after, opus, false)), Authors{Main: []string{opus}},
		},
		"claimed and released by one answer": {
			one(held("s1"), at(end), answer(before, sonnet, false), answer(noon.Add(-time.Minute), opus, false), answer(after, sonnet, false)), Authors{Main: []string{opus}},
		},
		"stopped long before the terminal was closed": {
			one(held("s1"), at(noon, mid), answer(mid, opus, false)), Authors{Main: []string{opus}},
		},
		"idle, moved to review by a person": {
			one(open("s1", noon), at(noon, mid), answer(mid, opus, false)), Authors{Main: []string{opus}},
		},
		"handed over, the turn goes on": {p: one(open("s1", noon), at(mid, end.Add(-time.Minute)), answer(mid, opus, false))},
		"goes on after the hand-over, on another model": {
			one(open("s1", noon), at(mid, later), answer(mid, opus, false), answer(after, sonnet, false)), Authors{Main: []string{opus, sonnet}},
		},
		"taken again after the hand-over, the turn goes on": {
			p: past{
				held: []eventmodel.Interval{held("s1"), open("s1", later)}, handed: HandOver{At: end},
				used: []eventmodel.SessionUsage{session("s1", answer(mid, sonnet, false), answer(after, sonnet, false))},
			},
		},
		"killed, another session went on": {
			past{
				held: []eventmodel.Interval{open("s1", before), held("s2")}, handed: HandOver{At: end},
				used: []eventmodel.SessionUsage{session("s1", answer(before.Add(time.Minute), sonnet, false)), session("s2", answer(mid, opus, false), answer(after, opus, false))},
				work: map[string][]time.Time{"s1": {before}, "s2": {mid}},
			},
			Authors{Main: []string{sonnet, opus}},
		},
		"fixed without a new claim, by the same session":  {fixed("s1"), Authors{Main: []string{sonnet, opus}}},
		"fixed without a new claim, nobody knows by whom": {p: fixed("")},
		"fixed by nobody known, a run worked too":         {p: fixed("", agentStep(runnermodel.StepModel{Model: opus}))},
		"handed over by the runner of a run":              {ofRun(past{handed: HandOver{By: []Reporter{{ID: machine.Hex(), At: end}}}}), Authors{Main: []string{opus}}},
		"handed over by the agent in a run": {
			ofRun(past{token: "runtok", handed: HandOver{By: []Reporter{{ID: "runtok#x", At: end}}}}), Authors{Main: []string{opus}},
		},
		"handed over without ever holding it": {
			past{
				handed: HandOver{At: end, By: []Reporter{{ID: "tok#x", At: end}}}, reporter: "s1",
				used: []eventmodel.SessionUsage{session("s1", answer(before, sonnet, false), answer(noon, opus, false), answer(end, opus, false))},
			},
			Authors{Main: []string{sonnet, opus}},
		},
		"the start of the usage is cut":         {p: cut(noon.Add(time.Minute))},
		"cut before the session took the task":  {cut(before), Authors{Main: []string{sonnet}}},
		"usage from before its extent was kept": {p: noExtent},
		"an answer that names no model":         {p: one(held("s1"), at(mid), answer(mid, opus, false), answer(mid, "", false))},
		"a run that goes on":                    {p: past{runs: []*runnermodel.Run{live}}},
		"a run whose agent step never ended":    {p: past{runs: []*runnermodel.Run{hung}}},
		"a failed run that names no model":      {p: past{runs: []*runnermodel.Run{failed}}},
		"one of two sessions is unknown": {
			p: past{held: []eventmodel.Interval{held("s1"), held("s2")}, used: []eventmodel.SessionUsage{session("s1", answer(mid, opus, false), answer(after, opus, false)), session("s2")}},
		},
		"a session without a transcript": {p: past{held: []eventmodel.Interval{held("s1")}}},
		"a run, its own reviewer aside": {
			past{runs: []*runnermodel.Run{agentStep(runnermodel.StepModel{Model: "claude-opus-5-6"})}}, Authors{Main: []string{"claude-opus-5-6"}},
		},
		"a run that names no model": {p: past{runs: []*runnermodel.Run{agentStep()}}},
		"a hosted session": {
			past{runs: []*runnermodel.Run{{Mode: runnermodel.ModeAuto, Pipeline: runnermodel.SessionPipeline, SessionHigh: 9, Hosted: runnermodel.HostedState{Models: []string{"claude-opus-5-6"}}}}},
			Authors{Main: []string{"claude-opus-5-6"}},
		},
		"a hosted Codex session names no model": {
			past{runs: []*runnermodel.Run{{Mode: runnermodel.ModeAuto, Pipeline: runnermodel.CodexPipeline, SessionHigh: 9}}},
			Authors{Main: []string{"codex"}},
		},
		"a run that reviews the epic is no author": {
			past{runs: []*runnermodel.Run{agentStep(runnermodel.StepModel{Model: "claude-opus-5-6"}), {Mode: runnermodel.ModeAuto, Pipeline: runnermodel.CodexPipeline, State: runnermodel.RunRunning, SessionHigh: 9, ReviewTasks: []string{"DEMO-2"}}}},
			Authors{Main: []string{"claude-opus-5-6"}},
		},
		"a hosted session from before models were kept": {
			p: past{runs: []*runnermodel.Run{{Mode: runnermodel.ModeAuto, Pipeline: runnermodel.SessionPipeline, SessionHigh: 9}}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := &tc.p
			for _, run := range p.runs { // it worked from noon to the end
				run.ID, run.UpdatedAt = bson.NewObjectIDFromTimestamp(noon), end
			}
			got, err := (&Workers{Intervals: p, Usage: p, HandOvers: p, Activity: p.activity(t), Tokens: p, Runs: p}).Authors(tenant.Set(t.Context(), "alice"), &Record{TaskID: bson.NewObjectID(), CommittedAt: mid, CreatedAt: end})
			if len(tc.want.Main) == 0 {
				require.ErrorIs(t, err, ErrAuthorUnknown)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

// A push after the hand-over has its review asked for later: the turn that made
// it has to be measured too.
func TestAuthors_APushAfterTheHandOverIsWorkToo(t *testing.T) {
	pushed := noon.Add(2 * time.Hour)
	p := &past{
		held: []eventmodel.Interval{{SessionID: "s1", From: noon}}, handed: HandOver{At: noon.Add(time.Hour)},
		used: []eventmodel.SessionUsage{session("s1", answer(noon.Add(time.Hour), "claude-sonnet-5-6", false))},
		work: map[string][]time.Time{"s1": {pushed.Add(-time.Minute)}},
	}
	w := &Workers{Intervals: p, Usage: p, HandOvers: p, Activity: p.activity(t), Tokens: p, Runs: p}
	_, err := w.Authors(tenant.Set(t.Context(), "alice"), &Record{TaskID: bson.NewObjectID(), CommittedAt: pushed, CreatedAt: pushed})
	require.ErrorIs(t, err, ErrAuthorUnknown)
	p.used = []eventmodel.SessionUsage{session("s1", answer(noon.Add(time.Hour), "claude-sonnet-5-6", false), answer(pushed, "claude-opus-5-6", false))}
	got, err := w.Authors(tenant.Set(t.Context(), "alice"), &Record{TaskID: bson.NewObjectID(), CommittedAt: pushed, CreatedAt: pushed})
	require.NoError(t, err)
	assert.Equal(t, []string{"claude-sonnet-5-6", "claude-opus-5-6"}, got.Main)
}

func TestAuthors_ACommitNobodyReportedYet(t *testing.T) {
	released := noon.Add(time.Hour)
	p := &past{
		held: []eventmodel.Interval{{SessionID: "s1", From: noon, To: &released}}, handed: HandOver{At: released}, reporter: "s1",
		used: []eventmodel.SessionUsage{session("s1", answer(noon, "claude-sonnet-5-6", false), answer(noon.Add(2*time.Hour), "claude-opus-5-6", false))},
	}
	w := &Workers{Intervals: p, Usage: p, HandOvers: p, Activity: p.activity(t), Tokens: p, Runs: p}
	r := &Record{TaskID: bson.NewObjectID(), CommittedAt: noon.Add(2 * time.Hour), CreatedAt: noon.Add(2 * time.Hour)}
	ctx := tenant.Set(t.Context(), "alice")
	_, err := w.Authors(ctx, r)
	require.ErrorIs(t, err, ErrAuthorUnknown, "pushed after the release")
	reported := noon.Add(3 * time.Hour)
	p.handed = HandOver{At: reported, By: []Reporter{{ID: "tok#x", At: reported}}}
	got, err := w.Authors(ctx, r)
	require.NoError(t, err, "its report says who made it")
	assert.Equal(t, []string{"claude-sonnet-5-6", "claude-opus-5-6"}, got.Main)
}

// A claim that nobody ended does not make its session the author of what others
// push hours later.
func TestAuthors_AnIdleClaimCoversNoCommit(t *testing.T) {
	p := &past{
		held: []eventmodel.Interval{{SessionID: "s1", From: noon}}, handed: HandOver{At: noon.Add(time.Hour)},
		used: []eventmodel.SessionUsage{session("s1", answer(noon.Add(time.Hour), "claude-sonnet-5-6", false))},
	}
	w := &Workers{Intervals: p, Usage: p, HandOvers: p, Activity: p.activity(t), Tokens: p, Runs: p}
	ctx := tenant.Set(t.Context(), "alice")
	for at, known := range map[time.Duration]bool{time.Hour + 5*time.Minute: true, 3 * time.Hour: false} {
		_, err := w.Authors(ctx, &Record{TaskID: bson.NewObjectID(), CommittedAt: noon.Add(at), CreatedAt: noon.Add(at)})
		if known {
			require.NoError(t, err)
		} else {
			require.ErrorIs(t, err, ErrAuthorUnknown)
		}
	}
}
