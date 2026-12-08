package model_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runsecret/model"
)

func TestValidName(t *testing.T) {
	good := []string{"A", "STRIPE_TEST_KEY", "K2", "A_", strings.Repeat("A", 64)}
	bad := []string{"", "a", "stripe_key", "1KEY", "_KEY", "KEY-X", "KEY X", "KÉY", strings.Repeat("A", 65), "PATH", "HOME", "LD_PRELOAD", "DYLD_X", "IAMHERO_RUN"}
	for _, n := range good {
		require.Empty(t, model.ValidName(n), n)
	}
	for _, n := range bad {
		require.NotEmpty(t, model.ValidName(n), n)
		require.Error(t, model.CheckName(n), n)
	}
}
