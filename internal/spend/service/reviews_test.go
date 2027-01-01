package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/spend/model"
)

func TestAddReviews(t *testing.T) {
	now := time.Date(2026, 12, 28, 18, 0, 0, 0, time.UTC)
	run := func(at time.Time, usd float64, review bool) *runnermodel.Run {
		r := &runnermodel.Run{ID: bson.NewObjectID(), State: runnermodel.RunCleaned, SessionHigh: 1, CreatedAt: at}
		r.Hosted.CostUSD, r.Hosted.CostWhole = usd, true
		if review {
			r.CommitReview = &runnermodel.CommitReview{}
		}
		return r
	}
	today, unpriced, yesterday, work := run(now, 0.4, true), run(now, 0, true), run(now.Add(-19*time.Hour), 0.5, true), run(now, 3, false)
	yesterday.Hosted.CostWhole = false
	var s model.Spend
	addReviews(&s, []*runnermodel.Run{today, unpriced, yesterday, work}, now)
	assert.Equal(t, model.ReviewSpend{USD: 0.4, Count: 2, Unknown: 1}, s.ReviewsToday)
	assert.Equal(t, map[string]model.ReviewPrice{runnermodel.CommitReviewer(today.ID): {USD: 0.4}, runnermodel.CommitReviewer(yesterday.ID): {USD: 0.5, Floor: true}}, s.ReviewPrices)
}
