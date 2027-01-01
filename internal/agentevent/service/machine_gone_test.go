package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
)

type fakeSeen map[string]time.Time

func (f fakeSeen) RunnersSeen(context.Context) (map[string]time.Time, error) { return f, nil }

type fakeSeenAt map[string]map[string]time.Time

func (f fakeSeenAt) RunnersSeen(context.Context) (map[string]map[string]time.Time, error) {
	return f, nil
}

func machineRows(t *testing.T, seen fakeSeen, rows ...model.Session) []model.SessionRow {
	t.Helper()
	l, err := NewSessionList(listStore{rows: rows}, func() time.Time { return t0 })
	require.NoError(t, err)
	out, err := l.WithMachines(seen).ListSessions(context.Background())
	require.NoError(t, err)
	return out
}

// The runner of the session's machine has stopped calling the hub and the
// session itself went quiet with it: the machine is probably gone.
func TestSessionList_MachineGoneIsOffline(t *testing.T) {
	gone, alive, unknown := holder(30*time.Minute), holder(30*time.Minute), holder(30*time.Minute)
	gone.Machine, alive.Machine, unknown.Machine = "Laptop", "desk", "other"
	rows := machineRows(t, fakeSeen{"laptop": t0.Add(-time.Hour), "desk": t0.Add(-20 * time.Second)}, gone, alive, unknown)
	assert.Equal(t, model.EstimateOffline, rows[0].Estimate, "runner and session both silent for an hour")
	assert.Contains(t, rows[0].Estimate.Label(), "estimated")
	assert.Equal(t, model.EstimateStuck, rows[1].Estimate, "the machine is up: still just silent")
	assert.Equal(t, model.EstimateStuck, rows[2].Estimate, "no runner on that machine: unknown, not gone")
}

// A session that keeps sending events is not on a gone machine even if the
// runner process is down.
func TestSessionList_ChattySessionOnAQuietRunnerIsNotOffline(t *testing.T) {
	s := holder(time.Minute)
	s.Machine = "laptop"
	rows := machineRows(t, fakeSeen{"laptop": t0.Add(-time.Hour)}, s)
	assert.Equal(t, model.EstimateActive, rows[0].Estimate)
}

// A gone machine is not a stall: no episode, no stuck push.
func TestWatchdog_GoneMachineOpensNoEpisode(t *testing.T) {
	s := holder(30 * time.Minute)
	s.Machine = "laptop"
	push := &recordingPush{devices: 1}
	wd, err := NewWatchdog(WatchdogConfig{
		Stalls: &fakeStalls{sessions: []model.Session{s}}, Thresholds: fixedLimits(15 * time.Minute), Owners: fakeOwners{},
		Push: push, Log: zap.NewNop(), Now: func() time.Time { return t0 },
		Machines: fakeSeenAt{"acme": {"laptop": t0.Add(-time.Hour)}},
	})
	require.NoError(t, err)
	res, err := wd.Sweep(context.Background())
	require.NoError(t, err)
	assert.Zero(t, res.Opened)
	assert.Empty(t, push.sent)
}
