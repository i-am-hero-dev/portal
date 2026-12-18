package mcpserver

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
	srv := tierServer(t, &stubTiers{views: map[string]tasktier.TaskView{"HERO-1": v}})
	out := srv.tierView(context.Background(), &taskmodel.Task{Key: "HERO-1"})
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
	srv := tierServer(t, &stubTiers{views: map[string]tasktier.TaskView{"HERO-1": resolved(&tasktier.Values{Owner: "fix"}, false)}})
	assert.Nil(t, srv.tierView(context.Background(), &taskmodel.Task{Key: "HERO-1"}))
	assert.Nil(t, tierServer(t, nil).tierView(context.Background(), &taskmodel.Task{Key: "HERO-1"}))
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
	srv := tierServer(t, &stubTiers{views: views})
	tasks := []*taskmodel.Task{{Key: "A-1"}, {Key: "A-2"}, {Key: "A-3"}, {Key: "A-4"}}
	keys := func(ts []*taskmodel.Task) []string {
		out := make([]string, 0, len(ts))
		for _, x := range ts {
			out = append(out, x.Key)
		}
		return out
	}
	ctx := context.Background()
	assert.Equal(t, []string{"A-1", "A-3"}, keys(srv.filterTier(ctx, tasks, "fix")))
	assert.Equal(t, []string{"A-2"}, keys(srv.filterTier(ctx, tasks, "contract")))
	assert.Equal(t, []string{"A-3", "A-4"}, keys(srv.filterTier(ctx, tasks, "unknown")))
	assert.Len(t, srv.filterTier(ctx, tasks, ""), 4)
}
