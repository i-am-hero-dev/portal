package mcpserver_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

func resolved(v *tasktier.Values, hasRepo bool) tasktier.TaskView {
	set := tasktier.Builtin()
	return tasktier.TaskView{Values: *v, Effective: tasktier.Resolve(v, set, hasRepo), Source: "user", Version: set.Version(), Names: set.Names()}
}

// get_task carries the whole tier block: effective with flags, the three
// values, the actual state, the mismatch mark and the history.
func TestTierView_CarriesValuesFlagsAndHistory(t *testing.T) {
	at := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	v := resolved(&tasktier.Values{
		Predicted: "fix",
		Actual:    tasktier.Actual{State: tasktier.StateComplete, Names: []string{"contract"}},
		History:   []tasktier.Change{{Kind: tasktier.KindActual, Names: []string{"contract"}, By: tasktier.BySystem, At: at, Version: "v1"}},
	}, true)
	srv := tierServer(tiersOf(t, tasktier.Active{}, map[string]tasktier.TaskView{"HERO-1": v}, nil))
	out := mcpserver.TierViewOf(srv, context.Background(), &taskmodel.Task{Key: "HERO-1"})
	require.NotNil(t, out)
	assert.Equal(t, []string{"contract"}, out.Effective)
	assert.Equal(t, "actual", out.From)
	assert.True(t, out.Known)
	assert.True(t, out.PersonCheck)
	assert.False(t, out.Automerge)
	assert.True(t, out.Mismatch)
	assert.Equal(t, "fix", out.Predicted)
	assert.Equal(t, "complete", out.ActualState)
	require.Len(t, out.History, 1)
	assert.Equal(t, "2026-12-17T10:00:00Z", out.History[0].At)
}

func TestTierView_AbsentWithoutRepoOrWiring(t *testing.T) {
	srv := tierServer(tiersOf(t, tasktier.Active{}, map[string]tasktier.TaskView{"HERO-1": resolved(&tasktier.Values{Owner: "fix"}, false)}, nil))
	assert.Nil(t, mcpserver.TierViewOf(srv, context.Background(), &taskmodel.Task{Key: "HERO-1"}))
	assert.Nil(t, mcpserver.TierViewOf(tierServer(nil), context.Background(), &taskmodel.Task{Key: "HERO-1"}))
}

// list_tasks filter: a name matches the effective tier; unknown matches tasks
// without a known tier (an unavailable actual is unknown, not the prediction).
func TestFilterTier(t *testing.T) {
	views := map[string]tasktier.TaskView{
		"A-1": resolved(&tasktier.Values{Owner: "fix"}, true),
		"A-2": resolved(&tasktier.Values{Actual: tasktier.Actual{State: tasktier.StateComplete, Names: []string{"contract"}}}, true),
		"A-3": resolved(&tasktier.Values{Predicted: "fix"}, true), // actual pending: unknown
		"A-4": resolved(&tasktier.Values{Owner: "fix"}, false),    // no repo
	}
	srv := tierServer(tiersOf(t, tasktier.Active{}, views, nil))
	tasks := []*taskmodel.Task{{Key: "A-1"}, {Key: "A-2"}, {Key: "A-3"}, {Key: "A-4"}}
	keys := func(ts []*taskmodel.Task) []string {
		out := make([]string, 0, len(ts))
		for _, x := range ts {
			out = append(out, x.Key)
		}
		return out
	}
	ctx := context.Background()
	assert.Equal(t, []string{"A-1", "A-3"}, keys(mcpserver.FilterTier(srv, ctx, tasks, "fix")))
	assert.Equal(t, []string{"A-2"}, keys(mcpserver.FilterTier(srv, ctx, tasks, "contract")))
	assert.Equal(t, []string{"A-3", "A-4"}, keys(mcpserver.FilterTier(srv, ctx, tasks, "unknown")))
	assert.Len(t, mcpserver.FilterTier(srv, ctx, tasks, ""), 4)
}

// reason is why a task has no predicted tier.
type reason struct {
	why string
	err error
}

// A task with no tier says why; one with a tier does not ask.
func TestTierView_SaysWhyThereIsNoPrediction(t *testing.T) {
	views := map[string]tasktier.TaskView{
		"DEMO-1": resolved(&tasktier.Values{}, true),
		"DEMO-2": resolved(&tasktier.Values{Predicted: "fix"}, true),
		"DEMO-3": resolved(&tasktier.Values{}, false),
	}
	view := func(key string, r reason) *mcpserver.TaskTierView {
		reasons := mocks.NewPredictionReasons(t)
		reasons.EXPECT().WhyNone(mock.Anything, mock.Anything).Return(r.why, r.err).Maybe()
		s := tierServer(tiersOf(t, tasktier.Active{}, views, nil)).WithPredictionReasons(reasons)
		return mcpserver.TierViewOf(s, context.Background(), &taskmodel.Task{Key: key})
	}
	why := reason{why: "set the default repo"}
	assert.Equal(t, "set the default repo", view("DEMO-1", why).NoPrediction)
	assert.Empty(t, view("DEMO-2", why).NoPrediction)

	out := view("DEMO-3", why)
	require.NotNil(t, out, "the project has repos but none in force")
	assert.Equal(t, "none", out.From)
	assert.False(t, out.Known)
	assert.Equal(t, "set the default repo", out.NoPrediction)
	assert.Nil(t, view("DEMO-3", reason{}), "no repo at all: no tier block")

	assert.Empty(t, view("DEMO-1", reason{why: "x", err: errors.New("db")}).NoPrediction)
}

// get_task names the tests to run before the hand-over, "" included.
func TestTierView_Tests(t *testing.T) {
	cmd, none := "npm test -- --changed", ""
	set := tasktier.Set{{Name: "fix", Tests: &cmd}, {Name: "docs", Tests: &none}, {Name: "old"}}
	for name, want := range map[string]string{"fix": `"tests":"npm test -- --changed"`, "docs": `"tests":""`, "old": ""} {
		v := tasktier.TaskView{Effective: tasktier.Resolve(&tasktier.Values{Predicted: name}, set, true)}
		srv := tierServer(tiersOf(t, tasktier.Active{}, map[string]tasktier.TaskView{"DEMO-1": v}, nil))
		out, err := json.Marshal(mcpserver.TierViewOf(srv, context.Background(), &taskmodel.Task{Key: "DEMO-1"}))
		require.NoError(t, err)
		if want == "" {
			assert.NotContains(t, string(out), `"tests"`)
			continue
		}
		assert.Contains(t, string(out), want)
	}
}
