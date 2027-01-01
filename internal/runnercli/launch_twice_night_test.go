//go:build night

package runnercli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/testfiles"
)

// overlapGit is a git whose copy of a repo is killed when another copy is running, as
// on a loaded machine where copies made together run out of their time.
const overlapGit = `#!/bin/sh
case " $* " in
*" clone "*|*" checkout "*)
  mkdir "%[1]s" 2>/dev/null || kill -9 $$
  sleep 0.05
  "%[2]s" "$@"
  code=$?
  rmdir "%[1]s"
  exit $code ;;
esac
exec "%[2]s" "$@"
`

func TestReviewFolder_FourAtOnce(t *testing.T) {
	repo := gitRepo(t)
	shas := make([]string, 0, 4)
	for n := range 4 {
		run(t, repo, "-c", "user.name=alice", "-c", "user.email=alice@example.com", "commit", "--quiet", "--allow-empty", "-m", fmt.Sprint(n))
		shas = append(shas, run(t, repo, "rev-parse", "HEAD"))
	}
	git, err := exec.LookPath("git")
	require.NoError(t, err)
	bin := t.TempDir()
	testfiles.WriteProgram(t, filepath.Join(bin, "git"), fmt.Appendf(nil, overlapGit, filepath.Join(bin, "busy"), git))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))

	l := &Loop{Hub: (&fakeHub{}).mock(t), Cfg: &Config{DataDir: t.TempDir(), Repos: map[string]string{"acme/shop": repo}}, Log: zap.NewNop(), Beat: time.Minute}
	dirs, errs := make([]string, 4), make([]error, 4)
	var wg sync.WaitGroup
	for n, sha := range shas {
		wg.Go(func() {
			dirs[n], errs[n] = l.hostedFolder(t.Context(), &proto.Run{
				ID: bson.NewObjectID().Hex(), TaskKey: "DEMO-1", Repos: []string{"acme/shop"}, ReviewTasks: []string{"DEMO-1"}, ReviewCommit: sha, ReviewModel: "claude-sonnet-5-6",
			})
		})
	}
	wg.Wait()
	for n, sha := range shas {
		require.NoError(t, errs[n])
		require.Equal(t, sha, run(t, filepath.Join(dirs[n], "acme__shop"), "rev-parse", "HEAD"))
	}
}

// A repo that could not be copied is named before those that lack the commit.
func TestFillReview_NamesTheRepoItCouldNotCopy(t *testing.T) {
	l := &Loop{Hub: (&fakeHub{}).mock(t), Cfg: &Config{DataDir: t.TempDir(), Repos: map[string]string{"acme/shop": filepath.Join(t.TempDir(), "gone"), "acme/tools": gitRepo(t)}}, Log: zap.NewNop(), Beat: time.Minute}
	r := &proto.Run{ID: "r", TaskKey: "DEMO-1", Repos: []string{"acme/shop", "acme/tools"}, ReviewTasks: []string{"DEMO-1"}, ReviewCommit: "0123456789012345678901234567890123456789"}
	err := l.fillReview(t.Context(), r, t.TempDir())
	require.ErrorIs(t, err, errNotFilled)
	require.True(t, canLaunchAgain(err))
	require.Contains(t, trimReason(err.Error()), "could not copy acme/shop: ")
	require.NotContains(t, err.Error(), "is in no repo")

	r = &proto.Run{ID: "r", TaskKey: "DEMO-1", Repos: []string{"acme/tools"}, ReviewTasks: []string{"DEMO-1"}, ReviewCommit: "HEAD"}
	require.False(t, canLaunchAgain(l.fillReview(t.Context(), r, t.TempDir())), "it is no commit the next time either")
}
