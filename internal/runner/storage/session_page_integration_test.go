//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	event "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

type eventLog struct {
	t        *testing.T
	db       *mg.Session
	ctx      context.Context // alice under the lease
	run      *model.Run
	runs     *storage.RunStorage
	sessions *storage.SessionStore
}

func newEventLog(t *testing.T) *eventLog {
	t.Helper()
	ctx, db, runs, r := hostedRunOn(t)
	sessions := storage.NewSessionStore(db)
	require.NoError(t, sessions.EnsureIndexes(ctx))
	return &eventLog{t: t, db: db, ctx: tenant.Set(ctx, "alice"), run: r, runs: runs, sessions: sessions}
}

func (l *eventLog) publish(rows ...model.SessionEvent) int64 {
	l.t.Helper()
	ack, err := l.sessions.Publish(l.ctx, l.run, rows, model.SessionRange{First: rows[0].Seq, Last: rows[len(rows)-1].Seq})
	require.NoError(l.t, err)
	return ack.Confirmed
}

func (l *eventLog) page(n int, after *int64) model.SessionPage {
	l.t.Helper()
	run, err := l.runs.Get(l.ctx, "alice", l.run.ID)
	require.NoError(l.t, err)
	p, err := l.sessions.SessionPage(l.ctx, run, n, after)
	require.NoError(l.t, err)
	return p
}

// Every field of an event comes back, to the page and to the approval card.
func TestSessionStore_AnEventComesBackWhole(t *testing.T) {
	l := newEventLog(t)
	row := model.SessionEvent{
		Kind: string(agent.EventApproval), Request: "req-hash", Cost: 0.5, Model: "claude-sonnet-5-6",
		Used: &model.TurnUsage{Models: []model.StepModel{{Model: "claude-sonnet-5-6", In: 1, Out: 2, CacheRead: 3, CacheWrite: 4, USD: 0.5}}, CostPartial: true},
		Key:  "h:1", Seq: 1, Payload: "$payload", Truncated: true, Steer: true, Goal: &agent.GoalApplied{Version: 3},
	}
	l.publish(row)
	require.Equal(t, []model.SessionEvent{row}, l.page(10, nil).Rows)
	var batch struct {
		Epoch   int64     `bson:"leaseEpoch"`
		Expires time.Time `bson:"expiresAt"`
	}
	require.NoError(t, l.db.Collection("runner_session_events").FindOne(l.ctx, bson.M{"runID": l.run.ID}).Decode(&batch))
	require.EqualValues(t, 1, batch.Epoch)
	require.WithinDuration(t, utc.Now().Add(event.RawRetention), batch.Expires, time.Minute)
	// The same request id used twice gives both events.
	second := row
	second.Seq, second.Key = 2, "h:2"
	l.publish(second)
	for seq := int64(3); seq <= 20; seq++ {
		l.publish(model.SessionEvent{Kind: string(agent.EventText), Key: bson.NewObjectID().Hex(), Seq: seq})
	}
	found, err := l.sessions.ApprovalEvents(l.ctx, l.run, []string{"req-hash", "unknown"})
	require.NoError(t, err)
	require.Equal(t, map[string][]model.SessionEvent{"req-hash": {row, second}}, found, "however far behind the page")
	other := *l.run
	other.TenantID = "bob"
	found, err = l.sessions.ApprovalEvents(l.ctx, &other, []string{"req-hash"})
	require.NoError(t, err)
	require.Empty(t, found)
}

func texts(from, to int64) (rows []model.SessionEvent) {
	for i := from; i <= to; i++ {
		rows = append(rows, model.SessionEvent{Kind: string(agent.EventText), Key: "k:" + bson.NewObjectID().Hex(), Seq: i})
	}
	return rows
}

func seqs(rows []model.SessionEvent) (out []int64) {
	for i := range rows {
		out = append(out, rows[i].Seq)
	}
	return out
}

func TestSessionStore_PageCursorAndGaps(t *testing.T) {
	l := newEventLog(t)
	l.publish(texts(1, 1)...)
	l.publish(texts(2, 20)...)
	first := l.page(5, nil)
	require.Equal(t, []int64{16, 17, 18, 19, 20}, seqs(first.Rows))
	require.EqualValues(t, 20, first.Cursor)
	require.False(t, first.More)

	after := int64(1)
	next := l.page(5, &after)
	require.EqualValues(t, 6, next.Cursor, "as many as a window from where the page is")
	require.True(t, next.More)

	l.publish(texts(21, 21)...)
	l.publish(texts(23, 23)...)
	hole := l.page(5, nil)
	require.Equal(t, map[int64][]model.MissingEvents{23: {{First: 22, Last: 22}}}, hole.Missing)
	l.publish(texts(22, 22)...)
	require.Empty(t, l.page(5, nil).Missing)

	bobs, err := l.sessions.SessionPage(tenant.Set(l.ctx, "bob"), l.run, 5, nil)
	require.NoError(t, err)
	require.Empty(t, bobs.Rows, "another tenant")
}

func TestSessionStore_ReplaysAndExpiry(t *testing.T) {
	l := newEventLog(t)
	paid := model.SessionEvent{Kind: string(agent.EventTurnEnd), Cost: 0.5, Key: "k:turn", Seq: 1, Payload: "{}"}
	require.EqualValues(t, 1, l.publish(paid))
	// A line replayed at a new offset is not stored again; a batch of nothing
	// but replays still moves the confirmation.
	replay := paid
	replay.Seq = 2
	require.EqualValues(t, 3, l.publish(replay, texts(3, 3)[0]))
	replay.Seq = 4
	require.EqualValues(t, 4, l.publish(replay))
	require.Equal(t, []int64{1, 3}, seqs(l.page(10, nil).Rows))
	require.EqualValues(t, 4, l.page(10, nil).Cursor)
	stored, err := l.runs.Get(l.ctx, "alice", l.run.ID)
	require.NoError(t, err)
	require.InDelta(t, 0.5, stored.Hosted.CostUSD, 1e-9, "the price of a turn is on the run once")

	require.False(t, l.page(10, nil).Expired)
	expire := func(filter bson.M) {
		t.Helper()
		_, err := l.db.Collection("runner_session_events").UpdateMany(l.ctx, filter, bson.M{"$set": bson.M{"expiresAt": utc.Now().Add(-time.Hour)}})
		require.NoError(t, err)
	}
	expire(bson.M{"confirmed": 1}) // the database has not swept it yet
	old := l.page(10, nil)
	require.True(t, old.Expired)
	require.Equal(t, []int64{3}, seqs(old.Rows))
	require.EqualValues(t, 2, old.Start, "where the oldest kept batch began")
	expire(bson.M{})
	gone := l.page(10, nil)
	require.True(t, gone.Expired)
	require.Empty(t, gone.Rows)
	require.EqualValues(t, 4, gone.Cursor, "where the log ended")
}

// An answer longer than one read is still on the page with its beginning and
// the events before it.
func TestSessionStore_AVeryLongAnswerKeepsItsBeginning(t *testing.T) {
	l := newEventLog(t)
	require.NoError(t, l.runs.Set(l.ctx, "alice", l.run.ID, bson.D{{Key: "mode", Value: model.ModeAuto}, {Key: "pipeline", Value: model.CodexPipeline}}))
	l.publish(model.SessionEvent{Kind: string(agent.EventStarted), Key: "h:1", Seq: 1}, model.SessionEvent{Kind: string(agent.EventSent), Key: "h:2", Seq: 2})
	end := int64(2)
	for _, pieces := range []int64{490, 2000, 2000} { // past each bound of the reading
		for stop := end + pieces; end < stop; {
			to := min(end+proto.MaxSessionEvents, stop)
			l.publish(texts(end+1, to)...)
			end = to
		}
		page := l.page(50, nil)
		got := seqs(page.Rows)
		require.Equal(t, []int64{1, 2, 3}, got[:3], "%d events", end)
		require.Equal(t, end, got[len(got)-1], "%d events", end)
		require.Empty(t, page.Missing, "%d events", end)
	}
}
