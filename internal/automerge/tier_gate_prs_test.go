package automerge

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/tasktier"
)

// A task spread over two repos: the first PR is judged with the second's files.
func TestTierGate_SeveralReposAreJudgedAsOne(t *testing.T) {
	w, ft := tierWorld(t, "a.go")
	other := &fakeRepo{pr: PRState{Open: true, HeadSHA: sha2, Files: []string{"db/migrations/1.sql"}, ChangedFiles: 1}}
	w.act.GitHub = &routedGitHub{repos: map[string]Repo{"alice/portal": w.gh.repo, "alice/other": other}}
	w.act.Runs = fakeRuns{prs: []RunPR{
		{Repo: "alice/portal", Number: 7, URL: "https://github.com/alice/portal/pull/7"},
		{Repo: "alice/other", Number: 3, URL: "https://github.com/alice/other/pull/3"},
	}}
	res := w.run(t)
	assert.Equal(t, ActionBlock, res.Action, "the second repo's migration holds the first PR")
	require.Len(t, ft.diffs, 1)
	assert.ElementsMatch(t, []string{"a.go", "db/migrations/1.sql"}, ft.diffs[0].Files)
	assert.Equal(t, []string{sha1, sha2}, ft.diffs[0].SHAs)
}

func TestTierGate_WaitsForAPRThatIsNotListedYet(t *testing.T) {
	w, ft := tierWorld(t, "a.go")
	w.reserves("+a", "-a")
	w.recs.rec.Branches = append(w.recs.rec.Branches, model.Branch{Repo: "alice/other", Name: "hero/HERO-9", LastSHA: sha2})
	res := w.run(t)
	assert.Equal(t, ActionWait, res.Action)
	assert.Empty(t, w.gh.repo.merges)
	require.Len(t, w.tasks.comments, 1, "the wait is said once")
	assert.Contains(t, w.tasks.comments[0], "no open or merged PR yet")
	assert.Empty(t, ft.diffs)

	w.run(t) // the next check run of the same head adds nothing
	assert.Len(t, w.tasks.comments, 1)
	assert.Equal(t, model.AutoMergeWaiting, w.recs.rec.FindAutoMerge("alice/portal", 7, sha1).Outcome)
}

// When the late PR is settled, the PR that waited for it is named to be judged
// again; an ignored PR is dropped from the waiting list.
func TestTierGate_SettledPRWakesTheWaitingOne(t *testing.T) {
	w, _ := tierWorld(t, "a.go")
	w.recs.rec.SetAutoMerge(&model.AutoMerge{Repo: "alice/other", Number: 3, SHA: sha2, Outcome: model.AutoMergeWaiting, Reason: tasktier.WaitPrefix + ": x"})
	res := w.run(t)
	assert.Equal(t, ActionMerge, res.Action)
	require.Len(t, res.Again, 1)
	assert.Equal(t, 3, res.Again[0].PR)
	assert.Equal(t, sha2, res.Again[0].SHA)
}

func TestTierGate_UnreadableOtherPRHolds(t *testing.T) {
	w, _ := tierWorld(t, "a.go")
	w.act.GitHub = &routedGitHub{repos: map[string]Repo{"alice/portal": w.gh.repo}} // "alice/other" cannot be opened
	w.act.Runs = fakeRuns{prs: []RunPR{
		{Repo: "alice/portal", Number: 7, URL: "https://github.com/alice/portal/pull/7"},
		{Repo: "alice/other", Number: 3, URL: "https://github.com/alice/other/pull/3"},
	}}
	res := w.run(t)
	assert.Equal(t, ActionBlock, res.Action)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "unavailable")
}

func TestTierGate_AbandonedPRIsNotPartOfTheDiff(t *testing.T) {
	w, ft := tierWorld(t, "a.go")
	abandoned := &fakeRepo{pr: PRState{Open: false, Merged: false, Files: []string{"db/migrations/1.sql"}, ChangedFiles: 1}}
	w.act.GitHub = &routedGitHub{repos: map[string]Repo{"alice/portal": w.gh.repo, "alice/old": abandoned}}
	w.act.Runs = fakeRuns{prs: []RunPR{
		{Repo: "alice/portal", Number: 7, URL: "https://github.com/alice/portal/pull/7"},
		{Repo: "alice/old", Number: 1, URL: "https://github.com/alice/old/pull/1"},
	}}
	assert.Equal(t, ActionMerge, w.run(t).Action)
	assert.Equal(t, []string{"a.go"}, ft.diffs[0].Files)
}

// routedGitHub opens a different fake repo per name; a missing one is an error.
type routedGitHub struct{ repos map[string]Repo }

func (g *routedGitHub) Open(_ context.Context, _ string, _ bson.ObjectID, repo string) (Repo, error) {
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
	w.act.GitHub = &routedGitHub{repos: map[string]Repo{"alice/portal": w.gh.repo, "alice/other": merged}}
	w.act.Runs = fakeRuns{prs: []RunPR{
		{Repo: "alice/portal", Number: 7, URL: "https://github.com/alice/portal/pull/7"},
		{Repo: "alice/other", Number: 3, URL: "https://github.com/alice/other/pull/3"},
	}}
	assert.Equal(t, ActionBlock, w.run(t).Action, "the merged PR's migration holds this one")
	assert.Contains(t, ft.diffs[0].Files, "db/migrations/1.sql")
}

// A PR known only from the delivery record is part of the task too.
func TestTierGate_DeliveryOnlyPRIsRead(t *testing.T) {
	w, ft := tierWorld(t, "a.go")
	other := &fakeRepo{pr: PRState{Open: true, HeadSHA: sha2, Files: []string{"db/migrations/1.sql"}, ChangedFiles: 1}}
	w.act.GitHub = &routedGitHub{repos: map[string]Repo{"alice/portal": w.gh.repo, "alice/other": other}}
	w.recs.rec.PRs = []model.PR{{Repo: "alice/other", Number: 3, State: "open"}}
	assert.Equal(t, ActionBlock, w.run(t).Action)
	assert.Contains(t, ft.diffs[0].Files, "db/migrations/1.sql")
}

// An abandoned PR does not cover its repo: a branch pushed again with no new
// PR still makes the decision wait.
func TestTierGate_AbandonedPRDoesNotCoverANewBranch(t *testing.T) {
	w, ft := tierWorld(t, "a.go")
	abandoned := &fakeRepo{pr: PRState{Open: false, Merged: false, Files: []string{"x.go"}, ChangedFiles: 1}}
	w.act.GitHub = &routedGitHub{repos: map[string]Repo{"alice/portal": w.gh.repo, "alice/other": abandoned}}
	w.recs.rec.PRs = []model.PR{{Repo: "alice/other", Number: 3, State: "closed"}}
	w.recs.rec.Branches = append(w.recs.rec.Branches, model.Branch{Repo: "alice/other", Name: "hero/HERO-9", LastSHA: sha2})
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

// An old merged PR in repo B does not cover new commits pushed to the task's
// branch in B after it: with no PR for the new head the PR in A waits, and
// when the new head has its PR the union is judged.
func TestTierGate_OldMergedPRDoesNotCoverANewerBranchHead(t *testing.T) {
	const sha3 = "3333333333333333333333333333333333333333"
	w, ft := tierWorld(t, "a.go")
	merged := &fakeRepo{pr: PRState{Merged: true, HeadSHA: sha2, Files: []string{"b.go"}, ChangedFiles: 1, FileRecords: 1}}
	w.act.GitHub = &routedGitHub{repos: map[string]Repo{"alice/portal": w.gh.repo, "alice/other": merged}}
	w.act.Runs = fakeRuns{prs: []RunPR{
		{Repo: "alice/portal", Number: 7, URL: "https://github.com/alice/portal/pull/7"},
		{Repo: "alice/other", Number: 3, URL: "https://github.com/alice/other/pull/3"},
	}}
	w.recs.rec.Branches = append(w.recs.rec.Branches, model.Branch{Repo: "alice/other", Name: "hero/HERO-9", LastSHA: sha3})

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
	w2.act.GitHub = &routedGitHub{repos: map[string]Repo{"alice/portal": w2.gh.repo, "alice/other": other}}
	w2.act.Runs = fakeRuns{prs: []RunPR{
		{Repo: "alice/portal", Number: 7, URL: "https://github.com/alice/portal/pull/7"},
		{Repo: "alice/other", Number: 3, URL: "https://github.com/alice/other/pull/3"},
	}}
	assert.Equal(t, ActionBlock, w2.run(t).Action)
	assert.Contains(t, w2.tasks.comments[0], "unavailable")
}
