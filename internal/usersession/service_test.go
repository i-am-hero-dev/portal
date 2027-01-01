package usersession_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/usersession"
)

// Which rows are live, own and newest is the storage's answer (usersession/storage); the service
// asks for the caller's tenant at its own clock.
func TestList_NewestFirstOnlyLiveOnlyOwn(t *testing.T) {
	e := newEnv(t)
	_, first := e.login(t, "")
	e.now = e.now.Add(time.Hour)
	_, second := e.login(t, "?areas=Work")
	e.now = e.now.Add(time.Minute)
	e.store.EXPECT().Create(mock.Anything, mock.MatchedBy(func(s *usersession.Session) bool { return s.TenantID == "u2" })).Return(nil).Once()
	_, err := e.svc.Register(context.Background(), usersession.Registration{UserID: "u2", Label: "x", Method: "google"})
	require.NoError(t, err)

	e.store.EXPECT().ListByTenant(inTenant("u1"), e.now).Return([]*usersession.Session{second, first}, nil).Once()
	rows, err := e.svc.List(tenantCtx("u1"))
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.Equal(t, []string{"Work"}, rows[0].Areas, "newest first")

	e.now = e.now.Add(usersession.DefaultLifetime)
	e.store.EXPECT().ListByTenant(inTenant("u1"), e.now).Return(nil, nil).Once()
	rows, err = e.svc.List(tenantCtx("u1"))
	require.NoError(t, err)
	require.Empty(t, rows, "expired sessions are not listed")
}
