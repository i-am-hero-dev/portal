package vault_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/vault"
)

func TestOnListChange_ARepeatedHeartbeatIsSilent(t *testing.T) {
	s, st := newService(t)
	told := 0
	s.OnListChange(func(owner string) {
		require.Equal(t, "alice", owner)
		told++
	})
	created := expectCreate(st, "alice", "photos")
	_, code, err := s.Create(tenantCtx("alice"), "photos")
	require.NoError(t, err)
	fresh := *created
	beaten := onlineVault("alice", "photos")
	beaten.ID = fresh.ID
	st.EXPECT().Enroll(mock.Anything, vault.HashSecret(code), mock.Anything, mock.Anything).Return(&fresh, nil).Once()
	en, err := s.Enroll(context.Background(), code)
	require.NoError(t, err)

	beat := vault.BeatIn{BaseURL: "https://files.photos.test/", Healthy: true}
	heartbeat := func(stored *vault.Vault) {
		t.Helper()
		st.EXPECT().ByToken(mock.Anything, vault.HashSecret(en.Token)).Return(stored, nil).Once()
		st.EXPECT().SaveBeat(mock.Anything, fresh.ID, "https://files.photos.test", mock.MatchedBy(
			func(hb vault.Heartbeat) bool { return hb.Files == beat.Files })).Return(nil).Once()
		_, err := s.Heartbeat(context.Background(), en.Token, beat)
		require.NoError(t, err)
	}
	heartbeat(&fresh)
	require.Equal(t, 3, told, "created, enrolled, first heartbeat")
	heartbeat(beaten)
	require.Equal(t, 3, told)
	beat.Files = 5
	heartbeat(beaten)
	require.Equal(t, 4, told)

	st.EXPECT().ByName(in("alice"), "photos").Return(beaten, nil).Once()
	st.EXPECT().SetDisabled(in("alice"), fresh.ID, true).Return(nil).Once()
	require.NoError(t, s.SetDisabled(tenantCtx("alice"), "photos", true))
	require.Equal(t, 5, told)
}
