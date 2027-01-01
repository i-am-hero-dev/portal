package refresh_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release"
	taskmodel "iamhero.dev/internal/task/model"
)

// released is production at "0" with both tasks, and main.
func released(verdicts ...*taskmodel.Comment) (records, *mainBranch) {
	return records{line: stored{lineAt("0")}, tasks: demoTasks(), verdicts: verdicts}, newBranch()
}

// Production came into main as the second parent of a merge: it is on main, and
// the commits of the other parent are judged like all others.
func TestRelease_ProductionIsTheSecondParentOfAMerge(t *testing.T) {
	r, gh := released()
	gh.add("a", "feat: one (DEMO-1)")
	gh.add("b", "Merge main (DEMO-2)")
	gh.branch.Commits[0].Parents = []string{sha("9")}
	gh.branch.Commits[1].Parents = []string{sha("a"), sha("0")}

	got, a := reread(t, &r, gh)
	assert.Empty(t, got)
	require.NotNil(t, a.Blocked)
	assert.Equal(t, release.ReasonNoReview, a.Blocked.Reason)
	assert.Equal(t, []string{"DEMO-1"}, a.Blocked.Tasks)
	assert.False(t, r.line.OffBranch)

	says(&r, ok("DEMO-1", "a"))
	offers(t, r, "") // a does not contain production
	says(&r, ok("DEMO-2", "b"))
	offers(t, r, "b")
}

// A merge that only brings reviewed work together ships without an approval, one
// with changes of its own does not. GitHub is asked about each merge once.
func TestRelease_MergeWithoutATask(t *testing.T) {
	for _, clean := range []bool{true, false} {
		r, gh := released(ok("DEMO-1", "a"), ok("DEMO-2", "b"))
		gh.clean = map[string]bool{sha("c"): clean}
		gh.add("a", "feat: one (DEMO-1)")
		gh.add("b", "feat: two (DEMO-2)")
		gh.add("c", "Merge remote-tracking branch 'origin/main'")
		gh.branch.Commits[1].Parents = []string{sha("0")}
		gh.branch.Commits[2].Parents = []string{sha("a"), sha("b")}
		got, a := reread(t, &r, gh)
		if clean {
			assert.Equal(t, "c", got)
			assert.Nil(t, a.Blocked)
		} else {
			assert.Equal(t, "a", got)
			assert.Equal(t, release.ReasonNoTask, a.Blocked.Reason)
			assert.Equal(t, sha("c"), a.Blocked.Commit.SHA)
		}
		again, _ := reread(t, &r, gh)
		assert.Equal(t, got, again)
		assert.Equal(t, 1, gh.merges)
	}
}

// GitHub cannot compare one merge: it holds, and everything else is read.
func TestRelease_AMergeThatCannotBeCompared(t *testing.T) {
	r, gh := released(ok("DEMO-1", "a"))
	gh.add("a", "feat: one (DEMO-1)")
	gh.add("b", "Merge another project")
	gh.branch.Commits[1].Parents = []string{sha("a"), sha("9")}
	got, a := reread(t, &r, gh)
	assert.Equal(t, "a", got)
	assert.Contains(t, a.Blocked.Detail, "not compared with its parents yet")
	assert.Empty(t, r.line.Problem)
	reread(t, &r, gh)
	assert.Equal(t, 2, gh.merges, "the next read tries again")
}
