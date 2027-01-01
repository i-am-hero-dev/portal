package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/tenant"
)

// commitDesk is a runDesk with the earlier reviews of a task and their marks.
type commitDesk struct {
	*runDesk
	before   []*model.Run // the newest first
	marked   int          // how many ends without a verdict were stored
	fail     error        // of the next MarkNoVerdict
	markedAt time.Time    // given to the last mark
	askedSHA string       // of the last EndedReviews

	onDecisionRuns func() // runs while the earlier sessions of a decision are read
}

func newCommitDesk(t *testing.T) *commitDesk {
	t.Helper()
	s := &commitDesk{runDesk: newRunDesk(t)}
	e := s.store.EXPECT()
	e.EndedReviews(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(ctx context.Context, taskID bson.ObjectID, sha string, limit int64) ([]*model.Run, error) {
			require.Equal(t, "alice", tenant.Get(ctx))
			s.askedSHA = sha
			return reviewsOf(s.before, taskID, limit, func(c *model.CommitReview) bool {
				same := c.SHA != "" && (strings.HasPrefix(c.SHA, sha) || strings.HasPrefix(sha, c.SHA))
				return same && c.Decision.IsZero() && c.Reading.IsZero()
			}), nil
		}).Maybe()
	e.DecisionRuns(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(ctx context.Context, taskID, commentID bson.ObjectID, limit int64) ([]*model.Run, error) {
			require.Equal(t, "alice", tenant.Get(ctx))
			if s.onDecisionRuns != nil {
				s.onDecisionRuns()
			}
			return reviewsOf(s.before, taskID, limit, func(c *model.CommitReview) bool { return c.Decision == commentID }), nil
		}).Maybe()
	e.ReadingRuns(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(ctx context.Context, taskID bson.ObjectID, hash string, limit int64) ([]*model.Run, error) {
			require.Equal(t, "alice", tenant.Get(ctx))
			return reviewsOf(s.before, taskID, limit, func(c *model.CommitReview) bool { return c.ReadHash == hash }), nil
		}).Maybe()
	e.KeepCause(mock.Anything, "alice", mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ string, id bson.ObjectID, cause string) (string, error) {
			require.Equal(t, s.run.ID, id)
			if s.run.CommitReview.Cause == "" {
				r, c := *s.run, *s.run.CommitReview // as for the mark below
				c.Cause, r.Reason, r.CommitReview = cause, cause, &c
				s.run = &r
			}
			return s.run.CommitReview.Cause, nil
		}).Maybe()
	e.MarkNoVerdict(mock.Anything, "alice", mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ string, id bson.ObjectID, at time.Time) (bool, error) {
			require.Equal(t, s.run.ID, id)
			if err := s.fail; err != nil {
				s.fail = nil
				return false, err
			}
			if s.run.CommitReview.NoVerdict {
				return false, nil
			}
			r, c := *s.run, *s.run.CommitReview // who read the run before keeps what it read
			c.NoVerdict, r.CommitReview = true, &c
			s.run, s.markedAt = &r, at
			s.marked++
			return true, nil
		}).Maybe()
	return s
}
