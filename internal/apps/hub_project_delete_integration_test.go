//go:build integration

package apps

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	"iamhero.dev/internal/project/model"
	projsvc "iamhero.dev/internal/project/service"
	projstore "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/tasktier"
	tierstore "iamhero.dev/internal/tasktier/storage"
	tierwire "iamhero.dev/internal/tasktier/wire"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

type noLimit struct{}

func (noLimit) CheckProjectLimit(context.Context) error { return nil }

// Deleting a project through the project service, wired the way the hub wires
// it, soft-deletes it and removes both tier rows. Another tenant's rows with
// the same project id are left alone.
func TestProjectDelete_RemovesTierRowsThroughTheHubWiring(t *testing.T) {
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_project_delete")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })

	log := zap.NewNop()
	ctx, other := tenant.Set(context.Background(), "u1"), tenant.Set(context.Background(), "u2")
	projects := projstore.NewMongoStorage(ses, log)
	require.NoError(t, projects.EnsureIndexes(ctx))
	psvc, err := projsvc.New(projsvc.Config{Storage: projects, Logger: log, Publisher: event.NewNoopPublisher(log), BillingChecker: noLimit{}})
	require.NoError(t, err)
	tiers, err := tierwire.Build(ctx, ses, nil, log)
	require.NoError(t, err)
	hookProjectDelete(psvc, tiers)

	p := &model.Project{TenantID: "u1", Name: "Doomed", Key: "DOOM"}
	require.NoError(t, projects.Create(ctx, p))
	sets, reads := tierstore.NewSetStorage(ses), tierstore.NewReadStorage(ses)
	for _, tc := range []context.Context{ctx, other} { // the same project id under two tenants
		tid := tenant.Get(tc)
		require.NoError(t, sets.SetGates(tc, p.ID, true))
		require.NoError(t, reads.Put(tc, &tasktier.RepoRead{TenantID: tid, ProjectID: p.ID, Repo: "o/r", HeadSHA: "a1"}))
	}

	require.NoError(t, psvc.Delete(ctx, p.ID.Hex()))

	var raw struct {
		DeletedAt *time.Time `bson:"deletedAt"`
	}
	require.NoError(t, ses.Collection("projects").FindOne(ctx, bson.D{{Key: "_id", Value: p.ID}}).Decode(&raw))
	assert.NotNil(t, raw.DeletedAt, "the project is soft-deleted")
	_, err = sets.Project(ctx, p.ID)
	assert.ErrorIs(t, err, tasktier.ErrNotFound, "task_tier_projects row is gone")
	_, err = reads.Get(ctx, p.ID)
	assert.ErrorIs(t, err, tasktier.ErrNotFound, "task_tier_reads row is gone")
	_, err = sets.Project(other, p.ID)
	assert.NoError(t, err, "the other tenant keeps its row")
	_, err = reads.Get(other, p.ID)
	assert.NoError(t, err)
}
