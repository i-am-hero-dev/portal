package service

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// A limit counts letters, not bytes: a Cyrillic letter is two bytes.
func TestLimitsCountLetters(t *testing.T) {
	store := &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*model.Task, error) {
			return &model.Task{ID: id, Title: "Old"}, nil
		},
		updateFn:     func(context.Context, *model.Task) error { return nil },
		createFn:     func(context.Context, *model.Task) error { return nil },
		nextNumberFn: func(context.Context, bson.ObjectID) (int64, error) { return 1, nil },
	}
	projects := &mockProjectStorage{findByIDFn: func(_ context.Context, id bson.ObjectID) (*projectmodel.Project, error) {
		return &projectmodel.Project{ID: id, Key: "DEMO"}, nil
	}}
	svc, _ := newTestService(t, store, projects)
	id := bson.NewObjectID().Hex()

	title := strings.Repeat("ї", 200)
	got, err := svc.Create(testCtx(), &task.CreateInput{ProjectID: id, Title: title})
	require.NoError(t, err)
	require.Equal(t, title, got.Title)
	_, err = svc.Update(testCtx(), id, &task.UpdateInput{Title: &title})
	require.NoError(t, err)

	title += "ї"
	_, err = svc.Create(testCtx(), &task.CreateInput{ProjectID: id, Title: title})
	require.ErrorIs(t, err, task.ErrTaskTitleTooLong)
	_, err = svc.Update(testCtx(), id, &task.UpdateInput{Title: &title})
	require.ErrorIs(t, err, task.ErrTaskTitleTooLong)

	comments, _ := newCommentTestService(t, &mockCommentStorage{createFn: func(context.Context, *model.Comment) error { return nil }}, store)
	_, err = comments.Create(commentTestCtx(), id, strings.Repeat("ї", model.MaxCommentBodyLength))
	require.NoError(t, err)
	_, err = comments.Create(commentTestCtx(), id, strings.Repeat("ї", model.MaxCommentBodyLength+1))
	require.ErrorIs(t, err, task.ErrCommentBodyTooLong)
}
