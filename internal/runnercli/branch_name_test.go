//go:build night

package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Git reads a short name as a tag before it reads it as a branch. These tests
// put tags with the names of the task's branch and of the default branch in the
// owner's checkout: every look must still be at the branches.

func TestBranchName_SweepIsNotFooledByTags(t *testing.T) {
	t.Parallel()
	for name, tag := range map[string]func(t *testing.T, checkout string){
		"task branch": func(t *testing.T, checkout string) {
			run(t, checkout, "tag", "hero/HERO-1", "refs/heads/main")
		},
		"default branch": func(t *testing.T, checkout string) {
			for _, n := range []string{"main", "origin/main"} {
				run(t, checkout, "tag", n, "refs/heads/hero/HERO-1")
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			checkout := gitRepo(t)
			ws := newWorkspace(t, checkout)
			f, err := ws.Prepare(t.Context(), "r1", "HERO-1", []string{"alice/portal"})
			require.NoError(t, err)
			require.NoError(t, ws.Release(f))
			commitNamed(t, f.Main(), "work.txt")
			squashInto(t, checkout, "hero/HERO-1")
			pending := commitNamed(t, f.Main(), "pending.txt")
			tag(t, checkout)

			ws.Now = func() time.Time { return time.Now().Add(8 * 24 * time.Hour) }
			res := ws.Sweep(t.Context(), map[string]string{"HERO-1": "done"}, nil, nil)
			require.Equal(t, "its branch is not merged", res[0].Reason)
			require.DirExists(t, f.Main())
			require.Equal(t, pending, run(t, checkout, "rev-parse", "refs/heads/hero/HERO-1"))
		})
	}
}

// The folder of the next run is on the task's branch, not on the tag.
func TestBranchName_RunContinuesTheBranch(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{KindWorktree, KindClone} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			checkout := gitRepo(t)
			run(t, checkout, "branch", "hero/HERO-1")
			commitOn(t, checkout, "hero/HERO-1", "work.txt")
			tip := run(t, checkout, "rev-parse", "refs/heads/hero/HERO-1")
			run(t, checkout, "tag", "hero/HERO-1", "refs/heads/main")
			ws := newWorkspace(t, checkout)
			var f Folders
			var err error
			if kind == KindClone {
				f, err = ws.PrepareClones(t.Context(), "r1", "HERO-1", []string{"alice/portal"})
			} else {
				f, err = ws.Prepare(t.Context(), "r1", "HERO-1", []string{"alice/portal"})
			}
			require.NoError(t, err)
			require.Equal(t, tip, run(t, f.Main(), "rev-parse", "HEAD"))
			require.Equal(t, "refs/heads/hero/HERO-1", run(t, f.Main(), "symbolic-ref", "HEAD"))
		})
	}
}

// The commits delivered, and looked through for guarded files, are the branch's.
func TestBranchName_DeliverSendsTheBranch(t *testing.T) {
	ws, f, bare := deliverSetup(t)
	fakeGH(t, true)
	reg, err := ws.Reg.Find(f.Main())
	require.NoError(t, err)
	run(t, reg.Checkout, "tag", "hero/HERO-1", "refs/remotes/origin/main")
	run(t, reg.Checkout, "tag", "origin/main", "refs/heads/hero/HERO-1")
	hub := &deliverHub{}
	stuck, errs := ws.deliver(context.Background(), hub.mock(t), "r1", "", f, DeliverPR)
	require.Empty(t, errs)
	require.Zero(t, stuck)
	require.Len(t, hub.delivered, 1)
	require.Equal(t, run(t, f.Main(), "rev-parse", "HEAD"), run(t, bare, "rev-parse", "refs/heads/hero/HERO-1"))

	require.NoError(t, os.MkdirAll(filepath.Join(f.Main(), ".github"), 0o700))
	commitNamed(t, f.Main(), ".github/w.yml")
	stuck, errs = ws.deliver(context.Background(), hub.mock(t), "r1", "", f, DeliverPR)
	require.Empty(t, errs)
	require.Equal(t, 1, stuck)
	require.Contains(t, hub.delivered[1].NeedsPR, "needs owner push")
}
