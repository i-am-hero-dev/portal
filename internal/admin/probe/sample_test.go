package probe_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/admin/model"
	"iamhero.dev/internal/admin/probe"
)

type samples struct {
	written *model.TemporalSample
}

func (s *samples) SaveTemporalSample(_ context.Context, sample model.TemporalSample) error {
	s.written = &sample
	return nil
}

type healthProbe struct {
	waiterErr, countErr error
	from                time.Time
}

func (p *healthProbe) Waiter(context.Context) (model.Waiter, error) {
	return model.Waiter{Known: true, Pollers: 2}, p.waiterErr
}

func (p *healthProbe) FailedMagicLinkMail(ctx context.Context, from time.Time) (int64, error) {
	return p.FailedWorkflows(ctx, from)
}

func (p *healthProbe) FailedWorkflows(_ context.Context, from time.Time) (int64, error) {
	p.from = from
	return 5, p.countErr
}

func TestSampleUpdatesStorageWithoutARequest(t *testing.T) {
	dest := &samples{}
	p := &healthProbe{}
	require.NoError(t, probe.Sample(context.Background(), p, dest))
	require.NotNil(t, dest.written)
	require.WithinDuration(t, time.Now(), dest.written.At, time.Second)
	require.Equal(t, dest.written.At.Add(-24*time.Hour), p.from)
	require.Equal(t, 2, dest.written.Waiter.Pollers)
	require.EqualValues(t, 5, *dest.written.FailedWorkflows)

	p.countErr = errors.New("count failed")
	require.NoError(t, probe.Sample(context.Background(), p, dest))
	require.True(t, dest.written.Waiter.Known)
	require.Nil(t, dest.written.FailedWorkflows)

	p.waiterErr = errors.New("pollers unavailable")
	before := dest.written
	require.Error(t, probe.Sample(context.Background(), p, dest))
	require.Same(t, before, dest.written)
}
