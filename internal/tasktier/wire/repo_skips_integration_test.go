//go:build integration

package wire

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	agentmodel "iamhero.dev/internal/agentevent/model"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/tasktier/wire/mocks"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/tenant"
)

// Every project that has the repo confirmed either releases it (ListTenant) or
// is named with the reason (Skipped), never neither.
func TestRepoUses_Skipped(t *testing.T) {
	st := newStores(t)
	ctx := tenant.Set(context.Background(), "alice")
	var all []*projectmodel.Project
	add := func(owner, key, def string, repos ...string) *projectmodel.Project {
		p := &projectmodel.Project{ID: bson.NewObjectID(), TenantID: owner, Key: key}
		all = append(all, p)
		of := tenant.Set(context.Background(), owner)
		for _, r := range repos {
			st.addRoute(of, p.ID, "github.com/"+r, "")
		}
		if def != "" {
			st.setDefault(of, p.ID, def)
		}
		return p
	}
	only := add("alice", "ONLY", "", "acme/app")
	several := add("alice", "SEVERAL", "", "acme/app", "acme/infra")
	add("alice", "OTHER", "acme/infra", "acme/app", "acme/infra")
	add("alice", "GONE", "acme/old", "acme/app")
	waits := add("alice", "WAITS", "acme/new", "acme/app")
	st.addRoute(ctx, waits.ID, "github.com/acme/new", agentmodel.RouteStatusPending)
	add("alice", "NONE", "", "acme/site")
	add("bob", "BOBS", "", "acme/app", "acme/infra")

	projects := mocks.NewAllProjects(t)
	projects.EXPECT().ListAllProjects(mock.Anything).Return(all, nil)
	u := NewRepoUsesOver(st.rows, st.routes, projects)
	got, err := u.Skipped(ctx, " Acme/App")
	require.NoError(t, err)
	const several1 = "SEVERAL has several repos and no default: set one in Settings → Runners, run defaults"
	assert.Equal(t, []string{
		"GONE has the default repo acme/old, which is no longer one of its repos: set another in Settings → Runners, run defaults",
		"OTHER releases its default repo acme/infra, not acme/app",
		several1,
		"WAITS has the default repo acme/new, which waits for the owner's confirmation",
	}, got)
	got, err = u.Skipped(ctx, "acme/infra")
	require.NoError(t, err)
	assert.Equal(t, []string{several1}, got, "the marker of its other repo is answered too")

	uses, err := u.ListTenant(ctx)
	require.NoError(t, err)
	for _, x := range uses {
		assert.Equal(t, x.ProjectID == only.ID, x.Repo == "acme/app")
	}

	limited := areascope.With(ctx, &areascope.Scope{ProjectIDs: []bson.ObjectID{several.ID}})
	got, err = u.Skipped(limited, "acme/app")
	require.NoError(t, err)
	assert.Equal(t, []string{several1}, got, "a token limited to areas learns nothing of other projects")
}
