package mcpserver_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	taskmocks "iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
)

// meeting is passed once both reads have arrived; a read alone gives up.
type meeting struct{ runs, comments chan struct{} }

func (m meeting) wait(mine, other chan struct{}) bool {
	close(mine)
	select {
	case <-other:
		return true
	case <-time.After(10 * time.Second):
		return false
	}
}

// meetingServer's latest run and first read of the comments each wait for the other; met
// says whether they did, reads how often the comments were read.
func meetingServer(t *testing.T, list []*model.Comment, failure error) (srv *mcpserver.Server, met *atomic.Bool, reads *atomic.Int32) {
	m := meeting{runs: make(chan struct{}), comments: make(chan struct{})}
	met, reads = new(atomic.Bool), new(atomic.Int32)
	runs := mocks.NewRuns(t)
	runs.EXPECT().LatestRun(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, bson.ObjectID) (*mcpserver.RunView, error) {
		met.Store(m.wait(m.runs, m.comments))
		return nil, nil
	}).Maybe()
	comments := taskmocks.NewCommentService(t)
	comments.EXPECT().ListByTask(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, string) ([]*model.Comment, error) {
		if reads.Add(1) == 1 {
			m.wait(m.comments, m.runs)
		}
		return list, failure
	}).Maybe()
	p := &projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO"}
	return mcpserver.Bare(&mcpserver.Config{
		Tasks:    mcpserver.OneTask(t, &model.Task{ID: bson.NewObjectID(), ProjectID: p.ID, Key: "DEMO-1", Title: "paint the door"}),
		Projects: mcpserver.Listing(t, p), Comments: comments, Runs: runs, Logger: zap.NewNop(),
	}), met, reads
}

// The reads of get_task do not wait for each other, and the comments, which
// hold the reviews too, are read once.
func TestGetTask_ReadsAtTheSameTime(t *testing.T) {
	srv, met, reads := meetingServer(t, []*model.Comment{
		{ID: bson.NewObjectID(), Body: "first"},
		{ID: bson.NewObjectID(), Body: "second", Review: &model.Review{Verdict: "ok"}},
	}, nil)
	_, out, err := mcpserver.GetTask(srv, t.Context(), nil, mcpserver.GetTaskIn{TaskKey: "DEMO-1", Comments: true})
	require.NoError(t, err)
	assert.True(t, met.Load(), "the latest run and the comments waited for each other")
	assert.EqualValues(t, 1, reads.Load())
	assert.Equal(t, "DEMO-1", out.Task.Key)
	assert.Equal(t, "DEMO", out.Task.ProjectKey)
	require.Len(t, out.Comments, 2)
	assert.Equal(t, "second", out.Comments[0].Body)
	assert.Len(t, out.Reviews, 1)
}

func TestGetTask_CommentsNotReadIsAnError(t *testing.T) {
	broken := errors.New("no database")
	srv, _, _ := meetingServer(t, nil, broken)
	_, _, err := mcpserver.GetTask(srv, t.Context(), nil, mcpserver.GetTaskIn{TaskKey: "DEMO-1"})
	require.ErrorIs(t, err, broken)
}
