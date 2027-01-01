package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

const (
	endedReview   = "6a0000000000000000000001"
	runningReview = "6a0000000000000000000002"
)

type reviewTreesFixture struct {
	*reviewTrees
	t              *testing.T
	checkout, temp string
	used           string
}

func newReviewTreesFixture(t *testing.T) *reviewTreesFixture {
	t.Helper()
	f := &reviewTreesFixture{t: t, checkout: filepath.Join(realPath(t.TempDir()), "checkout"), temp: realPath(t.TempDir())}
	f.git(f.temp, "init", "-q", "-b", "main", f.checkout)
	f.write(f.checkout, "a.txt", "a\n")
	f.git(f.checkout, "add", ".")
	f.git(f.checkout, "commit", "-q", "-m", "first")
	f.reviewTrees = &reviewTrees{leftDir: filepath.Join(t.TempDir(), reviewLeftDir), told: map[string]string{}, oldWorktrees: oldWorktrees{
		checkouts: []string{f.checkout}, temps: []string{f.temp}, log: zap.NewNop(),
		inUse: func(context.Context) (string, error) { return f.used, nil },
	}}
	return f
}

func (f *reviewTreesFixture) git(dir string, args ...string) {
	f.t.Helper()
	_, err := Git(f.t.Context(), dir, append([]string{"-c", "user.name=alice", "-c", "user.email=alice@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	require.NoError(f.t, err)
}

func (f *reviewTreesFixture) write(dir, name, text string) {
	f.t.Helper()
	require.NoError(f.t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600))
}

func (f *reviewTreesFixture) tree(name string) string {
	path := filepath.Join(f.temp, name)
	f.git(f.checkout, "worktree", "add", "-q", "--detach", path)
	return path
}

// What the reviewer left is saved as a patch that applies again.
func TestReviewTrees_ChangesAreKept(t *testing.T) {
	t.Parallel()
	f := newReviewTreesFixture(t)
	path := f.tree(proto.ReviewTreePrefix + endedReview)
	f.write(path, "a.txt", "b\n")
	f.write(path, "probe_test.go", "package a\n")
	old := filepath.Join(f.leftDir, "old.patch")
	goCacheFile(t, old, 1, reviewLeftKeep+time.Hour)
	f.drop(t.Context(), f.list(t.Context()), []string{endedReview})
	assert.NoDirExists(t, path)
	assert.NoFileExists(t, old)

	again := f.tree("again")
	f.git(again, "apply", filepath.Join(f.leftDir, proto.ReviewTreePrefix+endedReview+".patch"))
	for name, want := range map[string]string{"a.txt": "b\n", "probe_test.go": "package a\n"} {
		got, err := os.ReadFile(filepath.Join(again, name)) //nolint:gosec // the test's own file
		require.NoError(t, err)
		assert.Equal(t, want, string(got))
	}
}

// A patch has only the commit id of a repository inside, not its files.
func TestReviewTrees_ARepositoryInsideStays(t *testing.T) {
	t.Parallel()
	f := newReviewTreesFixture(t)
	path := f.tree(proto.ReviewTreePrefix + endedReview)
	inside := filepath.Join(path, "demo")
	f.git(path, "init", "-q", inside)
	f.write(inside, "b.txt", "b\n")
	f.git(inside, "add", ".")
	f.git(inside, "commit", "-q", "-m", "inside")
	f.drop(t.Context(), f.list(t.Context()), []string{endedReview})
	assert.FileExists(t, filepath.Join(inside, "b.txt"))
}

func TestReviewTrees_OffByDefault(t *testing.T) {
	t.Parallel()
	r := newReviewTrees(&Config{}, zap.NewNop())
	assert.Empty(t, r.list(t.Context()))
	r.drop(t.Context(), nil, []string{endedReview})
}
