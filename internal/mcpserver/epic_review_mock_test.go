package mcpserver_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	apitokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// rvEpic is the rig of a run that reviews the epic WORK-1 with two subtasks, and what is
// stored on them.
type rvEpic struct {
	*rvRig
	subs    []*taskmodel.Task
	authors map[string]string
	stored  map[string]*taskmodel.Review
	// comment is the comment of the newest verdict on each.
	comment map[string]bson.ObjectID
}

func newRVEpic(t *testing.T) *rvEpic {
	e := &rvEpic{rvRig: newRVRig(t), authors: map[string]string{}, stored: map[string]*taskmodel.Review{}, comment: map[string]bson.ObjectID{}}
	for _, key := range []string{"WORK-2", "WORK-3"} {
		s := e.newTask(key, "a part")
		s.ParentTaskID, s.Status = &e.work.ID, taskmodel.StatusReview
		e.has(s)
		e.subs = append(e.subs, s)
		e.comments.CommentService.EXPECT().ListByTask(mock.Anything, s.ID.Hex()).Return(nil, nil).Maybe()
	}
	outside := e.newTask("WORK-9", "not in the epic")
	e.has(outside)
	e.caller.ID = "review-token"
	e.rvByRun(&apitokenmodel.Token{
		RunID: "r1", RunRole: apitokenmodel.RoleReviewer, TaskID: e.work.ID.Hex(), TaskKey: "WORK-1", ProjectID: e.project.ID.Hex(),
		ReviewKeys: []string{"WORK-2", "WORK-3"},
	})
	return e
}

func (e *rvEpic) storesOn(s *taskmodel.Task) {
	e.comments.CommentService.EXPECT().CreateReview(mock.Anything, s.ID.Hex(), mock.Anything).
		RunAndReturn(func(ctx context.Context, _ string, r *taskmodel.Review) (*taskmodel.Comment, error) {
			e.stored[s.Key], e.authors[s.Key] = r, actor.FromContext(ctx, "u1").ID
			e.comment[s.Key] = bson.NewObjectID()
			return &taskmodel.Comment{ID: e.comment[s.Key], Review: r}, nil
		}).Once()
}

// back expects the move of s to in_progress.
func (e *rvEpic) back(s *taskmodel.Task) {
	e.updates(s, func(in *task.UpdateInput) bool { return in.Status != nil && *in.Status == taskmodel.StatusInProgress }, nil)
}

// The run posts a verdict per subtask that names its session and counts. It can do
// nothing else to the work, and an ordinary run cannot review.
func TestEpicReview_VerdictPerSubtask(t *testing.T) {
	e := newRVEpic(t)
	for _, s := range e.subs {
		e.storesOn(s)
	}
	e.back(e.subs[1])
	e.serve()
	for i, verdict := range []string{"ok", "back"} {
		args := e.verdict("", verdict)
		args["task_key"], args["session_id"] = e.subs[i].Key, "somebody-else"
		e.must("review_task", args)
		assert.Equal(t, verdict, e.stored[e.subs[i].Key].Verdict)
		assert.False(t, e.stored[e.subs[i].Key].ReviewerUnknown, "the hub knows which session it is")
		assert.Equal(t, "review-token#run-r1", e.authors[e.subs[i].Key], "the run's own session, whatever it says of itself")
	}
	for tool, args := range map[string]map[string]any{
		"claim_task":  {"task_key": "WORK-2"},
		"update_task": {"task_key": "WORK-2", "status": "done"},
		"review_task": {"task_key": "WORK-9", "verdict": "ok", "summary": "x"},
		"get_task":    {"task_key": "WORK-9"},
	} {
		assert.Contains(t, e.refused(tool, args), "run", tool)
	}
	e.rvByRun(&apitokenmodel.Token{RunID: "r2", TaskID: e.work.ID.Hex(), TaskKey: "WORK-1", ProjectID: e.project.ID.Hex()})
	assert.Contains(t, e.refused("review_task", map[string]any{"task_key": "WORK-2", "verdict": "ok", "summary": "x"}), "run")
}

// Somebody else reviews both subtasks: the run's verdicts are stored, with no commit,
// and the other reviews go on, also when the run passes their id.
func TestEpicReview_NextToAReviewInProgress(t *testing.T) {
	e := newRVEpic(t)
	ids := make([]string, len(e.subs))
	for i, s := range e.subs {
		e.work = s
		ids[i] = e.held(rvSHA)
		s.ReviewHold = e.work.ReviewHold
		e.storesOn(s)
	}
	e.back(e.subs[1])
	e.serve()
	ok := e.verdict("", "ok")
	ok["task_key"] = "WORK-2"
	e.must("review_task", ok)
	back := e.verdict(ids[1], "back")
	back["task_key"] = "WORK-3"
	e.must("review_task", back)
	assert.Empty(t, e.stored["WORK-2"].SHA+e.stored["WORK-3"].SHA, "the commit belongs to the other review")

	e.as = nil
	assert.Contains(t, e.refused("review_task", ok), "already being reviewed", "anybody else says which review it answers")

	e.caller.ID = "tok-work#7-200-6"
	for i, s := range e.subs { // its own reviewer ends it, and that verdict has the commit
		e.storesOn(s)
		its := mock.MatchedBy(func(id bson.ObjectID) bool { return id == e.comment[s.Key] })
		e.handoffs.EXPECT().AnswerReview(mock.Anything, s.ID.Hex(), ids[i], its).Return(nil).Once()
		e.comments.CommentService.EXPECT().SetReviewSHA(mock.Anything, its, rvSHA).Return(nil).Once()
		args := e.verdict(ids[i], "ok")
		args["task_key"] = s.Key
		e.must("review_task", args)
	}
}
