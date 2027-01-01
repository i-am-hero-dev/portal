//go:build integration

package storage

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const crashMarker = "session batch reached crash point"

// The child exits without running cleanup or sending an ACK. The parent
// inspects the real Mongo collection through a different connection.
func TestSessionEvents_Crash(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if uri := os.Getenv("TEST_SESSION_CRASH_MONGO"); uri != "" && os.Getenv("TEST_SESSION_CRASH_RUN") != "" {
		interruptBatch(t, ctx, uri)
		return
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, container.Stop()) })
	ses := container.Session("event_crash")
	require.NoError(t, ses.Connect(ctx))
	t.Cleanup(func() { require.NoError(t, ses.Client().Disconnect(context.Background())) })
	store := NewSessionStore(ses)
	require.NoError(t, store.EnsureIndexes(ctx))
	runs := NewRunStorage(ses)
	executable, err := os.Executable()
	require.NoError(t, err)
	lease := proto.WithLeaseEpoch(ctx, 1)
	t.Run("concurrent replay", func(t *testing.T) {
		runnerID := bson.NewObjectID()
		now := utc.Now()
		run := &model.Run{TenantID: "tenant", TaskID: bson.NewObjectID(), State: model.RunRunning, RunnerID: &runnerID, LeaseEpoch: 1, KeeperSession: true, LastBeatAt: &now}
		require.NoError(t, runs.Create(ctx, run))
		type result struct {
			ack proto.SessionAck
			err error
		}
		results := make(chan result, 8)
		for range cap(results) {
			go func() {
				ack, publishErr := store.Publish(lease, run, []model.SessionEvent{{Key: "h:1", Seq: 1, Payload: "first", Kind: "turn_end", Cost: 0.5}}, model.SessionRange{First: 1, Last: 1})
				results <- result{ack, publishErr}
			}()
		}
		for range cap(results) {
			res := <-results
			require.NoError(t, res.err)
			require.EqualValues(t, 1, res.ack.Confirmed)
		}
		count, countErr := store.coll.CountDocuments(ctx, bson.M{"runID": run.ID})
		require.NoError(t, countErr)
		require.EqualValues(t, 1, count)

		// The price of the turn is on the run once, and is what a task's spend reads.
		seen := tenant.Set(ctx, run.TenantID)
		byTask, costErr := runs.CostRuns(seen, []bson.ObjectID{run.TaskID})
		require.NoError(t, costErr)
		priced := byTask[run.TaskID].Runs
		require.Len(t, priced, 1)
		require.InDelta(t, 0.5, priced[0].Cost().USD, 1e-9)
		require.Zero(t, priced[0].Cost().Unknown)

		// The same run as an older hub left it: a turn it never priced.
		require.NoError(t, runs.Set(ctx, run.TenantID, run.ID, bson.D{{Key: "hosted", Value: bson.M{"seq": int64(1)}}}))
		_, pubErr := store.Publish(lease, run, []model.SessionEvent{{Key: "h:2", Seq: 2, Payload: "second", Kind: "turn_end", Cost: 0.13}}, model.SessionRange{First: 2, Last: 2})
		require.NoError(t, pubErr)
		byTask, costErr = runs.CostRuns(seen, []bson.ObjectID{run.TaskID})
		require.NoError(t, costErr)
		priced = byTask[run.TaskID].Runs
		require.InDelta(t, 0.13, priced[0].Cost().USD, 1e-9)
		require.Equal(t, 1, priced[0].Cost().Unknown, "a lower bound, not the whole price")

		found, listErr := runs.ListByIDs(seen, []bson.ObjectID{run.ID, bson.NewObjectID()})
		require.NoError(t, listErr)
		require.Len(t, found, 1)
		require.Equal(t, run.ID, found[0].ID)
		found, listErr = runs.ListByIDs(tenant.Set(ctx, "other"), []bson.ObjectID{run.ID})
		require.NoError(t, listErr)
		require.Empty(t, found, "another tenant's run")
	})
	for _, phase := range []string{"before", "after"} {
		t.Run(phase, func(t *testing.T) {
			id := bson.NewObjectID()
			now := utc.Now()
			run := &model.Run{TenantID: "tenant", TaskID: bson.NewObjectID(), State: model.RunRunning, RunnerID: &id, LeaseEpoch: 1, KeeperSession: true, LastBeatAt: &now}
			require.NoError(t, runs.Create(ctx, run))
			cmd := exec.CommandContext(ctx, executable, "-test.run=^TestSessionEvents_Crash$")
			cmd.Env = append(os.Environ(), "TEST_SESSION_CRASH_MONGO="+container.URI, "TEST_SESSION_CRASH_DB="+container.Name("event_crash"), "TEST_SESSION_CRASH_RUN="+run.ID.Hex(), "TEST_SESSION_CRASH_PHASE="+phase)
			out, childErr := cmd.CombinedOutput()
			var exit *exec.ExitError
			require.ErrorAs(t, childErr, &exit, string(out))
			require.Contains(t, string(out), crashMarker)
			require.Equal(t, -1, exit.ExitCode(), string(out))
			check := func(want int64) {
				t.Helper()
				scope := bson.M{"runID": run.ID}
				n, countErr := store.coll.CountDocuments(ctx, scope)
				require.NoError(t, countErr)
				require.Equal(t, want, n)
				if n == 1 {
					var saved sessionBatch
					require.NoError(t, store.coll.FindOne(ctx, scope).Decode(&saved))
					require.EqualValues(t, 1, saved.Confirmed)
					require.Len(t, saved.Events, 1)
					require.EqualValues(t, 1, saved.Events[0].Seq)
				}
			}
			if phase == "before" {
				check(0)
			} else {
				check(1)
			}
			restarted := NewSessionStore(ses)
			require.NoError(t, restarted.Recover(ctx, zap.NewNop()))
			check(1)
			ack, publishErr := restarted.Publish(lease, run, []model.SessionEvent{{Key: "h:1", Seq: 1, Payload: "first"}}, model.SessionRange{First: 1, Last: 1})
			require.NoError(t, publishErr)
			require.EqualValues(t, 1, ack.Confirmed)
			check(1)
			// Lose the grant after the service read but before the conditional write.
			require.NoError(t, runs.Set(ctx, run.TenantID, run.ID, bson.D{{Key: "leaseEpoch", Value: 2}}))
			_, publishErr = restarted.Publish(lease, run, []model.SessionEvent{{Key: "h:2", Seq: 2, Payload: "late"}}, model.SessionRange{First: 2, Last: 2})
			require.ErrorIs(t, publishErr, runner.ErrStaleEpoch)
			check(1)
		})
	}
	t.Run("skip broken slots and publish the next batch", func(t *testing.T) {
		bad := sessionBatch{ID: bson.NewObjectID(), Run: bson.NewObjectID(), Tenant: "tenant", Keys: []string{"c:1"}, Expires: utc.Now().Add(time.Hour)}
		good := bad
		good.ID, good.Run = bson.NewObjectID(), bson.NewObjectID()
		// Force an insert collision unrelated to the event keys.
		_, err := store.coll.InsertOne(ctx, bson.M{"_id": bad.ID})
		require.NoError(t, err)
		_, err = store.runs.InsertMany(ctx, []bson.M{
			{"_id": bson.NewObjectID(), "pendingEvents": bson.M{"_id": "invalid"}},
			{"_id": bad.Run, "tenantID": bad.Tenant, "pendingEvents": bad},
			{"_id": good.Run, "tenantID": good.Tenant, "pendingEvents": good},
		})
		require.NoError(t, err)
		core, logs := observer.New(zap.WarnLevel)
		require.NoError(t, store.Recover(ctx, zap.New(core)))
		require.Equal(t, 2, logs.Len())
		require.NoError(t, store.coll.FindOne(ctx, bson.M{"_id": good.ID}).Err())
		n, err := store.runs.CountDocuments(ctx, bson.M{"pendingEvents": bson.M{"$exists": true}})
		require.NoError(t, err)
		require.EqualValues(t, 2, n)
	})
}

func interruptBatch(t *testing.T, ctx context.Context, uri string) {
	t.Helper()
	ses := mg.NewSessionBuilder(uri, os.Getenv("TEST_SESSION_CRASH_DB"))
	require.NoError(t, ses.Connect(ctx))
	id, err := bson.ObjectIDFromHex(os.Getenv("TEST_SESSION_CRASH_RUN"))
	require.NoError(t, err)
	run, err := NewRunStorage(ses).Get(ctx, "tenant", id)
	require.NoError(t, err)
	store := NewSessionStore(ses)
	b := &sessionBatch{ID: bson.NewObjectID(), Tenant: "tenant", Run: id, Epoch: 1, Keys: []string{"c:1", "h:1"}, Events: []model.SessionEvent{{Key: "h:1", Seq: 1, Payload: "first"}}, Confirmed: 1, Expires: utc.Now().Add(time.Hour)}
	pending, err := store.accept(proto.WithLeaseEpoch(ctx, 1), run, b)
	require.NoError(t, err)
	if os.Getenv("TEST_SESSION_CRASH_PHASE") == "after" {
		require.NoError(t, store.insert(ctx, pending))
	}
	self, err := os.FindProcess(os.Getpid())
	require.NoError(t, err)
	_, err = os.Stdout.WriteString(crashMarker)
	require.NoError(t, err)
	require.NoError(t, self.Kill())
	select {} // the signal may arrive a moment later: never finish as a passed test
}
