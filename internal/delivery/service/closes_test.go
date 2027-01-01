package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/mergeclose"
	"iamhero.dev/internal/prcommits"
	"iamhero.dev/internal/release"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// closing is the look after a merge, with the real rule of closing. It looks when it is
// asked, as the waiter does a moment later.
type closing struct {
	w        *branchWorld
	verdicts map[string][]release.Verdict // by task key
	refused  map[string]string
}

func closingWorld(t *testing.T) (*branchWorld, *closing) {
	t.Helper()
	w := newBranchWorld(t)
	c := &closing{w: w, verdicts: map[string][]release.Verdict{}, refused: map[string]string{}}
	for _, task := range w.tasks {
		task.Status = taskmodel.StatusReview
	}
	w.svc.SetMergeLooks(c)
	return w, c
}

func (c *closing) Look(ctx context.Context, id bson.ObjectID) error {
	a := &mergeclose.Activity{Records: c.w.store, Tasks: c, Rule: c}
	_, err := a.Run(ctx, mergeclose.Input{TenantID: tenant.MustGet(ctx), TaskID: id.Hex()})
	return err
}

func (c *closing) Get(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
	for _, t := range c.w.tasks {
		if t.ID == id {
			return t, nil
		}
	}
	return nil, errx.NotFound("task")
}

func (c *closing) MayCloseUnread(ctx context.Context, t *taskmodel.Task) error {
	d, err := c.w.store.Find(ctx, t.ID)
	if err != nil {
		return err
	}
	delete(c.refused, t.Key)
	if why := release.NotClosable(&release.CloseFacts{Task: t, Delivery: d, Verdicts: c.verdicts[t.Key]}); len(why) > 0 {
		c.refused[t.Key] = why[0]
		return errx.Conflict(why[0])
	}
	return nil
}

func (c *closing) MoveStatus(_ context.Context, t *taskmodel.Task, to string) (bool, error) {
	t.Status = to
	return true, nil
}

func (c *closing) MoveFor(ctx context.Context, seen *taskmodel.Task, to, _ string, _ func(context.Context) (bool, error)) (bool, error) {
	return c.MoveStatus(ctx, seen, to)
}

func (c *closing) Comment(context.Context, bson.ObjectID, string) error { return nil }
func (c *closing) Blocker(context.Context, bson.ObjectID, string) error { return nil }

func (c *closing) ok(key, letter string) {
	c.verdicts[key] = append(c.verdicts[key], release.Verdict{SHA: sha(letter), OK: true, At: c.w.now})
}

func (w *branchWorld) status(key string) string { return w.tasks["u1/"+key].Status }

func (w *branchWorld) openOwn(number int, key, title, head string) {
	w.pull(delivery.PullRequest{Number: number, Action: "opened", Title: title, Body: title, HeadBranch: "hero/" + key, HeadSHA: sha(head), BaseBranch: "main"})
}

// The task closes with its own merge, while the pull request that names it is open.
func TestCloses_ThePullRequestThatMentionsItIsOpen(t *testing.T) {
	w, c := closingWorld(t)
	w.openOwn(3, "DEMO-1", "DEMO-1: x", "a")
	w.openOwn(4, "DEMO-2", "DEMO-2: go on (DEMO-1 at 15:35)", "b")
	c.ok("DEMO-1", "a")
	w.merge(3, "hero/DEMO-1", "c")
	assert.Equal(t, taskmodel.StatusDone, w.status("DEMO-1"), c.refused["DEMO-1"])
	assert.Equal(t, taskmodel.StatusReview, w.status("DEMO-2"))
	assert.Equal(t, 1, w.open("DEMO-2"))
}

// The squash of another task that mentions this one is pushed before this one is looked at.
func TestCloses_TheMergeThatMentionsItCameLater(t *testing.T) {
	for _, message := range []string{"DEMO-2: go on (DEMO-1 at 15:35) (#4)", "Go on (#4)\n\nas in DEMO-1", "DEMO-1 follow-up (#4)", "fix: go on (DEMO-1) (#4)", "Merge pull request #4 from acme/hero/DEMO-2\n\nDEMO-1 follow-up", "fix: go on (DEMO-2)\n\nafter DEMO-1"} {
		t.Run(message, func(t *testing.T) {
			w, c := closingWorld(t)
			w.openOwn(3, "DEMO-1", "DEMO-1: x", "a")
			c.ok("DEMO-1", "a")
			w.now = w.now.Add(time.Minute)
			w.push("main", delivery.PushCommit{SHA: sha("c"), Message: "fix: x (DEMO-1) (#3)"}, delivery.PushCommit{SHA: sha("d"), Message: message})
			w.merge(3, "hero/DEMO-1", "c")
			assert.Equal(t, taskmodel.StatusDone, w.status("DEMO-1"), c.refused["DEMO-1"])
		})
	}
}

// Work of the task that came to the main branch after its ok still asks for one.
func TestCloses_NotWithLaterWorkOfItsOwn(t *testing.T) {
	w, c := closingWorld(t)
	w.openOwn(3, "DEMO-1", "DEMO-1: x", "a")
	c.ok("DEMO-1", "a")
	w.push("main", delivery.PushCommit{SHA: sha("c"), Message: "fix: x (DEMO-1) (#3)"}, delivery.PushCommit{SHA: sha("d"), Message: "fix: more (DEMO-1)"})
	w.merge(3, "hero/DEMO-1", "c")
	assert.Equal(t, taskmodel.StatusReview, w.status("DEMO-1"))
	assert.Contains(t, c.refused["DEMO-1"], "dddddddd has no ok review")
}

// Two tasks in one pull request close with its merge, each with an ok of its own.
func TestCloses_BothTasksOfAPullRequest(t *testing.T) {
	w, c := closingWorld(t)
	w.svc.SetPRTasks(&readAtOnce{w: w, closes: c, list: []prcommits.Commit{commit("a", "fix: one (DEMO-1)"), commit("b", "fix: two (DEMO-2)")}})
	w.push("hero/DEMO-2", delivery.PushCommit{SHA: sha("a"), Message: "fix: one (DEMO-1)"}, delivery.PushCommit{SHA: sha("b"), Message: "fix: two (DEMO-2)"})
	w.shared("opened", "b")
	c.ok("DEMO-1", "a")
	c.ok("DEMO-2", "b")
	assert.Equal(t, taskmodel.StatusReview, w.status("DEMO-1"))
	w.push("main", delivery.PushCommit{SHA: sha("c"), Message: "fix: two small ones (DEMO-2) (#4)\n\n* fix: one (DEMO-1)"})
	w.merged(4, "hero/DEMO-2", "b", "c")
	assert.Equal(t, taskmodel.StatusDone, w.status("DEMO-1"), c.refused["DEMO-1"])
	assert.Equal(t, taskmodel.StatusDone, w.status("DEMO-2"), c.refused["DEMO-2"])
}

// oldTies is a record from before the rule, with these merged pull requests.
func (w *branchWorld) oldTies(prs ...model.PR) context.Context {
	w.t.Helper()
	task := w.tasks["u1/DEMO-1"]
	ctx := tenant.Set(w.t.Context(), "u1")
	d := &model.Delivery{TaskID: task.ID, TaskKey: task.Key, ProjectID: task.ProjectID}
	for i := range prs {
		p := prs[i]
		p.Repo, p.State, p.At = "acme/app", model.PRMerged, w.now.Add(time.Duration(i+1)*time.Minute)
		d.MergePR(&p)
	}
	require.NoError(w.t, w.store.Save(ctx, d))
	return ctx
}

// The start takes the merge of another task out, and its commit asks for no review of
// this task any more, whatever its title says and wherever it went.
func TestCloses_AfterAnOldTieWasTakenOut(t *testing.T) {
	for name, stray := range map[string]model.PR{
		"mentioned at the end":   {Title: "Go on (DEMO-1 at 15:35)"},
		"mentioned at the start": {Title: "DEMO-1 follow-up"},
		"as if it was its work":  {Title: "fix: go on (DEMO-1)"},
		"into another branch":    {Title: "DEMO-1 follow-up", Base: "staging"},
	} {
		t.Run(name, func(t *testing.T) {
			w, c := closingWorld(t)
			stray.Number, stray.Branch, stray.HeadSHA, stray.MergeSHA = 4, "hero/DEMO-2", sha("b"), sha("d")
			w.svc.SetPRTasks(&readAtOnce{w: w, closes: c, list: []prcommits.Commit{commit("b", "Go on after DEMO-1 (DEMO-2)")}})
			ctx := w.oldTies(model.PR{Number: 3, Branch: "hero/DEMO-1", HeadSHA: sha("a"), MergeSHA: sha("c"), Title: "DEMO-1: x"}, stray)
			c.ok("DEMO-1", "a")
			require.NoError(t, c.Look(ctx, w.tasks["u1/DEMO-1"].ID))
			assert.Contains(t, c.refused["DEMO-1"], "dddddddd has no ok review", "this is what held it")

			require.NoError(t, w.svc.UntieStray(t.Context()))
			assert.Equal(t, taskmodel.StatusDone, w.status("DEMO-1"), c.refused["DEMO-1"])
		})
	}
}

// Nothing of the task was merged: that of another task does not close it.
func TestCloses_NotByAnOldTieAlone(t *testing.T) {
	w, c := closingWorld(t)
	w.svc.SetPRTasks(&readAtOnce{w: w, closes: c, list: []prcommits.Commit{commit("b", "fix: two (DEMO-2)")}})
	ctx := w.oldTies(model.PR{Number: 4, Branch: "hero/DEMO-2", HeadSHA: sha("b"), MergeSHA: sha("d"), Title: "DEMO-1 follow-up"})
	c.ok("DEMO-1", "a")
	require.NoError(t, w.svc.UntieStray(t.Context()))
	assert.Equal(t, taskmodel.StatusReview, w.status("DEMO-1"))
	assert.Empty(t, w.rec("DEMO-1").PRs)
	require.NoError(t, c.Look(ctx, w.tasks["u1/DEMO-1"].ID))
	assert.Equal(t, taskmodel.StatusReview, w.status("DEMO-1"))
}

// The branch of another task mentions this one, and brings the main branch along with a
// squash whose title ends with the key.
func TestCloses_APushToTheBranchOfAnotherTask(t *testing.T) {
	w, c := closingWorld(t)
	w.openOwn(3, "DEMO-1", "DEMO-1: x", "a")
	c.ok("DEMO-1", "a")
	squash := delivery.PushCommit{SHA: sha("d"), Message: "fix: go on (DEMO-1) (#4)"}
	w.push("main", delivery.PushCommit{SHA: sha("c"), Message: "fix: x (DEMO-1) (#3)"}, squash)
	squash.Known = true
	w.push("hero/DEMO-2", delivery.PushCommit{SHA: sha("e"), Message: "DEMO-1 follow-up"}, squash)
	w.merge(3, "hero/DEMO-1", "c")
	assert.Equal(t, taskmodel.StatusDone, w.status("DEMO-1"), c.refused["DEMO-1"])
}

func (c *closing) MoveForConflict(ctx context.Context, seen *taskmodel.Task, key string, still func(context.Context) (bool, error)) (bool, error) {
	return c.MoveFor(ctx, seen, taskmodel.StatusInProgress, key, still)
}
