package runnercli

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/i-am-hero-dev/agents/transport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// The mark is there when the hub hears of the session, before its first turn.
func TestRestart_AStartedReviewIsMarked(t *testing.T) {
	for _, review := range []bool{true, false} {
		var marked, told bool
		var pool *keeperPool
		var run string
		p, cfg, r := lifecyclePool(t, func(rep *proto.Report) (proto.ReportReply, int) {
			if rep.State == model.RunRunning {
				told, marked = true, pool.isReview(run)
			}
			return proto.ReportReply{State: rep.State, Cancel: true}, http.StatusOK
		})
		pool, run = p, r.ID
		if review {
			r.ReviewTasks = []string{"TEST-1"}
		}
		work := filepath.Join(cfg.DataDir, "runs", r.ID)
		require.NoError(t, os.MkdirAll(work, 0o700))
		spec, sc, err := cfg.PrepareKeeper(p.binary, r, newUUID(), work, transport.Local{Binary: "missing-keeper-test-executable"})
		require.NoError(t, err)
		sc.Keeper.Launcher = nil
		sc.Keeper.KeeperArgv = []string{"/nonexistent/keeper"}

		require.Error(t, p.startSession(proto.WithLeaseEpoch(t.Context(), 7), r, &spec, &sc)) // cancelled

		require.True(t, told)
		assert.Equal(t, review, marked)
	}
}
