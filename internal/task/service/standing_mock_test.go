package service_test

import (
	"context"
	"testing"
	"time"

	servicemocks "iamhero.dev/internal/task/service/mocks"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmocks "iamhero.dev/internal/event/mocks"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

type standingComments struct {
	*mocks.CommentStorage
	*mocks.ReviewVerdicts
}

type standingTasks struct {
	*mocks.Storage
	*servicemocks.StandingReader
	*mocks.WaitReader
}

func standingService(t *testing.T) (*service.CommentServiceImpl, standingComments, standingTasks) {
	t.Helper()
	comments := standingComments{mocks.NewCommentStorage(t), mocks.NewReviewVerdicts(t)}
	tasks := standingTasks{mocks.NewStorage(t), servicemocks.NewStandingReader(t), mocks.NewWaitReader(t)}
	svc, err := service.NewCommentService(service.CommentConfig{Storage: comments, TaskStorage: tasks, Publisher: eventmocks.NewPublisher(t), Logger: zap.NewNop()})
	require.NoError(t, err)
	return svc, comments, tasks
}

// The standing of a task is its last verdict with the reviewed commit, whether
// that commit is live, what is still open and the newest change.
func TestStandings_VerdictCommitAndWhatIsOpen(t *testing.T) {
	svc, comments, tasks := standingService(t)
	commits := mocks.NewCommitStates(t)
	svc.SetCommitStates(commits)
	now, sha := utc.Now(), "cccccccc"
	live, back, fresh := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	said := func(id bson.ObjectID, ago time.Duration, c model.Comment) *model.Comment {
		c.TaskID, c.CreatedAt = id, now.Add(-ago)
		return &c
	}
	report := model.Comment{Type: model.CommentReport, Report: &model.Report{Commits: []model.CommitRef{{SHA: "aaaaaaa"}}}}
	verdict := func(v, sha string) model.Comment {
		return model.Comment{Type: model.CommentReview, Review: &model.Review{Verdict: v, SHA: sha}}
	}
	asked := []*model.Task{{ID: live}, {ID: back}, {ID: fresh}}
	tasks.StandingReader.EXPECT().FindStandingFields(mock.Anything, []bson.ObjectID{live, back, fresh}).Return([]*model.Task{
		{ID: live, UpdatedAt: now.Add(-3 * time.Hour)},
		{
			ID: back, UpdatedAt: now.Add(-5 * time.Hour), Questions: []model.Question{{ID: "Q1", Text: "Which one?"}, {ID: "Q2", Text: "When?", AnsweredAt: &now}},
			Scenarios: []model.Scenario{{ID: "S1", Tag: "test"}, {ID: "S3", Tag: "manual"}},
		},
		{ID: fresh, UpdatedAt: now.Add(-90 * time.Minute)},
	}, nil).Once()
	comments.ReviewVerdicts.EXPECT().FindReviewVerdicts(mock.Anything, mock.Anything).Return([]*model.Comment{
		said(live, 4*time.Hour, report), said(live, 57*time.Minute, verdict(model.ReviewOK, sha)),
		said(back, 2*time.Hour, report), said(back, time.Hour, verdict(model.ReviewBack, "")),
	}, nil).Once()
	commits.EXPECT().CommitsLive(mock.Anything, map[bson.ObjectID][]string{live: {sha}, back: {"aaaaaaa"}}).
		Return(map[bson.ObjectID]map[string]bool{live: {sha: true}}, nil).Once()

	got, err := svc.Standings(tenant.Set(context.Background(), "u1"), asked)
	require.NoError(t, err)
	require.Len(t, got, 3)
	require.NotNil(t, got[live].Live)
	assert.True(t, *got[live].Live)
	assert.Equal(t, []string{model.ReviewOK, sha}, []string{got[live].Verdict, got[live].SHA})
	assert.Equal(t, now.Add(-57*time.Minute), got[live].ChangedAt, "the verdict is newer than the task")
	assert.Equal(t, []string{model.ReviewBack, "aaaaaaa"}, []string{got[back].Verdict, got[back].SHA}, "the commit reported before it")
	assert.Nil(t, got[back].Live, "nobody told iamhero of it")
	assert.Equal(t, 1, got[back].OpenQuestions)
	assert.Equal(t, []string{"S3"}, got[back].Unanswered)
	assert.Empty(t, got[fresh].Verdict)
	assert.Equal(t, now.Add(-90*time.Minute), got[fresh].ChangedAt)
}

// What a list of tasks in work waits for is one read of the tasks: no comment
// and no delivery is read for them.
func TestHolds_TasksInWorkAreOneRead(t *testing.T) {
	svc, _, tasks := standingService(t)
	rows := []*model.Task{{ID: bson.NewObjectID(), Status: model.StatusInProgress}, {ID: bson.NewObjectID(), Status: model.StatusInProgress}}
	tasks.WaitReader.EXPECT().FindWaitFields(mock.Anything, mock.Anything, []bson.ObjectID{rows[0].ID, rows[1].ID}).Return(nil, nil).Once()
	tasks.WaitReader.EXPECT().FindTaskStates(mock.Anything, []string(nil), []bson.ObjectID(nil)).Return(nil, nil).Maybe()
	held, err := svc.Holds(tenant.Set(context.Background(), "u1"), rows)
	require.NoError(t, err)
	assert.Empty(t, held)
}
