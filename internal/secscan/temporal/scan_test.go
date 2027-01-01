package temporal

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/client"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/internal/secscan/temporal/mocks"
	"iamhero.dev/pkg/logmask"
)

const starts = `exec.Command(name)`

func TestScan_TheFirstOneStoresTheHead(t *testing.T) {
	r := newRig(t)
	r.push(shop, "b", starts)
	r.step(r.on("", ""))
	r.moves(shop, "", "b")
	r.moves(site, "", "x")
	r.ends()
	res := r.scan()
	assert.Empty(t, r.git.reads, "no older commit is read")
	assert.Equal(t, 2, res.Repos)
	assert.Empty(t, res.Problems)
	assert.Equal(t, 1, r.told)
}

func TestScan_ASecretIsFoundAndNeverShown(t *testing.T) {
	r := newRig(t)
	token := logmask.ShapeSamples()[3]
	r.push(shop, "b", `key := "`+token+`"`)
	r.lists(shop, "a", "b", "b")
	r.git.commits[sha("b")].Files[0].Path = "backup/" + token + ".go"
	r.step(r.on("a", "x"))
	r.takesFindings()
	r.moves(shop, "a", "b")
	r.ends()
	res := r.scan()
	require.Len(t, r.found(), 1)
	assert.Contains(t, r.found()[0], "b secret backup/")
	assert.Contains(t, r.found()[0], "***")
	assert.Equal(t, 1, res.Found)

	all := r.findings()
	// What the workflow keeps and what is stored.
	batch, err := r.scans.Read(r.ctx, r.input(), r.id, &secscan.Batch{Repo: shop, SHAs: []string{sha("b")}}, false)
	require.NoError(t, err)
	for _, v := range []any{all, res, batch, r.findings()} {
		raw, err := json.Marshal(v)
		require.NoError(t, err)
		assert.NotContains(t, string(raw), token)
	}
}

func TestStart_TwiceIsOneScan(t *testing.T) {
	r := newRig(t)
	r.push(shop, "b", starts)
	r.lists(shop, "a", "b", "b")
	r.step(r.on("a", "x"))
	r.store.EXPECT().On(mock.Anything).Return([]model.Scan{*r.on("a", "x")}, nil).Twice()
	var ids []string
	temporal := mocks.NewStarter(t)
	temporal.EXPECT().ExecuteWorkflow(mock.Anything, mock.Anything, WorkflowName, r.input()).
		RunAndReturn(func(_ context.Context, o client.StartWorkflowOptions, _ any, _ ...any) (client.WorkflowRun, error) { //nolint:gocritic // the interface
			ids = append(ids, o.ID)
			return nil, nil //nolint:nilnil // nobody reads it
		}).Twice()
	a := &Activities{Scanner: r.scans, Temporal: temporal, Queue: "q"}
	require.NoError(t, a.StartDue(context.Background()))
	require.NoError(t, a.StartDue(context.Background()))
	assert.Equal(t, []string{WorkflowID(r.id.Hex()), WorkflowID(r.id.Hex())}, ids, "one id: Temporal keeps the running one")

	r.takesFindings()
	for range 2 { // and a step that ran twice
		_, err := r.scans.Read(r.ctx, r.input(), r.id, &secscan.Batch{Repo: shop, SHAs: []string{sha("b")}}, false)
		require.NoError(t, err)
	}
	// The store keeps one of two that are the same: TestMongo_AFindingIsStoredOnce.
	all := r.findings()
	require.Len(t, all, 2)
	assert.Equal(t, []string{"b exec b.go", "b exec b.go"}, r.found())
	assert.Equal(t, all[0], all[1])

	r.moves(shop, "a", "b")
	r.ends()
	assert.True(t, r.now.Equal(r.scan().StartedAt))

	done := r.on("b", "x")
	done.Last = &model.Result{StartedAt: r.now}
	r.holds(done)
	r.store.EXPECT().On(mock.Anything).Return([]model.Scan{*done}, nil).Once()
	require.NoError(t, a.StartDue(context.Background()))
	assert.Len(t, ids, 2, "not due again")
	plan, err := a.Begin(context.Background(), r.input())
	require.NoError(t, err)
	assert.True(t, plan.Over, "a start that was late finds it done")
}
