package mcpserver

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

func TestReviewCoverage_RefusesBeforeWrite(t *testing.T) {
	source := &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Key: "DEMO-1", TenantID: "alice"}
	valid := *source
	valid.ID, valid.Key = bson.NewObjectID(), "DEMO-2"
	for _, bad := range []string{"missing", "tenant", "project", "self"} {
		t.Run(bad, func(t *testing.T) {
			candidate := *source
			candidate.ID, candidate.Key = bson.NewObjectID(), "DEMO-3"
			switch bad {
			case "tenant":
				candidate.TenantID = "bob"
			case "project":
				candidate.ProjectID = bson.NewObjectID()
			case "self":
				candidate = *source
			}
			srv := &Server{cfg: Config{Coverage: func(_ context.Context, keys []string) ([]*taskmodel.Task, error) {
				require.Equal(t, []string{valid.Key, candidate.Key}, keys)
				if bad == "missing" {
					return []*taskmodel.Task{&valid}, nil
				}
				return []*taskmodel.Task{&valid, &candidate}, nil
			}}}
			r := &taskmodel.Review{Verdict: "ok", Summary: "read", FollowUps: []taskmodel.ReviewPoint{
				{Severity: "should", What: "already tracked", CoveredBy: valid.Key},
				{Severity: "should", What: "unknown", CoveredBy: candidate.Key},
			}}
			_, err := srv.storeReview(t.Context(), source, r, "", true)
			require.ErrorContains(t, err, "covered_by must name another task in this project")
			require.Empty(t, r.FollowUps[0].Destination)
		})
	}
}
