//go:build integration

package wire_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	agentmodel "iamhero.dev/internal/agentevent/model"
	eventstore "iamhero.dev/internal/agentevent/storage"
	runnermodel "iamhero.dev/internal/runner/model"
	runnerstore "iamhero.dev/internal/runner/storage"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier/wire"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// A project has tiers when it has a repo by the rule runs use: the default
// repo, else its only confirmed repo. Several confirmed repos with no default,
// a pending repo, and no repo at all give no tier.
func TestApplies_ProjectRepoRuleIsTheOneRunsUse(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_tier_wire")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	ctx := tenant.Set(context.Background(), "u1")

	svc, err := wire.Build(ctx, ses, nil, zap.NewNop())
	require.NoError(t, err)
	routes := eventstore.NewMongoStorage(ses)
	defaults := runnerstore.NewDefaultStorage(ses)

	addRoute := func(pid bson.ObjectID, pattern, status string) {
		t.Helper()
		require.NoError(t, routes.InsertRoute(ctx, &agentmodel.Route{
			ProjectID: pid, Kind: agentmodel.RouteGitRemote, Pattern: pattern, Status: status,
		}))
	}
	applies := func(pid bson.ObjectID) bool {
		t.Helper()
		ok, err := svc.Applies(ctx, &taskmodel.Task{ProjectID: pid})
		require.NoError(t, err)
		return ok
	}

	one := bson.NewObjectID()
	addRoute(one, "github.com/acme/app", "")
	assert.True(t, applies(one), "one confirmed repo, no default row")

	two := bson.NewObjectID()
	addRoute(two, "github.com/acme/app", "")
	addRoute(two, "github.com/acme/infra", "")
	assert.False(t, applies(two), "several confirmed repos and no default")

	require.NoError(t, defaults.Put(ctx, &runnermodel.RunDefault{TenantID: "u1", ProjectID: two, DefaultRepo: "acme/app"}))
	assert.True(t, applies(two), "the default repo decides")

	// remove_repo: the default row still names a repo the project no longer has.
	gone := bson.NewObjectID()
	addRoute(gone, "github.com/acme/other", "")
	require.NoError(t, defaults.Put(ctx, &runnermodel.RunDefault{TenantID: "u1", ProjectID: gone, DefaultRepo: "acme/app"}))
	assert.False(t, applies(gone), "a default repo that left the project is not a repo")

	pending := bson.NewObjectID()
	addRoute(pending, "github.com/acme/app", agentmodel.RouteStatusPending)
	assert.False(t, applies(pending), "a pending repo never counts")

	assert.False(t, applies(bson.NewObjectID()), "no repo at all")

	oneAndPending := bson.NewObjectID()
	addRoute(oneAndPending, "github.com/acme/app", "")
	addRoute(oneAndPending, "github.com/acme/other", agentmodel.RouteStatusPending)
	assert.True(t, applies(oneAndPending), "pending repos are not counted, so the one confirmed repo is the only one")
}
