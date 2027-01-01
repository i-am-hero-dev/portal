//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/seed/migrations"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// Only a tick for a repo the project has, confirmed and on GitHub, stays.
func TestLeftoverGitHubTicks(t *testing.T) {
	ses := dockermongo.SharedSession(t, "test_leftover_github_ticks")
	bg := context.Background()
	up := func() { require.NoError(t, migrations.LeftoverGitHubTicks(ses, zap.NewNop()).Up(bg)) }
	up()

	ctx, store := tenant.Set(bg, "team"), storage.NewDefaultStorage(ses)
	project, other := bson.NewObjectID(), bson.NewObjectID()
	require.NoError(t, store.Put(ctx, &model.RunDefault{TenantID: "team", ProjectID: project, ProjectKey: "DEMO", Members: map[string]model.OwnDefaults{
		"alice": {Danger: true, LendRepos: []string{"acme/app", "acme/gone", "acme/moved", "acme/proposed", "acme/gitlab"}},
		"bob":   {LendRepos: []string{"acme/gone"}},
	}}))
	route := func(project bson.ObjectID, pattern, status string) any {
		return bson.M{"tenantID": "team", "projectID": project, "kind": "git_remote", "pattern": pattern, "status": status}
	}
	_, err := ses.Collection("agent_routes").InsertMany(bg, []any{
		route(project, "github.com/acme/app", ""), route(other, "github.com/acme/moved", ""),
		route(project, "github.com/acme/proposed", "pending"), route(project, "gitlab.com/acme/gitlab", ""),
	})
	require.NoError(t, err)
	up()
	up()

	got, err := store.ForProject(ctx, project)
	require.NoError(t, err)
	require.Equal(t, map[string]model.OwnDefaults{"alice": {Danger: true, LendRepos: []string{"acme/app"}}}, got.Members)
}
