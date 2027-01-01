package runnercli

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"github.com/i-am-hero-dev/agents/transport"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func endingSession(t *testing.T) (p *keeperPool, cfg *Config, run, id string, cleaned *atomic.Bool) {
	t.Helper()
	cleaned = &atomic.Bool{}
	p, cfg, r := lifecyclePool(t, func(rep *proto.Report) (proto.ReportReply, int) {
		if rep.State == model.RunCleaned {
			cleaned.Store(true)
		}
		return proto.ReportReply{State: model.RunRunning}, http.StatusOK
	})
	spec, sc, err := cfg.PrepareKeeper(p.binary, r, newUUID(), filepath.Join(cfg.DataDir, "runs", r.ID), transport.Local{})
	require.NoError(t, err)
	h, err := p.openOwn(p.ctx, r.ID, func(context.Context, string, string) (client.SessionConfig, error) { return sc, nil })
	require.NoError(t, err)
	_, err = h.Create(spec)
	require.NoError(t, err)
	return p, cfg, r.ID, spec.ID, cleaned
}

func TestSessionEnd_AFailedRemovalIsTriedAgain(t *testing.T) {
	t.Parallel()
	p, cfg, run, id, cleaned := endingSession(t)
	registry := filepath.Join(cfg.DataDir, "keeper-registry")
	saved := filepath.Join(registry, id+".json")
	require.FileExists(t, saved)
	require.NoError(t, os.Chmod(registry, 0o500))                                  //nolint:gosec // a folder nothing can be removed from
	time.AfterFunc(300*time.Millisecond, func() { _ = os.Chmod(registry, 0o700) }) //nolint:errcheck,gosec // the test fails then
	require.NoError(t, p.cleanAndReport(proto.WithLeaseEpoch(t.Context(), 7), run, id, true))
	require.True(t, cleaned.Load())
	require.NoFileExists(t, saved)
}

func TestAgain_GivesUp(t *testing.T) {
	t.Parallel()
	p, _, _ := lifecyclePool(t, nil)
	tries, broken := 0, errors.New("docker is gone")
	fails := func() error { tries++; return broken }
	require.ErrorIs(t, p.again(t.Context(), "r", 1500*time.Millisecond, fails), broken)
	require.Equal(t, 2, tries, "the next pause would end after the limit")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, p.again(ctx, "r", time.Hour, fails), broken)
	require.Equal(t, 3, tries)
}
