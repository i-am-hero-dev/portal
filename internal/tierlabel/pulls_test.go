package tierlabel_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/taskkey"
)

// share gives a task of another project, of tier infra, a commit in the pull request 7.
func (w *world) share(branchOf string) {
	id := bson.NewObjectID()
	w.other = &taskmodel.Task{ID: id, Key: "OPS-2", ProjectID: bson.NewObjectID(), Tier: &tasktier.Values{Owner: "infra"}}
	branch := "topic"
	if branchOf != "" {
		branch = taskkey.Branch(branchOf)
	}
	w.rec.PRs[0].Branch, w.rec.PRs[0].Work = branch, "abc"
	d := model.Delivery{TaskID: id, TaskKey: "OPS-2", ProjectID: w.other.ProjectID, PRs: []model.PR{w.rec.PRs[0]}}
	w.others = []model.Delivery{d}
}

// Tied by commits of two tasks the pull request has the labels of both. On the branch of one
// of them it is that task's: the other one only wakes its writer.
func TestSync_APullRequestOfAnotherBranch(t *testing.T) {
	w := newWorld(t, 7)
	w.actual("fix")
	w.share("")
	require.NoError(t, w.act.Sync(context.Background(), w.in))
	assert.ElementsMatch(t, []string{"tier:fix", "tier:infra"}, w.labels[7])

	w = newWorld(t, 7)
	w.actual("fix")
	w.share("OPS-2")
	require.NoError(t, w.act.Sync(context.Background(), w.in))
	assert.Zero(t, w.writes)
	assert.Equal(t, []bson.ObjectID{w.other.ID}, w.woke)
}

// Only one of the tasks writes a shared pull request; the other wakes it.
func TestSync_TheSecondTaskOfAPullRequestWakesItsWriter(t *testing.T) {
	w := newWorld(t, 7)
	w.actual("fix")
	w.share("")
	w.others[0].TaskID, w.other.ID = bson.NilObjectID, bson.NilObjectID // the lowest id writes
	require.NoError(t, w.act.Sync(context.Background(), w.in))
	assert.Zero(t, w.writes)
	assert.Equal(t, []bson.ObjectID{bson.NilObjectID}, w.woke)
}

func TestSync_AnUnknownTaskShowsBesideAKnownOne(t *testing.T) {
	w := newWorld(t, 7)
	w.share("")
	require.NoError(t, w.act.Sync(context.Background(), w.in))
	assert.ElementsMatch(t, []string{"tier:unknown", "tier:infra"}, w.labels[7])
}

// The branch names a task that has no record: it stops nobody else.
func TestSync_ABranchNobodyOwnsGoesToTheTiedTasks(t *testing.T) {
	w := newWorld(t, 7)
	w.actual("fix")
	w.rec.PRs[0].Branch, w.rec.PRs[0].Work = taskkey.Branch("OPS-4"), "abc"
	require.NoError(t, w.act.Sync(context.Background(), w.in))
	assert.Equal(t, []string{"tier:fix"}, w.labels[7])
}

func TestSync_ATieThatIsGoneIsNotRevived(t *testing.T) {
	w := newWorld(t, 7)
	w.actual("fix")
	w.untied = true
	require.NoError(t, w.act.Sync(context.Background(), w.in))
	assert.Zero(t, w.writes)
}

func TestSync_NoRepoForTheTierIsUnknown(t *testing.T) {
	w := newWorld(t, 7)
	w.labels[7] = []string{"tier:fix"}
	w.actual("fix")
	w.noRepo = true
	require.NoError(t, w.act.Sync(context.Background(), w.in))
	assert.Equal(t, []string{"tier:unknown"}, w.labels[7])
}

// The event of a reopening can be lost: GitHub is asked whatever the task says.
func TestSync_APullRequestThatTheRecordHasClosed(t *testing.T) {
	for _, status := range []string{taskmodel.StatusReview, taskmodel.StatusDone} {
		w := newWorld(t, 7)
		w.actual("fix")
		w.task.Status, w.rec.PRs[0].State = status, model.PRClosed
		require.NoError(t, w.act.Sync(context.Background(), w.in))
		assert.Equal(t, 1, w.writes, "%s", status)
	}
}

// From the prediction to the tier of the diff, with a label of a person on it.
func TestSync_ThePredictedFixBecomesTheActualRuntime(t *testing.T) {
	w := newWorld(t, 7)
	w.labels[7] = []string{"by alice"}
	w.task.Tier.Predicted = "fix"
	require.NoError(t, w.act.Sync(context.Background(), w.in))
	assert.Equal(t, []string{"by alice", "tier:fix"}, w.labels[7])
	w.actual("runtime")
	require.NoError(t, w.act.Sync(context.Background(), w.in))
	assert.Equal(t, []string{"by alice", "tier:runtime"}, w.labels[7])
}

func TestSync_ADeletedBranchTaskLeavesThePullRequestToTheTied(t *testing.T) {
	w := newWorld(t, 7)
	w.actual("fix")
	w.share("OPS-2")
	w.gone[w.other.ID] = true
	require.NoError(t, w.act.Sync(context.Background(), w.in))
	assert.Equal(t, []string{"tier:fix"}, w.labels[7])
}

// The owner is in a project without access to the repo: another that has the pull request writes.
func TestSync_ARefusedProjectDoesNotStopTheLabels(t *testing.T) {
	w := newWorld(t, 7)
	w.actual("fix")
	w.share("")
	w.noKey[w.other.ProjectID] = true
	require.NoError(t, w.act.Sync(context.Background(), w.in))
	assert.ElementsMatch(t, []string{"tier:fix", "tier:infra"}, w.labels[7])
}

func TestSync_WhoIsTied(t *testing.T) {
	for name, step := range map[string]struct {
		change func(w *world)
		want   []string
	}{
		"only opened": {func(w *world) {
			w.others[0].PRs, w.others[0].Opened = nil, []model.OpenedPR{{Repo: "acme/portal", Number: 7}}
		}, []string{"tier:fix", "tier:infra"}},
		"merged copy":  {func(w *world) { w.others[0].PRs[0].State = model.PRMerged }, []string{"tier:fix"}},
		"another repo": {func(w *world) { w.others[0].PRs[0].Repo = "acme/other" }, []string{"tier:fix"}},
	} {
		w := newWorld(t, 7)
		w.actual("fix")
		w.share("")
		step.change(w)
		require.NoError(t, w.act.Sync(context.Background(), w.in))
		assert.ElementsMatch(t, step.want, w.labels[7], name)
	}
}
