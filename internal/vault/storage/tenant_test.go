//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/vault"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

func TestStore_OtherTenantsVaultIsNotFound(t *testing.T) {
	st := newStore(t)
	_, ctxA := tenantOf(t, "a")
	_, ctxB := tenantOf(t, "b")
	v := insert(t, st, ctxA, "notes")

	_, err := st.ByName(ctxB, "notes")
	require.ErrorIs(t, err, vault.ErrNotFound)
	require.ErrorIs(t, st.SetEnrollCode(ctxB, v.ID, "hash", utc.Now()), vault.ErrNotFound)
	require.ErrorIs(t, st.SetDisabled(ctxB, v.ID, true), vault.ErrNotFound)
	_, err = newService(t, st).Mint(ctxB, "vault:notes/a.md", "X-1", "u2")
	assert.Equal(t, 404, errx.HTTPStatus(err))
	got, err := st.ByName(ctxA, "notes")
	require.NoError(t, err)
	assert.False(t, got.Disabled)
	assert.Empty(t, got.EnrollHash)
}

func TestStore_NameUniquePerTenantAndListedByName(t *testing.T) {
	st := newStore(t)
	_, ctxA := tenantOf(t, "a")
	_, ctxB := tenantOf(t, "b")
	insert(t, st, ctxA, "notes")
	s := newService(t, st)
	_, _, err := s.Create(ctxA, "notes")
	assert.Equal(t, 409, errx.HTTPStatus(err))
	insert(t, st, ctxB, "notes") // same name in another tenant is fine
	insert(t, st, ctxA, "archive")

	list, err := st.List(ctxA)
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, []string{"archive", "notes"}, []string{list[0].Name, list[1].Name})
}

func TestVault_InASharedTenantIsThePersonsOwn(t *testing.T) {
	st := newStore(t)
	s := newService(t, st)
	aliceID, aliceOwn := tenantOf(t, "alice")
	bobID, _ := tenantOf(t, "bob")
	_, team := tenantOf(t, "team")
	online(t, s, aliceOwn, "notes")
	alice, bob := actor.WithPerson(team, aliceID), actor.WithOwner(team, bobID)

	list, err := s.List(alice)
	require.NoError(t, err)
	require.Len(t, list, 1)
	list, err = s.List(bob)
	require.NoError(t, err)
	assert.Empty(t, list)
	_, err = s.NewEnrollCode(bob, "notes")
	assert.Equal(t, 404, errx.HTTPStatus(err))
	assert.Equal(t, 404, errx.HTTPStatus(s.SetDisabled(bob, "notes", true)))
	_, err = s.Mint(bob, "vault:notes/a.md", "DEMO-1", bobID)
	assert.Equal(t, 404, errx.HTTPStatus(err))
	link, err := s.Mint(alice, "vault:notes/a.md", "DEMO-1", aliceID)
	require.NoError(t, err)
	assert.Contains(t, link.URL, "https://files.notes.test/f/")

	made, _, err := s.Create(bob, "notes")
	require.NoError(t, err)
	assert.Equal(t, bobID, made.TenantID)
	list, err = s.List(team)
	require.NoError(t, err)
	assert.Empty(t, list, "nothing is kept under the shared tenant")
}
