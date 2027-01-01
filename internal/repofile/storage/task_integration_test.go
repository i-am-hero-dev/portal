//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/repofile"
	"iamhero.dev/internal/task/model"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
)

func fileLink(path string) model.Link {
	return model.Link{Kind: model.LinkFile, URL: "https://github.com/acme/app/blob/0123456789abcdef0123456789abcdef01234567/" + path}
}

func setLinks(ctx context.Context, t *testing.T, ses *mg.Session, id bson.ObjectID, links ...model.Link) {
	t.Helper()
	_, err := ses.Collection("tasks").UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": bson.M{"links": links}})
	require.NoError(t, err)
}

// chart is a stored task that links one file and has its copy.
func chart(ctx context.Context, t *testing.T, s *repofile.Store, ses *mg.Session) (*model.Task, *taskstore.MongoStorage) {
	t.Helper()
	tk := &model.Task{ID: bson.NewObjectID(), TenantID: "alice", ProjectID: bson.NewObjectID(), Key: "DEMO-1", Title: "Chart", Status: model.StatusTodo, Links: []model.Link{fileLink("a.txt")}}
	_, err := ses.Collection("tasks").InsertOne(ctx, tk)
	require.NoError(t, err)
	require.NoError(t, s.Save(ctx, file(tk.ID, model.FileKeys(tk.Links)[0]), []byte("data")))
	return tk, taskstore.NewMongoStorage(ses, zap.NewNop())
}
