//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/runner/turnlimit"
	"iamhero.dev/internal/runner/turnlimit/mocks"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/utc"
)

// turn is a session of an orchestrator whose computer is healthy, in the middle of a turn.
// Times are counted from when the agent took its message; the clock is set by hand.
type turn struct {
	t      *testing.T
	ctx    context.Context
	runs   *storage.RunStorage
	events *storage.SessionStore
	id     bson.ObjectID
	start  time.Time
	revoke int
	told   int
}

func newTurn(t *testing.T) *turn {
	t.Helper()
	ses := dockermongo.SharedSession(t, "test_silence")
	w := &turn{t: t, ctx: proto.WithLeaseEpoch(context.Background(), 1), runs: storage.NewRunStorage(ses), events: storage.NewSessionStore(ses), id: bson.NewObjectID(), start: utc.Now().Truncate(time.Millisecond)}
	machine := bson.NewObjectID()
	require.NoError(t, w.runs.Create(w.ctx, &model.Run{
		ID: w.id, TenantID: "t", TaskID: bson.NewObjectID(), State: model.RunRunning, RunnerID: &machine, LeaseEpoch: 1, KeeperSession: true, Confirmed: true,
		Mode: model.ModeAuto, LastBeatAt: &w.start, CreatedAt: w.start.Add(-time.Hour), UpdatedAt: w.start, TokenState: model.TokenIssued,
		Orchestration: model.Orchestration{Slot: "orchestrator-" + w.id.Hex(), LeasedAt: &w.start, Orchestrator: &model.OrchestratorJob{
			ProjectID: bson.NewObjectID(), ProjectKey: "DEMO", Tick: &model.Tick{ID: bson.NewObjectID(), At: w.start, TakenAt: &w.start, Watched: true},
		}},
	}))
	return w
}

func (w *turn) get() *model.Run {
	w.t.Helper()
	r, err := w.runs.Get(w.ctx, "t", w.id)
	require.NoError(w.t, err)
	return r
}

func (w *turn) set(set bson.D) {
	w.t.Helper()
	require.NoError(w.t, w.runs.Set(w.ctx, "t", w.id, set))
}

// limit is the check with its clock at that time of the turn.
func (w *turn) limit(at time.Duration) *turnlimit.Limit {
	tokens := mocks.NewTokens(w.t)
	tokens.EXPECT().RevokeRun(mock.Anything, "t", w.id.Hex(), mock.Anything).RunAndReturn(func(context.Context, string, string, time.Time) error {
		w.revoke++
		return nil
	}).Maybe()
	return &turnlimit.Limit{Runs: w.runs, Tokens: tokens, Announce: func(context.Context, *model.Run) { w.told++ }, Now: func() time.Time { return w.start.Add(at) }}
}

func (w *turn) check(at time.Duration) turnlimit.Did { return w.checkSeen(w.get(), at) }

// checkSeen is a check that read the run some time ago.
func (w *turn) checkSeen(seen *model.Run, at time.Duration) turnlimit.Did {
	w.t.Helper()
	did, err := w.limit(at).Check(w.ctx, seen)
	require.NoError(w.t, err)
	return did
}

func (w *turn) beat(at time.Duration) error {
	r := w.get()
	_, err := w.runs.ReportByRunner(w.ctx, r, *r.RunnerID, bson.D{{Key: "state", Value: r.State}, {Key: "lastBeatAt", Value: w.start.Add(at)}})
	return err
}

func (w *turn) publish(seq int64, kind string) error {
	_, err := w.events.Publish(w.ctx, w.get(), []model.SessionEvent{{Key: "h:" + bson.NewObjectID().Hex(), Seq: seq, Kind: kind, Payload: "{}"}}, model.SessionRange{First: seq, Last: seq})
	return err
}
