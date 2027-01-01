package automerge

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// noAutoMerge is a tier with auto-merge off that holds nothing else.
type noAutoMerge struct{}

func (noAutoMerge) GatesOn(context.Context, *taskmodel.Task) (bool, error) { return true, nil }

func (noAutoMerge) JudgeMerge(context.Context, *taskmodel.Task, tasktier.Diff) (tasktier.Verdict, error) {
	return tasktier.Verdict{GatesOn: true, Session: "tier infra does not allow auto-merge"}, nil
}

// leftBy are the ways in which iamhero leaves a merge to others, and what it says then.
var leftBy = map[string]string{"by the tier": model.SessionMerges, "by a path": model.SessionMerges, "to the owner": model.OwnerMergesWait, "to the owner, the tier too": model.OwnerMergesWait}

func leftWorlds(t *testing.T) map[string]*world {
	t.Helper()
	tier, path := newWorld(t, taskmodel.StatusReview), newWorld(t, taskmodel.StatusReview)
	tier.act.Tiers = noAutoMerge{}
	path.gh.repo.pr.Files, path.gh.repo.pr.ChangedFiles, path.gh.repo.pr.FileRecords = []string{".github/workflows/ci.yml"}, 1, 1
	owner, both := newWorld(t, taskmodel.StatusReview), newWorld(t, taskmodel.StatusReview)
	both.act.Tiers = noAutoMerge{}
	for _, w := range []*world{owner, both} {
		w.gh.repo.pr.Files, w.gh.repo.pr.ChangedFiles, w.gh.repo.pr.FileRecords = []string{".githooks/pre-push"}, 1, 1
	}
	return map[string]*world{"by the tier": tier, "by a path": path, "to the owner": owner, "to the owner, the tier too": both}
}

func (w *world) said() string { return strings.Join(w.tasks.comments, "\n") }

// tierHolds is a tier that stops the merge itself.
type tierHolds struct{ noAutoMerge }

func (tierHolds) JudgeMerge(context.Context, *taskmodel.Task, tasktier.Diff) (tasktier.Verdict, error) {
	return tasktier.Verdict{GatesOn: true, Hold: "the task has no tier"}, nil
}

// A session is told to merge, and the owner is waited for, only when iamhero itself would
// merge: with the ok, green checks and no hold. Everything else is said as for any other pull request.
func TestSessionMerges_OnlyWhatIsReady(t *testing.T) {
	const back = "the check review of 1a2b3c4d said back"
	for name, tc := range map[string]struct {
		change func(w *world)
		want   Action
		why    string
	}{
		"ok and green":    {func(*world) {}, ActionBlock, ": "},
		"no ok yet":       {func(w *world) { w.act.Reviews = &fakeReviews{reaction.Hold{Why: "is not done yet"}} }, ActionWait, "is not done yet"},
		"a back":          {func(w *world) { w.act.Reviews = &fakeReviews{reaction.Hold{Why: back, Settled: true}} }, ActionBlock, back},
		"no reviews":      {func(w *world) { w.act.Reviews = nil }, ActionBlock, "cannot be read"},
		"a pending check": {func(w *world) { w.gh.repo.checks[0].Status = "in_progress" }, ActionWait, "still running"},
		"a failed check":  {func(w *world) { w.gh.repo.checks[0].Conclusion = "failure" }, ActionFail, "failure"},
		"no checks":       {func(w *world) { w.gh.repo.checks = nil }, ActionBlock, "no checks reported"},
		"a tier hold":     {func(w *world) { w.act.Tiers = tierHolds{} }, ActionBlock, "the task has no tier"},
		"a draft":         {func(w *world) { w.gh.repo.pr.Draft = true }, ActionBlock, "draft"},
		"a conflict":      {func(w *world) { w.gh.repo.pr.MergeableState = "dirty" }, ActionFail, "conflicts"},
		"on hold": {func(w *world) {
			w.recs.rec.PRs = []model.PR{{Repo: "alice/portal", Number: 7, State: model.PROpen, Holds: []model.PRHold{{ID: bson.NewObjectID(), Reason: "after the release"}}}}
		}, ActionBlock, "on hold: after the release"},
	} {
		for by, w := range leftWorlds(t) {
			t.Run(name+" "+by, func(t *testing.T) {
				tc.change(w)
				res := w.run(t)
				assert.Equal(t, tc.want, res.Action, res.Reason)
				assert.Contains(t, res.Reason, tc.why)
				assert.Empty(t, w.gh.repo.merges)
				if name == "ok and green" {
					assert.Contains(t, w.said(), leftBy[by]+": ")
					return
				}
				assert.NotContains(t, w.said(), model.SessionMerges)
				assert.NotContains(t, w.said(), model.OwnerMergesWait)
			})
		}
	}
}

// The ok comes after the checks: it is told then, and once. A back after it is the
// newer word on the same head.
func TestSessionMerges_ToldAfterTheOKAndTakenBackByABack(t *testing.T) {
	for by, w := range leftWorlds(t) {
		t.Run(by, func(t *testing.T) {
			rv := &fakeReviews{reaction.Hold{Why: "is not done yet"}}
			w.reserves("+a", "-a")
			w.act.Reviews = rv
			w.run(t)
			require.Empty(t, w.tasks.comments)
			rv.hold = reaction.Hold{}
			w.run(t)
			w.run(t)
			require.Len(t, w.tasks.comments, 1)
			assert.Contains(t, w.tasks.comments[0], "PR #7 not merged: "+leftBy[by])
			assert.Empty(t, w.tasks.moves)

			rv.hold = reaction.Hold{Why: "the review said back", Settled: true}
			w.run(t)
			e := w.recs.rec.FindAutoMerge("alice/portal", 7, sha1)
			require.NotNil(t, e)
			assert.Equal(t, "the review said back", e.Reason)
		})
	}
}

// The path is put on the list while iamhero prepares its own merge.
func TestSessionMerges_ThePathIsHeldJustBeforeTheMerge(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	w.gh.repo.pr.Files, w.gh.repo.pr.ChangedFiles = []string{"infra/a"}, 1
	w.gh.repo.listing = func() { w.gh.repo.rules.OwnerMerges = []string{"infra/"} }
	assert.Equal(t, ActionWait, w.run(t).Action)
	res := w.run(t)
	assert.Contains(t, res.Reason, model.SessionMerges)
	assert.Empty(t, w.gh.repo.merges)
}

// lateVerdict has another version at every read, as when a verdict comes in between.
type lateVerdict struct {
	fakeReviews
	reads int
}

func (f *lateVerdict) Version(context.Context, bson.ObjectID) (string, error) {
	f.reads++
	return strconv.Itoa(f.reads), nil
}

func TestSessionMerges_AVerdictThatComesMeanwhileIsJudgedFirst(t *testing.T) {
	for by, w := range leftWorlds(t) {
		t.Run(by, func(t *testing.T) {
			w.act.Reviews = &lateVerdict{}
			res := w.run(t)
			assert.Equal(t, ActionWait, res.Action, res.Reason)
			assert.Empty(t, w.tasks.comments)
			assert.Nil(t, w.recs.rec.FindAutoMerge("alice/portal", 7, sha1))
		})
	}
}
