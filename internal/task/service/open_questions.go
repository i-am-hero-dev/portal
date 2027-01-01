package service

import (
	"context"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/markdown"
	"iamhero.dev/pkg/utc"
)

// questionNotes writes a comment on a task; the comment service has it. The
// parent's auto-complete uses it to say why the parent stayed open.
type questionNotes interface {
	CreateTyped(ctx context.Context, taskID, body, commentType string) (*model.Comment, error)
}

// SetNotes installs the comment writer. Without one the parent still stays
// open on an open question, only the explaining comment is missing.
func (s *TaskService) SetNotes(n questionNotes) { s.notes = n }

// describeQuestions lists questions as "Q1 (the start of the text…), Q2 (…)".
func describeQuestions(qs []model.Question) string {
	parts := make([]string, 0, len(qs))
	for i := range qs {
		text := []rune(markdown.PlainText(qs[i].Text))
		if len(text) > 60 {
			text = append(text[:60], '…')
		}
		parts = append(parts, fmt.Sprintf("%s (%s)", qs[i].ID, string(text)))
	}
	return strings.Join(parts, ", ")
}

// checkQuestionsAnswered refuses a move to done while the owner has an
// unanswered question on the task, like the depends_on rule does: a decision
// the owner has not made yet must not be buried under a closed task.
func (s *TaskService) checkQuestionsAnswered(t *model.Task) error {
	open := t.BlockingQuestions()
	if len(open) == 0 {
		return nil
	}
	// Short on purpose: the question texts are in the Questions panel, and the
	// message also shows in a narrow status cell and above a list row.
	ids := make([]string, 0, len(open))
	for i := range open {
		if open[i].WaitsForOwner() {
			ids = append(ids, open[i].ID)
		}
	}
	if len(ids) == 0 {
		return errx.Validation(t.Key + ": " + open[0].ID + " is still being sorted and may need the owner, try again in a few minutes")
	}
	return errx.Validation(t.Key + ": answer " + strings.Join(ids, ", ") + " first, open questions block Done")
}

// holdParentForQuestions keeps a parent from auto-completing while it has
// open owner questions and says so in a comment. It reports whether the
// parent must stay open.
func (s *TaskService) holdParentForQuestions(ctx context.Context, parent *model.Task) bool {
	open := parent.BlockingQuestions()
	if len(open) == 0 {
		return false
	}
	logctx.L(ctx, s.log).Info("parent not auto-completed: owner questions are open", zap.String("key", parent.Key), zap.Int("open", len(open)))
	if s.notes == nil {
		return true
	}
	body := "All subtasks are done, but this task stays open: the owner has not answered " + describeQuestions(open) + ". Answer them, then close the task."
	if _, err := s.notes.CreateTyped(ctx, parent.ID.Hex(), body, model.CommentSystem); err != nil {
		logctx.L(ctx, s.log).Warn("could not explain why the parent stays open", zap.String("key", parent.Key), zap.Error(err))
	}
	return true
}

// closeMootQuestions answers the open split proposals of t as moot: the task
// got subtasks or was closed, so the offer to split it is void. The answer is
// stored directly, not through AnswerQuestions: it is not the owner's. Failures
// are logged; the move that made the question moot already happened. Of a cancelled task
// only closeQuestionsOfCancel closes any, also when it was cancelled after t was read.
func (s *TaskService) closeMootQuestions(ctx context.Context, t *model.Task, why string) {
	if t.Status == model.StatusCancelled {
		s.closeQuestionsOfCancel(ctx, t)
		return
	}
	var moot []int
	for i := range t.Questions {
		if q := &t.Questions[i]; q.Open() && q.IsSplitProposal() {
			moot = append(moot, i)
		}
	}
	if len(moot) == 0 {
		return
	}
	st, err := s.questions()
	if err != nil {
		logctx.L(ctx, s.log).Warn("cannot close moot questions", zap.String("key", t.Key), zap.Error(err))
		return
	}
	now := utc.Now()
	for _, i := range moot {
		q := &t.Questions[i]
		answer := "Moot: " + why + "."
		if err := st.CloseSplitOffer(ctx, t.ID, q.ID, answer, now); err != nil {
			s.cancelledMeanwhile(ctx, t.ID)
			logctx.L(ctx, s.log).Warn("could not close a moot question", zap.String("key", t.Key), zap.String("question", q.ID), zap.Error(err))
			continue
		}
		// The caller's copy shows the question closed too.
		q.Answer, q.AnsweredWith, q.AnsweredAt = answer, model.AnswerMoot, &now
	}
}

// hasOpenSplitOffer reports whether t still carries an unanswered split offer.
func hasOpenSplitOffer(t *model.Task) bool {
	for i := range t.Questions {
		if q := &t.Questions[i]; q.Open() && q.IsSplitProposal() {
			return true
		}
	}
	return false
}

// healMootQuestions closes the questions that a cancel made moot, and the split
// offers of a task that is closed or has subtasks. A write of these can fail (a database blip) after
// the move that made them moot; nothing else would retry it, so every
// later read of the task and every later update repeats it. Without such a
// question it returns before any query; with one it costs one subtask count for
// an open task. It is idempotent, and an offer never blocks done in any case.
func (s *TaskService) healMootQuestions(ctx context.Context, t *model.Task) {
	if t == nil {
		return
	}
	if t.Status == model.StatusCancelled {
		s.closeQuestionsOfCancel(ctx, t)
		return
	}
	if !hasOpenSplitOffer(t) {
		return
	}
	if model.IsClosed(t.Status) {
		s.closeMootQuestions(ctx, t, "the task was closed")
		return
	}
	counts, err := s.storage.CountSubtasks(ctx, []bson.ObjectID{t.ID})
	if err != nil {
		logctx.L(ctx, s.log).Warn("could not count subtasks to close moot questions", zap.String("key", t.Key), zap.Error(err))
		return
	}
	if counts[t.ID.Hex()].Total > 0 {
		s.closeMootQuestions(ctx, t, "the task now has subtasks")
	}
}

// mootParentSplit closes the split proposal of a task that has just got a
// subtask. Not having a parent is the common case and costs nothing.
func (s *TaskService) mootParentSplit(ctx context.Context, parentID *bson.ObjectID) {
	if parentID == nil {
		return
	}
	parent, err := s.storage.FindByID(ctx, *parentID)
	if err != nil {
		logctx.L(ctx, s.log).Warn("could not read the parent to close its moot questions", zap.Error(err))
		return
	}
	s.closeMootQuestions(ctx, parent, "the task now has subtasks")
}
