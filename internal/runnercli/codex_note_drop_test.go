package runnercli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func TestMergeNoteDroppedOnMain(t *testing.T) {
	for name, c := range map[string]struct {
		run  proto.Run
		want string
	}{
		"not merged yet":        {proto.Run{ReviewBrief: "note", ReviewBriefNote: true, ReviewBase: "b1"}, "note"},
		"main has the commit":   {proto.Run{ReviewBrief: "note", ReviewBriefNote: true}, ""},
		"a brief of the caller": {proto.Run{ReviewBrief: "look at S3"}, "look at S3"},
	} {
		dropMergedNote(&c.run)
		assert.Equal(t, c.want, c.run.ReviewBrief, name)
	}
}

// The default branch may get the commit after the note was made: the checkout sees it.
func TestCheckoutCommit_TheNoteAndTheOmittedFix(t *testing.T) {
	shop := gitRepo(t)
	git := func(args ...string) string {
		return run(t, shop, append([]string{"-c", "user.name=alice", "-c", "user.email=alice@example.com"}, args...)...)
	}
	commit := func(file, text, msg string) string {
		require.NoError(t, os.WriteFile(filepath.Join(shop, file), []byte(text), 0o600))
		git("add", file)
		git("commit", "--quiet", "-m", msg)
		return git("rev-parse", "HEAD")
	}
	commit("f", "base\n", "base")
	git("switch", "--quiet", "-c", "feature")
	backAt := commit("f", "ours\n", "DEMO-1 work")
	git("switch", "--quiet", "main")
	commit("f", "theirs\n", "another task")
	git("switch", "--quiet", "feature")
	git("merge", "--quiet", "--no-ff", "-X", "theirs", "--no-commit", "main")
	commit("f", "resolved by hand\n", "merge main")
	sha := commit("big", strings.Repeat("a long line of the fix\n", maxFixDiff/20), "DEMO-1 the fix")

	w := &Workspace{Cfg: &Config{DataDir: t.TempDir(), Repos: map[string]string{"acme/shop": shop}}}
	checkedOut := func() *proto.Run {
		r := &proto.Run{ID: "r", TaskKey: "DEMO-1", Repos: []string{"acme/shop"}, ReviewTasks: []string{"DEMO-1"}, ReviewCommit: sha,
			ReviewBrief: "start at the merge", ReviewBriefNote: true, ReviewEarlier: &model.EarlierBack{SHA: backAt, Points: []string{"a point"}}}
		scratch := t.TempDir()
		require.NoError(t, w.cloneForReview(t.Context(), r, scratch, &rateWait{log: zap.NewNop()}))
		require.NoError(t, w.checkoutCommit(t.Context(), r, scratch))
		return r
	}

	r := checkedOut()
	assert.Equal(t, "start at the merge", r.ReviewBrief)
	assert.True(t, r.ReviewFixOmitted)
	assert.Contains(t, rangeFiles(r), "Resolved conflicts:\n")

	git("switch", "--quiet", "main")
	git("merge", "--quiet", "--no-ff", "-m", "release", "feature")
	assert.Empty(t, checkedOut().ReviewBrief)
}
