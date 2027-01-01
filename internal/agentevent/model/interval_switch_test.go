package model_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
)

func TestInterval_ReopenedAndEndedSoon(t *testing.T) {
	to := now.Add(2 * time.Second)
	iv := model.Interval{From: model.StartAfter(now), To: &to}
	for after, want := range map[time.Duration]bool{0: false, time.Millisecond: true, 2 * time.Second: true, 2001 * time.Millisecond: false} {
		assert.Equal(t, want, iv.Covers(now.Add(after)), after)
	}
}

// The upload with usage ends, or begins, inside the time that only the slack of a
// reopened interval reaches.
func TestSumTaskUsage_ReopenedInterval(t *testing.T) {
	at := func(sec int) *time.Time { v := now.Add(time.Duration(sec) * time.Second); return &v }
	ivs := []model.Interval{{SessionID: "s", From: model.StartAfter(now), To: at(4)}}
	unknown := func(from, through *time.Time, last int) int {
		used := model.SessionUsage{SessionID: "s", Known: true, From: from, Through: through, LastAt: *at(last)}
		used.Usage = []model.UsageEntry{{At: *at(2), Model: "m", Tokens: model.Tokens{Out: 1}}}
		return model.SumTaskUsage([]model.SessionUsage{used}, ivs).Unknown
	}
	assert.Equal(t, 1, unknown(nil, at(1), 3), "turns came later without usage")
	assert.Equal(t, 1, unknown(at(2), at(4), 4), "older answers were cut")
	assert.Zero(t, unknown(nil, at(4), 4))
}

func TestNewerClaim(t *testing.T) {
	first, second := bson.NewObjectID(), bson.NewObjectID()
	assert.True(t, model.NewerClaim(&second, &first))
	assert.False(t, model.NewerClaim(&first, &second))
	assert.False(t, model.NewerClaim(&first, &first))
	assert.True(t, model.NewerClaim(&first, nil))
	assert.False(t, model.NewerClaim(nil, &first))
	assert.False(t, model.NewerClaim(nil, nil))
}
