//go:build integration

package storage_test

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	eventstore "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// silences opens and closes the episodes of a silent session on one task.
type silences struct {
	r      *freedRig
	stalls *eventstore.StallStorage
	task   *taskmodel.Task
	since  time.Time
}

func newSilences(t *testing.T) *silences {
	r := newFreed(t)
	x := &silences{r: r, stalls: eventstore.NewStallStorage(r.ses), since: r.at().Add(-20 * time.Minute)}
	require.NoError(t, x.stalls.EnsureIndexes(r.ctx))
	x.task = r.put("DEMO-2", taskmodel.StatusInProgress, "", func(k *taskmodel.Task) {
		k.Claim = &taskmodel.Claim{ActorID: "bob", ExpiresAt: r.at().Add(48 * time.Hour)}
	})
	return x
}

func (x *silences) found(session string) {
	x.r.t.Helper()
	created, err := x.stalls.OpenStall(x.r.ctx, &eventmodel.Stall{TenantID: x.r.tenant, SessionID: session, TaskID: x.task.ID, TaskKey: x.task.Key, LastEventAt: x.since, DetectedAt: x.r.at()})
	require.NoError(x.r.t, err)
	require.True(x.r.t, created)
}

func (x *silences) closed(why string) {
	x.r.t.Helper()
	open, err := x.stalls.OpenStallsOf(x.r.ctx, x.r.tenant)
	require.NoError(x.r.t, err)
	for i := range open {
		require.NoError(x.r.t, x.stalls.CloseStall(x.r.ctx, open[i].ID, x.r.at(), why))
	}
}

func silent(events []model.Event, session string) bool {
	return slices.ContainsFunc(events, func(e model.Event) bool {
		return e.Kind == model.EventStuck && e.TaskKey == "DEMO-2" && e.SessionID == session
	})
}

// told looks and says whether a run was told of the silence.
func (x *silences) told(session string) bool {
	x.r.skip += freedLater
	return silent(x.r.look(), session)
}

// The episode was closed as gone, another event started a run that finished, and only then
// the watchdog opened the episode again: that run did not see it.
func TestWake_ASilenceOpenedAgainAfterAnotherRun(t *testing.T) {
	x := newSilences(t)
	x.found("s7")
	x.closed(eventmodel.StallMachineGone)
	x.r.review("DEMO-3")
	require.False(t, x.told("s7"))

	x.r.skip += time.Minute
	x.found("s7")
	require.True(t, x.told("s7"))

	x.closed(eventmodel.StallMachineGone)
	x.r.skip += time.Minute
	x.found("s7")
	assert.False(t, x.told("s7"), "a run that finished was told of it")
}

func TestWake_ASilenceOpenedAgainWhoseRunWasLost(t *testing.T) {
	x := newSilences(t)
	x.found("s7")
	x.r.skip += freedLater
	require.True(t, silent(x.r.lost(), "s7"))
	x.closed(eventmodel.StallMachineGone)
	x.r.review("DEMO-3")
	x.r.skip += 20 * time.Minute
	require.False(t, silent(x.r.look(), "s7"))

	x.r.skip += time.Minute
	x.found("s7")
	assert.True(t, x.told("s7"), "the run that was told did not finish")
}

// What a run was told of an older silence, or of another session on the task, is not this one.
func TestWake_AnotherSilenceWasTold(t *testing.T) {
	for name, older := range map[string]string{"an older one of the session": "s7", "another session": "s8"} {
		t.Run(name, func(t *testing.T) {
			x := newSilences(t)
			if older == "s8" { // both silences last while the run is told of one
				x.found("s7")
				x.closed(eventmodel.StallMachineGone)
				x.r.skip += time.Minute
			}
			x.found(older)
			require.True(t, x.told(older))
			x.closed("")
			if older == "s7" {
				x.since = x.r.at()
				x.r.skip += 20 * time.Minute
				x.found("s7")
				x.closed(eventmodel.StallMachineGone)
				x.r.review("DEMO-3")
				x.r.skip += freedLater
				x.r.look()
			}
			x.r.skip += time.Minute
			x.found("s7")
			assert.True(t, x.told("s7"))
		})
	}
}

// A log from before the session was kept with the reason names only the task.
func TestWake_ASilenceToldBeforeTheSessionWasKept(t *testing.T) {
	x := newSilences(t)
	x.found("s7")
	require.True(t, x.told("s7"))
	res, err := x.r.ses.Collection("orchestrator_runs").UpdateMany(x.r.ctx, bson.M{"tenantID": x.r.tenant, "log.woke.kind": "stuck"}, bson.M{"$unset": bson.M{"log.woke.$[].who": ""}})
	require.NoError(t, err)
	require.Equal(t, int64(1), res.ModifiedCount, "the session was there")
	x.closed(eventmodel.StallMachineGone)
	x.r.skip += time.Minute
	x.found("s7")
	assert.False(t, x.told("s7"))
}
