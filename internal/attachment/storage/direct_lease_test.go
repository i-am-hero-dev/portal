//go:build integration

package storage_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
	runnerstorage "iamhero.dev/internal/runner/storage"
)

// The lease of a staged grant goes through MongoDB to the waiter, which has no request to read
// it from: a grant of a run that was leased again since publishes nothing.
func TestDirectRun_KeepsTheLeaseOfItsGrant(t *testing.T) {
	for name, tc := range map[string]struct {
		leasedNow int
		stale     bool
	}{"same lease": {3, false}, "leased again": {4, true}} {
		t.Run(name, func(t *testing.T) {
			store, objects := newDirectStore(t)
			mockJobs, jobs := newDirectJobs(t)
			s := newSvc(t).WithBlobs(store).WithDirectUploads(mockJobs)
			tid, task, runnerID := bson.NewObjectID().Hex(), bson.NewObjectID(), bson.NewObjectID()
			ctx := ctxFor(tid)
			runs := runnerstorage.NewRunStorage(testSession(t))
			run := &model.Run{TenantID: tid, TaskID: task, RunnerID: &runnerID,
				State: model.RunRunning, Mode: model.ModeAuto, LeaseEpoch: 3}
			require.NoError(t, runs.Create(ctx, run))
			prep, err := s.PrepareRunUpload(ctx, task,
				attachment.RunUpload{RunID: run.ID, RunnerID: runnerID, LeaseEpoch: 3}, "late.txt", 4)
			require.NoError(t, err)
			objects.data[objects.key] = []byte("late")
			require.NoError(t, runs.Set(ctx, tid, run.ID, bson.D{{Key: "leaseEpoch", Value: tc.leasedNow}}))

			waiter := newSvc(t).WithBlobs(store).WithDirectUploads(mockJobs)
			waiter.WithRunPublisher(service.RunUploadPublisher(runs, func(string, string) {}))
			require.NoError(t, verifyDirect(t, waiter, jobs.in))

			token := strings.TrimSuffix(strings.TrimPrefix(prep.StatusURL, "/uploads/"), "/status")
			out, err := waiter.DirectStatus(ctx, token, false)
			require.NoError(t, err)
			files, err := waiter.List(ctx, task)
			require.NoError(t, err)
			stored, err := runs.Get(ctx, tid, run.ID)
			require.NoError(t, err)
			if tc.stale {
				require.Equal(t, attachment.DirectStatus{State: "failed", Error: runner.ErrStaleEpoch.Error()}, out)
				require.Empty(t, files)
				require.Empty(t, stored.Files)
				return
			}
			require.Equal(t, "ready", out.State, out.Error)
			require.Len(t, files, 1)
			require.Equal(t, []string{"late.txt"}, stored.Files)
		})
	}
}
