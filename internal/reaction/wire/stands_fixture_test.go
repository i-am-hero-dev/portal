//go:build integration

package wire

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/reaction"
	reactionmocks "iamhero.dev/internal/reaction/mocks"
	"iamhero.dev/internal/reaction/wire/mocks"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// asked is a record whose first reviewer, a run, reads the commit now.
func asked(task bson.ObjectID, sha string) *reaction.Record {
	return &reaction.Record{ID: bson.NewObjectID(), TenantID: "alice", TaskID: task, TaskKey: "DEMO-1", Repo: "acme/shop", SHA: sha,
		Review: tasktier.ReviewSecurity, Holds: tasktier.HoldsBoth, State: reaction.StateRequested,
		Attempts: []reaction.Attempt{{RunID: bson.NewObjectID(), Model: "claude-sonnet-5-6"}}}
}

// settle posts rv for the reviewer of the record, once, and returns the record as it is
// stored then. want is the state that the store gives such a verdict.
func settle(t *testing.T, stands Stands, r *reaction.Record, rv *taskmodel.Review, want string) *reaction.Record {
	t.Helper()
	store, out, woken := reactionmocks.NewSettler(t), copyOf(t, r), 0
	store.EXPECT().Get(mock.Anything, r.ID).Return(r, nil).Once()
	store.EXPECT().Settle(mock.Anything, r.ID, r.Last().RunID, mock.Anything, 0, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, _, _ bson.ObjectID, kept *taskmodel.Review, round int, file bool, at time.Time) (bool, error) {
			assert.Equal(t, want == reaction.StateOK, kept.Verdict == taskmodel.ReviewOK && !kept.LeftBack(), "the rule of the store")
			out.State, out.Verdict, out.Round, out.FileFollowUps, out.EndedAt = want, kept, &round, file, &at
			return true, nil
		}).Once()
	v := &reaction.Verdicts{Store: store, Wake: func(context.Context, bson.ObjectID) error { woken++; return nil }, Log: zap.NewNop(), Decides: stands.Decides, Round: stands.Round}
	require.NoError(t, v.Settle(t.Context(), r.ID, r.Last().RunID, rv, 0))
	assert.Equal(t, 1, woken)
	return copyOf(t, out)
}

// talk is what is said on a task; say adds to it, a minute after the last.
func talk(t *testing.T) (comments *taskmocks.CommentStorage, say func(*taskmodel.Comment)) {
	comments = taskmocks.NewCommentStorage(t)
	var all []*taskmodel.Comment
	comments.EXPECT().FindByTaskID(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, bson.ObjectID) ([]*taskmodel.Comment, error) {
		return all, nil
	}).Maybe()
	return comments, func(c *taskmodel.Comment) {
		c.CreatedAt = noon.Add(time.Duration(len(all)) * time.Minute)
		all = append(all, copyOf(t, c))
	}
}

// filing takes the follow-ups for the task DEMO-2; filed are those of the last call.
func filing(t *testing.T) (files *mocks.FollowUps, filed *[]taskmodel.ReviewPoint) {
	files, filed = mocks.NewFollowUps(t), &[]taskmodel.ReviewPoint{}
	files.EXPECT().FileVerdict(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, _ *taskmodel.Task, _, _ string, points []taskmodel.ReviewPoint) (string, error) {
			*filed = points
			return "DEMO-2", nil
		}).Maybe()
	return files, filed
}

// reviewedTask gives the task DEMO-1 for each id.
func reviewedTask(t *testing.T) *taskmocks.Service {
	tasks := taskmocks.NewService(t)
	tasks.EXPECT().GetByID(mock.Anything, mock.Anything).Return(&taskmodel.Task{Key: "DEMO-1"}, nil).Maybe()
	return tasks
}

func reported(shas ...string) *taskmodel.Comment {
	r := &taskmodel.Report{Summary: "built"}
	for _, sha := range shas {
		r.Commits = append(r.Commits, taskmodel.CommitRef{SHA: sha})
	}
	return &taskmodel.Comment{Type: taskmodel.CommentReport, AuthorID: "tok-author", Report: r}
}
