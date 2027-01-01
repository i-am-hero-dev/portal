package ghinstall

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

type everybody struct{}

func (everybody) IsMember(context.Context, string, string) (bool, error) { return true, nil }

// without: a registry in which one person is not a member; err = no answer.
type without struct {
	person string
	err    error
}

func (w without) IsMember(_ context.Context, _, userID string) (bool, error) {
	return userID != w.person && w.err == nil, w.err
}

// The permission a person gave ends with their membership, also where they had
// opened the connection to the others, and before the row is removed.
func TestConnection_OfAPersonWhoLeftIsNobodys(t *testing.T) {
	ctx, project := context.Background(), bson.NewObjectID()
	store := memStore{1: {InstallationID: 1, TenantID: "team", OwnerID: "alice"}}
	down := errors.New("the registry is away")
	uses := map[string]*Use{
		"a member, lent": {TenantID: "team", PersonID: "bob", ProjectID: project},
		"auto-merge":     {TenantID: "team", ProjectID: project},
		"their own":      {TenantID: "team", PersonID: "alice", ProjectID: project},
		"reading rules":  PolicyRead("team"),
	}
	for name, c := range map[string]struct {
		members Members
		want    error
	}{
		"member":    {everybody{}, nil},
		"left":      {without{person: "alice"}, ErrNotBound},
		"no answer": {without{err: down}, down},
	} {
		svc, err := New(store, nil, lends{"team/alice": project}, c.members, zap.NewNop())
		require.NoError(t, err)
		for use, u := range uses {
			require.ErrorIs(t, svc.MayUse(ctx, 1, "acme/app", u), c.want, "%s, %s", name, use)
		}
		shared, err := svc.SharesIssues(ctx, 1, "acme/app", uses["a member, lent"])
		require.Equal(t, c.want == nil, shared, name)
		tenants, terr := svc.Tenants(ctx, 1)
		require.Equal(t, c.want == nil, len(tenants) == 1, name)
		if name == "no answer" {
			require.ErrorIs(t, err, down)
			require.ErrorIs(t, terr, down)
			continue
		}
		require.NoError(t, err)
		require.NoError(t, terr)
	}
}

func TestBind_NotAfterThePersonLeft(t *testing.T) {
	store := memStore{}
	svc, err := New(store, fakeAPI{}, lends{}, without{person: "alice"}, zap.NewNop())
	require.NoError(t, err)
	_, err = svc.Bind(actor.WithPerson(tenant.Set(context.Background(), "team"), "alice"), 200, "alice")
	require.ErrorIs(t, err, ErrNotMember)
	require.Empty(t, store)
}
