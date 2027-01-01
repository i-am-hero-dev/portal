//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/storage"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// What a silent run was started for is told again, and the owner reads why it failed. One
// that a person stopped after iamhero asked, or that ended well just then, is done.
func TestHandled_ASilentRunLeavesItsEvents(t *testing.T) {
	ses, tid := dockermongo.PackageDatabase(t), "tenant-"+bson.NewObjectID().Hex()
	ctx := tenant.Set(context.Background(), tid)
	for name, c := range map[string]struct {
		run     bson.M
		handled bool
	}{
		"closed by iamhero":     {bson.M{"state": runnermodel.RunFailed, "reason": runnermodel.OrchestratorSilentNotEnded, "timedOut": true}, false},
		"its computer ended it": {bson.M{"state": runnermodel.RunFailed, "reason": runnermodel.OrchestratorSilent, "exitCode": -1, "timedOut": true}, false},
		"the owner stopped it":  {bson.M{"state": runnermodel.RunCleaned, "exitCode": -1, "timedOut": false}, true},
		"it ended well":         {bson.M{"state": runnermodel.RunCleaned, "exitCode": 0, "timedOut": true}, true},
	} {
		t.Run(name, func(t *testing.T) {
			session, tick := bson.NewObjectID(), bson.NewObjectID()
			c.run["orchestrator"] = bson.M{"overdueAt": utc.Now(), "silent": true, "timedOut": c.run["timedOut"]}
			delete(c.run, "timedOut")
			c.run["_id"], c.run["tenantID"], c.run["live"], c.run["cancelRequested"] = session, tid, false, true
			_, err := ses.Collection("agent_runs").InsertOne(ctx, c.run)
			require.NoError(t, err)
			require.NoError(t, storage.New(ses).AddRun(ctx, &model.Run{ProjectID: bson.NewObjectID(), RunID: tick, Role: model.RoleOrchestrator, At: utc.Now(), Turn: model.Turn{Session: session}}))
			ids, err := storage.NewEvents(ses).Handled(ctx, []bson.ObjectID{tick})
			require.NoError(t, err)
			assert.Equal(t, c.handled, len(ids) == 1)
			if !c.handled {
				results, rerr := storage.NewFacts(ses).Results(ctx, []bson.ObjectID{session})
				require.NoError(t, rerr)
				assert.Contains(t, results[session].Failed, "no sign of life for 10 min")
			}
		})
	}
}
