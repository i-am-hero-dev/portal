package runnercli

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMaskValues_OnlySecretNamedEnvAndTheExtras(t *testing.T) {
	got := maskValues([]string{"CLAUDE_CONFIG_DIR=/tmp/x", "GIT_AUTHOR_NAME=iamhero agent", "MY_API_KEY=abc123456", "DB_PASSWORD=pw123456", "NOEQUALS"}, "mcp-token-value")
	require.ElementsMatch(t, []string{"mcp-token-value", "abc123456", "pw123456"}, got)
}
