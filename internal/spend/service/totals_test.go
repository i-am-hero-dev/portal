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

type coverage map[bson.ObjectID]eventmodel.TaskUsage

func (c coverage) CoverageForTasks(context.Context, []bson.ObjectID) (map[bson.ObjectID]eventmodel.TaskUsage, error) {
	return c, nil
}

type hourSums struct {
	sums map[bson.ObjectID]model.HourSpend
	err  error
	mark model.Mark
}

func (h hourSums) Mark(context.Context, string) (model.Mark, error) { return h.mark, nil }

func (h hourSums) SessionSums(context.Context, []bson.ObjectID) (map[bson.ObjectID]model.HourSpend, error) {
	return h.sums, h.err
}

// A total is the runs plus the stored hours of the sessions. What has no
// price makes it partial, and a task nothing ran on is not in the result.
func TestTotals(t *testing.T) {
	ids := make([]bson.ObjectID, 6)
	for i := range ids {
		ids[i] = bson.NewObjectID()
	}
	both, unpriced, silent, idle, fresh, none := ids[0], ids[1], ids[2], ids[3], ids[4], ids[5]
	read := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	runs := fakeRuns{{{Name: "agent", Status: runnermodel.StepOK, CostUSD: usd(2)}}} // of the first task
	seen := coverage{both: {Sessions: 1}, unpriced: {Sessions: 1}, silent: {Sessions: 2, Unknown: 1},
		idle: {Sessions: 1, Uploads: map[string]time.Time{"s1": read}}, fresh: {Sessions: 1, Uploads: map[string]time.Time{"s2": read.Add(time.Second)}}}
	hours := hourSums{mark: model.Mark{At: read}, sums: map[bson.ObjectID]model.HourSpend{
		both: {USD: 3}, unpriced: {USD: 1, UnpricedTokens: 50}, silent: {USD: 4},
	}}
	got, err := service.NewTotals(runs, seen, hours).Totals(context.Background(), ids)
	require.NoError(t, err)
	assert.Equal(t, map[bson.ObjectID]model.Total{
		both: {USD: 5}, unpriced: {USD: 1, Partial: true}, silent: {USD: 4, Partial: true},
		idle: {}, fresh: {Partial: true},
	}, got, "an upload the roll-up has not read is unknown, one it found nothing in is a zero")
	assert.NotContains(t, got, none)

	_, err = service.NewTotals(runs, seen, hourSums{err: errors.New("db down")}).Totals(context.Background(), ids)
	require.Error(t, err)
}

// A session that could not be summed makes only its own tasks partial, also
// one that has rows of other sessions: not those of another session, nor of
// another tenant with the same session id.
func TestTotals_FailedSessionIsItsTasksOnly(t *testing.T) {
	read := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	hit, zero, first := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	seen := coverage{
		hit:  {Sessions: 2, Uploads: map[string]time.Time{"s1": read, "s2": read}},
		zero: {Sessions: 1, Uploads: map[string]time.Time{"s3": read}},
	}
	partial := func(failed ...model.FailedSource) []bool {
		t.Helper()
		hours := hourSums{mark: model.Mark{At: read, Failed: failed}, sums: map[bson.ObjectID]model.HourSpend{hit: {USD: 3}}}
		got, err := service.NewTotals(fakeRuns{}, seen, hours).Totals(tenant.Set(context.Background(), "alice"), []bson.ObjectID{first, hit, zero})
		require.NoError(t, err)
		return []bool{got[hit].Partial, got[zero].Partial}
	}
	assert.Equal(t, []bool{true, false}, partial(model.FailedSource{Tenant: "alice", Name: "session:s1"}))
	assert.Equal(t, []bool{false, false}, partial(model.FailedSource{Tenant: "bob", Name: "session:s1"}, model.FailedSource{Tenant: "bob", Name: "session:s3"}))
	assert.Equal(t, []bool{false, false}, partial(model.FailedSource{Tenant: "alice", Name: "session:other"}))
}
