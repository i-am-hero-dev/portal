package webhook_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/inbox"
	"iamhero.dev/internal/webhook"
	"iamhero.dev/pkg/crypto"
)

func TestNew_RefusesAMissingStore(t *testing.T) {
	keys, err := crypto.NewKeyring("k1", []byte(strings.Repeat("k", 32)), nil)
	require.NoError(t, err)
	var typed *webhook.Storage
	for name, store := range map[string]webhook.Store{"nil": nil, "nil *Storage": typed} {
		_, err := webhook.New(store, keys, &inbox.Service{}, zap.NewNop())
		require.ErrorContains(t, err, "store, inbox and log are required", name)
	}
}
