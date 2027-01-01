package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
)

// The machine sleeps, its episode is closed as gone, and it comes back with the
// session as silent as before.
func TestWatchdog_TheMachineCameBackAndTheSessionIsStillSilent(t *testing.T) {
	p := newPending(t)
	sweep := func() {
		_, err := p.wd.Sweep(context.Background())
		require.NoError(t, err)
	}
	p.seen["acme"]["laptop"] = p.now.Add(-time.Hour)
	sweep()
	require.Empty(t, p.st.open())
	sweep()
	require.Empty(t, p.st.open(), "still gone")

	p.seen["acme"]["laptop"] = p.now
	sweep()
	require.Len(t, p.st.open(), 1)
	assert.Len(t, p.st.stalls, 1, "the same episode")
}

// Who reads the episodes by time has read up to seconds ago when a slow sweep writes.
func TestWatchdog_AnEpisodeHasTheTimeOfItsWrite(t *testing.T) {
	for name, reopened := range map[string]bool{"found": false, "opened again": true} {
		p := newPending(t)
		if reopened {
			p.seen["acme"]["laptop"] = p.now.Add(-time.Hour)
			_, err := p.wd.Sweep(context.Background())
			require.NoError(t, err)
			p.seen["acme"]["laptop"] = p.now
		} else {
			p.st.stalls = nil
		}
		began := p.now
		p.wd.cfg.Now = func() time.Time { p.now = p.now.Add(20 * time.Second); return p.now } // every step is slow
		opened, err := p.wd.openStuck(context.Background(), began)
		require.NoError(t, err)
		require.Equal(t, 1, opened, name)
		at := p.st.stalls[0].DetectedAt
		if reopened {
			at = *p.st.stalls[0].ReopenedAt
		}
		assert.Equal(t, p.now, at, name)
	}
}

func TestWatchdog_AHostedEpisodeHasTheTimeOfItsWrite(t *testing.T) {
	p := newPending(t)
	p.st.stalls = nil
	began := p.now
	p.wd.cfg.Hosted = func(_ context.Context, now time.Time, _ *model.Stall) ([]model.Stall, error) {
		p.now = now.Add(20 * time.Second) // reading them was slow
		return []model.Stall{{TenantID: "acme", SessionID: "stop:1", LastEventAt: began.Add(-time.Hour), DetectedAt: now}}, nil
	}
	opened, err := p.wd.openHosted(context.Background(), began)
	require.NoError(t, err)
	require.Equal(t, 1, opened)
	assert.Equal(t, began.Add(20*time.Second), p.st.stalls[0].DetectedAt)
}
