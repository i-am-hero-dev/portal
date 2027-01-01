package service

import (
	"context"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/thought"
	"iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// UpdateContent replaces the text of a thought that is still in the inbox
// (HERO-133: fix a typo before processing). A thought already made into a
// task is not edited here: the task is the place to change it then.
func (s *ThoughtService) UpdateContent(ctx context.Context, id, content string) (*model.Thought, error) {
	tenantID := tenant.MustGet(ctx)
	content = strings.TrimSpace(content)
	if content == "" {
		return nil, thought.ErrContentRequired
	}
	oid, err := bson.ObjectIDFromHex(id)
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
	t.Content = content
	t.Triage = nil // the old suggestion was for the old text (HERO-315)
	if err := s.storage.Update(ctx, t); err != nil {
		return nil, fmt.Errorf("update thought content: %w", err)
	}
	logctx.L(ctx, s.log).Info("thought content updated", zap.String("id", t.ID.Hex()))
	s.publishEvent(ctx, "thought.updated", tenantID, t)
	return t, nil
}
