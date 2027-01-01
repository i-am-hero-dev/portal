//go:build night

package runnercli

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/testfiles"
)

// lateGit is a git that hangs in some of its checkouts, by their number in $LATE, and in
// the command that a file "late" in its folder names.
const lateGit = `#!/bin/sh
case " $* " in *" checkout "*)
  echo >>"%[1]s"
  n=$(wc -l <"%[1]s" | tr -d ' ')
  case " $LATE " in *" $n "*) exec sleep 60 ;; esac ;;
esac
if [ -f late ] && read -r late <late; then
  case " $* " in *" $late"*) exec sleep 60 ;; esac
fi
exec "%[2]s" "$@"
`

func hangingGit(t *testing.T, late string) {
	t.Helper()
	git, err := exec.LookPath("git")
	require.NoError(t, err)
	bin := t.TempDir()
	testfiles.WriteProgram(t, filepath.Join(bin, "git"), fmt.Appendf(nil, lateGit, filepath.Join(bin, "checkouts"), git))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("LATE", late)
}

// A launch makes two checkouts: of the default branch in the new clone, and of the commit.
func TestLaunchHosted_ALateCheckout(t *testing.T) {
	const limit = 3 * time.Second // also for the git calls that do not hang
	for name, c := range map[string]struct {
		late   string
		starts int32
		reason string
	}{
		"the first time only":       {"1", 1, "cancelled before first turn"},
		"both times":                {"1 2", 0, "could not copy acme/shop: check out acme/shop: git checkout stopped after 3s"},
		"both times, of the commit": {"2 4", 0, "git checkout stopped after 3s"},
	} {
		t.Run(name, func(t *testing.T) {
			fakeEngine(t)
			repo := gitRepo(t)
			sha := run(t, repo, "rev-parse", "HEAD")
			hangingGit(t, c.late)
			var starts atomic.Int32
			var reason string
			p, cfg, r := lifecyclePool(t, func(rep *proto.Report) (proto.ReportReply, int) {
				switch rep.State {
				case model.RunRunning: // far enough for this test
					starts.Add(1)
					return proto.ReportReply{State: rep.State, Cancel: true}, http.StatusOK
				case model.RunExited, model.RunCleaned:
					reason += rep.Error
				}
				return proto.ReportReply{State: rep.State}, http.StatusOK
			})
			cfg.Repos = map[string]string{"acme/shop": repo}
			r.Repos, r.ReviewTasks, r.ReviewModel = []string{"acme/shop"}, []string{"DEMO-1"}, "claude-sonnet-5-6"
			r.ReviewCommit, r.EndpointKey = sha, "test-key-1"
			l := Loop{keepers: p, Hub: p.hub, Cfg: cfg, Log: zap.NewNop(), HubURL: "https://example.com", Beat: time.Second, again: time.Millisecond, copyTime: limit}
			l.launchHosted(t.Context(), r)
			assert.Equal(t, c.starts, starts.Load(), "sessions that started")
			assert.Contains(t, reason, c.reason)
			assert.LessOrEqual(t, len(reason), 300, "the hub gets no more")
			assert.NotContains(t, reason, "is in no repo")
		})
	}
}

// Only a repo that answered lacks the commit. The copies were made, the lookup went wrong.
func TestFindCommit_ALookupThatFailedIsNoAnswer(t *testing.T) {
	const noRepo = "is in no repo of the project"
	unknown := strings.Repeat("a", 40)
	hangingGit(t, "")
	var lookups sync.WaitGroup
	for name, c := range map[string]struct {
		late   string // the git command that hangs
		sha    string // empty: a commit that the repo has
		origin string // instead of the real one
		want   string
	}{
		"the search by hash":           {late: "rev-parse --disambiguate", want: "git rev-parse stopped after 2s"},
		"the kind of the object":       {late: "cat-file -t", want: "git cat-file stopped after 2s"},
		"the question to origin":       {late: "fetch", sha: unknown, want: "git fetch stopped after 2s"},
		"a look here, origin lacks it": {late: "cat-file -e", sha: unknown, want: "git cat-file stopped after 2s"},
		"no origin at that address":    {sha: unknown, origin: "/nowhere/shop.git", want: "does not appear to be a git repository"},
		"everybody answered":           {sha: unknown, want: noRepo},
		"a short hash":                 {sha: unknown[:9], want: "give the full hash"},
	} {
		_, checkout := github(t)
		if c.sha == "" {
			c.sha = run(t, checkout, "rev-parse", "HEAD")
		}
		if c.origin != "" {
			run(t, checkout, "remote", "set-url", "origin", c.origin)
		}
		if c.late != "" {
			require.NoError(t, os.WriteFile(filepath.Join(checkout, "late"), []byte(c.late+"\n"), 0o600))
		}
		w := &Workspace{Cfg: &Config{DataDir: t.TempDir(), Repos: map[string]string{"acme/shop": checkout}}}
		lookups.Go(func() { // together: most wait for the end of their time
			ctx := context.WithValue(t.Context(), gitTimeKey{}, 2*time.Second)
			_, _, err := w.findCommit(ctx, &proto.Run{ID: "r", ReviewCommit: c.sha, Repos: []string{"acme/shop"}})
			if !assert.Error(t, err, name) {
				return
			}
			said := trimReason(notFilled(err).Error())
			assert.Contains(t, said, c.want, name)
			assert.Equal(t, c.want == noRepo || len(c.sha) < 40, strings.Contains(said, noRepo), "%s: %s", name, said)
			assert.True(t, canLaunchAgain(notFilled(err)), name)
		})
	}
	lookups.Wait()
}
