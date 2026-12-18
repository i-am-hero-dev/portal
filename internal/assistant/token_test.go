package assistant

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/apitoken"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/tenant"
)

type fakeTokens struct{ got *apitoken.CreateInput }

func (f *fakeTokens) Create(_ context.Context, in *apitoken.CreateInput) (*tokenmodel.Token, string, error) {
	f.got = in
	return &tokenmodel.Token{ID: bson.NewObjectID()}, "plain", nil
}
func (f *fakeTokens) Revoke(context.Context, string) error { return nil }

func TestService_MintToken_InheritsAreaScope(t *testing.T) {
	ft := &fakeTokens{}
	s := &Service{tokens: ft}
	ctx := tenant.Set(context.Background(), "u1")

	_, _, err := s.mintToken(ctx)
	require.NoError(t, err)
	assert.Empty(t, ft.got.Areas, "unscoped caller keeps an all-areas token")

	scoped := areascope.With(ctx, &areascope.Scope{Areas: []string{"Work"}})
	_, _, err = s.mintToken(scoped)
	require.NoError(t, err)
	assert.Equal(t, []string{"Work"}, ft.got.Areas)
}
