package mcpserver_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// The asked session answers with the review id or without it. Its advice leaves the task
// in review; a verdict that holds something lets what waits go on. Either way the commit
// of the record is written on it, and a verdict may name as many checks as any other.
func TestCodexReview_TheAskedSessionAnswers(t *testing.T) {
	for name, c := range map[string]struct {
		holds, verdict, note string
		named                bool
	}{
		"advice with the id":  {tasktier.HoldsNone, "back", "this review is advice: the task stays where it is", true},
		"advice without it":   {tasktier.HoldsNone, "back", "this review is advice: the task stays where it is", false},
		"an ok that was held": {tasktier.HoldsBoth, "ok", "what waited for this review goes on", true},
		"a back that holds":   {tasktier.HoldsBoth, "back", "a task in review goes back to in_progress in a moment", true},
	} {
		t.Run(name, func(t *testing.T) {
			v := newRVRig(t)
			v.asCodex()
			rec, id := v.rvRecord(c.holds)
			v.settles(v.asked(rec), rec, c.verdict, nil)
			stored := v.stores()
			v.leaves(rec, false)
			args := v.verdict("", c.verdict)
			args["session_id"] = "0199-ab"
			args["checked"] = strings.Split(strings.Repeat("tests,", 19)+"tests", ",")
			if c.named {
				args["review_id"] = id
			}
			text := v.serve().must("review_task", args)
			assert.Contains(t, text, c.note)
			assert.Contains(t, text, `"status":"review"`, "an asked review never moves the task by itself")
			assert.Equal(t, "tok-codex#"+rvCodex, stored.author)
			assert.Equal(t, "acme/app", stored.review.Repo)
		})
	}
}

// Only the asked session answers: nothing is accepted or stored for another.
func TestCodexReview_NobodyElseAnswers(t *testing.T) {
	v := newRVRig(t)
	v.asCodex()
	rec, id := v.rvRecord(tasktier.HoldsBoth)
	v.asked(rec)
	v.serve()
	for _, session := range []string{"s-codex-2", ""} {
		args := v.verdict(id, "ok")
		args["session_id"] = session
		assert.Contains(t, v.refused("review_task", args), "was asked of session "+rvCodex, session)
	}
}

// The id answers a review of its own task only: on another one it is refused.
func TestCodexReview_NotThroughAnotherTask(t *testing.T) {
	v := newRVRig(t)
	v.asCodex()
	rec, id := v.rvRecord(tasktier.HoldsBoth)
	rs := v.asked(rec)
	other := v.newTask("WORK-2", "other work")
	other.Status = taskmodel.StatusReview
	v.has(other)
	rs.EXPECT().Requests(mock.Anything, other.ID).Return(nil, nil)
	rs.EXPECT().ByTask(mock.Anything, other.ID).Return(nil, nil).Maybe()
	v.comments.CommentService.EXPECT().ListByTask(mock.Anything, other.ID.Hex()).Return(nil, nil).Maybe()
	args := v.verdict(id, "ok")
	args["task_key"], args["session_id"] = "WORK-2", rvCodex
	assert.Contains(t, v.serve().refused("review_task", args), "is no review of WORK-2")
}

// Work that was claimed under the reviewer's key without a session may be its own, so
// its ok does not answer the review.
func TestCodexReview_AnOKOfAPossibleAuthorIsRefused(t *testing.T) {
	v := newRVRig(t)
	v.asCodex()
	v.work.ClaimStarts = []taskmodel.ClaimStart{{ByID: "tok-codex"}}
	rec, id := v.rvRecord(tasktier.HoldsBoth)
	v.asked(rec)
	args := v.verdict(id, "ok")
	args["session_id"] = rvCodex
	assert.Contains(t, v.serve().refused("review_task", args), "Nothing was stored")
}
