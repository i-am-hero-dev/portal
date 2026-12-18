package push

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var t0 = time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)

func newStore(t *testing.T) *Store {
	t.Helper()
	return OpenStore(filepath.Join(t.TempDir(), "push-grants.json"))
}

func TestStore_CodeIsExchangedOnceForATokenBoundToItsFolder(t *testing.T) {
	s := newStore(t)
	code, err := s.NewCode("work", t0)
	require.NoError(t, err)

	token, target, err := s.Exchange(code, t0.Add(time.Minute))
	require.NoError(t, err)
	assert.Equal(t, "work", target)
	assert.True(t, strings.HasPrefix(token, TokenPrefix))
	got, ok := s.Target(token)
	assert.True(t, ok)
	assert.Equal(t, "work", got)

	_, _, err = s.Exchange(code, t0.Add(2*time.Minute))
	require.ErrorIs(t, err, ErrBadCode, "a code works once")
}

func TestStore_ExpiredAndUnknownCodesAreRefusedAlike(t *testing.T) {
	s := newStore(t)
	code, err := s.NewCode("work", t0)
	require.NoError(t, err)
	_, _, err = s.Exchange(code, t0.Add(CodeTTL+time.Second))
	require.ErrorIs(t, err, ErrBadCode)
	_, _, err = s.Exchange("nope", t0)
	require.ErrorIs(t, err, ErrBadCode)
}

func TestStore_OnlyHashesAreOnDisk(t *testing.T) {
	s := newStore(t)
	code, err := s.NewCode("work", t0)
	require.NoError(t, err)
	token, _, err := s.Exchange(code, t0)
	require.NoError(t, err)
	raw, err := os.ReadFile(s.path)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), token)
	assert.NotContains(t, string(raw), code)
	st, err := os.Stat(s.path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), st.Mode().Perm())
}

func TestStore_PairingAgainReplacesTheOldToken(t *testing.T) {
	s := newStore(t)
	c1, _ := s.NewCode("work", t0)
	old, _, err := s.Exchange(c1, t0)
	require.NoError(t, err)

	c2, err := s.NewCode("work", t0)
	require.NoError(t, err)
	_, ok := s.Target(old)
	assert.True(t, ok, "the paired machine keeps working until the new code is used")
	fresh, _, err := s.Exchange(c2, t0)
	require.NoError(t, err)
	_, ok = s.Target(old)
	assert.False(t, ok)
	_, ok = s.Target(fresh)
	assert.True(t, ok)
}

func TestStore_RevokeStopsTheToken(t *testing.T) {
	s := newStore(t)
	code, _ := s.NewCode("work", t0)
	token, _, err := s.Exchange(code, t0)
	require.NoError(t, err)
	require.NoError(t, s.Revoke("work"))
	_, ok := s.Target(token)
	assert.False(t, ok)
	require.Error(t, s.Revoke("work"), "nothing left to revoke")
}

func TestStore_TargetNames(t *testing.T) {
	s := newStore(t)
	for _, bad := range []string{"", ".hidden", "a/b", "../x", "a b", "-x", ".trash", strings.Repeat("a", 65)} {
		_, err := s.NewCode(bad, t0)
		require.Error(t, err, bad)
	}
	_, err := s.NewCode("work-laptop.v2", t0)
	require.NoError(t, err)
	_, ok := s.Target("")
	assert.False(t, ok)
}
