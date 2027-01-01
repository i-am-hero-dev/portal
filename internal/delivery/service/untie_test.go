package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/tenant"
)

func (m memStore) WithPRsAnywhere(context.Context) ([]model.Delivery, error) {
	var out []model.Delivery
	for k, d := range m {
		if len(d.PRs) > 0 {
			c := *d
			c.TenantID = k[:len(k)-len(d.TaskID.Hex())]
			out = append(out, c)
		}
	}
	return out, nil
}

// The pull request of the second task mentions the first one, which does not wait for it.
func TestService_ATitleTiesNothing(t *testing.T) {
	w, looks := newBranchWorld(t), &askedLooks{}
	w.svc.SetMergeLooks(looks)
	w.pull(delivery.PullRequest{Number: 3, Action: "opened", HeadBranch: "hero/DEMO-1", HeadSHA: sha("a"), BaseBranch: "main"})
	w.pull(delivery.PullRequest{Number: 4, Action: "opened", Title: "DEMO-2: go on after DEMO-1", Body: "See DEMO-1", HeadBranch: "hero/DEMO-2", HeadSHA: sha("b"), BaseBranch: "main"})
	require.Len(t, w.rec("DEMO-1").PRs, 1)
	assert.Equal(t, 3, w.rec("DEMO-1").PRs[0].Number)
	require.Len(t, w.rec("DEMO-2").PRs, 1)

	w.merge(3, "hero/DEMO-1", "c")
	assert.Equal(t, []bson.ObjectID{w.tasks["u1/DEMO-1"].ID}, looks.tasks, "looked at though the other one is open")
	assert.Len(t, w.rec("DEMO-2").OpenPRs(), 1)
}

// strayWorld has a record from before the rule: #4 of the second task is open on the
// first one too.
func strayWorld(t *testing.T, own ...model.PR) (*branchWorld, *askedLooks) {
	t.Helper()
	w, looks := newBranchWorld(t), &askedLooks{}
	w.svc.SetMergeLooks(looks)
	task := w.tasks["u1/DEMO-1"]
	stray := model.PR{Repo: "acme/app", Number: 4, State: model.PROpen, Title: "DEMO-2 after DEMO-1", Branch: "hero/DEMO-2", HeadSHA: sha("b")}
	require.NoError(t, w.store.Save(tenant.Set(t.Context(), "u1"), &model.Delivery{TaskID: task.ID, TaskKey: task.Key, ProjectID: task.ProjectID, PRs: append(own, stray)}))
	return w, looks
}

func TestUntieStray(t *testing.T) {
	merged := model.PR{Repo: "acme/app", Number: 3, State: model.PRMerged, Branch: "hero/DEMO-1", HeadSHA: sha("a")}
	open := model.PR{Repo: "acme/app", Number: 5, State: model.PROpen, Branch: "hero/DEMO-1", HeadSHA: sha("d")}

	t.Run("its own one is merged", func(t *testing.T) {
		w, looks := strayWorld(t, merged)
		require.NoError(t, w.svc.UntieStray(t.Context()))
		assert.Equal(t, []model.PR{merged}, w.rec("DEMO-1").PRs)
		assert.Equal(t, []bson.ObjectID{w.tasks["u1/DEMO-1"].ID}, looks.tasks)

		require.NoError(t, w.svc.UntieStray(t.Context()))
		assert.Len(t, looks.tasks, 1, "a second start has nothing to do")
	})
	t.Run("another one of its own is open", func(t *testing.T) {
		w, looks := strayWorld(t, merged, open)
		require.NoError(t, w.svc.UntieStray(t.Context()))
		assert.Equal(t, []model.PR{merged, open}, w.rec("DEMO-1").PRs)
		assert.Empty(t, looks.tasks)
	})
	t.Run("the look cannot be asked for", func(t *testing.T) {
		w, looks := strayWorld(t, merged)
		looks.err = errors.New("no temporal")
		require.ErrorContains(t, w.svc.UntieStray(t.Context()), "no temporal")
		assert.Len(t, w.rec("DEMO-1").PRs, 2, "the next start finds it")
		looks.err = nil
		require.NoError(t, w.svc.UntieStray(t.Context()))
		assert.Len(t, w.rec("DEMO-1").PRs, 1)
	})
}

func TestUntieStray_AnEventAtTheSameMoment(t *testing.T) {
	w, _ := strayWorld(t)
	race := &racingStore{memStore: w.store}
	race.between = func() {
		w.pull(delivery.PullRequest{Number: 9, Action: "opened", HeadBranch: "hero/DEMO-1", HeadSHA: sha("d"), BaseBranch: "main"})
	}
	w.svc.cfg.Storage = race
	require.NoError(t, w.svc.UntieStray(t.Context()))
	require.Len(t, w.rec("DEMO-1").PRs, 1)
	assert.Equal(t, 9, w.rec("DEMO-1").PRs[0].Number, "what the event saved is there, the stray one is not")
}
