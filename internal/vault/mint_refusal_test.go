package vault_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/vault"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

func TestMint_RefusesOfflineDisabledAndBadPaths(t *testing.T) {
	s, st := newService(t)
	ctx := tenantCtx("tA")

	never := expectCreate(st, "tA", "never")
	_, _, err := s.Create(ctx, "never")
	require.NoError(t, err)
	st.EXPECT().ByName(in("tA"), "never").Return(never, nil).Once()
	_, err = s.Mint(ctx, "vault:never/a.md", "X-1", "u")
	require.ErrorContains(t, err, "never come online")

	old := onlineVault("tA", "old")
	old.Beat.At = utc.Now().Add(-12 * vault.OnlineWindow)
	st.EXPECT().ByName(in("tA"), "old").Return(old, nil).Once()
	_, err = s.Mint(ctx, "vault:old/a.md", "X-1", "u")
	require.ErrorContains(t, err, "vault old is offline, last seen 36 min ago")

	off := onlineVault("tA", "off")
	st.EXPECT().ByName(in("tA"), "off").Return(off, nil).Twice()
	st.EXPECT().SetDisabled(in("tA"), off.ID, true).Return(nil).Once()
	require.NoError(t, s.SetDisabled(ctx, "off", true))
	off.Disabled = true
	_, err = s.Mint(ctx, "vault:off/a.md", "X-1", "u")
	require.ErrorContains(t, err, "disabled")

	for _, ref := range []string{"notes/a.md", "vault:off", "vault:off/../x", "vault:off//etc/passwd", "vault:off/.env", "vault:../a"} {
		_, err = s.Mint(ctx, ref, "X-1", "u")
		require.True(t, kindOf(err) == errx.KindValidation, "%s: %v", ref, err)
	}
}
