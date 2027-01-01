//go:build integration

package wire

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	agentmodel "iamhero.dev/internal/agentevent/model"
	taskmodel "iamhero.dev/internal/task/model"
	tiermocks "iamhero.dev/internal/tasktier/mocks"
	tiersvc "iamhero.dev/internal/tasktier/service"
	"iamhero.dev/pkg/tenant"
)

// A project has tiers when it has a repo by the rule runs use: the default
// repo, else its only confirmed repo. Several confirmed repos with no default,
// a pending repo, and no repo at all give no tier.
func TestApplies_ProjectRepoRuleIsTheOneRunsUse(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	st := newStores(t)
	svc, err := tiersvc.New(tiersvc.Config{Sets: tiermocks.NewSets(t), Reads: tiermocks.NewReads(t), Repos: st.repos(), Logger: zap.NewNop()})
	require.NoError(t, err)

	addRoute := func(pid bson.ObjectID, pattern, status string) {
		t.Helper()
		st.addRoute(ctx, pid, pattern, status)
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

	st.setDefault(ctx, two, "acme/app")
	assert.True(t, applies(two), "the default repo decides")

	// remove_repo: the default row still names a repo the project no longer has.
	gone := bson.NewObjectID()
	addRoute(gone, "github.com/acme/other", "")
	st.setDefault(ctx, gone, "acme/app")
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
