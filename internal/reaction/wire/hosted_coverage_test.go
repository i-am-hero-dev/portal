package wire

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	deliverymocks "iamhero.dev/internal/delivery/mocks"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/reaction/wire/mocks"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// oneCoveredOneNew is a verdict with a finding that DEMO-3 covers and one that nobody has.
func oneCoveredOneNew() *taskmodel.Review {
	should := func(what, covered string) taskmodel.ReviewPoint {
		return taskmodel.ReviewPoint{Severity: taskmodel.SeverityShould, Likelihood: "sometimes", What: what, CoveredBy: covered}
	}
	return &taskmodel.Review{Verdict: taskmodel.ReviewOK, Summary: "read it", FollowUps: []taskmodel.ReviewPoint{should("old", "DEMO-3"), should("new", "")}}
}

// openCover finds DEMO-3, an open task.
func openCover(context.Context, []string) ([]*taskmodel.Task, error) {
	return []*taskmodel.Task{{ID: bson.NewObjectID(), Key: "DEMO-3", Status: taskmodel.StatusTodo}}, nil
}

// onlyNew takes the filing of the new finding alone, into DEMO-2.
func onlyNew(t *testing.T, files *mocks.FollowUps, err error) {
	files.EXPECT().FileVerdict(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.MatchedBy(func(points []taskmodel.ReviewPoint) bool {
		return len(points) == 1 && points[0].What == "new"
	})).Return("DEMO-2", err).Once()
}

// linked is the covered finding as the verdict keeps it: what keeps the sweep off DEMO-3.
func linked(t *testing.T, rv *taskmodel.Review) {
	t.Helper()
	require.Len(t, rv.FollowUps, 2)
	assert.Equal(t, "DEMO-3", rv.FollowUps[0].Destination)
	assert.Equal(t, "DEMO-3", rv.FollowUps[0].CoveredBy)
}

// The hub stores the verdict of a check run and cannot file: the sweep files the new finding
// alone and the stored review keeps the link to the open task.
func TestChecks_ACoveredFindingIsLinkedAndNotFiled(t *testing.T) {
	d, files := &checkDesk{}, mocks.NewFollowUps(t)
	c := &Checks{Comments: d, Marks: d.marks(t), Tasks: d, FollowUps: files, Coverage: openCover, Log: zap.NewNop()}
	onlyNew(t, files, errors.New("no database"))
	stored, err := c.CreateReview(t.Context(), checkedTask, oneCoveredOneNew())
	require.NoError(t, err)
	linked(t, stored.Review)
	require.Len(t, stored.Review.Unfiled, 1)

	onlyNew(t, files, nil)
	require.NoError(t, c.FilePending(t.Context()))
	assert.Equal(t, []string{"DEMO-2"}, d.marked)
}

// The verdict of a run with a record gets the same link when the workflow posts it.
func TestOKStands_ApplyLinksACoveredFinding(t *testing.T) {
	const sha = "c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3"
	d, files := &checkDesk{}, mocks.NewFollowUps(t)
	comments := taskmocks.NewCommentStorage(t)
	comments.EXPECT().FindByTaskID(mock.Anything, mock.Anything).Return([]*taskmodel.Comment{
		{Type: taskmodel.CommentReport, Report: &taskmodel.Report{Summary: "built", Commits: []taskmodel.CommitRef{{SHA: sha}}}}}, nil)
	s := &okStands{Tasks: d, Comments: comments, Deliveries: deliverymocks.NewHolders(t), FollowUps: files, Coverage: openCover, Log: zap.NewNop()}
	rv := oneCoveredOneNew()
	require.NoError(t, rv.Normalize())
	onlyNew(t, files, nil)
	require.NoError(t, s.apply(t.Context(), &reaction.Record{ID: bson.NewObjectID(), TenantID: "alice", TaskID: bson.NewObjectID(), SHA: sha}, rv))
	linked(t, rv)
	assert.Equal(t, "DEMO-2", rv.FollowUps[1].Destination)
}
