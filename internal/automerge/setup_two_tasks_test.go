package automerge

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// twoTasks gives the pull request of w to a second task, which other looks at.
// during runs once, after the read number at of the records of the pull request.
func twoTasks(t *testing.T, w *world, older bool, at int) (other *world, during *func()) {
	t.Helper()
	second := *w.tasks.task
	second.ID, second.Key = bson.NewObjectID(), "HERO-10"
	if older {
		second.ID = bson.ObjectID{1}
	}
	reads := 0
	pr := model.PR{Repo: "alice/portal", Number: 7}
	w.recs.rec.PRs = append(w.recs.rec.PRs, pr)
	recs := newRecords(t, w.recs.store, &model.Delivery{TaskID: second.ID, TaskKey: second.Key, ProjectID: second.ProjectID, PRs: []model.PR{pr}})

	act := *w.act
	other = &world{gh: w.gh, tasks: &fakeTasks{task: &second}, recs: recs, keys: w.keys, askedKeys: w.askedKeys, act: &act, in: w.in}
	other.act.Tasks, other.in.TaskID = other.tasks, second.ID.Hex()

	during = new(func())
	w.recs.store.EXPECT().WithPR(mock.Anything, mock.Anything, 7).RunAndReturn(func(context.Context, bson.ObjectID, int) ([]model.Delivery, error) {
		copied := func(r *records) model.Delivery {
			r.mu.Lock()
			defer r.mu.Unlock()
			d := *r.rec
			d.Reruns = append([]model.Rerun(nil), d.Reruns...)
			return d
		}
		out := []model.Delivery{copied(w.recs), copied(recs)}
		reads++
		if f := *during; f != nil && reads == at {
			*during = nil
			f() // after the read, so that the caller decides on what is old now
		}
		return out, nil
	})
	putFirst(&w.recs.store.Mock)
	return other, during
}

func TestSetup_TwoTasksOfOnePullRequest(t *testing.T) {
	for name, tc := range map[string]struct {
		older bool // the second task is the older one
		read  int  // the other look comes after this read of the first one
		off   bool // or while the label is off
	}{
		"the other looks before the write":   {read: 1},
		"both read nothing, the first older": {read: 2},
		"both read nothing, the other older": {older: true, read: 2},
		"while the label is off":             {off: true},
		"before the new run is seen":         {},
	} {
		t.Run(name, func(t *testing.T) {
			w := setupWorld(t, atLogin)
			other, during := twoTasks(t, w, tc.older, tc.read)
			look := func() { other.run(t) }
			switch {
			case tc.off:
				w.gh.repo.unlabelling = look
			case tc.read > 0:
				*during = look
			}
			w.run(t)
			if !tc.off && tc.read == 0 {
				look()
			}
			w.onceByLabel(t, name)
			kept := w.recs.rec
			if bytes.Compare(other.recs.rec.TaskID[:], kept.TaskID[:]) < 0 {
				kept = other.recs.rec
			}
			assert.Len(t, kept.Reruns, 1, "written on the record of the oldest task")
			assert.Equal(t, 1, len(w.recs.rec.Reruns)+len(other.recs.rec.Reruns))
			assert.Empty(t, other.tasks.moves)
			assert.Equal(t, taskmodel.StatusReview, w.tasks.task.Status)
		})
	}
}
