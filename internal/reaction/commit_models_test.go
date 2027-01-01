package reaction

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

type landed []deliverymodel.Delivery

func (l landed) WithCommits(_ context.Context, shas []string) ([]deliverymodel.Delivery, error) {
	var out []deliverymodel.Delivery
	for i := range l {
		if slices.ContainsFunc(l[i].Commits, func(c deliverymodel.Commit) bool { return slices.Contains(shas, c.SHA) }) {
			out = append(out, l[i])
		}
	}
	return out, nil
}

func TestCommitModels_Wrote(t *testing.T) {
	const opus, haiku = "claude-opus-5-6", "claude-haiku-5-5"
	end, mid := noon.Add(time.Hour), noon.Add(time.Minute)
	task, other := demoTask(), bson.NewObjectID()
	commit := func(sha string) []deliverymodel.Commit {
		return []deliverymodel.Commit{{Repo: "acme/shop", SHA: sha, OnDefault: true}}
	}
	for name, c := range map[string]struct {
		change func(l *landed)
		want   []string // nil = nobody can say
	}{
		"the author and a helper": {func(*landed) {}, []string{opus, haiku}},
		"the work of no task":     {func(l *landed) { *l = nil }, nil},
		"only named by the task":  {func(l *landed) { (*l)[0].Commits[0].Mention = true }, nil},
		"the same in a fork":      {func(l *landed) { (*l)[0].Commits[0].Repo = "alice/shop" }, nil},
		"another task names it": {func(l *landed) {
			*l = append(*l, deliverymodel.Delivery{TaskID: other, Commits: commit(shaB)})
			(*l)[1].Commits[0].Mention = true
		}, []string{opus, haiku}},
		// The commit is not on the default branch by itself, so its author is not looked for.
		"one owner without an author": {func(l *landed) {
			*l = append(*l, deliverymodel.Delivery{TaskID: other, Commits: commit(shaB)})
			(*l)[1].Commits[0].OnDefault = false
		}, nil},
		"work whose commit is gone": {func(l *landed) { (*l)[0].PRs[0].HeadSHA = strings.Repeat("e", 40) }, nil},
		"a task that is gone":       {func(l *landed) { (*l)[0].TaskID = bson.NilObjectID }, nil},
		"merged with a commit of another task": {func(l *landed) {
			(*l)[0].PRs[0].Commits = []string{shaA, shaC}
			*l = append(*l, deliverymodel.Delivery{TaskID: other, Commits: commit(shaC)})
		}, []string{opus, haiku}},
		"merged with a commit of no task": {func(l *landed) { (*l)[0].PRs[0].Commits = []string{shaA, shaC} }, nil},
		"merged with a commit that only names a task": {func(l *landed) {
			(*l)[0].PRs[0].Commits = []string{shaA, shaC}
			*l = append(*l, deliverymodel.Delivery{TaskID: other, Commits: commit(shaC)})
			(*l)[1].Commits[0].Mention = true
		}, nil},
		"a merge whose commits are not listed yet": {func(l *landed) { (*l)[0].PRs[0].Commits = nil }, nil},
		"merged with a commit of a task without an author": {func(l *landed) {
			(*l)[0].PRs[0].Commits = []string{shaA, shaC}
			*l = append(*l, deliverymodel.Delivery{TaskID: other, Commits: commit(shaC)})
			(*l)[1].Commits[0].OnDefault = false
		}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			p := &past{
				held: []eventmodel.Interval{{SessionID: "s1", From: noon, To: &end}}, handed: HandOver{At: end},
				used: []eventmodel.SessionUsage{session("s1", answer(mid, opus, false), answer(mid, haiku, true))},
			}
			e := &epicPast{}
			l := landed{{
				TaskID: task.ID, Commits: append(commit(shaB), deliverymodel.Commit{Repo: "acme/shop", SHA: shaA}),
				PRs: []deliverymodel.PR{{Repo: "acme/shop", Number: 7, State: deliverymodel.PRMerged, MergeSHA: shaB, HeadSHA: shaA, Commits: []string{shaA}}},
			}}
			c.change(&l)
			w := &Workers{Intervals: p, Usage: usedBy{p}, HandOvers: p, Activity: p.activity(t), Tokens: p, Runs: p}
			commits := finder{&world{commits: map[string][]Commit{"acme/shop": {{SHA: shaA, At: mid}, {SHA: shaC, At: mid}}}}}
			m := &CommitModels{
				Epic:       &EpicModels{Opinion: &SecondOpinion{Workers: w, Commits: commits, Comments: e, Codex: e}, Records: e, Deliveries: e, Runs: e},
				Deliveries: l,
				Task: func(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
					if id.IsZero() {
						return nil, errx.NotFound("task not found")
					}
					o := *task
					o.ID = id
					return &o, nil
				},
			}
			got, err := m.Wrote(tenant.Set(t.Context(), "alice"), "acme/shop", shaB)
			if c.want == nil {
				require.ErrorIs(t, err, ErrAuthorUnknown)
				return
			}
			require.NoError(t, err)
			assert.ElementsMatch(t, c.want, got)
		})
	}
}

func TestIndependentClaude(t *testing.T) {
	const opus, sonnet, fable = "claude-opus-5-6", "claude-sonnet-5-6", "claude-fable-5-2"
	assert.Equal(t, opus, IndependentClaude([]string{"gpt-6-codex"}))
	assert.Equal(t, sonnet, IndependentClaude([]string{"claude-opus-5-5[1m]"}))
	assert.Equal(t, fable, IndependentClaude([]string{opus, "codex", sonnet}))
	assert.Empty(t, IndependentClaude([]string{opus, sonnet, "claude-fable-5-0"}), "Codex is no way out here")
}
