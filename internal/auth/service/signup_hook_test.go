package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/auth"
	"iamhero.dev/internal/auth/model"
	"iamhero.dev/pkg/errx"
)

// A new user is stored with the sign-up details from the context and
// announced once; a user who already exists signs in without a notice.
func TestFindOrCreateUserByEmail_AnnouncesOnlyNewUsers(t *testing.T) {
	store := &mockStorage{}
	svc := newTestService(t, store, nil)
	var announced []*model.User
	svc.SetSignupHook(func(_ context.Context, u *model.User) error {
		announced = append(announced, u)
		return nil
	})
	ctx := auth.WithSignup(context.Background(), &model.Signup{IP: "203.0.113.7", Country: "UA", UTMSource: "x"})

	store.On("FindByEmail", mock.Anything, "new@example.com").Return(nil, errx.NotFound("user not found")).Once()
	store.On("Create", mock.Anything, mock.Anything).Return(nil).Once()
	store.On("SetTenantID", mock.Anything, mock.Anything, mock.Anything).Return(nil).Once()
	u, err := svc.FindOrCreateByEmail(ctx, "new@example.com")
	require.NoError(t, err)
	require.Len(t, announced, 1)
	require.Equal(t, &model.Signup{Provider: "email", IP: "203.0.113.7", Country: "UA", UTMSource: "x"}, u.Signup)

	store.On("FindByEmail", mock.Anything, "old@example.com").Return(&model.User{Email: "old@example.com"}, nil).Once()
	_, err = svc.FindOrCreateByEmail(ctx, "old@example.com")
	require.NoError(t, err)
	require.Len(t, announced, 1, "signing in again is no news")
}

// A failing notice never fails the sign-in.
func TestFindOrCreateUserByEmail_HookErrorStillSignsIn(t *testing.T) {
	store := &mockStorage{}
	svc := newTestService(t, store, nil)
	svc.SetSignupHook(func(context.Context, *model.User) error { return errx.Validation("temporal down") })
	store.On("FindByEmail", mock.Anything, "a@example.com").Return(nil, errx.NotFound("user not found"))
	store.On("Create", mock.Anything, mock.Anything).Return(nil)
	store.On("SetTenantID", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	_, err := svc.FindOrCreateByEmail(context.Background(), "a@example.com")
	require.NoError(t, err)
}
