//go:build integration

package storage_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Nobody knew the commit of the verdict, so a run was told that the back can be started.
// Then the commit is known. Each step is followed by a run: only the first one after the
// end of a real wait is told, and what nobody waited for tells nobody.
func TestWake_ABackWhoseCommitIsKnownLate(t *testing.T) {
	sha, later1 := strings.Repeat("c", 40), strings.Repeat("d", 40)
	deploy := &taskmodel.HeldReason{Kind: taskmodel.HeldDeploy, Ref: sha[:9]}
	type step struct {
		do   func(r *freedRig, k *taskmodel.Task)
		told bool
	}
	known := func(r *freedRig, k *taskmodel.Task) { r.knows(k, sha) }
	deployed := func(r *freedRig, k *taskmodel.Task) { r.deploys(k, sha) }
	laterDeployed := func(r *freedRig, k *taskmodel.Task) { r.knows(k, later1); r.deploys(k, later1) }
	dateOver := func(r *freedRig, _ *taskmodel.Task) { r.skip += time.Hour }
	rollBack := func(commit string) func(r *freedRig, k *taskmodel.Task) {
		return func(r *freedRig, k *taskmodel.Task) {
			r.record(k, func(d *deliverymodel.Delivery) {
				d.DropDeploy(deliverymodel.EnvProduction, map[string]bool{commit: true}, r.at())
			})
		}
	}
	laterRolledBack, rolledBack := rollBack(later1), rollBack(sha)
	for name, tc := range map[string]struct {
		dated, inTodo bool // dated: the wait ends after an hour at the latest
		steps         []step
	}{
		"the hub never held it": {steps: []step{{do: known}, {do: deployed, told: true}}},
		"the hub held it": {steps: []step{
			{do: func(r *freedRig, k *taskmodel.Task) {
				r.knows(k, sha)
				r.change(k, bson.M{"status": taskmodel.StatusHold, "heldFrom": taskmodel.StatusInProgress, "heldLog": bson.A{taskmodel.HeldChange{At: r.at()}}})
			}},
			{do: func(r *freedRig, k *taskmodel.Task) {
				r.deploys(k, sha)
				r.skip += time.Second
				r.change(k, bson.M{"status": taskmodel.StatusInProgress, "heldFrom": "", "heldLog": append(r.task(k).HeldLog, taskmodel.HeldChange{At: r.at(), Ended: true})})
			}, told: true},
		}},
		"it was live when it became known": {steps: []step{{do: func(r *freedRig, k *taskmodel.Task) {
			r.record(k, func(d *deliverymodel.Delivery) {
				d.AddCommit(&deliverymodel.Commit{Repo: "acme/shop", SHA: sha, OnDefault: true, At: r.at()})
				d.SetDeploy(deliverymodel.Deploy{Env: deliverymodel.EnvProduction, SHA: sha, At: r.at()}, map[string]bool{sha: true})
			})
		}}}},
		"the wait was lifted before the deploy": {steps: []step{{do: func(r *freedRig, k *taskmodel.Task) {
			r.knows(k, sha)
			r.change(k, bson.M{"heldPassed": []string{deploy.ID()}})
		}}, {do: deployed}}},
		"it is in todo":                    {inTodo: true, steps: []step{{do: known}, {do: deployed}}},
		"its date comes before the deploy": {dated: true, steps: []step{{do: known}, {do: dateOver, told: true}, {do: deployed}}},
		"it became known after its date":   {dated: true, steps: []step{{do: dateOver}, {do: known}, {do: deployed}}},
		"it is rolled back after its date": {dated: true, steps: []step{{do: known}, {do: deployed, told: true}, {do: dateOver}, {do: rolledBack}, {do: deployed}}},
		"another commit is rolled back after its date": {dated: true, steps: []step{
			{do: known}, {do: deployed, told: true}, {do: laterDeployed}, {do: dateOver}, {do: laterRolledBack}, {do: laterDeployed},
		}},
		"it is rolled back": {steps: []step{{do: known}, {do: deployed, told: true}, {do: rolledBack}, {do: deployed, told: true}}},
		"a later commit of the task is deployed": {
			steps: []step{{do: known}, {do: laterDeployed, told: true}, {do: deployed}},
		},
		"a later commit was deployed before it became known": {
			steps: []step{{do: laterDeployed}, {do: func(r *freedRig, k *taskmodel.Task) {
				r.record(k, func(d *deliverymodel.Delivery) {
					d.AddCommit(&deliverymodel.Commit{Repo: "acme/shop", SHA: sha, OnDefault: true, At: r.at().Add(-time.Hour)})
				})
			}}, {do: deployed}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newFreed(t)
			w := *deploy
			if tc.dated {
				until := r.at().Add(time.Hour)
				w.Until = &until
			}
			k := r.sentToWait(&w)
			if tc.inTodo {
				r.moves(k, taskmodel.StatusInProgress, taskmodel.StatusTodo)
			}
			require.Equal(t, 1, r.next("DEMO-100"))
			for i, s := range tc.steps {
				r.skip += time.Minute
				s.do(r, k)
				r.skip += time.Minute
				for again := range 2 {
					told := r.next(fmt.Sprintf("DEMO-%d", 101+2*i+again)) > 0
					assert.Equal(t, s.told && again == 0, told, "step %d, run %d", i, again)
				}
			}
		})
	}
}
