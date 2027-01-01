package reaction_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/reaction/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

var decided = time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)

func savedVerdict(run bson.ObjectID, at time.Time) reaction.Record {
	return reaction.Record{Verdict: &taskmodel.Review{Verdict: taskmodel.ReviewOK, DecidedAt: at}, Attempts: []reaction.Attempt{{RunID: run}}}
}

func saved(t *testing.T, records ...reaction.Record) reaction.ByTask {
	m := mocks.NewByTask(t)
	m.EXPECT().ByTask(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, bson.ObjectID) ([]reaction.Record, error) { return records, nil })
	return m
}

func roundIs(t *testing.T, want int, records reaction.ByTask, comments ...*taskmodel.Comment) {
	t.Helper()
	got, err := reaction.RoundOf(t.Context(), records, bson.NewObjectID(), comments)
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func okComment(id bson.ObjectID, at time.Time) *taskmodel.Comment {
	return &taskmodel.Comment{ID: id, CreatedAt: at, Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK}}
}

// Each saved verdict counts, and one whose comment is there counts once.
func TestRoundOf_SavedVerdictsCount(t *testing.T) {
	one, two := bson.NewObjectID(), bson.NewObjectID()
	records := saved(t, savedVerdict(one, decided), savedVerdict(two, decided))
	roundIs(t, 3, records)
	roundIs(t, 3, records, okComment(one, decided))
}

// A record from before the decision time was published under another id than its run.
func TestRoundOf_AnOldRecordCountsByItsComment(t *testing.T) {
	records := saved(t, savedVerdict(bson.NewObjectID(), time.Time{}))
	roundIs(t, 2, records, okComment(bson.NewObjectID(), decided))
}

func TestWithSaved_ADeletedCommentStaysGone(t *testing.T) {
	run := bson.NewObjectID()
	r := savedVerdict(run, decided)
	r.SaidRun = run
	roundIs(t, 1, saved(t, r))
}

// Publication comes late: the verdict stands where it was decided, saved or published.
func TestWithSaved_OrderedByDecision(t *testing.T) {
	run, later := bson.NewObjectID(), okComment(bson.NewObjectID(), decided.Add(time.Minute))
	published := okComment(run, decided.Add(time.Hour))
	published.Review.DecidedAt = decided
	for name, comments := range map[string][]*taskmodel.Comment{"not published": {later}, "published late": {later, published}} {
		got, err := reaction.WithSaved(t.Context(), saved(t, savedVerdict(run, decided)), bson.NewObjectID(), comments)
		require.NoError(t, err)
		require.Len(t, got, 2, name)
		assert.Equal(t, run, got[0].ID, name)
	}
}
