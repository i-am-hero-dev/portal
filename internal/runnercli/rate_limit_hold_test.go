package runnercli

import (
	"context"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"github.com/i-am-hero-dev/agents/transport"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// A Stop that comes while the report of the loss is refused ends the held session.
func TestHold_StopDuringARefusedLossEndsTheSession(t *testing.T) {
	t.Parallel()
	stop := make(chan struct{})
	var refused, exited, cleaned atomic.Bool
	p, cfg, r := lifecyclePool(t, func(rep *proto.Report) (proto.ReportReply, int) {
		switch {
		case rep.KeeperIssue != "":
			if refused.CompareAndSwap(false, true) {
				time.AfterFunc(100*time.Millisecond, func() { close(stop) })
			}
			return proto.ReportReply{}, http.StatusTooManyRequests
		case rep.State == model.RunExited:
			exited.Store(true)
		case rep.State == model.RunCleaned:
			cleaned.Store(true)
		}
		return proto.ReportReply{State: model.RunRunning, Cancel: refused.Load()}, http.StatusOK
	})
	spec, sc, err := cfg.PrepareKeeper(p.binary, r, newUUID(), filepath.Join(cfg.DataDir, "runs", r.ID), transport.Local{})
	require.NoError(t, err)
	h, err := p.openOwn(p.ctx, r.ID, func(context.Context, string, string) (client.SessionConfig, error) { return sc, nil })
	require.NoError(t, err)
	session, err := h.Create(spec)
	require.NoError(t, err)
	began := utc.Now()
	ctx := beaten(proto.WithLeaseEpoch(t.Context(), 7))
	f := &followed{run: r.ID, id: spec.ID, epoch: 7, next: 1, s: session}
	require.ErrorIs(t, p.hold(ctx, f, model.KeeperLost, stop), errHoldEnded)
	require.Less(t, utc.Now().Sub(began), 4*time.Second, "the hub named 5 s: the Stop did not wait")
	require.True(t, exited.Load())
	require.True(t, cleaned.Load())
}
