package wire

import (
	"context"
	"errors"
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
)

// desk is what is said on one task, on the mocks of the comment store and service.
type desk struct {
	said     []*taskmodel.Comment
	store    *taskmocks.CommentStorage
	comments *taskmocks.CommentService
}

func newDesk(t *testing.T, said []*taskmodel.Comment) *desk {
	t.Helper()
	d := &desk{said: said, store: taskmocks.NewCommentStorage(t), comments: taskmocks.NewCommentService(t)}
	d.store.EXPECT().FindByTaskID(mock.Anything, mock.Anything).RunAndReturn(
		func(context.Context, bson.ObjectID) ([]*taskmodel.Comment, error) { return d.said, nil }).Maybe()
	d.comments.EXPECT().ListByTask(mock.Anything, mock.Anything).RunAndReturn(
		func(context.Context, string) ([]*taskmodel.Comment, error) { return d.said, nil }).Maybe()
	d.comments.EXPECT().CreateReview(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ string, r *taskmodel.Review) (*taskmodel.Comment, error) {
			c := &taskmodel.Comment{ID: bson.NewObjectID(), AuthorID: "runner", Review: r}
			d.said = append(d.said, c)
			return c, r.Normalize()
		}).Maybe()
	return d
}

// recordOf gives the record, or fails, for each id.
func recordOf(t *testing.T, r *reaction.Record, err error) *reactionmocks.Settler {
	t.Helper()
	m := reactionmocks.NewSettler(t)
	m.EXPECT().Get(mock.Anything, mock.Anything).Return(r, err).Maybe()
	return m
}

func reportOf(sha string) *taskmodel.Comment {
	return &taskmodel.Comment{Report: &taskmodel.Report{Commits: []taskmodel.CommitRef{{SHA: sha}}}}
}

func verdictOn(verdict, sha string) *taskmodel.Comment {
	return &taskmodel.Comment{ID: bson.NewObjectID(), AuthorID: "runner", Review: &taskmodel.Review{Verdict: verdict, SHA: sha}}
}

var shas = []string{"a1a1a1a1", "b2b2b2b2", "c3c3c3c3", "d4d4d4d4"}

// backed is a task with n commits that were sent back and one more that was reported.
func backed(t *testing.T, n int) *desk {
	t.Helper()
	var said []*taskmodel.Comment
	for _, sha := range shas[:n] {
		said = append(said, reportOf(sha), verdictOn(taskmodel.ReviewBack, sha))
	}
	return newDesk(t, append(said, reportOf(shas[n])))
}

func TestRounds_Of(t *testing.T) {
	t.Parallel()
	of := func(d *desk, r *reaction.Record) int {
		w := &Rounds{Records: recordOf(t, r, nil), Comments: d.store}
		id := bson.NilObjectID
		if r != nil {
			id = bson.NewObjectID()
		}
		n, err := w.Of(t.Context(), bson.NewObjectID(), id)
		require.NoError(t, err)
		return n
	}
	for n := range 4 {
		assert.Equal(t, n+1, of(backed(t, n), &reaction.Record{SHA: shas[n]}), "an automatic review after %d backs", n)
		assert.Equal(t, n+1, of(backed(t, n), nil), "a check run after %d backs", n)
	}
	again := backed(t, 2)
	again.said = append(again.said, verdictOn(taskmodel.ReviewBack, shas[2]))
	assert.Equal(t, 4, of(again, &reaction.Record{SHA: shas[2]}), "another review of the commit counts too")
	assert.Equal(t, 4, of(again, nil))
	again.said = append(again.said, verdictOn(taskmodel.ReviewOK, shas[2]), reportOf(shas[3]))
	assert.Equal(t, 5, of(again, &reaction.Record{SHA: shas[3]}), "an ok is a review too")
	assert.Equal(t, 1, of(newDesk(t, nil), nil), "a task that nobody reviewed")
	assert.Zero(t, of(backed(t, 2), &reaction.Record{SHA: shas[2], ForRelease: true}), "a commit of main for the release")

	_, err := (&Rounds{Records: recordOf(t, nil, errors.New("mongo is down")), Comments: backed(t, 2).store}).Of(t.Context(), bson.NewObjectID(), bson.NewObjectID())
	require.ErrorContains(t, err, "mongo is down")
}

// between counts the round for a check run and a review of the last commit after n backs,
// lets the comments come and posts one finding. It returns what each was told and what counts.
func between(t *testing.T, n int, p taskmodel.ReviewPoint, come ...*taskmodel.Comment) (told int, got []*taskmodel.Review) {
	t.Helper()
	d, run := backed(t, n), bson.NewObjectID()
	rec := &reaction.Record{ID: bson.NewObjectID(), SHA: shas[n], Repo: "acme/shop", State: reaction.StateRequested, Attempts: []reaction.Attempt{{RunID: run, Model: "claude-sonnet-5-6"}}}
	var settled *taskmodel.Review
	store := recordOf(t, rec, nil)
	store.EXPECT().Settle(mock.Anything, rec.ID, run, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, _, _ bson.ObjectID, v *taskmodel.Review, _ int, _ bool, _ time.Time) (bool, error) {
			settled = v
			return true, nil
		}).Once()
	w := &Rounds{Records: store, Comments: d.store}
	told, err := w.Of(t.Context(), bson.NewObjectID(), bson.NilObjectID)
	require.NoError(t, err)
	automatic, err := w.Of(t.Context(), bson.NewObjectID(), rec.ID)
	require.NoError(t, err)
	require.Equal(t, told, automatic)

	d.said = append(d.said, come...)
	back := func() *taskmodel.Review {
		return &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "read it", Points: []taskmodel.ReviewPoint{p}}
	}
	v := &reaction.Verdicts{Store: store, Wake: func(context.Context, bson.ObjectID) error { return nil }, Log: zap.NewNop(), Round: (&okStands{Comments: d.store}).round}
	require.NoError(t, v.Settle(t.Context(), rec.ID, run, back(), 0))
	check := back()
	tasks := taskmocks.NewService(t)
	tasks.EXPECT().GetByID(mock.Anything, mock.Anything).Return(&taskmodel.Task{Key: "DEMO-1"}, nil).Maybe()
	files := mocks.NewFollowUps(t)
	files.EXPECT().FileVerdict(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return("DEMO-2", nil).Maybe()
	marks := mocks.NewReviewMarks(t)
	marks.EXPECT().SetReviewFiled(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
	_, err = (&Checks{Comments: d.comments, Marks: marks, Tasks: tasks, FollowUps: files}).CreateReview(t.Context(), checkedTask, check)
	require.NoError(t, err)
	return told, []*taskmodel.Review{settled, check}
}

var (
	itBreaks = taskmodel.ReviewPoint{Severity: taskmodel.SeverityShould, Likelihood: taskmodel.LikelyNow, What: "it breaks"}
	itIsLost = taskmodel.ReviewPoint{Severity: taskmodel.SeverityShould, Likelihood: taskmodel.LikelyTheoretical, Harm: taskmodel.HarmDataLoss, What: "it is lost"}
	itIsGone = taskmodel.ReviewPoint{Severity: taskmodel.SeverityShould, Likelihood: taskmodel.LikelySometimes, What: "Regression: it is gone"}
)

// An ok that another reviewer gave before the verdict, on any commit, is a review too.
func TestRounds_AnOKAfterTheLease(t *testing.T) {
	t.Parallel()
	for _, p := range []taskmodel.ReviewPoint{itBreaks, itIsLost, itIsGone} {
		told, got := between(t, 2, p, verdictOn(taskmodel.ReviewOK, shas[1]))
		assert.Equal(t, 3, told)
		for _, r := range got {
			assert.Equal(t, 4, r.Round)
			if p.What == itBreaks.What {
				assert.Equal(t, taskmodel.ReviewOK, r.Verdict, "a should comes too late")
				continue
			}
			assert.Equal(t, taskmodel.ReviewBack, r.Verdict, p.What)
		}
	}
}

// The prompt said round 2; a back on another commit came before the verdict.
func TestRounds_ABackAfterTheLease(t *testing.T) {
	t.Parallel()
	for _, p := range []taskmodel.ReviewPoint{itBreaks, itIsLost, itIsGone} {
		told, got := between(t, 1, p, verdictOn(taskmodel.ReviewBack, shas[3]))
		assert.Equal(t, 2, told)
		for _, r := range got {
			assert.Equal(t, 3, r.Round)
			if p.What == itBreaks.What {
				assert.Equal(t, taskmodel.ReviewOK, r.Verdict)
				assert.Len(t, r.FollowUps, 1)
				continue
			}
			assert.Equal(t, taskmodel.ReviewBack, r.Verdict, p.What)
		}
	}
}
