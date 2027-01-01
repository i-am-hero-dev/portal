package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
)

// A review that somebody ended leaves a record alone, however its verdict finds it: no
// task for its follow-ups, no hold on the merge, no move and no word on an earlier ok.
func TestCancelledReview_LeavesARecordAlone(t *testing.T) {
	for name, c := range map[string]struct{ named, meanwhile, okBefore bool }{
		"with the id":                      {named: true},
		"without the id":                   {},
		"ended while it is looked up":      {named: true, meanwhile: true},
		"its reviewer gave an ok before":   {named: true, okBefore: true},
		"an ok before, and without the id": {okBefore: true},
	} {
		t.Run(name, func(t *testing.T) {
			v := newRVRig(t)
			v.asCodex()
			if c.okBefore {
				v.said = []*taskmodel.Comment{rvOK("tok-codex#"+rvCodex, rvSHA)}
			}
			v.cfg.FollowUps = mocks.NewFollowUps(t)
			rec, id := v.rvRecord("both")
			rec.Attempts[0].Cancelled = !c.meanwhile
			rs := v.asked(rec)
			rs.EXPECT().Accept(mock.Anything, mock.Anything).RunAndReturn(rvAccept(c.meanwhile)).Once()
			stored := v.stores()
			v.leaves(rec, true)

			args := v.verdict("", "back")
			args["session_id"], args["follow_ups"] = rvCodex, rvFinding("nit", "a typo")
			if c.named {
				args["review_id"] = id
			}
			text := v.serve().must("review_task", args)
			assert.Contains(t, text, "somebody ended this review")
			assert.NotContains(t, text, `"follow_up_task"`)
			assert.True(t, stored.review.Late && stored.review.Foreign)
			assert.Empty(t, stored.review.TakesBack)
		})
	}
}

// The session ran out of time on a newer commit and was asked for the older one again,
// which was ended: its verdict without the id is about the older one.
func TestCancelledReview_OfAnOlderRecord(t *testing.T) {
	v := newRVRig(t)
	v.asCodex()
	older, _ := v.rvRecord("both")
	older.Attempts[0].Cancelled = true
	newer, _ := v.rvRecord("both")
	newer.SHA = "b0000000000000000000000000000000000000b0"
	newer.Attempts[0].Problem = "no verdict"
	newer.Attempts[0].StartedAt = older.Attempts[0].StartedAt.Add(-rvHour)
	rs := v.asked(newer, older)
	rs.EXPECT().Accept(mock.Anything, mock.MatchedBy(func(q *reaction.Request) bool { return q.Record.SHA == rvSHA })).RunAndReturn(rvAccept(false)).Once()
	v.stores()
	v.leaves(older, true)
	args := v.verdict("", "back")
	args["session_id"] = rvCodex
	assert.Contains(t, v.serve().must("review_task", args), "somebody ended this review")
}

// The hub is storing the verdict when somebody ends the review: the verdict wins.
func TestCancelledReview_AVerdictIsBeingStored(t *testing.T) {
	v := newRVRig(t)
	id := v.held(rvSHA)
	v.work.Status = taskmodel.StatusReview
	v.asked().EXPECT().End(mock.Anything, v.work.ID, id).Return(nil, reaction.ErrVerdictComes).Once()
	assert.Contains(t, v.serve().refused("end_review", map[string]any{"task_key": "WORK-1", "review_id": id}), "is being stored right now")
}
