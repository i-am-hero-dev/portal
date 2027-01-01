//go:build night

package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"iamhero.dev/internal/runner/proto"
)

func TestHostedCopy_StartsAtTheNewestDefaultCommit(t *testing.T) {
	e := newCopyEnv(t)
	_, first := e.starts("DEMO-1")
	require.Equal(t, e.onGitHub("main"), run(t, first, "rev-parse", "HEAD"))

	newest := e.commit(e.other, "later.txt")
	run(t, e.other, "push", "-q", "origin", "main")
	_, second := e.starts("DEMO-2")
	require.Equal(t, newest, run(t, second, "rev-parse", "HEAD"))
	require.Equal(t, "hero/DEMO-2", run(t, second, "branch", "--show-current"))
}

// The owner's own checkout is behind GitHub; the session is not.
func TestHostedCopy_FromACheckoutThatIsBehind(t *testing.T) {
	e := newCopyEnv(t)
	checkout := filepath.Join(t.TempDir(), "portal")
	run(t, t.TempDir(), "clone", "-q", e.github, checkout)
	e.cfg.Repos = map[string]string{"alice/portal": checkout}
	was := run(t, checkout, "rev-parse", "HEAD")
	newest := e.commit(e.other, "later.txt")
	run(t, e.other, "push", "-q", "origin", "main")
	_, folder := e.starts("DEMO-1")
	require.Equal(t, newest, run(t, folder, "rev-parse", "HEAD"))
	require.Equal(t, was, run(t, checkout, "rev-parse", "HEAD"), "the checkout itself is not moved")
}

func TestHostedCopy_TwoSessionsDoNotMeet(t *testing.T) {
	e := newCopyEnv(t)
	_, a := e.starts("DEMO-1")
	_, b := e.starts("DEMO-2")
	inA, inB := e.commit(a, "a.txt"), e.commit(b, "b.txt")
	require.NoFileExists(t, filepath.Join(a, "b.txt"))
	require.NoFileExists(t, filepath.Join(b, "a.txt"))
	require.Error(t, gitFails(a, "cat-file", "-e", inB))
	require.Error(t, gitFails(b, "cat-file", "-e", inA))
	require.Equal(t, inA, run(t, a, "rev-parse", "HEAD"))
	require.Equal(t, inB, run(t, b, "rev-parse", "HEAD"))
}

func gitFails(dir string, args ...string) error {
	_, err := Git(context.Background(), dir, args...)
	return err
}

func TestHostedCopy_DeliveredThenRemoved(t *testing.T) {
	e := newCopyEnv(t)
	r, folder := e.starts("DEMO-1")
	id := e.session(r, folder)
	sha := e.commit(folder, "work.txt")
	require.Empty(t, e.pool.closeWork(t.Context(), r.ID, true))
	e.ends(r, id, true)

	require.Equal(t, sha, e.onGitHub("hero/DEMO-1"))
	require.Equal(t, []proto.Delivery{{Repo: "alice/portal", Branch: "hero/DEMO-1", By: "app:iamhero", PRURL: "https://github.com/alice/portal/pull/7", PRNumber: 7}}, e.deliveries)
	require.Equal(t, 1, e.handovers)
	require.NoDirExists(t, folder)
	require.Equal(t, folder, e.cleaned.Folder, "it can still be taken over")

	// A take-over makes the folder again, with the commits and the talk.
	ws, login := e.loop.workspace(), t.TempDir()
	again, err := ws.PrepareClones(proto.WithLeaseEpoch(t.Context(), 7), "r2", "DEMO-1", r.Repos)
	require.NoError(t, err)
	at, err := ws.takeOverFolder(t.Context(), again, id, login, true)
	require.NoError(t, err)
	require.Equal(t, folder, at)
	require.Equal(t, sha, run(t, at, "rev-parse", "HEAD"))
	require.True(t, haveSession(login, realPath(at), id))
}

func TestHostedCopy_ReworkGoesOnFromTheBranch(t *testing.T) {
	e := newCopyEnv(t)
	r, folder := e.starts("DEMO-1")
	id := e.session(r, folder)
	e.commit(folder, "work.txt")
	e.ends(r, id, true)
	// Somebody adds to the branch on GitHub, and main moves on.
	run(t, e.other, "fetch", "-q", "origin")
	run(t, e.other, "checkout", "-q", "hero/DEMO-1")
	tip := e.commit(e.other, "review.txt")
	run(t, e.other, "push", "-q", "origin", "hero/DEMO-1")
	run(t, e.other, "checkout", "-q", "main")
	e.commit(e.other, "main.txt")
	run(t, e.other, "push", "-q", "origin", "main")

	r, folder = e.starts("DEMO-1")
	require.Equal(t, tip, run(t, folder, "rev-parse", "HEAD^1"))
	require.Equal(t, e.onGitHub("main"), run(t, folder, "rev-parse", "HEAD^2"), "main was merged into it")
	e.ends(r, e.session(r, folder), false)
	require.NoDirExists(t, folder, "nothing in it is only here")

	// Merged: the next session starts from the default branch again.
	run(t, e.other, "-c", "user.email=a@example.com", "-c", "user.name=a", "merge", "-q", "--no-edit", "hero/DEMO-1")
	run(t, e.other, "push", "-q", "origin", "main")
	_, folder = e.starts("DEMO-1")
	require.Equal(t, e.onGitHub("main"), run(t, folder, "rev-parse", "HEAD"))
}

// A machine can be set to push the branch only.
func TestHostedCopy_BranchOnlyWhenTheMachineSaysSo(t *testing.T) {
	e := newCopyEnv(t)
	e.cfg.HostedDelivery = DeliverBranch
	r, folder := e.starts("DEMO-1")
	id := e.session(r, folder)
	e.commit(folder, "work.txt")
	e.ends(r, id, true)
	require.Equal(t, []proto.Delivery{{Repo: "alice/portal", Branch: "hero/DEMO-1", By: "app:iamhero"}}, e.deliveries)
	require.Equal(t, 1, e.handovers)
}

// The branch arrived and its pull request did not: the commits still wait, for
// a session that adds none too.
func TestHostedCopy_PullRequestOpenedByTheNextSession(t *testing.T) {
	e := newCopyEnv(t)
	e.refusePR = true
	r, folder := e.starts("DEMO-1")
	id := e.session(r, folder)
	sha := e.commit(folder, "work.txt")
	e.ends(r, id, true)
	require.Equal(t, sha, e.onGitHub("hero/DEMO-1"))
	require.Contains(t, e.deliveries[0].NeedsPR, "needs PR")
	require.Zero(t, e.handovers)
	require.DirExists(t, folder)

	r, folder = e.starts("DEMO-1")
	e.ends(r, e.session(r, folder), false)
	require.Contains(t, e.deliveries[1].NeedsPR, "did not finish, commits that wait: 1")
	require.DirExists(t, folder)

	e.refusePR = false
	r, folder = e.starts("DEMO-1")
	id = e.session(r, folder)
	require.Empty(t, e.pool.closeWork(proto.WithLeaseEpoch(t.Context(), 7), r.ID, true), "there is something to deliver")
	e.ends(r, id, true)
	require.Equal(t, 7, e.deliveries[2].PRNumber)
	require.Equal(t, 1, e.handovers)
	require.NoDirExists(t, folder)
}

func TestHostedCopy_PullRequestHasTheTaskTitle(t *testing.T) {
	e := newCopyEnv(t)
	r, folder := e.starts("DEMO-1")
	r.Title = "Fix login"
	e.session(r, folder)
	require.Equal(t, "DEMO-1: Fix login", prTitle(r.TaskKey, e.pool.titleOf(r.ID)))
}

func TestHostedCopy_NoCommits(t *testing.T) {
	e := newCopyEnv(t)
	r, folder := e.starts("DEMO-1")
	id := e.session(r, folder)
	require.NoError(t, os.WriteFile(filepath.Join(folder, "loose.txt"), nil, 0o600))
	require.Contains(t, e.pool.closeWork(t.Context(), r.ID, true), "committed nothing")
	e.ends(r, id, true)
	require.Zero(t, e.handovers)
	require.Empty(t, e.deliveries)
	require.FileExists(t, filepath.Join(folder, "loose.txt"), "changes that are only here stay")
}
