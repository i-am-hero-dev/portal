// Package service — reference_service.go implements reference CRUD operations.
// References are external links (Jira, GitHub, Slack) attached to tasks.
// Methods live on TaskService (same receiver), implemented in a separate file
// to keep task_service.go under the 255-line limit.
package service

import (
	"context"
	"fmt"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// AddReference validates the URL, auto-detects the source type, checks for duplicates,
// and atomically pushes the reference to the task's embedded array.
func (s *TaskService) AddReference(ctx context.Context, taskID, rawURL, label string) (*model.Reference, error) {
	if utf8.RuneCountInString(label) > model.MaxReferenceLabelLength {
		return nil, model.ErrReferenceLabelTooLong
	}

	sourceType, extractedKey, err := model.ValidateAndDetect(rawURL)
	if err != nil {
		return nil, err
	}

	taskOID, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}

	// Load task to check for duplicate URLs.
	t, err := s.storage.FindByID(ctx, taskOID)
	if err != nil {
		return nil, fmt.Errorf("find task for reference: %w", err)
	}

	for _, ref := range t.References {
		if ref.URL == rawURL {
			return nil, model.ErrReferenceDuplicate
		}
	}

	tenantID := tenant.MustGet(ctx)
	ref := &model.Reference{
		URL:          rawURL,
		Label:        label,
		SourceType:   sourceType,
		ExtractedKey: extractedKey,
		AddedAt:      utc.Now(),
		AddedBy:      tenantID,
	}

	if err := s.storage.AddReference(ctx, taskOID, ref); err != nil {
		return nil, fmt.Errorf("add reference: %w", err)
	}

	s.publishEvent(ctx, "task.reference.added", tenantID, map[string]string{
		"taskID":       taskID,
		"url":          rawURL,
		"sourceType":   string(sourceType),
		"extractedKey": extractedKey,
	})
	logctx.L(ctx, s.log).Info("reference added",
		zap.String("taskID", taskID),
		zap.String("url", rawURL),
		zap.String("sourceType", string(sourceType)),
	)
	return ref, nil
}

// RemoveReference removes a reference by URL from the task.
func (s *TaskService) RemoveReference(ctx context.Context, taskID, rawURL string) error {
	taskOID, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return task.ErrTaskNotFound
	}

	if err := s.storage.RemoveReference(ctx, taskOID, rawURL); err != nil {
		return fmt.Errorf("remove reference: %w", err)
	}

	tenantID := tenant.MustGet(ctx)
	s.publishEvent(ctx, "task.reference.removed", tenantID, map[string]string{
		"taskID": taskID,
		"url":    rawURL,
	})
	logctx.L(ctx, s.log).Info("reference removed",
		zap.String("taskID", taskID),
		zap.String("url", rawURL),
	)
	return nil
}
