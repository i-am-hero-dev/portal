package testtrain_test

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/testtrain"
	"iamhero.dev/internal/testtrain/mocks"
)

// desk is what a planner works with. Its methods say what the planner asks next and what it is
// answered; what the planner stored is in the fields below.
type desk struct {
	script
	t       *testing.T
	source  *mocks.Source
	jobs    *mocks.Queue
	rows    *mocks.Rows
	kinds   []testtrain.Kind // of the repo
	turn    int64
	now     *testtrain.Plan   // as it is read after the trains were stored
	stored  []testtrain.Train // by the last plan
	added   []testtrain.Job   // by the last plan
	watched int
}

func newDesk(t *testing.T) *desk {
	t.Helper()
	return &desk{t: t, source: mocks.NewSource(t), jobs: mocks.NewQueue(t), rows: mocks.NewRows(t), kinds: kinds(), turn: 1, now: &testtrain.Plan{}}
}

func (d *desk) planner() *testtrain.Planner {
	return &testtrain.Planner{Source: d.source, Jobs: d.jobs, Trains: d.rows, Watch: func(context.Context, *testtrain.Train) error { d.watched++; return nil }}
}

// asks is a hand-over of the commits; a new report each time.
func asks(shas ...string) *testtrain.Asked {
	a := &testtrain.Asked{TenantID: "acme", TaskID: taskID, Person: "alice", InReview: true, HandOver: bson.NewObjectID()}
	for _, sha := range shas {
		a.Heads = append(a.Heads, testtrain.Head{Repo: shop, SHA: sha, Commits: []string{sha}})
	}
	return a
}

// tries is one try of the plan activity: the turn, then what the test expects after it.
func (d *desk) tries(a *testtrain.Asked) ([]testtrain.Head, error) {
	d.t.Helper()
	d.turn++
	d.rows.EXPECT().Begin(mock.Anything, "acme", taskID).Return(d.turn, nil).Once()
	turn, err := d.planner().Begin(d.t.Context(), "acme", a.TaskID)
	require.NoError(d.t, err)
	a.Turn, d.added = turn, nil
	return d.planner().Plan(d.t.Context(), a)
}

func (d *desk) plan(a *testtrain.Asked) []testtrain.Head {
	d.t.Helper()
	ready, err := d.tries(a)
	require.NoError(d.t, err)
	return ready
}

func (d *desk) readsPlan(p *testtrain.Plan) {
	d.next(d.rows.EXPECT().Of(mock.Anything, "acme", taskID).Return(p, nil).Call)
}

// readsRepo: the kinds of the shop and the files of its commit.
func (d *desk) readsRepo(sha string, complete bool, files ...string) {
	d.next(d.source.EXPECT().Kinds(mock.Anything, "acme", shop).Return(d.kinds, nil).Call)
	d.next(d.source.EXPECT().Files(mock.Anything, "acme", isHead(sha)).Return(files, complete, nil).Call)
}

func isHead(sha string) any {
	return mock.MatchedBy(func(h *testtrain.Head) bool { return h.SHA == sha })
}

func (d *desk) readsJobs(sha string, js ...testtrain.Job) {
	d.next(d.jobs.EXPECT().Of(mock.Anything, "acme", shop, sha).Return(js, nil).Call)
}

// stores: the trains are written with the turn that was taken before anything was read.
func (d *desk) stores(err error) {
	now := &testtrain.Plan{TaskID: taskID, TenantID: "acme"}
	d.now = now
	turn := d.turn + 1
	d.next(d.rows.EXPECT().Commit(mock.Anything, "acme", taskID, turn, mock.Anything).
		Run(func(_ context.Context, _ string, _ bson.ObjectID, turn int64, trains []testtrain.Train) {
			if err == nil {
				d.stored = slices.Clone(trains)
				now.Trains, now.Gen = d.stored, turn
			}
		}).Return(err).Call)
}

// adds: a job for each of these, a kind and its run, for the task and by this plan.
func (d *desk) adds(sha string, wants ...string) {
	for _, want := range wants {
		d.addsOne(sha, want, nil)
	}
}

func (d *desk) addsOne(sha, want string, err error) {
	turn := d.turn + 1
	d.next(d.jobs.EXPECT().Add(mock.Anything, mock.MatchedBy(func(j *testtrain.Job) bool {
		return j.SHA == sha && fmt.Sprintf("%s %d", j.Kind, j.Run) == want && j.Gen == turn && slices.Equal(j.TaskIDs, []bson.ObjectID{taskID})
	})).Run(func(_ context.Context, j *testtrain.Job) { d.added = append(d.added, *j) }).Return(nil, err).Call)
}

// leaves: the jobs that the plan as it is stored now does not need are dropped.
func (d *desk) leaves() {
	d.readsPlan(d.now)
	d.next(d.jobs.EXPECT().Leave(mock.Anything, d.now).Return(nil).Call)
}

// has is the stored train of a hand-over.
func has(a *testtrain.Asked, sha string) testtrain.Train {
	tr := trainOf(sha, kinds()...)
	tr.HandOver, tr.Round = a.HandOver, a.Round
	return tr
}
