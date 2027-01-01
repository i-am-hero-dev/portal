package web

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/gtd"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/errx"
)

// fakeTiers answers a fixed view per task id.
type fakeTiers map[bson.ObjectID]tasktier.TaskView

func (f fakeTiers) TaskViews(_ context.Context, tasks []*taskmodel.Task) ([]tasktier.TaskView, error) {
	out := make([]tasktier.TaskView, len(tasks))
	for i, t := range tasks {
		out[i] = f[t.ID]
	}
	return out, nil
}

func tierView(applies, known bool, names ...string) tasktier.TaskView {
	return tasktier.TaskView{
		Names:     []string{"fix", "contract"},
		Effective: tasktier.Effective{Applies: applies, Known: known, Names: names},
	}
}

func tierFixture(t *testing.T) (*tierIndex, []*taskmodel.Task) {
	t.Helper()
	tasks := []*taskmodel.Task{{ID: bson.NewObjectID(), Key: "A-1"}, {ID: bson.NewObjectID(), Key: "A-2"}, {ID: bson.NewObjectID(), Key: "A-3"}, {ID: bson.NewObjectID(), Key: "A-4"}}
	h := &Handler{tierViews: fakeTiers{
		tasks[0].ID: tierView(true, true, "fix"),
		tasks[1].ID: tierView(true, true, "contract"),
		tasks[2].ID: tierView(true, false, "fix"), // diff pending: predicted name, unknown for gating
		tasks[3].ID: tierView(false, false),       // no repo
	}}
	ix, err := h.buildTierIndex(context.Background(), nil, tasks, tasks)
	require.NoError(t, err)
	return ix, tasks
}

func keys(ts []*taskmodel.Task) []string {
	out := make([]string, 0, len(ts))
	for _, t := range ts {
		out = append(out, t.Key)
	}
	return out
}

// The tier filter keeps the effective name (also by predicted name while the
// diff is pending), and "unknown" the tasks not known for gating.
func TestTierIndex_Keep(t *testing.T) {
	ix, tasks := tierFixture(t)
	assert.Equal(t, []string{"A-1", "A-3"}, keys(ix.keep(tasks, "fix")))
	assert.Equal(t, []string{"A-2"}, keys(ix.keep(tasks, "contract")))
	assert.Equal(t, []string{"A-3", "A-4"}, keys(ix.keep(tasks, tasktier.Unknown)))
	assert.Len(t, ix.keep(tasks, ""), 4)
}

// The value is an enum: only a name in force or unknown passes.
func TestTierIndex_Validate(t *testing.T) {
	ix, _ := tierFixture(t)
	require.NoError(t, ix.validate(""))
	require.NoError(t, ix.validate("fix"))
	require.NoError(t, ix.validate(tasktier.Unknown))
	err := ix.validate(`<script>alert(1)</script>`)
	require.Error(t, err)
	assert.Equal(t, 422, errx.HTTPStatus(err))
	assert.Contains(t, err.Error(), "fix, contract, unknown")
	var none *tierIndex
	require.Error(t, none.validate("fix"), "tiers not wired: no name is valid")
}

// The chip row counts per name, keeps the active chip, and is absent when no
// listed task has a tier.
func TestTierIndex_Chips(t *testing.T) {
	ix, tasks := tierFixture(t)
	chips := ix.tierChips("/all", gtd.Filter{Tier: "fix"}, tasks)
	labels := make([]string, 0, len(chips))
	for _, c := range chips {
		labels = append(labels, c.Label)
		assert.Equal(t, c.Label == "fix 2", c.Active)
		assert.Equal(t, c.Active, c.Class == "t-s-ink")
	}
	assert.Equal(t, []string{"any", "fix 2", "contract 1", "unknown 2"}, labels)
	assert.Equal(t, "/all?tier=contract", chips[2].Href)
	assert.Equal(t, "/all", chips[0].Href)

	h := &Handler{tierViews: fakeTiers{tasks[3].ID: tierView(false, false)}}
	none, err := h.buildTierIndex(context.Background(), nil, tasks[3:])
	require.NoError(t, err)
	assert.Empty(t, none.tierChips("/all", gtd.Filter{}, tasks[3:]))
}

// The row renders as links, with the help button, and the tier survives in
// the hidden params of the search form.
func TestTierChipRow_Renders(t *testing.T) {
	ix, tasks := tierFixture(t)
	p := ViewPage{Path: "/all", Tier: "fix", TierChips: ix.tierChips("/all", gtd.Filter{Tier: "fix"}, tasks)}
	var buf bytes.Buffer
	require.NoError(t, tierChipRow(p).Render(context.Background(), &buf))
	assert.Contains(t, buf.String(), `href="/all?tier=contract"`)
	assert.Contains(t, buf.String(), `aria-current="true"`)
	assert.Contains(t, buf.String(), `data-dialog-open="help-list-tier"`)
	assert.Equal(t, map[string]string{"tier": "fix"}, hiddenParams(gtd.Filter{Tier: "fix"}))
	assert.True(t, p.filtered())
}

// A search or a context that leaves no task must not make a valid tier look
// unknown: names come from the wide list, the row keeps the active chip.
func TestTierIndex_NarrowedToNothingStillValid(t *testing.T) {
	_, tasks := tierFixture(t)
	h := &Handler{tierViews: fakeTiers{
		tasks[0].ID: tierView(true, true, "fix"), tasks[1].ID: tierView(true, true, "contract"),
	}}
	ix, err := h.buildTierIndex(context.Background(), nil, tasks[:2], nil, nil)
	require.NoError(t, err)
	require.NoError(t, ix.validate("fix"))
	chips := ix.tierChips("/all", gtd.Filter{Tier: "fix"}, nil)
	require.Len(t, chips, 2)
	assert.Equal(t, "fix 0", chips[1].Label)
	assert.True(t, chips[1].Active)
	p := ViewPage{Tier: "fix"}
	assert.True(t, p.filtered())
}
