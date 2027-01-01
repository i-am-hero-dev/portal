//go:build night

package runnercli

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// The tree goes in the hello that says its review is over, made a moment ago or not. A
// review that runs, a tree in use and one that no review made stay.
func TestReviewTrees_GoWithTheirReview(t *testing.T) {
	t.Parallel()
	f := newReviewTreesFixture(t)
	over, second := f.tree(proto.ReviewTreePrefix+endedReview), f.tree(proto.ReviewTreePrefix+endedReview+"-tools")
	runs, own, longer := f.tree(proto.ReviewTreePrefix+runningReview), f.tree("task"), f.tree(proto.ReviewTreePrefix+endedReview+"9")

	trees := f.list(t.Context())
	assert.ElementsMatch(t, []string{endedReview, runningReview}, reviewsOf(trees))
	f.drop(t.Context(), trees, nil)
	assert.DirExists(t, over, "the hub did not say that it ended")

	f.used = "p1\nn" + over + "/internal\n"
	f.drop(t.Context(), trees, []string{endedReview})
	assert.DirExists(t, over, "a program works in it")
	assert.NoDirExists(t, second)

	f.used = ""
	f.drop(t.Context(), f.list(t.Context()), []string{endedReview})
	assert.NoDirExists(t, over)
	for _, path := range []string{runs, own, longer} {
		assert.DirExists(t, path)
	}
	list, err := Git(t.Context(), f.checkout, "worktree", "list")
	require.NoError(t, err)
	assert.NotContains(t, list, endedReview+" ")
	assert.NoDirExists(t, f.leftDir, "nothing was changed in them")
}

// Git finds a change of the same size by the times: it reads a file anew only when the
// file is not older than the index. Here all happened in one moment, as when a reviewer
// edits right after the folder was made, and the tree is looked at later. On macOS git
// writes the index anew by itself and sees the change anyway: this test guards Linux.
func TestReviewTrees_AChangeInTheMomentOfTheCheckout(t *testing.T) {
	t.Parallel()
	f := newReviewTreesFixture(t)
	f.git(f.checkout, "config", "core.trustctime", "false") // a test cannot set that time
	path := f.tree(proto.ReviewTreePrefix + endedReview)
	file := filepath.Join(path, "a.txt")
	made, err := os.Stat(file)
	require.NoError(t, err)
	index, err := Git(t.Context(), path, "rev-parse", "--path-format=absolute", "--git-path", "index")
	require.NoError(t, err)
	f.git(path, "write-tree") // some versions of git write the index here, once
	f.write(path, "a.txt", "b\n")
	require.NoError(t, os.Chtimes(file, made.ModTime(), made.ModTime()))
	require.NoError(t, os.Chtimes(index, made.ModTime(), made.ModTime()))
	time.Sleep(time.Until(made.ModTime().Add(1100 * time.Millisecond))) // git may compare whole seconds

	work, err := workIn(t.Context(), path)
	require.NoError(t, err)
	assert.NotEqual(t, work.head, work.all, "the change is seen")
	f.drop(t.Context(), f.list(t.Context()), []string{endedReview})
	assert.NoDirExists(t, path)
	patch, err := os.ReadFile(filepath.Join(f.leftDir, filepath.Base(path)+".patch"))
	require.NoError(t, err)
	assert.Contains(t, string(patch), "+b\n")
}

// What is staged may be nowhere else: the file is gone from the folder, or has another
// version there.
func TestReviewTrees_StagedWorkIsKept(t *testing.T) {
	t.Parallel()
	f := newReviewTreesFixture(t)
	gone, two := f.tree(proto.ReviewTreePrefix+endedReview), f.tree(proto.ReviewTreePrefix+endedReview+"-b")
	f.write(gone, "probe_test.go", "package a\n")
	f.git(gone, "add", ".")
	require.NoError(t, os.Remove(filepath.Join(gone, "probe_test.go")))
	f.write(two, "a.txt", "staged\n")
	f.git(two, "add", ".")
	f.write(two, "a.txt", "later\n")
	f.drop(t.Context(), f.list(t.Context()), []string{endedReview})

	for i, c := range []struct{ tree, patch, name, want string }{
		{gone, ".staged.patch", "probe_test.go", "package a\n"},
		{two, ".staged.patch", "a.txt", "staged\n"},
		{two, ".patch", "a.txt", "later\n"},
	} {
		assert.NoDirExists(t, c.tree)
		again := f.tree("again" + strconv.Itoa(i))
		f.git(again, "apply", filepath.Join(f.leftDir, filepath.Base(c.tree)+c.patch))
		got, err := os.ReadFile(filepath.Join(again, c.name)) //nolint:gosec // the test's own file
		require.NoError(t, err)
		assert.Equal(t, c.want, string(got))
	}
}

// Something is written, or only staged, after the patches were made.
func TestReviewTrees_ChangedMeanwhile(t *testing.T) {
	t.Parallel()
	f := newReviewTreesFixture(t)
	path := f.tree(proto.ReviewTreePrefix + endedReview)
	tree := f.list(t.Context())[0]
	f.write(path, "a.txt", "b\n")
	for name, change := range map[string]func(){
		"written": func() { f.write(path, "c.txt", "c\n") },
		"staged":  func() { f.git(path, "add", "a.txt") },
	} {
		saved, err := workIn(t.Context(), path)
		require.NoError(t, err)
		change()
		require.ErrorContains(t, f.remove(t.Context(), tree, saved), "being changed", name)
		assert.DirExists(t, path, name)
	}
	saved, err := workIn(t.Context(), path)
	require.NoError(t, err)
	require.NoError(t, f.remove(t.Context(), tree, saved))
	assert.NoDirExists(t, path)
}

// What cannot be saved keeps the tree.
func TestReviewTrees_UnsavedWorkStays(t *testing.T) {
	t.Parallel()
	f := newReviewTreesFixture(t)
	loose, large := f.tree(proto.ReviewTreePrefix+endedReview), f.tree(proto.ReviewTreePrefix+endedReview+"-b")
	f.write(loose, "a.txt", "c\n")
	f.git(loose, "commit", "-q", "-am", "loose")
	f.write(large, "big.txt", strings.Repeat(utc.Now().String()+"\n", reviewLeftMax/30))
	f.drop(t.Context(), f.list(t.Context()), []string{endedReview})
	assert.DirExists(t, loose)
	assert.DirExists(t, large)
	assert.Len(t, f.told, 2)
}
