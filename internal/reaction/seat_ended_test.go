package reaction

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// oneTask is a task with its verdicts, and the record of a review that wants the seat.
type oneTask struct {
	said  []*taskmodel.Comment
	taken *taskmodel.Review
}

func (o *oneTask) Get(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
	return &taskmodel.Task{}, nil
}
func (o *oneTask) FindByTaskID(context.Context, bson.ObjectID) ([]*taskmodel.Comment, error) {
	return o.said, nil
}
func (o *oneTask) ByTask(context.Context, bson.ObjectID) ([]Record, error) { return nil, nil }
func (o *oneTask) Drop(context.Context, bson.ObjectID) error               { return nil }
func (o *oneTask) Take(_ context.Context, _ bson.ObjectID, v *taskmodel.Review, _ time.Time) (bool, error) {
	o.taken = v
	return true, nil
}

// A back that does not name the commit in full ended the ok on it. An automatic review
// takes neither for its verdict: a reviewer starts, as start_review would let one.
func TestFree_AfterAnEndedOK(t *testing.T) {
	said := func(minute int, verdict, sha string) *taskmodel.Comment {
		return &taskmodel.Comment{AuthorID: "t#codex-1", CreatedAt: time.Date(2026, 12, 28, 18, minute, 0, 0, time.UTC), Review: &taskmodel.Review{Verdict: verdict, SHA: sha}}
	}
	ok := said(3, taskmodel.ReviewOK, shaA)
	for name, tc := range map[string]struct {
		said  []*taskmodel.Comment
		taken *taskmodel.Review
	}{
		"a back by first digits":   {[]*taskmodel.Comment{ok, said(5, taskmodel.ReviewBack, shaA[:8])}, nil},
		"a back without a commit":  {[]*taskmodel.Comment{ok, said(5, taskmodel.ReviewBack, "")}, nil},
		"such a back before it":    {[]*taskmodel.Comment{said(1, taskmodel.ReviewBack, shaA[:8]), ok}, ok.Review},
		"a back on another commit": {[]*taskmodel.Comment{ok, said(5, taskmodel.ReviewBack, shaB)}, ok.Review},
	} {
		for _, review := range []string{tasktier.ReviewCodex, tasktier.ReviewCheck} {
			o := &oneTask{said: tc.said}
			step, err := (&Seats{Tasks: o, Comments: o, Records: o}).Free(context.Background(), &Record{Review: review, SHA: shaA})
			require.NoError(t, err)
			assert.Equal(t, tc.taken, o.taken, "%s: %s", review, name)
			assert.Equal(t, tc.taken != nil, step.Outcome == Over, "%s: %s", review, name)
		}
	}
}
