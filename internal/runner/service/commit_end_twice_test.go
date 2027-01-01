package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// silentEnds are the three kinds of hosted sessions, each over without an answer.
func silentEnds(tt *testing.T) map[string]func() (*CommitReviewEnds, *commitDesk, *endDesk) {
	tt.Helper()
	end := func(c *model.CommitReview, t *taskmodel.Task) (*CommitReviewEnds, *commitDesk, *endDesk) {
		t.ID = bson.NewObjectID()
		st, d := newCommitDesk(tt), newEndDesk(tt, t)
		st.run = &model.Run{TenantID: "alice", ID: bson.NewObjectID(), TaskID: t.ID, State: model.RunFailed, CommitReview: c}
		return &CommitReviewEnds{Runs: st.store, Trail: d.trail, Tasks: d.tasks, Reviews: d.reviews, Written: writtenOn(tt), Readings: newEndedReadings(tt, t.ID).mock, Comment: d.comment}, st, d
	}
	id := bson.NewObjectID()
	return map[string]func() (*CommitReviewEnds, *commitDesk, *endDesk){
		"commit": func() (*CommitReviewEnds, *commitDesk, *endDesk) {
			return end(&model.CommitReview{ReviewID: id}, &taskmodel.Task{ReviewHold: &taskmodel.ReviewHold{ID: id, SHA: reviewedSHA}})
		},
		"decision": func() (*CommitReviewEnds, *commitDesk, *endDesk) {
			return end(&model.CommitReview{Decision: id}, &taskmodel.Task{})
		},
		"text": func() (*CommitReviewEnds, *commitDesk, *endDesk) {
			return end(&model.CommitReview{Reading: id}, &taskmodel.Task{Reading: &taskmodel.Reading{ID: id}})
		},
	}
}

// Both calls read the run before either wrote: the second one goes all its way while the
// first is about to comment.
func TestCommitReviewEnds_ToldTwiceAtOnce(t *testing.T) {
	for name, setup := range silentEnds(t) {
		s, st, d := setup()
		id := st.run.ID
		var first time.Time
		d.first = func() {
			require.NoError(t, s.RunEnded(context.Background(), "alice", id), name)
			require.Equal(t, 1, st.marked, name)
			first = st.markedAt
		}
		require.NoError(t, s.RunEnded(t.Context(), "alice", id), name)
		assert.Len(t, d.said, 1, name)
		assert.Equal(t, 1, st.marked, name)
		assert.Equal(t, first, st.markedAt, "%s: the time of the first stays", name)
	}
}

func TestCommitReviewEnds_ToldAgainAfterTheMarkFailed(t *testing.T) {
	for name, setup := range silentEnds(t) {
		s, st, d := setup()
		away := errors.New("the database is away")
		st.fail = away
		require.ErrorIs(t, s.RunEnded(t.Context(), "alice", st.run.ID), away, name)
		assert.Empty(t, d.ended, "%s: the review stays until the mark is there", name)
		require.NoError(t, s.RunEnded(t.Context(), "alice", st.run.ID), name)
		assert.Len(t, d.said, 1, name)
		assert.Equal(t, 1, st.marked, name)
	}
}
