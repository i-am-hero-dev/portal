package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
)

// A tick that began before midnight costs money on both days. It is in the sum of
// today, and not in the price of a run of today.
func TestPrice_ATickOverMidnight(t *testing.T) {
	day := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	session := bson.NewObjectID()
	tick := func(at time.Duration, done bool, usd float64) model.Run {
		return model.Run{Role: model.RoleOrchestrator, RunID: bson.NewObjectID(), At: day.Add(at), Turn: model.Turn{Session: session, Done: done, USD: usd}}
	}
	over := tick(-10*time.Minute, false, 0)
	s := &Service{}
	p, err := s.price(t.Context(), []model.Run{over}, day, 0.40)
	require.NoError(t, err)
	assert.InDelta(t, 0.40, p.TodayUSD, 1e-9, "before the first run of the day")
	assert.Zero(t, p.Ticks)

	over.Done, over.USD = true, 0.90
	runs := []model.Run{tick(3*time.Hour, false, 0), tick(2*time.Hour, true, 0.05), tick(time.Hour, true, 0.07), over}
	p, err = s.price(t.Context(), runs, day, 0.55)
	require.NoError(t, err)
	assert.Equal(t, []int{3, 2}, []int{p.Ticks, p.Ended})
	assert.InDelta(t, 0.12, p.EndedUSD, 1e-9)
}
