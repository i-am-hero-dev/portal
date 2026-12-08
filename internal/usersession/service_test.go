package usersession_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/usersession"
	"iamhero.dev/pkg/tenant"
)

func TestList_NewestFirstOnlyLiveOnlyOwn(t *testing.T) {
	e := newEnv(t)
	e.login(t, "")
	e.now = e.now.Add(time.Hour)
	e.login(t, "?areas=Work")
	e.now = e.now.Add(time.Minute)
	_, err := e.svc.Register(context.Background(), usersession.Registration{UserID: "u2", Label: "x", Method: "google"})
	require.NoError(t, err)

	rows, err := e.svc.List(tenantCtx("u1"))
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.Equal(t, []string{"Work"}, rows[0].Areas, "newest first")

	e.now = e.now.Add(usersession.DefaultLifetime)
	rows, err = e.svc.List(tenantCtx("u1"))
	require.NoError(t, err)
	require.Empty(t, rows, "expired sessions are not listed")
}

func tenantCtx(id string) context.Context { return tenant.Set(context.Background(), id) }
