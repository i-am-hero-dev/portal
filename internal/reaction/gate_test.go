package reaction

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

type listed []Record

func (l listed) ByTask(context.Context, bson.ObjectID) ([]Record, error) { return l, nil }

func rec(sha, state string) Record {
	return Record{Repo: "acme/shop", SHA: sha, Commits: []string{sha}, Review: tasktier.ReviewCheck, Holds: tasktier.HoldsBoth, State: state}
}

func gateOf(w *world, rs ...Record) (*Gate, *[]Head) {
	var asked []Head
	return &Gate{Records: listed(rs), Plan: w.planner(), Ask: func(_ context.Context, _ *taskmodel.Task, h Head) error {
		asked = append(asked, h)
		return nil
	}}, &asked
}

func TestMergeHold(t *testing.T) {
	on := &world{every: true}
	for name, tc := range map[string]struct {
		w       *world
		records []Record
		why     string
		settled bool
		asks    bool
	}{
		"off by default":              {w: &world{}},
		"ok":                          {w: on, records: []Record{rec(shaA, StateOK)}},
		"still reviewed":              {w: on, records: []Record{rec(shaA, StateRequested)}, why: "is not done yet"},
		"sent back":                   {w: on, records: []Record{rec(shaA, StateBack)}, why: "said back", settled: true},
		"nobody could":                {w: on, records: []Record{rec(shaA, StateExpired)}, why: "got no reviewer", settled: true},
		"a later commit after the ok": {w: on, records: []Record{rec(shaB, StateOK)}, why: "has not started yet", asks: true},
		"a setting turned off later":  {w: &world{}, records: []Record{rec(shaA, StateBack)}, why: "said back", settled: true},
	} {
		t.Run(name, func(t *testing.T) {
			g, asked := gateOf(tc.w, tc.records...)
			h, err := g.MergeHold(t.Context(), demoTask(), "Acme/Shop", shaA, nil)
			require.NoError(t, err)
			if tc.why == "" {
				assert.Empty(t, h.Why)
			} else {
				assert.Contains(t, h.Why, tc.why)
			}
			assert.Equal(t, tc.settled, h.Settled)
			assert.Equal(t, tc.asks, len(*asked) == 1)
		})
	}
}

func TestAnAdvisoryReviewHoldsNoMerge(t *testing.T) {
	r := rec(shaA, StateBack)
	r.Holds = tasktier.HoldsNone
	g, _ := gateOf(&world{gates: true, reactions: []tasktier.Reaction{{Review: tasktier.ReviewCheck, Holds: tasktier.HoldsNone}}}, r)
	h, err := g.MergeHold(t.Context(), demoTask(), "acme/shop", shaA, nil)
	require.NoError(t, err)
	assert.Empty(t, h.Why)
}

func TestHoldsClose(t *testing.T) {
	stale := rec(shaA, StateBack)
	stale.Stale = true
	reported := handOver(taskmodel.CommitRef{SHA: shaA})
	for name, tc := range map[string]struct {
		w       *world
		records []Record
		why     string
	}{
		"off by default":             {w: &world{report: reported}},
		"ok":                         {w: &world{every: true, report: reported}, records: []Record{rec(shaA, StateOK)}},
		"sent back":                  {w: &world{every: true, report: reported}, records: []Record{rec(shaA, StateBack)}, why: "said back"},
		"handed over, no review yet": {w: &world{every: true, report: reported}, why: "has none yet"},
		"a tier's review, not started": {
			w:       &world{gates: true, reactions: []tasktier.Reaction{{Review: tasktier.ReviewSecurity, Holds: tasktier.HoldsClose}}, report: reported},
			records: []Record{rec(shaA, StateOK)}, why: "needs a security review",
		},
		"the tier only holds the merge": {w: &world{gates: true, reactions: []tasktier.Reaction{{Review: tasktier.ReviewCheck, Holds: tasktier.HoldsMerge}}, report: reported}},
		"the diff is still read":        {w: &world{pending: true, gates: true, report: reported}, why: "still being read"},
		"a push after the ok": {
			w:       &world{every: true, repos: []string{"acme/shop"}, report: reported, record: &deliverymodel.Delivery{PRs: []deliverymodel.PR{openPR(1, shaB)}}},
			records: []Record{rec(shaA, StateOK)}, why: "the PR head b2b2b2b2",
		},
		"a newer commit has the ok": {w: &world{every: true, report: reported}, records: []Record{rec(shaB, StateOK), stale}},
		"no code at all":            {w: &world{every: true}},
	} {
		t.Run(name, func(t *testing.T) {
			g, _ := gateOf(tc.w, tc.records...)
			why, err := g.HoldsClose(t.Context(), demoTask())
			require.NoError(t, err)
			if tc.why == "" {
				assert.Empty(t, why)
				return
			}
			assert.Contains(t, why, tc.why)
		})
	}
}

// A review was asked for as advice; then the setting made it a must. What it
// holds counts at once, before the stored record says so.
func TestAReviewThatBecomesAMustHoldsAtOnce(t *testing.T) {
	advice := func(state string) Record {
		r := rec(shaA, state)
		r.Holds = tasktier.HoldsNone
		return r
	}
	tier := func(holds string) *world {
		return &world{gates: true, reactions: []tasktier.Reaction{{Review: tasktier.ReviewCheck, Holds: holds}}}
	}
	both := &world{every: true, gates: true, reactions: []tasktier.Reaction{{Review: tasktier.ReviewCheck, Holds: tasktier.HoldsNone}}}
	for name, tc := range map[string]struct {
		w            *world
		state        string
		merge, shut  string // "" = goes through
		settled, ask bool
	}{
		"setting on, still reviewed": {w: both, state: StateRequested, merge: "is not done yet", shut: "is not done yet", ask: true},
		"setting on, sent back":      {w: both, state: StateBack, merge: "said back", shut: "said back", settled: true, ask: true},
		"setting on, nobody":         {w: both, state: StateExpired, merge: "got no reviewer", shut: "got no reviewer", settled: true, ask: true},
		"setting on, ok":             {w: both, state: StateOK},
		"the tier holds merge now":   {w: tier(tasktier.HoldsMerge), state: StateRequested, merge: "is not done yet", ask: true},
		"the tier holds close now":   {w: tier(tasktier.HoldsClose), state: StateRequested, shut: "is not done yet"},
		"still advice":               {w: tier(tasktier.HoldsNone), state: StateBack},
	} {
		t.Run(name, func(t *testing.T) {
			tc.w.report = handOver(taskmodel.CommitRef{SHA: shaA})
			g, asked := gateOf(tc.w, advice(tc.state))
			h, err := g.MergeHold(t.Context(), demoTask(), "acme/shop", shaA, nil)
			require.NoError(t, err)
			why, err := g.HoldsClose(t.Context(), demoTask())
			require.NoError(t, err)
			for got, want := range map[*string]string{&h.Why: tc.merge, &why: tc.shut} {
				assert.Equal(t, want == "", *got == "", *got)
				assert.Contains(t, *got, want)
			}
			assert.Equal(t, tc.settled, h.Settled)
			assert.Equal(t, tc.ask, len(*asked) == 1, "planned again")
		})
	}
}

// A force push took the PR back to a commit whose review was stopped.
func TestAStoppedReviewOfTheHeadIsAskedForAgain(t *testing.T) {
	r := rec(shaA, StateRequested)
	r.Stale = true
	g, asked := gateOf(&world{every: true}, r)
	h, err := g.MergeHold(t.Context(), demoTask(), "acme/shop", shaA, nil)
	require.NoError(t, err)
	assert.Contains(t, h.Why, "is not done yet")
	assert.Len(t, *asked, 1)
}

// The hub says so when it finds a record that holds less than it has to, so the
// record gets its hold also in a project without auto-merge.
func TestHoldsClose_HasAWeakRecordPlannedAgain(t *testing.T) {
	advice := rec(shaA, StateBack)
	advice.Holds = tasktier.HoldsNone
	for name, tc := range map[string]struct {
		r    Record
		want int
	}{"advice": {advice, 1}, "holds already": {rec(shaA, StateBack), 0}} {
		t.Run(name, func(t *testing.T) {
			g, _ := gateOf(&world{every: true, report: handOver(taskmodel.CommitRef{SHA: shaA})}, tc.r)
			again := 0
			g.Again = func(context.Context, bson.ObjectID) error { again++; return nil }
			why, err := g.HoldsClose(t.Context(), demoTask())
			require.NoError(t, err)
			assert.Contains(t, why, "said back")
			assert.Equal(t, tc.want, again)
		})
	}
}
