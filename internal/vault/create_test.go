package vault_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/vault"
	"iamhero.dev/pkg/errx"
)

func TestCreate_NameRulesAndUniquePerTenant(t *testing.T) {
	s, st := newService(t)
	ctxA := tenantCtx("tA")
	_, _, err := s.Create(ctxA, "bad name")
	require.True(t, kindOf(err) == errx.KindValidation)

	named := func(tenantID string) interface{} {
		return mock.MatchedBy(func(v *vault.Vault) bool { return v.TenantID == tenantID && v.Name == "notes" })
	}
	created := expectCreate(st, "tA", "notes")
	made, _, err := s.Create(ctxA, "notes")
	require.NoError(t, err)
	require.Equal(t, created.ID, made.ID)

	st.EXPECT().Insert(in("tA"), named("tA")).Return(errx.Conflict("taken")).Once()
	_, _, err = s.Create(ctxA, "notes")
	require.True(t, kindOf(err) == errx.KindConflict)

	expectCreate(st, "tB", "notes")
	_, _, err = s.Create(tenantCtx("tB"), "notes")
	require.NoError(t, err, "same name in another tenant is fine")

	st.EXPECT().List(in("tA")).RunAndReturn(func(context.Context) ([]*vault.Vault, error) {
		return []*vault.Vault{onlineVault("tA", "notes")}, nil
	}).Once()
	list, err := s.List(ctxA)
	require.NoError(t, err)
	require.Len(t, list, 1)
}
