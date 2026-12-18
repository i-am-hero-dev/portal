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
}

func (f *fakeTiers) GatesOn(context.Context, *taskmodel.Task) (bool, error) { return f.on, nil }

func (f *fakeTiers) JudgeMerge(_ context.Context, _ *taskmodel.Task, d tasktier.Diff) (tasktier.Verdict, error) {
	f.mu.Lock()
	f.diffs = append(f.diffs, d)
	f.mu.Unlock()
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
	return tasktier.Verdict{GatesOn: true}, nil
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

// A task spread over two repos: the first PR is judged with the second's files.
func TestTierGate_SeveralReposAreJudgedAsOne(t *testing.T) {
	w, ft := tierWorld(t, "a.go")
	other := &fakeRepo{pr: PRState{Open: true, HeadSHA: sha2, Files: []string{"db/migrations/1.sql"}, ChangedFiles: 1}}
	w.act.GitHub = &routedGitHub{repos: map[string]Repo{"tggo/iamhero.dev": w.gh.repo, "tggo/other": other}}
	w.act.Runs = fakeRuns{prs: []RunPR{
		{Repo: "tggo/iamhero.dev", Number: 7, URL: "https://github.com/tggo/iamhero.dev/pull/7"},
		{Repo: "tggo/other", Number: 3, URL: "https://github.com/tggo/other/pull/3"},
	}}
	res := w.run(t)
	assert.Equal(t, ActionBlock, res.Action, "the second repo's migration holds the first PR")
	require.Len(t, ft.diffs, 1)
	assert.ElementsMatch(t, []string{"a.go", "db/migrations/1.sql"}, ft.diffs[0].Files)
	assert.Equal(t, []string{sha1, sha2}, ft.diffs[0].SHAs)
}

func TestTierGate_WaitsForAPRThatIsNotListedYet(t *testing.T) {
	w, ft := tierWorld(t, "a.go")
	w.recs.rec.Branches = append(w.recs.rec.Branches, model.Branch{Repo: "tggo/other", Name: "hero/HERO-9", LastSHA: sha2})
	res := w.run(t)
	assert.Equal(t, ActionWait, res.Action)
	assert.Empty(t, w.gh.repo.merges)
	require.Len(t, w.tasks.comments, 1, "the wait is said once")
	assert.Contains(t, w.tasks.comments[0], "no open or merged PR yet")
	assert.Empty(t, ft.diffs)

	w.run(t) // the next check run of the same head adds nothing
	assert.Len(t, w.tasks.comments, 1)
	assert.Equal(t, model.AutoMergeWaiting, w.recs.rec.FindAutoMerge("tggo/iamhero.dev", 7, sha1).Outcome)
}

// When the late PR is settled, the PR that waited for it is named to be judged
// again; an ignored PR is dropped from the waiting list.
func TestTierGate_SettledPRWakesTheWaitingOne(t *testing.T) {
	w, _ := tierWorld(t, "a.go")
	w.recs.rec.SetAutoMerge(model.AutoMerge{Repo: "tggo/other", Number: 3, SHA: sha2, Outcome: model.AutoMergeWaiting, Reason: tasktier.WaitPrefix + ": x"})
	res := w.run(t)
	assert.Equal(t, ActionMerge, res.Action)
	require.Len(t, res.Again, 1)
	assert.Equal(t, 3, res.Again[0].PR)
	assert.Equal(t, sha2, res.Again[0].SHA)
}

// A PR that cannot be read after the retries is reported on the task once,
// with the tier gates on; with them off nothing is said.
func TestReportUnreadable_CommentsOnceWithGatesOn(t *testing.T) {
	w, ft := tierWorld(t, "a.go")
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

func TestTierGate_UnreadableOtherPRHolds(t *testing.T) {
	w, _ := tierWorld(t, "a.go")
	w.act.GitHub = &routedGitHub{repos: map[string]Repo{"tggo/iamhero.dev": w.gh.repo}} // "tggo/other" cannot be opened
	w.act.Runs = fakeRuns{prs: []RunPR{
		{Repo: "tggo/iamhero.dev", Number: 7, URL: "https://github.com/tggo/iamhero.dev/pull/7"},
		{Repo: "tggo/other", Number: 3, URL: "https://github.com/tggo/other/pull/3"},
	}}
	res := w.run(t)
	assert.Equal(t, ActionBlock, res.Action)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "unavailable")
}

func TestTierGate_AbandonedPRIsNotPartOfTheDiff(t *testing.T) {
	w, ft := tierWorld(t, "a.go")
	abandoned := &fakeRepo{pr: PRState{Open: false, Merged: false, Files: []string{"db/migrations/1.sql"}, ChangedFiles: 1}}
	w.act.GitHub = &routedGitHub{repos: map[string]Repo{"tggo/iamhero.dev": w.gh.repo, "tggo/old": abandoned}}
	w.act.Runs = fakeRuns{prs: []RunPR{
		{Repo: "tggo/iamhero.dev", Number: 7, URL: "https://github.com/tggo/iamhero.dev/pull/7"},
		{Repo: "tggo/old", Number: 1, URL: "https://github.com/tggo/old/pull/1"},
	}}
	assert.Equal(t, ActionMerge, w.run(t).Action)
	assert.Equal(t, []string{"a.go"}, ft.diffs[0].Files)
}

// routedGitHub opens a different fake repo per name; a missing one is an error.
type routedGitHub struct{ repos map[string]Repo }

func (g *routedGitHub) Open(_ context.Context, _, repo string) (Repo, error) {
	r, ok := g.repos[repo]
	if !ok {
		return nil, ErrNoAccess
	}
	return r, nil
}

// A PR that already merged in repo A still counts when the PR in repo B is
// judged: its files are part of the task.
func TestTierGate_MergedOtherPRCountsWithItsFiles(t *testing.T) {
	w, ft := tierWorld(t, "a.go")
	merged := &fakeRepo{pr: PRState{Merged: true, HeadSHA: sha2, Files: []string{"db/migrations/1.sql"}, ChangedFiles: 1, FileRecords: 1}}
	w.act.GitHub = &routedGitHub{repos: map[string]Repo{"tggo/iamhero.dev": w.gh.repo, "tggo/other": merged}}
	w.act.Runs = fakeRuns{prs: []RunPR{
		{Repo: "tggo/iamhero.dev", Number: 7, URL: "https://github.com/tggo/iamhero.dev/pull/7"},
		{Repo: "tggo/other", Number: 3, URL: "https://github.com/tggo/other/pull/3"},
	}}
	assert.Equal(t, ActionBlock, w.run(t).Action, "the merged PR's migration holds this one")
	assert.Contains(t, ft.diffs[0].Files, "db/migrations/1.sql")
}

// A PR known only from the delivery record is part of the task too.
func TestTierGate_DeliveryOnlyPRIsRead(t *testing.T) {
	w, ft := tierWorld(t, "a.go")
	other := &fakeRepo{pr: PRState{Open: true, HeadSHA: sha2, Files: []string{"db/migrations/1.sql"}, ChangedFiles: 1}}
	w.act.GitHub = &routedGitHub{repos: map[string]Repo{"tggo/iamhero.dev": w.gh.repo, "tggo/other": other}}
	w.recs.rec.PRs = []model.PR{{Repo: "tggo/other", Number: 3, State: "open"}}
	assert.Equal(t, ActionBlock, w.run(t).Action)
	assert.Contains(t, ft.diffs[0].Files, "db/migrations/1.sql")
}

// An abandoned PR does not cover its repo: a branch pushed again with no new
// PR still makes the decision wait.
func TestTierGate_AbandonedPRDoesNotCoverANewBranch(t *testing.T) {
	w, ft := tierWorld(t, "a.go")
	abandoned := &fakeRepo{pr: PRState{Open: false, Merged: false, Files: []string{"x.go"}, ChangedFiles: 1}}
	w.act.GitHub = &routedGitHub{repos: map[string]Repo{"tggo/iamhero.dev": w.gh.repo, "tggo/other": abandoned}}
	w.recs.rec.PRs = []model.PR{{Repo: "tggo/other", Number: 3, State: "closed"}}
	w.recs.rec.Branches = append(w.recs.rec.Branches, model.Branch{Repo: "tggo/other", Name: "hero/HERO-9", LastSHA: sha2})
	assert.Equal(t, ActionWait, w.run(t).Action)
	assert.Empty(t, ft.diffs)
}

// One rename lists two names for one file: it must not make up for a file
// GitHub did not return, in the PR that is merged or in another one.
func TestTierGate_RenameDoesNotHideAMissingFile(t *testing.T) {
	w, ft := tierWorld(t)
	// GitHub says 2 files changed; the listing has one rename (2 names, 1 record).
	w.gh.repo.pr.Files, w.gh.repo.pr.ChangedFiles, w.gh.repo.pr.FileRecords = []string{"new.go", "old.go"}, 2, 1
	res := w.run(t)
	assert.Equal(t, ActionBlock, res.Action)
	assert.Contains(t, w.tasks.comments[0], "could not all be listed")
	assert.NotEmpty(t, ft.diffs[0].Unavailable)
}

// moveHead makes the PR's head, the trigger and the pushed branch sha the same new sha.
func moveHead(w *world, sha string) {
	w.gh.repo.pr.HeadSHA = sha
	w.in.SHA = sha
	w.recs.rec.Branches[0].LastSHA = sha
	w.gh.repo.checks = okChecks()
}

// A head that goes A, B, A is not said again: the entry of A is still there.
func TestTierGate_BackToAnEarlierHeadIsNotCommentedAgain(t *testing.T) {
	w, _ := tierWorld(t, "db/migrations/0042.sql")
	w.run(t)
	require.Len(t, w.tasks.comments, 1)
	moveHead(w, sha2)
	w.run(t)
	require.Len(t, w.tasks.comments, 2, "a new head is said once")
	moveHead(w, sha1)
	w.run(t)
	assert.Len(t, w.tasks.comments, 2, "the first head again adds nothing")
}

// The comment key is reserved before the comment: a failed Save after the
// comment never repeats it (the retry only saves the entry), and a failed
// comment gives its key back so the retry says it once.
func TestTierGate_SaveOrCommentFailureNeverRepeatsTheComment(t *testing.T) {
	w, _ := tierWorld(t, "db/migrations/0042.sql")
	w.recs.failNext = 1
	_, err := w.act.Run(context.Background(), w.in)
	require.Error(t, err)
	assert.Len(t, w.tasks.comments, 1, "said once before the record failed")
	w.run(t)
	assert.Len(t, w.tasks.comments, 1, "the retry only saves the entry")
	assert.NotNil(t, w.recs.rec.FindAutoMerge("tggo/iamhero.dev", 7, sha1))
	w.run(t)
	assert.Len(t, w.tasks.comments, 1)

	w2, _ := tierWorld(t, "db/migrations/0042.sql")
	w2.tasks.failNext = 1
	_, err = w2.act.Run(context.Background(), w2.in)
	require.Error(t, err)
	assert.Empty(t, w2.tasks.comments)
	w2.run(t)
	assert.Len(t, w2.tasks.comments, 1)
	w2.run(t)
	assert.Len(t, w2.tasks.comments, 1)
}

// Two runs for the same head at once (the PR's own workflow and a wake-up)
// comment once.
func TestTierGate_ConcurrentRunsCommentOnce(t *testing.T) {
	w, _ := tierWorld(t, "db/migrations/0042.sql")
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := w.act.Run(context.Background(), w.in)
			assert.NoError(t, err)
		}()
	}
	wg.Wait()
	assert.Len(t, w.tasks.comments, 1)
}

// A run whose comment fails gives back only its own key and leaves the
// entries other runs wrote alone.
func TestTierGate_FailedCommentLeavesOtherEntriesAlone(t *testing.T) {
	w, _ := tierWorld(t, "db/migrations/0042.sql")
	other := model.AutoMerge{Repo: "tggo/other", Number: 3, SHA: sha2, Outcome: model.AutoMergeWaiting, Reason: tasktier.WaitPrefix + ": x"}
	w.recs.rec.SetAutoMerge(other)
	w.tasks.failNext = 1
	_, err := w.act.Run(context.Background(), w.in)
	require.Error(t, err)
	assert.NotNil(t, w.recs.rec.FindAutoMerge("tggo/other", 3, sha2), "the other PR's entry survives")
}

// The same head with reasons A, B, A says A once: the reason is in the key.
func TestSayOnce_SameHeadReasonsABAIsSaidOnce(t *testing.T) {
	w, _ := tierWorld(t, "a.go")
	say := func(reason string) {
		e := model.AutoMerge{Repo: "tggo/iamhero.dev", Number: 7, SHA: sha1, Outcome: model.AutoMergeNotMerged, Reason: reason}
		require.NoError(t, w.act.sayOnce(context.Background(), w.tasks.task, &e, "not merged: "+reason))
	}
	say("A")
	say("B")
	say("A")
	assert.Equal(t, []string{"not merged: A", "not merged: B"}, w.tasks.comments)
}

// An old merged PR in repo B does not cover new commits pushed to the task's
// branch in B after it: with no PR for the new head the PR in A waits, and
// when the new head has its PR the union is judged.
func TestTierGate_OldMergedPRDoesNotCoverANewerBranchHead(t *testing.T) {
	const sha3 = "3333333333333333333333333333333333333333"
	w, ft := tierWorld(t, "a.go")
	merged := &fakeRepo{pr: PRState{Merged: true, HeadSHA: sha2, Files: []string{"b.go"}, ChangedFiles: 1, FileRecords: 1}}
	w.act.GitHub = &routedGitHub{repos: map[string]Repo{"tggo/iamhero.dev": w.gh.repo, "tggo/other": merged}}
	w.act.Runs = fakeRuns{prs: []RunPR{
		{Repo: "tggo/iamhero.dev", Number: 7, URL: "https://github.com/tggo/iamhero.dev/pull/7"},
		{Repo: "tggo/other", Number: 3, URL: "https://github.com/tggo/other/pull/3"},
	}}
	w.recs.rec.Branches = append(w.recs.rec.Branches, model.Branch{Repo: "tggo/other", Name: "hero/HERO-9", LastSHA: sha3})

	res := w.run(t)
	assert.Equal(t, ActionWait, res.Action, "the branch moved past the merged PR")
	assert.Empty(t, w.gh.repo.merges)
	assert.Empty(t, ft.diffs)

	w.recs.rec.Branches[len(w.recs.rec.Branches)-1].LastSHA = sha2 // the merged PR is the branch head
	assert.Equal(t, ActionMerge, w.run(t).Action)
	assert.Contains(t, ft.diffs[0].Files, "b.go")
}

// More records than changed_files is as unreliable as fewer: the metadata and
// the listing were read at different revisions. It holds for this PR and for
// another PR of the task alike.
func TestTierGate_MoreRecordsThanChangedFilesIsNotTrusted(t *testing.T) {
	w, _ := tierWorld(t, "a.go", "b.go")
	w.gh.repo.pr.ChangedFiles, w.gh.repo.pr.FileRecords = 1, 2
	assert.Equal(t, ActionBlock, w.run(t).Action)
	assert.Contains(t, w.tasks.comments[0], "could not all be listed")

	w2, _ := tierWorld(t, "a.go")
	other := &fakeRepo{pr: PRState{Open: true, HeadSHA: sha2, Files: []string{"x.go", "y.go"}, ChangedFiles: 1, FileRecords: 2}}
	w2.act.GitHub = &routedGitHub{repos: map[string]Repo{"tggo/iamhero.dev": w2.gh.repo, "tggo/other": other}}
	w2.act.Runs = fakeRuns{prs: []RunPR{
		{Repo: "tggo/iamhero.dev", Number: 7, URL: "https://github.com/tggo/iamhero.dev/pull/7"},
		{Repo: "tggo/other", Number: 3, URL: "https://github.com/tggo/other/pull/3"},
	}}
	assert.Equal(t, ActionBlock, w2.run(t).Action)
	assert.Contains(t, w2.tasks.comments[0], "unavailable")
}
