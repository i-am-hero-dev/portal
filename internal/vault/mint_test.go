package vault_test

import (
	"crypto/ed25519"
	"encoding/base64"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/vault"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
	"iamhero.dev/pkg/vaultlink"
)

func pubKeys(t *testing.T, keys *vault.Keyring) map[string]ed25519.PublicKey {
	t.Helper()
	out := map[string]ed25519.PublicKey{}
	for kid, b := range keys.Public() {
		raw, err := base64.StdEncoding.DecodeString(b)
		require.NoError(t, err)
		out[kid] = raw
	}
	return out
}

func TestMint_VerifiesAtTheVaultsProxyOnly(t *testing.T) {
	s, st := newService(t)
	a := onlineVault("tA", "notes")
	st.EXPECT().ByName(in("tA"), "notes").Return(a, nil).Once()

	link, err := s.Mint(tenantCtx("tA"), "vault:notes/проєкти/my note.md", "HERO-1", "u1")
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(link.URL, "https://files.notes.test/f/"), link.URL)
	tok, err := url.PathUnescape(strings.TrimPrefix(link.URL, "https://files.notes.test/f/"))
	require.NoError(t, err)

	pub := pubKeys(t, testKeyring(t))
	c, err := vaultlink.Verify(tok, pub, a.ID.Hex(), utc.Now())
	require.NoError(t, err)
	assert.Equal(t, "k2", c.Kid, "first key signs")
	assert.Equal(t, "проєкти/my note.md", c.Path)
	assert.Equal(t, "HERO-1", c.Task)

	_, err = vaultlink.Verify(tok, pub, bson.NewObjectID().Hex(), utc.Now())
	require.ErrorIs(t, err, vaultlink.ErrAudience, "another user's proxy refuses it")
}

func TestMint_OtherTenantsVaultIsNotFound(t *testing.T) {
	s, st := newService(t)
	st.EXPECT().ByName(in("tB"), "notes").Return(nil, vault.ErrNotFound).Once()
	_, err := s.Mint(tenantCtx("tB"), "vault:notes/a.md", "X-1", "u2")
	require.True(t, kindOf(err) == errx.KindNotFound, "got %v", err)
}

func TestMint_RefusedForAreaLimitedCallers(t *testing.T) {
	s, _ := newService(t)
	ctx := areascope.With(tenantCtx("tA"), &areascope.Scope{Areas: []string{"Work"}})
	_, err := s.Mint(ctx, "vault:notes/a.md", "X-1", "u")
	require.Equal(t, errx.KindForbidden, kindOf(err), "got %v", err)
}
