//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/contexts"
	"iamhero.dev/internal/seed/migrations"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// TestGate_AgentNeedsExistingContext_PersonRegistersOne: the owner's tag is
// stored, and the migration registers the plain tags in use.
func TestGate_AgentNeedsExistingContext_PersonRegistersOne(t *testing.T) {
	ses, svc, ctx := setup(t)
	_, err := svc.Create(ctx, "computer", "work at a computer with the dev tools")
	require.NoError(t, err)
	g := contexts.Gate{Contexts: svc}
	person := actor.Set(tenant.Set(context.Background(), "t1"), actor.Actor{ID: "t1", Type: actor.TypeUser})
	require.NoError(t, g.CheckTag(person, &taskmodel.Task{Title: "clean the disk"}, taskmodel.TagPair{Key: "disk"}))
	ok, err := svc.Exists(ctx, "disk")
	require.NoError(t, err)
	assert.True(t, ok, "the owner's tag registers the context")

	// Migration: plain tags in use become contexts, needing a description.
	_, err = ses.Collection("tasks").InsertOne(ctx, bson.D{{Key: "tenantID", Value: "t1"}, {Key: "tags", Value: bson.A{
		bson.D{{Key: "key", Value: "gpu-box"}}, bson.D{{Key: "key", Value: "repo"}, {Key: "value", Value: "a/b"}}, bson.D{{Key: "key", Value: "computer"}},
	}}})
	require.NoError(t, err)
	m := migrations.Contexts(ses)
	require.NoError(t, m.Up(ctx))
	require.NoError(t, m.Up(ctx), "re-run is a no-op")
	r, err := svc.Rank(ctx, "")
	require.NoError(t, err)
	names := map[string]bool{}
	for _, c := range r {
		names[c.Name] = c.NeedsDescription
	}
	assert.Equal(t, map[string]bool{"computer": false, "disk": true, "gpu-box": true}, names)

	// create_context fills in a context that had no description.
	c, err := svc.Create(ctx, "gpu-box", "the home GPU server for local models")
	require.NoError(t, err)
	assert.Equal(t, "the home GPU server for local models", c.Description)
	stored, err := contexts.NewStore(ses.Collection(contexts.Collection)).Find(ctx, "gpu-box")
	require.NoError(t, err)
	assert.False(t, stored.NeedsDescription)
}
