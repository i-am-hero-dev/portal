package vault_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
)

// e2eSession starts its own Mongo: the external test package cannot share
// the internal package's TestMain container.
func e2eSession(t *testing.T) *mg.Session {
	t.Helper()
	dockertool.SkipIfUnavailable(t)
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_vault_e2e")
	require.NoError(t, ses.Connect(context.Background()))
	return ses
}
