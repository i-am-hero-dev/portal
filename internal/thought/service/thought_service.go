// Package service provides thought business logic.
package service

import (
	"context"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/thought"
	"iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

var _ thought.Service = (*ThoughtService)(nil)

// ThoughtService implements thought.Service.
type ThoughtService struct {
	storage   thought.Storage
	publisher event.Publisher
	log       *zap.Logger
}

// Create validates input, sets the initial status to raw, and stores the thought.
func (s *ThoughtService) Create(ctx context.Context, input *thought.CreateInput) (*model.Thought, error) {
	content := strings.TrimSpace(input.Content)
	if content == "" {
		return nil, thought.ErrContentRequired
	}

	if !model.IsValidSource(input.Source) {
		return nil, thought.ErrInvalidSource
	}

	// An empty project ID captures into the inbox (zero ObjectID).
	var projectOID bson.ObjectID
	if input.ProjectID != "" {
		oid, err := bson.ObjectIDFromHex(input.ProjectID)
		if err != nil {
			return nil, thought.ErrInvalidProjectID
		}
		projectOID = oid
	}

	tenantID := tenant.MustGet(ctx)

	t := &model.Thought{
		ID:        input.ID,
		TenantID:  tenantID,
		ProjectID: projectOID,
		Content:   content,
		Status:    model.StatusRaw,
		Source:    input.Source,
		Tags:      input.Tags,
	}

	if err := s.storage.Create(ctx, t); err != nil {
		return nil, fmt.Errorf("create thought: %w", err)
	}

	logctx.L(ctx, s.log).Info("thought created", zap.String("id", t.ID.Hex()), zap.String("tenantID", tenantID))
	s.publishEvent(ctx, "thought.created", tenantID, t)
	return t, nil
}

// GetByID returns a thought by its ObjectID hex string.
func (s *ThoughtService) GetByID(ctx context.Context, id string) (*model.Thought, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, thought.ErrInvalidID
	}
	return s.storage.FindByID(ctx, oid)
}

// ListByProject returns all active thoughts for a project.
func (s *ThoughtService) ListByProject(ctx context.Context, projectID string) ([]*model.Thought, error) {
	oid, err := bson.ObjectIDFromHex(projectID)
	if err != nil {
		return nil, thought.ErrInvalidProjectID
	}
	return s.storage.FindByProjectID(ctx, oid)
}

// UpdateStatus validates the status transition and updates the thought.
func (s *ThoughtService) UpdateStatus(ctx context.Context, id string, newStatus model.ThoughtStatus) (*model.Thought, error) {
	tenantID := tenant.MustGet(ctx)

	if !model.IsValidStatus(newStatus) {
		return nil, thought.ErrInvalidStatus
	}

	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, thought.ErrInvalidID
	}

	t, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}

	if !model.IsValidTransition(t.Status, newStatus) {
		return nil, thought.ErrInvalidTransition
	}

	t.Status = newStatus

	if err := s.storage.Update(ctx, t); err != nil {
		return nil, fmt.Errorf("update thought status: %w", err)
	}

	logctx.L(ctx, s.log).Info("thought status updated",
		zap.String("id", t.ID.Hex()),
		zap.String("status", string(newStatus)),
	)
	s.publishEvent(ctx, "thought.updated", tenantID, t)
	return t, nil
}

// CrystallizeToTask transitions a thought to crystallized status and records
// the task key it was converted into. Creates a CRYSTALLIZED_INTO relationship
// in Neo4j via the thought.crystallized event.
func (s *ThoughtService) CrystallizeToTask(ctx context.Context, thoughtID, taskKey string) (*model.Thought, error) {
	tenantID := tenant.MustGet(ctx)

	if strings.TrimSpace(taskKey) == "" {
		return nil, thought.ErrTaskKeyRequired
	}

	oid, err := bson.ObjectIDFromHex(thoughtID)
	if err != nil {
		return nil, thought.ErrInvalidID
	}

	t, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}

	if t.Status == model.StatusCrystallized {
		return nil, thought.ErrAlreadyCrystallized
	}

	t.Status = model.StatusCrystallized
	t.CrystallizedTaskID = taskKey

	if err := s.storage.Update(ctx, t); err != nil {
		return nil, fmt.Errorf("crystallize thought: %w", err)
	}

	logctx.L(ctx, s.log).Info("thought crystallized",
		zap.String("id", t.ID.Hex()),
		zap.String("taskKey", taskKey),
	)
	s.publishEvent(ctx, "thought.crystallized", tenantID, t)
	return t, nil
}

// Delete soft-deletes a thought.
func (s *ThoughtService) Delete(ctx context.Context, id string) error {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return thought.ErrInvalidID
	}
	if err := s.storage.SoftDelete(ctx, oid); err != nil {
		return fmt.Errorf("delete thought: %w", err)
	}
	// The inbox count in the open pages follows this event.
	s.publishEvent(ctx, "thought.deleted", tenant.Get(ctx), map[string]string{"id": id})
	return nil
}

// publishEvent creates and publishes a domain event, logging on failure.
func (s *ThoughtService) publishEvent(ctx context.Context, eventType, tenantID string, data any) {
	evt, err := eventmodel.NewEvent(eventType, tenantID, "thought-service", data)
	if err != nil {
		logctx.L(ctx, s.log).Error("create event", zap.Error(err), zap.String("type", eventType))
		return
	}
	if err := s.publisher.Publish(ctx, evt); err != nil {
		logctx.L(ctx, s.log).Warn("failed to publish event", zap.Error(err), zap.String("type", eventType))
	}
}

// inboxLimit caps one inbox listing; an inbox longer than this needs processing, not paging.
const inboxLimit = 500

// ListInbox returns unprocessed thoughts, newest first.
func (s *ThoughtService) ListInbox(ctx context.Context) ([]*model.Thought, error) {
	return s.storage.FindUnprocessed(ctx, inboxLimit)
}

// CountInbox is len(ListInbox) without loading the thoughts (the sidebar
// badge); the same cap applies. Storage without a count falls back to the list.
func (s *ThoughtService) CountInbox(ctx context.Context) (int, error) {
	if st, ok := s.storage.(interface {
		CountUnprocessed(ctx context.Context, limit int64) (int64, error)
	}); ok {
		n, err := st.CountUnprocessed(ctx, inboxLimit)
		return int(n), err
	}
	items, err := s.storage.FindUnprocessed(ctx, inboxLimit)
	return len(items), err
}
