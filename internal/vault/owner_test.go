package vault_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/vault"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

// A vault is one person's: in a shared tenant another member cannot list,
// change, re-enroll or open it, and may use the same name for their own.
func TestVault_InASharedTenantIsThePersonsOwn(t *testing.T) {
	s, st := newService(t)
	notes := onlineVault("alice", "notes") // made before the shared tenant
	team := tenantCtx("team")
	alice, bob := actor.WithPerson(team, "alice"), actor.WithOwner(team, "bob")

	st.EXPECT().List(in("alice")).Return([]*vault.Vault{notes}, nil).Once()
	list, err := s.List(alice)
	require.NoError(t, err)
	require.Len(t, list, 1, "their vaults follow the person into the shared tenant")
	st.EXPECT().List(in("bob")).Return(nil, nil).Once()
	list, err = s.List(bob)
	require.NoError(t, err)
	assert.Empty(t, list)

	st.EXPECT().ByName(in("bob"), "notes").Return(nil, vault.ErrNotFound).Times(3)
	_, err = s.NewEnrollCode(bob, "notes")
	assert.Equal(t, 404, errx.HTTPStatus(err))
	assert.Equal(t, 404, errx.HTTPStatus(s.SetDisabled(bob, "notes", true)))
	_, err = s.Mint(bob, "vault:notes/a.md", "DEMO-1", "bob")
	assert.Equal(t, 404, errx.HTTPStatus(err))
	st.EXPECT().ByName(in("alice"), "notes").Return(notes, nil).Once()
	link, err := s.Mint(alice, "vault:notes/a.md", "DEMO-1", "alice")
	require.NoError(t, err)
	assert.Contains(t, link.URL, "https://files.notes.test/f/")

	created := expectCreate(st, "bob", "notes")
	made, _, err := s.Create(bob, "notes")
	require.NoError(t, err)
	assert.Equal(t, "bob", made.TenantID)
	assert.Equal(t, created.ID, made.ID)
	st.EXPECT().List(in("team")).Return(nil, nil).Once()
	list, err = s.List(team)
	require.NoError(t, err)
	assert.Empty(t, list, "nothing is kept under the shared tenant")
}
