package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// A verdict at a commit that is not work of the task is kept as a record: it names no commit
// and changes neither the status nor the merge. One of main is about that commit alone.
func TestReviewTask_AVerdictAtACommitOfAnotherTask(t *testing.T) {
	for name, tc := range map[string]struct {
		of    delivery.Belongs
		note  string
		about string
	}{
		"of another branch": {delivery.Belongs{Of: "DEMO-2"}, "is not known as work of WORK-1", ""},
		"of main alone":     {delivery.Belongs{OnMain: true}, "of the main branch alone", rrSHA},
	} {
		for _, verdict := range []string{taskmodel.ReviewOK, taskmodel.ReviewBack} {
			t.Run(name+", "+verdict, func(t *testing.T) {
				r := newRoundRig(t)
				d := r.deliveries(&deliverymodel.Delivery{})
				d.EXPECT().Whose(mock.Anything, r.work.ID, mock.Anything, rrSHA).Return(tc.of, nil)
				id := r.holds(rrSHA, "")
				r.stores()
				r.handoffs.EXPECT().EndReview(mock.Anything, r.work.ID.Hex(), id).Return(nil).Once()
				points := []map[string]any{}
				if verdict == taskmodel.ReviewBack {
					points = append(points, rrPoint("blocker", "wrong commit"))
				}
				out := r.serve().must("review_task", rrVerdict(verdict, map[string]any{"review_id": id}, points...))
				assert.Contains(t, out, tc.note)
				require.Len(t, r.stored, 1)
				assert.True(t, r.stored[0].Foreign)
				assert.Equal(t, tc.about, r.stored[0].About)
				assert.Empty(t, r.stored[0].SHA)
			})
		}
	}
}

// The review of such a commit was over before its verdict: it still says nothing of the task.
func TestReviewTask_TheReviewOfACommitAloneIsOver(t *testing.T) {
	r := newRoundRig(t)
	id := bson.NewObjectID()
	r.work.StartedReviews = []taskmodel.StartedReview{{ID: id, SHA: rrSHA, CommitOnly: true}}
	r.stores()
	r.handoffs.EXPECT().EndReview(mock.Anything, r.work.ID.Hex(), id.Hex()).Return(task.ErrReviewNotCurrent).Once()
	out := r.serve().must("review_task", rrVerdict("back", map[string]any{"review_id": id.Hex()}, rrPoint("blocker", "wrong")))
	assert.NotContains(t, out, "waits for another ok")
	assert.True(t, r.stored[0].Foreign)
}

// A late back of an unknown review about the work of another task holds no merge of this one.
func TestReviewTask_ALateBackAtACommitOfAnotherTask(t *testing.T) {
	r := newRoundRig(t)
	r.caller.ID = "tok-work" // nobody knows who gave it
	d := r.deliveries(&deliverymodel.Delivery{})
	d.EXPECT().Whose(mock.Anything, r.work.ID, mock.Anything, rrSHA).Return(delivery.Belongs{Of: "DEMO-2"}, nil)
	id := bson.NewObjectID()
	r.work.StartedReviews = []taskmodel.StartedReview{{ID: id, SHA: rrSHA}}
	r.stores()
	r.handoffs.EXPECT().AnswerReview(mock.Anything, r.work.ID.Hex(), id.Hex(), mock.Anything).Return(task.ErrReviewNotCurrent).Once()
	r.comments.CommentService.EXPECT().SetReviewLate(mock.Anything, mock.Anything).Return(nil).Once()
	out := r.serve().must("review_task", rrVerdict("back", map[string]any{"review_id": id.Hex()}, rrPoint("blocker", "wrong commit")))
	assert.NotContains(t, out, "waits for another ok")
	assert.True(t, r.stored[0].ReviewerUnknown)
}

// A hosted review is refused when every point that would send the task back is about files
// that the reviewed change does not touch; the review goes on.
func TestReviewTask_ABackOutsideTheChange(t *testing.T) {
	for name, tc := range map[string]struct {
		files   []string
		args    map[string]any
		refused bool
	}{
		"outside":                  {[]string{"internal/pace/store.go"}, rrVerdict("back", nil, rrOutside()), true},
		"inside":                   {[]string{"internal/page/slot.go"}, rrVerdict("back", nil, rrOutside()), false},
		"the runner named no file": {nil, rrVerdict("back", nil, rrOutside()), false},
		"as a follow-up":           {[]string{"internal/pace/store.go"}, rrVerdict("ok", map[string]any{"follow_ups": []map[string]any{{"severity": "should", "where": "internal/page/slot.go:12", "what": "On the default branch: an old answer", "likelihood": "now", "reached": "a user sends it twice"}}}), false},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRoundRig(t)
			h, run := mcpmocks.NewHostedReviews(t), bson.NewObjectID()
			id := r.holds(rrSHA, "")
			r.runsAs(run, id)
			h.EXPECT().VerdictCode(mock.Anything, run).Return("", nil).Once()
			if _, back := tc.args["points"]; back {
				h.EXPECT().ChangedFiles(mock.Anything, run).Return(tc.files, nil).Once()
			}
			follow := mcpmocks.NewFollowUps(t)
			r.cfg.FollowUps = follow
			tc.args["sha"] = rrSHA
			if !tc.refused {
				r.stores()
				r.ends(id)
				r.namesCommit(rrSHA)
				if _, back := tc.args["points"]; back {
					r.updates(r.work, func(in *task.UpdateInput) bool { return *in.Status == taskmodel.StatusInProgress }, nil)
				} else {
					follow.EXPECT().File(mock.Anything, mock.Anything, rrSHA, mock.MatchedBy(func(p []taskmodel.ReviewPoint) bool {
						return len(p) == 1 && p[0].What == "On the default branch: an old answer"
					})).Return("WORK-2", nil).Once()
				}
			}
			r.serve(r.hosted(h))
			if tc.refused {
				assert.Contains(t, r.refused("review_task", tc.args), "outside the change of this task")
				assert.Empty(t, r.stored)
				return
			}
			r.must("review_task", tc.args)
		})
	}
}

func rrOutside() map[string]any {
	return map[string]any{"severity": "blocker", "where": "internal/page/slot.go:12", "what": "an answer is lost", "likelihood": "now", "harm": "data_loss"}
}

// New cases of a review of a commit of main alone are an ok about that commit alone, which
// takes no back of another reviewer away.
func TestReviewTask_NewCasesOnACommitOfMain(t *testing.T) {
	for name, sentBack := range map[string]bool{"nothing before": false, "a back of another reviewer": true} {
		t.Run(name, func(t *testing.T) { newCaseOnMain(t, sentBack) })
	}
}

func newCaseOnMain(t *testing.T, sentBack bool) {
	r := newRoundRig(t)
	if sentBack {
		back := rrBack("", "the empty name")
		back.Review.Foreign, back.Review.Late, back.Review.About = true, true, rrSHA
		r.said = []*taskmodel.Comment{back}
	}
	d := r.deliveries(&deliverymodel.Delivery{})
	d.EXPECT().Whose(mock.Anything, r.work.ID, mock.Anything, rrSHA).Return(delivery.Belongs{OnMain: true}, nil)
	id := r.holds(rrSHA, "")
	r.stores()
	r.handoffs.EXPECT().EndReview(mock.Anything, r.work.ID.Hex(), id).Return(nil).Once()
	point := rrPoint("should", "a push between two reads")
	point["new_case"] = true
	out := r.serve().must("review_task", rrVerdict("back", map[string]any{"review_id": id}, point))
	assert.Contains(t, out, "it is taken as an ok")
	if sentBack {
		assert.Contains(t, out, "The back of another reviewer stands")
		assert.Empty(t, r.stored[0].About, "the release does not read it")
		return
	}
	assert.Contains(t, out, "of the main branch alone")
	assert.Equal(t, rrSHA, r.stored[0].About)
}
