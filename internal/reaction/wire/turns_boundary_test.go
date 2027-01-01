package wire

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/reaction"
	reactionmocks "iamhero.dev/internal/reaction/mocks"
	"iamhero.dev/internal/reaction/wire/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// reread is v as the database gives it back: only what is stored.
func reread[T any](t *testing.T, v *T) *T {
	raw, err := bson.Marshal(v)
	assert.NoError(t, err)
	out := new(T)
	assert.NoError(t, bson.Unmarshal(raw, out))
	return out
}

// boundary is one task whose verdicts a hosted run and a check run store, in turn under
// the lock of the hub. The first write is held between its count and its storing.
type boundary struct {
	*checkDesk
	t               *testing.T
	turns           reaction.Turns
	record          *reaction.Record
	saved           []reaction.Record
	held, goOn      chan struct{}
	holdRun, holdIt bool
}

func newBoundary(t *testing.T) *boundary {
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { assert.NoError(t, rdb.Close()) })
	task, _ := bson.ObjectIDFromHex(checkedTask)
	record := &reaction.Record{ID: bson.NewObjectID(), TaskID: task, Repo: "acme/shop", SHA: "f6f6f6f6f6f6f6f6f6f6f6f6f6f6f6f6f6f6f6f6", State: reaction.StateRequested,
		Attempts: []reaction.Attempt{{RunID: bson.NewObjectID(), Model: "claude-sonnet-5-6"}}}
	return &boundary{checkDesk: &checkDesk{}, t: t, turns: NewTurns(rdb, zap.NewNop()), record: record, held: make(chan struct{}), goOn: make(chan struct{})}
}

func (b *boundary) pause() {
	close(b.held)
	<-b.goOn
}

// CreateReview is the write of the check run.
func (b *boundary) CreateReview(ctx context.Context, id string, r *taskmodel.Review) (*taskmodel.Comment, error) {
	if b.holdIt {
		b.holdIt = false
		b.pause()
	}
	c, err := b.checkDesk.CreateReview(ctx, id, r)
	if err == nil {
		b.said[len(b.said)-1] = reread(b.t, c)
	}
	return c, err
}

// hosted stores the verdict of the run by the real rules.
func (b *boundary) hosted(rv *taskmodel.Review) error {
	store := reactionmocks.NewSettler(b.t)
	store.EXPECT().Get(mock.Anything, b.record.ID).Return(b.record, nil)
	store.EXPECT().Settle(mock.Anything, b.record.ID, b.record.Last().RunID, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, _, _ bson.ObjectID, v *taskmodel.Review, _ int, _ bool, _ time.Time) (bool, error) {
			if b.holdRun {
				b.pause()
			}
			done := *b.record
			done.Verdict = v
			b.saved = []reaction.Record{*reread(b.t, &done)}
			return true, nil
		})
	v := &reaction.Verdicts{Store: store, Turns: ForRunners(b.turns), Log: zap.NewNop(), Wake: func(context.Context, bson.ObjectID) error { return nil },
		Round: func(ctx context.Context, r *reaction.Record) (int, error) {
			return reaction.RoundOf(ctx, b.records(), r.TaskID, b.said)
		}}
	return v.Settle(b.t.Context(), b.record.ID, b.record.Last().RunID, rv, 0)
}

func (b *boundary) records() *mocks.ReviewRecords {
	m := mocks.NewReviewRecords(b.t)
	m.EXPECT().ByTask(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, bson.ObjectID) ([]reaction.Record, error) { return b.saved, nil }).Maybe()
	return m
}

func (b *boundary) check(rv *taskmodel.Review) error {
	c := &Checks{Comments: b, Records: b.records(), Marks: b.marks(b.t), Tasks: b, FollowUps: b, Turns: b.turns, Log: zap.NewNop()}
	_, err := c.CreateReview(b.t.Context(), checkedTask, rv)
	return err
}

// meanwhile runs second while first is held before its write: second has to wait.
func (b *boundary) meanwhile(first, second func() error) {
	b.t.Helper()
	one, two := make(chan error, 1), make(chan error, 1)
	go func() { one <- first() }()
	<-b.held
	go func() { two <- second() }()
	select {
	case <-two:
		b.t.Error("the second verdict did not wait for the first")
		two <- nil
	case <-time.After(200 * time.Millisecond):
	}
	close(b.goOn)
	require.NoError(b.t, <-one)
	require.NoError(b.t, <-two)
}

// The hosted verdict has no comment yet: the check run counts it all the same.
func TestTurns_ACheckWaitsForAHostedRun(t *testing.T) {
	b := newBoundary(t)
	b.holdRun = true
	later := shouldBack()

	b.meanwhile(func() error { return b.hosted(&taskmodel.Review{Verdict: taskmodel.ReviewOK, Summary: "fine"}) }, func() error { return b.check(later) })

	assert.Equal(t, taskmodel.ReviewOK, later.Verdict)
	assert.Equal(t, 2, later.Round)
}

func TestTurns_AHostedRunWaitsForACheck(t *testing.T) {
	b := newBoundary(t)
	b.holdIt = true

	b.meanwhile(func() error { return b.check(&taskmodel.Review{Verdict: taskmodel.ReviewOK, Summary: "fine"}) }, func() error { return b.hosted(shouldBack()) })

	require.Len(t, b.saved, 1)
	assert.Equal(t, taskmodel.ReviewOK, b.saved[0].Verdict.Verdict)
	assert.Equal(t, 2, b.saved[0].Verdict.Round)
}

// A back of a hosted run stands beside the ok with shoulds of a check, after a reload.
func TestTurns_ASavedBackStaysOpenForACheck(t *testing.T) {
	b := newBoundary(t)
	require.NoError(t, b.hosted(shouldBack()))
	later := &taskmodel.Review{Verdict: taskmodel.ReviewOK, Summary: "fine", FollowUps: []taskmodel.ReviewPoint{itBreaks}}

	require.NoError(t, b.check(later))

	require.Len(t, b.said, 1)
	assert.True(t, b.said[0].Review.Late, "it does not count while the back stands")
}

// Two verdicts of hosted runs have no comment yet: both paths count them.
func TestTurns_SavedVerdictsMakeTheThirdRound(t *testing.T) {
	b := newBoundary(t)
	for range 2 {
		b.saved = append(b.saved, *reread(t, &reaction.Record{Verdict: &taskmodel.Review{Verdict: taskmodel.ReviewOK, DecidedAt: utc.Now()},
			Attempts: []reaction.Attempt{{RunID: bson.NewObjectID()}}}))
	}
	later, saved := shouldBack(), b.saved

	require.NoError(t, b.check(later))
	b.said, b.saved = nil, saved
	require.NoError(t, b.hosted(shouldBack()))

	assert.Equal(t, 3, later.Round)
	assert.Equal(t, taskmodel.ReviewOK, later.Verdict)
	assert.Equal(t, 3, b.saved[0].Verdict.Round)
	assert.Equal(t, taskmodel.ReviewOK, b.saved[0].Verdict.Verdict)
}
