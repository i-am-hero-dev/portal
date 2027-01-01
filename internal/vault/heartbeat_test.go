package vault_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/vault"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

func TestHeartbeat_UpdatesStatusAndReturnsKeys(t *testing.T) {
	s, st := newService(t)
	v := onlineVault("tA", "notes")
	token := "ihv_source"
	st.EXPECT().ByToken(mock.Anything, vault.HashSecret(token)).Return(v, nil).Twice()
	var saved vault.Heartbeat
	st.EXPECT().SaveBeat(mock.Anything, v.ID, "https://files.notes.test", mock.Anything).
		Run(func(_ context.Context, _ bson.ObjectID, _ string, hb vault.Heartbeat) { saved = hb }).
		Return(nil).Once()

	out, err := s.Heartbeat(context.Background(), token,
		vault.BeatIn{BaseURL: "https://files.notes.test", Version: "v1", Healthy: true, Files: 295})
	require.NoError(t, err)
	assert.Len(t, out.Keys, 2, "active and previous key")
	assert.Equal(t, "notes", out.Name)
	assert.True(t, (&vault.Vault{Beat: &saved}).Online(utc.Now()))
	assert.Equal(t, 295, saved.Files)
	assert.Equal(t, "v1", saved.Version)

	_, err = s.Heartbeat(context.Background(), token, vault.BeatIn{BaseURL: "http://f.test"})
	require.True(t, kindOf(err) == errx.KindValidation, "plain http base URL refused")
	_, err = s.Heartbeat(context.Background(), "ihr_agenttoken", vault.BeatIn{BaseURL: "https://f.test"})
	require.True(t, kindOf(err) == errx.KindUnauthorized, "an API token is not a source token")
}

func TestHeartbeat_BaseURLPinnedUntilReEnrol(t *testing.T) {
	s, st := newService(t)
	v := onlineVault("tA", "notes") // pinned to https://files.notes.test
	st.EXPECT().ByToken(mock.Anything, vault.HashSecret("ihv_one")).Return(v, nil).Twice()
	_, err := s.Heartbeat(context.Background(), "ihv_one", vault.BeatIn{BaseURL: "https://evil.example"})
	require.Equal(t, errx.KindConflict, kindOf(err), "a stolen token cannot move the links")
	st.EXPECT().SaveBeat(mock.Anything, v.ID, "https://files.notes.test", mock.Anything).Return(nil).Once()
	_, err = s.Heartbeat(context.Background(), "ihv_one", vault.BeatIn{BaseURL: "https://files.notes.test/"})
	require.NoError(t, err, "same URL, trailing slash ignored")

	// Enrolling clears the stored URL (checked in storage).
	enrolled := *v
	enrolled.BaseURL = ""
	st.EXPECT().ByName(in("tA"), "notes").Return(v, nil).Once()
	st.EXPECT().SetEnrollCode(in("tA"), v.ID, mock.Anything, mock.Anything).Return(nil).Once()
	code, err := s.NewEnrollCode(tenantCtx("tA"), "notes")
	require.NoError(t, err)
	st.EXPECT().Enroll(mock.Anything, vault.HashSecret(code), mock.Anything, mock.Anything).Return(&enrolled, nil).Once()
	en2, err := s.Enroll(context.Background(), code)
	require.NoError(t, err)
	st.EXPECT().ByToken(mock.Anything, vault.HashSecret(en2.Token)).Return(&enrolled, nil).Once()
	st.EXPECT().SaveBeat(mock.Anything, v.ID, "https://files.moved.example", mock.Anything).Return(nil).Once()
	_, err = s.Heartbeat(context.Background(), en2.Token, vault.BeatIn{BaseURL: "https://files.moved.example"})
	require.NoError(t, err, "after re-enroll the next heartbeat pins the new URL")
}
