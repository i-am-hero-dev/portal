package automerge

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// fakeTiers stands in for the tier service: the built-in set, the gates
// switch, and the rule "a contract diff is held". The real judgement is
// tested in internal/tasktier/service; here only the wiring is.
type fakeTiers struct {
	mu      sync.Mutex
	on      bool
	diffs   []tasktier.Diff
	verdict func(d tasktier.Diff) string
	wait    string
	overdue bool
	checks  []string // what the tier asks for before a merge
}

func (f *fakeTiers) GatesOn(context.Context, *taskmodel.Task) (bool, error) { return f.on, nil }

func (f *fakeTiers) JudgeMerge(_ context.Context, _ *taskmodel.Task, d tasktier.Diff) (tasktier.Verdict, error) {
	f.mu.Lock()
	f.diffs = append(f.diffs, d)
	f.mu.Unlock()
	if f.wait != "" {
		return tasktier.Verdict{GatesOn: true, Wait: f.wait, Overdue: f.overdue}, nil
	}
	if f.verdict != nil {
		return tasktier.Verdict{GatesOn: true, Hold: f.verdict(d)}, nil
	}
	if d.Unavailable != "" {
		return tasktier.Verdict{GatesOn: true, Hold: "tier gates hold it: the actual tier is unavailable"}, nil
	}
	cls := tasktier.Classify(d.Files, tasktier.Builtin())
	if len(cls.Names) > 0 {
		return tasktier.Verdict{GatesOn: true, Hold: "tier gates hold it: tier " + strings.Join(cls.Names, ", ") + " does not allow auto-merge"}, nil
	}
	return tasktier.Verdict{GatesOn: true, Checks: f.checks}, nil
}

func tierWorld(t *testing.T, files ...string) (*world, *fakeTiers) {
	t.Helper()
	w := newWorld(t, taskmodel.StatusInProgress)
	ft := &fakeTiers{on: true}
	w.act.Tiers = ft
	w.gh.repo.pr.Files, w.gh.repo.pr.ChangedFiles = files, len(files)
	return w, ft
}

// S1: every check passes but the PR adds a migration: not merged, the comment
// names it.
func TestTierGate_MigrationIsNotMergedBeforeReview(t *testing.T) {
	w, _ := tierWorld(t, "db/migrations/0042.sql", "a.go")
	res := w.run(t)
	assert.Equal(t, ActionBlock, res.Action)
	assert.Empty(t, w.gh.repo.merges)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "tier contract")
	assert.Empty(t, w.tasks.moves, "the task stays where it is")
}

// The tier file is about to be read: the PR is stored as waiting, nothing is
// said, and the next look decides.
func TestTierGate_WaitsForTheTierFile(t *testing.T) {
	w, ft := tierWorld(t, "a.go")
	ft.wait = tasktier.FileWaitPrefix + ": x"
	assert.Equal(t, ActionWait, w.run(t).Action)
	assert.Empty(t, w.gh.repo.merges)
	assert.Empty(t, w.tasks.comments)
	e := w.recs.rec.FindAutoMerge("alice/portal", 7, sha1)
	require.NotNil(t, e)
	assert.Equal(t, model.AutoMergeWaiting, e.Outcome)
	assert.Equal(t, ft.wait, e.Reason)
	ft.wait = ""
	assert.Equal(t, ActionMerge, w.run(t).Action)
	assert.Equal(t, model.AutoMergeMerged, w.recs.rec.FindAutoMerge("alice/portal", 7, sha1).Outcome)
}

// A wait that began quietly is said once when the read does not come.
func TestTierGate_OverdueTierFileIsSaidOnce(t *testing.T) {
	w, ft := tierWorld(t, "a.go")
	w.reserves("+a", "-a")
	ft.wait = tasktier.FileWaitPrefix + ": x"
	w.run(t)
	ft.overdue = true
	w.run(t)
	w.run(t)
	assert.Equal(t, []string{"PR #7 not merged yet: " + ft.wait}, w.tasks.comments)
	assert.Empty(t, w.gh.repo.merges)
	assert.Empty(t, w.tasks.moves)
}

func TestTierGate_FilesWithoutAPathTierMerge(t *testing.T) {
	w, ft := tierWorld(t, "internal/x/view.templ", "a.go")
	assert.Equal(t, ActionMerge, w.run(t).Action)
	assert.Equal(t, []string{sha1}, w.gh.repo.merges)
	require.Len(t, ft.diffs, 1)
	assert.Equal(t, []string{sha1}, ft.diffs[0].SHAs)
}

// S2: a new push is a new head, so the decision is computed again for it.
func TestTierGate_NewHeadIsJudgedAgain(t *testing.T) {
	w, ft := tierWorld(t, "a.go")
	assert.Equal(t, ActionMerge, w.run(t).Action)

	w2, ft2 := tierWorld(t, "a.go")
	w2.gh.repo.pr.HeadSHA = sha2
	w2.in.SHA = sha2
	w2.recs.rec.Branches[0].LastSHA = sha2
	w2.gh.repo.checks = okChecks()
	assert.Equal(t, ActionMerge, w2.run(t).Action)
	assert.Len(t, ft.diffs, 1)
	assert.Len(t, ft2.diffs, 1)

	// Same world, the head moves and now adds a migration: judged afresh, held.
	w3, _ := tierWorld(t, "a.go")
	w3.gh.repo.pr.Files, w3.gh.repo.pr.ChangedFiles = []string{"a.go", "db/migrations/9.sql"}, 2
	assert.Equal(t, ActionBlock, w3.run(t).Action)
}

// S3: the refusal is said once per head sha and reason.
func TestTierGate_RefusalIsCommentedOnce(t *testing.T) {
	w, _ := tierWorld(t, "db/migrations/0042.sql")
	w.reserves("+a", "-a")
	w.run(t)
	w.run(t) // another check run of the same head
	assert.Len(t, w.tasks.comments, 1)
}

// S4: with the switch off nothing is asked and nothing is held.
func TestTierGate_SwitchOffBehavesAsBefore(t *testing.T) {
	w, ft := tierWorld(t, "db/migrations/0042.sql")
	ft.on = false
	assert.Equal(t, ActionMerge, w.run(t).Action)
	assert.Empty(t, ft.diffs)
	w2 := newWorld(t, taskmodel.StatusInProgress) // no Tiers wired at all
	w2.gh.repo.pr.Files, w2.gh.repo.pr.ChangedFiles = []string{"db/migrations/1.sql"}, 1
	assert.Equal(t, ActionMerge, w2.run(t).Action)
}

// S8: a PR whose files cannot all be listed is blocked as before, and with
// gates on the comment says the actual tier is unavailable too.
func TestTierGate_UnlistedFilesSayTheActualTierIsUnavailable(t *testing.T) {
	w, ft := tierWorld(t, "a.go")
	w.gh.repo.pr.ChangedFiles = 3 // GitHub says 3, only 1 was listed
	res := w.run(t)
	assert.Equal(t, ActionBlock, res.Action)
	assert.Empty(t, w.gh.repo.merges)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "could not all be listed")
	assert.Contains(t, w.tasks.comments[0], "the actual tier is unavailable")
	require.Len(t, ft.diffs, 1)
	assert.NotEmpty(t, ft.diffs[0].Unavailable)
}

// Another block reason is left alone: gates add nothing to it.
func TestTierGate_OtherBlocksAreUntouched(t *testing.T) {
	w, ft := tierWorld(t, "a.go")
	w.gh.repo.pr.MergeableState = "dirty"
	w.run(t)
	require.Len(t, w.tasks.comments, 1)
	assert.NotContains(t, w.tasks.comments[0], "tier")
	assert.Empty(t, ft.diffs)
}

// A PR that cannot be read after the retries is reported on the task once,
// with the tier gates on; with them off nothing is said.
func TestReportUnreadable_CommentsOnceWithGatesOn(t *testing.T) {
	w, ft := tierWorld(t, "a.go")
	w.reserves("+a", "-a")
	require.NoError(t, w.act.ReportUnreadable(context.Background(), w.in, "list files: 502"))
	require.NoError(t, w.act.ReportUnreadable(context.Background(), w.in, "list files: 502"))
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], tasktier.UnavailableMark)
	require.Len(t, ft.diffs, 2, "judged unavailable both times; the record dedupes it")
	assert.Equal(t, "list files: 502", ft.diffs[0].Unavailable)

	ft.on = false
	w2 := w
	w2.tasks.comments = nil
	require.NoError(t, w2.act.ReportUnreadable(context.Background(), w.in, "other"))
	assert.Empty(t, w2.tasks.comments)
}
