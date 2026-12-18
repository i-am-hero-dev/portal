package runnercli

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// The sweep removes only the runner's own VMs, networks and check
// containers; other people's (buildkit, another project's sandbox) stay.
func TestSweepLeftovers_RemovesOnlyOurs(t *testing.T) {
	var calls []string
	run := func(_ context.Context, name string, args ...string) (string, error) {
		c := name + " " + strings.Join(args, " ")
		calls = append(calls, c)
		switch {
		case strings.HasPrefix(c, "container ls -a"):
			return `[{"id":"buildkit","configuration":{"labels":{}}},
				{"id":"iamhero-verify-0a1b2c3d4e5f","configuration":{"labels":{}}},
				{"id":"cag-6b15b5ac12c4c695c7edafab","configuration":{"labels":{"cag.sandbox":"iamhero-6b15b5ac12c4"}}},
				{"id":"cag-other","configuration":{"labels":{"cag.sandbox":"kt-gw"}}}]`, nil
		case strings.HasPrefix(c, "container network ls"):
			return `[{"id":"default","configuration":{"labels":{}}},{"id":"cag-net-x","configuration":{"labels":{"cag.sandbox":"iamhero-6b15b5ac12c4"}}}]`, nil
		case strings.HasPrefix(c, "docker ps") && strings.Contains(c, "name=^iamhero-check-"):
			return "iamhero-check-run1-app\nnot-iamhero-check-x\n", nil
		case strings.HasPrefix(c, "docker ps") && strings.Contains(c, "name=^iamhero-verify-"):
			return "iamhero-verify-9f8e7d6c5b4a\n", nil
		case strings.HasPrefix(c, "docker network ls"):
			return "", errors.New("docker is not running")
		}
		return "", nil
	}
	got := SweepLeftovers(context.Background(), run, zap.NewNop())
	require.Equal(t, []string{
		"container iamhero-verify-0a1b2c3d4e5f",
		"container cag-6b15b5ac12c4c695c7edafab",
		"container network cag-net-x",
		"docker iamhero-check-run1-app",
		"docker iamhero-verify-9f8e7d6c5b4a",
	}, got, "a verify container left by a crash is removed too")
	for _, c := range calls {
		require.NotContains(t, c, "rm -f buildkit")
		require.NotContains(t, c, "cag-other")
	}
}
