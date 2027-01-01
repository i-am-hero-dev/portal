package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// rvAuthor is the session that claimed WORK-1 and handed it over.
const rvAuthor = "tok-work#7-100-5"

func rvHandOver(author string) *taskmodel.Comment {
	return &taskmodel.Comment{
		AuthorID: author, CreatedAt: utc.Now(), Type: taskmodel.CommentReport,
		Report: &taskmodel.Report{State: taskmodel.ReportReadyForReview, Commits: []taskmodel.CommitRef{{SHA: rvSHA}}},
	}
}

// The author's ok is refused, whatever names the call gives, nothing is stored and the
// review goes on.
func TestReviewAuthor_OwnOKRefused(t *testing.T) {
	for name, c := range map[string]struct {
		caller string
		rows   []eventmodel.SessionRow
	}{
		"the same process":  {caller: rvAuthor},
		"after a new login": {caller: "new#7-100-5"},
		"resumed in another process": {caller: "tok-work#7-200-6", rows: []eventmodel.SessionRow{
			{Session: eventmodel.Session{SessionID: "s-codex", MCPCallers: []string{rvAuthor, "tok-work#7-200-6"}}},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			v := newRVRig(t)
			v.caller.ID = c.caller
			v.said = []*taskmodel.Comment{rvHandOver(rvAuthor)}
			if c.rows != nil {
				v.sessions(c.rows...)
			}
			id := v.held(rvSHA)
			text := v.serve().refused("review_task", v.verdict(id, "ok"))
			assert.Contains(t, text, "your session worked on WORK-1")
			assert.Contains(t, text, "another session or the orchestrator posts the ok")
		})
	}
}

// Another session's ok counts for the commit, and the author may stop its own one.
func TestReviewAuthor_WhatIsStored(t *testing.T) {
	for name, c := range map[string]struct{ caller, verdict string }{
		"another session's ok": {"tok-work#7-200-6", "ok"},
		"the author's back":    {rvAuthor, "back"},
	} {
		t.Run(name, func(t *testing.T) {
			v := newRVRig(t)
			v.caller.ID = c.caller
			v.said = []*taskmodel.Comment{rvHandOver(rvAuthor)}
			id := v.held(rvSHA)
			stored := v.stores()
			v.answered(id, rvSHA)
			if c.verdict == "back" {
				v.sentBack()
			}
			v.serve().must("review_task", v.verdict(id, c.verdict))
			assert.False(t, stored.review.ReviewerUnknown)
			assert.Equal(t, c.caller, stored.author)
		})
	}
}

// A client that does not say which session it is: its ok is stored, and does not count.
func TestReviewAuthor_UnknownReviewer(t *testing.T) {
	v := newRVRig(t)
	v.caller.ID = "tok"
	id := v.held(rvSHA)
	stored := v.stores()
	v.answered(id, rvSHA)
	text := v.serve().must("review_task", v.verdict(id, "ok"))
	assert.Contains(t, text, "does not count for release_candidate")
	assert.True(t, stored.review.ReviewerUnknown)
}

// A back of a review that was replaced is kept as a record: it gets no commit, moves
// nothing and is marked late, so it holds no merge.
func TestReviewAuthor_LateBackOfAReplacedReview(t *testing.T) {
	v := newRVRig(t)
	replaced := v.held(rvSHA)
	v.work.StartedReviews = []taskmodel.StartedReview{{ID: v.work.ReviewHold.ID, SHA: rvSHA}}
	v.held(rvSHA)
	stored := v.stores()
	v.handoffs.EXPECT().AnswerReview(mock.Anything, v.work.ID.Hex(), replaced, mock.Anything).Return(task.ErrReviewNotCurrent).Once()
	v.comments.CommentService.EXPECT().SetReviewLate(mock.Anything, mock.Anything).Return(nil).Once()
	text := v.serve().must("review_task", v.verdict(replaced, "back"))
	assert.Contains(t, text, "the task was not changed")
	assert.NotContains(t, text, "waits for another ok")
	assert.Empty(t, stored.review.SHA)
}
