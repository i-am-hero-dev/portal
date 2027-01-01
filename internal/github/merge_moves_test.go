package github

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Git reports a conflict for each merge that is not clean here, and the merge
// commits what both sides left. `git show --cc -M` shows nothing for them.
func TestCleanMerge_MovedFiles(t *testing.T) {
	t.Parallel()
	type side [][]string // git commands
	for name, tc := range map[string]struct {
		ours, theirs side
		conflict     bool
		// settle ends the merge, nil = as git left it.
		settle side
	}{
		"moved to two places": {
			ours: side{{"mv", "d/old", "left"}}, theirs: side{{"mv", "d/old", "right"}},
			conflict: true, settle: side{{"add", "left", "right"}, {"rm", "-q", "--cached", "--ignore-unmatch", "d/old"}},
		},
		"moved here, deleted there": {
			ours: side{{"mv", "d/old", "left"}}, theirs: side{{"rm", "-q", "d/old"}},
			conflict: true, settle: side{{"add", "left"}},
		},
		"deleted here, moved there": {
			ours: side{{"rm", "-q", "d/old"}}, theirs: side{{"mv", "d/old", "left"}},
			conflict: true, settle: side{{"add", "left"}},
		},
		"a file added to a moved directory": {
			ours: side{{"mv", "d", "e"}}, theirs: side{{"mv", "spare", "d/new"}},
			conflict: true, settle: side{{"add", "-A"}, {"mv", "-k", "e/new", "d-new"}, {"reset", "-q", "side", "--", "d/new"}, {"rm", "-q", "--cached", "d-new"}},
		},
		"one side moved a file":        {ours: side{{"mv", "d/old", "left"}}, theirs: side{{"mv", "spare", "other"}}},
		"one side moved a directory":   {ours: side{{"rm", "-q", "spare"}}, theirs: side{{"mv", "d", "e"}}},
		"both deleted, nothing is new": {ours: side{{"rm", "-q", "d/old", "spare"}}, theirs: side{{"rm", "-q", "d/old"}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := gitRepo{t: t, dir: t.TempDir()}
			g.run("init", "-q", "-b", "main")
			require.NoError(t, os.Mkdir(filepath.Join(g.dir, "d"), 0o700))
			g.write(map[string]string{"d/old": text("abcdefghij"), "d/two": text("klmnopqrst"), "spare": text("0123456789")})
			g.run("commit", "-qm", "base")
			g.run("branch", "side")
			for _, args := range tc.ours {
				g.run(args...)
			}
			g.run("commit", "-qm", "ours")
			g.run("checkout", "-q", "side")
			for _, args := range tc.theirs {
				if args[0] == "mv" {
					require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(g.dir, args[2])), 0o700))
				}
				g.run(args...)
			}
			g.run("commit", "-qm", "theirs")
			g.run("checkout", "-q", "main")
			out, err := g.try("merge", "--no-commit", "--no-ff", "side")
			assert.Equal(t, tc.conflict, err != nil, out)
			for _, args := range tc.settle {
				g.run(args...)
			}
			g.run("commit", "-qm", "merge")
			if tc.conflict {
				assert.Empty(t, g.run("show", "--cc", "-M", "--format=", "HEAD"), "the combined diff does not show it")
			}
			assert.Equal(t, !tc.conflict, g.clean("HEAD~2"))
		})
	}
}
