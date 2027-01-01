package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// The newest release has no binary for Macs: they get the last one that has.
func TestUpdates_APlatformThatIsBehind(t *testing.T) {
	u := newTestUpdates(t, &releases{manifest: `{"version":"ccccccc","files":{"linux/amd64":{"key":"c"}},"previous":[` + testManifest + `]}`})
	ctx := context.Background()
	for name, version := range map[string]string{"darwin/arm64": "bbbbbbb", "linux/amd64": "ccccccc"} {
		require.Equal(t, version, u.For(ctx, name, "aaaaaaa").Version, name)
		require.Equal(t, version, u.Latest(ctx, name).Version, name)
		require.Nil(t, u.For(ctx, name, version), name)
	}
}
