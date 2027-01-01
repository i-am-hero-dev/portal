package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/pkg/tenant"
)

// A repo that leaves a project takes everybody's tick for it along and nothing
// else; a row that held only that goes.
func TestRunDefaults_RepoLeavesTakesTheTicksAlong(t *testing.T) {
	book := newDefaultBook(t)
	d := service.NewRunDefaults(book.store, nil, nil, nil)
	ctx := tenant.Set(context.Background(), "team")
	mixed, only := bson.NewObjectID(), bson.NewObjectID()
	put := func(id bson.ObjectID, members map[string]model.OwnDefaults) {
		book.rows[id] = &model.RunDefault{TenantID: "team", ProjectID: id, ProjectKey: "DEMO", Members: members, Rev: bson.NewObjectID()}
	}
	put(mixed, map[string]model.OwnDefaults{
		"alice": {Danger: true, LendRepos: []string{"acme/app", "acme/web"}}, "bob": {LendRepos: []string{"acme/app"}}, "carol": {Danger: true},
	})
	put(only, map[string]model.OwnDefaults{"alice": {LendRepos: []string{"acme/app"}}})
	before := deepCopy(t, book.rows[mixed])

	require.NoError(t, d.RepoLeaves(ctx, mixed, "github.com/acme/other"))
	require.NoError(t, d.RepoLeaves(ctx, mixed, "gitlab.com/acme/app"))
	require.Equal(t, before, deepCopy(t, book.rows[mixed]), "nobody ticked that one, and the repo of the same name on GitHub stays")

	require.NoError(t, d.RepoLeaves(ctx, mixed, "github.com/Acme/App"))
	got := book.rows[mixed]
	require.Equal(t, []string{"acme/web"}, got.Members["alice"].LendRepos)
	require.True(t, got.Members["alice"].Danger)
	require.Empty(t, got.Members["bob"].LendRepos)
	require.True(t, got.Members["carol"].Danger)
	require.NotEqual(t, before.Rev, got.Rev, "a save made on the older row starts again")
	require.Contains(t, book.rows[only].For("alice").LendRepos, "acme/app", "another project keeps its tick")

	require.NoError(t, d.RepoLeaves(ctx, only, "github.com/acme/app"))
	require.NoError(t, d.RepoLeaves(ctx, only, "github.com/acme/app"), "no row left")
	require.Len(t, book.rows, 1)
}
