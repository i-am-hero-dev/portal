package service

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// A verdict on a scenario of the checks is about the heads that the owner's page showed. It is
// refused when the pull requests have others by now, and keeps those of the page.
func TestSetVerdict_AcceptsOnlyTheHeadsOfThePage(t *testing.T) {
	a := task.OpenPull{Repo: "Alice/Portal", Number: 7, Head: "aaa1111"}
	b := task.OpenPull{Repo: "Alice/Portal", Number: 7, Head: "bbb2222"}
	other := task.OpenPull{Repo: "alice/api", Number: 3, Head: "ccc3333"}
	const onA, both = "alice/portal@aaa1111", "alice/api@ccc3333 alice/portal@aaa1111"
	down := errors.New("down")
	for name, c := range map[string]struct {
		tag   string // "" is ci
		seen  string
		pulls stubPulls
		err   error
		want  []string
	}{
		"the head of the page":              {seen: onA, pulls: stubPulls{open: []task.OpenPull{a}}, want: []string{onA}},
		"two pull requests in any order":    {seen: both, pulls: stubPulls{open: []task.OpenPull{a, other}}, want: []string{"alice/api@ccc3333", onA}},
		"pushed since":                      {seen: onA, pulls: stubPulls{open: []task.OpenPull{b}}, err: task.ErrHeadsOutdated},
		"a second pull request since":       {seen: onA, pulls: stubPulls{open: []task.OpenPull{a, other}}, err: task.ErrHeadsOutdated},
		"closed since":                      {seen: onA, err: task.ErrHeadsOutdated},
		"a page that named no heads":        {pulls: stubPulls{open: []task.OpenPull{a}}, err: task.ErrHeadsOutdated},
		"a page that could not read them":   {seen: model.HeadsUnknown, pulls: stubPulls{open: []task.OpenPull{a}}, err: task.ErrHeadsOutdated},
		"cannot be read now":                {seen: onA, pulls: stubPulls{err: down}, err: down},
		"none open, then and now":           {},
		"another tag does not look at them": {tag: "test", seen: onA, pulls: stubPulls{err: down}},
	} {
		t.Run(name, func(t *testing.T) {
			if c.tag == "" {
				c.tag = "ci"
			}
			tk := &model.Task{ID: bson.NewObjectID(), Status: model.StatusReview, Scenarios: []model.Scenario{{ID: "S1", Tag: c.tag}}}
			svc, mem := newScenarioFixture(t, tk)
			svc.SetOpenPulls(&c.pulls)
			_, err := svc.SetVerdict(testCtx(), tk.ID.Hex(), model.ScenarioRevs{Heads: c.seen}, "S1", model.VerdictAccepted, "")
			if c.err != nil {
				require.ErrorIs(t, err, c.err)
				assert.Empty(t, mem.t.Verdicts)
				return
			}
			require.NoError(t, err)
			assert.ElementsMatch(t, c.want, mem.t.Verdicts[0].Heads)
			assert.Equal(t, c.want != nil, mem.t.Verdicts[0].AcceptedFor("alice/portal", "aaa1111"))
			assert.False(t, mem.t.Verdicts[0].AcceptedFor("alice/portal", "bbb2222"))
		})
	}
}

// A push between the comparison and the write is not covered: the verdict names the heads of
// the page, and the next click from that page is refused.
func TestSetVerdict_APushDuringTheClick(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID(), Status: model.StatusReview, Scenarios: []model.Scenario{{ID: "S1", Tag: "ci"}}}
	svc, mem := newScenarioFixture(t, tk)
	pulls := &stubPulls{open: []task.OpenPull{{Repo: "alice/portal", Number: 7, Head: "aaa1111"}}}
	svc.SetOpenPulls(pulls)
	mem.beforeVerdict = func(*model.Task) { pulls.open = []task.OpenPull{{Repo: "alice/portal", Number: 7, Head: "bbb2222"}} }
	seen := model.ScenarioRevs{Heads: "alice/portal@aaa1111"}
	_, err := svc.SetVerdict(testCtx(), tk.ID.Hex(), seen, "S1", model.VerdictAccepted, "")
	require.NoError(t, err)
	require.Equal(t, []string{"alice/portal@aaa1111"}, mem.t.Verdicts[0].Heads)
	_, err = svc.SetVerdict(testCtx(), tk.ID.Hex(), seen, "S1", model.VerdictAccepted, "")
	require.ErrorIs(t, err, task.ErrHeadsOutdated)
}
