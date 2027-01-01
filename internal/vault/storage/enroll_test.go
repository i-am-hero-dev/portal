//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/vault"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

func TestEnroll_CodeWorksOnceAndReEnrolReplacesToken(t *testing.T) {
	st := newStore(t)
	s := newService(t, st)
	_, ctx := tenantOf(t, "a")
	made, code, err := s.Create(ctx, "notes")
	require.NoError(t, err)
	first, err := s.Enroll(context.Background(), code)
	require.NoError(t, err)
	assert.Equal(t, made.ID.Hex(), first.VaultID)
	_, err = s.Heartbeat(context.Background(), first.Token, vault.BeatIn{BaseURL: "https://files.notes.test"})
	require.NoError(t, err)
	_, err = s.Enroll(context.Background(), code)
	require.Error(t, err, "code is single use")

	code2, err := s.NewEnrollCode(ctx, "notes")
	require.NoError(t, err)
	second, err := s.Enroll(context.Background(), code2)
	require.NoError(t, err)
	assert.Equal(t, first.VaultID, second.VaultID)
	v, err := st.ByName(ctx, "notes")
	require.NoError(t, err)
	assert.Empty(t, v.BaseURL, "the next heartbeat pins the URL anew")
	assert.Empty(t, v.EnrollHash)

	_, err = s.Heartbeat(context.Background(), first.Token, vault.BeatIn{BaseURL: "https://x.test"})
	assert.Equal(t, 401, errx.HTTPStatus(err), "old token stops working: %v", err)
	_, err = s.Heartbeat(context.Background(), second.Token, vault.BeatIn{BaseURL: "https://x.test"})
	require.NoError(t, err)
}

func TestEnroll_ExpiredCode(t *testing.T) {
	st := newStore(t)
	_, ctx := tenantOf(t, "a")
	v := insert(t, st, ctx, "notes")
	require.NoError(t, st.SetEnrollCode(ctx, v.ID, t.Name()+"-code", utc.Now().Add(-1)))
	_, err := st.Enroll(context.Background(), t.Name()+"-code", t.Name()+"-token", utc.Now())
	require.ErrorIs(t, err, vault.ErrNotFound)
}

func TestStore_DisabledVaultRefusesCodeAndToken(t *testing.T) {
	st := newStore(t)
	_, ctx := tenantOf(t, "a")
	v := insert(t, st, ctx, "notes")
	code, token := t.Name()+"-code", t.Name()+"-token"
	exp := utc.Now().Add(vault.EnrollTTL)
	require.NoError(t, st.SetEnrollCode(ctx, v.ID, code, exp))
	_, err := st.Enroll(context.Background(), code, token, utc.Now())
	require.NoError(t, err)
	require.NoError(t, st.SetEnrollCode(ctx, v.ID, code, exp))
	require.NoError(t, st.SetDisabled(ctx, v.ID, true))

	_, err = st.ByToken(context.Background(), token)
	require.ErrorIs(t, err, vault.ErrNotFound)
	_, err = st.Enroll(context.Background(), code, token+"2", utc.Now())
	require.ErrorIs(t, err, vault.ErrNotFound)
}

func TestMint_DisabledVaultIsRefused(t *testing.T) {
	st := newStore(t)
	s := newService(t, st)
	_, ctx := tenantOf(t, "a")
	online(t, s, ctx, "notes")
	require.NoError(t, s.SetDisabled(ctx, "notes", true))

	v, err := st.ByName(ctx, "notes")
	require.NoError(t, err)
	assert.True(t, v.Disabled)
	_, err = s.Mint(ctx, "vault:notes/a.md", "X-1", "u")
	assert.Equal(t, 409, errx.HTTPStatus(err))
}

func TestStore_SaveBeatIsReadBackByToken(t *testing.T) {
	st := newStore(t)
	_, ctx := tenantOf(t, "a")
	v := insert(t, st, ctx, "notes")
	code, token := t.Name()+"-code", t.Name()+"-token"
	require.NoError(t, st.SetEnrollCode(ctx, v.ID, code, utc.Now().Add(vault.EnrollTTL)))
	_, err := st.Enroll(context.Background(), code, token, utc.Now())
	require.NoError(t, err)
	hb := vault.Heartbeat{At: utc.Now(), Version: "v1", Healthy: true, Files: 295}
	require.NoError(t, st.SaveBeat(context.Background(), v.ID, "https://files.notes.test", hb))

	got, err := st.ByToken(context.Background(), token)
	require.NoError(t, err)
	assert.Equal(t, "https://files.notes.test", got.BaseURL)
	require.NotNil(t, got.Beat)
	assert.Equal(t, "v1", got.Beat.Version)
	assert.Equal(t, 295, got.Beat.Files)
	assert.True(t, got.Online(utc.Now()))
}
