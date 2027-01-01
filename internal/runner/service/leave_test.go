package service

import (
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
)

func TestAuthenticate_MachineOfAPersonWhoLeft(t *testing.T) {
	nobody := svcmocks.NewMembers(t)
	nobody.EXPECT().IsMember(mock.Anything, "team", "bob").Return(false, nil)
	works := func(r *model.Runner, m Members) error {
		runners := mocks.NewStorage(t)
		runners.EXPECT().FindActiveByHash(mock.Anything, hashOf(tokenPrefix+"x")).Return(r, nil)
		s := &Service{cfg: Config{Storage: runners, Log: zap.NewNop()}, members: m}
		_, err := s.Authenticate(t.Context(), tokenPrefix+"x")
		return err
	}
	shared := &model.Runner{TenantID: "team", OwnerID: "bob"}
	require.ErrorIs(t, works(shared, nobody), runner.ErrInvalidToken)
	require.NoError(t, works(shared, nil))
	require.NoError(t, works(&model.Runner{TenantID: "bob", OwnerID: "bob"}, nobody))
	require.NoError(t, works(&model.Runner{TenantID: "bob"}, nobody), "paired before shared tenants")
}
