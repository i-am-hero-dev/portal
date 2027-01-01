//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// Removing the routes of a project takes every member's folder in it and the
// repos that wait for the owner, and frees its repo. Other projects and tenants
// keep theirs.
func TestDeleteProjectRoutes(t *testing.T) {
	const repo = "github.com/acme/demo"
	store := storage.NewMongoStorage(dockermongo.OwnDatabase(t))
	alice, other := tenant.Set(context.Background(), "team"), tenant.Set(context.Background(), "u2")
	require.NoError(t, store.EnsureIndexes(alice))
	bob := actor.WithOwner(alice, "bob")
	doomed, next, foreign := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	add := func(ctx context.Context, project bson.ObjectID, kind, pattern, status string) error {
		r, err := model.NewRoute(kind, pattern)
		require.NoError(t, err)
		r.ID, r.ProjectID, r.Status = bson.NewObjectID(), project, status
		return store.InsertRoute(ctx, r)
	}
	require.NoError(t, add(alice, doomed, model.RouteGitRemote, repo, ""))
	require.NoError(t, add(alice, doomed, model.RouteCwdPrefix, "/work/alice/demo", ""))
	require.NoError(t, add(bob, doomed, model.RouteCwdPrefix, "/work/bob/demo", ""))
	require.NoError(t, add(alice, doomed, model.RouteGitRemote, "github.com/acme/proposed", model.RouteStatusPending))
	require.NoError(t, add(alice, next, model.RouteCwdPrefix, "/work/alice/next", ""))
	require.NoError(t, add(other, foreign, model.RouteGitRemote, repo, ""))
	require.ErrorIs(t, add(alice, next, model.RouteGitRemote, repo, ""), agentevent.ErrRouteExists)

	n, err := store.DeleteProjectRoutes(alice, doomed)
	require.NoError(t, err)
	assert.EqualValues(t, 4, n)
	require.NoError(t, add(alice, next, model.RouteGitRemote, repo, ""), "the repo is free")
	patterns := func(ctx context.Context) (out []string) {
		list, err := store.ListRoutes(ctx)
		require.NoError(t, err)
		for i := range list {
			out = append(out, list[i].Pattern)
		}
		return out
	}
	assert.ElementsMatch(t, []string{"/work/alice/next", repo}, patterns(alice))
	assert.Equal(t, []string{repo}, patterns(bob), "a member's folder in the deleted project is gone too")
	assert.Equal(t, []string{repo}, patterns(other))
}

// The person on record is the one who added or confirmed the repo, and only
// signed in without an area limit: a key does not speak for them.
func TestRoutes_WhoAddedARepo(t *testing.T) {
	store := storage.NewMongoStorage(dockermongo.OwnDatabase(t))
	ctx := tenant.Set(context.Background(), "team")
	project := bson.NewObjectID()
	alice, bob := actor.WithPerson(ctx, "alice"), actor.WithPerson(ctx, "bob")
	limited := areascope.With(alice, &areascope.Scope{Areas: []string{"Work"}})
	n := 0
	add := func(by context.Context, status string) *model.Route {
		t.Helper()
		n++
		r, err := model.NewRoute(model.RouteGitRemote, "github.com/acme/r"+string(rune('a'+n)))
		require.NoError(t, err)
		r.ID, r.ProjectID, r.Status = bson.NewObjectID(), project, status
		require.NoError(t, store.InsertRoute(by, r))
		return r
	}
	confirmed := func(r *model.Route, by context.Context) string {
		t.Helper()
		got, err := store.ConfirmRoute(by, project, r.ID)
		require.NoError(t, err)
		return got.AddedBy
	}
	assert.Equal(t, "alice", add(alice, "").AddedBy)
	assert.Empty(t, add(limited, "").AddedBy, "a sign-in with an area limit")
	proposed := add(actor.WithOwner(ctx, "alice"), model.RouteStatusPending)
	assert.Empty(t, proposed.AddedBy, "an agent proposed it")
	assert.Equal(t, "alice", confirmed(proposed, alice))
	assert.Equal(t, "bob", confirmed(add(alice, model.RouteStatusPending), bob))
}
