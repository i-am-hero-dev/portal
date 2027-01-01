package runnercli

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runnercli/mocks"
)

func TestLoop_AnOldHubStartsNothingInAKeptPlace(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	hub := &scriptHub{}
	l := newLoop(t, hub.mock(t))
	l.Cfg.MaxRuns, l.active, l.now = 2, 1, func() time.Time { return now }
	l.keepers = &keeperPool{places: places{limit: 2, kept: 1, others: l.working}}

	why, codexOnly := l.notTaking()
	require.Empty(t, why)
	require.True(t, codexOnly)
	l.takeRun(t.Context(), &proto.Run{ID: "0123456789abcdef01234567", Mode: model.ModeAuto, Pipeline: model.SessionPipeline}, true)
	l.keepers.endLease()
	require.Equal(t, 1, working(l), "not started")
	require.Empty(t, hub.states(), "a report would confirm the lease")

	why, _ = l.notTaking()
	require.Contains(t, why, "cannot send Codex sessions alone")
	now = now.Add(oldHubWait)
	why, codexOnly = l.notTaking()
	require.Empty(t, why)
	require.True(t, codexOnly)
}

func TestLoop_AsksForCodexAloneWhenOnlyKeptPlacesAreFree(t *testing.T) {
	t.Parallel()
	ctx, stop := context.WithCancel(t.Context())
	hub := mocks.NewTransport(t)
	hub.EXPECT().Lease(mock.Anything, true).RunAndReturn(func(context.Context, bool) (*proto.Run, error) {
		stop()
		return nil, nil
	}).Once()
	l := newLoop(t, hub)
	l.Cfg.MaxRuns, l.active = 2, 1
	l.keepers = &keeperPool{places: places{limit: 2, kept: 1, others: l.working}}

	require.NoError(t, l.Leases(ctx))
}

// The session holds its place while the hub is away, and counts as what it is.
func TestPlaces_AnAdoptedCodexSessionIsCounted(t *testing.T) {
	t.Parallel()
	ctx, stop := context.WithCancel(t.Context())
	p := keptPool(5, 3)
	p.ctx, p.log, p.poll = ctx, zap.NewNop(), time.Hour

	p.openLater("0123456789abcdef01234567", true, errors.New("the hub is away"), nil, nil)
	assert.EqualValues(t, 1, p.codex.Load())
	assertRequest(t, p, false, true)

	stop()
	p.wg.Wait()
	assert.Zero(t, p.codex.Load())
	assert.Zero(t, p.active.Load())
}

func TestDoctor_KeptPlaces(t *testing.T) {
	t.Parallel()
	d := &Doctor{}
	for name, c := range map[string]struct {
		cfg   Config
		level string
	}{
		"kept":              {Config{MaxRuns: 5, CodexPlaces: 3, CodexSessions: true}, model.CheckOK},
		"no Codex sessions": {Config{MaxRuns: 5, CodexPlaces: 3}, model.CheckWarn},
		"refused by serve":  {Config{MaxRuns: 3, CodexPlaces: 3}, model.CheckFail},
	} {
		assert.Equal(t, c.level, d.limits(&c.cfg).Level, name)
	}
}

func TestServe_RefusesKeptPlaces(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		max, kept int
		ok        bool
	}{
		"not set": {2, 0, true}, "one under": {5, 4, true}, "all": {5, 5, false},
		"more": {5, 6, false}, "negative": {5, -1, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := (&Config{MaxRuns: c.max, CodexPlaces: c.kept}).checkPlaces()
			require.Equal(t, c.ok, err == nil)
		})
	}
	err := Serve(t.Context(), nil, "v", &Config{MaxRuns: 3, CodexPlaces: 3}, nil, zap.NewNop())
	require.ErrorContains(t, err, "codexPlaces is 3 and maxRuns is 3")
}
