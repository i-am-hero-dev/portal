package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/apitoken/service"
	"iamhero.dev/internal/apitoken/testutil"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// people is who belongs to "team".
type people struct {
	in  map[string]bool
	err error
}

func (p *people) IsMember(_ context.Context, _, userID string) (bool, error) {
	return p.in[userID], p.err
}

// A key stops at the moment the membership ends, before anybody revokes it; the
// person's key to their personal tenant goes on.
func TestAuthenticate_OnlyWhileTheMakerIsAMember(t *testing.T) {
	svc, err := service.New(testutil.NewMemStore(), zap.NewNop())
	require.NoError(t, err)
	p := &people{in: map[string]bool{"bob": true}}
	svc.SetMembers(p)
	key := func(tenantID string) string {
		ctx := actor.WithOwner(tenant.Set(t.Context(), tenantID), "bob")
		_, plain, cerr := svc.Create(ctx, &apitoken.CreateInput{Name: "k", Scopes: []string{model.ScopeTasksRead}, ActorType: "agent"})
		require.NoError(t, cerr)
		return plain
	}
	team, own := key("team"), key("bob")
	works := func(plain string) error { _, aerr := svc.Authenticate(t.Context(), plain); return aerr }
	require.NoError(t, works(team))
	require.NoError(t, works(own))

	p.in["bob"] = false
	require.ErrorIs(t, works(team), apitoken.ErrInvalidToken)
	require.NoError(t, works(own))

	p.in["bob"], p.err = true, errors.New("the registry is away")
	require.ErrorIs(t, works(team), apitoken.ErrInvalidToken, "no answer is a no")
	require.NoError(t, works(own))
}
