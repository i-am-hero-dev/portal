package service

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/answerby"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

var _ task.CommentService = (*CommentServiceImpl)(nil)

// CommentServiceImpl implements task.CommentService.
type CommentServiceImpl struct {
	storage     task.CommentStorage
	taskStorage task.Storage
	publisher   event.Publisher
	log         *zap.Logger
	watcher     task.Watcher      // optional
	commits     task.CommitStates // optional: without it no task waits for a deploy
}

// Create adds a plain note to a task.
func (s *CommentServiceImpl) Create(ctx context.Context, taskID, body string) (*model.Comment, error) {
	return s.CreateTyped(ctx, taskID, body, model.CommentNote)
}

// CreateTyped validates the body and type, verifies the task exists, and
// creates the comment with the actor from the context as author.
func (s *CommentServiceImpl) CreateTyped(ctx context.Context, taskID, body, commentType string) (*model.Comment, error) {
	if commentType == "" {
		commentType = model.CommentNote
	}
	// Reports carry structured fields; they go through CreateReport.
	if !model.IsValidCommentType(commentType) || commentType == model.CommentReport {
		return nil, task.ErrInvalidCommentType
	}
	// A command is the owner's order to a session; an agent writing one
	// would make a note look like the owner's instruction.
	if commentType == model.CommentCommand && actor.FromContext(ctx, tenant.Get(ctx)).Type != actor.TypeUser {
		return nil, errx.Forbidden("only the owner gives commands")
	}
	// A result that nobody measured would pass for one.
	if commentType == model.CommentTests && actor.FromContext(ctx, tenant.Get(ctx)).Type != actor.TypeSystem {
		return nil, errx.Forbidden("only iamhero writes the results of tests")
	}
	return s.createComment(ctx, taskID, body, commentType, nil, nil)
}

// CreateReport stores an agent progress report: the structured report
// plus its markdown rendering as the body. Its scenario answers go onto the task.
func (s *CommentServiceImpl) CreateReport(ctx context.Context, taskID string, r *model.Report) (*model.Comment, error) {
	if r == nil {
		return nil, errx.Validation("report is required")
	}
	if err := r.Normalize(); err != nil {
		return nil, errx.Validation(err.Error())
	}
	c, err := s.createComment(ctx, taskID, r.Markdown(), model.CommentReport, r, nil)
	if err != nil {
		return nil, err
	}
	s.keepReportAnswers(answerby.PastRequest(ctx), c)
	return c, nil
}

// createComment validates the body, checks the task and stores the comment with
// the context actor as author.
func (s *CommentServiceImpl) createComment(ctx context.Context, taskID, body, commentType string, report *model.Report, review *model.Review) (*model.Comment, error) {
	return s.createCommentAs(ctx, bson.NilObjectID, taskID, body, commentType, report, review)
}

// createCommentAs is createComment with the id the comment gets; without one the
// database gives it.
func (s *CommentServiceImpl) createCommentAs(ctx context.Context, id bson.ObjectID, taskID, body, commentType string, report *model.Report, review *model.Review) (*model.Comment, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return nil, task.ErrCommentBodyRequired
	}
	if utf8.RuneCountInString(body) > model.MaxCommentBodyLength {
		return nil, task.ErrCommentBodyTooLong
	}

	taskOID, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}

	// Verify task exists and capture for auto-clear stale check.
	existingTask, err := s.taskStorage.FindByID(ctx, taskOID)
	if err != nil {
		return nil, fmt.Errorf("verify task for comment: %w", err)
	}

	if report != nil && len(report.Scenarios) > 0 {
		if err = s.nameAnswersReport(ctx, existingTask); err != nil {
			return nil, err
		}
	}

	tenantID := tenant.MustGet(ctx)
	author := actor.FromContext(ctx, tenantID)
	if report != nil {
		report.HolderID = existingTask.Claim.NamelessHolder(author.ID, utc.Now())
	}
	c := &model.Comment{
		ID:         id,
		TenantID:   tenantID,
		TaskID:     taskOID,
		AuthorID:   author.ID,
		AuthorType: string(author.Type),
		AuthorName: author.Name,
		Type:       commentType,
		Body:       body,
		Report:     report,
		Review:     review,
	}

	if err := s.storage.Create(ctx, c); err != nil {
		return nil, fmt.Errorf("create comment: %w", err)
	}
	notify(ctx, s.watcher, task.Change{TaskID: taskOID, Kind: task.ChangeComment, Text: body, Task: existingTask})

	// Auto-clear stale flag when a comment is added to a stale task.
	if existingTask.IsStale() {
		if clearErr := s.taskStorage.ClearStale(ctx, taskOID); clearErr != nil {
			logctx.L(ctx, s.log).Warn("clear stale flag on comment failed", zap.Error(clearErr), zap.String("taskID", taskID))
		}
	}

	s.publishEvent(ctx, "task.comment.created", tenantID, commentEvent(c, existingTask))
	logctx.L(ctx, s.log).Info("comment created",
		zap.String("commentID", c.ID.Hex()),
		zap.String("taskID", taskID),
		zap.String("tenantID", tenantID),
	)
	return c, nil
}

// ListByTask returns all comments for a task sorted by createdAt ASC.
func (s *CommentServiceImpl) ListByTask(ctx context.Context, taskID string) ([]*model.Comment, error) {
	taskOID, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}
	if err := s.checkTaskInScope(ctx, taskOID); err != nil {
		return nil, err
	}
	return s.storage.FindByTaskID(ctx, taskOID)
}

// CountNotByUserSince counts the comments of a task written by agents or the
// system after since, for the tab badge; it reads no comment.
func (s *CommentServiceImpl) CountNotByUserSince(ctx context.Context, taskID string, since time.Time) (int, error) {
	taskOID, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return 0, task.ErrTaskNotFound
	}
	if err := s.checkTaskInScope(ctx, taskOID); err != nil {
		return 0, err
	}
	return s.storage.CountNotByUserSince(ctx, taskOID, since)
}

// Delete soft-deletes a comment and publishes a domain event.
func (s *CommentServiceImpl) Delete(ctx context.Context, commentID string) error {
	oid, err := bson.ObjectIDFromHex(commentID)
	if err != nil {
		return task.ErrCommentNotFound
	}

	// Verify comment exists and get its details for the event.
	c, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return err
	}
	if err := s.checkTaskInScope(ctx, c.TaskID); err != nil {
		return task.ErrCommentNotFound
	}

	// Deleting the report or the ok whose answers sit on the task (HERO-141) must not
	// leave them there: decide before the delete, derive after it.
	wasCurrent := c.Type == model.CommentReport && s.isLatestAnswered(ctx, c) ||
		c.Review != nil && c.Review.Accepts() && len(c.Review.Answers) > 0
	if err := s.storage.SoftDelete(ctx, oid); err != nil {
		return err
	}
	switch {
	case wasCurrent:
		s.rederiveAnswers(ctx, c.TaskID)
	case c.Report != nil, c.Review != nil && c.Review.Verdict == model.ReviewBack:
		s.judgeAnswersAgain(ctx, c.TaskID)
	}

	tenantID := tenant.MustGet(ctx)
	s.publishEvent(ctx, "task.comment.deleted", tenantID, commentEvent(c, s.reviewedTask(ctx, c)))
	logctx.L(ctx, s.log).Info("comment deleted",
		zap.String("commentID", commentID),
		zap.String("tenantID", tenantID),
	)
	return nil
}

// reviewedTask reads the task of a deleted review or report; nil for other
// comments and when the read fails: the comment is gone either way.
func (s *CommentServiceImpl) reviewedTask(ctx context.Context, c *model.Comment) *model.Task {
	if !movesReview(c.Type) {
		return nil
	}
	t, err := s.taskStorage.FindByID(ctx, c.TaskID)
	if err != nil {
		logctx.L(ctx, s.log).Warn("task of a deleted comment", zap.String("taskID", c.TaskID.Hex()), zap.Error(err))
		return nil
	}
	return t
}

func (s *CommentServiceImpl) publishEvent(ctx context.Context, eventType, tenantID string, data any) {
	evt, err := eventmodel.NewEvent(eventType, tenantID, "comment-service", data)
	if err != nil {
		logctx.L(ctx, s.log).Error("create event", zap.Error(err), zap.String("type", eventType))
		return
	}
	if err := s.publisher.Publish(ctx, evt); err != nil {
		logctx.L(ctx, s.log).Warn("failed to publish event", zap.Error(err), zap.String("type", eventType))
	}
}

// checkTaskInScope makes comments follow their task: an area-limited token
// cannot read or delete comments of a task outside its areas. The comments
// collection has no projectID, so the task is looked up (scoped by the task
// storage). Unlimited requests skip the extra query.
func (s *CommentServiceImpl) checkTaskInScope(ctx context.Context, taskID bson.ObjectID) error {
	return areascope.CheckVia(ctx, func() error {
		if _, err := s.taskStorage.FindByID(ctx, taskID); err != nil {
			return task.ErrTaskNotFound
		}
		return nil
	})
}
