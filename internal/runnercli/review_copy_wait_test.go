package runnercli

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// limitedRepos are two repos that only a token reaches: while the hub refuses one, the
// source is moved away, so that a copy without a token fails as that of a private repo does.
type limitedRepos struct {
	*Workspace
	refuse func(call int) string // the Retry-After of a refusal, "" = the token is given
	calls  []time.Time
}

func newLimitedRepos(t *testing.T) *limitedRepos {
	t.Helper()
	at := t.TempDir()
	for _, name := range []string{"one", "two"} {
		run(t, at, "clone", "--quiet", "--bare", gitRepo(t), filepath.Join(at, "acme", name+".git"))
	}
	l := &limitedRepos{Workspace: &Workspace{Cfg: &Config{DataDir: t.TempDir(), github: at + "/"}}}
	l.Tokens = func(_ context.Context, _, repo string) (string, error) {
		l.calls = append(l.calls, utc.Now())
		dir := filepath.Join(at, repo+".git")
		after := l.refuse(len(l.calls))
		if after == "" {
			if _, err := os.Stat(dir + ".away"); err == nil {
				require.NoError(t, os.Rename(dir+".away", dir))
			}
			return "token", nil
		}
		require.NoError(t, os.Rename(dir, dir+".away"))
		return "", &HubError{Path: "/token", Status: http.StatusTooManyRequests, RetryAfter: after, Message: "Too many requests"}
	}
	return l
}

func reviewOfBoth() *proto.Run { return &proto.Run{ID: "r", Repos: []string{"acme/one", "acme/two"}} }

// A refused repo is copied again after the named time, not earlier, and none is left out.
func TestCloneForReview_ARateLimitLeavesNoRepoOut(t *testing.T) {
	for name, tc := range map[string]struct {
		refused int
		after   string
		wait    time.Duration
	}{
		"the first repo":                 {1, "30", 30 * time.Second},
		"the second repo":                {2, "30", 30 * time.Second},
		"a longer time than others wait": {2, "420", 7 * time.Minute},
		"a refusal that names no time":   {2, "soon", refusedFor},
	} {
		t.Run(name, func(t *testing.T) {
			repos := newLimitedRepos(t)
			repos.refuse = func(call int) string {
				if call == tc.refused {
					return tc.after
				}
				return ""
			}
			synctest.Test(t, func(t *testing.T) {
				r := reviewOfBoth()
				scratch := t.TempDir()
				require.NoError(t, repos.cloneForReview(t.Context(), r, scratch, &rateWait{log: zap.NewNop()}))
				assert.Empty(t, r.NotCloned)
				assert.DirExists(t, filepath.Join(scratch, "acme__one", ".git"))
				assert.DirExists(t, filepath.Join(scratch, "acme__two", ".git"))
				require.Len(t, repos.calls, 3)
				assert.Equal(t, tc.wait, repos.calls[tc.refused].Sub(repos.calls[tc.refused-1]))
			})
		})
	}
}

// Ten minutes of refusals end the run: no review without the repo, and no second launch.
func TestCloneForReview_ALastingRateLimitEndsTheRun(t *testing.T) {
	repos := newLimitedRepos(t)
	repos.refuse = func(call int) string {
		if call == 1 {
			return ""
		}
		repos.refuse = func(int) string { return "" }
		return "3600"
	}
	synctest.Test(t, func(t *testing.T) {
		r := reviewOfBoth()
		began := utc.Now()
		err := repos.cloneForReview(t.Context(), r, t.TempDir(), &rateWait{log: zap.NewNop()})
		require.ErrorContains(t, err, "rate limit kept repo acme/two away for 10 minutes")
		assert.Equal(t, keptAway, utc.Now().Sub(began))
		assert.False(t, canLaunchAgain(notFilled(err)))
		assert.Empty(t, r.NotCloned)
		assert.Len(t, repos.calls, 2, "nothing is asked before the named time")
	})
}

// A run that is stopped while it waits copies nothing more.
func TestCloneForReview_AStopEndsTheWait(t *testing.T) {
	repos := newLimitedRepos(t)
	repos.refuse = func(int) string { return "300" }
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(time.Second, cancel)
		began := utc.Now()
		err := repos.cloneForReview(ctx, reviewOfBoth(), t.TempDir(), &rateWait{log: zap.NewNop()})
		require.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, time.Second, utc.Now().Sub(began))
		assert.Len(t, repos.calls, 1)
	})
}
