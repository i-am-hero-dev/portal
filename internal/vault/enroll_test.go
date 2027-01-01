package vault_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/vault"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

func TestEnroll_CodeWorksOnceAndReEnrolReplacesToken(t *testing.T) {
	s, st := newService(t)
	v := onlineVault("tA", "notes")
	v.BaseURL = ""
	var tokenHashes []string
	saveToken := func(_ context.Context, _, tokenHash string, _ time.Time) {
		tokenHashes = append(tokenHashes, tokenHash)
	}
	st.EXPECT().Enroll(mock.Anything, vault.HashSecret("CODE"), mock.Anything, mock.Anything).
		Run(saveToken).Return(v, nil).Once()
	first, err := s.Enroll(context.Background(), " CODE\n")
	require.NoError(t, err)

	st.EXPECT().Enroll(mock.Anything, vault.HashSecret("CODE"), mock.Anything, mock.Anything).
		Return(nil, vault.ErrNotFound).Once()
	_, err = s.Enroll(context.Background(), "CODE")
	require.Error(t, err, "code is single use")

	var codeHash string
	st.EXPECT().ByName(in("tA"), "notes").Return(v, nil).Once()
	st.EXPECT().SetEnrollCode(in("tA"), v.ID, mock.Anything, mock.Anything).
		Run(func(_ context.Context, _ bson.ObjectID, hash string, exp time.Time) {
			codeHash = hash
			assert.WithinDuration(t, utc.Now().Add(vault.EnrollTTL), exp, time.Minute)
		}).Return(nil).Once()
	code2, err := s.NewEnrollCode(tenantCtx("tA"), "notes")
	require.NoError(t, err)
	require.Equal(t, vault.HashSecret(code2), codeHash, "only the hash is stored")
	st.EXPECT().Enroll(mock.Anything, codeHash, mock.Anything, mock.Anything).Run(saveToken).Return(v, nil).Once()
	second, err := s.Enroll(context.Background(), code2)
	require.NoError(t, err)
	assert.Equal(t, first.VaultID, second.VaultID)
	require.Equal(t, []string{vault.HashSecret(first.Token), vault.HashSecret(second.Token)}, tokenHashes)

	st.EXPECT().ByToken(mock.Anything, vault.HashSecret(first.Token)).Return(nil, vault.ErrNotFound).Once()
	_, err = s.Heartbeat(context.Background(), first.Token, vault.BeatIn{BaseURL: "https://x.test"})
	require.True(t, kindOf(err) == errx.KindUnauthorized, "old token stops working: %v", err)
	st.EXPECT().ByToken(mock.Anything, vault.HashSecret(second.Token)).Return(v, nil).Once()
	st.EXPECT().SaveBeat(mock.Anything, v.ID, "https://x.test", mock.Anything).Return(nil).Once()
	_, err = s.Heartbeat(context.Background(), second.Token, vault.BeatIn{BaseURL: "https://x.test"})
	require.NoError(t, err)
}

// The service sends the hash of the code and the current time, and reports a refusal as not found.
// That an expired code is refused is the store's condition, checked in storage.
func TestEnroll_ExpiredCode(t *testing.T) {
	s, st := newService(t)
	now := mock.MatchedBy(func(at time.Time) bool { return utc.Now().Sub(at).Abs() < time.Minute })
	st.EXPECT().Enroll(mock.Anything, vault.HashSecret("CODE"), mock.Anything, now).Return(nil, vault.ErrNotFound).Once()
	_, err := s.Enroll(context.Background(), "CODE")
	require.True(t, kindOf(err) == errx.KindNotFound)
}
