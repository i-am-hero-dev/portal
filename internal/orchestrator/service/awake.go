package service

import (
	"context"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
)

// awake are the sessions of the project that can get work now.
func (s *Service) awake(ctx context.Context, projectID bson.ObjectID) ([]orchestrator.Session, error) {
	open, err := s.OpenSessions(ctx, projectID)
	return slices.DeleteFunc(slices.Clone(open), func(o orchestrator.Session) bool { return o.Away() || o.NoWork }), err
}
