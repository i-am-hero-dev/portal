package service

import (
	"context"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

var _ task.CommentService = (*CommentServiceImpl)(nil)

// CommentServiceImpl implements task.CommentService.
type CommentServiceImpl struct {
	storage     task.CommentStorage
	taskStorage task.Storage
	publisher   event.Publisher
	log         *zap.Logger
	watcher     task.Watcher // optional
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
	return s.createComment(ctx, taskID, body, commentType, nil, nil)
}

// CreateReport stores an agent progress report: the structured report
// plus its markdown rendering as the body.
func (s *CommentServiceImpl) CreateReport(ctx context.Context, taskID string, r *model.Report) (*model.Comment, error) {
	if r == nil {
		return nil, errx.Validation("report is required")
	}
	if err := r.Normalize(); err != nil {
		return nil, errx.Validation(err.Error())
	}
	return s.createComment(ctx, taskID, r.Markdown(), model.CommentReport, r, nil)
}

// createComment validates the body, checks the task and stores the comment with
// the context actor as author.
func (s *CommentServiceImpl) createComment(ctx context.Context, taskID, body, commentType string, report *model.Report, review *model.Review) (*model.Comment, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return nil, task.ErrCommentBodyRequired
	}
	if len(body) > model.MaxCommentBodyLength {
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

	tenantID := tenant.MustGet(ctx)
	author := actor.FromContext(ctx, tenantID)
	c := &model.Comment{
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
			s.log.Warn("clear stale flag on comment failed", zap.Error(clearErr), zap.String("taskID", taskID))
		}
	}

	s.publishEvent(ctx, "task.comment.created", tenantID, map[string]string{
		"commentID": c.ID.Hex(),
		"taskID":    taskID,
		"authorID":  author.ID,
		"type":      commentType,
	})
	s.log.Info("comment created",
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

	// Deleting the report whose answers sit on the task (HERO-141) must not
	// leave them there: decide before the delete, derive after it.
	wasCurrent := c.Type == model.CommentReport && s.isLatestAnswered(ctx, c)
	if err := s.storage.SoftDelete(ctx, oid); err != nil {
		return err
	}
	if wasCurrent {
		s.rederiveAnswers(ctx, c.TaskID)
	}

	tenantID := tenant.MustGet(ctx)
	s.publishEvent(ctx, "task.comment.deleted", tenantID, map[string]string{
		"commentID": commentID,
		"taskID":    c.TaskID.Hex(),
		"authorID":  c.AuthorID,
	})
	s.log.Info("comment deleted",
		zap.String("commentID", commentID),
		zap.String("tenantID", tenantID),
	)
	return nil
}

func (s *CommentServiceImpl) publishEvent(ctx context.Context, eventType, tenantID string, data any) {
	evt, err := eventmodel.NewEvent(eventType, tenantID, "comment-service", data)
	if err != nil {
		s.log.Error("create event", zap.Error(err), zap.String("type", eventType))
		return
	}
	if err := s.publisher.Publish(ctx, evt); err != nil {
		s.log.Warn("failed to publish event", zap.Error(err), zap.String("type", eventType))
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

// latestAnswered returns the newest report comment of the task that answers
// scenarios (the one RecordAnswers copied onto the task), or nil.
func (s *CommentServiceImpl) latestAnswered(ctx context.Context, taskID bson.ObjectID) *model.Comment {
	list, err := s.storage.FindByTaskID(ctx, taskID)
	if err != nil {
		s.log.Warn("list comments for answers", zap.String("taskID", taskID.Hex()), zap.Error(err))
		return nil
	}
	var latest *model.Comment
	for _, cm := range list { // oldest first
		if cm.Type == model.CommentReport && cm.Report != nil && len(cm.Report.Scenarios) > 0 {
			latest = cm
		}
	}
	return latest
}

// isLatestAnswered: c is the report whose answers the task shows.
func (s *CommentServiceImpl) isLatestAnswered(ctx context.Context, c *model.Comment) bool {
	l := s.latestAnswered(ctx, c.TaskID)
	return l != nil && l.ID == c.ID
}

// rederiveAnswers puts the answers of the newest remaining report onto the
// task, or clears them when no report answers scenarios any more. A storage
// that keeps no answers has nothing to fix.
func (s *CommentServiceImpl) rederiveAnswers(ctx context.Context, taskID bson.ObjectID) {
	store, ok := s.taskStorage.(answersStore)
	if !ok {
		return
	}
	var answers []model.ScenarioResult
	by := ""
	if prev := s.latestAnswered(ctx, taskID); prev != nil {
		answers = prev.Report.Scenarios
		if prev.AuthorType == string(actor.TypeAgent) {
			by = prev.AuthorName
		}
	}
	if err := store.SetLastAnswers(ctx, taskID, answers, by); err != nil {
		s.log.Warn("rederive scenario answers", zap.String("taskID", taskID.Hex()), zap.Error(err))
	}
}
