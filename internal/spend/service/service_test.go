package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/spend/model"
	"iamhero.dev/internal/spend/service"
	"iamhero.dev/pkg/tenant"
)

type fakeRuns [][]runnermodel.RunStep

// The runs belong to the first task asked for.
func (f fakeRuns) CostRuns(_ context.Context, ids []bson.ObjectID) (map[bson.ObjectID]runnermodel.CostRuns, error) {
	runs := make([]*runnermodel.Run, 0, len(f))
	for _, steps := range f {
		runs = append(runs, &runnermodel.Run{State: runnermodel.RunCleaned, Steps: steps})
	}
	return map[bson.ObjectID]runnermodel.CostRuns{ids[0]: {Runs: runs}}, nil
}

// cappedRuns reads like a task with more runs than the storage returns.
type cappedRuns [][]runnermodel.RunStep

func (f cappedRuns) CostRuns(ctx context.Context, ids []bson.ObjectID) (map[bson.ObjectID]runnermodel.CostRuns, error) {
	all, err := fakeRuns(f).CostRuns(ctx, ids)
	first := all[ids[0]]
	first.Capped = true
	all[ids[0]] = first
	return all, err
}

type fakeUsage struct {
	u   eventmodel.TaskUsage
	err error
}

func (f fakeUsage) CoverageForTasks(_ context.Context, ids []bson.ObjectID) (map[bson.ObjectID]eventmodel.TaskUsage, error) {
	return map[bson.ObjectID]eventmodel.TaskUsage{ids[0]: f.u}, f.err
}

// taskHours are the stored rows of one task's sessions.
type taskHours struct {
	rows map[string]model.SessionSpend
	mark model.Mark
	err  error
}

func (h taskHours) Mark(context.Context, string) (model.Mark, error) { return h.mark, nil }

func (h taskHours) TaskSessions(context.Context, bson.ObjectID) (map[string]model.SessionSpend, error) {
	return h.rows, h.err
}

func usd(v float64) *float64 { return &v }

func TestForTask_SumsRunsAndSessions(t *testing.T) {
	runs := fakeRuns{
		{{Name: "agent", Status: runnermodel.StepOK, CostUSD: usd(2)}, {Name: "review", Status: runnermodel.StepOK, CostUSD: usd(0.5)}},
		{{Name: "agent", Status: runnermodel.StepFailed}}, // killed before it reported a price
	}
	svc, err := service.New(runs, fakeUsage{u: eventmodel.TaskUsage{Sessions: 2, Uploads: map[string]time.Time{"s1": {}}}},
		taskHours{rows: map[string]model.SessionSpend{"s1": {Models: []eventmodel.ModelTokens{{Model: "opus", USD: 7.25, Priced: true, Answers: 1}}}}})
	require.NoError(t, err)

	s, err := svc.ForTask(context.Background(), bson.NewObjectID())
	require.NoError(t, err)
	assert.Equal(t, 2, s.RunCount)
	assert.InDelta(t, 2.5, s.Runs.USD, 1e-9)
	assert.Equal(t, 1, s.Runs.Unknown)
	assert.InDelta(t, 9.75, s.TotalUSD(), 1e-9)
	assert.True(t, s.Partial(), "an unpriced run step makes the total a lower bound")
	assert.False(t, s.Empty())
}

func TestForTask_NothingRan(t *testing.T) {
	svc, err := service.New(fakeRuns{}, fakeUsage{}, taskHours{})
	require.NoError(t, err)
	s, err := svc.ForTask(context.Background(), bson.NewObjectID())
	require.NoError(t, err)
	assert.True(t, s.Empty())
	assert.False(t, s.Partial())
}

func TestForTask_SessionErrorIsReturned(t *testing.T) {
	svc, err := service.New(fakeRuns{}, fakeUsage{err: errors.New("db down")}, taskHours{})
	require.NoError(t, err)
	_, err = svc.ForTask(context.Background(), bson.NewObjectID())
	require.Error(t, err)
}

func TestNew_RequiresAllReaders(t *testing.T) {
	_, err := service.New(nil, fakeUsage{}, taskHours{})
	require.Error(t, err)
	_, err = service.New(fakeRuns{}, fakeUsage{}, nil)
	require.Error(t, err)
}

// A capped run read makes the whole spend partial, so the page shows "≥"
// and get_task says partial instead of a total that looks complete.
func TestForTask_CappedRunsArePartial(t *testing.T) {
	cost := 2.0
	svc, err := service.New(cappedRuns{{{Name: "agent", Status: runnermodel.StepOK, CostUSD: &cost}}}, fakeUsage{}, taskHours{})
	require.NoError(t, err)
	sp, err := svc.ForTask(context.Background(), bson.NewObjectID())
	require.NoError(t, err)
	assert.True(t, sp.RunsCapped)
	assert.True(t, sp.Partial())
	assert.InDelta(t, 2.0, sp.TotalUSD(), 1e-9)
}

// Token use is summed per model across the runs; a finished agent step that
// reported none is counted apart, never as zero tokens.
func TestForTask_RunTokensPerModel(t *testing.T) {
	m := func(out int64) []runnermodel.StepModel {
		return []runnermodel.StepModel{{Model: "claude-opus-5-5", In: 1, Out: out}}
	}
	runs := fakeRuns{
		{{Name: "agent", Try: 1, Status: runnermodel.StepOK, Models: m(100)}, {Name: "verify", Try: 1, Status: runnermodel.StepOK}},
		{{Name: "agent", Try: 1, Status: runnermodel.StepOK, Models: m(50)}, {Name: "review", Try: 1, Status: runnermodel.StepOK}},
	}
	svc, err := service.New(runs, fakeUsage{}, taskHours{})
	require.NoError(t, err)
	sp, err := svc.ForTask(context.Background(), bson.NewObjectID())
	require.NoError(t, err)
	require.Len(t, sp.Runs.Models, 1)
	assert.EqualValues(t, 150, sp.Runs.Models[0].Out)
	assert.EqualValues(t, 2, sp.Runs.Models[0].In)
	assert.Equal(t, 1, sp.Runs.TokensUnknown, "the review step reported no tokens")
}

// A session the waiter has not summed yet is counted apart and makes the total
// a lower bound; it is never a silent zero. One it found nothing in is a zero.
func TestForTask_SessionsNotSummedYet(t *testing.T) {
	read := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	later := read.Add(time.Second)
	opus := []eventmodel.ModelTokens{{Model: "opus", Answers: 2, USD: 1, Priced: true}}
	failed := model.Mark{At: read, Failed: []model.FailedSource{{Tenant: "acme", Name: "session:s1"}}}
	for name, c := range map[string]struct {
		at       time.Time
		mark     model.Mark
		rows     map[string]model.SessionSpend
		idle     bool
		unsummed int
		usd      float64
	}{
		"never read":             {at: later, mark: model.Mark{At: read}, unsummed: 1},
		"read, nothing found":    {at: read, mark: model.Mark{At: read}},
		"claimed, no answer yet": {at: later, mark: model.Mark{At: read}, idle: true},
		"summed, went on":        {at: later, mark: model.Mark{At: read}, rows: map[string]model.SessionSpend{"s1": {Models: opus}}, usd: 1},
		"row without models":     {at: read, mark: model.Mark{At: read}, rows: map[string]model.SessionSpend{"s1": {Models: opus, Incomplete: true}}, unsummed: 1, usd: 1},
		"could not be summed":    {at: read, mark: failed, rows: map[string]model.SessionSpend{"s1": {Models: opus}}, unsummed: 1, usd: 1},
		"another session's rows": {at: read, mark: model.Mark{At: read}, rows: map[string]model.SessionSpend{"gone": {Models: opus}}},
	} {
		t.Run(name, func(t *testing.T) {
			seen := fakeUsage{u: eventmodel.TaskUsage{Sessions: 1, Uploads: map[string]time.Time{"s1": c.at}, Idle: map[string]bool{"s1": c.idle}}}
			svc, err := service.New(fakeRuns{}, seen, taskHours{rows: c.rows, mark: c.mark})
			require.NoError(t, err)
			sp, err := svc.ForTask(tenant.Set(context.Background(), "acme"), bson.NewObjectID())
			require.NoError(t, err)
			assert.Equal(t, c.unsummed, sp.Sessions.Unsummed)
			assert.Equal(t, c.unsummed > 0, sp.Partial())
			assert.InDelta(t, c.usd, sp.TotalUSD(), 1e-9)
		})
	}
}
