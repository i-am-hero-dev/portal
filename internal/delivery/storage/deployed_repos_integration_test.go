//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/delivery/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// The repo of the release line is deployed before its first release reached a task and
// after a rollback took the only one away; another repo only when a release came from it.
func TestMongo_DeployedRepos(t *testing.T) {
	ses := dockermongo.OwnDatabase(t)
	ctx := tenant.Set(context.Background(), "acme")
	s, project := storage.New(ses), bson.NewObjectID()
	_, err := ses.Collection("release_lines").InsertOne(ctx, bson.D{{Key: "tenantID", Value: "acme"}, {Key: "projectID", Value: project}, {Key: "repo", Value: "acme/app"}})
	require.NoError(t, err)
	_, err = ses.Collection("task_deliveries").InsertOne(ctx, &model.Delivery{ID: bson.NewObjectID(), TenantID: "acme", ProjectID: project, TaskID: bson.NewObjectID(),
		Commits: []model.Commit{{Repo: "acme/web", SHA: "c1", ReleasedAt: noon}, {Repo: "acme/shop", SHA: "s1", MarkedAt: noon}}})
	require.NoError(t, err)

	got, err := s.DeployedRepos(ctx, project, []string{"Acme/App", "acme/web", "acme/shop", "acme/lib"})
	require.NoError(t, err)
	assert.Equal(t, []string{"Acme/App", "acme/web", "acme/shop"}, got, "the line's repo without any release, one that was released, one whose release was rolled back, no library")

	other, err := s.DeployedRepos(ctx, bson.NewObjectID(), []string{"acme/app"})
	require.NoError(t, err)
	assert.Empty(t, other, "a project without a release line deploys nothing that iamhero knows")
}

func TestMongo_DeployedReposAnyCase(t *testing.T) {
	ses := dockermongo.OwnDatabase(t)
	ctx := tenant.Set(context.Background(), "acme")
	s, project := storage.New(ses), bson.NewObjectID()
	_, err := ses.Collection("task_deliveries").InsertOne(ctx, &model.Delivery{ID: bson.NewObjectID(), TenantID: "acme", ProjectID: project, TaskID: bson.NewObjectID(),
		Commits: []model.Commit{{Repo: "acme/shop", SHA: "s1", MarkedAt: noon}}})
	require.NoError(t, err)

	// A rollback takes the release time away and keeps the marker, through a real save.
	rolled := &model.Delivery{ID: bson.NewObjectID(), TenantID: "acme", ProjectID: project, TaskID: bson.NewObjectID(), TaskKey: "DEMO-1",
		Commits: []model.Commit{{Repo: "acme/pay", SHA: "p1", OnDefault: true, ReleasedAt: noon, MarkedAt: noon}}}
	require.NoError(t, s.Save(ctx, rolled))
	require.True(t, rolled.DropDeploy(model.EnvProduction, map[string]bool{"p1": true}, noon.Add(time.Hour)))
	require.NoError(t, s.Save(ctx, rolled))
	kept, err := s.DeployedRepos(ctx, project, []string{"Acme/Pay"})
	require.NoError(t, err)
	assert.Equal(t, []string{"Acme/Pay"}, kept, "rolled back, and asked in another case")

	// A dot of a name is a dot, not any character, and a longer name is another repo.
	got, err := s.DeployedRepos(ctx, project, []string{"Acme/Shop", "acme/sho.", "acme/shop2", "acme/sho"})
	require.NoError(t, err)
	assert.Equal(t, []string{"Acme/Shop"}, got)
	_, err = s.DeployedRepos(context.Background(), project, []string{"acme/shop"})
	require.Error(t, err, "no tenant")
}
