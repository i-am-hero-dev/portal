package runnercli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// fixRepo commits one file at a time and prepares reviews of what it holds.
type fixRepo struct {
	t   *testing.T
	dir string
}

func (f *fixRepo) commit(file, text, msg string) string {
	f.t.Helper()
	require.NoError(f.t, os.WriteFile(filepath.Join(f.dir, file), []byte(text+"\n"), 0o600))
	run(f.t, f.dir, "add", file)
	run(f.t, f.dir, "-c", "user.name=alice", "-c", "user.email=alice@example.com", "commit", "--quiet", "-m", msg)
	return run(f.t, f.dir, "rev-parse", "HEAD")
}

func (f *fixRepo) git(args ...string) {
	f.t.Helper()
	run(f.t, f.dir, append([]string{"-c", "user.name=alice", "-c", "user.email=alice@example.com"}, args...)...)
}

func (f *fixRepo) prompt(back *model.EarlierBack, head string, more ...string) string {
	f.t.Helper()
	w := &Workspace{Cfg: &Config{DataDir: f.t.TempDir(), Repos: map[string]string{"acme/shop": f.dir}}}
	for _, repo := range more {
		w.Cfg.Repos[repo] = gitRepo(f.t)
	}
	r := &proto.Run{ID: "r", TaskKey: "DEMO-1", TaskData: "the text", Repos: append([]string{"acme/shop"}, more...), ReviewTasks: []string{"DEMO-1"}, ReviewCommit: head, ReviewEarlier: back}
	scratch := f.t.TempDir()
	require.NoError(f.t, w.cloneForReview(f.t.Context(), r, scratch, &rateWait{log: zap.NewNop()}))
	require.NoError(f.t, w.checkoutCommit(f.t.Context(), r, scratch))
	return codexPrompt(r)
}

var twoPoints = []string{"[should] a.txt: the first point", "[nit] the second point"}
