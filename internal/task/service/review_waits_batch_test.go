package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
)

// The reasons of two hundred tasks cost the same four reads as those of one, and only an
// open dependency holds back a task whose newest verdict is ok on its newest commit.
func TestReadWaits_OneReadOfEachKindForManyTasks(t *testing.T) {
	open := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Status: model.StatusTodo}
	closed := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-2", Status: model.StatusCancelled}
	var tasks []*model.Task
	var comments []*model.Comment
	for i := range 200 {
		tk := &model.Task{ID: bson.NewObjectID(), Status: model.StatusReview, DependsOn: []bson.ObjectID{open.ID}}
		if i == 1 {
			tk.DependsOn = []bson.ObjectID{closed.ID}
		}
		report := &model.Comment{TaskID: tk.ID, Report: &model.Report{Commits: []model.CommitRef{{SHA: "aaaaaaa"}}}}
		comments = append(comments, report, &model.Comment{TaskID: tk.ID, Review: &model.Review{Verdict: model.ReviewOK}})
		tasks = append(tasks, tk)
	}
	newer := &model.Comment{TaskID: tasks[2].ID, Report: &model.Report{Commits: []model.CommitRef{{SHA: "bbbbbbb"}}}}
	comments = append(comments, newer)

	verdicts, waits, commits := taskmocks.NewReviewVerdicts(t), taskmocks.NewWaitReader(t), taskmocks.NewCommitStates(t)
	verdicts.EXPECT().FindReviewVerdicts(mock.Anything, mock.Anything).Return(comments, nil).Once()
	commits.EXPECT().OpenPulls(mock.Anything, mock.Anything).Return(map[bson.ObjectID][]task.OpenPull{}, nil).Once()
	waits.EXPECT().FindWaitFields(mock.Anything, mock.Anything, mock.Anything).Return(tasks, nil).Once()
	waits.EXPECT().FindTaskStates(mock.Anything, []string(nil), mock.Anything).Return([]*model.Task{open, closed}, nil).Once()
	s := &CommentServiceImpl{
		storage: struct {
			task.CommentStorage
			*taskmocks.ReviewVerdicts
		}{ReviewVerdicts: verdicts},
		taskStorage: struct {
			task.Storage
			*taskmocks.WaitReader
		}{WaitReader: waits},
		commits: commits,
	}
	f, err := s.readWaits(t.Context(), tasks)
	require.NoError(t, err)
	assert.Equal(t, "ok, waits for DEMO-1", f.reviewWait(tasks[0]).Text())
	assert.Nil(t, f.reviewWait(tasks[1]), "a closed dependency holds nothing back")
	assert.Nil(t, f.reviewWait(tasks[2]), "commits newer than the verdict were reported")
}
