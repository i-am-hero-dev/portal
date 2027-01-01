package tierlabel_test

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap/zaptest"

	"iamhero.dev/internal/automerge"
	deliverymocks "iamhero.dev/internal/delivery/mocks"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tierlabel"
	"iamhero.dev/internal/tierlabel/mocks"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/taskkey"
)

// world is a task with pull requests whose labels the calls of the mocks change.
type world struct {
	act    *tierlabel.Activity
	in     tierlabel.Input
	task   *taskmodel.Task // its Tier is what is stored
	made   []string        // the labels created, with their colour
	labels map[int][]string
	closed map[int]bool
	writes int
	fail   map[string]error // by "add <label>" or "remove <label>", once
	rec    *model.Delivery
	others []model.Delivery       // records of other tasks that have the same pull requests
	other  *taskmodel.Task        // the task of others
	noRepo bool                   // the tier of the task cannot be resolved to a repo
	woke   []bson.ObjectID        // the writers that were asked for a pass
	untied bool                   // no record has the pull requests any more
	set    tasktier.Set           // the active tiers
	gone   map[bson.ObjectID]bool // deleted tasks
	noKey  map[bson.ObjectID]bool // projects that may not open the repo
}

func newWorld(t *testing.T, numbers ...int) *world {
	id, project := bson.NewObjectID(), bson.NewObjectID()
	w := &world{in: tierlabel.Input{TenantID: "alice", TaskID: id.Hex()}, labels: map[int][]string{}, closed: map[int]bool{}, fail: map[string]error{}, set: tasktier.Builtin(), gone: map[bson.ObjectID]bool{}, noKey: map[bson.ObjectID]bool{}}
	rec := &model.Delivery{TaskID: id, TaskKey: "DEMO-1", ProjectID: project}
	for _, n := range numbers {
		rec.PRs = append(rec.PRs, model.PR{Repo: "acme/portal", Number: n, State: model.PROpen, Branch: taskkey.Branch("DEMO-1"), HeadSHA: "abc"})
	}
	tasks, tiers, records, gh, repo := mocks.NewTasks(t), mocks.NewTiers(t), mocks.NewRecords(t), mocks.NewGitHub(t), mocks.NewRepo(t)
	w.rec = rec
	records.EXPECT().Find(mock.Anything, id).Return(rec, nil).Maybe()
	records.EXPECT().HoldingPR(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, int) ([]model.Delivery, error) {
		if w.untied {
			return nil, nil
		}
		return append([]model.Delivery{*rec}, w.others...), nil
	}).Maybe()
	w.task = &taskmodel.Task{ID: id, Key: "DEMO-1", ProjectID: project, Tier: &tasktier.Values{}}
	tasks.EXPECT().FindByID(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
		if w.gone[id] {
			return nil, errx.NotFound("task not found")
		}
		if id == w.task.ID {
			return w.task, nil
		}
		return w.other, nil
	}).Maybe()
	tiers.EXPECT().TaskView(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, t *taskmodel.Task) (tasktier.TaskView, error) {
		return tasktier.TaskView{Effective: tasktier.Resolve(t.Tier, w.set, !w.noRepo)}, nil
	}).Maybe()
	gh.EXPECT().Open(mock.Anything, "alice", mock.Anything, "acme/portal").RunAndReturn(func(_ context.Context, _ string, id bson.ObjectID, _ string) (tierlabel.Repo, error) {
		if w.noKey[id] {
			return nil, automerge.ErrNoAccess
		}
		return repo, nil
	}).Maybe()
	repo.EXPECT().PullLabels(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, n int) (bool, []string, error) {
		return !w.closed[n], slices.Clone(w.labels[n]), nil
	}).Maybe()
	repo.EXPECT().MakeLabel(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, name, color string) error {
		w.made = append(w.made, name+" "+color)
		return nil
	}).Maybe()
	repo.EXPECT().Label(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, n int, label string) error {
		return w.write("add "+label, func() { w.labels[n] = append(w.labels[n], label) })
	}).Maybe()
	repo.EXPECT().Unlabel(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, n int, label string) error {
		return w.write("remove "+label, func() {
			w.labels[n] = slices.DeleteFunc(w.labels[n], func(l string) bool { return l == label })
		})
	}).Maybe()
	looks := deliverymocks.NewLabelLooks(t)
	looks.EXPECT().Look(mock.Anything, "alice", mock.Anything).RunAndReturn(func(_ context.Context, _ string, id bson.ObjectID) error {
		w.woke = append(w.woke, id)
		return nil
	}).Maybe()
	w.act = &tierlabel.Activity{Tasks: tasks, Tiers: tiers, Records: records, GitHub: gh, Looks: looks, Log: zaptest.NewLogger(t)}
	return w
}

// actual stores the tier of the diff; none clears it.
func (w *world) actual(names ...string) {
	w.task.Tier.Actual = tasktier.Actual{State: tasktier.StateComplete, Names: names}
}

func (w *world) write(call string, do func()) error {
	if err := w.fail[call]; err != nil {
		delete(w.fail, call)
		return err
	}
	w.writes++
	do()
	return nil
}
