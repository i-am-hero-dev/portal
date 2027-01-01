//go:build integration

package wire

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	agentmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/tenant"
)

// The batch answer is the one-at-a-time answer for every case of the rule:
// a default repo, one confirmed repo, several with no default, a pending
// repo, a default the project no longer has, and no repo.
func TestProjectReposFor_EqualsProjectRepo(t *testing.T) {
	st := newStores(t)
	ctx := tenant.Set(context.Background(), "u1")
	d := st.repos()

	add := func(pid bson.ObjectID, pattern, status string) {
		st.addRoute(ctx, pid, pattern, status)
	}
	var ids []bson.ObjectID
	next := func() bson.ObjectID { id := bson.NewObjectID(); ids = append(ids, id); return id }
	one := next()
	add(one, "github.com/acme/app", "")
	several := next()
	add(several, "github.com/acme/app", "")
	add(several, "github.com/acme/infra", "")
	withDefault := next()
	add(withDefault, "github.com/acme/app", "")
	add(withDefault, "github.com/acme/infra", "")
	st.setDefault(ctx, withDefault, "acme/infra")
	gone := next()
	add(gone, "github.com/acme/other", "")
	st.setDefault(ctx, gone, "acme/app")
	pending := next()
	add(pending, "github.com/acme/app", agentmodel.RouteStatusPending)
	andPending := next()
	st.addRoute(ctx, andPending, "github.com/acme/app", "")
	st.addRoute(ctx, andPending, "github.com/acme/other", agentmodel.RouteStatusPending)
	next() // no repo at all

	got, err := d.ProjectReposFor(ctx, ids)
	require.NoError(t, err)
	require.Len(t, got, len(ids))
	st.rows.AssertNumberOfCalls(t, "ForProjects", 1)
	st.routes.AssertNumberOfCalls(t, "ListRoutes", 1)
	for _, id := range ids {
		want, err := d.ProjectRepo(ctx, id)
		require.NoError(t, err)
		assert.Equal(t, want, got[id], id.Hex())
	}
	assert.Equal(t, "acme/app", got[one])
	assert.Equal(t, "acme/infra", got[withDefault])
	assert.Empty(t, got[several])
	assert.Equal(t, "acme/app", got[andPending], "a pending repo is not counted")
}
