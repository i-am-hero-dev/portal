package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/pkg/tenant"
)

func TestOnListChange_CreateUseRevoke(t *testing.T) {
	svc, _ := newSvc(t)
	ctx := tenant.Set(context.Background(), "team")
	told := 0
	svc.OnListChange(func(tid string) {
		require.Equal(t, "team", tid)
		told++
	})
	tok, plain, err := svc.Create(ctx, &apitoken.CreateInput{Name: "laptop", Scopes: []string{"tasks:read"}})
	require.NoError(t, err)
	require.Equal(t, 1, told)
	for range 3 { // the last use is written at most once a minute
		_, err = svc.Authenticate(context.Background(), plain)
		require.NoError(t, err)
	}
	require.Equal(t, 2, told)
	require.NoError(t, svc.Revoke(ctx, tok.ID.Hex()))
	require.Equal(t, 3, told)
	require.Error(t, svc.Revoke(ctx, "nonsense"))
	require.Equal(t, 3, told, "nothing changed")
}
