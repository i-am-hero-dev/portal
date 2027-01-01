package automerge

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/delivery/service"
	"iamhero.dev/internal/release"
	taskmodel "iamhero.dev/internal/task/model"
)

// untieWorld: a person merged the head of a task by hand while auto-merge had it as being
// merged, and named another task in the message. That one is merged and has its ok.
type untieWorld struct {
	*world
	t     *testing.T
	named *taskmodel.Task // the other task
	other *records        // of it
	svc   *service.Service
}

func newUntieWorld(t *testing.T) *untieWorld {
	t.Helper()
	w := &untieWorld{world: newWorld(t, taskmodel.StatusReview), t: t}
	merged := w.tasks.task
	merged.Key, w.recs.rec.TaskKey = "DEMO-9", "DEMO-9"
	w.recs.rec.Branches[0].Name, w.gh.repo.pr.HeadRef = "hero/DEMO-9", "hero/DEMO-9"
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	named := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", ProjectID: merged.ProjectID, Status: taskmodel.StatusReview}
	w.named, w.other = named, newRecords(t, w.recs.store, &model.Delivery{
		TaskID: named.ID, TaskKey: named.Key, ProjectID: named.ProjectID,
		PRs:     []model.PR{{Repo: "alice/portal", Number: 3, State: model.PRMerged, HeadSHA: sha2, MergeSHA: sha2}},
		Commits: []model.Commit{{Repo: "alice/portal", SHA: sha2, OnDefault: true, At: at}},
	})
	// A search by the commit of the merge finds DEMO-9, whose pull request it is.
	w.recs.store.EXPECT().WithMerge(ofTenant("u1"), squashSHA).RunAndReturn(w.carried(w.world.recs)).Maybe()
	putFirst(&w.recs.store.Mock)
	w.recs.rec.PRs = []model.PR{{Repo: "alice/portal", Number: 7, State: model.PROpen, HeadSHA: sha1}}
	w.recs.rec.SetAutoMerge(&model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: sha1, Outcome: model.AutoMergeMerging})
	w.gh.repo.pr.Merged, w.gh.repo.pr.Open, w.gh.repo.pr.MergeSHA = true, false, squashSHA
	w.svc = webhooks(t, w.recs.store, "DEMO", merged, named)
	require.Empty(t, w.closable(), "DEMO-1 can be closed before the merge")
	return w
}

// searchFails has the next search by commit fail.
func (w *untieWorld) searchFails() {
	w.recs.store.EXPECT().WithCommits(ofTenant("u1"), []string{squashSHA}).Return(nil, errors.New("find: down")).Once()
	putFirst(&w.recs.store.Mock)
}

// carried is a search that finds these records, as they are then.
func (w *untieWorld) carried(recs ...*records) func(context.Context, string) ([]model.Delivery, error) {
	return func(context.Context, string) (out []model.Delivery, err error) {
		for _, r := range recs {
			out = append(out, *copyOf(w.t, r.rec))
		}
		return out, nil
	}
}

// push is the push of the merge. From then on a search by its commit finds DEMO-1 too.
func (w *untieWorld) push() {
	w.t.Helper()
	w.recs.store.EXPECT().WithCommits(ofTenant("u1"), []string{squashSHA}).RunAndReturn(func(context.Context, []string) ([]model.Delivery, error) {
		return []model.Delivery{*copyOf(w.t, w.recs.rec), *copyOf(w.t, w.other.rec)}, nil
	}).Maybe()
	putFirst(&w.recs.store.Mock)
	require.NoError(w.t, w.svc.Push(context.Background(), &delivery.Push{
		Installation: 1, Repo: "alice/portal", DefaultBranch: "main", Ref: "refs/heads/main", After: squashSHA,
		Commits: []delivery.PushCommit{{SHA: squashSHA, Message: "DEMO-1 follow-up", At: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}},
	}))
}

func (w *untieWorld) closeEvent() {
	w.t.Helper()
	require.NoError(w.t, w.svc.PullRequest(context.Background(), &delivery.PullRequest{
		Installation: 1, Repo: "alice/portal", DefaultBranch: "main", BaseBranch: "main", Number: 7, Title: "fix: nine", Action: "closed",
		State: "closed", Merged: true, HeadBranch: "hero/DEMO-9", HeadSHA: sha1, MergeSHA: squashSHA,
	}))
}

// closable is what keeps the named task from being closed.
func (w *untieWorld) closable() []string {
	return release.NotClosable(&release.CloseFacts{
		Task: w.named, Delivery: w.other.rec,
		Verdicts: []release.Verdict{{TaskKey: "DEMO-1", SHA: sha2, OK: true, At: time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)}},
	})
}

func TestUntie_TheCloseEventNeverComes(t *testing.T) {
	look := func(w *untieWorld) { w.run(w.t) }
	for name, steps := range map[string][]func(*untieWorld){
		"the push, then the merge is recorded": {(*untieWorld).push, look},
		"the merge is recorded, then the push": {look, (*untieWorld).push},
		"the event comes after all":            {(*untieWorld).push, look, (*untieWorld).closeEvent},
		"another look":                         {(*untieWorld).push, look, look},
	} {
		t.Run(name, func(t *testing.T) {
			w := newUntieWorld(t)
			for _, step := range steps {
				step(w)
			}
			assert.Empty(t, w.closable(), "the message of another task's merge asks nothing of DEMO-1")
			assert.True(t, w.recs.rec.HasCommit(squashSHA), "it is the work of DEMO-9")
			assert.Len(t, w.tasks.comments, 1)
		})
	}
}

func TestUntie_ALaterTryCleansUp(t *testing.T) {
	ctx := context.Background()
	t.Run("the cleanup fails after the merge was finished", func(t *testing.T) {
		w := newUntieWorld(t)
		w.push()
		w.searchFails()
		_, err := w.act.Run(ctx, w.in)
		require.Error(t, err)
		require.NotEmpty(t, w.closable())
		w.run(t)
		assert.Empty(t, w.closable())
		assert.Len(t, w.tasks.comments, 1, "the merge is told once")
	})
	t.Run("the merge was finished without its commit", func(t *testing.T) {
		w := newUntieWorld(t)
		w.push()
		w.recs.rec.PRs[0].State = model.PRMerged
		w.recs.rec.SetAutoMerge(&model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: sha1, Outcome: model.AutoMergeMerged})
		w.searchFails()
		_, err := w.act.Run(ctx, w.in)
		require.Error(t, err)
		w.run(t)
		assert.Empty(t, w.closable())
	})
	t.Run("GitHub cannot be read any more, and the gates are off", func(t *testing.T) {
		w := newUntieWorld(t)
		w.push()
		w.searchFails()
		_, err := w.act.Run(ctx, w.in)
		require.Error(t, err)
		w.gh.openErr = errors.New("502")
		w.searchFails()
		require.Error(t, w.act.ReportUnreadable(ctx, w.in, "502"), "the workflow tries the report again")
		require.NoError(t, w.act.ReportUnreadable(ctx, w.in, "502"))
		assert.Empty(t, w.closable())
	})
	t.Run("the comment of the merge fails", func(t *testing.T) {
		w := newUntieWorld(t)
		w.reserves("+a", "ra")
		w.push()
		w.tasks.failNext = 1
		_, err := w.act.Run(ctx, w.in)
		require.Error(t, err)
		assert.Empty(t, w.closable(), "the record names the merge already")
	})
	t.Run("a report finishes it", func(t *testing.T) {
		w := newUntieWorld(t)
		tiers, _ := tierWorld(t, "a.go")
		w.act.Tiers = tiers.act.Tiers
		w.push()
		w.searchFails()
		require.Error(t, w.act.ReportUnreadable(ctx, w.in, "502"))
		require.NoError(t, w.act.ReportUnreadable(ctx, w.in, "502"))
		assert.Empty(t, w.closable())
	})
}

func TestUntie_KeepsWhatIsMoreThanAMessage(t *testing.T) {
	t.Run("shared work", func(t *testing.T) {
		w := newUntieWorld(t)
		w.other.rec.PRs = append(w.other.rec.PRs, model.PR{Repo: "alice/portal", Number: 7, State: model.PRMerged, HeadSHA: sha1, MergeSHA: squashSHA})
		w.push()
		w.run(t)
		assert.NotEmpty(t, w.closable(), "DEMO-1 has the pull request too: its work needs an ok")
	})
	t.Run("merged into a task branch", func(t *testing.T) {
		w := newUntieWorld(t)
		w.recs.rec.PRs[0].Base = "hero/DEMO-1"
		w.push()
		w.run(t)
		assert.True(t, w.other.rec.HasCommit(squashSHA))
	})
}
