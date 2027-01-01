package apps

import (
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/auth/mailjob"
)

func TestMagicLinkDelivery_NeverFallsBackToSMTP(t *testing.T) {
	sender, available := magicLinkDelivery(nil, false)
	require.Nil(t, sender)
	require.False(t, available)

	sender, available = magicLinkDelivery(new(mailjob.Sender), false)
	require.NotNil(t, sender)
	require.True(t, available)

	sender, available = magicLinkDelivery(nil, true)
	require.Nil(t, sender)
	require.True(t, available)
}
