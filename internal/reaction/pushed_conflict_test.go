package reaction

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Work pushed while the task was in review is looked at after a wait. A conflict may have
// sent the task back meanwhile: then no review of that head starts.
func TestPushed_NoReviewOfAHeadAConflictSentBack(t *testing.T) {
	for name, tc := range map[string]struct {
		outcome string
		want    []string
	}{
		"a conflict":   {deliverymodel.AutoMergeConflict, nil},
		"a red check":  {deliverymodel.AutoMergeCheckFailed, started(shaB)},
		"nothing said": {"", started(shaB)},
	} {
		t.Run(name, func(t *testing.T) {
			w := newPushedWorld(t)
			w.openPR(shaB)
			w.task.StatusHistory = []taskmodel.StatusChange{
				{To: taskmodel.StatusReview, ChangedAt: noon.Add(30 * time.Minute)},
				{From: taskmodel.StatusReview, To: taskmodel.StatusInProgress, ChangedAt: noon.Add(90 * time.Minute)},
			}
			if tc.outcome != "" {
				w.record.AutoMerges = []deliverymodel.AutoMerge{{Repo: "acme/shop", Number: 7, SHA: shaB, Outcome: tc.outcome}}
			}
			assert.Equal(t, Over, w.look(headPush()).Outcome)
			assert.Equal(t, tc.want, w.launched)
		})
	}
}
