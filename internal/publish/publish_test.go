package publish

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const sha = "a1b2c3d4e5f60718293a4b5c6d7e8f9001122334"

// world is the task, its reviews and GitHub in one.
type world struct {
	task        *taskmodel.Task
	reviews     []*taskmodel.Comment
	run         *Run
	onCheck     func()
	tagErr      error
	startErr    int // how many starts of the check fail
	out         bool
	noID        bool // the workflow was started without the id of the yes
	started     int
	ids         map[string]bool
	tagged      []string
	comments    []string
	kinds       []string
	told        map[bson.ObjectID]bool // the ids of the stored comments
	failTell    func() error           // before a comment is stored
	lostAnswers int                    // how many comments are stored with an error
}

func (w *world) GetByID(context.Context, string) (*taskmodel.Task, error) { return w.task, nil }
func (w *world) Comment(_ context.Context, id bson.ObjectID, _, body, kind string) error {
	if w.told[id] {
		return task.ErrCommentExists
	}
	if w.failTell != nil {
		if err := w.failTell(); err != nil {
			return err
		}
	}
	if w.told == nil {
		w.told = map[bson.ObjectID]bool{}
	}
	w.told[id] = true
	w.comments, w.kinds = append(w.comments, body), append(w.kinds, kind)
	if w.lostAnswers > 0 {
		w.lostAnswers--
		return errors.New("no answer from MongoDB")
	}
	return nil
}
func (w *world) Verdicts(context.Context, []bson.ObjectID) ([]*taskmodel.Comment, error) {
	return w.reviews, nil
}
func (w *world) StartCheck(_ context.Context, _ Where, _ Library, c *Check) error {
	w.started++
	w.saw(c)
	if w.startErr > 0 {
		w.startErr--
		return errors.New("no answer from GitHub")
	}
	return nil
}

func (w *world) saw(c *Check) {
	if w.ids == nil {
		w.ids = map[string]bool{}
	}
	w.ids[c.ID] = true
}

func (w *world) CheckRun(_ context.Context, _ Where, _ Library, c *Check) (*Run, error) {
	w.saw(c)
	if w.onCheck != nil {
		w.onCheck()
	}
	return w.run, nil
}
func (w *world) TagVersion(_ context.Context, _ Where, p *taskmodel.Publish) error {
	if w.tagErr != nil {
		return w.tagErr
	}
	w.tagged = append(w.tagged, p.Repo+" "+p.Version+" "+p.SHA)
	return nil
}
func (w *world) Published(context.Context, Where, *taskmodel.Publish) (bool, error) {
	return w.out, nil
}

func review(verdict string) *taskmodel.Comment {
	return &taskmodel.Comment{ID: bson.NewObjectID(), CreatedAt: utc.Now(), AuthorID: "key#codex-1", Review: &taskmodel.Review{Verdict: verdict, SHA: sha}}
}

// accepted: the owner took the recommendation, the review is ok, the check is green.
func accepted() *world {
	now := utc.Now()
	return &world{
		task: &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Status: taskmodel.StatusReview, Questions: []taskmodel.Question{{
			ID: "Q2", Publish: &taskmodel.Publish{Repo: "acme/lib", Version: "v1.2.0", SHA: sha}, Answer: "Yes", AnsweredWith: taskmodel.AnswerRecommended, AnsweredAt: &now,
		}}},
		reviews: []*taskmodel.Comment{review(taskmodel.ReviewOK)},
		run:     &Run{Done: true, OK: true, URL: "https://github.com/acme/private/actions/runs/1"},
		out:     true,
	}
}

func (w *world) publish(t *testing.T) {
	t.Helper()
	a := &Activity{Libraries: []Library{{Repo: "acme/lib", CheckRepo: "acme/private", Workflow: "check.yml"}}, GitHub: w, Tasks: w, Verdicts: w, Log: zap.NewNop()}
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	for name, f := range map[string]any{StartActivity: a.StartCheck, CheckActivity: a.ReadCheck, TagActivity: a.Tag, PublishedActivity: a.IsOut, TellActivity: a.Tell} {
		env.RegisterActivityWithOptions(f, activity.RegisterOptions{Name: name})
	}
	in := newInput("t1", w.task.ID.Hex(), "Q2")
	if w.noID {
		in.Yes = ""
	}
	env.ExecuteWorkflow(Publish, in)
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())
}

func TestPublish_OnTheOwnersYes(t *testing.T) {
	w := accepted()
	w.publish(t)
	assert.Equal(t, []string{"acme/lib v1.2.0 " + sha}, w.tagged)
	require.Len(t, w.comments, 1)
	assert.Contains(t, w.comments[0], "**Published: v1.2.0 of acme/lib.**")
	assert.Equal(t, taskmodel.CommentProgress, w.kinds[0])
}

// Every step, also one that is tried again, names the check by the same id.
func TestPublish_OneIDForOneYes(t *testing.T) {
	w := accepted()
	w.startErr = 2
	w.publish(t)
	assert.Equal(t, 3, w.started)
	assert.Len(t, w.tagged, 1)
	assert.Len(t, w.ids, 1)
	assert.NotContains(t, w.ids, "")
	assert.NotEqual(t, newInput("t1", "t", "Q2").Yes, newInput("t1", "t", "Q2").Yes, "a second press is another yes")
}

// Without the owner's yes to the recommendation nothing is started, and nothing said.
func TestPublish_NothingWithoutTheYes(t *testing.T) {
	for name, change := range map[string]func(q *taskmodel.Question){
		"open":                 func(q *taskmodel.Question) { q.AnsweredAt, q.AnsweredWith, q.Answer = nil, "", "" },
		"in the owner's words": func(q *taskmodel.Question) { q.AnsweredWith = taskmodel.AnswerOwn },
		"recorded by an agent": func(q *taskmodel.Question) { q.AnsweredWith = taskmodel.AnswerChat },
		"agreed by two models": func(q *taskmodel.Question) { q.AnsweredWith = taskmodel.AnswerAgreed },
	} {
		w := accepted()
		change(&w.task.Questions[0])
		w.publish(t)
		assert.Zero(t, w.started, name)
		assert.Empty(t, w.tagged, name)
		assert.Empty(t, w.comments, name)
	}
}

// Whatever is wrong, there is no tag and the task says why.
func TestPublish_RefusalsAreTold(t *testing.T) {
	for want, change := range map[string]func(w *world){
		"has no ok review on DEMO-1 that counts":                           func(w *world) { w.reviews = nil },
		"The check did not pass":                                           func(w *world) { w.run.OK = false },
		"iamhero was updated while this ran":                               func(w *world) { w.noID = true },
		"did not finish within an hour":                                    func(w *world) { w.run = nil },
		"is not a library that iamhero publishes here. Nothing was tagged": func(w *world) { w.task.Questions[0].Publish.Repo = "acme/other" },
		"on another commit":                                                func(w *world) { w.tagErr = errx.Conflict("v1.2.0 is there already, on another commit") },
		"that counts (review_back)": func(w *world) { // the review changed its mind while the check ran
			w.onCheck = func() { w.reviews = append(w.reviews, review(taskmodel.ReviewBack)) }
		},
	} {
		w := accepted()
		change(w)
		w.publish(t)
		assert.Empty(t, w.tagged, want)
		require.Len(t, w.comments, 1, want)
		assert.Contains(t, w.comments[0], "**Not published: v1.2.0 of acme/", want)
		assert.Contains(t, w.comments[0], want)
		assert.Equal(t, taskmodel.CommentBlocker, w.kinds[0], want)
	}
}

func TestPublish_ATagWithoutARelease(t *testing.T) {
	w := accepted()
	w.out = false
	w.publish(t)
	assert.Len(t, w.tagged, 1)
	assert.Contains(t, w.comments[0], "The tag is there, the release is not confirmed")
}

// Another member of the account may ask and answer, but not publish with the
// owner's GitHub connection.
func TestStarter_OnlyTheOwnerOfTheAccount(t *testing.T) {
	ctx := actor.WithOwner(tenant.Set(context.Background(), "alice"), "bob")
	err := (&Starter{}).StartPublish(ctx, "t", "Q1")
	var no *errx.Error
	require.ErrorAs(t, err, &no)
	assert.Equal(t, errx.KindForbidden, no.Kind())
}

func TestAllowed(t *testing.T) {
	w := accepted()
	libs := []Library{{Repo: "acme/lib"}}
	for want, p := range map[string]taskmodel.Publish{
		"not a library":        {Repo: "acme/x", Version: "v1.2.0", SHA: sha},
		"looks like v1.2.3":    {Repo: "acme/lib", Version: "v1.2.0-rc.1", SHA: sha},
		"40 characters":        {Repo: "acme/lib", Version: "v1.2.0", SHA: sha[:12]},
		"has no ok review on ": {Repo: "acme/lib", Version: "v1.2.0", SHA: "b" + sha[1:]},
	} {
		assert.ErrorContains(t, allowed(context.Background(), libs, w, w.task, &p), want)
	}
	assert.NoError(t, allowed(context.Background(), libs, w, w.task, w.task.Questions[0].Publish))
	assert.Error(t, final(errors.New("down")))
}
