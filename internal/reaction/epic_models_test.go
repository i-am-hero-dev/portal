package reaction

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/runner"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

func TestIndependent(t *testing.T) {
	const opus, sonnet, fable = "claude-opus-5-6", "claude-sonnet-5-6", "claude-fable-5-2"
	assert.Equal(t, sonnet, Independent([]string{opus}), "Codex is free, and no runner walks with it")
	assert.Equal(t, opus, Independent([]string{"GPT-6 Codex"}))
	assert.Equal(t, sonnet, Independent([]string{"gpt-6.3-astra", "claude-opus-5-5[1m]"}), "an older Opus is Opus")
	assert.Equal(t, fable, Independent([]string{"codex", opus, sonnet, "claude-haiku-5-5"}))
	assert.Empty(t, Independent([]string{"codex", opus, sonnet, fable}))
	assert.Empty(t, Independent([]string{opus, sonnet, fable}), "only Codex is left")
}

type epicPast struct {
	codexPast
	landed  []deliverymodel.Delivery
	records []Record
	run     *runnermodel.Run
}

func (e *epicPast) ByTasks(context.Context, []bson.ObjectID) ([]deliverymodel.Delivery, error) {
	return e.landed, nil
}
func (e *epicPast) ByTask(context.Context, bson.ObjectID) ([]Record, error) { return e.records, nil }
func (e *epicPast) Get(context.Context, string, bson.ObjectID) (*runnermodel.Run, error) {
	if e.run == nil {
		return nil, runner.ErrRunNotFound
	}
	return e.run, nil
}

func TestEpicModels_Worked(t *testing.T) {
	const opus, sonnet, haiku, fable = "claude-opus-5-6", "claude-sonnet-5-6", "claude-haiku-5-5", "claude-fable-5-2"
	end, mid := noon.Add(time.Hour), noon.Add(time.Minute)
	task := demoTask()
	ok := func(by, kind string) *taskmodel.Comment {
		return &taskmodel.Comment{AuthorID: by, AuthorType: kind, CreatedAt: end.Add(time.Hour), Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, Late: true}}
	}
	agent := string(actor.TypeAgent)
	for name, c := range map[string]struct {
		change func(*epicPast, *past)
		want   []string // nil = one of them cannot be named
	}{
		"the author and a helper": {func(*epicPast, *past) {}, []string{opus, haiku}},
		"an ok of Codex":          {func(e *epicPast, _ *past) { e.comments = append(e.comments, ok("tok#codex-run-1", agent)) }, []string{opus, haiku, "codex"}},
		"an ok of a hosted Claude": {func(e *epicPast, _ *past) {
			e.comments, e.run = append(e.comments, ok("tok#"+runnermodel.ClaudeReviewer(bson.NewObjectID()), agent)), &runnermodel.Run{TaskID: task.ID, CommitReview: &runnermodel.CommitReview{Model: sonnet}}
		}, []string{opus, haiku, sonnet}},
		"named after a run of another task": {func(e *epicPast, _ *past) {
			e.comments, e.run = append(e.comments, ok("tok#"+runnermodel.ClaudeReviewer(bson.NewObjectID()), agent)), &runnermodel.Run{TaskID: bson.NewObjectID(), CommitReview: &runnermodel.CommitReview{Model: sonnet}}
		}, nil},
		"named after no run": {func(e *epicPast, _ *past) {
			e.comments = append(e.comments, ok("tok#"+runnermodel.ClaudeReviewer(bson.NewObjectID()), agent))
		}, nil},
		"an ok of an automatic review": {func(e *epicPast, _ *past) {
			e.records = []Record{{State: StateOK, Attempts: []Attempt{{Model: opus}, {Model: fable}}}, {State: StateBack, Attempts: []Attempt{{Model: sonnet}}}}
		}, []string{opus, haiku, fable}},
		"a back is no ok": {func(e *epicPast, _ *past) {
			back := ok("tok#codex-1", agent)
			back.Review.Verdict = taskmodel.ReviewBack
			e.comments = append(e.comments, back)
		}, []string{opus, haiku}},
		"an ok of a person":          {func(e *epicPast, _ *past) { e.comments = append(e.comments, ok("alice", "user")) }, []string{opus, haiku}},
		"an ok of nobody known":      {func(e *epicPast, _ *past) { e.comments = append(e.comments, ok("tok#1", agent)) }, nil},
		"an author nobody can name":  {func(_ *epicPast, p *past) { p.used = nil }, nil},
		"a head that is not known":   {func(e *epicPast, _ *past) { e.landed[0].PRs[0].HeadSHA = "" }, nil},
		"nothing came to the branch": {func(e *epicPast, _ *past) { e.landed = nil }, []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			p := &past{
				held: []eventmodel.Interval{{SessionID: "s1", From: noon, To: &end}}, handed: HandOver{At: end},
				used: []eventmodel.SessionUsage{session("s1", answer(mid, opus, false), answer(mid, haiku, true))},
			}
			e := &epicPast{landed: []deliverymodel.Delivery{{
				TaskID: task.ID, Commits: []deliverymodel.Commit{{Repo: "acme/shop", SHA: shaB, OnDefault: true}},
				PRs: []deliverymodel.PR{{Repo: "acme/shop", Number: 7, State: deliverymodel.PRMerged, MergeSHA: shaB, HeadSHA: shaA}},
			}}}
			c.change(e, p)
			w := &Workers{Intervals: p, Usage: usedBy{p}, HandOvers: p, Activity: p.activity(t), Tokens: p, Runs: p}
			commits := finder{&world{commits: map[string][]Commit{"acme/shop": {{SHA: shaA, At: mid}}}}}
			m := &EpicModels{Opinion: &SecondOpinion{Workers: w, Commits: commits, Comments: e, Codex: e}, Records: e, Deliveries: e, Runs: e}
			got, err := m.Worked(tenant.Set(t.Context(), "alice"), []*taskmodel.Task{task})
			if c.want == nil {
				require.ErrorIs(t, err, ErrAuthorUnknown)
				require.ErrorContains(t, err, task.Key)
				return
			}
			require.NoError(t, err)
			assert.ElementsMatch(t, c.want, got)
		})
	}
}
