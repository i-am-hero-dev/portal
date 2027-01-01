package runnercli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/pkg/utc"
)

// The sweep removes only what this runner's own runs left behind. Another
// runner's containers on the same machine have the same prefixes and stay, as
// do other people's (buildkit, another project's sandbox).
func TestSweepUnowned_RemovesOnlyThisRunnersRuns(t *testing.T) {
	// The other run was made in the same second as mine.
	const mine, other = "6b15b5ac120000000000afab", "6b15b5ac120000000000afac"
	const oldRunner = "6b15b5ac990000000000afab"
	var calls []string
	run := func(_ context.Context, name string, args ...string) (string, error) {
		c := name + " " + strings.Join(args, " ")
		calls = append(calls, c)
		switch {
		case strings.HasPrefix(c, "container ls -a"):
			return `[{"id":"buildkit","configuration":{"labels":{}}},
				{"id":"iamhero-verify-` + mine + `-0a1b2c3d4e5f","configuration":{"labels":{}}},
				{"id":"iamhero-verify-` + other + `-0a1b2c3d4e5f","configuration":{"labels":{}}},
				{"id":"cag-mine","configuration":{"labels":{"cag.sandbox":"iamhero-` + mine + `"}}},
				{"id":"cag-other-runner","configuration":{"labels":{"cag.sandbox":"iamhero-` + other + `"}}},
				{"id":"cag-short-name","configuration":{"labels":{"cag.sandbox":"iamhero-6b15b5ac9900"}}},
				{"id":"cag-other","configuration":{"labels":{"cag.sandbox":"kt-gw"}}}]`, nil
		case strings.HasPrefix(c, "container network ls"):
			return `[{"id":"default","configuration":{"labels":{}}},{"id":"cag-net-x","configuration":{"labels":{"cag.sandbox":"iamhero-` + mine + `"}}}]`, nil
		case strings.HasPrefix(c, "docker ps") && strings.Contains(c, "name=^iamhero-check-"):
			return "iamhero-check-" + mine + "-app\niamhero-check-" + other + "-app\niamhero-check-itest-1\nnot-iamhero-check-" + mine + "\n", nil
		case strings.HasPrefix(c, "docker ps") && strings.Contains(c, "name=^iamhero-verify-"):
			return "iamhero-verify-" + mine + "-9f8e7d6c5b4a\niamhero-verify-9f8e7d6c5b4a\n", nil
		case strings.HasPrefix(c, "docker network ls"):
			return "", errors.New("docker is not running")
		case strings.HasPrefix(c, "docker volume ls") && strings.Contains(c, "name=^iamhero-check-"):
			return "iamhero-check-" + mine + "-qa_data\niamhero-check-" + other + "-qa_data\n", nil
		}
		return "", nil
	}
	got := sweepUnowned(context.Background(), run, zap.NewNop(), []string{mine, oldRunner}, nil)
	require.Equal(t, []string{
		"container iamhero-verify-" + mine + "-0a1b2c3d4e5f",
		"container cag-mine",
		"container cag-short-name",
		"container network cag-net-x",
		"docker iamhero-check-" + mine + "-app",
		"docker volume iamhero-check-" + mine + "-qa_data",
		"docker iamhero-verify-" + mine + "-9f8e7d6c5b4a",
	}, got)
	require.Contains(t, calls, "docker rm -f -v iamhero-check-"+mine+"-app", "with the volumes that have no name")

	calls = nil
	require.Empty(t, sweepUnowned(context.Background(), run, zap.NewNop(), nil, nil))
	require.Empty(t, calls, "a new runner has nothing to look for")
}

func TestOwnRuns_WrittenDownAndForgotten(t *testing.T) {
	data, now := t.TempDir(), utc.Now()
	runs, err := ownRuns(data, now)
	require.NoError(t, err)
	require.Empty(t, runs, "a runner that had no run yet")

	const fresh, old = "6b15b5ac120000000000afab", "6a15b5ac120000000000afab"
	require.NoError(t, markOwnRun(data, fresh))
	require.NoError(t, markOwnRun(data, old))
	require.Error(t, markOwnRun(data, "../"+fresh))
	past := now.Add(-ownRunKeep - time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(ownRunsDir(data), old), past, past))
	runs, err = ownRuns(data, now)
	require.NoError(t, err)
	require.Equal(t, []string{fresh}, runs)
	require.NoFileExists(t, filepath.Join(ownRunsDir(data), old))

	require.True(t, ofRuns(runs, verifyVMName(fresh), ""), "the name of a verify box tells its run")
	require.False(t, ofRuns(runs, verifyVMName(old), ""))
}
