package tiercalib

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tierpredict"
)

func done(key, predicted, state string, actual ...string) *taskmodel.Task {
	return &taskmodel.Task{ID: bson.NewObjectID(), Key: key, Status: taskmodel.StatusDone, Tier: &tasktier.Values{
		Predicted: predicted, Actual: tasktier.Actual{State: state, Names: actual},
	}}
}

func TestCompute_CoverageAndAgreement(t *testing.T) {
	tasks := []*taskmodel.Task{
		done("P-1", "contract", tasktier.StateComplete, "contract"),          // exact
		done("P-2", "contract", tasktier.StateComplete, "contract", "infra"), // contains
		done("P-3", "fix", tasktier.StateComplete, "contract"),               // miss
		done("P-4", "fix", tasktier.StateComplete),                           // neutral: fell back, not agreement
		done("P-5", "fix", tasktier.StateUnavailable),                        // unknown
		done("P-6", "fix", tasktier.StateNotApplicable),                      // unknown
		done("P-7", "", tasktier.StateComplete, "infra"),                     // decided, no prediction
		{ID: bson.NewObjectID(), Key: "P-8", Status: taskmodel.StatusDone},   // no tier values: unknown
		{ID: bson.NewObjectID(), Key: "P-9", Status: taskmodel.StatusTodo, Tier: &tasktier.Values{Predicted: "fix", Actual: tasktier.Actual{State: tasktier.StateComplete, Names: []string{"fix"}}}},
	}
	r := Compute(tasks, nil, nil, nil)
	assert.Equal(t, 8, r.Done.N, "a task not done is not counted")
	assert.Equal(t, 4, r.Coverage.Decided.N)
	assert.Equal(t, 1, r.Coverage.Neutral.N)
	assert.Equal(t, 3, r.Coverage.Unknown.N)
	assert.Equal(t, r.Done.N, r.Coverage.Decided.N+r.Coverage.Neutral.N+r.Coverage.Unknown.N)
	assert.Equal(t, 3, r.Total.N(), "the unpredicted task is not in the total")
	assert.Equal(t, 1, r.Unpredicted.N, "no prediction is its own number, not a miss")
	assert.Equal(t, 3+r.Unpredicted.N, r.Coverage.Decided.N)
	require.Len(t, r.ByTier, 2, "no row for tasks without a prediction")
	assert.Equal(t, "contract", r.ByTier[0].Predicted)
	assert.Equal(t, 1, r.ByTier[0].Exact.N)
	assert.Equal(t, 1, r.ByTier[0].Contains.N)
	assert.Equal(t, 1, r.ByTier[1].Miss.N)
}

// Every decided task has no prediction: the table has no rows, and the
// unpredicted number carries them all.
func TestCompute_AllDecidedWithoutPrediction(t *testing.T) {
	r := Compute([]*taskmodel.Task{done("P-1", "", tasktier.StateComplete, "infra"), done("P-2", "", tasktier.StateComplete, "fix")}, nil, nil, nil)
	assert.Empty(t, r.ByTier)
	assert.Equal(t, 0, r.Total.N())
	assert.Equal(t, 2, r.Unpredicted.N)
}

// Only the group asked for keeps its keys, and it keeps all of them: 101
// tasks are all reachable, the last one included.
func TestCompute_WantedGroupKeepsEveryKey(t *testing.T) {
	var tasks []*taskmodel.Task
	for i := 1; i <= 101; i++ {
		tasks = append(tasks, done(fmt.Sprintf("P-%d", i), "fix", tasktier.StateComplete, "fix"))
	}
	want := Group{KindAgree, "fix", "exact"}
	r := Compute(tasks, nil, nil, &want)
	assert.Equal(t, 101, r.Wanted.N)
	require.Len(t, r.Wanted.Keys, 101)
	assert.Equal(t, "P-101", r.Wanted.Keys[100])
	assert.Empty(t, r.Done.Keys, "other numbers keep no keys")

	all := Group{KindTotal, "", "all"}
	assert.Len(t, Compute(tasks, nil, nil, &all).Wanted.Keys, 101)
	cov := Group{KindCoverage, "done", ""}
	assert.Len(t, Compute(tasks, nil, nil, &cov).Wanted.Keys, 101)
}

func TestCompute_OwnerChanges(t *testing.T) {
	mk := func(key string, h ...tasktier.Change) *taskmodel.Task {
		return &taskmodel.Task{ID: bson.NewObjectID(), Key: key, Tier: &tasktier.Values{History: h}}
	}
	pred := func(n string) tasktier.Change {
		return tasktier.Change{Kind: tasktier.KindPredicted, Names: []string{n}}
	}
	own := func(n ...string) tasktier.Change { return tasktier.Change{Kind: tasktier.KindOwner, Names: n} }
	r := Compute([]*taskmodel.Task{
		mk("P-1", pred("fix"), own("security")),
		mk("P-2", pred("fix"), own("security"), own("contract"), own()),
		mk("P-3", own("fix")),
		mk("P-4", pred("fix"), own("fix")), // same as predicted: no change
	}, nil, nil, nil)
	got := map[string]int{}
	for _, c := range r.OwnerChanges {
		got[EncodeRef(c.From)+">"+EncodeRef(c.To)] = c.N
	}
	assert.Equal(t, map[string]int{
		"tier:fix>tier:security":      2,
		"tier:security>tier:contract": 1,
		"tier:contract>cleared":       1,
		"none>tier:fix":               1,
	}, got)
	assert.Equal(t, "tier:fix>tier:security", EncodeRef(r.OwnerChanges[0].From)+">"+EncodeRef(r.OwnerChanges[0].To), "most frequent first")
}

// "none" and "cleared" are valid tier names: they are not mixed up with
// having no tier or removing it.
func TestCompute_OwnerChangesWithTiersNamedNoneAndCleared(t *testing.T) {
	mk := func(key string, h ...tasktier.Change) *taskmodel.Task {
		return &taskmodel.Task{ID: bson.NewObjectID(), Key: key, Tier: &tasktier.Values{History: h}}
	}
	own := func(n ...string) tasktier.Change { return tasktier.Change{Kind: tasktier.KindOwner, Names: n} }
	r := Compute([]*taskmodel.Task{
		mk("P-1", own("cleared"), own()), // sets the tier "cleared", then removes it
		mk("P-2", own("none")),           // sets the tier "none" where nothing was
	}, nil, nil, nil)
	got := map[string]bool{}
	for _, c := range r.OwnerChanges {
		got[EncodeRef(c.From)+">"+EncodeRef(c.To)] = true
	}
	assert.Equal(t, map[string]bool{
		"none>tier:cleared":    true,
		"tier:cleared>cleared": true,
		"none>tier:none":       true,
	}, got)
}

func TestCompute_Splits(t *testing.T) {
	a, b, c, d := &taskmodel.Task{ID: bson.NewObjectID(), Key: "P-1"}, &taskmodel.Task{ID: bson.NewObjectID(), Key: "P-2"}, &taskmodel.Task{ID: bson.NewObjectID(), Key: "P-3"}, &taskmodel.Task{ID: bson.NewObjectID(), Key: "P-4"}
	runs := []*tierpredict.Run{ // the store lists only runs that proposed a split
		{TaskID: a.ID.Hex(), State: tierpredict.StateAccepted},
		{TaskID: b.ID.Hex(), State: tierpredict.StateRefused},
		{TaskID: c.ID.Hex(), State: tierpredict.StateProposed},
		{TaskID: d.ID.Hex(), State: tierpredict.StateSuperseded},
		{TaskID: d.ID.Hex(), State: tierpredict.StateSuperseded}, // a task counts once
		{TaskID: bson.NewObjectID().Hex(), State: tierpredict.StateAccepted},
	}
	want := Group{KindSplit, "replaced", ""}
	r := Compute([]*taskmodel.Task{a, b, c, d}, runs, nil, &want)
	s := r.Splits
	assert.Equal(t, 1, s.Accepted.N)
	assert.Equal(t, 1, s.Refused.N)
	assert.Equal(t, 1, s.Waiting.N)
	assert.Equal(t, 1, s.Replaced.N)
	assert.Equal(t, []string{"P-4"}, r.Wanted.Keys)
}

// The labelled sample plugs in through Labels: agreement with the owner is a
// number of its own, and absent without labels.
func TestCompute_Labels(t *testing.T) {
	tasks := []*taskmodel.Task{done("P-1", "fix", tasktier.StateComplete), done("P-2", "fix", tasktier.StateComplete), done("P-3", "", tasktier.StateComplete), done("P-4", "addition", tasktier.StateComplete)}
	assert.Nil(t, Compute(tasks, nil, nil, nil).Labels)
	l := Compute(tasks, nil, []Label{{"P-1", "fix"}, {"P-2", "addition"}, {"P-3", "fix"}, {"P-9", "fix"}}, nil).Labels
	require.NotNil(t, l)
	assert.Equal(t, 2, l.Labelled, "unpredicted and unknown tasks are not compared")
	assert.Equal(t, 1, l.Agree)
	none := Compute(tasks, nil, []Label{{"P-9", "fix"}}, nil).Labels
	require.NotNil(t, none)
	assert.Equal(t, 1, none.Sample)
	assert.Zero(t, none.Labelled, "a label whose task has no prediction is not compared")
}

func TestParseGroup(t *testing.T) {
	for _, g := range []Group{
		{KindCoverage, "done", ""}, {KindAgree, "fix", "miss"}, {KindTotal, "", "all"}, {KindNoPred, "", ""},
		{KindOwner, "none", "tier:cleared"}, {KindSplit, "waiting", ""}, {KindLabel, "fix", "agree"},
	} {
		got, err := ParseGroup(g.Kind, g.A, g.B)
		require.NoError(t, err, g)
		assert.Equal(t, g, got)
		assert.NotEmpty(t, g.Title())
	}
	for _, g := range []Group{
		{"", "", ""}, {KindCoverage, "x", ""}, {KindAgree, "", "exact"}, {KindAgree, "fix", "all"}, {KindTotal, "fix", "all"},
		{KindOwner, "fix", "none"}, {KindSplit, "x", ""}, {"bogus", "a", "b"},
	} {
		_, err := ParseGroup(g.Kind, g.A, g.B)
		assert.Error(t, err, g)
	}
}
