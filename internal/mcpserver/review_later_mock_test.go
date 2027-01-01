package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// Only the first review of a task sends it back for a should; a blocker does in any.
func TestReviewTask_AShouldSendsBackInTheFirstReviewOnly(t *testing.T) {
	for name, tc := range map[string]struct {
		later    bool
		severity string
		refused  bool
	}{
		"first review, a should":                   {false, "should", false},
		"second review, a should":                  {true, "should", true},
		"second review, a blocker":                 {true, "blocker", false},
		"second review, a harm that is no blocker": {true, "harm", true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRoundRig(t)
			if tc.later {
				r.said = []*taskmodel.Comment{rrBack(rrOther, "the empty name")}
			}
			p := rrPoint(tc.severity, "the list is empty")
			if tc.severity == "harm" {
				p = rrPoint("should", "a name is lost")
				p["harm"] = taskmodel.HarmDataLoss
			}
			args := rrVerdict("back", map[string]any{"review_id": r.holds(rrSHA, "")}, p)
			if tc.refused {
				assert.Contains(t, r.serve().refused("review_task", args), "from the second on only a blocker sends it back")
				assert.Empty(t, r.stored)
				return
			}
			r.stores()
			r.ends(args["review_id"].(string))
			r.namesCommit(rrSHA)
			r.updates(r.work, func(in *task.UpdateInput) bool { return *in.Status == taskmodel.StatusInProgress }, nil)
			r.serve().must("review_task", args)
			require.Len(t, r.stored, 1)
			assert.Equal(t, taskmodel.ReviewBack, r.stored[0].Verdict)
		})
	}
}

// The shoulds of a second review, the ones still open too, go to one follow-up task.
func TestReviewTask_LaterShouldsAreFollowUps(t *testing.T) {
	r := newRoundRig(t)
	r.said = []*taskmodel.Comment{rrBack(rrOther, "the empty name")}
	follow := mcpmocks.NewFollowUps(t)
	r.cfg.FollowUps = follow
	follow.EXPECT().File(mock.Anything, mock.Anything, rrSHA, mock.MatchedBy(func(p []taskmodel.ReviewPoint) bool {
		return len(p) == 2
	})).Return("WORK-2", nil).Once()
	open := rrPoint("should", "no test")
	open["unfixed"] = true
	id := r.holds(rrSHA, "")
	r.stores()
	r.ends(id)
	r.namesCommit(rrSHA)

	out := r.serve().must("review_task", rrVerdict("ok", map[string]any{"review_id": id}, open, rrPoint("should", "a slow page")))

	assert.Contains(t, out, `"follow_up_task":"WORK-2"`)
	require.Len(t, r.stored, 1)
	assert.Empty(t, r.stored[0].Points)
	assert.Len(t, r.stored[0].FollowUps, 2)
}

// A should that does not say how it is reached is refused, in the first review too.
func TestReviewTask_AShouldSaysHowItIsReached(t *testing.T) {
	r := newRoundRig(t)
	p := rrPoint("should", "no test")
	p["reached"] = " "
	args := rrVerdict("back", map[string]any{"review_id": r.holds(rrSHA, "")}, p)
	assert.Contains(t, r.serve().refused("review_task", args), "a should says in reached")
	assert.Empty(t, r.stored)
}

// A review of a main commit for the release is no round of the task.
func TestReviewTask_AReleaseReviewIsTheFirst(t *testing.T) {
	r := newRoundRig(t)
	r.said = []*taskmodel.Comment{rrBack(rrOther, "the empty name")}
	id := r.holds(rrSHA, "")
	r.work.ReviewHold.CommitOnly = true
	r.stores()
	r.handoffs.EXPECT().EndReview(mock.Anything, r.work.ID.Hex(), mock.Anything).Return(nil).Maybe()
	r.handoffs.EXPECT().AnswerReview(mock.Anything, r.work.ID.Hex(), id, mock.Anything).Return(nil).Maybe()

	r.serve().must("review_task", rrVerdict("back", map[string]any{"review_id": id}, rrPoint("should", "the list is empty")))

	require.Len(t, r.stored, 1)
	assert.Equal(t, taskmodel.ReviewBack, r.stored[0].Verdict)
}

// The round limit refuses the back; the ok that the reviewer posts instead is a record beside
// the back of another reviewer, which stands.
func TestReviewTask_ALateShouldLeavesTheOtherBack(t *testing.T) {
	r := newRoundRig(t)
	r.said = []*taskmodel.Comment{rrBack(rrOther, "the empty name"), rrBack(rrSHA, "it breaks")}
	follow := mcpmocks.NewFollowUps(t)
	r.cfg.FollowUps = follow
	follow.EXPECT().File(mock.Anything, mock.Anything, rrSHA, mock.Anything).Return("WORK-2", nil).Once()
	id := r.holds(rrSHA, "")
	r.stores()
	r.handoffs.EXPECT().EndReview(mock.Anything, r.work.ID.Hex(), id).Return(nil).Once()
	server := r.serve()

	refused := server.refused("review_task", rrVerdict("back", map[string]any{"review_id": id}, rrPoint("should", "a slow page")))
	assert.Contains(t, refused, "from the second on only a blocker")
	assert.Empty(t, r.stored)

	out := server.must("review_task", rrVerdict("ok", map[string]any{"review_id": id, "follow_ups": []map[string]any{rrPoint("should", "a slow page")}}))

	assert.Contains(t, out, "the back of another reviewer on this work stands")
	require.Len(t, r.stored, 1)
	assert.True(t, r.stored[0].Late)
	assert.Contains(t, r.stored[0].Markdown(), "**review: ok** (does not count: another reviewer's back stands)")
	assert.NotContains(t, r.stored[0].Markdown(), "reviewer not known")
}

// A back that names no commit is about the work that a later report replaced: the ok on the
// new commit counts.
func TestReviewTask_AnOKAfterABackWithoutACommit(t *testing.T) {
	r := newRoundRig(t)
	report := &taskmodel.Comment{Report: &taskmodel.Report{Commits: []taskmodel.CommitRef{{SHA: rrSHA}}}}
	r.said = []*taskmodel.Comment{rrBack("", "the empty name"), report}
	follow := mcpmocks.NewFollowUps(t)
	r.cfg.FollowUps = follow
	follow.EXPECT().File(mock.Anything, mock.Anything, rrSHA, mock.Anything).Return("WORK-2", nil).Once()
	id := r.holds(rrSHA, "")
	r.stores()
	r.ends(id)
	r.namesCommit(rrSHA)

	r.serve().must("review_task", rrVerdict("ok", map[string]any{"review_id": id, "follow_ups": []map[string]any{rrPoint("should", "a slow page")}}))

	require.Len(t, r.stored, 1)
	assert.False(t, r.stored[0].Late)
}

// Whatever else a should has, one that does not say how it is reached stores nothing.
func TestReviewTask_EveryShouldSaysHowItIsReached(t *testing.T) {
	for name, flag := range map[string]func(map[string]any){
		"no flags":         func(map[string]any) {},
		"a harm":           func(p map[string]any) { p["harm"] = taskmodel.HarmDataLoss },
		"a blank harm":     func(p map[string]any) { p["harm"] = "  " },
		"a regression":     func(p map[string]any) { p["what"] = "Regression: the list is gone" },
		"a new case":       func(p map[string]any) { p["new_case"] = true },
		"a blank in place": func(p map[string]any) { p["reached"] = "  " },
	} {
		for _, list := range []string{"points", "follow_ups"} {
			t.Run(name+" in "+list, func(t *testing.T) {
				r := newRoundRig(t)
				p := rrPoint("should", "no test")
				delete(p, "reached")
				flag(p)
				extra := map[string]any{"review_id": r.holds(rrSHA, "")}
				args := rrVerdict("back", extra, rrPoint("blocker", "lost"), p)
				if list == "follow_ups" {
					extra["follow_ups"] = []map[string]any{p}
					args = rrVerdict("back", extra, rrPoint("blocker", "lost"))
				}
				assert.Contains(t, r.serve().refused("review_task", args), "a should says in reached")
				assert.Empty(t, r.stored)
			})
		}
	}
}

// The ok of a hosted review is saved and its comment is not there yet: the next review is
// the second all the same.
func TestReviewTask_AShouldAfterASavedVerdictWithoutItsComment(t *testing.T) {
	r := newRoundRig(t)
	saved := reaction.Record{Verdict: &taskmodel.Review{Verdict: taskmodel.ReviewOK, DecidedAt: utc.Now()}, Attempts: []reaction.Attempt{{RunID: bson.NewObjectID()}}}
	records := mcpmocks.NewReactions(t)
	records.EXPECT().ByTask(mock.Anything, r.work.ID).Return([]reaction.Record{saved}, nil).Once()
	records.EXPECT().Requests(mock.Anything, r.work.ID).Return(nil, nil).Maybe()
	r.cfg.Reactions = records
	args := rrVerdict("back", map[string]any{"review_id": r.holds(rrSHA, "")}, rrPoint("should", "a slow page"))

	assert.Contains(t, r.serve().refused("review_task", args), "from the second on only a blocker")
	assert.Empty(t, r.stored)
}
