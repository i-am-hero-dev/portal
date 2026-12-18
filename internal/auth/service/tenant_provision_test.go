package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/auth"
	"iamhero.dev/internal/auth/model"
	"iamhero.dev/pkg/errx"
)

// fakeTenants records the users it was asked to make a personal tenant for.
type fakeTenants struct {
	ids []string
	err error
}

func (f *fakeTenants) EnsurePersonal(_ context.Context, id string) error {
	f.ids = append(f.ids, id)
	return f.err
}

var _ auth.TenantProvisioner = (*fakeTenants)(nil)

// giveID is what the real storage does on Create: the user gets an id.
func giveID(args mock.Arguments) { args.Get(1).(*model.User).ID = bson.NewObjectID() }

// A user made by e-mail sign-in gets their personal tenant, once; a user who
// already exists does not trigger it.
func TestFindOrCreateByEmail_MakesPersonalTenantOnlyForNewUsers(t *testing.T) {
	store := &mockStorage{}
	svc := newTestService(t, store, nil)
	tn := &fakeTenants{}
	svc.SetTenants(tn)

	store.On("FindByEmail", mock.Anything, "new@example.com").Return(nil, errx.NotFound("user not found")).Once()
	store.On("Create", mock.Anything, mock.Anything).Run(giveID).Return(nil).Once()
	store.On("SetTenantID", mock.Anything, mock.Anything, mock.Anything).Return(nil).Once()
	u, err := svc.FindOrCreateByEmail(context.Background(), "new@example.com")
	require.NoError(t, err)
	assert.Equal(t, []string{u.IDHex()}, tn.ids, "the tenant is made for the new user's own id")

	store.On("FindByEmail", mock.Anything, "old@example.com").Return(&model.User{Email: "old@example.com"}, nil).Once()
	_, err = svc.FindOrCreateByEmail(context.Background(), "old@example.com")
	require.NoError(t, err)
	assert.Len(t, tn.ids, 1, "signing in again makes nothing")
}

// A provider sign-up gets it too, and a failing registry never fails the
// sign-in (the call is idempotent and is repeated by whoever needs the tenant).
func TestCreateNewUser_MakesPersonalTenant_FailureStillSignsIn(t *testing.T) {
	store := &mockStorage{}
	svc := newTestService(t, store, nil)
	tn := &fakeTenants{err: errx.Validation("mongo down")}
	svc.SetTenants(tn)
	store.On("Create", mock.Anything, mock.Anything).Run(giveID).Return(nil)
	store.On("SetTenantID", mock.Anything, mock.Anything, mock.Anything).Return(nil)

	u, err := svc.createNewUser(context.Background(), "github",
		&auth.ProviderUserInfo{ExternalID: "1", Email: "a@example.com", EmailVerified: true},
		&auth.ProviderTokenPair{AccessToken: "a", RefreshToken: "r"})
	require.NoError(t, err)
	assert.Equal(t, []string{u.IDHex()}, tn.ids)
}

// Without a provisioner (tools, unit tests) nothing is made and nothing breaks.
func TestFindOrCreateByEmail_NoProvisioner(t *testing.T) {
	store := &mockStorage{}
	svc := newTestService(t, store, nil)
	store.On("FindByEmail", mock.Anything, "n@example.com").Return(nil, errx.NotFound("user not found"))
	store.On("Create", mock.Anything, mock.Anything).Return(nil)
	store.On("SetTenantID", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	_, err := svc.FindOrCreateByEmail(context.Background(), "n@example.com")
	require.NoError(t, err)
}
