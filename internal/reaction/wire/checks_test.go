package wire

import (
	"context"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/reaction/wire/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// checkedTask is the id of the task of a check run.
const checkedTask = "000000000000000000000001"

type checkDesk struct {
	said   []*taskmodel.Comment
	filed  []taskmodel.ReviewPoint
	marked []string // the follow-up tasks recorded on stored reviews
	refuse error    // CreateReview fails with it
}

// marks lists what was said and notes in marked each task that is recorded.
func (d *checkDesk) marks(t *testing.T) *mocks.ReviewMarks {
	m := mocks.NewReviewMarks(t)
	m.EXPECT().SetReviewFollowUpTask(mock.Anything, mock.Anything, "").RunAndReturn(func(context.Context, bson.ObjectID, string) error { d.marked = append(d.marked, ""); return nil }).Maybe()
	m.EXPECT().Unfiled(mock.Anything).RunAndReturn(func(context.Context) ([]*taskmodel.Comment, error) { return d.said, nil }).Maybe()
	m.EXPECT().SetReviewFiled(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, _ bson.ObjectID, key, _ string) error {
		d.marked = append(d.marked, key)
		return nil
	}).Maybe()
	return m
}

func (d *checkDesk) ListByTask(context.Context, string) ([]*taskmodel.Comment, error) {
	return d.said, nil
}

func (d *checkDesk) CreateReview(_ context.Context, _ string, r *taskmodel.Review) (*taskmodel.Comment, error) {
	if d.refuse != nil {
		return nil, d.refuse
	}
	c := &taskmodel.Comment{ID: bson.NewObjectID(), AuthorID: "runner", Review: r}
	d.said = append(d.said, c)
	return c, r.Normalize()
}

func (d *checkDesk) GetByID(context.Context, string) (*taskmodel.Task, error) {
	return &taskmodel.Task{Key: "DEMO-1"}, nil
}

func (d *checkDesk) FileVerdict(_ context.Context, _ *taskmodel.Task, _, _ string, points []taskmodel.ReviewPoint) (string, error) {
	d.filed = append(d.filed, points...)
	return "DEMO-2", nil
}

// A check run names no commit, so it is about the last one that was reported. In the second
// review a should sends nothing back, and the caller sees the verdict that counts.
func TestChecks_ASecondReview(t *testing.T) {
	d := &checkDesk{}
	c := &Checks{Comments: d, Marks: d.marks(t), Tasks: d, FollowUps: d, Log: zap.NewNop()}
	for i, sha := range []string{"a1a1a1a1", "b2b2b2b2"} {
		d.said = append(d.said, &taskmodel.Comment{Report: &taskmodel.Report{Commits: []taskmodel.CommitRef{{SHA: "0f0f0f0f"}, {SHA: sha}}}})
		r := &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "read it", Points: []taskmodel.ReviewPoint{{Severity: taskmodel.SeverityShould, Likelihood: taskmodel.LikelyNow, What: "it breaks"}}}
		_, err := c.CreateReview(t.Context(), checkedTask, r)
		require.NoError(t, err)
		if i == 0 {
			assert.Equal(t, taskmodel.ReviewBack, r.Verdict, sha)
			assert.Empty(t, d.filed)
			continue
		}
		assert.Equal(t, taskmodel.ReviewOK, r.Verdict)
		assert.True(t, r.Accepts() && !r.Late, "the backs before are about work that was replaced")
		assert.Equal(t, "DEMO-2", r.FollowUpTask)
		assert.Len(t, d.filed, 1)
		d.filed = nil
	}
}

func TestChecks_NitsStayInTheReview(t *testing.T) {
	nit := taskmodel.ReviewPoint{Severity: taskmodel.SeverityNit, What: "typo"}
	work := taskmodel.ReviewPoint{Severity: taskmodel.SeverityShould, What: "missing test"}
	for _, mixed := range []bool{false, true} {
		d := &checkDesk{}
		c := &Checks{Comments: d, Marks: d.marks(t), Tasks: d, FollowUps: d, Log: zap.NewNop()}
		for range 2 {
			r := &taskmodel.Review{Verdict: taskmodel.ReviewOK, Summary: "checked", FollowUps: []taskmodel.ReviewPoint{nit}}
			if mixed {
				r.FollowUps = append(r.FollowUps, work)
			}
			got, err := c.CreateReview(t.Context(), checkedTask, r)
			require.NoError(t, err)
			assert.Contains(t, got.Review.FollowUps, nit)
			if mixed {
				assert.Equal(t, []taskmodel.ReviewPoint{work}, d.filed)
				assert.Equal(t, "DEMO-2", r.FollowUpTask)
			} else {
				assert.Empty(t, d.filed)
				assert.Empty(t, r.FollowUpTask)
			}
			d.filed = nil
		}
	}
}

func TestChecks_PendingSkipsNits(t *testing.T) {
	nit := taskmodel.ReviewPoint{Severity: taskmodel.SeverityNit, What: "typo"}
	work := taskmodel.ReviewPoint{Severity: taskmodel.SeverityShould, What: "missing retry test"}
	d := &checkDesk{said: []*taskmodel.Comment{
		{ID: bson.NewObjectID(), Review: &taskmodel.Review{Unfiled: []taskmodel.ReviewPoint{nit}}},
		{ID: bson.NewObjectID(), Review: &taskmodel.Review{Unfiled: []taskmodel.ReviewPoint{nit, work}}},
	}}
	c := &Checks{Marks: d.marks(t), Tasks: d, FollowUps: d}
	require.NoError(t, c.FilePending(t.Context()))
	assert.Equal(t, []taskmodel.ReviewPoint{work}, d.filed)
	assert.Equal(t, []string{"", "DEMO-2"}, d.marked)
}

func TestWireFilingPaths(t *testing.T) {
	for _, check := range []bool{true, false} {
		for _, moved := range []bool{true, false} {
			d := &checkDesk{}
			lookup := func(context.Context, []string) ([]*taskmodel.Task, error) {
				return []*taskmodel.Task{{ID: bson.NewObjectID(), Key: "DEMO-3"}}, nil
			}
			rv := &taskmodel.Review{Verdict: "ok", Summary: "checked", FollowUps: []taskmodel.ReviewPoint{{Severity: "nit", What: "typo"}, {Severity: "should", What: "old", CoveredBy: "DEMO-3"}}}
			p := taskmodel.ReviewPoint{Severity: "should", Likelihood: "sometimes", What: "new"}
			if moved {
				rv.Verdict = "back"
				rv.Points = []taskmodel.ReviewPoint{p}
			} else {
				rv.FollowUps = append(rv.FollowUps, p)
			}
			if check {
				c := &Checks{Comments: d, Marks: d.marks(t), Tasks: d, FollowUps: d, Coverage: lookup, Log: zap.NewNop()}
				_, err := c.CreateReview(t.Context(), checkedTask, rv)
				require.NoError(t, err)
				require.NoError(t, c.FilePending(t.Context()))
			} else {
				require.NoError(t, rv.Normalize())
				s := &okStands{Tasks: d, FollowUps: d, Coverage: lookup}
				rec := &reaction.Record{ID: bson.NewObjectID()}
				for range 2 {
					_, err := s.fileIf(t.Context(), true, rec, rv)
					require.NoError(t, err)
				}
			}
			require.Len(t, d.filed, 1)
			require.Equal(t, "new", d.filed[0].What)
			require.Empty(t, rv.ToFile(0))
			for _, v := range []string{"typo", "DEMO-2", "DEMO-3"} {
				require.Contains(t, rv.CommentMarkdown(), v)
			}
		}
	}
}
