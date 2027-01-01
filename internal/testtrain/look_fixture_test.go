package testtrain_test

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/testtrain"
	"iamhero.dev/internal/testtrain/mocks"
)

type said struct {
	id   bson.ObjectID
	text string
}

// scene is a task and the train of its commit. Its methods say what a look asks next and what
// it is answered; what the look then did is in the fields below.
type scene struct {
	script
	t        *testing.T
	trains   *mocks.Trains
	jobs     *mocks.Results
	tasks    *mocks.Tasks
	train    testtrain.Train
	task     taskmodel.Task
	seen     *taskmodel.Task // as the look read it last
	handOver bson.ObjectID   // the last report of the task
	moving   func()          // runs during the move
	noTaker  string          // why nobody runs a job
	started  []string        // commits whose reviews were started
	comments []said
	told     map[bson.ObjectID]string // by the id of the message
	moves    int
}

func newScene(t *testing.T, sha string, wants ...testtrain.Kind) *scene {
	t.Helper()
	tr := trainOf(sha, wants...)
	return &scene{
		t: t, trains: mocks.NewTrains(t), jobs: mocks.NewResults(t), tasks: mocks.NewTasks(t), train: tr, handOver: tr.HandOver,
		task: taskmodel.Task{ID: taskID, TenantID: "acme", Key: "DEMO-1", Status: taskmodel.StatusReview}, told: map[bson.ObjectID]string{},
	}
}

// handedOver waits for both kinds.
func handedOver(t *testing.T) *scene {
	t.Helper()
	return newScene(t, shaA, kinds()...)
}

func (s *scene) looker() *testtrain.Looker {
	return &testtrain.Looker{
		On: true, Trains: s.trains, Jobs: s.jobs, Tasks: s.tasks,
		NoTaker:  func(context.Context, string) (string, error) { return s.noTaker, nil },
		Review:   func(_ context.Context, tr *testtrain.Train) error { s.started = append(s.started, tr.SHA); return nil },
		HandOver: func(context.Context, bson.ObjectID) (bson.ObjectID, error) { return s.handOver, nil },
		Tell: func(_ context.Context, _ string, _ *taskmodel.Task, id bson.ObjectID, text string) {
			s.told[id] = text
		},
		Link: func(j *testtrain.Job) string { return "https://hero.example/test-jobs/" + j.ID.Hex() },
	}
}

func (s *scene) look() string {
	s.t.Helper()
	step, err := s.looker().Look(s.t.Context(), "acme", s.train.ID)
	require.NoError(s.t, err)
	return step
}

func (s *scene) lookFails(want error) {
	s.t.Helper()
	_, err := s.looker().Look(s.t.Context(), "acme", s.train.ID)
	require.ErrorIs(s.t, err, want)
}

func (s *scene) job(kind, state string) testtrain.Job { return jobOf(&s.train, kind, state) }

// failed is a browser job with two failed tests.
func (s *scene) failed() testtrain.Job {
	j := s.job(browser, testtrain.Failed)
	j.Log = testtrain.TwoFailedLog
	return j
}

func (s *scene) moveTo(status string) {
	s.task.StatusHistory = append(s.task.StatusHistory, taskmodel.StatusChange{From: s.task.Status, To: status})
	s.task.Status = status
}

// plan has the train as it is now; told are the jobs that the task heard about.
func (s *scene) plan(told ...testtrain.Job) *testtrain.Plan { return s.noted(true, told...) }

func (s *scene) noted(told bool, js ...testtrain.Job) *testtrain.Plan {
	tr := s.train // as it is now, also when the test changes it later
	tr.Kinds = slices.Clone(tr.Kinds)
	p := planOf(tr)
	for i := range js {
		p.Say = append(p.Say, testtrain.Note{ID: testtrain.OnceID(taskID, js[i].ID), JobID: js[i].ID, Told: told})
	}
	return p
}

func (s *scene) isTrain() any {
	return mock.MatchedBy(func(tr *testtrain.Train) bool { return tr.ID == s.train.ID })
}

// readsPlan: the train and its plan are loaded.
func (s *scene) readsPlan(p *testtrain.Plan) {
	tr := p.Trains[0]
	s.next(s.trains.EXPECT().Train(mock.Anything, "acme", s.train.ID).Return(&tr, p, nil).Call)
}

func (s *scene) readsJobs(js ...testtrain.Job) {
	s.next(s.jobs.EXPECT().Silent(mock.Anything, s.isTrain(), mock.Anything).Return(nil).Call)
	s.next(s.jobs.EXPECT().Of(mock.Anything, "acme", shop, s.train.SHA).Return(js, nil).Call)
}

func (s *scene) readsTask() {
	seen := s.task
	s.seen = &seen
	s.next(s.tasks.EXPECT().Get(mock.Anything, taskID).Return(s.seen, nil).Call)
}

// reads is the first part of a look.
func (s *scene) reads(p *testtrain.Plan, js ...testtrain.Job) {
	s.readsPlan(p)
	s.readsJobs(js...)
	s.readsTask()
}

func (s *scene) decides(j *testtrain.Job, counts bool) {
	n := &testtrain.Note{ID: testtrain.OnceID(taskID, j.ID), JobID: j.ID}
	s.next(s.trains.EXPECT().Decide(mock.Anything, s.isTrain(), n).Return(counts, nil).Call)
}

// writes: the comment on the job, which is answered with err.
func (s *scene) writes(j *testtrain.Job, err error) {
	s.next(s.jobs.EXPECT().Get(mock.Anything, "acme", j.ID).Return(j, nil).Call)
	s.next(s.tasks.EXPECT().CommentTests(mock.Anything, taskID, testtrain.OnceID(taskID, j.ID), mock.Anything).
		Run(func(_ context.Context, _, id bson.ObjectID, body string) {
			s.comments = append(s.comments, said{id, body})
		}).Return(err).Call)
}

func (s *scene) says(js ...testtrain.Job) {
	for i := range js {
		s.writes(&js[i], nil)
		s.notesTold(&js[i])
	}
}

func (s *scene) notesTold(j *testtrain.Job) {
	s.next(s.trains.EXPECT().Told(mock.Anything, "acme", taskID, testtrain.OnceID(taskID, j.ID)).Return(nil).Call)
}

// hears: the train counts, so the task gets a comment on each job.
func (s *scene) hears(js ...testtrain.Job) {
	for i := range js {
		s.decides(&js[i], true)
	}
	s.readsPlan(s.noted(false, js...))
	s.says(js...)
}

// asksToMove: the store asks whether the failure still counts. For that the plan is read, when
// one is given.
func (s *scene) asksToMove(p *testtrain.Plan, counts bool) {
	s.next(s.tasks.EXPECT().MoveStatusWhile(mock.Anything, s.seen, taskmodel.StatusInProgress, mock.Anything).
		Run(func(ctx context.Context, _ *taskmodel.Task, to string, still func(context.Context) (bool, error)) {
			if s.moving != nil {
				s.moving() // what happens between the call of the store and its question
			}
			ok, err := still(ctx)
			require.NoError(s.t, err)
			assert.Equal(s.t, counts, ok)
			if ok {
				s.moves++
				s.moveTo(to)
			}
		}).Return(counts, nil).Call)
	if p != nil {
		s.readsPlan(p)
	}
}

// refusesToMove is the answer of a store whose task is not as the look read it, or an error.
func (s *scene) refusesToMove(err error) {
	s.next(s.tasks.EXPECT().MoveStatusWhile(mock.Anything, s.seen, taskmodel.StatusInProgress, mock.Anything).Return(false, err).Call)
}
