package service_test

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	tagmocks "iamhero.dev/internal/runner/tags/mocks"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// ownRunners lists the machine of the person behind the request.
func ownRunners(t *testing.T, machines map[string]*model.Runner) *svcmocks.OwnRunners {
	t.Helper()
	m := svcmocks.NewOwnRunners(t)
	m.EXPECT().List(mock.Anything).RunAndReturn(func(ctx context.Context) ([]*model.Runner, error) {
		return []*model.Runner{machines[actor.Owner(ctx)]}, nil
	}).Maybe()
	return m
}

// The defaults of a shared project are shared, except the machine: each member
// has their own, does not see another's and does not change it by saving.
func TestRunDefaults_SharedProjectKeepsEveryonesMachine(t *testing.T) {
	book := newDefaultBook(t)
	rs := map[string]*model.Runner{"alice": {ID: bson.NewObjectID()}, "bob": {ID: bson.NewObjectID()}}
	demo := &projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO"}
	d := service.NewRunDefaults(book.store, oneProject(t, demo), nil, ownRunners(t, rs))
	as := func(who string) context.Context {
		return actor.WithOwner(tenant.Set(context.Background(), "team"), who)
	}
	machine := func(who string) *bson.ObjectID {
		t.Helper()
		row, gerr := d.ForProject(as(who), demo.ID)
		require.NoError(t, gerr)
		require.NotNil(t, row)
		list, lerr := d.List(as(who))
		require.NoError(t, lerr)
		if row.RunnerID == nil {
			require.Empty(t, list, "a row with only another member's machine is not listed")
		} else {
			require.Len(t, list, 1)
			require.Equal(t, row.RunnerID, list[0].RunnerID)
		}
		require.Empty(t, row.Members, "the others' own parts do not leave the service")
		return row.RunnerID
	}

	require.NoError(t, d.Set(as("alice"), &service.DefaultsInput{ProjectKey: "DEMO", RunnerID: rs["alice"].ID.Hex()}))
	require.Nil(t, machine("bob"))
	require.Error(t, d.Set(as("bob"), &service.DefaultsInput{ProjectKey: "DEMO", RunnerID: rs["alice"].ID.Hex()}), "not bob's machine")

	require.NoError(t, d.Set(as("bob"), &service.DefaultsInput{ProjectKey: "DEMO"}), "all empty, but alice's choice stays")
	require.Equal(t, rs["alice"].ID, *machine("alice"))
	require.NoError(t, d.Set(as("bob"), &service.DefaultsInput{ProjectKey: "DEMO", Mode: "", RunnerID: rs["bob"].ID.Hex()}))
	require.Equal(t, rs["alice"].ID, *machine("alice"))
	require.Equal(t, rs["bob"].ID, *machine("bob"))
	require.NoError(t, d.Set(as("alice"), &service.DefaultsInput{ProjectKey: "DEMO"}))
	require.Nil(t, machine("alice"))
	require.Equal(t, rs["bob"].ID, *machine("bob"))
}

// Opening one's GitHub connection is each member's own choice, repo by repo,
// and only a signed-in person makes it.
func TestRunDefaults_LendReposIsTheOwnersChoice(t *testing.T) {
	book := newDefaultBook(t)
	demo := &projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO"}
	d := service.NewRunDefaults(book.store, oneProject(t, demo), nil, ownRunners(t, nil))
	d.SetRepoRoutes(demoRepos(t, "acme/app", "acme/payroll"))
	as := func(who string) context.Context {
		return actor.WithPerson(tenant.Set(context.Background(), "team"), who)
	}
	// lends is what the storage's LendsGitHub reads of the row.
	lends := func(who string, project bson.ObjectID, repo string) bool {
		row := book.rows[project]
		return row != nil && slices.Contains(row.For(who).LendRepos, repo)
	}
	set := func(ctx context.Context, mode string, repos ...string) error {
		return d.Set(ctx, &service.DefaultsInput{ProjectKey: "DEMO", Mode: mode, LendRepos: repos})
	}
	require.False(t, lends("alice", demo.ID, "acme/app"), "no row")

	token := actor.WithOwner(tenant.Set(context.Background(), "team"), "alice")
	require.ErrorIs(t, set(token, "", "acme/app"), service.ErrLendPerson)
	require.ErrorContains(t, set(as("alice"), "", "acme/other"), "not a repo of this project")
	require.False(t, lends("alice", demo.ID, "acme/app"))

	require.NoError(t, set(as("alice"), "", "Acme/App"))
	require.True(t, lends("alice", demo.ID, "acme/app"), "stored in lower case")
	require.False(t, lends("alice", demo.ID, "acme/payroll"), "only the ticked repo")
	require.False(t, lends("bob", demo.ID, "acme/app"))
	require.NoError(t, set(token, "auto", "acme/app"), "left on, other defaults saved")
	require.ErrorIs(t, set(token, "auto", "acme/app", "acme/payroll"), service.ErrLendPerson)

	require.NoError(t, set(as("bob"), "auto"))
	require.True(t, lends("alice", demo.ID, "acme/app"), "bob's save does not touch it")
	row, err := d.ForProject(as("bob"), demo.ID)
	require.NoError(t, err)
	require.Empty(t, row.LendRepos, "bob sees his own choice")
	require.NoError(t, set(token, ""), "anyone who may save takes it back")
	require.False(t, lends("alice", demo.ID, "acme/app"))
}

// demoRepos are the repos of the project.
func demoRepos(t *testing.T, repos ...string) *tagmocks.RouteLister {
	t.Helper()
	out := &agentevent.RouteList{}
	for _, repo := range repos {
		out.Routes = append(out.Routes, eventmodel.Route{Kind: eventmodel.RouteGitRemote, Pattern: "github.com/" + repo})
	}
	m := tagmocks.NewRouteLister(t)
	m.EXPECT().ListRoutes(mock.Anything, mock.Anything).Return(out, nil)
	return m
}
