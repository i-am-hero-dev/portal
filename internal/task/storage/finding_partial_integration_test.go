//go:build integration

package storage_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func TestFindingPartial(t *testing.T) {
	for _, status := range []string{"claimed", model.StatusDone} {
		t.Run(status, func(t *testing.T) {
			r := findingsFor(t, true)
			review := model.Review{FollowUps: []model.ReviewPoint{{What: "covered", CoveredBy: "DEMO-7", Destination: "DEMO-7"}, {What: "First issue"}, {What: "Second issue"}}}
			ctx := model.WithReviewFiling(r.ctx, bson.NewObjectID())
			first, err := r.file.File(model.WithFilingID(ctx), r.src, "", review.ToFile(0)[:1])
			require.NoError(t, err)
			tk, err := r.store.FindByKey(r.ctx, first)
			require.NoError(t, err)
			if status == "claimed" {
				won, e := r.store.SetClaim(r.ctx, tk.ID, &model.Claim{ActorID: "owner", ExpiresAt: utc.Now().Add(time.Hour)}, utc.Now())
				require.NoError(t, e)
				require.True(t, won)
			} else {
				tk.Status = model.StatusDone
				require.NoError(t, r.store.Update(r.ctx, tk))
			}
			r.fault.After("tasks", 1, func() { r.fault.Fail("review_findings", 1) })
			_, err = r.file.File(model.WithFilingID(ctx), r.src, "", review.ToFile(0))
			require.Error(t, err)
			second := "DEMO-2" // the first one is closed
			if status == "claimed" {
				second = first // still open: it gets the new finding
			}
			for range 2 {
				work := review.ToFile(0)
				_, err = r.file.File(model.WithFilingID(ctx), r.src, "", work)
				require.NoError(t, err)
				got := review
				got.ApplyFiled(work)
				require.Empty(t, got.ToFile(0))
				require.Equal(t, "DEMO-7", got.FollowUps[0].Destination)
				require.Equal(t, first, work[0].Destination)
				require.Equal(t, second, work[1].Destination)
				for i, p := range work {
					holder, e := r.store.FindByKey(r.ctx, p.Destination)
					require.NoError(t, e)
					require.Equal(t, 1, strings.Count(holder.Description, p.What))
					if second != first {
						require.NotContains(t, holder.Description, work[1-i].What)
					}
				}
			}
		})
	}
}
