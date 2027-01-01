package reaction

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/temporaltest"
)

// pushedWorld is a task that a review of shaA sent back at noon, with the real
// planner and the real look at what was pushed since.
type pushedWorld struct {
	*world
	t         *testing.T
	task      *taskmodel.Task
	said      []*taskmodel.Comment
	github    map[int]deliverymodel.Live
	down      error
	read      int             // how often a pull request was asked to be read
	startedAt []time.Duration // when each of launched was, in a workflow
	launched  []string        // each start of a review as it is asked for: kind and commit
	codex     bool            // a machine hosts Codex
	between   func()          // happens after the look and before the plan
	comments  []string
	plans     int
	waits     []string // newer work whose wait was started again
	log       *zap.Logger
	later     []*taskmodel.Comment // hand-overs that name no commit
	now       func() time.Time     // of the workflow that runs
	from      time.Time            // when it began
	old       bool                 // it began before the wait per line
}

func newPushedWorld(t *testing.T) *pushedWorld {
	w := &pushedWorld{t: t, codex: true, task: demoTask(), github: map[int]deliverymodel.Live{}, world: &world{
		every: true, repos: []string{"acme/shop"}, report: handOver(taskmodel.CommitRef{SHA: shaA}),
		commits: map[string][]Commit{"acme/shop": {{SHA: shaA, At: noon.Add(-time.Hour)}, {SHA: shaB, At: noon.Add(time.Hour)}, {SHA: shaC, At: noon.Add(2 * time.Hour)}}},
		record:  &deliverymodel.Delivery{TaskKey: "DEMO-1"},
	}}
	w.task.Status = taskmodel.StatusInProgress
	w.verdict(taskmodel.ReviewBack, shaA, noon)
	w.onMain(shaA, "feat: prices (DEMO-1)")
	return w
}

func (w *pushedWorld) verdict(v, sha string, at time.Time) *taskmodel.Review {
	r := &taskmodel.Review{Verdict: v, SHA: sha}
	w.said = append(w.said, &taskmodel.Comment{CreatedAt: at, Review: r})
	return r
}

func (w *pushedWorld) onMain(sha, title string) {
	w.record.Commits = append(w.record.Commits, deliverymodel.Commit{Repo: "acme/shop", SHA: sha, Title: title, OnDefault: true})
}

func (w *pushedWorld) openPR(head string) {
	w.record.PRs = []deliverymodel.PR{{Repo: "acme/shop", Number: 7, Branch: "hero/DEMO-1", State: deliverymodel.PROpen, HeadSHA: head}}
	w.github[7] = w.record.PRs[0].Live()
}

func (w *pushedWorld) Get(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
	return w.task, nil
}
func (w *pushedWorld) Verdicts(context.Context, []bson.ObjectID) ([]*taskmodel.Comment, error) {
	return slices.Clone(w.said), nil
}

func (w *pushedWorld) HandOvers(context.Context, bson.ObjectID) ([]*taskmodel.Comment, error) {
	return append(slices.Clone(w.later), w.report), nil
}

func (w *pushedWorld) Head(_ context.Context, _, _ string, number int) (deliverymodel.Live, error) {
	return w.github[number], w.down
}

func (w *pushedWorld) Read(context.Context, bson.ObjectID, string) error {
	w.read++
	return nil
}

// plan is what the plan workflow does with a hand-over or a pushed commit.
func (w *pushedWorld) plan(ctx context.Context, in PlanInput) error {
	w.plans++
	if w.between != nil {
		w.between()
	}
	p := w.planner()
	p.Said, p.Log, p.GitHub, p.Now = w, w.log, w, w.now
	p.Codex = func(context.Context, *taskmodel.Task, string) (bool, error) { return w.codex, nil }
	open, _, err := (&Worker{Planner: p, Pushed: w.pushed()}).planOpen(ctx, w.task, &in, true)
	for _, r := range open {
		w.launched = append(w.launched, r.Review+" "+r.SHA)
		if w.now != nil {
			w.startedAt = append(w.startedAt, w.now().Sub(w.from).Round(time.Second))
		}
	}
	return err
}

func (w *pushedWorld) handOver(sha string) {
	w.report, w.task.Status = handOver(taskmodel.CommitRef{SHA: sha}), taskmodel.StatusReview
	require.NoError(w.t, w.plan(w.t.Context(), PlanInput{TenantID: "alice", Person: "alice"}))
}

func (w *pushedWorld) pushed() *Pushed {
	return &Pushed{Now: w.now, Tasks: w, Verdicts: w, Records: w.world, Commits: finder{w.world}, Deliveries: w.world, GitHub: w, Heads: w, Plan: w.plan, Again: w.again, Runner: func(context.Context, bson.ObjectID) (string, error) { return "bob", nil }}
}

func (w *pushedWorld) look(pushes ...Push) Step {
	w.t.Helper()
	s, err := w.pushed().Look(w.t.Context(), "alice", w.task.ID, pushes)
	require.NoError(w.t, err)
	return s
}

func mainPush(shas ...string) Push {
	return Push{Repo: "Acme/Shop", SHAs: shas, At: noon.Add(time.Hour)}
}

func (w *pushedWorld) again(_ context.Context, _ bson.ObjectID, x delivery.PushedWorkOf) error {
	w.waits = append(w.waits, x.SHAs...)
	return nil
}

func headPush() Push { return Push{Repo: "Acme/Shop", PR: 7, At: noon.Add(time.Hour)} }

type pushedTasks struct {
	deskTasks
	w *pushedWorld
}

func (p pushedTasks) Comment(_ context.Context, _ bson.ObjectID, body string) error {
	p.w.comments = append(p.w.comments, body)
	return nil
}

// push has the workflow told of x, pushed just now.
func (w *pushedWorld) push(env *testsuite.TestWorkflowEnvironment, x Push) {
	x.At = env.Now()
	env.SignalWorkflow(pushedSignal, x)
}

// play runs the workflow from the push on; at makes things happen after a time.
func (w *pushedWorld) play(first Push, at map[time.Duration]func(env *testsuite.TestWorkflowEnvironment)) time.Duration {
	w.t.Helper()
	return w.run(func(env *testsuite.TestWorkflowEnvironment) { w.push(env, first) }, at)
}

// steps is play with every push among the steps, the first at 0.
func (w *pushedWorld) steps(at map[time.Duration]func(env *testsuite.TestWorkflowEnvironment)) {
	w.t.Helper()
	first := at[0]
	delete(at, 0)
	w.run(first, at)
}

func (w *pushedWorld) run(first func(env *testsuite.TestWorkflowEnvironment), at map[time.Duration]func(env *testsuite.TestWorkflowEnvironment)) time.Duration {
	w.t.Helper()
	env := temporaltest.NewEnv()
	w.now = env.Now
	d := newDesk("")
	k := &Worker{Pushed: w.pushed(), Effects: &Effects{Tasks: pushedTasks{deskTasks{d}, w}, Said: d}}
	k.Codex = &Codex{}
	k.Register(env)
	if w.old {
		env.OnGetVersion("wait-per-line", workflow.DefaultVersion, workflow.Version(1)).Return(workflow.DefaultVersion)
	}
	env.RegisterDelayedCallback(func() { first(env) }, 0)
	missed := len(at)
	for after, f := range at {
		env.RegisterDelayedCallback(func() { missed--; f(env) }, after)
	}
	w.from = env.Now()
	env.ExecuteWorkflow(PushedWorkflowName, PushedInput{TenantID: "alice", TaskID: w.task.ID.Hex()})
	require.True(w.t, env.IsWorkflowCompleted())
	require.NoError(w.t, env.GetWorkflowError())
	assert.Zero(w.t, missed, "steps that came after the end and checked nothing")
	return env.Now().Sub(w.from)
}
