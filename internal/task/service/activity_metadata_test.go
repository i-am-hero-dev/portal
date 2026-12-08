package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

func TestCommentService_CreateTyped_RecordsAgentAuthorAndType(t *testing.T) {
	taskOID := bson.NewObjectID()
	var saved *taskmodel.Comment
	cs := &mockCommentStorage{createFn: func(_ context.Context, c *taskmodel.Comment) error { saved = c; return nil }}
	ts := &mockStorage{findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
		return &taskmodel.Task{ID: taskOID}, nil
	}}
	svc, _ := newCommentTestService(t, cs, ts)

	ctx := actor.Set(testCtx(), actor.Actor{ID: "tok-1", Type: actor.TypeAgent, Name: "planner"})
	_, err := svc.CreateTyped(ctx, taskOID.Hex(), "halfway there", taskmodel.CommentProgress)
	require.NoError(t, err)
	assert.Equal(t, "progress", saved.Type)
	assert.Equal(t, "agent", saved.AuthorType)
	assert.Equal(t, "tok-1", saved.AuthorID)
	assert.Equal(t, "planner", saved.AuthorName)

	_, err = svc.CreateTyped(testCtx(), taskOID.Hex(), "x", "shout")
	require.ErrorIs(t, err, task.ErrInvalidCommentType)

	_, err = svc.Create(testCtx(), taskOID.Hex(), "plain")
	require.NoError(t, err)
	assert.Equal(t, "note", saved.Type)
	assert.Equal(t, "user", saved.AuthorType)
}

// memDescHistory is an in-memory DescriptionHistoryStorage.
type memDescHistory struct {
	changes []*taskmodel.DescriptionChange
}

func (m *memDescHistory) Create(_ context.Context, c *taskmodel.DescriptionChange) error {
	m.changes = append(m.changes, c)
	return nil
}

func (m *memDescHistory) FindByTaskID(_ context.Context, _ bson.ObjectID) ([]*taskmodel.DescriptionChange, error) {
	return m.changes, nil
}

func (m *memDescHistory) EnsureIndexes(_ context.Context) error { return nil }

func TestTaskService_Update_RecordsDescriptionChange(t *testing.T) {
	f := newDepFixture()
	tk := f.add("HERO-1", "todo")
	tk.Description = "old text"
	hist := &memDescHistory{}
	svc := f.service(t)
	svc.descHistory = hist
	svc.log = zap.NewNop()

	newDesc := "new text"
	_, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Description: &newDesc})
	require.NoError(t, err)
	require.Len(t, hist.changes, 1)
	assert.Equal(t, "old text", hist.changes[0].Previous)
	assert.Equal(t, "new text", hist.changes[0].Current)

	// Unchanged description (title-only edit) records nothing.
	title := "renamed"
	_, err = svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Title: &title})
	require.NoError(t, err)
	assert.Len(t, hist.changes, 1)

	got, err := svc.DescriptionHistory(testCtx(), tk.ID.Hex())
	require.NoError(t, err)
	assert.Len(t, got, 1)
}
