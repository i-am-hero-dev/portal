package automerge

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
)

// otherTask is a second task linked to the pull request of w, whose branch is not the head.
func otherTask(t *testing.T, w *world) *world {
	t.Helper()
	second := *w.tasks.task
	second.ID, second.Key = bson.NewObjectID(), "DEMO-10"
	pr := model.PR{Repo: "alice/portal", Number: 7, HeadSHA: sha1}
	recs := newRecords(t, w.recs.store, &model.Delivery{TaskID: second.ID, TaskKey: second.Key, ProjectID: second.ProjectID, PRs: []model.PR{pr}})
	act := *w.act
	other := &world{gh: w.gh, tasks: &fakeTasks{task: &second}, recs: recs, keys: w.keys, askedKeys: w.askedKeys, act: &act, in: w.in}
	other.act.Tasks, other.in.TaskID = other.tasks, second.ID.Hex()
	return other
}

// The other task looks while the task of the branch is at the label: it starts no checks.
func TestStartCI_TwoTasksAtOnce(t *testing.T) {
	w := labelWorld(t)
	other := otherTask(t, w)
	w.gh.repo.labelling = func() {
		res := other.run(t)
		assert.Equal(t, ActionBlock, res.Action)
		assert.Contains(t, res.Reason, "is not the task's branch")
	}
	w.run(t)
	assert.Equal(t, []string{sha1}, w.gh.repo.labelled)
}
