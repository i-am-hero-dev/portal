//go:build night

package runnercli

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testImage = "redis:7-alpine"

func docker(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.CommandContext(context.Background(), "docker", args...).CombinedOutput() //nolint:gosec // arguments of the test
	require.NoError(t, err, string(out))
	return strings.TrimSpace(string(out))
}

// What the command creates in Docker and leaves is gone at the end, also after its time
// limit, and what others created stays. It publishes no port: a rootless Docker
// picks a free one without seeing those that the host uses, and then fails by chance.
func TestTestAttempt_EndRemovesItsContainers(t *testing.T) {
	t.Parallel()
	docker(t, "pull", "-q", testImage)
	other := docker(t, "run", "-d", testImage)
	t.Cleanup(func() { docker(t, "rm", "-f", "-v", other) })
	for name, slow := range map[string]bool{"it ended": false, "the time limit": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a, out := newAttempt(t), newLogEnd(10_000)
			require.NoError(t, a.openDocker(context.Background()))
			mine := func(kind ...string) string {
				return docker(t, append(kind, "-q", "--filter", "label="+testLabel+"="+a.name)...)
			}
			code, _, err := runTestCommand(context.Background(), a, a.root, `set -e
n=t$$
docker network create $n >/dev/null
docker volume create $n >/dev/null
id=$(docker run -d --restart always --network $n -v $n:/x `+testImage+`)
echo hello | docker run --rm -i `+testImage+` sed s/hello/through-stdin/
docker exec $id echo from exec
echo ready`, 5*time.Minute, out)
			require.NoError(t, err)
			require.Zero(t, code, out.String())
			for _, want := range []string{"through-stdin", "from exec", "ready"} {
				assert.Contains(t, out.String(), want)
			}
			require.NotEmpty(t, mine("ps", "-a"), out.String())
			if slow { // a command of its own: how long Docker takes above is not known
				_, stopped, err := runTestCommand(context.Background(), a, a.root, "sleep 300", time.Second, out)
				require.NoError(t, err)
				require.True(t, stopped)
				require.NotEmpty(t, mine("ps", "-a"), "only the end of the attempt removes them")
			}
			require.NoError(t, a.endWithin(context.Background(), time.Minute))
			assert.Empty(t, mine("ps", "-a"))
			assert.Empty(t, mine("network", "ls"))
			assert.Empty(t, mine("volume", "ls"))
			assert.NoDirExists(t, a.root)
			assert.Equal(t, "true", docker(t, "inspect", "-f", "{{.State.Running}}", other), "not of this job")
		})
	}
}
