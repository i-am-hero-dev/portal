package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/event/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// An earlier back cited the same test for another defect.
func TestLimitQuestion_TwoDefectsOfOneTest(t *testing.T) {
	p := taskmodel.ReviewPoint{Severity: taskmodel.SeverityBlocker, What: "lost write", Likelihood: taskmodel.LikelyNow}
	backs := limitBacks(4, p)
	backs[0].Review.Points[0].Scenario, backs[0].Review.Points[0].ScenarioID = backs[3].Review.Points[0].Scenario, "S1"

	got := limitQuestion(&taskmodel.Task{}, backs, backs, utc.Now())
	assert.Contains(t, got, "lost write (likelihood: now; new this round)")
	assert.Contains(t, got, "Recommended: accept with follow-ups")
}

// The event of a back is handled before its scenarios are on the task.
func TestCommitReviews_TheQuestionWaitsForTheScenarios(t *testing.T) {
	for name, c := range map[string]struct {
		lands bool
		want  string
		reads int
	}{
		"they land":          {true, "added in the last 24 hours: 1.", 2},
		"the insert is lost": {false, "added in the last 24 hours: 0.", askTries},
	} {
		t.Run(name, func(t *testing.T) {
			s, d, _, _, in := commitSetup(t)
			now := time.Date(2027, 1, 1, 2, 0, 0, 0, time.UTC)
			s.Now = func() time.Time { return now }
			var asked []string
			s.Decide = func(_ context.Context, _, _ bson.ObjectID, text string) (*taskmodel.Comment, error) {
				asked = append(asked, text)
				return &taskmodel.Comment{ID: bson.NewObjectID()}, nil
			}
			var backs []*taskmodel.Comment
			for i := range 4 {
				backs = append(backs, &taskmodel.Comment{ID: bson.NewObjectID(), CreatedAt: now.Add(time.Duration(i-10) * time.Minute),
					Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: fmt.Sprintf("aaaaaaa%d", i)}})
			}
			const text = "@test\nScenario: a lost write"
			backs[3].Review.Points = []taskmodel.ReviewPoint{{Severity: taskmodel.SeverityBlocker, What: "lost write", Scenario: text}}
			d.comments = map[bson.ObjectID][]*taskmodel.Comment{in.Task.ID: backs}
			reads := 0
			on := s.AskOnComment(func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
				if reads++; reads == 2 && c.lands {
					in.Task.Scenarios = []taskmodel.Scenario{{ID: "S1", Text: text}}
					in.Task.ScenarioHistory = []taskmodel.ScenarioChange{{ID: "S1", Action: taskmodel.ScenarioAdded, Review: true, At: now}}
				}
				return in.Task, nil
			})
			data := fmt.Sprintf(`{"taskID":%q,"type":%q}`, in.Task.ID.Hex(), taskmodel.CommentReview)

			require.NoError(t, on(t.Context(), &eventmodel.Event{TenantID: "alice", Data: []byte(data)}))
			require.Len(t, asked, 1)
			assert.Contains(t, asked[0], c.want)
			assert.Equal(t, c.reads, reads)
		})
	}
}
