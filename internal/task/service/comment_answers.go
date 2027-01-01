package service

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/answerby"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// latestAnswered returns the newest report comment of the task that answers
// scenarios, or nil.
func (s *CommentServiceImpl) latestAnswered(ctx context.Context, taskID bson.ObjectID) *model.Comment {
	list, err := s.storage.FindByTaskID(ctx, taskID)
	if err != nil {
		logctx.L(ctx, s.log).Warn("list comments for answers", zap.String("taskID", taskID.Hex()), zap.Error(err))
		return nil
	}
	return model.LatestAnswered(list)
}

// isLatestAnswered: c is the report whose answers the task shows.
func (s *CommentServiceImpl) isLatestAnswered(ctx context.Context, c *model.Comment) bool {
	l := s.latestAnswered(ctx, c.TaskID)
	return l != nil && l.ID == c.ID
}

// derivedAnswersStore stores answers read from the comments.
type derivedAnswersStore interface {
	// ReplaceLastAnswers fails with task.ErrAnswersChanged once the answers are no longer
	// those of the revision rev.
	ReplaceLastAnswers(ctx context.Context, taskID bson.ObjectID, rev int, step *model.AnswersStep) error
}

// answersReportStore keeps which report the answers of a task come from.
type answersReportStore interface {
	NameAnswersReport(ctx context.Context, taskID bson.ObjectID, rev int, of model.AnswersReport) error
}

// nameAnswersReport goes before a new report with answers on a task from before it kept
// which report it shows. Once the new one is stored nobody could tell the verdicts on the
// old answers from those on the new ones.
func (s *CommentServiceImpl) nameAnswersReport(ctx context.Context, t *model.Task) error {
	store, ok := s.taskStorage.(answersReportStore)
	if !ok {
		return nil
	}
	for range answerTries {
		if t.AnswersReport != nil || len(t.LastAnswers) == 0 {
			return nil
		}
		list, err := s.storage.FindByTaskID(ctx, t.ID)
		if err != nil {
			return fmt.Errorf("list comments for the report of the answers: %w", err)
		}
		if err = store.NameAnswersReport(ctx, t.ID, t.AnswersRev, t.AnswersFrom(model.LatestAnswered(list))); !errors.Is(err, task.ErrAnswersChanged) {
			s.tellAnswers(ctx, t.ID)
			return err
		}
		if t, err = s.taskStorage.FindByID(ctx, t.ID); err != nil {
			return fmt.Errorf("read the task for the report of its answers: %w", err)
		}
	}
	return task.ErrAnswersChanged
}

// answersWrite decides whether the answers are written. all are the comments of the task,
// from those of them that give the answers.
type answersWrite func(all, from []*model.Comment) bool

func always(_, _ []*model.Comment) bool { return true }

// answerTries bounds how often the comments are read again when a report comes between.
const answerTries = 5

// deriveAnswers puts on the task what its comments say now, and returns the comments that
// gave the answers. The revision is read before the comments: answers that somebody stores
// after that are noticed at the write, and everything is read again. Every writer stores its
// comment first, so whoever writes last has read them all. The first one to put another report
// on the task also moves the verdicts of the owner that were about the one before, see Task.StepTo.
func (s *CommentServiceImpl) deriveAnswers(ctx context.Context, taskID bson.ObjectID, apply answersWrite) ([]*model.Comment, error) {
	store, ok := s.taskStorage.(derivedAnswersStore)
	if !ok {
		return nil, fmt.Errorf("this storage cannot keep scenario answers")
	}
	for range answerTries {
		t, err := s.taskStorage.FindByID(ctx, taskID)
		if err != nil {
			return nil, fmt.Errorf("read the task for its answers: %w", err)
		}
		list, err := s.storage.FindByTaskID(ctx, taskID)
		if err != nil {
			return nil, fmt.Errorf("list comments for answers: %w", err)
		}
		var gone []*model.Comment
		if deleted, ok := s.storage.(task.DeletedWork); ok {
			if gone, err = deleted.DeletedWork(ctx, taskID); err != nil {
				return nil, err
			}
		}
		var repos map[string]string
		if known, ok := s.commits.(task.CommitRepos); ok {
			if repos, err = known.CommitRepos(ctx, taskID); err != nil {
				return nil, fmt.Errorf("read the repos of the commits: %w", err)
			}
		}
		answers, from := model.AnswersOf(list, &model.WorkHistory{Gone: gone, Repos: repos, Starts: t.CommitStarts()})
		if !apply(list, from) {
			return from, nil
		}
		var report *model.Comment
		if len(from) > 0 && from[0].Report != nil {
			report = from[0]
		}
		step := t.StepTo(answers, report, list)
		if report != nil && report.AuthorType == string(actor.TypeAgent) {
			step.By = report.AuthorName
		}
		err = store.ReplaceLastAnswers(ctx, taskID, t.AnswersRev, &step)
		if errors.Is(err, task.ErrAnswersChanged) {
			continue
		}
		s.tellAnswers(ctx, taskID)
		if err != nil {
			return nil, err
		}
		return from, nil
	}
	return nil, task.ErrAnswersChanged
}

// tellAnswers tells open pages of answers that are stored now: with the revision they show, the
// owner's next verdict would be refused. It also follows a write that failed, which may be
// stored: only its answer was lost. The event of the comment that brought the answers
// does not do it: it comes before the write, or names no scenarios.
func (s *CommentServiceImpl) tellAnswers(ctx context.Context, taskID bson.ObjectID) {
	ctx = answerby.PastRequest(ctx) // the answers are stored, also when the caller is gone
	fresh, err := s.taskStorage.FindByID(ctx, taskID)
	if err != nil {
		logctx.L(ctx, s.log).Warn("reload the task to tell of its answers", zap.String("taskID", taskID.Hex()), zap.Error(err))
		return
	}
	publishTaskEvent(ctx, s.publisher, s.log, "task.updated", tenant.MustGet(ctx), fresh, "scenarios", "report")
}

// rederiveAnswers follows a report with answers that came or was deleted, or an ok that was
// deleted. The comment is changed already: a failure is logged, and the next writer does the
// step. A storage that keeps no answers has nothing to fix.
func (s *CommentServiceImpl) rederiveAnswers(ctx context.Context, taskID bson.ObjectID) {
	if _, ok := s.taskStorage.(derivedAnswersStore); !ok {
		return
	}
	if _, err := s.deriveAnswers(ctx, taskID, always); err != nil {
		logctx.L(ctx, s.log).Warn("rederive scenario answers", zap.String("taskID", taskID.Hex()), zap.Error(err))
	}
}

// keepReportAnswers follows a new report. One that answers nothing (an interim "working"
// note) leaves answers and verdicts alone, but the work it names may replace the commit of an ok.
func (s *CommentServiceImpl) keepReportAnswers(ctx context.Context, c *model.Comment) {
	if len(c.Report.Scenarios) == 0 {
		s.judgeAnswersAgain(ctx, c.TaskID)
		return
	}
	s.rederiveAnswers(ctx, c.TaskID)
}

var _ task.ReviewAnswerKeeper = (*CommentServiceImpl)(nil)

// KeepReviewAnswers implements task.ReviewAnswerKeeper.
func (s *CommentServiceImpl) KeepReviewAnswers(ctx context.Context, taskID, commentID bson.ObjectID, sha string) (bool, error) {
	is := func(c *model.Comment) bool { return c.ID == commentID }
	from, err := s.deriveAnswers(ctx, taskID, func(_, from []*model.Comment) bool { return slices.ContainsFunc(from, is) })
	if err != nil {
		return false, err
	}
	if slices.ContainsFunc(from, is) {
		return true, nil
	}
	c, err := s.storage.FindByID(ctx, commentID)
	if err != nil {
		return false, fmt.Errorf("read the review: %w", err)
	}
	if c.Review != nil && c.Review.SHA != sha {
		return false, fmt.Errorf("the review is stored without its commit %s", sha)
	}
	return false, nil
}

// withdrawAnswers takes the answers of an ok off the task when the back in this comment
// is on the same commit. The back is stored: a failure is logged.
func (s *CommentServiceImpl) withdrawAnswers(ctx context.Context, commentID bson.ObjectID) {
	if _, ok := s.taskStorage.(derivedAnswersStore); !ok {
		return
	}
	c, err := s.storage.FindByID(ctx, commentID)
	if err != nil || c.Review == nil || c.Review.Verdict != model.ReviewBack {
		if err != nil {
			logctx.L(ctx, s.log).Warn("read a review for the answers it withdraws", zap.String("commentID", commentID.Hex()), zap.Error(err))
		}
		return
	}
	s.judgeAnswersAgain(ctx, c.TaskID)
}

// judgeAnswersAgain follows what may change which oks count: a back that came or went,
// or a report without answers that came or was deleted. A task whose reviews answered nothing
// keeps what it has. A failure is logged.
func (s *CommentServiceImpl) judgeAnswersAgain(ctx context.Context, taskID bson.ObjectID) {
	if _, ok := s.taskStorage.(derivedAnswersStore); !ok {
		return
	}
	answered := func(all, _ []*model.Comment) bool {
		return slices.ContainsFunc(all, func(c *model.Comment) bool { return c.Review != nil && c.Review.Accepts() && len(c.Review.Answers) > 0 })
	}
	if _, err := s.deriveAnswers(ctx, taskID, answered); err != nil {
		logctx.L(ctx, s.log).Warn("judge the answers of the oks again", zap.String("taskID", taskID.Hex()), zap.Error(err))
	}
}
