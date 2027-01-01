package prheads

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/tenant"
)

// labelled is a task with two open pull requests, #3 and #4, that both got a commit.
// GitHub fails for #3 as often as fails says.
func labelled(t *testing.T, fails int) (w *world, a *Activity, asked *[]int) {
	t.Helper()
	w, _ = newWorld("b")
	pr := w.recs.rec.PRs[0]
	pr.HeadSHA, pr.HeadChanges = "b", 1
	other := pr
	other.Number = 4
	w.recs.rec.PRs = []model.PR{pr, other}
	w.recs.rec.Branches[0].LastSHA = "b"
	asked = &[]int{}
	return w, &Activity{GitHub: w, Records: w.recs, Moves: w, Unlabel: func(ctx context.Context, id bson.ObjectID, repo string, n int) error {
		assert.Equal(t, "u1", tenant.Get(ctx))
		assert.Equal(t, w.recs.rec.TaskID, id)
		assert.Equal(t, "acme/app", repo)
		*asked = append(*asked, n)
		if n == 3 && fails > 0 {
			fails--
			return errors.New("502")
		}
		return nil
	}}, asked
}

func TestActivity_APushTakesTheLabelOff(t *testing.T) {
	w, a, asked := labelled(t, 0)
	in := Input{TenantID: "u1", TaskID: w.recs.rec.TaskID.Hex(), Repo: "acme/app"}
	for range 2 {
		require.NoError(t, a.Run(context.Background(), in))
	}
	assert.Equal(t, []int{3, 4}, *asked, "once for a push")
	w.recs.rec.PRs[1].HeadChanges++
	require.NoError(t, a.Run(context.Background(), in))
	assert.Equal(t, []int{3, 4, 4}, *asked)
}

// The reviews know of the push already, and no verdict comes: the label goes all the same.
func TestActivity_ALabelThatStaysIsTakenOffLater(t *testing.T) {
	w, a, asked := labelled(t, 2)
	in := Input{TenantID: "u1", TaskID: w.recs.rec.TaskID.Hex(), Repo: "acme/app"}
	require.ErrorContains(t, a.Run(context.Background(), in), "502")
	assert.Equal(t, []int{3, 4}, *asked, "the other one is not skipped")
	require.Error(t, a.Run(context.Background(), in))
	require.NoError(t, a.Run(context.Background(), in))
	require.NoError(t, a.Run(context.Background(), in))
	assert.Equal(t, []int{3, 4, 3, 3}, *asked)
	assert.Len(t, w.told, 1, "the reviews are told once")
}

// The task of the head branch alone starts the checks, so a push takes the label off for that
// task only: the cleanup of another linked task would cancel its run.
func TestActivity_AnotherTasksBranchKeepsTheLabel(t *testing.T) {
	w, a, asked := labelled(t, 0)
	for i := range w.recs.rec.PRs {
		w.recs.rec.PRs[i].Branch = "hero/DEMO-12"
	}
	require.NoError(t, a.Run(context.Background(), Input{TenantID: "u1", TaskID: w.recs.rec.TaskID.Hex(), Repo: "acme/app"}))
	assert.Empty(t, *asked)
}
