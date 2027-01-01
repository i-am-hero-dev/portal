package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// The hour and the ten minutes are those of a tick, not of the session.
func TestOverdue_OfATick(t *testing.T) {
	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	next := func(at time.Duration, taken, ended *time.Time) *Tick {
		return &Tick{ID: bson.NewObjectID(), At: now.Add(-at), TakenAt: taken, EndedAt: ended}
	}
	for name, c := range map[string]struct {
		tick   *Tick
		finish *time.Time
		want   bool
	}{
		"waits for a day":            {tick: next(20*time.Hour, ago(20*time.Hour), ago(19*time.Hour))},
		"works for half an hour":     {tick: next(30*time.Minute, ago(29*time.Minute), nil)},
		"works for an hour":          {tick: next(time.Hour, ago(59*time.Minute), nil), want: true},
		"just sent":                  {tick: next(9*time.Minute, nil, nil)},
		"not read in ten minutes":    {tick: next(10*time.Minute, nil, nil), want: true},
		"no place until just now":    {tick: &Tick{ID: bson.NewObjectID(), At: now.Add(-2 * time.Hour), FullAt: ago(9 * time.Minute)}},
		"no word of a place since":   {tick: &Tick{ID: bson.NewObjectID(), At: now.Add(-2 * time.Hour), FullAt: ago(10 * time.Minute)}, want: true},
		"asked to end":               {tick: next(time.Hour, ago(time.Hour), ago(50*time.Minute)), finish: ago(9 * time.Minute)},
		"does not end when asked to": {tick: next(time.Hour, ago(time.Hour), ago(50*time.Minute)), finish: ago(10 * time.Minute), want: true},
	} {
		r := &Run{ID: bson.NewObjectID(), State: RunRunning, CreatedAt: now.Add(-21 * time.Hour), Orchestrator: &OrchestratorJob{Tick: c.tick, FinishAt: c.finish}}
		assert.Equal(t, c.want, r.Overdue(now), name)
	}
}

func TestWaitsForPlace(t *testing.T) {
	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	for name, c := range map[string]struct {
		change func(r *Run)
		want   bool
	}{
		"told a minute ago":          {func(*Run) {}, true},
		"not told for three minutes": {func(r *Run) { r.Orchestrator.Tick.FullAt = ago(3 * time.Minute) }, false},
		"never told":                 {func(r *Run) { r.Orchestrator.Tick.FullAt = nil }, false},
		"the agent has the message":  {func(r *Run) { r.Orchestrator.Tick.TakenAt = ago(time.Second) }, false},
		"its turn is over":           {func(r *Run) { r.Orchestrator.Tick.EndedAt = ago(time.Second) }, false},
		"asked to end":               {func(r *Run) { r.Orchestrator.FinishAt = ago(time.Second) }, false},
		"stopped":                    {func(r *Run) { r.CancelRequested = true }, false},
		"its computer is away":       {func(r *Run) { r.State = RunOffline }, false},
		"no tick":                    {func(r *Run) { r.Orchestrator.Tick = nil }, false},
		"no orchestrator":            {func(r *Run) { r.Orchestrator = nil }, false},
	} {
		at := now.Add(-2 * time.Hour)
		r := &Run{State: RunRunning, Orchestrator: &OrchestratorJob{Tick: &Tick{ID: bson.NewObjectID(), At: at, FullAt: ago(time.Minute)}}}
		c.change(r)
		since, waits := r.WaitsForPlace(now)
		assert.Equal(t, c.want, waits, name)
		if waits {
			assert.Equal(t, at, since, "since the message came, not since the last word")
		}
	}
}
