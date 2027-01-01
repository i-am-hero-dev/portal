//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
)

// Only a take-over that opened this very session, in this task and tenant.
func TestRunStorage_OpenedByHand(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	ctx := context.Background()
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_runs_opened")
	require.NoError(t, ses.Connect(ctx))
	t.Cleanup(func() { _ = ses.Client().Disconnect(ctx) })
	runs := storage.NewRunStorage(ses)

	opened := model.Run{TenantID: "alice", State: model.RunCleaned, TakeOver: true, OpenedByHand: true, ResumeSession: "s-1"}
	tests := map[string]struct {
		change func(*model.Run)
		want   bool
	}{
		"opened":          {func(*model.Run) {}, true},
		"never opened":    {func(r *model.Run) { r.OpenedByHand, r.SessionID = false, "s-1" }, false},
		"another session": {func(r *model.Run) { r.ResumeSession = "s-2" }, false},
		"another task":    {func(r *model.Run) { r.TaskID = bson.NewObjectID() }, false},
		"another tenant":  {func(r *model.Run) { r.TenantID = "bob" }, false},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			task := bson.NewObjectID()
			r := opened
			r.ID, r.TaskID = bson.NewObjectID(), task
			tc.change(&r)
			require.NoError(t, runs.Create(ctx, &r))
			got, err := runs.OpenedByHand(ctx, "alice", task, "s-1")
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}
