package ghinstall

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// lends: person → the project where they opened acme/app.
type lends map[string]bson.ObjectID

func (l lends) LendsGitHub(_ context.Context, tenantID, person string, projectID bson.ObjectID, repo string) (bool, error) {
	p, ok := l[tenantID+"/"+person]
	return ok && p == projectID && repo == "acme/app", nil
}

func TestMayUse_OnlyTheOwnersUnlessLentInTheProject(t *testing.T) {
	open, closed := bson.NewObjectID(), bson.NewObjectID()
	store := memStore{
		1: {InstallationID: 1, TenantID: "team", OwnerID: "alice"},
		2: {InstallationID: 2, TenantID: "bob"}, // from before shared tenants
	}
	svc, err := New(store, nil, lends{"team/alice": open, "team/bob": closed}, everybody{}, zap.NewNop())
	require.NoError(t, err)
	for name, c := range map[string]struct {
		id   int64
		use  *Use
		want error
	}{
		"owner":                       {1, &Use{TenantID: "team", PersonID: "alice", ProjectID: closed}, nil},
		"owner, no project":           {1, &Use{TenantID: "team", PersonID: "alice"}, nil},
		"member":                      {1, &Use{TenantID: "team", PersonID: "bob", ProjectID: closed}, ErrNotLent},
		"member, lent project":        {1, &Use{TenantID: "team", PersonID: "bob", ProjectID: open}, nil},
		"member, no project":          {1, &Use{TenantID: "team", PersonID: "bob"}, ErrNotLent},
		"nobody's":                    {1, &Use{TenantID: "team", ProjectID: closed}, ErrNotLent},
		"nobody's, lent project":      {1, &Use{TenantID: "team", ProjectID: open}, nil},
		"reading rules":               {1, PolicyRead("team"), nil},
		"reading rules, other tenant": {1, PolicyRead("bob"), ErrNotBound},
		"owner in another tenant":     {1, &Use{TenantID: "alice", PersonID: "alice"}, ErrNotBound},
		"personal":                    {2, &Use{TenantID: "bob", PersonID: "bob"}, nil},
		"personal, nobody's":          {2, &Use{TenantID: "bob", ProjectID: open}, nil},
		"not bound":                   {3, &Use{TenantID: "team", PersonID: "alice"}, ErrNotBound},
		"no tenant":                   {1, &Use{PersonID: "alice"}, ErrNotBound},
	} {
		t.Run(name, func(t *testing.T) {
			require.ErrorIs(t, svc.MayUse(context.Background(), c.id, "acme/app", c.use), c.want)
		})
	}
	err = svc.MayUse(context.Background(), 1, "acme/payroll", &Use{TenantID: "team", PersonID: "bob", ProjectID: open})
	require.ErrorIs(t, err, ErrNotLent, "another repo that a member added to the lent project")
}

func TestBind_TheConnectionIsThePersons(t *testing.T) {
	store := memStore{}
	svc, err := New(store, fakeAPI{}, lends{}, everybody{}, zap.NewNop())
	require.NoError(t, err)
	bob := actor.WithPerson(tenant.Set(context.Background(), "team"), "bob")
	_, err = svc.Bind(bob, 200, "alice")
	require.NoError(t, err)
	require.Equal(t, "bob", store[200].OwnerID)
	for want, ctx := range map[string]context.Context{
		"acme-org": bob,
		"":         actor.WithPerson(tenant.Set(context.Background(), "team"), "carol"),
	} {
		got, aerr := svc.Accounts(ctx)
		require.NoError(t, aerr)
		require.Equal(t, want, strings.Join(got, ","))
	}
	_, err = svc.Bind(tenant.Set(context.Background(), "dave"), 10000001, "alice")
	require.NoError(t, err)
	got, err := svc.Accounts(tenant.Set(context.Background(), "dave"))
	require.NoError(t, err)
	require.Empty(t, got, "nobody to open it to in a personal tenant")
}

// Who added the repo to the project counts only when it is the connection's
// owner; else their tick for this repo in this project does.
func TestSharesIssues_OnlyWithTheOwnersWord(t *testing.T) {
	open, closed := bson.NewObjectID(), bson.NewObjectID()
	store := memStore{
		1: {InstallationID: 1, TenantID: "team", OwnerID: "alice"},
		2: {InstallationID: 2, TenantID: "team"}, // whose it is was not stored
	}
	svc, err := New(store, nil, lends{"team/alice": open, "team/bob": closed}, everybody{}, zap.NewNop())
	require.NoError(t, err)
	for name, c := range map[string]struct {
		id   int64
		repo string
		use  *Use
		want bool
	}{
		"the owner added it":             {1, "acme/app", &Use{TenantID: "team", PersonID: "alice", ProjectID: closed}, true},
		"a member added it":              {1, "acme/app", &Use{TenantID: "team", PersonID: "bob", ProjectID: closed}, false},
		"a member added it, ticked":      {1, "acme/app", &Use{TenantID: "team", PersonID: "bob", ProjectID: open}, true},
		"another repo is ticked":         {1, "acme/payroll", &Use{TenantID: "team", PersonID: "bob", ProjectID: open}, false},
		"not on record":                  {1, "acme/app", &Use{TenantID: "team", ProjectID: closed}, false},
		"not on record, ticked":          {1, "acme/app", &Use{TenantID: "team", ProjectID: open}, true},
		"the owner in another tenant":    {1, "acme/app", &Use{TenantID: "alice", PersonID: "alice", ProjectID: open}, false},
		"no owner stored, not on record": {2, "acme/app", &Use{TenantID: "team", ProjectID: open}, false},
		"not bound":                      {3, "acme/app", &Use{TenantID: "team", PersonID: "alice", ProjectID: open}, false},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := svc.SharesIssues(context.Background(), c.id, c.repo, c.use)
			require.NoError(t, err)
			require.Equal(t, c.want, got)
		})
	}
}
