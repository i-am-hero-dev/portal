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

	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/internal/secscan/tasks"
	taskmocks "iamhero.dev/internal/secscan/tasks/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/faults"
)

// A merge that stopped halfway has moved the comment to the other task.
func TestMongo_AMovedCommentIsNotSaidAgain(t *testing.T) {
	r := newHoldRig(t)
	fd := r.ended(t, 1, model.Held)
	db := faults.NewMongo(t, dockermongo.SharedURI(t), r.db)
	db.Fail("security_findings", 1)
	assert.Equal(t, 1, tell(t, r.teller(t, db.Session())))
	_, err := r.ses.Collection("task_comments").UpdateByID(r.ctx, fd.ID, bson.D{{Key: "$set", Value: bson.D{{Key: "taskID", Value: bson.NewObjectID()}}}})
	require.NoError(t, err)

	assert.Zero(t, tell(t, r.teller(t, r.ses)))

	assert.Len(t, r.said(t), 1)
}

// The second sweep runs in full after the first one read its queue and before it writes.
func TestMongo_TwoTellersMakeOneComment(t *testing.T) {
	r := newHoldRig(t)
	r.ended(t, 1, model.Held)
	db := faults.NewMongo(t, dockermongo.SharedURI(t), r.db)
	other := r.teller(t, r.ses)
	db.Before("task_comments", 1, func() { assert.Zero(t, tell(t, other)) })

	assert.Zero(t, tell(t, r.teller(t, db.Session())))

	assert.Len(t, r.said(t), 1)
}

func TestMongo_ALostAnswerOfTheCommentTellsNothingTwice(t *testing.T) {
	r := newHoldRig(t)
	r.ended(t, 1, model.Held)
	db := faults.NewMongo(t, dockermongo.SharedURI(t), r.db)
	db.LoseAnswer("task_comments", 1)
	assert.Equal(t, 1, tell(t, r.teller(t, db.Session())))

	assert.Zero(t, tell(t, r.teller(t, r.ses)))

	assert.Len(t, r.said(t), 1)
	left, err := r.store.ToTell(r.ctx, 10)
	require.NoError(t, err)
	assert.Empty(t, left)
}

// The comment is stored and the mark is not: the next pass, and a deletion by a person in
// between, make no second comment.
func TestMongo_ADeletedCommentStaysDeleted(t *testing.T) {
	r := newHoldRig(t)
	fd := r.ended(t, 1, model.Held)
	db := faults.NewMongo(t, dockermongo.SharedURI(t), r.db)
	db.Fail("security_findings", 1)
	assert.Equal(t, 1, tell(t, r.teller(t, db.Session())))
	require.Len(t, r.said(t), 1)
	require.NoError(t, taskstore.NewCommentMongoStorage(r.ses, zap.NewNop()).SoftDelete(r.ctx, fd.ID))

	s := r.teller(t, r.ses)
	assert.Zero(t, tell(t, s))

	assert.Len(t, r.said(t), 1)
	left, err := r.store.ToTell(r.ctx, 10)
	require.NoError(t, err)
	assert.Empty(t, left)
	n, err := r.ses.Collection("tasks").CountDocuments(r.ctx, bson.D{{Key: "description", Value: "edited by a person"}})
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
}

func TestMongo_AFailedCommentIsTriedAgain(t *testing.T) {
	r := newHoldRig(t)
	fd := r.ended(t, 1, model.Held)
	db := faults.NewMongo(t, dockermongo.SharedURI(t), r.db)
	db.Fail("task_comments", 1)
	assert.Equal(t, 1, tell(t, r.teller(t, db.Session())))
	assert.Empty(t, r.said(t))

	assert.Zero(t, tell(t, r.teller(t, r.ses)))

	assert.Len(t, r.said(t), 1)
	got := r.findings(t)[0]
	assert.Equal(t, model.Held, got.Hold)
	assert.Equal(t, *fd.HoldID, *got.HoldID)
}

// The 20 oldest fail every time; the second pass has to start with the one not tried yet.
func TestMongo_FailuresDoNotBlockTheRest(t *testing.T) {
	r := newHoldRig(t)
	var newest model.Finding
	for line := range tasks.Batch + 1 {
		newest = r.ended(t, line+1, model.HoldLive)
	}
	s := r.teller(t, r.ses)
	real, finder := s.Tasks, taskmocks.NewFinder(t)
	var asked []bson.ObjectID
	finder.EXPECT().FindBySecFinding(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, project, finding bson.ObjectID) (*taskmodel.Task, error) {
			asked = append(asked, finding)
			if finding != newest.ID {
				return nil, faults.ErrInjected
			}
			return real.FindBySecFinding(ctx, project, finding)
		})
	s.Tasks = finder

	assert.Equal(t, tasks.Batch, tell(t, s))
	assert.NotContains(t, asked, newest.ID)
	assert.Empty(t, r.said(t))

	assert.Equal(t, tasks.Batch-1, tell(t, s))

	require.Greater(t, len(asked), tasks.Batch)
	assert.Equal(t, newest.ID, asked[tasks.Batch], "the untried one comes first")
	var said []taskmodel.Comment
	cur, err := r.ses.Collection("task_comments").Find(r.ctx, bson.D{})
	require.NoError(t, err)
	require.NoError(t, cur.All(r.ctx, &said))
	require.Len(t, said, 1)
	assert.Equal(t, newest.ID, said[0].ID)
}
