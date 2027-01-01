//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmocks "iamhero.dev/internal/event/mocks"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/internal/secscan/storage"
	"iamhero.dev/internal/secscan/tasks"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// ended stores a finding with its task and the end of its hold, and returns it.
func (r *holdRig) ended(t *testing.T, line int, to string) model.Finding {
	t.Helper()
	r.secret(t, line, "DEMO-1")
	var fd model.Finding
	for _, f := range r.findings(t) {
		if f.Line == line {
			fd = f
		}
	}
	_, err := r.ses.Collection("tasks").InsertOne(r.ctx, &taskmodel.Task{ID: bson.NewObjectID(), TenantID: "alice", ProjectID: r.project,
		Key: "DEMO-" + fd.ID.Hex(), Description: "edited by a person", SecFinding: &fd.ID})
	require.NoError(t, err)
	mark := bson.NewObjectID()
	ok, err := r.store.DecideHold(r.ctx, fd.ID, model.HoldPending, to, &mark)
	require.NoError(t, err)
	require.True(t, ok)
	fd.Hold, fd.HoldID = to, &mark
	return fd
}

func (r *holdRig) teller(t *testing.T, ses *mg.Session) *tasks.Teller {
	t.Helper()
	found, notes := taskstore.NewMongoStorage(ses, zap.NewNop()), taskstore.NewCommentMongoStorage(ses, zap.NewNop())
	pub := eventmocks.NewPublisher(t)
	pub.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil).Maybe()
	svc, err := tasksvc.NewCommentService(tasksvc.CommentConfig{Storage: notes, TaskStorage: found, Publisher: pub, Logger: zap.NewNop()})
	require.NoError(t, err)
	return &tasks.Teller{Store: storage.New(ses), Tasks: found, Notes: svc, Said: notes, Log: zap.NewNop(),
		Alive: func(context.Context, bson.ObjectID) error { return nil }}
}

func tell(t *testing.T, s *tasks.Teller) int {
	t.Helper()
	failed, err := s.TellWaiting(context.Background())
	require.NoError(t, err)
	return failed
}

// said are the bodies of the comments of all tasks, deleted ones too.
func (r *holdRig) said(t *testing.T) []string {
	t.Helper()
	cur, err := r.ses.Collection("task_comments").Find(r.ctx, bson.D{})
	require.NoError(t, err)
	var all []taskmodel.Comment
	require.NoError(t, cur.All(r.ctx, &all))
	out := make([]string, len(all))
	for i := range all {
		assert.Equal(t, taskmodel.CommentSystem, all[i].Type)
		out[i] = all[i].Body
	}
	return out
}

// Outcomes stored before this change look the same: nothing marks them.
func TestMongo_OldOutcomesAreToldOnce(t *testing.T) {
	r := newHoldRig(t)
	one, live, unknown := r.ended(t, 1, model.Held), r.ended(t, 2, model.HoldLive), r.ended(t, 3, model.HoldUnknown)
	s := r.teller(t, r.ses)

	assert.Zero(t, tell(t, s))
	assert.Zero(t, tell(t, s))

	require.Len(t, r.said(t), 3)
	for fd, want := range map[*model.Finding]string{
		&one:     "`" + headSHA[:8] + "` was put on hold (hold `" + one.HoldID.Hex() + "`)",
		&live:    "production has commit",
		&unknown: "does not know whether",
	} {
		var c taskmodel.Comment
		var on taskmodel.Task
		require.NoError(t, r.ses.Collection("task_comments").FindOne(r.ctx, bson.D{{Key: "_id", Value: fd.ID}}).Decode(&c))
		require.NoError(t, r.ses.Collection("tasks").FindOne(r.ctx, bson.D{{Key: "secFinding", Value: fd.ID}}).Decode(&on))
		assert.Equal(t, on.ID, c.TaskID)
		assert.Contains(t, c.Body, want)
		assert.NotContains(t, c.Body, "config.go")
	}
}

// Each tenant is told in its own, and the marks of one finding only there.
func TestMongo_TellingStaysInItsTenant(t *testing.T) {
	r := newHoldRig(t)
	fd := r.ended(t, 1, model.HoldLive)
	bob := tenant.Set(context.Background(), "bob")
	require.NoError(t, r.store.Told(bob, fd.ID))
	require.NoError(t, r.store.TellTried(bob, fd.ID, utc.Now()))
	require.Error(t, r.store.Told(context.Background(), fd.ID))
	left, err := r.store.ToTell(r.ctx, 10)
	require.NoError(t, err)
	require.Len(t, left, 1)
	assert.Nil(t, left[0].TellTriedAt)

	assert.Zero(t, tell(t, r.teller(t, r.ses)))

	stored, err := taskstore.NewCommentMongoStorage(r.ses, zap.NewNop()).Stored(bob, fd.ID)
	require.NoError(t, err)
	assert.False(t, stored)
}
