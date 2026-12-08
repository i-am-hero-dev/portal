// Package attachment — project.go: files that belong to a project, shared
// by all its tasks (a meeting transcript, a brief). Same storage, limits
// and types as task files; only the owner field differs.
package attachment

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/mg"
)

// AddToProject stores a file for a project. The caller has already checked
// that the project exists for this tenant (and is inside the token's areas).
func (s *Service) AddToProject(ctx context.Context, projectID bson.ObjectID, name string, data []byte) (*Attachment, error) {
	return s.store(ctx, bson.ObjectID{}, projectID, name, data)
}

// ListForProject returns a project's attachments without their bytes.
func (s *Service) ListForProject(ctx context.Context, projectID bson.ObjectID) ([]*Attachment, error) {
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "projectID", Value: projectID}}),
		options.Find().SetSort(bson.D{{Key: "createdAt", Value: 1}}).SetProjection(bson.D{{Key: "data", Value: 0}}))
	if err != nil {
		return nil, fmt.Errorf("list project attachments: %w", err)
	}
	out := []*Attachment{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode project attachments: %w", err)
	}
	return out, nil
}

// CountForProject is how many files a project holds (shown on its tasks).
func (s *Service) CountForProject(ctx context.Context, projectID bson.ObjectID) (int, error) {
	n, err := s.coll.CountDocuments(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "projectID", Value: projectID}}))
	if err != nil {
		return 0, fmt.Errorf("count project attachments: %w", err)
	}
	return int(n), nil
}
